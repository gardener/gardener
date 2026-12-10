// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package kubeapiserverendpoints

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	kubeapiserverconstants "github.com/gardener/gardener/pkg/component/kubernetes/apiserver/constants"
	"github.com/gardener/gardener/pkg/controllerutils"
	"github.com/gardener/gardener/pkg/utils/kubernetes/health"
)

const (
	kubernetesServiceName = "kubernetes"
	httpsPortName         = "https"
	managedByLabelValue   = "gardener-resource-manager.gardener.cloud"
)

// Reconciler reconciles the default/kubernetes Endpoints and EndpointSlice in the target cluster
// based on the ready kube-apiserver pods running in the source cluster.
type Reconciler struct {
	SourceClient    client.Client
	TargetClient    client.Client
	SourceNamespace string
}

type apiServerEndpoint struct {
	ip          netip.Addr
	port        int32
	addressType discoveryv1.AddressType
}

// Reconcile synchronizes the target cluster's default/kubernetes Endpoints and EndpointSlice
// from the ready kube-apiserver pods in the source cluster.
func (r *Reconciler) Reconcile(ctx context.Context, _ reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	if r.SourceNamespace == "" {
		return reconcile.Result{}, fmt.Errorf("source namespace must be configured")
	}

	podList := &corev1.PodList{}
	if err := r.SourceClient.List(ctx, podList, client.InNamespace(r.SourceNamespace), client.MatchingLabels(KubeAPIServerPodLabels)); err != nil {
		return reconcile.Result{}, fmt.Errorf("failed listing kube-apiserver pods: %w", err)
	}

	var (
		readyPodCount              int
		externalReconcilerPodCount int
		endpointSet                = make(map[apiServerEndpoint]struct{})
	)

	for i := range podList.Items {
		pod := &podList.Items[i]
		if pod.DeletionTimestamp != nil || !health.IsPodReady(pod) {
			continue
		}
		readyPodCount++

		if !hasDisabledBuiltinEndpointReconciler(pod) {
			continue
		}
		externalReconcilerPodCount++

		ep, err := extractAPIServerEndpoint(pod)
		if err != nil {
			log.Error(err, "Failed extracting advertise endpoint from ready kube-apiserver pod", "pod", client.ObjectKeyFromObject(pod))
			continue
		}
		endpointSet[ep] = struct{}{}
	}

	if readyPodCount > 0 && externalReconcilerPodCount == 0 {
		log.Info("Ready kube-apiserver pods do not have --endpoint-reconciler-type=none configured (built-in endpoint reconciler is active); skipping external endpoint reconciliation", "readyPods", readyPodCount)
		return reconcile.Result{}, nil
	}

	if externalReconcilerPodCount > 0 && len(endpointSet) == 0 {
		return reconcile.Result{}, fmt.Errorf("found %d ready kube-apiserver pod(s) with --endpoint-reconciler-type=none, but none has a valid --advertise-address flag", externalReconcilerPodCount)
	}

	endpoints := make([]apiServerEndpoint, 0, len(endpointSet))
	for ep := range endpointSet {
		endpoints = append(endpoints, ep)
	}
	slices.SortFunc(endpoints, func(a, b apiServerEndpoint) int {
		if c := cmp.Compare(a.port, b.port); c != 0 {
			return c
		}
		return a.ip.Compare(b.ip)
	})

	// Reconcile both Endpoints and EndpointSlice for default/kubernetes:
	// - Endpoints must still be reconciled because default/kubernetes has no selector and legacy consumers (including
	//   Gardener's networkpolicy controller on ManagedSeeds) still read core/v1 Endpoints directly.
	// - kube-controller-manager's endpointslicemirroring-controller skips default/kubernetes (and we set skip-mirror
	//   anyway), so EndpointSlice must be reconciled directly for kube-proxy/CNIs.
	if err := r.reconcileEndpoints(ctx, endpoints); err != nil {
		return reconcile.Result{}, err
	}
	if err := r.reconcileEndpointSlice(ctx, log, endpoints); err != nil {
		return reconcile.Result{}, err
	}

	return reconcile.Result{}, nil
}

