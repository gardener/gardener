// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package helper_test

import (
	"time"

	"github.com/Masterminds/semver/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	gomegatypes "github.com/onsi/gomega/types"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"

	. "github.com/gardener/gardener/pkg/api/core/helper"
	"github.com/gardener/gardener/pkg/apis/core"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
)

var _ = Describe("Helper", func() {
	var (
		trueVar  = true
		falseVar = false
	)

	DescribeTable("#HibernationIsEnabled",
		func(shoot *core.Shoot, hibernated bool) {
			Expect(HibernationIsEnabled(shoot)).To(Equal(hibernated))
		},
		Entry("no hibernation section", &core.Shoot{}, false),
		Entry("hibernation.enabled = false", &core.Shoot{
			Spec: core.ShootSpec{
				Hibernation: &core.Hibernation{Enabled: &falseVar},
			},
		}, false),
		Entry("hibernation.enabled = true", &core.Shoot{
			Spec: core.ShootSpec{
				Hibernation: &core.Hibernation{Enabled: &trueVar},
			},
		}, true),
	)

	DescribeTable("#IsShootInHibernation",
		func(shoot *core.Shoot, hibernated bool) {
			Expect(IsShootInHibernation(shoot)).To(Equal(hibernated))
		},
		Entry("no hibernation section and status.isHibernated is false", &core.Shoot{}, false),
		Entry("no hibernation section and status.isHibernated is true", &core.Shoot{
			Status: core.ShootStatus{IsHibernated: true},
		}, true),
		Entry("hibernation.enabled = false and status.isHibernated is false", &core.Shoot{
			Spec: core.ShootSpec{
				Hibernation: &core.Hibernation{Enabled: &falseVar},
			},
		}, false),
		Entry("hibernation.enabled = false and status.isHibernated is true", &core.Shoot{
			Spec: core.ShootSpec{
				Hibernation: &core.Hibernation{Enabled: &falseVar},
			},
			Status: core.ShootStatus{
				IsHibernated: true,
			},
		}, true),
		Entry("hibernation.enabled = true", &core.Shoot{
			Spec: core.ShootSpec{
				Hibernation: &core.Hibernation{Enabled: &trueVar},
			},
		}, true),
	)

	var (
		unmanagedType = core.DNSUnmanaged
		differentType = "foo"
	)

	DescribeTable("#ShootUsesUnmanagedDNS",
		func(dns *core.DNS, expectation bool) {
			shoot := &core.Shoot{
				Spec: core.ShootSpec{
					DNS: dns,
				},
			}
			Expect(ShootUsesUnmanagedDNS(shoot)).To(Equal(expectation))
		},

		Entry("no dns", nil, false),
		Entry("no dns providers", &core.DNS{}, false),
		Entry("dns providers but no type", &core.DNS{Providers: []core.DNSProvider{{}}}, false),
		Entry("dns providers but different type", &core.DNS{Providers: []core.DNSProvider{{Type: &differentType}}}, false),
		Entry("dns providers and unmanaged type", &core.DNS{Providers: []core.DNSProvider{{Type: &unmanagedType}}}, true),
	)

	DescribeTable("#ShootNeedsForceDeletion",
		func(shoot *core.Shoot, match gomegatypes.GomegaMatcher) {
			Expect(ShootNeedsForceDeletion(shoot)).To(match)
		},

		Entry("shoot is nil",
			nil,
			BeFalse()),
		Entry("no force-delete annotation present",
			&core.Shoot{},
			BeFalse()),
		Entry("force-delete annotation present but value is false",
			&core.Shoot{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{v1beta1constants.AnnotationConfirmationForceDeletion: "0"}}},
			BeFalse()),
		Entry("force-delete annotation present and value is true",
			&core.Shoot{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{v1beta1constants.AnnotationConfirmationForceDeletion: "t"}}},
			BeTrue()),
	)

	Describe("#IsHAControlPlaneConfigured", func() {
		var shoot *core.Shoot

		BeforeEach(func() {
			shoot = &core.Shoot{}
		})

		It("return false when HighAvailability is not set", func() {
			shoot.Spec.ControlPlane = &core.ControlPlane{}
			Expect(IsHAControlPlaneConfigured(shoot)).To(BeFalse())
		})

		It("return false when ControlPlane is not set", func() {
			Expect(IsHAControlPlaneConfigured(shoot)).To(BeFalse())
		})

		It("should return true when HighAvailability is set", func() {
			shoot.Spec.ControlPlane = &core.ControlPlane{
				HighAvailability: &core.HighAvailability{},
			}
			Expect(IsHAControlPlaneConfigured(shoot)).To(BeTrue())
		})
	})

	Describe("#IsMultiZonalShootControlPlane", func() {
		var shoot *core.Shoot

		BeforeEach(func() {
			shoot = &core.Shoot{}
		})

		It("should return false when shoot has no ControlPlane Spec", func() {
			Expect(IsMultiZonalShootControlPlane(shoot)).To(BeFalse())
		})

		It("should return false when shoot has no HighAvailability Spec", func() {
			shoot.Spec.ControlPlane = &core.ControlPlane{}
			Expect(IsMultiZonalShootControlPlane(shoot)).To(BeFalse())
		})

		It("should return false when shoot defines failure tolerance type 'node'", func() {
			shoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeNode}}}
			Expect(IsMultiZonalShootControlPlane(shoot)).To(BeFalse())
		})

		It("should return true when shoot defines failure tolerance type 'zone'", func() {
			shoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}}}
			Expect(IsMultiZonalShootControlPlane(shoot)).To(BeTrue())
		})
	})

	Describe("#IsWorkerless", func() {
		var shoot *core.Shoot

		BeforeEach(func() {
			shoot = &core.Shoot{
				Spec: core.ShootSpec{
					Provider: core.Provider{
						Workers: []core.Worker{
							{
								Name: "worker",
							},
						},
					},
				},
			}
		})

		It("should return false when shoot has workers", func() {
			Expect(IsWorkerless(shoot)).To(BeFalse())
		})

		It("should return true when shoot has zero workers", func() {
			shoot.Spec.Provider.Workers = nil
			Expect(IsWorkerless(shoot)).To(BeTrue())
		})
	})

	DescribeTable("#ShootEnablesSSHAccess",
		func(workers []core.Worker, workersSettings *core.WorkersSettings, expectedResult bool) {
			shoot := &core.Shoot{
				Spec: core.ShootSpec{
					Provider: core.Provider{
						Workers:         workers,
						WorkersSettings: workersSettings,
					},
				},
			}
			Expect(ShootEnablesSSHAccess(shoot)).To(Equal(expectedResult))
		},

		Entry("should return false when shoot provider has zero workers", []core.Worker{}, nil, false),
		Entry("should return true when shoot provider has no WorkersSettings", []core.Worker{{Name: "worker"}}, nil, true),
		Entry("should return true when shoot worker settings has no SSHAccess", []core.Worker{{Name: "worker"}}, &core.WorkersSettings{}, true),
		Entry("should return true when shoot worker settings has SSHAccess set to true", []core.Worker{{Name: "worker"}}, &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: true}}, true),
		Entry("should return false when shoot worker settings has SSHAccess set to false", []core.Worker{{Name: "worker"}}, &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: false}}, false),
	)

	DescribeTable("#GetShootCARotationPhase",
		func(credentials *core.ShootCredentials, expectedPhase core.CredentialsRotationPhase) {
			Expect(GetShootCARotationPhase(credentials)).To(Equal(expectedPhase))
		},

		Entry("credentials nil", nil, core.CredentialsRotationPhase("")),
		Entry("rotation nil", &core.ShootCredentials{}, core.CredentialsRotationPhase("")),
		Entry("ca nil", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{}}, core.CredentialsRotationPhase("")),
		Entry("phase empty", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{CertificateAuthorities: &core.CARotation{}}}, core.CredentialsRotationPhase("")),
		Entry("phase set", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{CertificateAuthorities: &core.CARotation{Phase: core.RotationCompleting}}}, core.RotationCompleting),
	)

	DescribeTable("#GetShootSSHKeypairRotationPhase",
		func(credentials *core.ShootCredentials, expectedPhase core.CredentialsRotationPhase) {
			Expect(GetShootSSHKeypairRotationPhase(credentials)).To(Equal(expectedPhase))
		},
		Entry("credentials nil", nil, core.CredentialsRotationPhase("")),
		Entry("rotation nil", &core.ShootCredentials{}, core.CredentialsRotationPhase("")),
		Entry("sshKeypair nil", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{}}, core.CredentialsRotationPhase("")),
		Entry("phase nil", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{SSHKeypair: &core.ShootSSHKeypairRotation{}}}, core.CredentialsRotationPhase("")),
		Entry("phase empty", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{SSHKeypair: &core.ShootSSHKeypairRotation{Phase: new(core.CredentialsRotationPhase(""))}}}, core.CredentialsRotationPhase("")),
		Entry("phase set", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{SSHKeypair: &core.ShootSSHKeypairRotation{Phase: new(core.RotationPrepared)}}}, core.RotationPrepared),
	)

	DescribeTable("#GetShootServiceAccountKeyRotationPhase",
		func(credentials *core.ShootCredentials, expectedPhase core.CredentialsRotationPhase) {
			Expect(GetShootServiceAccountKeyRotationPhase(credentials)).To(Equal(expectedPhase))
		},

		Entry("credentials nil", nil, core.CredentialsRotationPhase("")),
		Entry("rotation nil", &core.ShootCredentials{}, core.CredentialsRotationPhase("")),
		Entry("serviceAccountKey nil", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{}}, core.CredentialsRotationPhase("")),
		Entry("phase empty", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{ServiceAccountKey: &core.ServiceAccountKeyRotation{}}}, core.CredentialsRotationPhase("")),
		Entry("phase set", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{ServiceAccountKey: &core.ServiceAccountKeyRotation{Phase: core.RotationCompleting}}}, core.RotationCompleting),
	)

	DescribeTable("#GetShootETCDEncryptionKeyRotationPhase",
		func(credentials *core.ShootCredentials, expectedPhase core.CredentialsRotationPhase) {
			Expect(GetShootETCDEncryptionKeyRotationPhase(credentials)).To(Equal(expectedPhase))
		},

		Entry("credentials nil", nil, core.CredentialsRotationPhase("")),
		Entry("rotation nil", &core.ShootCredentials{}, core.CredentialsRotationPhase("")),
		Entry("etcdEncryptionKey nil", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{}}, core.CredentialsRotationPhase("")),
		Entry("phase empty", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{}}}, core.CredentialsRotationPhase("")),
		Entry("phase set", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{Phase: core.RotationCompleting}}}, core.RotationCompleting),
	)

	DescribeTable("#ShouldETCDEncryptionKeyRotationBeAutoCompleteAfterPrepared",
		func(credentials *core.ShootCredentials, autoCompleteAfterPrepared bool) {
			Expect(ShouldETCDEncryptionKeyRotationBeAutoCompleteAfterPrepared(credentials)).To(Equal(autoCompleteAfterPrepared))
		},

		Entry("credentials nil", nil, false),
		Entry("rotation nil", &core.ShootCredentials{}, false),
		Entry("etcdEncryptionKey nil", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{}}, false),
		Entry("AutoCompleteAfterPrepared empty", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{}}}, false),
		Entry("AutoCompleteAfterPrepared true", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{AutoCompleteAfterPrepared: new(true)}}}, true),
		Entry("AutoCompleteAfterPrepared false", &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{AutoCompleteAfterPrepared: new(false)}}}, false),
	)

	Describe("#GetAllZonesFromShoot", func() {
		It("should return an empty list because there are no zones", func() {
			Expect(sets.List(GetAllZonesFromShoot(&core.Shoot{}))).To(BeEmpty())
		})

		It("should return the expected list when there is only one pool", func() {
			Expect(sets.List(GetAllZonesFromShoot(&core.Shoot{
				Spec: core.ShootSpec{
					Provider: core.Provider{
						Workers: []core.Worker{
							{Zones: []string{"a", "b"}},
						},
					},
				},
			}))).To(ConsistOf("a", "b"))
		})

		It("should return the expected list when there are more than one pools", func() {
			Expect(sets.List(GetAllZonesFromShoot(&core.Shoot{
				Spec: core.ShootSpec{
					Provider: core.Provider{
						Workers: []core.Worker{
							{Zones: []string{"a", "c"}},
							{Zones: []string{"b", "d"}},
						},
					},
				},
			}))).To(ConsistOf("a", "b", "c", "d"))
		})
	})

	DescribeTable("#GetShootAuditPolicyConfigMapName",
		func(config *core.KubeAPIServerConfig, expectedName string) {
			Expect(GetShootAuditPolicyConfigMapName(config)).To(Equal(expectedName))
		},

		Entry("KubeAPIServerConfig = nil", nil, ""),
		Entry("AuditConfig = nil", &core.KubeAPIServerConfig{}, ""),
		Entry("AuditPolicy = nil", &core.KubeAPIServerConfig{
			AuditConfig: &core.AuditConfig{},
		}, ""),
		Entry("ConfigMapRef = nil", &core.KubeAPIServerConfig{
			AuditConfig: &core.AuditConfig{
				AuditPolicy: &core.AuditPolicy{},
			},
		}, ""),
		Entry("ConfigMapRef set", &core.KubeAPIServerConfig{
			AuditConfig: &core.AuditConfig{
				AuditPolicy: &core.AuditPolicy{
					ConfigMapRef: &corev1.ObjectReference{Name: "foo"},
				},
			},
		}, "foo"),
	)

	DescribeTable("#GetShootAuditPolicyConfigMapRef",
		func(config *core.KubeAPIServerConfig, expectedRef *corev1.ObjectReference) {
			Expect(GetShootAuditPolicyConfigMapRef(config)).To(Equal(expectedRef))
		},

		Entry("KubeAPIServerConfig = nil", nil, nil),
		Entry("AuditConfig = nil", &core.KubeAPIServerConfig{}, nil),
		Entry("AuditPolicy = nil", &core.KubeAPIServerConfig{
			AuditConfig: &core.AuditConfig{},
		}, nil),
		Entry("ConfigMapRef = nil", &core.KubeAPIServerConfig{
			AuditConfig: &core.AuditConfig{
				AuditPolicy: &core.AuditPolicy{},
			},
		}, nil),
		Entry("ConfigMapRef set", &core.KubeAPIServerConfig{
			AuditConfig: &core.AuditConfig{
				AuditPolicy: &core.AuditPolicy{
					ConfigMapRef: &corev1.ObjectReference{Name: "foo"},
				},
			},
		}, &corev1.ObjectReference{Name: "foo"}),
	)

	DescribeTable("#GetShootAuthenticationConfigurationConfigMapName",
		func(kubeAPIServerConfig *core.KubeAPIServerConfig, expectedName string) {
			authConfigName := GetShootAuthenticationConfigurationConfigMapName(kubeAPIServerConfig)
			Expect(authConfigName).To(Equal(expectedName))
		},

		Entry("KubeAPIServerConfig = nil", nil, ""),
		Entry("StructuredAuthentication = nil", &core.KubeAPIServerConfig{}, ""),
		Entry("ConfigMapName not set", &core.KubeAPIServerConfig{
			StructuredAuthentication: &core.StructuredAuthentication{},
		}, ""),
		Entry("ConfigMapName set", &core.KubeAPIServerConfig{
			StructuredAuthentication: &core.StructuredAuthentication{
				ConfigMapName: "foo",
			},
		}, "foo"),
	)

	DescribeTable("#GetShootAuthorizationConfigurationConfigMapName",
		func(kubeAPIServerConfig *core.KubeAPIServerConfig, expectedName string) {
			authConfigName := GetShootAuthorizationConfigurationConfigMapName(kubeAPIServerConfig)
			Expect(authConfigName).To(Equal(expectedName))
		},

		Entry("KubeAPIServerConfig = nil", nil, ""),
		Entry("StructuredAuthorization = nil", &core.KubeAPIServerConfig{}, ""),
		Entry("ConfigMapName not set", &core.KubeAPIServerConfig{
			StructuredAuthorization: &core.StructuredAuthorization{},
		}, ""),
		Entry("ConfigMapName set", &core.KubeAPIServerConfig{
			StructuredAuthorization: &core.StructuredAuthorization{
				ConfigMapName: "foo",
			},
		}, "foo"),
	)

	DescribeTable("#GetShootServiceAccountConfigIssuer",
		func(kubeAPIServerConfig *core.KubeAPIServerConfig, expectedIssuer *string) {
			Issuer := GetShootServiceAccountConfigIssuer(kubeAPIServerConfig)
			Expect(Issuer).To(Equal(expectedIssuer))
		},

		Entry("KubeAPIServerConfig = nil", nil, nil),
		Entry("ServiceAccountConfig = nil", &core.KubeAPIServerConfig{}, nil),
		Entry("Issuer not set", &core.KubeAPIServerConfig{
			ServiceAccountConfig: &core.ServiceAccountConfig{},
		}, nil),
		Entry("Issuer set", &core.KubeAPIServerConfig{
			ServiceAccountConfig: &core.ServiceAccountConfig{
				Issuer: new("foo"),
			},
		}, new("foo")),
	)

	DescribeTable("#GetShootServiceAccountConfigAcceptedIssuers",
		func(kubeAPIServerConfig *core.KubeAPIServerConfig, expectedAcceptedIssuers []string) {
			AcceptedIssuers := GetShootServiceAccountConfigAcceptedIssuers(kubeAPIServerConfig)
			Expect(AcceptedIssuers).To(Equal(expectedAcceptedIssuers))
		},

		Entry("KubeAPIServerConfig = nil", nil, nil),
		Entry("ServiceAccountConfig = nil", &core.KubeAPIServerConfig{}, nil),
		Entry("AcceptedIssuers not set", &core.KubeAPIServerConfig{
			ServiceAccountConfig: &core.ServiceAccountConfig{},
		}, nil),
		Entry("AcceptedIssuers set", &core.KubeAPIServerConfig{
			ServiceAccountConfig: &core.ServiceAccountConfig{
				AcceptedIssuers: []string{"foo", "bar"},
			},
		}, []string{"foo", "bar"}),
	)

	Describe("#HasManagedIssuer", func() {
		It("should return false when the shoot does not have managed issuer", func() {
			Expect(HasManagedIssuer(&core.Shoot{})).To(BeFalse())
		})

		It("should return true when the shoot has managed issuer", func() {
			shoot := &core.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{"authentication.gardener.cloud/issuer": "managed"},
				},
			}
			Expect(HasManagedIssuer(shoot)).To(BeTrue())
		})
	})

	DescribeTable("#KubernetesDashboardEnabled",
		func(addons *core.Addons, matcher gomegatypes.GomegaMatcher) {
			Expect(KubernetesDashboardEnabled(addons)).To(matcher)
		},

		Entry("addons nil", nil, BeFalse()),
		Entry("kubernetesDashboard nil", &core.Addons{}, BeFalse()),
		Entry("kubernetesDashboard disabled", &core.Addons{KubernetesDashboard: &core.KubernetesDashboard{Addon: core.Addon{Enabled: false}}}, BeFalse()),
		Entry("kubernetesDashboard enabled", &core.Addons{KubernetesDashboard: &core.KubernetesDashboard{Addon: core.Addon{Enabled: true}}}, BeTrue()),
	)

	DescribeTable("#FindPrimaryDNSProvider",
		func(providers []core.DNSProvider, matcher gomegatypes.GomegaMatcher) {
			Expect(FindPrimaryDNSProvider(providers)).To(matcher)
		},

		Entry("no providers", nil, BeNil()),
		Entry("one non primary provider", []core.DNSProvider{{Type: new("provider")}}, BeNil()),
		Entry("one primary provider", []core.DNSProvider{{Type: new("provider"),
			Primary: new(true)}}, Equal(&core.DNSProvider{Type: new("provider"), Primary: new(true)})),
		Entry("multiple w/ one primary provider", []core.DNSProvider{
			{
				Type: new("provider2"),
			},
			{
				Type:    new("provider1"),
				Primary: new(true),
			},
			{
				Type: new("provider3"),
			},
		}, Equal(&core.DNSProvider{Type: new("provider1"), Primary: new(true)})),
		Entry("multiple w/ multiple primary providers", []core.DNSProvider{
			{
				Type:    new("provider1"),
				Primary: new(true),
			},
			{
				Type:    new("provider2"),
				Primary: new(true),
			},
			{
				Type: new("provider3"),
			},
		}, Equal(&core.DNSProvider{Type: new("provider1"), Primary: new(true)})),
	)

	DescribeTable("#CalculateEffectiveKubernetesVersion",
		func(controlPlaneVersion *semver.Version, workerKubernetes *core.WorkerKubernetes, expectedRes *semver.Version) {
			res, err := CalculateEffectiveKubernetesVersion(controlPlaneVersion, workerKubernetes)
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(Equal(expectedRes))
		},

		Entry("workerKubernetes = nil", semver.MustParse("1.2.3"), nil, semver.MustParse("1.2.3")),
		Entry("workerKubernetes.version = nil", semver.MustParse("1.2.3"), &core.WorkerKubernetes{}, semver.MustParse("1.2.3")),
		Entry("workerKubernetes.version != nil", semver.MustParse("1.2.3"), &core.WorkerKubernetes{Version: new("4.5.6")}, semver.MustParse("4.5.6")),
	)

	var (
		sampleShootKubelet = &core.KubeletConfig{
			MaxPods: new(int32(50)),
		}
		sampleWorkerKubelet = &core.KubeletConfig{
			MaxPods: new(int32(100)),
		}
	)

	DescribeTable("#CalculateEffectiveKubeletConfiguration",
		func(shootKubelet *core.KubeletConfig, workerKubernetes *core.WorkerKubernetes, expectedRes *core.KubeletConfig) {
			res := CalculateEffectiveKubeletConfiguration(shootKubelet, workerKubernetes)
			Expect(res).To(Equal(expectedRes))
		},

		Entry("all nil", nil, nil, nil),
		Entry("workerKubernetes = nil", sampleShootKubelet, nil, sampleShootKubelet),
		Entry("workerKubernetes.kubelet = nil", sampleShootKubelet, &core.WorkerKubernetes{}, sampleShootKubelet),
		Entry("workerKubernetes.kubelet != nil", sampleShootKubelet, &core.WorkerKubernetes{Kubelet: sampleWorkerKubelet}, sampleWorkerKubelet),
	)

	DescribeTable("#SystemComponentsAllowed",
		func(worker *core.Worker, allowsSystemComponents bool) {
			Expect(SystemComponentsAllowed(worker)).To(Equal(allowsSystemComponents))
		},
		Entry("no systemComponents section", &core.Worker{}, true),
		Entry("systemComponents.allowed = false", &core.Worker{SystemComponents: &core.WorkerSystemComponents{Allow: false}}, false),
		Entry("systemComponents.allowed = true", &core.Worker{SystemComponents: &core.WorkerSystemComponents{Allow: true}}, true),
	)

	DescribeTable("#GetResourceByName",
		func(resources []core.NamedResourceReference, name string, expected *core.NamedResourceReference) {
			actual := GetResourceByName(resources, name)
			Expect(actual).To(Equal(expected))
		},

		Entry("resources is nil", nil, "foo", nil),
		Entry("resources doesn't contain a resource with the given name",
			[]core.NamedResourceReference{
				{Name: "bar", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "Secret", Name: "bar"}},
				{Name: "baz", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "ConfigMap", Name: "baz"}},
			},
			"foo",
			nil,
		),
		Entry("resources contains a resource with the given name",
			[]core.NamedResourceReference{
				{Name: "bar", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "Secret", Name: "bar"}},
				{Name: "baz", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "ConfigMap", Name: "baz"}},
				{Name: "foo", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "Secret", Name: "foo"}},
			},
			"foo",
			&core.NamedResourceReference{Name: "foo", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "Secret", Name: "foo"}},
		),
	)

	DescribeTable("#AccessRestrictionsAreSupported",
		func(seedAccessRestrictions []core.AccessRestriction, shootAccessRestrictions []core.AccessRestrictionWithOptions, expectation bool) {
			Expect(AccessRestrictionsAreSupported(seedAccessRestrictions, shootAccessRestrictions)).To(Equal(expectation))
		},

		Entry("both have no access restrictions",
			nil,
			nil,
			true,
		),
		Entry("shoot has no access restrictions",
			[]core.AccessRestriction{{Name: "foo"}},
			nil,
			true,
		),
		Entry("seed has no access restrictions",
			nil,
			[]core.AccessRestrictionWithOptions{{AccessRestriction: core.AccessRestriction{Name: "foo"}}},
			false,
		),
		Entry("both have access restrictions and they match",
			[]core.AccessRestriction{{Name: "foo"}},
			[]core.AccessRestrictionWithOptions{{AccessRestriction: core.AccessRestriction{Name: "foo"}}},
			true,
		),
		Entry("both have access restrictions and they don't match",
			[]core.AccessRestriction{{Name: "bar"}},
			[]core.AccessRestrictionWithOptions{{AccessRestriction: core.AccessRestriction{Name: "foo"}}},
			false,
		),
	)

	Describe("#EncryptionProvider", func() {
		const EncryptionProviderType core.EncryptionProviderType = "foo"

		DescribeTable("#GetEncryptionProviderType",
			func(kubeAPIServerConfig *core.KubeAPIServerConfig, expectedProvider string) {
				Expect(string(GetEncryptionProviderType(kubeAPIServerConfig))).To(Equal(expectedProvider))
			},

			Entry("kubeAPIServerConfig is nil", nil, ""),
			Entry("encryptionConfig is nil", &core.KubeAPIServerConfig{}, ""),
			Entry("Provider is empty", &core.KubeAPIServerConfig{EncryptionConfig: &core.EncryptionConfig{}}, ""),
			Entry("Type is nil", &core.KubeAPIServerConfig{
				EncryptionConfig: &core.EncryptionConfig{
					Provider: core.EncryptionProvider{
						Type: nil,
					},
				},
			}, ""),
			Entry("Type is set", &core.KubeAPIServerConfig{
				EncryptionConfig: &core.EncryptionConfig{
					Provider: core.EncryptionProvider{
						Type: new(EncryptionProviderType),
					},
				},
			}, "foo"),
		)

		DescribeTable("#GetEncryptionProviderInStatus",
			func(status core.ShootStatus, expected string) {
				Expect(string(GetEncryptionProviderTypeInStatus(status))).To(Equal(expected))
			},
			Entry("no credentials field", core.ShootStatus{}, ""),
			Entry("without provider", core.ShootStatus{Credentials: &core.ShootCredentials{}}, ""),
			Entry("with provider", core.ShootStatus{
				Credentials: &core.ShootCredentials{
					EncryptionAtRest: &core.EncryptionAtRest{
						Provider: core.EncryptionProviderStatus{
							Type: EncryptionProviderType,
						},
					},
				},
			}, "foo"),
		)
	})

	DescribeTable("#FindWorkerByName",
		func(workers []core.Worker, name string, expectedWorker *core.Worker) {
			Expect(FindWorkerByName(workers, name)).To(Equal(expectedWorker))
		},

		Entry("no workers", nil, "", nil),
		Entry("worker not found", []core.Worker{{Name: "foo"}}, "bar", nil),
		Entry("worker found", []core.Worker{{Name: "foo"}}, "foo", &core.Worker{Name: "foo"}),
	)

	DescribeTable("#IsUpdateStrategyInPlace",
		func(updateStrategy *core.MachineUpdateStrategy, expected bool) {
			Expect(IsUpdateStrategyInPlace(updateStrategy)).To(Equal(expected))
		},

		Entry("with nil", nil, false),
		Entry("with AutoRollingUpdate update strategy", new(core.AutoRollingUpdate), false),
		Entry("with AutoInPlaceUpdate update strategy", new(core.AutoInPlaceUpdate), true),
		Entry("with ManualInPlaceUpdate  update strategy", new(core.ManualInPlaceUpdate), true),
	)

	DescribeTable("#IsLegacyAnonymousAuthenticationSet",
		func(kubeAPIServerConfig *core.KubeAPIServerConfig, expected bool) {
			Expect(IsLegacyAnonymousAuthenticationSet(kubeAPIServerConfig)).To(Equal(expected))
		},
		Entry("kubeAPIServerConfig is nil", nil, false),
		Entry("kubeAPIServerConfig is empty", &core.KubeAPIServerConfig{}, false),
		Entry("EnableAnonymousAuthentication is nil", &core.KubeAPIServerConfig{EnableAnonymousAuthentication: nil}, false),
		Entry("EnableAnonymousAuthentication is false", &core.KubeAPIServerConfig{EnableAnonymousAuthentication: new(false)}, true),
		Entry("EnableAnonymousAuthentication is true", &core.KubeAPIServerConfig{EnableAnonymousAuthentication: new(true)}, true),
	)

	DescribeTable("#IsKubeProxyIPVSMode",
		func(kubeProxyConfig *core.KubeProxyConfig, expected bool) {
			Expect(IsKubeProxyIPVSMode(kubeProxyConfig)).To(Equal(expected))
		},
		Entry("with KubeProxy in IPVS mode", nil, false),
		Entry("with KubeProxy in IPVS mode", &core.KubeProxyConfig{}, false),
		Entry("with KubeProxy in IPVS mode", &core.KubeProxyConfig{Enabled: new(false), Mode: new(core.ProxyModeIPVS)}, false),
		Entry("with KubeProxy in IPVS mode", &core.KubeProxyConfig{Enabled: new(true), Mode: new(core.ProxyModeIPVS)}, true),
		Entry("with KubeProxy in IPTables mode", &core.KubeProxyConfig{Enabled: new(true), Mode: new(core.ProxyModeIPTables)}, false),
	)

	Describe("#IsShootSelfHosted", func() {
		It("should return true (single worker pool with control plane configuration)", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{Provider: core.Provider{Workers: []core.Worker{
				{ControlPlane: &core.WorkerControlPlane{}},
			}}}}
			Expect(IsShootSelfHosted(shoot.Spec.Provider.Workers)).To(BeTrue())
		})

		It("should return true (multiple worker pools, one with control plane configuration)", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{Provider: core.Provider{Workers: []core.Worker{
				{},
				{ControlPlane: &core.WorkerControlPlane{}},
				{},
			}}}}
			Expect(IsShootSelfHosted(shoot.Spec.Provider.Workers)).To(BeTrue())
		})

		It("should return false (no worker pools)", func() {
			shoot := &core.Shoot{}
			Expect(IsShootSelfHosted(shoot.Spec.Provider.Workers)).To(BeFalse())
		})

		It("should return false (worker pools, but none with control plane configuration)", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{Provider: core.Provider{Workers: []core.Worker{
				{},
				{},
				{},
			}}}}
			Expect(IsShootSelfHosted(shoot.Spec.Provider.Workers)).To(BeFalse())
		})
	})

	Describe("#HasManagedInfrastructure", func() {
		It("should return false when both CredentialsBindingName and SecretBindingName are nil", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{CredentialsBindingName: nil, SecretBindingName: nil}}
			Expect(HasManagedInfrastructure(shoot)).To(BeFalse())
		})

		It("should return true when CredentialsBindingName is set", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{CredentialsBindingName: new("binding")}}
			Expect(HasManagedInfrastructure(shoot)).To(BeTrue())
		})

		It("should return true when SecretBindingName is set", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{SecretBindingName: new("binding")}}
			Expect(HasManagedInfrastructure(shoot)).To(BeTrue())
		})
	})

	Describe("#HasControlPlaneExposure", func() {
		It("should return false when shoot has no control plane worker pool", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{Provider: core.Provider{Workers: []core.Worker{{}}}}}
			Expect(HasControlPlaneExposure(shoot)).To(BeFalse())
		})

		It("should return false when shoot has no exposure", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{Provider: core.Provider{Workers: []core.Worker{{ControlPlane: &core.WorkerControlPlane{}}}}}}
			Expect(HasControlPlaneExposure(shoot)).To(BeFalse())
		})

		It("should return false when exposure is empty", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{Provider: core.Provider{Workers: []core.Worker{{ControlPlane: &core.WorkerControlPlane{Exposure: &core.Exposure{}}}}}}}
			Expect(HasControlPlaneExposure(shoot)).To(BeFalse())
		})

		It("should return true for extension-based exposure", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{Provider: core.Provider{Workers: []core.Worker{{ControlPlane: &core.WorkerControlPlane{Exposure: &core.Exposure{Extension: &core.ExtensionExposure{}}}}}}}}
			Expect(HasControlPlaneExposure(shoot)).To(BeTrue())
		})

		It("should return true for DNS-based exposure", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{Provider: core.Provider{Workers: []core.Worker{{ControlPlane: &core.WorkerControlPlane{Exposure: &core.Exposure{DNS: &core.DNSExposure{}}}}}}}}
			Expect(HasControlPlaneExposure(shoot)).To(BeTrue())
		})
	})

	Describe("#ControlPlaneWorkerPoolForShoot", func() {
		It("should return nil because shoot has no workers", func() {
			shoot := &core.Shoot{}
			Expect(ControlPlaneWorkerPoolForShoot(shoot.Spec.Provider.Workers)).To(BeNil())
		})

		It("should return nil because shoot has no worker marked for control plane", func() {
			shoot := &core.Shoot{Spec: core.ShootSpec{Provider: core.Provider{Workers: []core.Worker{{}}}}}
			Expect(ControlPlaneWorkerPoolForShoot(shoot.Spec.Provider.Workers)).To(BeNil())
		})

		It("should return the worker pool", func() {
			worker := core.Worker{
				ControlPlane: &core.WorkerControlPlane{},
				Name:         "cp",
			}
			shoot := &core.Shoot{Spec: core.ShootSpec{Provider: core.Provider{Workers: []core.Worker{worker}}}}
			Expect(ControlPlaneWorkerPoolForShoot(shoot.Spec.Provider.Workers)).To(PointTo(Equal(worker)))
		})
	})

	DescribeTable("#IsETCDEncryptionKeyAutoRotationEnabled",
		func(maintenance *core.Maintenance, expectedResult bool) {
			Expect(IsETCDEncryptionKeyAutoRotationEnabled(maintenance)).To(Equal(expectedResult))
		},

		Entry("should return false when maintenance is nil", nil, false),
		Entry("should return false when AutoRotation is nil", &core.Maintenance{}, false),
		Entry("should return false when Credentials field is nil", &core.Maintenance{AutoRotation: &core.MaintenanceAutoRotation{}}, false),
		Entry("should return false when ETCDEncryptionKey field is nil", &core.Maintenance{AutoRotation: &core.MaintenanceAutoRotation{Credentials: &core.MaintenanceCredentialsAutoRotation{}}}, false),
		Entry("should return false when rotation period is nil",
			&core.Maintenance{
				AutoRotation: &core.MaintenanceAutoRotation{
					Credentials: &core.MaintenanceCredentialsAutoRotation{
						ETCDEncryptionKey: &core.MaintenanceRotationConfig{},
					},
				},
			}, false),
		Entry("should return false when rotation period is zero",
			&core.Maintenance{
				AutoRotation: &core.MaintenanceAutoRotation{
					Credentials: &core.MaintenanceCredentialsAutoRotation{
						ETCDEncryptionKey: &core.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 0},
						},
					},
				},
			}, false),
		Entry("should return true when rotation period is not zero",
			&core.Maintenance{
				AutoRotation: &core.MaintenanceAutoRotation{
					Credentials: &core.MaintenanceCredentialsAutoRotation{
						ETCDEncryptionKey: &core.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 1 * time.Hour},
						},
					},
				},
			}, true),
	)
})
