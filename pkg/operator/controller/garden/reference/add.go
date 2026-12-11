// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package reference

import (
	"slices"

	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	"github.com/gardener/gardener/pkg/controller/reference"
)

// AddToManager adds the garden-reference controller to the given manager.
func AddToManager(mgr manager.Manager, gardenNamespace string) error {
	return (&reference.Reconciler{
		ConcurrentSyncs:             new(int32(1)),
		NewObjectFunc:               func() client.Object { return &operatorv1alpha1.Garden{} },
		NewObjectListFunc:           func() client.ObjectList { return &operatorv1alpha1.GardenList{} },
		GetNamespace:                func(client.Object) string { return gardenNamespace },
		GetReferencedSecretNames:    getReferencedSecretNames,
		GetReferencedConfigMapNames: getReferencedConfigMapNames,
		GetReferencedServiceAccountExternalIdentityNames: getReferencedServiceAccountExternalIdentityNames,
		ReferenceChangedPredicate:                        Predicate,
	}).AddToManager(mgr, "garden")
}

// Predicate is a predicate function for checking whether a reference changed in the Garden specification.
func Predicate(oldObj, newObj client.Object) bool {
	newGarden, ok := newObj.(*operatorv1alpha1.Garden)
	if !ok {
		return false
	}

	oldGarden, ok := oldObj.(*operatorv1alpha1.Garden)
	if !ok {
		return false
	}

	return kubeAPIServerAuditPolicyConfigMapChanged(oldGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer, newGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer) ||
		gardenerAPIServerAuditPolicyConfigMapChanged(oldGarden.Spec.VirtualCluster.Gardener.APIServer, newGarden.Spec.VirtualCluster.Gardener.APIServer) ||
		etcdBackupCredentialsChanged(oldGarden.Spec.VirtualCluster.ETCD, newGarden.Spec.VirtualCluster.ETCD) ||
		dnsCredentialsChanged(oldGarden.Spec.DNS, newGarden.Spec.DNS) ||
		authenticationWebhookSecretChanged(oldGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer, newGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer) ||
		sniSecretChanged(oldGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer, newGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer) ||
		kubeAPIServerAuditWebhookSecretChanged(oldGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer, newGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer) ||
		gardenerAPIServerAuditWebhookSecretChanged(oldGarden.Spec.VirtualCluster.Gardener.APIServer, newGarden.Spec.VirtualCluster.Gardener.APIServer) ||
		kubeAPIServerAdmissionPluginSecretsChanged(oldGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer, newGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer) ||
		gardenerAPIServerAdmissionPluginSecretChanged(oldGarden.Spec.VirtualCluster.Gardener.APIServer, newGarden.Spec.VirtualCluster.Gardener.APIServer) ||
		kubeAPIServerStructuredAuthenticationConfigMapChanged(oldGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer, newGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer) ||
		kubeAPIServerStructuredAuthorizationConfigMapChanged(oldGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer, newGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer) ||
		kubeAPIServerStructuredAuthorizationSecretsChanged(oldGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer, newGarden.Spec.VirtualCluster.Kubernetes.KubeAPIServer) ||
		resourceReferencesChanged(oldGarden.Spec.Resources, newGarden.Spec.Resources)
}

func kubeAPIServerAuditPolicyConfigMapChanged(oldKubeAPIServer, newKubeAPIServer *operatorv1alpha1.KubeAPIServerConfig) bool {
	var oldConfigMap, newConfigMap string

	if oldKubeAPIServer != nil && oldKubeAPIServer.AuditConfig != nil && oldKubeAPIServer.AuditConfig.AuditPolicy != nil && oldKubeAPIServer.AuditConfig.AuditPolicy.ConfigMapRef != nil {
		oldConfigMap = oldKubeAPIServer.AuditConfig.AuditPolicy.ConfigMapRef.Name
	}
	if newKubeAPIServer != nil && newKubeAPIServer.AuditConfig != nil && newKubeAPIServer.AuditConfig.AuditPolicy != nil && newKubeAPIServer.AuditConfig.AuditPolicy.ConfigMapRef != nil {
		newConfigMap = newKubeAPIServer.AuditConfig.AuditPolicy.ConfigMapRef.Name
	}

	return oldConfigMap != newConfigMap
}

func gardenerAPIServerAuditPolicyConfigMapChanged(oldGardenerAPIServer, newGardenerAPIServer *operatorv1alpha1.GardenerAPIServerConfig) bool {
	var oldConfigMap, newConfigMap string

	if oldGardenerAPIServer != nil && oldGardenerAPIServer.AuditConfig != nil && oldGardenerAPIServer.AuditConfig.AuditPolicy != nil && oldGardenerAPIServer.AuditConfig.AuditPolicy.ConfigMapRef != nil {
		oldConfigMap = oldGardenerAPIServer.AuditConfig.AuditPolicy.ConfigMapRef.Name
	}
	if newGardenerAPIServer != nil && newGardenerAPIServer.AuditConfig != nil && newGardenerAPIServer.AuditConfig.AuditPolicy != nil && newGardenerAPIServer.AuditConfig.AuditPolicy.ConfigMapRef != nil {
		newConfigMap = newGardenerAPIServer.AuditConfig.AuditPolicy.ConfigMapRef.Name
	}

	return oldConfigMap != newConfigMap
}