func (r *Reconciler) reconcileEndpoints(ctx context.Context, endpoints []apiServerEndpoint) error {
	obj := &corev1.Endpoints{ObjectMeta: metav1.ObjectMeta{Namespace: corev1.NamespaceDefault, Name: kubernetesServiceName}}
	if _, err := controllerutils.GetAndCreateOrMergePatch(ctx, r.TargetClient, obj, func() error {
		metav1.SetMetaDataLabel(&obj.ObjectMeta, discoveryv1.LabelSkipMirror, "true")
		obj.Subsets = buildEndpointSubsets(endpoints)
		return nil
	}); err != nil {
		return fmt.Errorf("failed reconciling Endpoints %s: %w", kubernetesObjectKey, err)
	}

	return nil
}

func (r *Reconciler) reconcileEndpointSlice(ctx context.Context, log logr.Logger, endpoints []apiServerEndpoint) error {
	existing := &discoveryv1.EndpointSlice{}
	err := r.TargetClient.Get(ctx, kubernetesObjectKey, existing)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("failed getting EndpointSlice %s: %w", kubernetesObjectKey, err)
	}
	exists := err == nil

	if len(endpoints) == 0 {
		if !exists {
			return nil
		}

		before := existing.DeepCopy()
		setEndpointSliceLabels(existing)
		existing.Endpoints = nil
		existing.Ports = nil
		if apiequality.Semantic.DeepEqual(before, existing) {
			return nil
		}
		if err := r.TargetClient.Patch(ctx, existing, client.MergeFrom(before)); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("failed clearing EndpointSlice %s: %w", kubernetesObjectKey, err)
		}
		return nil
	}

	desiredAddressType := selectAddressType(endpoints, exists, existing.AddressType)
	desiredEndpoints, desiredPorts := buildEndpointSliceSpec(endpoints, desiredAddressType)

	if exists && existing.AddressType != desiredAddressType {
		log.Info("Recreating EndpointSlice due to AddressType change",
			"endpointSlice", kubernetesObjectKey,
			"oldAddressType", existing.AddressType,
			"newAddressType", desiredAddressType,
		)
		if err := r.TargetClient.Delete(ctx, existing); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("failed deleting EndpointSlice %s: %w", kubernetesObjectKey, err)
		}
	}

	endpointSlice := &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Namespace: corev1.NamespaceDefault, Name: kubernetesServiceName}}
	if _, err := controllerutils.GetAndCreateOrMergePatch(ctx, r.TargetClient, endpointSlice, func() error {
		setEndpointSliceLabels(endpointSlice)
		endpointSlice.AddressType = desiredAddressType
		endpointSlice.Endpoints = desiredEndpoints
		endpointSlice.Ports = desiredPorts
		return nil
	}); err != nil {
		return fmt.Errorf("failed reconciling EndpointSlice %s: %w", kubernetesObjectKey, err)
	}

	return nil
}

func setEndpointSliceLabels(endpointSlice *discoveryv1.EndpointSlice) {
	metav1.SetMetaDataLabel(&endpointSlice.ObjectMeta, discoveryv1.LabelServiceName, kubernetesServiceName)
	metav1.SetMetaDataLabel(&endpointSlice.ObjectMeta, discoveryv1.LabelManagedBy, managedByLabelValue)
}

func kubeAPIServerContainer(pod *corev1.Pod) *corev1.Container {
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == v1beta1constants.DeploymentNameKubeAPIServer {
			return &pod.Spec.Containers[i]
		}
	}
	return nil
}

func hasDisabledBuiltinEndpointReconciler(pod *corev1.Pod) bool {
	container := kubeAPIServerContainer(pod)
	if container == nil {
		return false
	}
	reconcilerType, ok := getFlagValue(container.Args, "--endpoint-reconciler-type")
	return ok && reconcilerType == "none"
}

