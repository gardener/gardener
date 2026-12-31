// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package garden

import (
	"context"
	"fmt"

	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
)

// Handler performs defaulting.
type Handler struct{}

// Default performs the defaulting.
func (h *Handler) Default(_ context.Context, obj runtime.Object) error {
	garden, ok := obj.(*operatorv1alpha1.Garden)
	if !ok {
		return fmt.Errorf("expected *operatorv1alpha1.Garden but got %T", obj)
	}

	if len(garden.Spec.RuntimeCluster.Networking.IPFamilies) == 0 {
		garden.Spec.RuntimeCluster.Networking.IPFamilies = []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv4}
	}

	if garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer == nil {
		garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer = &operatorv1alpha1.KubeAPIServerConfig{}
	}
	if garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.KubeAPIServerConfig == nil {
		garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.KubeAPIServerConfig = &gardencorev1beta1.KubeAPIServerConfig{}
	}

	gardencorev1beta1.SetDefaults_KubeAPIServerConfig(garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.KubeAPIServerConfig)

	if garden.Spec.VirtualCluster.Kubernetes.KubeControllerManager == nil {
		garden.Spec.VirtualCluster.Kubernetes.KubeControllerManager = &operatorv1alpha1.KubeControllerManagerConfig{}
	}
	if garden.Spec.VirtualCluster.Kubernetes.KubeControllerManager.KubeControllerManagerConfig == nil {
		garden.Spec.VirtualCluster.Kubernetes.KubeControllerManager.KubeControllerManagerConfig = &gardencorev1beta1.KubeControllerManagerConfig{}
	}

	if garden.Spec.VirtualCluster.Gardener.APIServer == nil {
		garden.Spec.VirtualCluster.Gardener.APIServer = &operatorv1alpha1.GardenerAPIServerConfig{}
	}
	if garden.Spec.VirtualCluster.Gardener.APIServer.EncryptionConfig == nil {
		garden.Spec.VirtualCluster.Gardener.APIServer.EncryptionConfig = &gardencorev1beta1.EncryptionConfig{}
	}
	if garden.Spec.VirtualCluster.Gardener.APIServer.EncryptionConfig.Provider.Type == nil {
		garden.Spec.VirtualCluster.Gardener.APIServer.EncryptionConfig.Provider.Type = garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.EncryptionConfig.Provider.Type
	}

	if garden.Spec.DNS != nil {
		for i, provider := range garden.Spec.DNS.Providers {
			garden.Spec.DNS.Providers[i].CredentialsRef = credentialsRefFromSecretRef(provider.SecretRef, provider.CredentialsRef)
		}
	}

	if garden.Spec.VirtualCluster.ETCD != nil && garden.Spec.VirtualCluster.ETCD.Main != nil && garden.Spec.VirtualCluster.ETCD.Main.Backup != nil {
		backup := garden.Spec.VirtualCluster.ETCD.Main.Backup
		backup.CredentialsRef = credentialsRefFromSecretRef(backup.SecretRef, backup.CredentialsRef)
	}

	return nil
}

func credentialsRefFromSecretRef(secretRef *corev1.LocalObjectReference, credentialsRef *autoscalingv1.CrossVersionObjectReference) *autoscalingv1.CrossVersionObjectReference {
	if credentialsRef != nil || secretRef == nil {
		return credentialsRef
	}

	return &autoscalingv1.CrossVersionObjectReference{
		APIVersion: corev1.SchemeGroupVersion.String(),
		Kind:       "Secret",
		Name:       secretRef.Name,
	}
}
