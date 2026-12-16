// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package reference_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	. "github.com/gardener/gardener/pkg/operator/controller/garden/reference"
)

var _ = Describe("Add", func() {
	Describe("#Predicate", func() {
		var garden *operatorv1alpha1.Garden

		BeforeEach(func() {
			garden = &operatorv1alpha1.Garden{
				Spec: operatorv1alpha1.GardenSpec{
					DNS: &operatorv1alpha1.DNSManagement{
						Providers: []operatorv1alpha1.DNSProvider{
							{
								Name: "primary",
								Type: "test",
								SecretRef: &corev1.LocalObjectReference{
									Name: "secret-name",
								},
							},
						},
					},
					VirtualCluster: operatorv1alpha1.VirtualCluster{
						Kubernetes: operatorv1alpha1.Kubernetes{
							KubeAPIServer: &operatorv1alpha1.KubeAPIServerConfig{
								KubeAPIServerConfig: &gardencorev1beta1.KubeAPIServerConfig{},
							},
						},
						Gardener: operatorv1alpha1.Gardener{
							APIServer: &operatorv1alpha1.GardenerAPIServerConfig{},
						},
					},
				},
			}
		})

		It("should return false because new object is no garden", func() {
			Expect(Predicate(nil, nil)).To(BeFalse())
		})

		It("should return false because old object is no garden", func() {
			Expect(Predicate(nil, garden)).To(BeFalse())
		})

		It("should return false because there is no ref change", func() {
			Expect(Predicate(garden, garden)).To(BeFalse())
		})

		It("should return true because the kube-apiserver audit policy field changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.AuditConfig = &gardencorev1beta1.AuditConfig{AuditPolicy: &gardencorev1beta1.AuditPolicy{ConfigMapRef: &corev1.ObjectReference{Name: "audit-policy"}}}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the gardener-apiserver audit policy field changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Gardener.APIServer.AuditConfig = &gardencorev1beta1.AuditConfig{AuditPolicy: &gardencorev1beta1.AuditPolicy{ConfigMapRef: &corev1.ObjectReference{Name: "audit-policy"}}}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the kube-apiserver audit webhook secret field changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.AuditWebhook = &operatorv1alpha1.AuditWebhook{KubeconfigSecretName: "webhook-secret"}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the gardener-apiserver audit webhook secret field changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Gardener.APIServer.AuditWebhook = &operatorv1alpha1.AuditWebhook{KubeconfigSecretName: "webhook-secret"}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the ETCD backup secret field changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.ETCD = &operatorv1alpha1.ETCD{Main: &operatorv1alpha1.ETCDMain{Backup: &operatorv1alpha1.Backup{SecretRef: &corev1.LocalObjectReference{Name: "secret-name"}}}}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the DNS secret field changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.DNS.Providers[0].SecretRef.Name = "secret-name2"
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the ETCD backup credentials changed to a ServiceAccountExternalIdentity", func() {
			garden.Spec.VirtualCluster.ETCD = &operatorv1alpha1.ETCD{Main: &operatorv1alpha1.ETCDMain{Backup: &operatorv1alpha1.Backup{SecretRef: &corev1.LocalObjectReference{Name: "secret-name"}}}}
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.ETCD.Main.Backup.SecretRef = nil
			garden.Spec.VirtualCluster.ETCD.Main.Backup.CredentialsRef = &autoscalingv1.CrossVersionObjectReference{APIVersion: "operator.gardener.cloud/v1alpha1", Kind: "ServiceAccountExternalIdentity", Name: "secret-name"}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the DNS credentials changed to a ServiceAccountExternalIdentity", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.DNS.Providers[0].SecretRef = nil
			garden.Spec.DNS.Providers[0].CredentialsRef = &autoscalingv1.CrossVersionObjectReference{APIVersion: "operator.gardener.cloud/v1alpha1", Kind: "ServiceAccountExternalIdentity", Name: "secret-name"}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the credentials of a DNS provider with a duplicate name changed", func() {
			garden.Spec.DNS.Providers = append(garden.Spec.DNS.Providers, operatorv1alpha1.DNSProvider{Name: "primary", Type: "test", SecretRef: &corev1.LocalObjectReference{Name: "secret-name2"}})
			oldGarden := garden.DeepCopy()
			garden.Spec.DNS.Providers[0].SecretRef.Name = "secret-name3"
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return false because credentialsRef was defaulted from secretRef", func() {
			garden.Spec.VirtualCluster.ETCD = &operatorv1alpha1.ETCD{Main: &operatorv1alpha1.ETCDMain{Backup: &operatorv1alpha1.Backup{SecretRef: &corev1.LocalObjectReference{Name: "backup-secret"}}}}
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.ETCD.Main.Backup.CredentialsRef = &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "backup-secret"}
			garden.Spec.DNS.Providers[0].CredentialsRef = &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "secret-name"}
			Expect(Predicate(oldGarden, garden)).To(BeFalse())
		})

		It("should return true because the DNS section has been deleted", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.DNS = nil
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the SNI secret field changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.SNI = &operatorv1alpha1.SNI{SecretName: new("secret-sni")}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the authentication webhook secret field changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.Authentication = &operatorv1alpha1.Authentication{Webhook: &operatorv1alpha1.AuthenticationWebhook{KubeconfigSecretName: "auth-secret"}}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the kube-apiserver structured authentication config map changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.StructuredAuthentication = &gardencorev1beta1.StructuredAuthentication{ConfigMapName: "foo"}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the kube-apiserver structured authorization configmap changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.StructuredAuthorization = &gardencorev1beta1.StructuredAuthorization{ConfigMapName: "bar"}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the kube-apiserver structured authorization kubeconfig secret fields changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.StructuredAuthorization = &gardencorev1beta1.StructuredAuthorization{Kubeconfigs: []gardencorev1beta1.AuthorizerKubeconfigReference{{SecretName: "foo"}}}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the kube-apiserver admission plugin secret fields changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.AdmissionPlugins = []gardencorev1beta1.AdmissionPlugin{{KubeconfigSecretName: new("foo")}}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the gardener-apiserver admission plugin secret fields changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.VirtualCluster.Gardener.APIServer.AdmissionPlugins = []gardencorev1beta1.AdmissionPlugin{{KubeconfigSecretName: new("foo")}}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})

		It("should return true because the resource references changed", func() {
			oldGarden := garden.DeepCopy()
			garden.Spec.Resources = []gardencorev1beta1.NamedResourceReference{
				{
					Name: "foo",
					ResourceRef: autoscalingv1.CrossVersionObjectReference{
						APIVersion: "v1",
						Kind:       "Secret",
						Name:       "bar",
					},
				},
			}
			Expect(Predicate(oldGarden, garden)).To(BeTrue())
		})
	})
})
