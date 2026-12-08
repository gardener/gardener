// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package helper_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	gomegatypes "github.com/onsi/gomega/types"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	. "github.com/gardener/gardener/pkg/api/operator/v1alpha1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
)

var _ = Describe("helper", func() {
	DescribeTable("#GetCARotationPhase",
		func(credentials *operatorv1alpha1.Credentials, expectedPhase gardencorev1beta1.CredentialsRotationPhase) {
			Expect(GetCARotationPhase(credentials)).To(Equal(expectedPhase))
		},

		Entry("credentials nil", nil, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("rotation nil", &operatorv1alpha1.Credentials{}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("ca nil", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase empty", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{CertificateAuthorities: &gardencorev1beta1.CARotation{}}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase set", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{CertificateAuthorities: &gardencorev1beta1.CARotation{Phase: gardencorev1beta1.RotationCompleting}}}, gardencorev1beta1.RotationCompleting),
	)

	Describe("#MutateCARotation", func() {
		It("should do nothing when mutate function is nil", func() {
			garden := &operatorv1alpha1.Garden{}
			MutateCARotation(garden, nil)
			Expect(GetCARotationPhase(garden.Status.Credentials)).To(BeEmpty())
		})

		DescribeTable("mutate function not nil",
			func(garden *operatorv1alpha1.Garden, phase gardencorev1beta1.CredentialsRotationPhase) {
				MutateCARotation(garden, func(rotation *gardencorev1beta1.CARotation) {
					rotation.Phase = phase
				})
				Expect(garden.Status.Credentials.Rotation.CertificateAuthorities.Phase).To(Equal(phase))
			},

			Entry("credentials nil", &operatorv1alpha1.Garden{}, gardencorev1beta1.RotationCompleting),
			Entry("rotation nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{}}}, gardencorev1beta1.RotationCompleting),
			Entry("certificateAuthorities nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}}}, gardencorev1beta1.RotationCompleting),
			Entry("certificateAuthorities non-nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{CertificateAuthorities: &gardencorev1beta1.CARotation{}}}}}, gardencorev1beta1.RotationCompleting),
		)
	})

	DescribeTable("#GetServiceAccountKeyRotationPhase",
		func(credentials *operatorv1alpha1.Credentials, expectedPhase gardencorev1beta1.CredentialsRotationPhase) {
			Expect(GetServiceAccountKeyRotationPhase(credentials)).To(Equal(expectedPhase))
		},

		Entry("credentials nil", nil, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("rotation nil", &operatorv1alpha1.Credentials{}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("sa nil", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase empty", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{ServiceAccountKey: &gardencorev1beta1.ServiceAccountKeyRotation{}}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase set", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{ServiceAccountKey: &gardencorev1beta1.ServiceAccountKeyRotation{Phase: gardencorev1beta1.RotationCompleting}}}, gardencorev1beta1.RotationCompleting),
	)

	Describe("#MutateServiceAccountKeyRotation", func() {
		It("should do nothing when mutate function is nil", func() {
			garden := &operatorv1alpha1.Garden{}
			MutateServiceAccountKeyRotation(garden, nil)
			Expect(GetServiceAccountKeyRotationPhase(garden.Status.Credentials)).To(BeEmpty())
		})

		DescribeTable("mutate function not nil",
			func(garden *operatorv1alpha1.Garden, phase gardencorev1beta1.CredentialsRotationPhase) {
				MutateServiceAccountKeyRotation(garden, func(rotation *gardencorev1beta1.ServiceAccountKeyRotation) {
					rotation.Phase = phase
				})
				Expect(garden.Status.Credentials.Rotation.ServiceAccountKey.Phase).To(Equal(phase))
			},

			Entry("credentials nil", &operatorv1alpha1.Garden{}, gardencorev1beta1.RotationCompleting),
			Entry("rotation nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{}}}, gardencorev1beta1.RotationCompleting),
			Entry("certificateAuthorities nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}}}, gardencorev1beta1.RotationCompleting),
			Entry("certificateAuthorities non-nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{ServiceAccountKey: &gardencorev1beta1.ServiceAccountKeyRotation{}}}}}, gardencorev1beta1.RotationCompleting),
		)
	})

	DescribeTable("#GetETCDEncryptionKeyRotationPhase",
		func(credentials *operatorv1alpha1.Credentials, expectedPhase gardencorev1beta1.CredentialsRotationPhase) {
			Expect(GetETCDEncryptionKeyRotationPhase(credentials)).To(Equal(expectedPhase))
		},

		Entry("credentials nil", nil, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("rotation nil", &operatorv1alpha1.Credentials{}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("etcd nil", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase empty", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{}}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase set", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{Phase: gardencorev1beta1.RotationCompleting}}}, gardencorev1beta1.RotationCompleting),
	)

	DescribeTable("#ShouldETCDEncryptionKeyRotationBeAutoCompleteAfterPrepared",
		func(credentials *operatorv1alpha1.Credentials, autoCompleteAfterPrepared bool) {
			Expect(ShouldETCDEncryptionKeyRotationBeAutoCompleteAfterPrepared(credentials)).To(Equal(autoCompleteAfterPrepared))
		},

		Entry("credentials nil", nil, false),
		Entry("rotation nil", &operatorv1alpha1.Credentials{}, false),
		Entry("etcdEncryptionKey nil", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}, false),
		Entry("AutoCompleteAfterPrepared empty", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{}}}, false),
		Entry("AutoCompleteAfterPrepared true", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{AutoCompleteAfterPrepared: new(true)}}}, true),
		Entry("AutoCompleteAfterPrepared false", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{AutoCompleteAfterPrepared: new(false)}}}, false),
	)

	Describe("#MutateETCDEncryptionKeyRotation", func() {
		It("should do nothing when mutate function is nil", func() {
			garden := &operatorv1alpha1.Garden{}
			MutateETCDEncryptionKeyRotation(garden, nil)
			Expect(GetETCDEncryptionKeyRotationPhase(garden.Status.Credentials)).To(BeEmpty())
		})

		DescribeTable("mutate function not nil",
			func(garden *operatorv1alpha1.Garden, phase gardencorev1beta1.CredentialsRotationPhase) {
				MutateETCDEncryptionKeyRotation(garden, func(rotation *gardencorev1beta1.ETCDEncryptionKeyRotation) {
					rotation.Phase = phase
				})
				Expect(garden.Status.Credentials.Rotation.ETCDEncryptionKey.Phase).To(Equal(phase))
			},

			Entry("credentials nil", &operatorv1alpha1.Garden{}, gardencorev1beta1.RotationCompleting),
			Entry("rotation nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{}}}, gardencorev1beta1.RotationCompleting),
			Entry("certificateAuthorities nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}}}, gardencorev1beta1.RotationCompleting),
			Entry("certificateAuthorities non-nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{}}}}}, gardencorev1beta1.RotationCompleting),
		)
	})

	DescribeTable("#GetWorkloadIdentityKeyRotationPhase",
		func(credentials *operatorv1alpha1.Credentials, expectedPhase gardencorev1beta1.CredentialsRotationPhase) {
			Expect(GetWorkloadIdentityKeyRotationPhase(credentials)).To(Equal(expectedPhase))
		},

		Entry("credentials nil", nil, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("rotation nil", &operatorv1alpha1.Credentials{}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("workload identity nil", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase empty", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{WorkloadIdentityKey: &operatorv1alpha1.WorkloadIdentityKeyRotation{}}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase set", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{WorkloadIdentityKey: &operatorv1alpha1.WorkloadIdentityKeyRotation{Phase: gardencorev1beta1.RotationCompleting}}}, gardencorev1beta1.RotationCompleting),
	)

	Describe("#MutateWorkloadIdentityKeyRotation", func() {
		It("should do nothing when mutate function is nil", func() {
			garden := &operatorv1alpha1.Garden{}
			MutateWorkloadIdentityKeyRotation(garden, nil)
			Expect(GetWorkloadIdentityKeyRotationPhase(garden.Status.Credentials)).To(BeEmpty())
		})

		DescribeTable("mutate function not nil",
			func(garden *operatorv1alpha1.Garden, phase gardencorev1beta1.CredentialsRotationPhase) {
				MutateWorkloadIdentityKeyRotation(garden, func(rotation *operatorv1alpha1.WorkloadIdentityKeyRotation) {
					rotation.Phase = phase
				})
				Expect(garden.Status.Credentials.Rotation.WorkloadIdentityKey.Phase).To(Equal(phase))
			},

			Entry("credentials nil", &operatorv1alpha1.Garden{}, gardencorev1beta1.RotationCompleting),
			Entry("rotation nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{}}}, gardencorev1beta1.RotationCompleting),
			Entry("certificateAuthorities nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}}}, gardencorev1beta1.RotationCompleting),
			Entry("certificateAuthorities non-nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{WorkloadIdentityKey: &operatorv1alpha1.WorkloadIdentityKeyRotation{}}}}}, gardencorev1beta1.RotationCompleting),
		)
	})

	DescribeTable("#IsShootObservabilityRotationInitiationTimeAfterLastCompletionTime",
		func(credentials *operatorv1alpha1.Credentials, matcher gomegatypes.GomegaMatcher) {
			Expect(IsObservabilityRotationInitiationTimeAfterLastCompletionTime(credentials)).To(matcher)
		},

		Entry("credentials nil", nil, BeFalse()),
		Entry("rotation nil", &operatorv1alpha1.Credentials{}, BeFalse()),
		Entry("observability nil", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}, BeFalse()),
		Entry("lastInitiationTime nil", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{}}}, BeFalse()),
		Entry("lastCompletionTime nil", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}}}}, BeTrue()),
		Entry("lastCompletionTime before lastInitiationTime", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}, LastCompletionTime: &metav1.Time{Time: metav1.Now().Add(-time.Minute)}}}}, BeTrue()),
		Entry("lastCompletionTime equal lastInitiationTime", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}, LastCompletionTime: &metav1.Time{Time: metav1.Now().Time}}}}, BeFalse()),
		Entry("lastCompletionTime after lastInitiationTime", &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}, LastCompletionTime: &metav1.Time{Time: metav1.Now().Add(time.Minute)}}}}, BeFalse()),
	)

	Describe("#MutateObservabilityRotation", func() {
		It("should do nothing when mutate function is nil", func() {
			garden := &operatorv1alpha1.Garden{}
			MutateObservabilityRotation(garden, nil)
			Expect(garden.Status.Credentials).To(BeNil())
		})

		DescribeTable("mutate function not nil",
			func(garden *operatorv1alpha1.Garden, lastInitiationTime metav1.Time) {
				MutateObservabilityRotation(garden, func(rotation *gardencorev1beta1.ObservabilityRotation) {
					rotation.LastInitiationTime = &lastInitiationTime
				})
				Expect(garden.Status.Credentials.Rotation.Observability.LastInitiationTime).To(PointTo(Equal(lastInitiationTime)))
			},

			Entry("credentials nil", &operatorv1alpha1.Garden{}, metav1.Now()),
			Entry("rotation nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{}}}, metav1.Now()),
			Entry("observability nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{}}}}, metav1.Now()),
			Entry("observability non-nil", &operatorv1alpha1.Garden{Status: operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{Rotation: &operatorv1alpha1.CredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{}}}}}, metav1.Now()),
		)
	})

	DescribeTable("#HighAvailabilityEnabled",
		func(controlPlane *operatorv1alpha1.ControlPlane, expected bool) {
			garden := &operatorv1alpha1.Garden{}
			garden.Spec.VirtualCluster.ControlPlane = controlPlane

			Expect(HighAvailabilityEnabled(garden)).To(Equal(expected))
		},

		Entry("no control-plane", nil, false),
		Entry("no high-availability", &operatorv1alpha1.ControlPlane{HighAvailability: nil}, false),
		Entry("high-availability set", &operatorv1alpha1.ControlPlane{HighAvailability: &operatorv1alpha1.HighAvailability{}}, true),
	)

	DescribeTable("#TopologyAwareRoutingEnabled",
		func(settings *operatorv1alpha1.Settings, expected bool) {
			Expect(TopologyAwareRoutingEnabled(settings)).To(Equal(expected))
		},

		Entry("no settings", nil, false),
		Entry("no topology-aware routing setting", &operatorv1alpha1.Settings{}, false),
		Entry("topology-aware routing enabled", &operatorv1alpha1.Settings{TopologyAwareRouting: &operatorv1alpha1.SettingTopologyAwareRouting{Enabled: true}}, true),
		Entry("topology-aware routing disabled", &operatorv1alpha1.Settings{TopologyAwareRouting: &operatorv1alpha1.SettingTopologyAwareRouting{Enabled: false}}, false),
	)

	DescribeTable("#VerticalPodAutoscalerMaxAllowed",
		func(settings *operatorv1alpha1.Settings, expected corev1.ResourceList) {
			Expect(VerticalPodAutoscalerMaxAllowed(settings)).To(Equal(expected))
		},

		Entry("no settings", nil, nil),
		Entry("no vertical pod autocaler setting", &operatorv1alpha1.Settings{}, nil),
		Entry("vertical pod autocaler max allowed setting exists",
			&operatorv1alpha1.Settings{VerticalPodAutoscaler: &operatorv1alpha1.SettingVerticalPodAutoscaler{MaxAllowed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2")}}},
			corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2")},
		),
	)

	DescribeTable("#GetETCDMainBackup",
		func(garden *operatorv1alpha1.Garden, expected *operatorv1alpha1.Backup) {
			Expect(GetETCDMainBackup(garden)).To(Equal(expected))
		},
		Entry("no garden", nil, nil),
		Entry("no ETCD config", &operatorv1alpha1.Garden{}, nil),
		Entry("no ETCD Main config", &operatorv1alpha1.Garden{Spec: operatorv1alpha1.GardenSpec{VirtualCluster: operatorv1alpha1.VirtualCluster{ETCD: &operatorv1alpha1.ETCD{}}}}, nil),
		Entry("no backup config", &operatorv1alpha1.Garden{Spec: operatorv1alpha1.GardenSpec{VirtualCluster: operatorv1alpha1.VirtualCluster{ETCD: &operatorv1alpha1.ETCD{Main: &operatorv1alpha1.ETCDMain{}}}}}, nil),
		Entry("with backup config", &operatorv1alpha1.Garden{Spec: operatorv1alpha1.GardenSpec{VirtualCluster: operatorv1alpha1.VirtualCluster{ETCD: &operatorv1alpha1.ETCD{Main: &operatorv1alpha1.ETCDMain{Backup: &operatorv1alpha1.Backup{Provider: "test"}}}}}}, &operatorv1alpha1.Backup{Provider: "test"}),
	)

	Describe("#EtcdMainBackupBucketNameAndPrefix", func() {
		var garden *operatorv1alpha1.Garden

		BeforeEach(func() {
			garden = &operatorv1alpha1.Garden{
				ObjectMeta: metav1.ObjectMeta{UID: "garden-uid"},
			}
		})

		DescribeTable("default bucket name",
			func(etcd *operatorv1alpha1.ETCD) {
				garden.Spec.VirtualCluster.ETCD = etcd
				original := garden.DeepCopy()

				name, prefix := EtcdMainBackupBucketNameAndPrefix(garden)

				Expect(name).To(Equal("garden-garden-uid"))
				Expect(prefix).To(Equal(operatorv1alpha1.VirtualGardenETCDMain))
				Expect(garden).To(Equal(original))
			},
			Entry("no ETCD config", nil),
			Entry("no ETCD Main config", &operatorv1alpha1.ETCD{}),
			Entry("no backup config", &operatorv1alpha1.ETCD{Main: &operatorv1alpha1.ETCDMain{}}),
			Entry("no bucket name", &operatorv1alpha1.ETCD{Main: &operatorv1alpha1.ETCDMain{Backup: &operatorv1alpha1.Backup{}}}),
		)

		DescribeTable("explicit bucket name",
			func(bucketName, expectedName, expectedPrefix string) {
				garden.Spec.VirtualCluster.ETCD = &operatorv1alpha1.ETCD{
					Main: &operatorv1alpha1.ETCDMain{
						Backup: &operatorv1alpha1.Backup{BucketName: &bucketName},
					},
				}
				original := garden.DeepCopy()

				name, prefix := EtcdMainBackupBucketNameAndPrefix(garden)

				Expect(name).To(Equal(expectedName))
				Expect(prefix).To(Equal(expectedPrefix))
				Expect(garden).To(Equal(original))
			},
			Entry("without prefix", "my-bucket", "my-bucket", "virtual-garden-etcd-main"),
			Entry("with prefix", "my-bucket/backups", "my-bucket", "backups/virtual-garden-etcd-main"),
			Entry("with nested prefix", "my-bucket/backups/garden", "my-bucket", "backups/garden/virtual-garden-etcd-main"),
			Entry("with trailing slash", "my-bucket/backups/", "my-bucket", "backups/virtual-garden-etcd-main"),
		)
	})

	DescribeTable("#GetDNSProviders",
		func(garden *operatorv1alpha1.Garden, expected []operatorv1alpha1.DNSProvider) {
			Expect(GetDNSProviders(garden)).To(Equal(expected))
		},
		Entry("no garden", nil, nil),
		Entry("no DNS config", &operatorv1alpha1.Garden{}, nil),
		Entry("no DNS providers", &operatorv1alpha1.Garden{Spec: operatorv1alpha1.GardenSpec{DNS: &operatorv1alpha1.DNSManagement{}}}, nil),
		Entry("with DNS providers", &operatorv1alpha1.Garden{Spec: operatorv1alpha1.GardenSpec{DNS: &operatorv1alpha1.DNSManagement{Providers: []operatorv1alpha1.DNSProvider{{Name: "provider-1"}, {Name: "provider-2"}}}}}, []operatorv1alpha1.DNSProvider{{Name: "provider-1"}, {Name: "provider-2"}}),
	)

	Describe("GetAPIServerSNIDomains", func() {
		It("should return the correct SNI domains", func() {
			domains := []string{"foo.bar", "bar.foo.bar", "foo.foo.bar", "foo.bar.foo.bar", "api.bar"}
			sni := operatorv1alpha1.SNI{
				DomainPatterns: []string{"api.bar", "*.foo.bar"},
			}

			Expect(GetAPIServerSNIDomains(domains, sni)).To(Equal([]string{"api.bar", "bar.foo.bar", "foo.foo.bar"}))
		})
	})

	DescribeTable("#GetEncryptedResourcesInStatus",
		func(status operatorv1alpha1.GardenStatus, expected []string) {
			Expect(GetEncryptedResourcesInStatus(status)).To(Equal(expected))
		},
		Entry("no credentials field", operatorv1alpha1.GardenStatus{}, nil),
		Entry("without resources", operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{}}, nil),
		Entry("with resources", operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{EncryptionAtRest: &operatorv1alpha1.EncryptionAtRest{Resources: []string{"configmaps", "shoots.core.gardener.cloud"}}}}, []string{"configmaps", "shoots.core.gardener.cloud"}),
	)

	Describe("EncryptionProvider", func() {
		const EncryptionProviderType gardencorev1beta1.EncryptionProviderType = "foo"

		DescribeTable("#GetGardenAPIServerEncryptionProviderType",
			func(gardenAPIServerConfig *operatorv1alpha1.GardenerAPIServerConfig, expectedProvider string) {
				Expect(string(GetGardenAPIServerEncryptionProviderType(gardenAPIServerConfig))).To(Equal(expectedProvider))
			},

			Entry("kubeAPIServerConfig is nil", nil, ""),
			Entry("encryptionConfig is nil", &operatorv1alpha1.GardenerAPIServerConfig{}, ""),
			Entry("Provider is empty", &operatorv1alpha1.GardenerAPIServerConfig{
				EncryptionConfig: &gardencorev1beta1.EncryptionConfig{},
			}, ""),
			Entry("Type is nil", &operatorv1alpha1.GardenerAPIServerConfig{
				EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
					Provider: gardencorev1beta1.EncryptionProvider{
						Type: nil,
					},
				},
			}, ""),
			Entry("Type is set", &operatorv1alpha1.GardenerAPIServerConfig{
				EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
					Provider: gardencorev1beta1.EncryptionProvider{
						Type: new(EncryptionProviderType),
					},
				},
			}, "foo"),
		)

		DescribeTable("#GetKubeAPIServerEncryptionProviderType",
			func(kubeAPIServerConfig *operatorv1alpha1.KubeAPIServerConfig, expectedProvider string) {
				Expect(string(GetKubeAPIServerEncryptionProviderType(kubeAPIServerConfig))).To(Equal(expectedProvider))
			},

			Entry("kubeAPIServerConfig is nil", nil, ""),
			Entry("encryptionConfig is nil", &operatorv1alpha1.KubeAPIServerConfig{}, ""),
			Entry("Provider is empty", &operatorv1alpha1.KubeAPIServerConfig{
				KubeAPIServerConfig: &gardencorev1beta1.KubeAPIServerConfig{
					EncryptionConfig: &gardencorev1beta1.EncryptionConfig{},
				},
			}, ""),
			Entry("Type is nil", &operatorv1alpha1.KubeAPIServerConfig{
				KubeAPIServerConfig: &gardencorev1beta1.KubeAPIServerConfig{
					EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
						Provider: gardencorev1beta1.EncryptionProvider{
							Type: nil,
						},
					},
				},
			}, ""),
			Entry("Type is set", &operatorv1alpha1.KubeAPIServerConfig{
				KubeAPIServerConfig: &gardencorev1beta1.KubeAPIServerConfig{
					EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
						Provider: gardencorev1beta1.EncryptionProvider{
							Type: new(EncryptionProviderType),
						},
					},
				},
			}, "foo"),
		)

		DescribeTable("#GetEncryptionProviderInStatus",
			func(status operatorv1alpha1.GardenStatus, expected string) {
				Expect(string(GetEncryptionProviderTypeInStatus(status))).To(Equal(expected))
			},
			Entry("no credentials field", operatorv1alpha1.GardenStatus{}, ""),
			Entry("without provider", operatorv1alpha1.GardenStatus{Credentials: &operatorv1alpha1.Credentials{}}, ""),
			Entry("with provider", operatorv1alpha1.GardenStatus{
				Credentials: &operatorv1alpha1.Credentials{
					EncryptionAtRest: &operatorv1alpha1.EncryptionAtRest{
						Provider: operatorv1alpha1.EncryptionProviderStatus{
							Type: EncryptionProviderType,
						},
					},
				},
			}, "foo"),
		)
	})

	DescribeTable("#DashboardDomains",
		func(garden *operatorv1alpha1.Garden, expected []string) {
			Expect(DashboardDomains(garden)).To(Equal(expected))
		},
		Entry("no dashboard config, returns all ingress domains with dashboard prefix", &operatorv1alpha1.Garden{
			Spec: operatorv1alpha1.GardenSpec{
				RuntimeCluster: operatorv1alpha1.RuntimeCluster{
					Ingress: operatorv1alpha1.Ingress{
						Domains: []operatorv1alpha1.DNSDomain{
							{Name: "ingress.example.com"},
							{Name: "secondary.example.com"},
						},
					},
				},
			},
		}, []string{"dashboard.ingress.example.com", "dashboard.secondary.example.com"}),
		Entry("dashboard config without custom domain, returns all ingress domains with dashboard prefix", &operatorv1alpha1.Garden{
			Spec: operatorv1alpha1.GardenSpec{
				RuntimeCluster: operatorv1alpha1.RuntimeCluster{
					Ingress: operatorv1alpha1.Ingress{
						Domains: []operatorv1alpha1.DNSDomain{
							{Name: "ingress.example.com"},
							{Name: "secondary.example.com"},
						},
					},
				},
				VirtualCluster: operatorv1alpha1.VirtualCluster{
					Gardener: operatorv1alpha1.Gardener{
						Dashboard: &operatorv1alpha1.GardenerDashboardConfig{},
					},
				},
			},
		}, []string{"dashboard.ingress.example.com", "dashboard.secondary.example.com"}),
		Entry("dashboard config with custom domain, returns only custom domain", &operatorv1alpha1.Garden{
			Spec: operatorv1alpha1.GardenSpec{
				RuntimeCluster: operatorv1alpha1.RuntimeCluster{
					Ingress: operatorv1alpha1.Ingress{
						Domains: []operatorv1alpha1.DNSDomain{
							{Name: "ingress.example.com"},
							{Name: "secondary.example.com"},
						},
					},
				},
				VirtualCluster: operatorv1alpha1.VirtualCluster{
					Gardener: operatorv1alpha1.Gardener{
						Dashboard: &operatorv1alpha1.GardenerDashboardConfig{
							Domain: &operatorv1alpha1.DNSDomain{
								Name: "custom.dashboard.example.com",
							},
						},
					},
				},
			},
		}, []string{"custom.dashboard.example.com"}),
	)

	DescribeTable("#PrimaryDashboardDomain",
		func(garden *operatorv1alpha1.Garden, expected string) {
			Expect(PrimaryDashboardDomain(garden)).To(Equal(expected))
		},
		Entry("no dashboard config, uses first ingress domain", &operatorv1alpha1.Garden{
			Spec: operatorv1alpha1.GardenSpec{
				RuntimeCluster: operatorv1alpha1.RuntimeCluster{
					Ingress: operatorv1alpha1.Ingress{
						Domains: []operatorv1alpha1.DNSDomain{
							{Name: "ingress.example.com"},
							{Name: "secondary.example.com"},
						},
					},
				},
			},
		}, "dashboard.ingress.example.com"),
		Entry("dashboard config without custom domain, uses first ingress domain", &operatorv1alpha1.Garden{
			Spec: operatorv1alpha1.GardenSpec{
				RuntimeCluster: operatorv1alpha1.RuntimeCluster{
					Ingress: operatorv1alpha1.Ingress{
						Domains: []operatorv1alpha1.DNSDomain{
							{Name: "ingress.example.com"},
							{Name: "secondary.example.com"},
						},
					},
				},
				VirtualCluster: operatorv1alpha1.VirtualCluster{
					Gardener: operatorv1alpha1.Gardener{
						Dashboard: &operatorv1alpha1.GardenerDashboardConfig{},
					},
				},
			},
		}, "dashboard.ingress.example.com"),
		Entry("dashboard config with custom domain, uses custom domain", &operatorv1alpha1.Garden{
			Spec: operatorv1alpha1.GardenSpec{
				RuntimeCluster: operatorv1alpha1.RuntimeCluster{
					Ingress: operatorv1alpha1.Ingress{
						Domains: []operatorv1alpha1.DNSDomain{{Name: "ingress.example.com"}},
					},
				},
				VirtualCluster: operatorv1alpha1.VirtualCluster{
					Gardener: operatorv1alpha1.Gardener{
						Dashboard: &operatorv1alpha1.GardenerDashboardConfig{
							Domain: &operatorv1alpha1.DNSDomain{
								Name: "custom.dashboard.example.com",
							},
						},
					},
				},
			},
		}, "custom.dashboard.example.com"),
	)

	DescribeTable("#DiscoveryServerDomain",
		func(garden *operatorv1alpha1.Garden, expected string) {
			Expect(DiscoveryServerDomain(garden)).To(Equal(expected))
		},
		Entry("no discovery server config, uses first ingress domain", &operatorv1alpha1.Garden{
			Spec: operatorv1alpha1.GardenSpec{
				RuntimeCluster: operatorv1alpha1.RuntimeCluster{
					Ingress: operatorv1alpha1.Ingress{
						Domains: []operatorv1alpha1.DNSDomain{{Name: "ingress.example.com"}},
					},
				},
			},
		}, "discovery.ingress.example.com"),
		Entry("discovery server config without custom domain, uses first ingress domain", &operatorv1alpha1.Garden{
			Spec: operatorv1alpha1.GardenSpec{
				RuntimeCluster: operatorv1alpha1.RuntimeCluster{
					Ingress: operatorv1alpha1.Ingress{
						Domains: []operatorv1alpha1.DNSDomain{{Name: "ingress.example.com"}},
					},
				},
				VirtualCluster: operatorv1alpha1.VirtualCluster{
					Gardener: operatorv1alpha1.Gardener{
						DiscoveryServer: &operatorv1alpha1.GardenerDiscoveryServerConfig{},
					},
				},
			},
		}, "discovery.ingress.example.com"),
		Entry("discovery server config with custom domain, uses custom domain", &operatorv1alpha1.Garden{
			Spec: operatorv1alpha1.GardenSpec{
				RuntimeCluster: operatorv1alpha1.RuntimeCluster{
					Ingress: operatorv1alpha1.Ingress{
						Domains: []operatorv1alpha1.DNSDomain{{Name: "ingress.example.com"}},
					},
				},
				VirtualCluster: operatorv1alpha1.VirtualCluster{
					Gardener: operatorv1alpha1.Gardener{
						DiscoveryServer: &operatorv1alpha1.GardenerDiscoveryServerConfig{
							Domain: &operatorv1alpha1.DNSDomain{
								Name: "custom.discovery.example.com",
							},
						},
					},
				},
			},
		}, "custom.discovery.example.com"),
	)

	DescribeTable("#GetGardenerOperations",
		func(annotations map[string]string, expectedResult []string) {
			Expect(GetGardenerOperations(annotations)).To(Equal(expectedResult))
		},
		Entry("annotations are empty", nil, nil),
		Entry("gardener.cloud/operation annotation is not set", map[string]string{
			"foo": "bar",
		}, nil),
		Entry("gardener.cloud/operation annotation is empty", map[string]string{
			"gardener.cloud/operation": "",
		}, nil),
		Entry("gardener.cloud/operation has single operation", map[string]string{
			"gardener.cloud/operation": "reconcile",
		}, []string{"reconcile"}),
		Entry("gardener.cloud/operation has multiple operations", map[string]string{
			"gardener.cloud/operation": "reconcile;rotate-credentials-start;rotate-ssh-keypair",
		}, []string{"reconcile", "rotate-credentials-start", "rotate-ssh-keypair"}),
		Entry("gardener.cloud/operation has whitespaces", map[string]string{
			"gardener.cloud/operation": "reconcile ;rotate-credentials-start  ; rotate-ssh-keypair;   ",
		}, []string{"reconcile", "rotate-credentials-start", "rotate-ssh-keypair", ""}),
	)

	Describe("#GetIngressWildcardDomains", func() {
		var garden *operatorv1alpha1.Garden

		BeforeEach(func() {
			garden = &operatorv1alpha1.Garden{
				Spec: operatorv1alpha1.GardenSpec{
					RuntimeCluster: operatorv1alpha1.RuntimeCluster{
						Ingress: operatorv1alpha1.Ingress{
							Domains: []operatorv1alpha1.DNSDomain{
								{
									Name:     "ingress.local.gardener.cloud",
									Provider: new("primary"),
								},
								{
									Name:     "secondary.local.gardener.cloud",
									Provider: new("secondary"),
								},
							},
						},
					},
					VirtualCluster: operatorv1alpha1.VirtualCluster{
						Gardener: operatorv1alpha1.Gardener{
							DiscoveryServer: &operatorv1alpha1.GardenerDiscoveryServerConfig{
								Domain: &operatorv1alpha1.DNSDomain{
									Name:     "discovery.local.gardener.cloud",
									Provider: new("primary"),
								},
							},
						},
					},
				},
			}
		})

		It("should return the ingress wildcard domains only", func() {
			Expect(GetIngressWildcardDomains(garden)).To(ConsistOf(
				operatorv1alpha1.DNSDomain{
					Name:     "*.ingress.local.gardener.cloud",
					Provider: new("primary"),
				},
				operatorv1alpha1.DNSDomain{
					Name:     "*.secondary.local.gardener.cloud",
					Provider: new("secondary"),
				},
			))
		})
	})

	Describe("#GetAllIngressDomains", func() {
		var garden *operatorv1alpha1.Garden

		BeforeEach(func() {
			garden = &operatorv1alpha1.Garden{
				Spec: operatorv1alpha1.GardenSpec{
					RuntimeCluster: operatorv1alpha1.RuntimeCluster{
						Ingress: operatorv1alpha1.Ingress{
							Domains: []operatorv1alpha1.DNSDomain{
								{
									Name:     "ingress.local.gardener.cloud",
									Provider: new("primary"),
								},
								{
									Name:     "secondary.local.gardener.cloud",
									Provider: new("secondary"),
								},
							},
						},
					},
				},
			}
		})

		It("should return the ingress wildcard domains", func() {
			Expect(GetAllIngressDomains(garden)).To(ConsistOf(
				operatorv1alpha1.DNSDomain{
					Name:     "*.ingress.local.gardener.cloud",
					Provider: new("primary"),
				},
				operatorv1alpha1.DNSDomain{
					Name:     "*.secondary.local.gardener.cloud",
					Provider: new("secondary"),
				},
			))
		})

		When("the discovery server is configured with an explicit domain", func() {
			BeforeEach(func() {
				garden.Spec.VirtualCluster.Gardener.DiscoveryServer = &operatorv1alpha1.GardenerDiscoveryServerConfig{
					Domain: &operatorv1alpha1.DNSDomain{
						Name:     "discovery.local.gardener.cloud",
						Provider: new("primary"),
					},
				}
			})

			It("should return the ingress wildcard domains and the discovery server domain", func() {
				Expect(GetAllIngressDomains(garden)).To(ConsistOf(
					operatorv1alpha1.DNSDomain{
						Name:     "*.ingress.local.gardener.cloud",
						Provider: new("primary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "*.secondary.local.gardener.cloud",
						Provider: new("secondary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "discovery.local.gardener.cloud",
						Provider: new("primary"),
					},
				))
			})
		})

		When("the discovery server domain overlaps with the ingress domains", func() {
			BeforeEach(func() {
				garden.Spec.VirtualCluster.Gardener.DiscoveryServer = &operatorv1alpha1.GardenerDiscoveryServerConfig{
					Domain: &operatorv1alpha1.DNSDomain{
						Name:     "discovery." + garden.Spec.RuntimeCluster.Ingress.Domains[0].Name,
						Provider: new("primary"),
					},
				}
			})

			It("should return the ingress wildcard domains and a dedicated discovery server domain", func() {
				Expect(GetAllIngressDomains(garden)).To(ConsistOf(
					operatorv1alpha1.DNSDomain{
						Name:     "*.ingress.local.gardener.cloud",
						Provider: new("primary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "*.secondary.local.gardener.cloud",
						Provider: new("secondary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "discovery." + garden.Spec.RuntimeCluster.Ingress.Domains[0].Name,
						Provider: new("primary"),
					},
				))
			})
		})

		When("the dashboard is configured with an explicit domain", func() {
			BeforeEach(func() {
				garden.Spec.VirtualCluster.Gardener.Dashboard = &operatorv1alpha1.GardenerDashboardConfig{
					Domain: &operatorv1alpha1.DNSDomain{
						Name:     "dashboard.local.gardener.cloud",
						Provider: new("primary"),
					},
				}
			})

			It("should return the ingress wildcard domains and the dashboard domain", func() {
				Expect(GetAllIngressDomains(garden)).To(ConsistOf(
					operatorv1alpha1.DNSDomain{
						Name:     "*.ingress.local.gardener.cloud",
						Provider: new("primary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "*.secondary.local.gardener.cloud",
						Provider: new("secondary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "dashboard.local.gardener.cloud",
						Provider: new("primary"),
					},
				))
			})
		})

		When("the dashboard domain overlaps with the ingress domains", func() {
			BeforeEach(func() {
				garden.Spec.VirtualCluster.Gardener.Dashboard = &operatorv1alpha1.GardenerDashboardConfig{
					Domain: &operatorv1alpha1.DNSDomain{
						Name:     "dashboard." + garden.Spec.RuntimeCluster.Ingress.Domains[0].Name,
						Provider: new("primary"),
					},
				}
			})

			It("should return the ingress wildcard domains and a dedicated dashboard domain", func() {
				Expect(GetAllIngressDomains(garden)).To(ConsistOf(
					operatorv1alpha1.DNSDomain{
						Name:     "*.ingress.local.gardener.cloud",
						Provider: new("primary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "*.secondary.local.gardener.cloud",
						Provider: new("secondary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "dashboard." + garden.Spec.RuntimeCluster.Ingress.Domains[0].Name,
						Provider: new("primary"),
					},
				))
			})
		})

		When("the dashboard is not configured with an explicit domain", func() {
			BeforeEach(func() {
				garden.Spec.VirtualCluster.Gardener.Dashboard = &operatorv1alpha1.GardenerDashboardConfig{}
			})

			It("should only return the ingress wildcard domains and the discovery server domain", func() {
				Expect(GetAllIngressDomains(garden)).To(ConsistOf(
					operatorv1alpha1.DNSDomain{
						Name:     "*.ingress.local.gardener.cloud",
						Provider: new("primary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "*.secondary.local.gardener.cloud",
						Provider: new("secondary"),
					},
				))
			})
		})

		When("the discovery server and dashboard are configured with explicit domains", func() {
			BeforeEach(func() {
				garden.Spec.VirtualCluster.Gardener.DiscoveryServer = &operatorv1alpha1.GardenerDiscoveryServerConfig{
					Domain: &operatorv1alpha1.DNSDomain{
						Name:     "discovery.local.gardener.cloud",
						Provider: new("primary"),
					},
				}
				garden.Spec.VirtualCluster.Gardener.Dashboard = &operatorv1alpha1.GardenerDashboardConfig{
					Domain: &operatorv1alpha1.DNSDomain{
						Name:     "dashboard.local.gardener.cloud",
						Provider: new("primary"),
					},
				}
			})

			It("should return the ingress wildcard domains and the custom domains", func() {
				Expect(GetAllIngressDomains(garden)).To(ConsistOf(
					operatorv1alpha1.DNSDomain{
						Name:     "*.ingress.local.gardener.cloud",
						Provider: new("primary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "*.secondary.local.gardener.cloud",
						Provider: new("secondary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "discovery.local.gardener.cloud",
						Provider: new("primary"),
					},
					operatorv1alpha1.DNSDomain{
						Name:     "dashboard.local.gardener.cloud",
						Provider: new("primary"),
					},
				))
			})
		})
	})

	DescribeTable("#CredentialsSecretName",
		func(secretRef *corev1.LocalObjectReference, credentialsRef *autoscalingv1.CrossVersionObjectReference, expected string) {
			Expect(CredentialsSecretName(secretRef, credentialsRef)).To(Equal(expected))
		},

		Entry("no references", nil, nil, ""),
		Entry("only secretRef", &corev1.LocalObjectReference{Name: "foo"}, nil, "foo"),
		Entry("credentialsRef referencing a Secret", nil, &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"}, "foo"),
		Entry("credentialsRef referencing a ServiceAccountExternalIdentity", nil, &autoscalingv1.CrossVersionObjectReference{APIVersion: "operator.gardener.cloud/v1alpha1", Kind: "ServiceAccountExternalIdentity", Name: "foo"}, "service-account-external-identity-foo"),
		Entry("credentialsRef takes precedence over secretRef", &corev1.LocalObjectReference{Name: "foo"}, &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "bar"}, "bar"),
	)
})
