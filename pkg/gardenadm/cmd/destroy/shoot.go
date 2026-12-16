// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package destroy

import (
	"context"
	"fmt"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/extensions"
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
// Shoot in the Cluster resource with the given name. This is either the Cluster of the running self-hosted shoot cluster
// (kube-system), or the Cluster in the bootstrap cluster that a previous run of `gardenadm destroy` reconciled. The Shoot
// in the config directory is the one used for `gardenadm bootstrap`, which is outdated as soon as the shoot cluster has
// been changed (e.g., Kubernetes or machine image version updates, credentials rotation, new worker pools). Restoring the
// Worker with an outdated Shoot changes the MachineClasses of the machines, so that machine-controller-manager rolls the
// machines instead of only deleting them.
func currentShootFromCluster(ctx context.Context, c client.Reader, clusterName string, shoot *gardencorev1beta1.Shoot) (*gardencorev1beta1.Shoot, error) {
	cluster, err := extensions.GetCluster(ctx, c, clusterName)
	if err != nil {
		return nil, fmt.Errorf("failed reading Cluster %q: %w", clusterName, err)
	}
	if cluster.Shoot == nil {
		return nil, fmt.Errorf("cluster %q doesn't contain a Shoot", clusterName)
	}
	if cluster.Shoot.Name != shoot.Name {
		return nil, fmt.Errorf("cluster %q belongs to Shoot %q, but the config directory contains Shoot %q: "+
			"check the kubeconfigs and --config-dir", clusterName, cluster.Shoot.Name, shoot.Name)
	}

	current := shoot.DeepCopy()
	current.Spec = cluster.Shoot.Spec
	current.Status.Credentials = cluster.Shoot.Status.Credentials
	return current, nil
}

// readDNSRecordsAndExposure adds the API server's DNSRecords and the SelfHostedShootExposure of the self-hosted shoot
// cluster to the given ShootState, including their specs. The specs (record types and values, endpoints) are not part of
// the ShootState computed from the shoot cluster, but are required for restoring these objects in the bootstrap cluster
// before deleting them.
func readDNSRecordsAndExposure(ctx context.Context, c client.Reader, shoot *gardencorev1beta1.Shoot, shootState *gardencorev1beta1.ShootState) error {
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

		if err := setExtensionSpec(shootState, extensionsv1alpha1.DNSRecordResource, name, dnsRecord.Spec); err != nil {
			return err
		}
		addExtension(shootState, extensionsv1alpha1.DNSRecordResource, name)
	}

	exposure := &extensionsv1alpha1.SelfHostedShootExposure{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceSystem, Name: shoot.Name}, exposure); err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		return fmt.Errorf("failed reading SelfHostedShootExposure %s from the shoot cluster: %w", shoot.Name, err)
	}
	if err := setExtensionSpec(shootState, extensionsv1alpha1.SelfHostedShootExposureResource, shoot.Name, exposure.Spec); err != nil {
		return err
	}
	addExtension(shootState, extensionsv1alpha1.SelfHostedShootExposureResource, shoot.Name)

	return nil
}

// removeNodeLabelsFromMachineState removes the node label from the Machines in the machine state of the ShootState.
// machine-controller-manager runs without a target cluster in the bootstrap cluster, but still looks up the Node of
// Machines with a node label, which fails (it panics because it has no Node lister). The node label is not needed for
// deleting the machines.
// TODO(odise): Remove this function once https://github.com/gardener/machine-controller-manager/issues/1214 is fixed.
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