// credentials contains the names of the objects referenced as credentials.
type credentials struct {
	secretName                         string
	serviceAccountExternalIdentityName string
}

func referencedCredentials(secretRef *corev1.LocalObjectReference, credentialsRef *autoscalingv1.CrossVersionObjectReference) credentials {
	// The deprecated `secretRef` is considered as long as `credentialsRef` is unset, i.e., for objects which have not
	// been defaulted yet.
	if credentialsRef == nil {
		if secretRef == nil {
			return credentials{}
		}
		return credentials{secretName: secretRef.Name}
	}

	if credentialsRef.APIVersion == operatorv1alpha1.SchemeGroupVersion.String() && credentialsRef.Kind == "ServiceAccountExternalIdentity" {
		return credentials{serviceAccountExternalIdentityName: credentialsRef.Name}
	}
	return credentials{secretName: credentialsRef.Name}
}

func etcdBackupCredentials(etcd *operatorv1alpha1.ETCD) credentials {
	if etcd == nil || etcd.Main == nil || etcd.Main.Backup == nil {
		return credentials{}
	}
	return referencedCredentials(etcd.Main.Backup.SecretRef, etcd.Main.Backup.CredentialsRef)
}

func dnsCredentials(dns *operatorv1alpha1.DNSManagement) []credentials {
	var out []credentials
	if dns != nil {
		for _, provider := range dns.Providers {
			out = append(out, referencedCredentials(provider.SecretRef, provider.CredentialsRef))
		}
	}
	return out
}

func gardenCredentials(garden *operatorv1alpha1.Garden) []credentials {
	return append([]credentials{etcdBackupCredentials(garden.Spec.VirtualCluster.ETCD)}, dnsCredentials(garden.Spec.DNS)...)
}

func etcdBackupCredentialsChanged(oldETCD, newETCD *operatorv1alpha1.ETCD) bool {
	return etcdBackupCredentials(oldETCD) != etcdBackupCredentials(newETCD)
}

func dnsCredentialsChanged(oldDNS, newDNS *operatorv1alpha1.DNSManagement) bool {
	return !slices.Equal(dnsCredentials(oldDNS), dnsCredentials(newDNS))
}

func authenticationWebhookSecretChanged(oldKubeAPIServer, newKubeAPIServer *operatorv1alpha1.KubeAPIServerConfig) bool {
	var oldSecret, newSecret string

	if oldKubeAPIServer != nil && oldKubeAPIServer.Authentication != nil && oldKubeAPIServer.Authentication.Webhook != nil {
		oldSecret = oldKubeAPIServer.Authentication.Webhook.KubeconfigSecretName
	}

	if newKubeAPIServer != nil && newKubeAPIServer.Authentication != nil && newKubeAPIServer.Authentication.Webhook != nil {
		newSecret = newKubeAPIServer.Authentication.Webhook.KubeconfigSecretName
	}

	return oldSecret != newSecret
}

func sniSecretChanged(oldKubeAPIServer, newKubeAPIServer *operatorv1alpha1.KubeAPIServerConfig) bool {
	var oldSecret, newSecret *string

	if oldKubeAPIServer != nil && oldKubeAPIServer.SNI != nil {
		oldSecret = oldKubeAPIServer.SNI.SecretName
	}

	if newKubeAPIServer != nil && newKubeAPIServer.SNI != nil {
		newSecret = newKubeAPIServer.SNI.SecretName
	}

	return !apiequality.Semantic.DeepEqual(oldSecret, newSecret)
}

func kubeAPIServerAuditWebhookSecretChanged(oldKubeAPIServer, newKubeAPIServer *operatorv1alpha1.KubeAPIServerConfig) bool {
	var oldSecret, newSecret string

	if oldKubeAPIServer != nil && oldKubeAPIServer.AuditWebhook != nil {
		oldSecret = oldKubeAPIServer.AuditWebhook.KubeconfigSecretName
	}
	if newKubeAPIServer != nil && newKubeAPIServer.AuditWebhook != nil {
		newSecret = newKubeAPIServer.AuditWebhook.KubeconfigSecretName
	}

	return oldSecret != newSecret
}

