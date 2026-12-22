// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist

import (
	"context"
	"fmt"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gardener/gardener/imagevector"
	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/component/networking/nodelocaldns"
	imagevectorutils "github.com/gardener/gardener/pkg/utils/imagevector"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
)

// DefaultNodeLocalDNS returns a deployer for the node-local-dns.
func (b *Botanist) DefaultNodeLocalDNS() (nodelocaldns.Interface, error) {
	if b.Shoot.IsWorkerless {
		return nil, nil
	}

	image, err := imagevector.Containers().FindImage(imagevector.ContainerImageNameNodeLocalDns, imagevectorutils.RuntimeVersion(b.ShootVersion()), imagevectorutils.TargetVersion(b.ShootVersion()))
	if err != nil {
		return nil, err
	}

	imageAlpine, err := imagevector.Containers().FindImage(imagevector.ContainerImageNameAlpineIptables, imagevectorutils.RuntimeVersion(b.ShootVersion()), imagevectorutils.TargetVersion(b.ShootVersion()))
	if err != nil {
		return nil, err
	}

	imageCorednsConfigAdapter, err := imagevector.Containers().FindImage(imagevector.ContainerImageNameCorednsConfigAdapter)
	if err != nil {
		return nil, err
	}

	return nodelocaldns.New(
		b.SeedClientSet.Client(),
		b.Shoot.ControlPlaneNamespace,
		nodelocaldns.Values{
			Image:                     image.String(),
			AlpineImage:               imageAlpine.String(),
			CorednsConfigAdapterImage: imageCorednsConfigAdapter.String(),
			VPAEnabled:                b.Shoot.WantsVerticalPodAutoscaler,
			Config:                    v1beta1helper.GetNodeLocalDNS(b.Shoot.GetInfo().Spec.SystemComponents),
			Workers:                   b.Shoot.GetInfo().Spec.Provider.Workers,
			KubeProxyConfig:           b.Shoot.GetInfo().Spec.Kubernetes.KubeProxy,
			Log:                       b.Logger,
		},
	), nil
}

// ReconcileNodeLocalDNS deploys or destroys the node-local-dns component depending on whether it is enabled for the Shoot.
func (b *Botanist) ReconcileNodeLocalDNS(ctx context.Context) error {
	// The node-local-dns interface cannot bind the kube-dns cluster IP since the interface
	// used for IPVS load-balancing already uses this address.
	clusterDNS := []string{"__PILLAR__CLUSTER__DNS__"}
	var dnsServers []string
	var coreDNS []string
	for _, ip := range b.Shoot.Networks.CoreDNS {
		coreDNS = append(coreDNS, ip.String())
	}
	if b.Shoot.ProxyMode() == gardencorev1beta1.ProxyModeIPVS {
		clusterDNS = coreDNS
	} else {
		dnsServers = coreDNS
	}

	b.Shoot.Components.SystemComponents.NodeLocalDNS.SetClusterDNS(clusterDNS)
	b.Shoot.Components.SystemComponents.NodeLocalDNS.SetDNSServers(dnsServers)
	b.Shoot.Components.SystemComponents.NodeLocalDNS.SetIPFamilies(b.Shoot.GetInfo().Spec.Networking.IPFamilies)
	b.Shoot.Components.SystemComponents.NodeLocalDNS.SetShootClientSet(b.ShootClientSet)
	if b.Shoot.NodeLocalDNSEnabled {
		poolNames, err := b.computeWorkerPoolNamesForNodeLocalDNS(ctx)
		if err != nil {
			return err
		}
		b.Shoot.Components.SystemComponents.NodeLocalDNS.SetWorkerPoolNames(poolNames)
		return b.Shoot.Components.SystemComponents.NodeLocalDNS.Deploy(ctx)
	}

	kubeProxyConfig := b.Shoot.GetInfo().Spec.Kubernetes.KubeProxy
	if stillDesired, err := b.isNodeLocalDNSStillDesired(ctx); err != nil {
		return err
	} else if stillDesired && v1beta1helper.IsKubeProxyIPVSMode(kubeProxyConfig) {
		// Leave NodeLocalDNS components in the cluster until all nodes have been rolled
		return nil
	}

	return b.Shoot.Components.SystemComponents.NodeLocalDNS.Destroy(ctx)
}

// isNodeLocalDNSStillDesired indicates whether any node still requires node-local-dns components.
func (b *Botanist) isNodeLocalDNSStillDesired(ctx context.Context) (bool, error) {
	return kubernetesutils.ResourcesExist(ctx, b.ShootClientSet.Client(), &corev1.NodeList{}, b.ShootClientSet.Client().Scheme(), client.MatchingLabels{
		v1beta1constants.LabelNodeLocalDNS: strconv.FormatBool(true),
	})
}

// computeWorkerPoolNamesForNodeLocalDNS returns the configured worker pool names augmented by names of pools that no
// longer appear in the shoot spec but for which nodes still exist (e.g. after a worker pool has been renamed). This
// ensures that the corresponding node-local-dns DaemonSets are kept around until the old nodes have been drained,
// preventing DNS outages on those nodes.
func (b *Botanist) computeWorkerPoolNamesForNodeLocalDNS(ctx context.Context) ([]string, error) {
	pools := sets.New[string]()
	for _, w := range b.Shoot.GetInfo().Spec.Provider.Workers {
		pools.Insert(w.Name)
	}

	nodeList := &metav1.PartialObjectMetadataList{}
	nodeList.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("NodeList"))
	if err := b.ShootClientSet.Client().List(ctx, nodeList); err != nil {
		return nil, fmt.Errorf("failed to list nodes for stale worker pool detection: %w", err)
	}

	for _, node := range nodeList.Items {
		poolName, ok := node.Labels[v1beta1constants.LabelWorkerPool]
		if !ok || poolName == "" {
			continue
		}
		pools.Insert(poolName)
	}

	return sets.List(pools), nil
}
