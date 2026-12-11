// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package destroy

import (
	"context"
	"fmt"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/extensions"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	"github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	shootpkg "github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	"github.com/gardener/gardener/pkg/utils/gardener/shootstate"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
)

// ensureNotSelfHostedShoot returns an error if the targeted cluster is a self-hosted shoot cluster, e.g., when the
// kubeconfig of the self-hosted shoot is passed as the bootstrap cluster's kubeconfig by mistake. Self-hosted shoot
// clusters run their control plane in the kube-system namespace, hence they have a Cluster resource with this name.
func ensureNotSelfHostedShoot(ctx context.Context, c client.Client) error {
	if err := c.Get(ctx, client.ObjectKey{Name: metav1.NamespaceSystem}, &extensionsv1alpha1.Cluster{}); err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		return fmt.Errorf("failed checking whether the targeted cluster is a self-hosted shoot cluster: %w", err)
	}

	return fmt.Errorf("the targeted cluster is a self-hosted shoot cluster (Cluster %q exists): "+
		"`gardenadm destroy` must target a bootstrap cluster, e.g., a new kind cluster", metav1.NamespaceSystem)
}

// stopMachineControllers scales down gardenlet, cluster-autoscaler, and machine-controller-manager in the self-hosted
// shoot cluster, so that they don't change or recreate the machines while the ShootState is computed and the machines
// are deleted. gardenlet (deployed by `gardenadm connect`) is stopped first, as its shoot reconciliation would scale up
// machine-controller-manager again, which would then replace the machines deleted by `gardenadm destroy` with new
// machines that are unknown to the ShootState. cluster-autoscaler is stopped before machine-controller-manager, as it
// changes the replicas of the MachineDeployments.
func stopMachineControllers(ctx context.Context, log logr.Logger, c client.Client) error {
	for _, name := range []string{
		v1beta1constants.DeploymentNameGardenlet,
		v1beta1constants.DeploymentNameClusterAutoscaler,
		v1beta1constants.DeploymentNameMachineControllerManager,
	} {
		key := client.ObjectKey{Namespace: metav1.NamespaceSystem, Name: name}

		if err := kubernetesutils.ScaleDeployment(ctx, c, key, 0); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return fmt.Errorf("failed scaling down deployment %s in the shoot cluster: %w", key, err)
		}

		log.Info("Waiting until deployment is scaled down in the shoot cluster", "deployment", key)
		if err := kubernetesutils.WaitUntilDeploymentScaledToDesiredReplicas(ctx, c, key, 0); err != nil {
			return fmt.Errorf("failed waiting for deployment %s in the shoot cluster to be scaled down: %w", key, err)
		}
	}

	return nil
}

// currentShootFromCluster returns a copy of the given Shoot with the spec and the credentials rotation status of the
// running self-hosted shoot cluster, read from its Cluster resource. The Shoot in the config directory is the one used
// for `gardenadm bootstrap`, which is outdated as soon as the shoot cluster has been changed (e.g., Kubernetes or machine
// image version updates, credentials rotation, new worker pools). Restoring the Worker with an outdated Shoot changes the
// MachineClasses of the machines, so that machine-controller-manager rolls the machines instead of only deleting them.
func currentShootFromCluster(ctx context.Context, c client.Reader, shoot *gardencorev1beta1.Shoot) (*gardencorev1beta1.Shoot, error) {
	cluster, err := extensions.GetCluster(ctx, c, metav1.NamespaceSystem)
	if err != nil {
		return nil, fmt.Errorf("failed reading Cluster %q from the shoot cluster: %w", metav1.NamespaceSystem, err)
	}
	if cluster.Shoot == nil {
		return nil, fmt.Errorf("cluster %q in the shoot cluster doesn't contain a Shoot", metav1.NamespaceSystem)
	}
	if cluster.Shoot.Name != shoot.Name {
		return nil, fmt.Errorf("the shoot cluster belongs to Shoot %q, but the config directory contains Shoot %q: "+
			"check --shoot-kubeconfig and --config-dir", cluster.Shoot.Name, shoot.Name)
	}

	current := shoot.DeepCopy()
	current.Spec = cluster.Shoot.Spec
	current.Status.Credentials = cluster.Shoot.Status.Credentials
	return current, nil
}