func gardenerAPIServerAuditWebhookSecretChanged(oldGardenerAPIServer, newGardenerAPIServer *operatorv1alpha1.GardenerAPIServerConfig) bool {
	var oldSecret, newSecret string

	if oldGardenerAPIServer != nil && oldGardenerAPIServer.AuditWebhook != nil {
		oldSecret = oldGardenerAPIServer.AuditWebhook.KubeconfigSecretName
	}
	if newGardenerAPIServer != nil && newGardenerAPIServer.AuditWebhook != nil {
		newSecret = newGardenerAPIServer.AuditWebhook.KubeconfigSecretName
	}

	return oldSecret != newSecret
}

func kubeAPIServerStructuredAuthenticationConfigMapChanged(oldKubeAPIServer, newKubeAPIServer *operatorv1alpha1.KubeAPIServerConfig) bool {
	var oldConfigMap, newConfigMap string

	if oldKubeAPIServer != nil {
		oldConfigMap = v1beta1helper.GetShootAuthenticationConfigurationConfigMapName(oldKubeAPIServer.KubeAPIServerConfig)
	}
	if newKubeAPIServer != nil {
		newConfigMap = v1beta1helper.GetShootAuthenticationConfigurationConfigMapName(newKubeAPIServer.KubeAPIServerConfig)
	}

	return oldConfigMap != newConfigMap
}

func kubeAPIServerStructuredAuthorizationConfigMapChanged(oldKubeAPIServer, newKubeAPIServer *operatorv1alpha1.KubeAPIServerConfig) bool {
	var oldConfigMap, newConfigMap string

	if oldKubeAPIServer != nil {
		oldConfigMap = v1beta1helper.GetShootAuthorizationConfigurationConfigMapName(oldKubeAPIServer.KubeAPIServerConfig)
	}
	if newKubeAPIServer != nil {
		newConfigMap = v1beta1helper.GetShootAuthorizationConfigurationConfigMapName(newKubeAPIServer.KubeAPIServerConfig)
	}

	return oldConfigMap != newConfigMap
}

func kubeAPIServerStructuredAuthorizationSecretsChanged(oldKubeAPIServer, newKubeAPIServer *operatorv1alpha1.KubeAPIServerConfig) bool {
	oldSecrets, newSecrets := sets.Set[string]{}, sets.Set[string]{}

	if oldKubeAPIServer != nil && oldKubeAPIServer.StructuredAuthorization != nil {
		for _, plugin := range oldKubeAPIServer.StructuredAuthorization.Kubeconfigs {
			oldSecrets.Insert(plugin.SecretName)
		}
	}
	if newKubeAPIServer != nil && newKubeAPIServer.StructuredAuthorization != nil {
		for _, plugin := range newKubeAPIServer.StructuredAuthorization.Kubeconfigs {
			newSecrets.Insert(plugin.SecretName)
		}
	}

	return !oldSecrets.Equal(newSecrets)
}

func kubeAPIServerAdmissionPluginSecretsChanged(oldKubeAPIServer, newKubeAPIServer *operatorv1alpha1.KubeAPIServerConfig) bool {
	oldSecrets, newSecrets := sets.Set[string]{}, sets.Set[string]{}

	if oldKubeAPIServer != nil {
		for _, plugin := range oldKubeAPIServer.AdmissionPlugins {
			if plugin.KubeconfigSecretName != nil {
				oldSecrets.Insert(*plugin.KubeconfigSecretName)
			}
		}
	}
	if newKubeAPIServer != nil {
		for _, plugin := range newKubeAPIServer.AdmissionPlugins {
			if plugin.KubeconfigSecretName != nil {
				newSecrets.Insert(*plugin.KubeconfigSecretName)
			}
		}
	}

	return !oldSecrets.Equal(newSecrets)
}

func gardenerAPIServerAdmissionPluginSecretChanged(oldGardenerAPIServer, newGardenerAPIServer *operatorv1alpha1.GardenerAPIServerConfig) bool {
	oldSecrets, newSecrets := sets.Set[string]{}, sets.Set[string]{}

	if oldGardenerAPIServer != nil {
		for _, plugin := range oldGardenerAPIServer.AdmissionPlugins {
			if plugin.KubeconfigSecretName != nil {
				oldSecrets.Insert(*plugin.KubeconfigSecretName)
			}
		}
	}
	if newGardenerAPIServer != nil {
		for _, plugin := range newGardenerAPIServer.AdmissionPlugins {
			if plugin.KubeconfigSecretName != nil {
				newSecrets.Insert(*plugin.KubeconfigSecretName)
			}
		}
	}

	return !oldSecrets.Equal(newSecrets)
}

