// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package garden_test

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	. "github.com/gardener/gardener/pkg/operator/webhook/defaulting/garden"
)

var _ = Describe("Handler", func() {
	var (
		ctx     context.Context
		handler *Handler
		garden  *operatorv1alpha1.Garden
	)

	BeforeEach(func() {
		ctx = context.Background()
		handler = &Handler{}
		garden = &operatorv1alpha1.Garden{}
	})

	Describe("#Default", func() {
		var (
			defaultKubeAPIServerConfig   *operatorv1alpha1.KubeAPIServerConfig
			defaultGardenAPIServerConfig *operatorv1alpha1.GardenerAPIServerConfig
		)

		BeforeEach(func() {
			defaultKubeAPIServerConfig = &operatorv1alpha1.KubeAPIServerConfig{
				KubeAPIServerConfig: &gardencorev1beta1.KubeAPIServerConfig{
					Requests: &gardencorev1beta1.APIServerRequests{
						MaxNonMutatingInflight: new(int32(400)),
						MaxMutatingInflight:    new(int32(200)),
					},
					EventTTL: &metav1.Duration{Duration: time.Hour},
					Logging: &gardencorev1beta1.APIServerLogging{
						Verbosity: new(int32(2)),
					},
					EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
						Provider: gardencorev1beta1.EncryptionProvider{
							Type: new(gardencorev1beta1.EncryptionProviderTypeAESCBC),
						},
					},
				},
			}
			defaultGardenAPIServerConfig = &operatorv1alpha1.GardenerAPIServerConfig{
				EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
					Provider: gardencorev1beta1.EncryptionProvider{
						Type: new(gardencorev1beta1.EncryptionProviderTypeAESCBC),
					},
				},
			}
		})

		It("should default all expected fields", func() {
			Expect(handler.Default(ctx, garden)).To(Succeed())
			Expect(garden).To(Equal(&operatorv1alpha1.Garden{
				Spec: operatorv1alpha1.GardenSpec{
					RuntimeCluster: operatorv1alpha1.RuntimeCluster{
						Networking: operatorv1alpha1.RuntimeNetworking{
							IPFamilies: []gardencorev1beta1.IPFamily{"IPv4"},
						},
					},
					VirtualCluster: operatorv1alpha1.VirtualCluster{
						Kubernetes: operatorv1alpha1.Kubernetes{
							KubeAPIServer: defaultKubeAPIServerConfig,
							KubeControllerManager: &operatorv1alpha1.KubeControllerManagerConfig{
								KubeControllerManagerConfig: &gardencorev1beta1.KubeControllerManagerConfig{},
							},
						},
						Gardener: operatorv1alpha1.Gardener{
							APIServer: defaultGardenAPIServerConfig,
						},
					},
				},
			}))
		})

		It("should not overwrite configured set fields in Kube API server config", func() {
			customRequests := &gardencorev1beta1.APIServerRequests{
				MaxNonMutatingInflight: new(int32(800)),
				MaxMutatingInflight:    new(int32(400)),
			}

			garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer = &operatorv1alpha1.KubeAPIServerConfig{
				KubeAPIServerConfig: &gardencorev1beta1.KubeAPIServerConfig{
					Requests: customRequests,
					EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
						Provider: gardencorev1beta1.EncryptionProvider{
							Type: new(gardencorev1beta1.EncryptionProviderType("")),
						},
					},
				},
			}
			Expect(handler.Default(ctx, garden)).To(Succeed())
			Expect(garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer).To(Equal(&operatorv1alpha1.KubeAPIServerConfig{
				KubeAPIServerConfig: &gardencorev1beta1.KubeAPIServerConfig{
					Requests: customRequests,
					EventTTL: &metav1.Duration{Duration: time.Hour},
					Logging: &gardencorev1beta1.APIServerLogging{
						Verbosity: new(int32(2)),
					},
					EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
						Provider: gardencorev1beta1.EncryptionProvider{
							Type: new(gardencorev1beta1.EncryptionProviderType("")),
						},
					},
				},
			}))
		})

		It("should not overwrite configured fields in Kube Controller Manager", func() {
			customKubeControllerManagerConfig := &operatorv1alpha1.KubeControllerManagerConfig{
				CertificateSigningDuration: &metav1.Duration{Duration: 123 * time.Second},
				KubeControllerManagerConfig: &gardencorev1beta1.KubeControllerManagerConfig{
					NodeCIDRMaskSize: new(int32(10)),
				},
			}

			garden.Spec.VirtualCluster.Kubernetes.KubeControllerManager = customKubeControllerManagerConfig
			Expect(handler.Default(ctx, garden)).To(Succeed())
			Expect(garden.Spec.VirtualCluster.Kubernetes.KubeControllerManager).To(Equal(customKubeControllerManagerConfig))
		})

		It("should not overwrite configured set fields in Garden API server config", func() {
			garden.Spec.VirtualCluster.Gardener.APIServer = &operatorv1alpha1.GardenerAPIServerConfig{
				EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
					Provider: gardencorev1beta1.EncryptionProvider{
						Type: new(gardencorev1beta1.EncryptionProviderType("")),
					},
				},
			}

			Expect(handler.Default(ctx, garden)).To(Succeed())

			Expect(garden.Spec.VirtualCluster.Gardener.APIServer).To(Equal(&operatorv1alpha1.GardenerAPIServerConfig{
				EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
					Provider: gardencorev1beta1.EncryptionProvider{
						Type: new(gardencorev1beta1.EncryptionProviderType("")),
					},
				},
			}))
		})

		It("should not overwrite configured fields in IPFamilies", func() {
			garden.Spec.RuntimeCluster.Networking.IPFamilies = []gardencorev1beta1.IPFamily{"foo"}
			Expect(handler.Default(ctx, garden)).To(Succeed())
			Expect(garden.Spec.RuntimeCluster.Networking.IPFamilies).To(Equal([]gardencorev1beta1.IPFamily{"foo"}))
		})

		Describe("credentials", func() {
			BeforeEach(func() {
				garden.Spec.DNS = &operatorv1alpha1.DNSManagement{
					Providers: []operatorv1alpha1.DNSProvider{
						{Name: "with-secret-ref", SecretRef: &corev1.LocalObjectReference{Name: "dns-secret"}},
						{Name: "with-credentials-ref", CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "operator.gardener.cloud/v1alpha1", Kind: "ServiceAccountExternalIdentity", Name: "dns"}},
						{Name: "without-refs"},
					},
				}
				garden.Spec.VirtualCluster.ETCD = &operatorv1alpha1.ETCD{
					Main: &operatorv1alpha1.ETCDMain{
						Backup: &operatorv1alpha1.Backup{SecretRef: &corev1.LocalObjectReference{Name: "backup-secret"}},
					},
				}
			})

			It("should default credentialsRef from secretRef", func() {
				Expect(handler.Default(ctx, garden)).To(Succeed())

				Expect(garden.Spec.DNS.Providers).To(Equal([]operatorv1alpha1.DNSProvider{
					{
						Name:           "with-secret-ref",
						SecretRef:      &corev1.LocalObjectReference{Name: "dns-secret"},
						CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "dns-secret"},
					},
					{
						Name:           "with-credentials-ref",
						CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "operator.gardener.cloud/v1alpha1", Kind: "ServiceAccountExternalIdentity", Name: "dns"},
					},
					{Name: "without-refs"},
				}))
				Expect(garden.Spec.VirtualCluster.ETCD.Main.Backup).To(Equal(&operatorv1alpha1.Backup{
					SecretRef:      &corev1.LocalObjectReference{Name: "backup-secret"},
					CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "backup-secret"},
				}))
			})

			It("should not overwrite a configured credentialsRef", func() {
				garden.Spec.VirtualCluster.ETCD.Main.Backup.CredentialsRef = &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "other-secret"}

				Expect(handler.Default(ctx, garden)).To(Succeed())

				Expect(garden.Spec.VirtualCluster.ETCD.Main.Backup.CredentialsRef).To(Equal(&autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "other-secret"}))
			})
		})
	})
})