func extractAPIServerEndpoint(pod *corev1.Pod) (apiServerEndpoint, error) {
	container := kubeAPIServerContainer(pod)
	if container == nil {
		return apiServerEndpoint{}, fmt.Errorf("container %q not found", v1beta1constants.DeploymentNameKubeAPIServer)
	}

	advertiseAddress, ok := getFlagValue(container.Args, "--advertise-address")
	if !ok || advertiseAddress == "" {
		return apiServerEndpoint{}, fmt.Errorf("--advertise-address flag is missing or empty")
	}

	ip, err := netip.ParseAddr(advertiseAddress)
	if err != nil {
		return apiServerEndpoint{}, fmt.Errorf("invalid --advertise-address %q: %w", advertiseAddress, err)
	}
	ip = ip.Unmap()

	var port int32 = kubeapiserverconstants.Port
	if portStr, ok := getFlagValue(container.Args, "--secure-port"); ok && portStr != "" {
		parsedPort, err := strconv.ParseInt(portStr, 10, 32)
		if err != nil || parsedPort < 1 || parsedPort > 65535 {
			return apiServerEndpoint{}, fmt.Errorf("invalid --secure-port %q", portStr)
		}
		port = int32(parsedPort)
	}

	addressType := discoveryv1.AddressTypeIPv6
	if ip.Is4() {
		addressType = discoveryv1.AddressTypeIPv4
	}

	return apiServerEndpoint{
		ip:          ip,
		port:        port,
		addressType: addressType,
	}, nil
}

func getFlagValue(args []string, flag string) (string, bool) {
	var (
		prefix = flag + "="
		value  string
		found  bool
	)
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		if v, ok := strings.CutPrefix(args[i], prefix); ok {
			value, found = v, true
			continue
		}
		if args[i] == flag && i+1 < len(args) {
			value, found = args[i+1], true
			i++
		}
	}
	return value, found
}

func buildEndpointSubsets(endpoints []apiServerEndpoint) []corev1.EndpointSubset {
	if len(endpoints) == 0 {
		return nil
	}

	var subsets []corev1.EndpointSubset
	for _, ep := range endpoints {
		if len(subsets) == 0 || subsets[len(subsets)-1].Ports[0].Port != ep.port {
			subsets = append(subsets, corev1.EndpointSubset{
				Ports: []corev1.EndpointPort{{
					Name:     httpsPortName,
					Port:     ep.port,
					Protocol: corev1.ProtocolTCP,
				}},
			})
		}
		subsets[len(subsets)-1].Addresses = append(subsets[len(subsets)-1].Addresses, corev1.EndpointAddress{
			IP: ep.ip.String(),
		})
	}

	return subsets
}

func selectAddressType(endpoints []apiServerEndpoint, exists bool, existingAddressType discoveryv1.AddressType) discoveryv1.AddressType {
	if exists {
		for _, ep := range endpoints {
			if ep.addressType == existingAddressType {
				return existingAddressType
			}
		}
	}
	return endpoints[0].addressType
}

func buildEndpointSliceSpec(endpoints []apiServerEndpoint, addressType discoveryv1.AddressType) ([]discoveryv1.Endpoint, []discoveryv1.EndpointPort) {
	var (
		sliceEndpoints []discoveryv1.Endpoint
		seenAddresses  = sets.New[string]()
		seenPorts      = sets.New[int32]()
		slicePorts     []discoveryv1.EndpointPort
	)

	for _, ep := range endpoints {
		if ep.addressType != addressType {
			continue
		}

		ipStr := ep.ip.String()
		if !seenAddresses.Has(ipStr) {
			seenAddresses.Insert(ipStr)
			sliceEndpoints = append(sliceEndpoints, discoveryv1.Endpoint{
				Addresses: []string{ipStr},
				Conditions: discoveryv1.EndpointConditions{
					Ready: new(true),
				},
			})
		}

		if !seenPorts.Has(ep.port) {
			seenPorts.Insert(ep.port)
			slicePorts = append(slicePorts, discoveryv1.EndpointPort{
				Name:     new(httpsPortName),
				Port:     new(ep.port),
				Protocol: new(corev1.ProtocolTCP),
			})
		}
	}

	return sliceEndpoints, slicePorts
}