// readDNSRecordsAndExposure stores the record types and values of the API server's DNSRecords and the endpoints of the
// SelfHostedShootExposure of the self-hosted shoot cluster in the given state. They are not part of the ShootState, but
// are required for restoring these objects in the bootstrap cluster before deleting them.
func readDNSRecordsAndExposure(ctx context.Context, c client.Reader, shoot *gardencorev1beta1.Shoot, st *state) error {
	for _, name := range []string{
		shoot.Name + "-" + v1beta1constants.DNSRecordExternalName,
		shoot.Name + "-" + v1beta1constants.DNSRecordInternalName,
	} {
		dnsRecord := &extensionsv1alpha1.DNSRecord{}
		if err := c.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceSystem, Name: name}, dnsRecord); err != nil {
			if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
				continue
			}
			return fmt.Errorf("failed reading DNSRecord %s from the shoot cluster: %w", name, err)
		}

		if st.DNSRecords == nil {
			st.DNSRecords = make(map[string]dnsRecordValues)
		}
		st.DNSRecords[name] = dnsRecordValues{RecordType: dnsRecord.Spec.RecordType, Values: dnsRecord.Spec.Values}
	}

	exposure := &extensionsv1alpha1.SelfHostedShootExposure{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceSystem, Name: shoot.Name}, exposure); err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		return fmt.Errorf("failed reading SelfHostedShootExposure %s from the shoot cluster: %w", shoot.Name, err)
	}
	// Keep a non-nil slice to remember that the exposure exists, even if it has no endpoints.
	st.SelfHostedShootExposureEndpoints = append([]extensionsv1alpha1.ControlPlaneEndpoint{}, exposure.Spec.Endpoints...)

	return nil
}

// newShootCleanupBotanist returns a botanist for cleaning up the resources in the self-hosted shoot cluster with the
// same methods as in the deletion of hosted shoots (CleanWebhooks, CleanExtendedAPIs, CleanKubernetesResources). It only
// initializes the fields required by these methods. The cleanup skips the control plane components of the self-hosted
// shoot cluster in kube-system, garden, and the extension namespaces.
func newShootCleanupBotanist(log logr.Logger, shootClientSet kubernetes.Interface, shoot *gardencorev1beta1.Shoot) *botanist.Botanist {
	o := &operation.Operation{
		Logger: log,
		Clock:  clock.RealClock{},
		// The cleanup records its start time on the control plane namespace, which is kube-system in self-hosted shoots.
		SeedClientSet:       shootClientSet,
		SeedNamespaceObject: &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: metav1.NamespaceSystem}},
		ShootClientSet:      shootClientSet,
		Shoot:               &shootpkg.Shoot{ControlPlaneNamespace: metav1.NamespaceSystem},
	}
	o.Shoot.SetInfo(shoot.DeepCopy())

	return &botanist.Botanist{Operation: o}
}

// removeNodeLabelsFromMachineState removes the node label from the Machines in the machine state of the ShootState.
// machine-controller-manager runs without a target cluster in the bootstrap cluster, but still looks up the Node of
// Machines with a node label, which fails (it panics because it has no Node lister). The node label is not needed for
// deleting the machines.
func removeNodeLabelsFromMachineState(shootState *gardencorev1beta1.ShootState) error {
	for i, data := range shootState.Spec.Gardener {
		if data.Type != v1beta1constants.DataTypeMachineState {
			continue
		}

		machineState, err := shootstate.UnmarshalMachineState(data.Data.Raw)
		if err != nil {
			return fmt.Errorf("failed unmarshalling machine state: %w", err)
		}

		for _, machineDeploymentState := range machineState.MachineDeployments {
			for j := range machineDeploymentState.Machines {
				delete(machineDeploymentState.Machines[j].Labels, machinev1alpha1.NodeLabelKey)
			}
		}

		raw, err := shootstate.MarshalMachineState(machineState)
		if err != nil {
			return fmt.Errorf("failed marshalling machine state: %w", err)
		}
		shootState.Spec.Gardener[i].Data.Raw = raw
	}

	return nil
}