func getReferencedSecretNames(obj client.Object) []string {
	garden, ok := obj.(*operatorv1alpha1.Garden)
	if !ok {
		return nil
	}

	var (
		virtualCluster = garden.Spec.VirtualCluster
		out            []string
	)

	for _, c := range gardenCredentials(garden) {
		if c.secretName != "" {
			out = append(out, c.secretName)
		}
	}

	if virtualCluster.Kubernetes.KubeAPIServer != nil {
		for _, plugin := range virtualCluster.Kubernetes.KubeAPIServer.AdmissionPlugins {
			if plugin.KubeconfigSecretName != nil {
				out = append(out, *plugin.KubeconfigSecretName)
			}
		}

		if virtualCluster.Kubernetes.KubeAPIServer.StructuredAuthorization != nil {
			for _, kubeconfig := range virtualCluster.Kubernetes.KubeAPIServer.StructuredAuthorization.Kubeconfigs {
				out = append(out, kubeconfig.SecretName)
			}
		}

		if virtualCluster.Kubernetes.KubeAPIServer.Authentication != nil && virtualCluster.Kubernetes.KubeAPIServer.Authentication.Webhook != nil {
			out = append(out, virtualCluster.Kubernetes.KubeAPIServer.Authentication.Webhook.KubeconfigSecretName)
		}

		if virtualCluster.Kubernetes.KubeAPIServer.SNI != nil && virtualCluster.Kubernetes.KubeAPIServer.SNI.SecretName != nil {
			out = append(out, *virtualCluster.Kubernetes.KubeAPIServer.SNI.SecretName)
		}

		if virtualCluster.Kubernetes.KubeAPIServer.AuditWebhook != nil {
			out = append(out, virtualCluster.Kubernetes.KubeAPIServer.AuditWebhook.KubeconfigSecretName)
		}
	}

	if virtualCluster.Gardener.APIServer != nil {
		for _, plugin := range virtualCluster.Gardener.APIServer.AdmissionPlugins {
			if plugin.KubeconfigSecretName != nil {
				out = append(out, *plugin.KubeconfigSecretName)
			}
		}

		if virtualCluster.Gardener.APIServer.AuditWebhook != nil {
			out = append(out, virtualCluster.Gardener.APIServer.AuditWebhook.KubeconfigSecretName)
		}
	}

	for _, ref := range garden.Spec.Resources {
		if ref.ResourceRef.APIVersion == "v1" && ref.ResourceRef.Kind == "Secret" {
			out = append(out, ref.ResourceRef.Name)
		}
	}

	return out
}

func getReferencedConfigMapNames(obj client.Object) []string {
	garden, ok := obj.(*operatorv1alpha1.Garden)
	if !ok {
		return nil
	}

	var (
		virtualCluster = garden.Spec.VirtualCluster
		out            []string
	)

	if virtualCluster.Kubernetes.KubeAPIServer != nil {
		if virtualCluster.Kubernetes.KubeAPIServer.AuditConfig != nil && virtualCluster.Kubernetes.KubeAPIServer.AuditConfig.AuditPolicy != nil && virtualCluster.Kubernetes.KubeAPIServer.AuditConfig.AuditPolicy.ConfigMapRef != nil {
			out = append(out, virtualCluster.Kubernetes.KubeAPIServer.AuditConfig.AuditPolicy.ConfigMapRef.Name)
		}
		if configMapName := v1beta1helper.GetShootAuthenticationConfigurationConfigMapName(virtualCluster.Kubernetes.KubeAPIServer.KubeAPIServerConfig); configMapName != "" {
			out = append(out, configMapName)
		}
		if configMapName := v1beta1helper.GetShootAuthorizationConfigurationConfigMapName(virtualCluster.Kubernetes.KubeAPIServer.KubeAPIServerConfig); configMapName != "" {
			out = append(out, configMapName)
		}
	}

	if virtualCluster.Gardener.APIServer != nil && virtualCluster.Gardener.APIServer.AuditConfig != nil && virtualCluster.Gardener.APIServer.AuditConfig.AuditPolicy != nil && virtualCluster.Gardener.APIServer.AuditConfig.AuditPolicy.ConfigMapRef != nil {
		out = append(out, virtualCluster.Gardener.APIServer.AuditConfig.AuditPolicy.ConfigMapRef.Name)
	}

	for _, ref := range garden.Spec.Resources {
		if ref.ResourceRef.APIVersion == "v1" && ref.ResourceRef.Kind == "ConfigMap" {
			out = append(out, ref.ResourceRef.Name)
		}
	}

	return out
}

func resourceReferencesChanged(oldRefs, newRefs []gardencorev1beta1.NamedResourceReference) bool {
	return !v1beta1helper.ResourceReferencesEqual(oldRefs, newRefs)
}

func getReferencedServiceAccountExternalIdentityNames(obj client.Object) []string {
	garden, ok := obj.(*operatorv1alpha1.Garden)
	if !ok {
		return nil
	}

	var out []string
	for _, c := range gardenCredentials(garden) {
		if c.serviceAccountExternalIdentityName != "" {
			out = append(out, c.serviceAccountExternalIdentityName)
		}
	}

	return out
}
