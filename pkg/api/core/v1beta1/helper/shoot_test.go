// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package helper_test

import (
	"encoding/json"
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

	. "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencore "github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
)

var _ = Describe("Helper", func() {
	var (
		trueVar  = true
		falseVar = false
	)

	DescribeTable("#HibernationIsEnabled",
		func(shoot *gardencorev1beta1.Shoot, hibernated bool) {
			Expect(HibernationIsEnabled(shoot)).To(Equal(hibernated))
		},
		Entry("no hibernation section", &gardencorev1beta1.Shoot{}, false),
		Entry("hibernation.enabled = false", &gardencorev1beta1.Shoot{
			Spec: gardencorev1beta1.ShootSpec{
				Hibernation: &gardencorev1beta1.Hibernation{Enabled: &falseVar},
			},
		}, false),
		Entry("hibernation.enabled = true", &gardencorev1beta1.Shoot{
			Spec: gardencorev1beta1.ShootSpec{
				Hibernation: &gardencorev1beta1.Hibernation{Enabled: &trueVar},
			},
		}, true),
	)

	DescribeTable("#IsShootInHibernation",
		func(shoot *gardencorev1beta1.Shoot, hibernated bool) {
			Expect(IsShootInHibernation(shoot)).To(Equal(hibernated))
		},
		Entry("no hibernation section and status.isHibernated is false", &gardencorev1beta1.Shoot{}, false),
		Entry("no hibernation section and status.isHibernated is true", &gardencorev1beta1.Shoot{
			Status: gardencorev1beta1.ShootStatus{IsHibernated: true},
		}, true),
		Entry("hibernation.enabled unset and status.isHibernated is false", &gardencorev1beta1.Shoot{
			Spec: gardencorev1beta1.ShootSpec{
				Hibernation: &gardencorev1beta1.Hibernation{},
			},
		}, false),
		Entry("hibernation.enabled unset and status.isHibernated is true", &gardencorev1beta1.Shoot{
			Spec: gardencorev1beta1.ShootSpec{
				Hibernation: &gardencorev1beta1.Hibernation{},
			},
			Status: gardencorev1beta1.ShootStatus{IsHibernated: true},
		}, true),
		Entry("hibernation.enabled = false and status.isHibernated is false", &gardencorev1beta1.Shoot{
			Spec: gardencorev1beta1.ShootSpec{
				Hibernation: &gardencorev1beta1.Hibernation{Enabled: &falseVar},
			},
		}, false),
		Entry("hibernation.enabled = false and status.isHibernated is true", &gardencorev1beta1.Shoot{
			Spec: gardencorev1beta1.ShootSpec{
				Hibernation: &gardencorev1beta1.Hibernation{Enabled: &falseVar},
			},
			Status: gardencorev1beta1.ShootStatus{
				IsHibernated: true,
			},
		}, true),
		Entry("hibernation.enabled = true", &gardencorev1beta1.Shoot{
			Spec: gardencorev1beta1.ShootSpec{
				Hibernation: &gardencorev1beta1.Hibernation{Enabled: &trueVar},
			},
		}, true),
	)

	DescribeTable("#ShootWantsClusterAutoscaler",
		func(shoot *gardencorev1beta1.Shoot, wantsAutoscaler bool) {
			Expect(ShootWantsClusterAutoscaler(shoot)).To(Equal(wantsAutoscaler))
		},
		Entry("no workers",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{},
			},
			false),
		Entry("one worker no difference in auto scaler max and min",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Provider: gardencorev1beta1.Provider{
						Workers: []gardencorev1beta1.Worker{{Name: "foo"}},
					},
				},
			},
			false),
		Entry("one worker with difference in auto scaler max and min",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Provider: gardencorev1beta1.Provider{
						Workers: []gardencorev1beta1.Worker{{Name: "foo", Minimum: 1, Maximum: 2}},
					},
				},
			},
			true),
	)

	Describe("#ShootWantsVerticalPodAutoscaler", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{}
		})

		It("should return false", func() {
			shoot.Spec.Kubernetes.VerticalPodAutoscaler = nil
			Expect(ShootWantsVerticalPodAutoscaler(shoot)).To(BeFalse())
		})

		It("should return false", func() {
			shoot.Spec.Kubernetes.VerticalPodAutoscaler = &gardencorev1beta1.VerticalPodAutoscaler{Enabled: false}
			Expect(ShootWantsVerticalPodAutoscaler(shoot)).To(BeFalse())
		})

		It("should return true", func() {
			shoot.Spec.Kubernetes.VerticalPodAutoscaler = &gardencorev1beta1.VerticalPodAutoscaler{Enabled: true}
			Expect(ShootWantsVerticalPodAutoscaler(shoot)).To(BeTrue())
		})
	})

	Context("Shoot Alerts", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{}
		})

		Describe("#ShootIgnoresAlerts", func() {
			It("should not ignore alerts because no annotations given", func() {
				Expect(ShootIgnoresAlerts(shoot)).To(BeFalse())
			})
			It("should not ignore alerts because annotation is not given", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "foo", "bar")
				Expect(ShootIgnoresAlerts(shoot)).To(BeFalse())
			})
			It("should not ignore alerts because annotation value is false", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.AnnotationShootIgnoreAlerts, "false")
				Expect(ShootIgnoresAlerts(shoot)).To(BeFalse())
			})
			It("should ignore alerts because annotation value is true", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.AnnotationShootIgnoreAlerts, "true")
				Expect(ShootIgnoresAlerts(shoot)).To(BeTrue())
			})
		})

		Describe("#ShootWantsAlertManager", func() {
			It("should not want alert manager because alerts are ignored", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.AnnotationShootIgnoreAlerts, "true")
				Expect(ShootWantsAlertManager(shoot)).To(BeFalse())
			})
			It("should not want alert manager because of missing monitoring configuration", func() {
				Expect(ShootWantsAlertManager(shoot)).To(BeFalse())
			})
			It("should not want alert manager because of missing alerting configuration", func() {
				shoot.Spec = gardencorev1beta1.ShootSpec{
					Monitoring: &gardencorev1beta1.Monitoring{},
				}
				Expect(ShootWantsAlertManager(shoot)).To(BeFalse())
			})
			It("should not want alert manager because of missing email configuration", func() {
				shoot.Spec = gardencorev1beta1.ShootSpec{
					Monitoring: &gardencorev1beta1.Monitoring{
						Alerting: &gardencorev1beta1.Alerting{},
					},
				}
				Expect(ShootWantsAlertManager(shoot)).To(BeFalse())
			})
			It("should want alert manager", func() {
				shoot.Spec = gardencorev1beta1.ShootSpec{
					Monitoring: &gardencorev1beta1.Monitoring{
						Alerting: &gardencorev1beta1.Alerting{
							EmailReceivers: []string{"operators@gardener.clou"},
						},
					},
				}
				Expect(ShootWantsAlertManager(shoot)).To(BeTrue())
			})
		})
	})

	var (
		unmanagedType = "unmanaged"
		differentType = "foo"
	)

	DescribeTable("#ShootUsesUnmanagedDNS",
		func(dns *gardencorev1beta1.DNS, expectation bool) {
			shoot := &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					DNS: dns,
				},
			}
			Expect(ShootUsesUnmanagedDNS(shoot)).To(Equal(expectation))
		},

		Entry("no dns", nil, false),
		Entry("no dns providers", &gardencorev1beta1.DNS{}, false),
		Entry("dns providers but no type", &gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{}}}, false),
		Entry("dns providers but different type", &gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{Type: &differentType}}}, false),
		Entry("dns providers and unmanaged type", &gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{Type: &unmanagedType}}}, true),
	)

	DescribeTable("#ShootNeedsForceDeletion",
		func(shoot *gardencorev1beta1.Shoot, match gomegatypes.GomegaMatcher) {
			Expect(ShootNeedsForceDeletion(shoot)).To(match)
		},

		Entry("shoot is nil",
			nil,
			BeFalse()),
		Entry("no force-delete annotation present",
			&gardencorev1beta1.Shoot{},
			BeFalse()),
		Entry("force-delete annotation present but value is false",
			&gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{v1beta1constants.AnnotationConfirmationForceDeletion: "0"}}},
			BeFalse()),
		Entry("force-delete annotation present and value is true",
			&gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{v1beta1constants.AnnotationConfirmationForceDeletion: "t"}}},
			BeTrue()),
	)

	DescribeTable("#HasLiveMigrationAnnotation",
		func(objectMeta metav1.ObjectMeta, match gomegatypes.GomegaMatcher) {
			Expect(HasLiveMigrationAnnotation(objectMeta.Annotations)).To(match)
		},

		Entry("annotations not set",
			metav1.ObjectMeta{},
			BeFalse()),
		Entry("live-migrate annotation not present",
			metav1.ObjectMeta{Annotations: map[string]string{}},
			BeFalse()),
		Entry("live-migrate annotation present but value is false",
			metav1.ObjectMeta{Annotations: map[string]string{v1beta1constants.AnnotationMigrationLiveMigrate: "false"}},
			BeFalse()),
		Entry("live-migrate annotation present but value is unparsable",
			metav1.ObjectMeta{Annotations: map[string]string{v1beta1constants.AnnotationMigrationLiveMigrate: "yes"}},
			BeFalse()),
		Entry("live-migrate annotation present and value is true",
			metav1.ObjectMeta{Annotations: map[string]string{v1beta1constants.AnnotationMigrationLiveMigrate: "true"}},
			BeTrue()),
		Entry("live-migrate annotation present and value is 1",
			metav1.ObjectMeta{Annotations: map[string]string{v1beta1constants.AnnotationMigrationLiveMigrate: "1"}},
			BeTrue()),
	)

	var (
		liveMigratingShoot = func(sourceSeed, destinationSeed string, annotate bool) *gardencorev1beta1.Shoot {
			shoot := &gardencorev1beta1.Shoot{
				Spec:   gardencorev1beta1.ShootSpec{SeedName: new(destinationSeed)},
				Status: gardencorev1beta1.ShootStatus{SeedName: new(sourceSeed)},
			}
			if annotate {
				shoot.Annotations = map[string]string{v1beta1constants.AnnotationMigrationLiveMigrate: "true"}
			}
			return shoot
		}
	)

	DescribeTable("#IsInLiveMigration",
		func(shoot *gardencorev1beta1.Shoot, match gomegatypes.GomegaMatcher) {
			Expect(IsInLiveMigration(shoot)).To(match)
		},

		Entry("annotation set and seed changed", liveMigratingShoot("source", "destination", true), BeTrue()),
		Entry("annotation set but seed unchanged", liveMigratingShoot("seed", "seed", true), BeFalse()),
		Entry("seed changed but annotation missing", liveMigratingShoot("source", "destination", false), BeFalse()),
	)

	DescribeTable("#GetLiveMigrationRole",
		func(shoot *gardencorev1beta1.Shoot, seedName string, expected LiveMigrationRole) {
			Expect(GetLiveMigrationRole(shoot, seedName)).To(Equal(expected))
		},

		Entry("source seed", liveMigratingShoot("source", "destination", true), "source", LiveMigrationRoleSource),
		Entry("destination seed", liveMigratingShoot("source", "destination", true), "destination", LiveMigrationRoleDestination),
		Entry("unrelated seed", liveMigratingShoot("source", "destination", true), "other", LiveMigrationRoleNone),
		Entry("no live migration in progress", liveMigratingShoot("source", "destination", false), "source", LiveMigrationRoleNone),
	)

	Describe("live migration conditions", func() {
		var (
			condition = gardencorev1beta1.Condition{
				Type:   gardencorev1beta1.ShootLiveMigrationSourceEtcdPreparedForPeerJoin,
				Status: gardencorev1beta1.ConditionTrue,
			}
			shootWithCondition = &gardencorev1beta1.Shoot{
				Status: gardencorev1beta1.ShootStatus{
					LiveMigration: &gardencorev1beta1.LiveMigration{
						Conditions: []gardencorev1beta1.Condition{condition},
					},
				},
			}
		)

		It("should return nil conditions when status.liveMigration is unset", func() {
			Expect(GetLiveMigrationConditions(&gardencorev1beta1.Shoot{})).To(BeNil())
			Expect(GetLiveMigrationCondition(&gardencorev1beta1.Shoot{}, condition.Type)).To(BeNil())
			Expect(IsLiveMigrationConditionTrue(&gardencorev1beta1.Shoot{}, condition.Type)).To(BeFalse())
		})

		It("should return the requested condition", func() {
			Expect(GetLiveMigrationConditions(shootWithCondition)).To(ConsistOf(condition))
			Expect(GetLiveMigrationCondition(shootWithCondition, condition.Type)).To(Equal(&condition))
			Expect(IsLiveMigrationConditionTrue(shootWithCondition, condition.Type)).To(BeTrue())
		})

		It("should report false for a missing or false condition", func() {
			Expect(GetLiveMigrationConditions(shootWithCondition)).To(ConsistOf(condition))
			Expect(GetLiveMigrationCondition(shootWithCondition, gardencorev1beta1.ShootLiveMigrationMigrationCompleted)).To(BeNil())
			Expect(IsLiveMigrationConditionTrue(shootWithCondition, gardencorev1beta1.ShootLiveMigrationMigrationCompleted)).To(BeFalse())
		})
	})

	var profile = gardencorev1beta1.SchedulingProfileBinPacking

	DescribeTable("#ShootSchedulingProfile",
		func(shoot *gardencorev1beta1.Shoot, expected *gardencorev1beta1.SchedulingProfile) {
			Expect(ShootSchedulingProfile(shoot)).To(Equal(expected))
		},
		Entry("no kube-scheduler config",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeScheduler: nil,
					},
				},
			},
			nil,
		),
		Entry("kube-scheduler profile is set",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeScheduler: &gardencorev1beta1.KubeSchedulerConfig{
							Profile: &profile,
						},
					},
				},
			},
			&profile,
		),
	)

	Describe("#IsHAControlPlaneConfigured", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{}
		})

		It("return false when HighAvailability is not set", func() {
			shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{}
			Expect(IsHAControlPlaneConfigured(shoot)).To(BeFalse())
		})

		It("return false when ControlPlane is not set", func() {
			Expect(IsHAControlPlaneConfigured(shoot)).To(BeFalse())
		})

		It("should return true when HighAvailability is set", func() {
			shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{
				HighAvailability: &gardencorev1beta1.HighAvailability{},
			}
			Expect(IsHAControlPlaneConfigured(shoot)).To(BeTrue())
		})
	})

	DescribeTable("#IsObservabilityAutoRotationEnabled",
		func(maintenance *gardencorev1beta1.Maintenance, expectedResult bool) {
			shoot := &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Maintenance: maintenance,
				},
			}
			Expect(IsObservabilityAutoRotationEnabled(shoot)).To(Equal(expectedResult))
		},

		Entry("should return false when maintenance is nil", nil, false),
		Entry("should return false when AutoRotation is nil", &gardencorev1beta1.Maintenance{}, false),
		Entry("should return false when Credentials field is nil", &gardencorev1beta1.Maintenance{AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{}}, false),
		Entry("should return false when Observability field is nil", &gardencorev1beta1.Maintenance{AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{}}}, false),
		Entry("should return false when rotation period is nil",
			&gardencorev1beta1.Maintenance{
				AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{
					Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{
						Observability: &gardencorev1beta1.MaintenanceRotationConfig{},
					},
				},
			}, false),
		Entry("should return false when rotation period is zero",
			&gardencorev1beta1.Maintenance{
				AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{
					Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{
						Observability: &gardencorev1beta1.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 0},
						},
					},
				},
			}, false),
		Entry("should return true when rotation period is not zero",
			&gardencorev1beta1.Maintenance{
				AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{
					Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{
						Observability: &gardencorev1beta1.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 1 * time.Hour},
						},
					},
				},
			}, true),
	)

	DescribeTable("#IsSSHKeypairAutoRotationEnabled",
		func(maintenance *gardencorev1beta1.Maintenance, expectedResult bool) {
			shoot := &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Maintenance: maintenance,
				},
			}
			Expect(IsSSHKeypairAutoRotationEnabled(shoot)).To(Equal(expectedResult))
		},

		Entry("should return false when maintenance is nil", nil, false),
		Entry("should return false when AutoRotation is nil", &gardencorev1beta1.Maintenance{}, false),
		Entry("should return false when Credentials field is nil", &gardencorev1beta1.Maintenance{AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{}}, false),
		Entry("should return false when SSHKeypair field is nil", &gardencorev1beta1.Maintenance{AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{}}}, false),
		Entry("should return false when rotation period is nil",
			&gardencorev1beta1.Maintenance{
				AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{
					Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{
						SSHKeypair: &gardencorev1beta1.MaintenanceRotationConfig{},
					},
				},
			}, false),
		Entry("should return false when rotation period is zero",
			&gardencorev1beta1.Maintenance{
				AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{
					Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{
						SSHKeypair: &gardencorev1beta1.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 0},
						},
					},
				},
			}, false),
		Entry("should return true when rotation period is not zero",
			&gardencorev1beta1.Maintenance{
				AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{
					Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{
						SSHKeypair: &gardencorev1beta1.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 1 * time.Hour},
						},
					},
				},
			}, true),
	)

	DescribeTable("#IsETCDEncryptionKeyAutoRotationEnabled",
		func(maintenance *gardencorev1beta1.Maintenance, expectedResult bool) {
			shoot := &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Maintenance: maintenance,
				},
			}
			Expect(IsETCDEncryptionKeyAutoRotationEnabled(shoot)).To(Equal(expectedResult))
		},

		Entry("should return false when maintenance is nil", nil, false),
		Entry("should return false when AutoRotation is nil", &gardencorev1beta1.Maintenance{}, false),
		Entry("should return false when Credentials field is nil", &gardencorev1beta1.Maintenance{AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{}}, false),
		Entry("should return false when ETCDEncryptionKey field is nil", &gardencorev1beta1.Maintenance{AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{}}}, false),
		Entry("should return false when rotation period is nil",
			&gardencorev1beta1.Maintenance{
				AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{
					Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{
						ETCDEncryptionKey: &gardencorev1beta1.MaintenanceRotationConfig{},
					},
				},
			}, false),
		Entry("should return false when rotation period is zero",
			&gardencorev1beta1.Maintenance{
				AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{
					Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{
						ETCDEncryptionKey: &gardencorev1beta1.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 0},
						},
					},
				},
			}, false),
		Entry("should return true when rotation period is not zero",
			&gardencorev1beta1.Maintenance{
				AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{
					Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{
						ETCDEncryptionKey: &gardencorev1beta1.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 1 * time.Hour},
						},
					},
				},
			}, true),
	)

	Describe("rotation period passed", func() {
		creationTimestamp := metav1.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		rotationPeriod := 2 * time.Hour

		DescribeTable("#SSHKeypairRotationPassedRotationPeriod",
			func(credentials *gardencorev1beta1.ShootCredentials, now time.Time, expectedResult bool) {
				shoot := &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{CreationTimestamp: creationTimestamp},
					Status:     gardencorev1beta1.ShootStatus{Credentials: credentials},
				}
				Expect(SSHKeypairRotationPassedRotationPeriod(shoot, now, metav1.Duration{Duration: rotationPeriod})).To(Equal(expectedResult))
			},

			Entry("should return false when the shoot age is less than rotation period", nil,
				creationTimestamp.Add(time.Hour), false),
			Entry("should use shoot creation time when rotation status is absent", nil,
				creationTimestamp.Add(3*time.Hour), true),
			Entry("should return false when the rotation period has not passed since the last completion time",
				&gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{LastCompletionTime: new(metav1.NewTime(creationTimestamp.Add(2 * time.Hour)))}}},
				creationTimestamp.Add(3*time.Hour), false),
			Entry("should return true when the rotation period has passed since the last completion time",
				&gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{LastCompletionTime: new(metav1.NewTime(creationTimestamp.Add(2 * time.Hour)))}}},
				creationTimestamp.Add(5*time.Hour), true),
		)

		DescribeTable("#ObservabilityRotationPassedRotationPeriod",
			func(credentials *gardencorev1beta1.ShootCredentials, now time.Time, expectedResult bool) {
				shoot := &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{CreationTimestamp: creationTimestamp},
					Status:     gardencorev1beta1.ShootStatus{Credentials: credentials},
				}
				Expect(ObservabilityRotationPassedRotationPeriod(shoot, now, metav1.Duration{Duration: rotationPeriod})).To(Equal(expectedResult))
			},

			Entry("should return false when the shoot age is less than rotation period", nil,
				creationTimestamp.Add(time.Hour), false),
			Entry("should use shoot creation time when rotation status is absent", nil,
				creationTimestamp.Add(3*time.Hour), true),
			Entry("should return false when the rotation period has not passed since the last completion time",
				&gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{LastCompletionTime: new(metav1.NewTime(creationTimestamp.Add(2 * time.Hour)))}}},
				creationTimestamp.Add(3*time.Hour), false),
			Entry("should return true when the rotation period has passed since the last completion time",
				&gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{LastCompletionTime: new(metav1.NewTime(creationTimestamp.Add(2 * time.Hour)))}}},
				creationTimestamp.Add(5*time.Hour), true),
		)

		DescribeTable("#ETCDEncryptionKeyRotationPassedRotationPeriod",
			func(credentials *gardencorev1beta1.ShootCredentials, now time.Time, expectedResult bool) {
				shoot := &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{CreationTimestamp: creationTimestamp},
					Status:     gardencorev1beta1.ShootStatus{Credentials: credentials},
				}
				Expect(ETCDEncryptionKeyRotationPassedRotationPeriod(shoot, now, metav1.Duration{Duration: rotationPeriod})).To(Equal(expectedResult))
			},

			Entry("should return false when the shoot age is less than rotation period", nil,
				creationTimestamp.Add(time.Hour), false),
			Entry("should use shoot creation time when rotation status is absent", nil,
				creationTimestamp.Add(3*time.Hour), true),
			Entry("should return false when the rotation period has not passed since the last completion time",
				&gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{LastCompletionTime: new(metav1.NewTime(creationTimestamp.Add(2 * time.Hour)))}}},
				creationTimestamp.Add(3*time.Hour), false),
			Entry("should return true when the rotation period has passed since the last completion time",
				&gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{LastCompletionTime: new(metav1.NewTime(creationTimestamp.Add(2 * time.Hour)))}}},
				creationTimestamp.Add(5*time.Hour), true),
		)
	})

	Describe("#IsMultiZonalShootControlPlane", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{}
		})

		It("should return false when shoot has no ControlPlane Spec", func() {
			Expect(IsMultiZonalShootControlPlane(shoot)).To(BeFalse())
		})

		It("should return false when shoot has no HighAvailability Spec", func() {
			shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{}
			Expect(IsMultiZonalShootControlPlane(shoot)).To(BeFalse())
		})

		It("should return false when shoot defines failure tolerance type 'node'", func() {
			shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{HighAvailability: &gardencorev1beta1.HighAvailability{FailureTolerance: gardencorev1beta1.FailureTolerance{Type: gardencorev1beta1.FailureToleranceTypeNode}}}
			Expect(IsMultiZonalShootControlPlane(shoot)).To(BeFalse())
		})

		It("should return true when shoot defines failure tolerance type 'zone'", func() {
			shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{HighAvailability: &gardencorev1beta1.HighAvailability{FailureTolerance: gardencorev1beta1.FailureTolerance{Type: gardencorev1beta1.FailureToleranceTypeZone}}}
			Expect(IsMultiZonalShootControlPlane(shoot)).To(BeTrue())
		})
	})

	Describe("#IsWorkerless", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Provider: gardencorev1beta1.Provider{
						Workers: []gardencorev1beta1.Worker{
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
		func(workers []gardencorev1beta1.Worker, workersSettings *gardencorev1beta1.WorkersSettings, expectedResult bool) {
			shoot := &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Provider: gardencorev1beta1.Provider{
						Workers:         workers,
						WorkersSettings: workersSettings,
					},
				},
			}
			Expect(ShootEnablesSSHAccess(shoot)).To(Equal(expectedResult))
		},

		Entry("should return false when shoot provider has zero workers", nil, nil, false),
		Entry("should return true when shoot provider has no WorkersSettings", []gardencorev1beta1.Worker{{}}, nil, true),
		Entry("should return true when shoot worker settings has no SSHAccess", []gardencorev1beta1.Worker{{}}, &gardencorev1beta1.WorkersSettings{}, true),
		Entry("should return true when shoot worker settings has SSHAccess set to true", []gardencorev1beta1.Worker{{}}, &gardencorev1beta1.WorkersSettings{SSHAccess: &gardencorev1beta1.SSHAccess{Enabled: true}}, true),
		Entry("should return false when shoot worker settings has SSHAccess set to false", []gardencorev1beta1.Worker{{}}, &gardencorev1beta1.WorkersSettings{SSHAccess: &gardencorev1beta1.SSHAccess{Enabled: false}}, false),
	)

	Describe("#GetFailureToleranceType", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{}
		})

		It("should return 'nil' when ControlPlane is empty", func() {
			shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{}
			Expect(GetFailureToleranceType(shoot)).To(BeNil())
		})

		It("should return type 'node' when set in ControlPlane.HighAvailability", func() {
			shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{
				HighAvailability: &gardencorev1beta1.HighAvailability{FailureTolerance: gardencorev1beta1.FailureTolerance{Type: gardencorev1beta1.FailureToleranceTypeNode}},
			}
			Expect(GetFailureToleranceType(shoot)).To(PointTo(Equal(gardencorev1beta1.FailureToleranceTypeNode)))
		})
	})

	DescribeTable("#GetShootCARotationPhase",
		func(credentials *gardencorev1beta1.ShootCredentials, expectedPhase gardencorev1beta1.CredentialsRotationPhase) {
			Expect(GetShootCARotationPhase(credentials)).To(Equal(expectedPhase))
		},

		Entry("credentials nil", nil, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("rotation nil", &gardencorev1beta1.ShootCredentials{}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("ca nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase empty", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{CertificateAuthorities: &gardencorev1beta1.CARotation{}}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase set", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{CertificateAuthorities: &gardencorev1beta1.CARotation{Phase: gardencorev1beta1.RotationCompleting}}}, gardencorev1beta1.RotationCompleting),
	)

	Describe("#MutateShootCARotation", func() {
		It("should do nothing when mutate function is nil", func() {
			shoot := &gardencorev1beta1.Shoot{}
			MutateShootCARotation(shoot, nil)
			Expect(GetShootCARotationPhase(shoot.Status.Credentials)).To(BeEmpty())
		})

		DescribeTable("mutate function not nil",
			func(shoot *gardencorev1beta1.Shoot, phase gardencorev1beta1.CredentialsRotationPhase) {
				MutateShootCARotation(shoot, func(rotation *gardencorev1beta1.CARotation) {
					rotation.Phase = phase
				})
				Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase).To(Equal(phase))
			},

			Entry("credentials nil", &gardencorev1beta1.Shoot{}, gardencorev1beta1.RotationCompleting),
			Entry("rotation nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{}}}, gardencorev1beta1.RotationCompleting),
			Entry("certificateAuthorities nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}}}, gardencorev1beta1.RotationCompleting),
			Entry("certificateAuthorities non-nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{CertificateAuthorities: &gardencorev1beta1.CARotation{}}}}}, gardencorev1beta1.RotationCompleting),
		)
	})

	DescribeTable("#GetShootSSHKeypairRotationPhase",
		func(credentials *gardencorev1beta1.ShootCredentials, expectedPhase gardencorev1beta1.CredentialsRotationPhase) {
			Expect(GetShootSSHKeypairRotationPhase(credentials)).To(Equal(expectedPhase))
		},
		Entry("credentials nil", nil, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("rotation nil", &gardencorev1beta1.ShootCredentials{}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("sshKeypair nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{}}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase empty", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{Phase: new(gardencorev1beta1.CredentialsRotationPhase(""))}}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase set", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{Phase: new(gardencorev1beta1.RotationPrepared)}}}, gardencorev1beta1.RotationPrepared),
	)

	Describe("#MutateShootSSHKeypairRotation", func() {
		It("should do nothing when mutate function is nil", func() {
			shoot := &gardencorev1beta1.Shoot{}
			MutateShootSSHKeypairRotation(shoot, nil)
			Expect(shoot.Status.Credentials).To(BeNil())
		})

		DescribeTable("mutate function not nil",
			func(shoot *gardencorev1beta1.Shoot, lastInitiationTime metav1.Time) {
				MutateShootSSHKeypairRotation(shoot, func(rotation *gardencorev1beta1.ShootSSHKeypairRotation) {
					rotation.LastInitiationTime = &lastInitiationTime
				})
				Expect(shoot.Status.Credentials.Rotation.SSHKeypair.LastInitiationTime).To(PointTo(Equal(lastInitiationTime)))
			},

			Entry("credentials nil", &gardencorev1beta1.Shoot{}, metav1.Now()),
			Entry("rotation nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{}}}, metav1.Now()),
			Entry("sshKeypair nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}}}, metav1.Now()),
			Entry("sshKeypair non-nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{}}}}}, metav1.Now()),
		)
	})

	DescribeTable("#IsShootSSHKeypairRotationInitiationTimeAfterLastCompletionTime",
		func(credentials *gardencorev1beta1.ShootCredentials, matcher gomegatypes.GomegaMatcher) {
			Expect(IsShootSSHKeypairRotationInitiationTimeAfterLastCompletionTime(credentials)).To(matcher)
		},

		Entry("credentials nil", nil, BeFalse()),
		Entry("rotation nil", &gardencorev1beta1.ShootCredentials{}, BeFalse()),
		Entry("sshKeypair nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}, BeFalse()),
		Entry("lastInitiationTime nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{}}}, BeFalse()),
		Entry("lastCompletionTime nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}}}}, BeTrue()),
		Entry("lastCompletionTime before lastInitiationTime", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}, LastCompletionTime: &metav1.Time{Time: metav1.Now().Add(-time.Minute)}}}}, BeTrue()),
		Entry("lastCompletionTime equal lastInitiationTime", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}, LastCompletionTime: &metav1.Time{Time: metav1.Now().Time}}}}, BeFalse()),
		Entry("lastCompletionTime after lastInitiationTime", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{SSHKeypair: &gardencorev1beta1.ShootSSHKeypairRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}, LastCompletionTime: &metav1.Time{Time: metav1.Now().Add(time.Minute)}}}}, BeFalse()),
	)

	Describe("#MutateObservabilityRotation", func() {
		It("should do nothing when mutate function is nil", func() {
			shoot := &gardencorev1beta1.Shoot{}
			MutateObservabilityRotation(shoot, nil)
			Expect(shoot.Status.Credentials).To(BeNil())
		})

		DescribeTable("mutate function not nil",
			func(shoot *gardencorev1beta1.Shoot, lastInitiationTime metav1.Time) {
				MutateObservabilityRotation(shoot, func(rotation *gardencorev1beta1.ObservabilityRotation) {
					rotation.LastInitiationTime = &lastInitiationTime
				})
				Expect(shoot.Status.Credentials.Rotation.Observability.LastInitiationTime).To(PointTo(Equal(lastInitiationTime)))
			},

			Entry("credentials nil", &gardencorev1beta1.Shoot{}, metav1.Now()),
			Entry("rotation nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{}}}, metav1.Now()),
			Entry("observability nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}}}, metav1.Now()),
			Entry("observability non-nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{}}}}}, metav1.Now()),
		)
	})

	DescribeTable("#IsShootObservabilityRotationInitiationTimeAfterLastCompletionTime",
		func(credentials *gardencorev1beta1.ShootCredentials, matcher gomegatypes.GomegaMatcher) {
			Expect(IsShootObservabilityRotationInitiationTimeAfterLastCompletionTime(credentials)).To(matcher)
		},

		Entry("credentials nil", nil, BeFalse()),
		Entry("rotation nil", &gardencorev1beta1.ShootCredentials{}, BeFalse()),
		Entry("observability nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}, BeFalse()),
		Entry("lastInitiationTime nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{}}}, BeFalse()),
		Entry("lastCompletionTime nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}}}}, BeTrue()),
		Entry("lastCompletionTime before lastInitiationTime", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}, LastCompletionTime: &metav1.Time{Time: metav1.Now().Add(-time.Minute)}}}}, BeTrue()),
		Entry("lastCompletionTime equal lastInitiationTime", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}, LastCompletionTime: &metav1.Time{Time: metav1.Now().Time}}}}, BeFalse()),
		Entry("lastCompletionTime after lastInitiationTime", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{Observability: &gardencorev1beta1.ObservabilityRotation{LastInitiationTime: &metav1.Time{Time: metav1.Now().Time}, LastCompletionTime: &metav1.Time{Time: metav1.Now().Add(time.Minute)}}}}, BeFalse()),
	)

	DescribeTable("#GetShootServiceAccountKeyRotationPhase",
		func(credentials *gardencorev1beta1.ShootCredentials, expectedPhase gardencorev1beta1.CredentialsRotationPhase) {
			Expect(GetShootServiceAccountKeyRotationPhase(credentials)).To(Equal(expectedPhase))
		},

		Entry("credentials nil", nil, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("rotation nil", &gardencorev1beta1.ShootCredentials{}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("serviceAccountKey nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase empty", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ServiceAccountKey: &gardencorev1beta1.ServiceAccountKeyRotation{}}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase set", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ServiceAccountKey: &gardencorev1beta1.ServiceAccountKeyRotation{Phase: gardencorev1beta1.RotationCompleting}}}, gardencorev1beta1.RotationCompleting),
	)

	Describe("#MutateShootServiceAccountKeyRotation", func() {
		It("should do nothing when mutate function is nil", func() {
			shoot := &gardencorev1beta1.Shoot{}
			MutateShootServiceAccountKeyRotation(shoot, nil)
			Expect(GetShootServiceAccountKeyRotationPhase(shoot.Status.Credentials)).To(BeEmpty())
		})

		DescribeTable("mutate function not nil",
			func(shoot *gardencorev1beta1.Shoot, phase gardencorev1beta1.CredentialsRotationPhase) {
				MutateShootServiceAccountKeyRotation(shoot, func(rotation *gardencorev1beta1.ServiceAccountKeyRotation) {
					rotation.Phase = phase
				})
				Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase).To(Equal(phase))
			},

			Entry("credentials nil", &gardencorev1beta1.Shoot{}, gardencorev1beta1.RotationCompleting),
			Entry("rotation nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{}}}, gardencorev1beta1.RotationCompleting),
			Entry("serviceAccountKey nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}}}, gardencorev1beta1.RotationCompleting),
			Entry("serviceAccountKey non-nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ServiceAccountKey: &gardencorev1beta1.ServiceAccountKeyRotation{}}}}}, gardencorev1beta1.RotationCompleting),
		)
	})

	DescribeTable("#GetShootETCDEncryptionKeyRotationPhase",
		func(credentials *gardencorev1beta1.ShootCredentials, expectedPhase gardencorev1beta1.CredentialsRotationPhase) {
			Expect(GetShootETCDEncryptionKeyRotationPhase(credentials)).To(Equal(expectedPhase))
		},

		Entry("credentials nil", nil, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("rotation nil", &gardencorev1beta1.ShootCredentials{}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("etcdEncryptionKey nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase empty", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{}}}, gardencorev1beta1.CredentialsRotationPhase("")),
		Entry("phase set", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{Phase: gardencorev1beta1.RotationCompleting}}}, gardencorev1beta1.RotationCompleting),
	)

	DescribeTable("#ShouldETCDEncryptionKeyRotationBeAutoCompleteAfterPrepared",
		func(credentials *gardencorev1beta1.ShootCredentials, autoCompleteAfterPrepared bool) {
			Expect(ShouldETCDEncryptionKeyRotationBeAutoCompleteAfterPrepared(credentials)).To(Equal(autoCompleteAfterPrepared))
		},

		Entry("credentials nil", nil, false),
		Entry("rotation nil", &gardencorev1beta1.ShootCredentials{}, false),
		Entry("etcdEncryptionKey nil", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}, false),
		Entry("AutoCompleteAfterPrepared empty", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{}}}, false),
		Entry("AutoCompleteAfterPrepared true", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{AutoCompleteAfterPrepared: new(true)}}}, true),
		Entry("AutoCompleteAfterPrepared false", &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{AutoCompleteAfterPrepared: new(false)}}}, false),
	)

	Describe("#MutateShootETCDEncryptionKeyRotation", func() {
		It("should do nothing when mutate function is nil", func() {
			shoot := &gardencorev1beta1.Shoot{}
			MutateShootETCDEncryptionKeyRotation(shoot, nil)
			Expect(GetShootETCDEncryptionKeyRotationPhase(shoot.Status.Credentials)).To(BeEmpty())
		})

		DescribeTable("mutate function not nil",
			func(shoot *gardencorev1beta1.Shoot, phase gardencorev1beta1.CredentialsRotationPhase) {
				MutateShootETCDEncryptionKeyRotation(shoot, func(rotation *gardencorev1beta1.ETCDEncryptionKeyRotation) {
					rotation.Phase = phase
				})
				Expect(shoot.Status.Credentials.Rotation.ETCDEncryptionKey.Phase).To(Equal(phase))
			},

			Entry("credentials nil", &gardencorev1beta1.Shoot{}, gardencorev1beta1.RotationCompleting),
			Entry("rotation nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{}}}, gardencorev1beta1.RotationCompleting),
			Entry("etcdEncryptionKey nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{}}}}, gardencorev1beta1.RotationCompleting),
			Entry("etcdEncryptionKey non-nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{Rotation: &gardencorev1beta1.ShootCredentialsRotation{ETCDEncryptionKey: &gardencorev1beta1.ETCDEncryptionKeyRotation{}}}}}, gardencorev1beta1.RotationCompleting),
		)
	})

	Describe("#MutateShootWorkerPoolRollout", func() {
		It("should do nothing when mutate function is nil", func() {
			shoot := &gardencorev1beta1.Shoot{}
			MutateShootWorkerPoolRollout(shoot, nil)
			Expect(shoot.Status.ManualWorkerPoolRollout).To(BeNil())
		})

		DescribeTable("mutate function not nil",
			func(shoot *gardencorev1beta1.Shoot, pendingRollouts []gardencorev1beta1.PendingWorkersRollout) {
				MutateShootWorkerPoolRollout(shoot, func(rollout *gardencorev1beta1.ManualWorkerPoolRollout) {
					rollout.PendingWorkersRollouts = pendingRollouts
				})
				Expect(shoot.Status.ManualWorkerPoolRollout.PendingWorkersRollouts).To(Equal(pendingRollouts))
			},

			Entry("status nil", &gardencorev1beta1.Shoot{}, []gardencorev1beta1.PendingWorkersRollout{
				{Name: "worker1", LastInitiationTime: &metav1.Time{Time: time.Now()}},
			}),
			Entry("manualWorkerPoolRollout nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{}}, []gardencorev1beta1.PendingWorkersRollout{
				{Name: "worker2", LastInitiationTime: &metav1.Time{Time: time.Now()}},
			}),
			Entry("manualWorkerPoolRollout non-nil", &gardencorev1beta1.Shoot{Status: gardencorev1beta1.ShootStatus{ManualWorkerPoolRollout: &gardencorev1beta1.ManualWorkerPoolRollout{}}}, []gardencorev1beta1.PendingWorkersRollout{
				{Name: "worker3", LastInitiationTime: &metav1.Time{Time: time.Now()}},
			}),
			Entry("empty pending rollouts", &gardencorev1beta1.Shoot{}, []gardencorev1beta1.PendingWorkersRollout{}),
		)
	})

	Describe("#GetAllZonesFromShoot", func() {
		It("should return an empty list because there are no zones", func() {
			Expect(sets.List(GetAllZonesFromShoot(&gardencorev1beta1.Shoot{}))).To(BeEmpty())
		})

		It("should return the expected list when there is only one pool", func() {
			Expect(sets.List(GetAllZonesFromShoot(&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Provider: gardencorev1beta1.Provider{
						Workers: []gardencorev1beta1.Worker{
							{Zones: []string{"a", "b"}},
						},
					},
				},
			}))).To(ConsistOf("a", "b"))
		})

		It("should return the expected list when there are more than one pools", func() {
			Expect(sets.List(GetAllZonesFromShoot(&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Provider: gardencorev1beta1.Provider{
						Workers: []gardencorev1beta1.Worker{
							{Zones: []string{"a", "c"}},
							{Zones: []string{"b", "d"}},
						},
					},
				},
			}))).To(ConsistOf("a", "b", "c", "d"))
		})
	})

	Describe("ShootItems", func() {
		Describe("#Union", func() {
			It("tests if provided two sets of shoot slices will return ", func() {
				shootList1 := gardencorev1beta1.ShootList{
					Items: []gardencorev1beta1.Shoot{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name:      "shoot1",
								Namespace: "namespace1",
							},
						},
						{
							ObjectMeta: metav1.ObjectMeta{
								Name:      "shoot2",
								Namespace: "namespace1",
							},
						}, {
							ObjectMeta: metav1.ObjectMeta{
								Name:      "shoot3",
								Namespace: "namespace2",
							},
						},
					},
				}

				shootList2 := gardencorev1beta1.ShootList{
					Items: []gardencorev1beta1.Shoot{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name:      "shoot2",
								Namespace: "namespace2",
							},
						},
						{
							ObjectMeta: metav1.ObjectMeta{
								Name:      "shoot1",
								Namespace: "namespace1",
							},
						}, {
							ObjectMeta: metav1.ObjectMeta{
								Name:      "shoot3",
								Namespace: "namespace3",
							},
						},
					},
				}

				s := ShootItems(shootList1)
				s2 := ShootItems(shootList2)
				shootSet := s.Union(&s2)

				Expect(shootSet).To(HaveLen(5))
			})

			It("should not fail if one of the lists is empty", func() {
				shootList1 := gardencorev1beta1.ShootList{
					Items: []gardencorev1beta1.Shoot{},
				}

				shootList2 := gardencorev1beta1.ShootList{
					Items: []gardencorev1beta1.Shoot{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name:      "shoot2",
								Namespace: "namespace2",
							},
						},
						{
							ObjectMeta: metav1.ObjectMeta{
								Name:      "shoot1",
								Namespace: "namespace1",
							},
						}, {
							ObjectMeta: metav1.ObjectMeta{
								Name:      "shoot3",
								Namespace: "namespace3",
							},
						},
					},
				}

				s := ShootItems(shootList1)
				s2 := ShootItems(shootList2)
				shootSet := s.Union(&s2)
				Expect(shootSet).To(HaveLen(3))

				shootSet2 := s2.Union(&s)
				Expect(shootSet).To(HaveLen(3))
				Expect(shootSet).To(ConsistOf(shootSet2))

			})
		})

		It("should not fail if no items", func() {
			shootList1 := gardencorev1beta1.ShootList{}

			shootList2 := gardencorev1beta1.ShootList{}

			s := ShootItems(shootList1)
			s2 := ShootItems(shootList2)
			shootSet := s.Union(&s2)
			Expect(shootSet).To(BeEmpty())
		})
	})

	DescribeTable("#GetShootAuditPolicyConfigMapName",
		func(config *gardencorev1beta1.KubeAPIServerConfig, expectedName string) {
			Expect(GetShootAuditPolicyConfigMapName(config)).To(Equal(expectedName))
		},

		Entry("KubeAPIServerConfig = nil", nil, ""),
		Entry("AuditConfig = nil", &gardencorev1beta1.KubeAPIServerConfig{}, ""),
		Entry("AuditPolicy = nil", &gardencorev1beta1.KubeAPIServerConfig{
			AuditConfig: &gardencorev1beta1.AuditConfig{},
		}, ""),
		Entry("ConfigMapRef = nil", &gardencorev1beta1.KubeAPIServerConfig{
			AuditConfig: &gardencorev1beta1.AuditConfig{
				AuditPolicy: &gardencorev1beta1.AuditPolicy{},
			},
		}, ""),
		Entry("ConfigMapRef set", &gardencorev1beta1.KubeAPIServerConfig{
			AuditConfig: &gardencorev1beta1.AuditConfig{
				AuditPolicy: &gardencorev1beta1.AuditPolicy{
					ConfigMapRef: &corev1.ObjectReference{Name: "foo"},
				},
			},
		}, "foo"),
	)

	DescribeTable("#GetShootAuditPolicyConfigMapRef",
		func(config *gardencorev1beta1.KubeAPIServerConfig, expectedRef *corev1.ObjectReference) {
			Expect(GetShootAuditPolicyConfigMapRef(config)).To(Equal(expectedRef))
		},

		Entry("KubeAPIServerConfig = nil", nil, nil),
		Entry("AuditConfig = nil", &gardencorev1beta1.KubeAPIServerConfig{}, nil),
		Entry("AuditPolicy = nil", &gardencorev1beta1.KubeAPIServerConfig{
			AuditConfig: &gardencorev1beta1.AuditConfig{},
		}, nil),
		Entry("ConfigMapRef = nil", &gardencorev1beta1.KubeAPIServerConfig{
			AuditConfig: &gardencorev1beta1.AuditConfig{
				AuditPolicy: &gardencorev1beta1.AuditPolicy{},
			},
		}, nil),
		Entry("ConfigMapRef set", &gardencorev1beta1.KubeAPIServerConfig{
			AuditConfig: &gardencorev1beta1.AuditConfig{
				AuditPolicy: &gardencorev1beta1.AuditPolicy{
					ConfigMapRef: &corev1.ObjectReference{Name: "foo"},
				},
			},
		}, &corev1.ObjectReference{Name: "foo"}),
	)

	DescribeTable("#GetShootAuthenticationConfigurationConfigMapName",
		func(kubeAPIServerConfig *gardencorev1beta1.KubeAPIServerConfig, expectedName string) {
			authConfigName := GetShootAuthenticationConfigurationConfigMapName(kubeAPIServerConfig)
			Expect(authConfigName).To(Equal(expectedName))
		},

		Entry("KubeAPIServerConfig = nil", nil, ""),
		Entry("StructuredAuthentication = nil", &gardencorev1beta1.KubeAPIServerConfig{}, ""),
		Entry("ConfigMapName not set", &gardencorev1beta1.KubeAPIServerConfig{
			StructuredAuthentication: &gardencorev1beta1.StructuredAuthentication{},
		}, ""),
		Entry("ConfigMapName set", &gardencorev1beta1.KubeAPIServerConfig{
			StructuredAuthentication: &gardencorev1beta1.StructuredAuthentication{
				ConfigMapName: "foo",
			},
		}, "foo"),
	)

	DescribeTable("#GetShootAuthorizationConfigurationConfigMapName",
		func(kubeAPIServerConfig *gardencorev1beta1.KubeAPIServerConfig, expectedName string) {
			authConfigName := GetShootAuthorizationConfigurationConfigMapName(kubeAPIServerConfig)
			Expect(authConfigName).To(Equal(expectedName))
		},

		Entry("KubeAPIServerConfig = nil", nil, ""),
		Entry("StructuredAuthorization = nil", &gardencorev1beta1.KubeAPIServerConfig{}, ""),
		Entry("ConfigMapName not set", &gardencorev1beta1.KubeAPIServerConfig{
			StructuredAuthorization: &gardencorev1beta1.StructuredAuthorization{},
		}, ""),
		Entry("ConfigMapName set", &gardencorev1beta1.KubeAPIServerConfig{
			StructuredAuthorization: &gardencorev1beta1.StructuredAuthorization{
				ConfigMapName: "foo",
			},
		}, "foo"),
	)

	DescribeTable("#GetShootAuthorizationConfiguration",
		func(kubeAPIServerConfig *gardencorev1beta1.KubeAPIServerConfig, expectedResult *gardencorev1beta1.StructuredAuthorization) {
			Expect(GetShootAuthorizationConfiguration(kubeAPIServerConfig)).To(Equal(expectedResult))
		},

		Entry("KubeAPIServerConfig = nil", nil, nil),
		Entry("StructuredAuthorization not set", &gardencorev1beta1.KubeAPIServerConfig{}, nil),
		Entry("StructuredAuthorization set", &gardencorev1beta1.KubeAPIServerConfig{StructuredAuthorization: &gardencorev1beta1.StructuredAuthorization{}}, &gardencorev1beta1.StructuredAuthorization{}),
	)

	DescribeTable("#KubeAPIServerFeatureGateDisabled",
		func(shoot *gardencorev1beta1.Shoot, featureGate string, expected bool) {
			actual := KubeAPIServerFeatureGateDisabled(shoot, featureGate)
			Expect(actual).To(Equal(expected))
		},

		Entry("with kubeAPIServerConfig=nil",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeAPIServer: nil,
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("with kubeAPIServerConfig.featureGates=nil",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeAPIServer: &gardencorev1beta1.KubeAPIServerConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: nil,
							},
						},
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("when feature gate does not exist",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeAPIServer: &gardencorev1beta1.KubeAPIServerConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: map[string]bool{
									"FooBaz": true,
								},
							},
						},
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("when feature gate exists and is enabled",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeAPIServer: &gardencorev1beta1.KubeAPIServerConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: map[string]bool{
									"FooBar": true,
								},
							},
						},
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("when feature gate exists and is disabled",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeAPIServer: &gardencorev1beta1.KubeAPIServerConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: map[string]bool{
									"FooBar": false,
								},
							},
						},
					},
				},
			},
			"FooBar",
			true,
		),
	)

	DescribeTable("#KubeControllerManagerFeatureGateDisabled",
		func(shoot *gardencorev1beta1.Shoot, featureGate string, expected bool) {
			actual := KubeControllerManagerFeatureGateDisabled(shoot, featureGate)
			Expect(actual).To(Equal(expected))
		},

		Entry("with kubeControllerManager=nil",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeControllerManager: nil,
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("with kubeControllerManager.featureGates=nil",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeControllerManager: &gardencorev1beta1.KubeControllerManagerConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: nil,
							},
						},
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("when feature gate does not exist",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeControllerManager: &gardencorev1beta1.KubeControllerManagerConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: map[string]bool{
									"FooBaz": true,
								},
							},
						},
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("when feature gate exists and is enabled",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeControllerManager: &gardencorev1beta1.KubeControllerManagerConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: map[string]bool{
									"FooBar": true,
								},
							},
						},
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("when feature gate exists and is disabled",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeControllerManager: &gardencorev1beta1.KubeControllerManagerConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: map[string]bool{
									"FooBar": false,
								},
							},
						},
					},
				},
			},
			"FooBar",
			true,
		),
	)

	DescribeTable("#KubeProxyFeatureGateDisabled",
		func(shoot *gardencorev1beta1.Shoot, featureGate string, expected bool) {
			actual := KubeProxyFeatureGateDisabled(shoot, featureGate)
			Expect(actual).To(Equal(expected))
		},

		Entry("with kubeProxy=nil",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeProxy: nil,
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("with kubeProxy.featureGates=nil",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeProxy: &gardencorev1beta1.KubeProxyConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: nil,
							},
						},
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("when feature gate does not exist",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeProxy: &gardencorev1beta1.KubeProxyConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: map[string]bool{
									"FooBaz": true,
								},
							},
						},
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("when feature gate exists and is enabled",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeProxy: &gardencorev1beta1.KubeProxyConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: map[string]bool{
									"FooBar": true,
								},
							},
						},
					},
				},
			},
			"FooBar",
			false,
		),
		Entry("when feature gate exists and is disabled",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeProxy: &gardencorev1beta1.KubeProxyConfig{
							KubernetesConfig: gardencorev1beta1.KubernetesConfig{
								FeatureGates: map[string]bool{
									"FooBar": false,
								},
							},
						},
					},
				},
			},
			"FooBar",
			true,
		),
	)

	Describe("#ConvertShootList", func() {
		It("should convert a list of Shoots", func() {
			shootList := &gardencorev1beta1.ShootList{
				Items: []gardencorev1beta1.Shoot{
					{
						ObjectMeta: metav1.ObjectMeta{Name: "shoot1"},
					},
					{
						ObjectMeta: metav1.ObjectMeta{Name: "shoot2"},
					},
				},
			}

			converted := ConvertShootList(shootList.Items)
			Expect(converted).To(HaveLen(2))
			Expect(converted[0].Name).To(Equal("shoot1"))
			Expect(converted[1].Name).To(Equal("shoot2"))
		})
	})

	Describe("#HasManagedIssuer", func() {
		It("should return false when the shoot does not have managed issuer", func() {
			Expect(HasManagedIssuer(&gardencorev1beta1.Shoot{})).To(BeFalse())
		})

		It("should return true when the shoot has managed issuer", func() {
			shoot := &gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{"authentication.gardener.cloud/issuer": "managed"},
				},
			}
			Expect(HasManagedIssuer(shoot)).To(BeTrue())
		})
	})

	Describe("#GetPurpose", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{},
			}
		})

		It("should get default purpose if not defined", func() {
			purpose := GetPurpose(shoot)
			Expect(purpose).To(Equal(gardencorev1beta1.ShootPurposeEvaluation))
		})

		It("should get purpose", func() {
			shootPurpose := gardencorev1beta1.ShootPurposeProduction
			shoot.Spec.Purpose = &shootPurpose
			purpose := GetPurpose(shoot)
			Expect(purpose).To(Equal(shootPurpose))
		})
	})

	DescribeTable("#IsTopologyAwareRoutingForShootControlPlaneEnabled",
		func(seed *gardencorev1beta1.Seed, shoot *gardencorev1beta1.Shoot, matcher gomegatypes.GomegaMatcher) {
			Expect(IsTopologyAwareRoutingForShootControlPlaneEnabled(seed, shoot)).To(matcher)
		},

		Entry("seed setting is nil, shoot control plane is not HA",
			&gardencorev1beta1.Seed{Spec: gardencorev1beta1.SeedSpec{Settings: nil}},
			&gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{ControlPlane: &gardencorev1beta1.ControlPlane{HighAvailability: nil}}},
			BeFalse(),
		),
		Entry("seed setting is disabled, shoot control plane is not HA",
			&gardencorev1beta1.Seed{Spec: gardencorev1beta1.SeedSpec{Settings: &gardencorev1beta1.SeedSettings{TopologyAwareRouting: &gardencorev1beta1.SeedSettingTopologyAwareRouting{Enabled: false}}}},
			&gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{ControlPlane: &gardencorev1beta1.ControlPlane{HighAvailability: nil}}},
			BeFalse(),
		),
		Entry("seed setting is enabled, shoot control plane is not HA",
			&gardencorev1beta1.Seed{Spec: gardencorev1beta1.SeedSpec{Settings: &gardencorev1beta1.SeedSettings{TopologyAwareRouting: &gardencorev1beta1.SeedSettingTopologyAwareRouting{Enabled: true}}}},
			&gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{ControlPlane: &gardencorev1beta1.ControlPlane{HighAvailability: nil}}},
			BeFalse(),
		),
		Entry("seed setting is nil, shoot control plane is HA with failure tolerance type 'zone'",
			&gardencorev1beta1.Seed{Spec: gardencorev1beta1.SeedSpec{Settings: nil}},
			&gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{ControlPlane: &gardencorev1beta1.ControlPlane{HighAvailability: &gardencorev1beta1.HighAvailability{FailureTolerance: gardencorev1beta1.FailureTolerance{Type: gardencorev1beta1.FailureToleranceTypeZone}}}}},
			BeFalse(),
		),
		Entry("seed setting is disabled, shoot control plane is HA with failure tolerance type 'zone'",
			&gardencorev1beta1.Seed{Spec: gardencorev1beta1.SeedSpec{Settings: &gardencorev1beta1.SeedSettings{TopologyAwareRouting: &gardencorev1beta1.SeedSettingTopologyAwareRouting{Enabled: false}}}},
			&gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{ControlPlane: &gardencorev1beta1.ControlPlane{HighAvailability: &gardencorev1beta1.HighAvailability{FailureTolerance: gardencorev1beta1.FailureTolerance{Type: gardencorev1beta1.FailureToleranceTypeZone}}}}},
			BeFalse(),
		),
		Entry("seed setting is enabled, shoot control plane is HA with failure tolerance type 'zone'",
			&gardencorev1beta1.Seed{Spec: gardencorev1beta1.SeedSpec{Settings: &gardencorev1beta1.SeedSettings{TopologyAwareRouting: &gardencorev1beta1.SeedSettingTopologyAwareRouting{Enabled: true}}}},
			&gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{ControlPlane: &gardencorev1beta1.ControlPlane{HighAvailability: &gardencorev1beta1.HighAvailability{FailureTolerance: gardencorev1beta1.FailureTolerance{Type: gardencorev1beta1.FailureToleranceTypeZone}}}}},
			BeTrue(),
		),
	)

	DescribeTable("#KubernetesDashboardEnabled",
		func(addons *gardencorev1beta1.Addons, matcher gomegatypes.GomegaMatcher) {
			Expect(KubernetesDashboardEnabled(addons)).To(matcher)
		},

		Entry("addons nil", nil, BeFalse()),
		Entry("kubernetesDashboard nil", &gardencorev1beta1.Addons{}, BeFalse()),
		Entry("kubernetesDashboard disabled", &gardencorev1beta1.Addons{KubernetesDashboard: &gardencorev1beta1.KubernetesDashboard{Addon: gardencorev1beta1.Addon{Enabled: false}}}, BeFalse()),
		Entry("kubernetesDashboard enabled", &gardencorev1beta1.Addons{KubernetesDashboard: &gardencorev1beta1.KubernetesDashboard{Addon: gardencorev1beta1.Addon{Enabled: true}}}, BeTrue()),
	)

	DescribeTable("#KubeProxyEnabled",
		func(kubeProxy *gardencorev1beta1.KubeProxyConfig, matcher gomegatypes.GomegaMatcher) {
			Expect(KubeProxyEnabled(kubeProxy)).To(matcher)
		},

		Entry("kubeProxy nil", nil, BeFalse()),
		Entry("kubeProxy empty", &gardencorev1beta1.KubeProxyConfig{}, BeFalse()),
		Entry("kubeProxy disabled", &gardencorev1beta1.KubeProxyConfig{Enabled: new(false)}, BeFalse()),
		Entry("kubeProxy enabled", &gardencorev1beta1.KubeProxyConfig{Enabled: new(true)}, BeTrue()),
	)

	DescribeTable("#FindPrimaryDNSProvider",
		func(providers []gardencorev1beta1.DNSProvider, matcher gomegatypes.GomegaMatcher) {
			Expect(FindPrimaryDNSProvider(providers)).To(matcher)
		},

		Entry("no providers", nil, BeNil()),
		Entry("one non primary provider", []gardencorev1beta1.DNSProvider{
			{Type: new("provider")},
		}, BeNil()),
		Entry("one primary provider", []gardencorev1beta1.DNSProvider{{Type: new("provider"),
			Primary: new(true)}}, Equal(&gardencorev1beta1.DNSProvider{Type: new("provider"), Primary: new(true)})),
		Entry("multiple w/ one primary provider", []gardencorev1beta1.DNSProvider{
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
		}, Equal(&gardencorev1beta1.DNSProvider{Type: new("provider1"), Primary: new(true)})),
		Entry("multiple w/ multiple primary providers", []gardencorev1beta1.DNSProvider{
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
		}, Equal(&gardencorev1beta1.DNSProvider{Type: new("provider1"), Primary: new(true)})),
	)

	DescribeTable("#ShootDNSProviderCredentialsRefsEqual",
		func(oldDNS, newDNS *gardencorev1beta1.DNS, matcher gomegatypes.GomegaMatcher) {
			Expect(ShootDNSProviderCredentialsRefsEqual(oldDNS, newDNS)).To(matcher)
		},

		Entry("both nil", nil, nil, BeTrue()),
		Entry("old nil, new w/o credentials references", nil, &gardencorev1beta1.DNS{}, BeTrue()),
		Entry("old w/o credentials references, new nil", &gardencorev1beta1.DNS{}, nil, BeTrue()),
		Entry("[Secret] difference due to old",
			&gardencorev1beta1.DNS{},
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"}}}},
			BeFalse(),
		),
		Entry("[Secret] difference due to new",
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"}}}},
			&gardencorev1beta1.DNS{},
			BeFalse(),
		),
		Entry("[Secret] difference due to resource name",
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"}}}},
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "bar"}}}},
			BeFalse(),
		),
		Entry("[Secret] equality",
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"}}}},
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"}}}},
			BeTrue(),
		),
		Entry("[WorkloadIdentity] difference due to old",
			&gardencorev1beta1.DNS{},
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: "foo"}}}},
			BeFalse(),
		),
		Entry("[WorkloadIdentity] difference due to new",
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: "foo"}}}},
			&gardencorev1beta1.DNS{},
			BeFalse(),
		),
		Entry("[WorkloadIdentity] difference due to resource name",
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: "foo"}}}},
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: "bar"}}}},
			BeFalse(),
		),
		Entry("[WorkloadIdentity] equality",
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: "foo"}}}},
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: "foo"}}}},
			BeTrue(),
		),
		Entry("difference due to old with Secret, new with WorkloadIdentity",
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"}}}},
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: "foo"}}}},
			BeFalse(),
		),
		Entry("difference due to old with WorkloadIdentity, new with Secret",
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: "foo"}}}},
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"}}}},
			BeFalse(),
		),
		Entry("equality with mixed credentialRef types",
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{
				{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"}},
				{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: "foo"}},
			}},
			&gardencorev1beta1.DNS{Providers: []gardencorev1beta1.DNSProvider{
				{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: "foo"}},
				{CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"}},
			}},
			BeTrue(),
		),
	)

	DescribeTable("#CalculateEffectiveKubernetesVersion",
		func(controlPlaneVersion *semver.Version, workerKubernetes *gardencorev1beta1.WorkerKubernetes, expectedRes *semver.Version) {
			res, err := CalculateEffectiveKubernetesVersion(controlPlaneVersion, workerKubernetes)
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(Equal(expectedRes))
		},

		Entry("workerKubernetes = nil", semver.MustParse("1.2.3"), nil, semver.MustParse("1.2.3")),
		Entry("workerKubernetes.version = nil", semver.MustParse("1.2.3"), &gardencorev1beta1.WorkerKubernetes{}, semver.MustParse("1.2.3")),
		Entry("workerKubernetes.version != nil", semver.MustParse("1.2.3"), &gardencorev1beta1.WorkerKubernetes{Version: new("4.5.6")}, semver.MustParse("4.5.6")),
	)

	var (
		sampleShootKubelet = &gardencorev1beta1.KubeletConfig{
			MaxPods: new(int32(50)),
		}
		sampleWorkerKubelet = &gardencorev1beta1.KubeletConfig{
			MaxPods: new(int32(100)),
		}
	)

	DescribeTable("#CalculateEffectiveKubeletConfiguration",
		func(shootKubelet *gardencorev1beta1.KubeletConfig, workerKubernetes *gardencorev1beta1.WorkerKubernetes, expectedRes *gardencorev1beta1.KubeletConfig) {
			res := CalculateEffectiveKubeletConfiguration(shootKubelet, workerKubernetes)
			Expect(res).To(Equal(expectedRes))
		},

		Entry("all nil", nil, nil, nil),
		Entry("workerKubernetes = nil", sampleShootKubelet, nil, sampleShootKubelet),
		Entry("workerKubernetes.kubelet = nil", sampleShootKubelet, &gardencorev1beta1.WorkerKubernetes{}, sampleShootKubelet),
		Entry("workerKubernetes.kubelet != nil", sampleShootKubelet, &gardencorev1beta1.WorkerKubernetes{Kubelet: sampleWorkerKubelet}, sampleWorkerKubelet),
	)

	DescribeTable("#CalculateEffectiveSysctls",
		func(globalSysctls, workerSysctls map[string]string, inheritWorkerSettingsSysctls *bool, expectedRes map[string]string) {
			res := CalculateEffectiveSysctls(globalSysctls, workerSysctls, inheritWorkerSettingsSysctls)
			Expect(res).To(Equal(expectedRes))
		},

		Entry("both nil", nil, nil, nil, nil),
		Entry("only global set", map[string]string{"a": "1"}, nil, nil, map[string]string{"a": "1"}),
		Entry("only worker set", nil, map[string]string{"b": "2"}, nil, map[string]string{"b": "2"}),
		Entry("both set, worker overrides global (no merge)", map[string]string{"a": "1"}, map[string]string{"b": "2"}, nil, map[string]string{"b": "2"}),
		Entry("empty worker map inherits global by default", map[string]string{"a": "1"}, map[string]string{}, nil, map[string]string{"a": "1"}),
		Entry("inheritance explicitly enabled", map[string]string{"a": "1"}, nil, new(true), map[string]string{"a": "1"}),
		Entry("inheritance disabled with no worker map", map[string]string{"a": "1"}, nil, new(false), nil),
		Entry("inheritance disabled with empty worker map", map[string]string{"a": "1"}, map[string]string{}, new(false), map[string]string{}),
		Entry("inheritance disabled with worker sysctls", map[string]string{"a": "1"}, map[string]string{"b": "2"}, new(false), map[string]string{"b": "2"}),
		Entry("inheritance enabled with worker sysctls still does not merge", map[string]string{"a": "1"}, map[string]string{"b": "2"}, new(true), map[string]string{"b": "2"}),
	)

	Describe("sysctls inheritance after serialization", func() {
		for _, format := range []string{"JSON", "protobuf"} {
			DescribeTable(format, func(workerSysctls map[string]string, inheritWorkerSettingsSysctls *bool, expected map[string]string) {
				worker := &gardencorev1beta1.Worker{
					Sysctls:                      workerSysctls,
					InheritWorkerSettingsSysctls: inheritWorkerSettingsSysctls,
				}
				decoded := &gardencorev1beta1.Worker{}
				if format == "JSON" {
					data, err := json.Marshal(worker)
					Expect(err).NotTo(HaveOccurred())
					Expect(json.Unmarshal(data, decoded)).To(Succeed())
				} else {
					data, err := worker.Marshal()
					Expect(err).NotTo(HaveOccurred())
					Expect(decoded.Unmarshal(data)).To(Succeed())
				}
				gardencorev1beta1.SetDefaults_Worker(decoded)
				internal := &gardencore.Worker{}
				Expect(gardencorev1beta1.Convert_v1beta1_Worker_To_core_Worker(decoded, internal, nil)).To(Succeed())
				converted := &gardencorev1beta1.Worker{}
				Expect(gardencorev1beta1.Convert_core_Worker_To_v1beta1_Worker(internal, converted, nil)).To(Succeed())

				Expect(CalculateEffectiveSysctls(map[string]string{"a": "1"}, converted.Sysctls, converted.InheritWorkerSettingsSysctls)).To(Equal(expected))
			},
				Entry("inherits by default", nil, nil, map[string]string{"a": "1"}),
				Entry("empty map alone does not opt out", map[string]string{}, nil, map[string]string{"a": "1"}),
				Entry("explicitly enables inheritance", nil, new(true), map[string]string{"a": "1"}),
				Entry("opts out without a map", nil, new(false), nil),
				Entry("opts out with an empty map", map[string]string{}, new(false), nil),
				Entry("keeps worker overrides when inheritance is disabled", map[string]string{"b": "2"}, new(false), map[string]string{"b": "2"}),
			)
		}
	})

	DescribeTable("#SystemComponentsAllowed",
		func(worker *gardencorev1beta1.Worker, allowsSystemComponents bool) {
			Expect(SystemComponentsAllowed(worker)).To(Equal(allowsSystemComponents))
		},
		Entry("no systemComponents section", &gardencorev1beta1.Worker{}, true),
		Entry("systemComponents.allowed = false", &gardencorev1beta1.Worker{SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: false}}, false),
		Entry("systemComponents.allowed = true", &gardencorev1beta1.Worker{SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true}}, true),
	)

	DescribeTable("#ZonesWithSystemComponents",
		func(workers []gardencorev1beta1.Worker, expectedZones []string) {
			Expect(ZonesWithSystemComponents(workers)).To(Equal(expectedZones))
		},
		Entry("no worker pools", nil, []string{}),
		Entry("worker pool without systemComponents section",
			[]gardencorev1beta1.Worker{{Maximum: 1, Zones: []string{"b", "a"}}},
			[]string{"a", "b"},
		),
		Entry("worker pool not allowing system components",
			[]gardencorev1beta1.Worker{{SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: false}, Maximum: 1, Zones: []string{"a"}}},
			[]string{},
		),
		Entry("worker pool with zero maximum",
			[]gardencorev1beta1.Worker{{Maximum: 0, Zones: []string{"a"}}},
			[]string{},
		),
		Entry("multiple worker pools with overlapping zones",
			[]gardencorev1beta1.Worker{
				{Maximum: 1, Zones: []string{"b", "c"}},
				{SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: false}, Maximum: 1, Zones: []string{"a", "d"}},
				{SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true}, Maximum: 1, Zones: []string{"f", "e", "c"}},
				{SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true}, Maximum: 0, Zones: []string{"g", "h"}},
			},
			[]string{"b", "c", "e", "f"},
		),
	)

	DescribeTable("#IsCoreDNSAutoscalingModeUsed",
		func(systemComponents *gardencorev1beta1.SystemComponents, autoscalingMode gardencorev1beta1.CoreDNSAutoscalingMode, expected bool) {
			Expect(IsCoreDNSAutoscalingModeUsed(systemComponents, autoscalingMode)).To(Equal(expected))
		},

		Entry("with nil (cluster-proportional)", nil, gardencorev1beta1.CoreDNSAutoscalingModeClusterProportional, false),
		Entry("with nil (horizontal)", nil, gardencorev1beta1.CoreDNSAutoscalingModeHorizontal, true),
		Entry("with empty system components (cluster-proportional)", &gardencorev1beta1.SystemComponents{}, gardencorev1beta1.CoreDNSAutoscalingModeClusterProportional, false),
		Entry("with empty system components (horizontal)", &gardencorev1beta1.SystemComponents{}, gardencorev1beta1.CoreDNSAutoscalingModeHorizontal, true),
		Entry("with empty core dns (cluster-proportional)", &gardencorev1beta1.SystemComponents{CoreDNS: &gardencorev1beta1.CoreDNS{}}, gardencorev1beta1.CoreDNSAutoscalingModeClusterProportional, false),
		Entry("with empty core dns (horizontal)", &gardencorev1beta1.SystemComponents{CoreDNS: &gardencorev1beta1.CoreDNS{}}, gardencorev1beta1.CoreDNSAutoscalingModeHorizontal, true),
		Entry("with empty core dns autoscaling (cluster-proportional)", &gardencorev1beta1.SystemComponents{CoreDNS: &gardencorev1beta1.CoreDNS{Autoscaling: &gardencorev1beta1.CoreDNSAutoscaling{}}}, gardencorev1beta1.CoreDNSAutoscalingModeClusterProportional, false),
		Entry("with empty core dns autoscaling (horizontal)", &gardencorev1beta1.SystemComponents{CoreDNS: &gardencorev1beta1.CoreDNS{Autoscaling: &gardencorev1beta1.CoreDNSAutoscaling{}}}, gardencorev1beta1.CoreDNSAutoscalingModeHorizontal, false),
		Entry("with incorrect autoscaling mode (cluster-proportional)", &gardencorev1beta1.SystemComponents{CoreDNS: &gardencorev1beta1.CoreDNS{Autoscaling: &gardencorev1beta1.CoreDNSAutoscaling{Mode: "test"}}}, gardencorev1beta1.CoreDNSAutoscalingModeClusterProportional, false),
		Entry("with incorrect autoscaling mode (horizontal)", &gardencorev1beta1.SystemComponents{CoreDNS: &gardencorev1beta1.CoreDNS{Autoscaling: &gardencorev1beta1.CoreDNSAutoscaling{Mode: "test"}}}, gardencorev1beta1.CoreDNSAutoscalingModeHorizontal, false),
		Entry("with horizontal autoscaling mode (cluster-proportional)", &gardencorev1beta1.SystemComponents{CoreDNS: &gardencorev1beta1.CoreDNS{Autoscaling: &gardencorev1beta1.CoreDNSAutoscaling{Mode: "horizontal"}}}, gardencorev1beta1.CoreDNSAutoscalingModeClusterProportional, false),
		Entry("with horizontal autoscaling mode (horizontal)", &gardencorev1beta1.SystemComponents{CoreDNS: &gardencorev1beta1.CoreDNS{Autoscaling: &gardencorev1beta1.CoreDNSAutoscaling{Mode: "horizontal"}}}, gardencorev1beta1.CoreDNSAutoscalingModeHorizontal, true),
		Entry("with cluster-proportional autoscaling mode (cluster-proportional)", &gardencorev1beta1.SystemComponents{CoreDNS: &gardencorev1beta1.CoreDNS{Autoscaling: &gardencorev1beta1.CoreDNSAutoscaling{Mode: "cluster-proportional"}}}, gardencorev1beta1.CoreDNSAutoscalingModeClusterProportional, true),
		Entry("with cluster-proportional autoscaling mode (horizontal)", &gardencorev1beta1.SystemComponents{CoreDNS: &gardencorev1beta1.CoreDNS{Autoscaling: &gardencorev1beta1.CoreDNSAutoscaling{Mode: "cluster-proportional"}}}, gardencorev1beta1.CoreDNSAutoscalingModeHorizontal, false),
	)

	DescribeTable("#IsNodeLocalDNSEnabled",
		func(systemComponents *gardencorev1beta1.SystemComponents, expected bool) {
			Expect(IsNodeLocalDNSEnabled(systemComponents)).To(Equal(expected))
		},

		Entry("with nil (disabled)", nil, false),
		Entry("with empty system components", &gardencorev1beta1.SystemComponents{}, false),
		Entry("with system components and node-local-dns is enabled", &gardencorev1beta1.SystemComponents{NodeLocalDNS: &gardencorev1beta1.NodeLocalDNS{Enabled: true}}, true),
		Entry("with system components and node-local-dns is disabled", &gardencorev1beta1.SystemComponents{NodeLocalDNS: &gardencorev1beta1.NodeLocalDNS{Enabled: false}}, false),
	)

	DescribeTable("#GetNodeLocalDNS",
		func(systemComponents *gardencorev1beta1.SystemComponents, expected *gardencorev1beta1.NodeLocalDNS) {
			Expect(GetNodeLocalDNS(systemComponents)).To(Equal(expected))
		},
		Entry("with nil", nil, nil),
		Entry("with system components and nil", nil, nil),
		Entry("with system components and node local DNS spec", &gardencorev1beta1.SystemComponents{NodeLocalDNS: &gardencorev1beta1.NodeLocalDNS{Enabled: true, ForceTCPToClusterDNS: new(true), ForceTCPToUpstreamDNS: new(true), DisableForwardToUpstreamDNS: new(true)}}, &gardencorev1beta1.NodeLocalDNS{Enabled: true, ForceTCPToClusterDNS: new(true), ForceTCPToUpstreamDNS: new(true), DisableForwardToUpstreamDNS: new(true)}),
	)

	DescribeTable("#GetResourceByName",
		func(resources []gardencorev1beta1.NamedResourceReference, name string, expected *gardencorev1beta1.NamedResourceReference) {
			actual := GetResourceByName(resources, name)
			Expect(actual).To(Equal(expected))
		},

		Entry("resources is nil", nil, "foo", nil),
		Entry("resources doesn't contain a resource with the given name",
			[]gardencorev1beta1.NamedResourceReference{
				{Name: "bar", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "Secret", Name: "bar"}},
				{Name: "baz", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "ConfigMap", Name: "baz"}},
			},
			"foo",
			nil,
		),
		Entry("resources contains a resource with the given name",
			[]gardencorev1beta1.NamedResourceReference{
				{Name: "bar", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "Secret", Name: "bar"}},
				{Name: "baz", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "ConfigMap", Name: "baz"}},
				{Name: "foo", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "Secret", Name: "foo"}},
			},
			"foo",
			&gardencorev1beta1.NamedResourceReference{Name: "foo", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "Secret", Name: "foo"}},
		),
	)

	DescribeTable("#AccessRestrictionsAreSupported",
		func(seedAccessRestrictions []gardencorev1beta1.AccessRestriction, shootAccessRestrictions []gardencorev1beta1.AccessRestrictionWithOptions, expectation bool) {
			Expect(AccessRestrictionsAreSupported(seedAccessRestrictions, shootAccessRestrictions)).To(Equal(expectation))
		},

		Entry("both have no access restrictions",
			nil,
			nil,
			true,
		),
		Entry("shoot has no access restrictions",
			[]gardencorev1beta1.AccessRestriction{{Name: "foo"}},
			nil,
			true,
		),
		Entry("seed has no access restrictions",
			nil,
			[]gardencorev1beta1.AccessRestrictionWithOptions{{AccessRestriction: gardencorev1beta1.AccessRestriction{Name: "foo"}}},
			false,
		),
		Entry("both have access restrictions and they match",
			[]gardencorev1beta1.AccessRestriction{{Name: "foo"}},
			[]gardencorev1beta1.AccessRestrictionWithOptions{{AccessRestriction: gardencorev1beta1.AccessRestriction{Name: "foo"}}},
			true,
		),
		Entry("both have access restrictions and they don't match",
			[]gardencorev1beta1.AccessRestriction{{Name: "bar"}},
			[]gardencorev1beta1.AccessRestrictionWithOptions{{AccessRestriction: gardencorev1beta1.AccessRestriction{Name: "foo"}}},
			false,
		),
	)

	Describe("#ShouldPrepareShootForMigration", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					SeedName: new("seed"),
				},
				Status: gardencorev1beta1.ShootStatus{
					SeedName: new("seed"),
				},
			}
		})

		It("should return false if spec.seedName is not set", func() {
			shoot.Spec.SeedName = nil
			Expect(ShouldPrepareShootForMigration(shoot)).To(BeFalse())

			shoot.Status.SeedName = nil
			Expect(ShouldPrepareShootForMigration(shoot)).To(BeFalse())
		})

		It("should return false if status.seedName is not set", func() {
			shoot.Status.SeedName = nil
			Expect(ShouldPrepareShootForMigration(shoot)).To(BeFalse())
		})

		It("should return false if spec.seedName and status.seedName are equal", func() {
			Expect(ShouldPrepareShootForMigration(shoot)).To(BeFalse())
		})

		It("should return true if spec.seedName and status.seedName differ", func() {
			shoot.Spec.SeedName = new("other")
			Expect(ShouldPrepareShootForMigration(shoot)).To(BeTrue())
		})
	})

	Describe("#LastInitiationTimeForWorkerPool", func() {
		var (
			poolName                 = "pool"
			globalLastInitiationTime = new(metav1.Now())
			poolLastInitiationTime   = new(metav1.Time{Time: time.Now().Add(-time.Hour)})
		)

		It("should return the global last initiation time because list is empty", func() {
			Expect(LastInitiationTimeForWorkerPool(poolName, nil, globalLastInitiationTime)).To(Equal(globalLastInitiationTime))
		})

		It("should return the global last initiation time because pool is not found in list", func() {
			Expect(LastInitiationTimeForWorkerPool(poolName, []gardencorev1beta1.PendingWorkersRollout{{}}, globalLastInitiationTime)).To(Equal(globalLastInitiationTime))
		})

		It("should return the pool-specific last initiation time because pool is found in list", func() {
			Expect(LastInitiationTimeForWorkerPool(poolName, []gardencorev1beta1.PendingWorkersRollout{{Name: poolName, LastInitiationTime: poolLastInitiationTime}}, globalLastInitiationTime)).To(Equal(poolLastInitiationTime))
		})
	})

	Describe("#IsShootSelfHosted", func() {
		It("should return true (single worker pool with control plane configuration)", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{}},
			}}}}
			Expect(IsShootSelfHosted(shoot.Spec.Provider.Workers)).To(BeTrue())
		})

		It("should return true (multiple worker pools, one with control plane configuration)", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{},
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{}},
				{},
			}}}}
			Expect(IsShootSelfHosted(shoot.Spec.Provider.Workers)).To(BeTrue())
		})

		It("should return false (no worker pools)", func() {
			shoot := &gardencorev1beta1.Shoot{}
			Expect(IsShootSelfHosted(shoot.Spec.Provider.Workers)).To(BeFalse())
		})

		It("should return false (worker pools, but none with control plane configuration)", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{},
				{},
				{},
			}}}}
			Expect(IsShootSelfHosted(shoot.Spec.Provider.Workers)).To(BeFalse())
		})
	})

	Describe("#HasManagedInfrastructure", func() {
		It("should return false when both CredentialsBindingName and SecretBindingName are nil", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{CredentialsBindingName: nil, SecretBindingName: nil}}
			Expect(HasManagedInfrastructure(shoot)).To(BeFalse())
		})

		It("should return true when CredentialsBindingName is set", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{CredentialsBindingName: new("binding")}}
			Expect(HasManagedInfrastructure(shoot)).To(BeTrue())
		})

		It("should return true when SecretBindingName is set", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{SecretBindingName: new("binding")}}
			Expect(HasManagedInfrastructure(shoot)).To(BeTrue())
		})
	})

	Describe("#HasExtensionExposure", func() {
		It("should return false when shoot has no control plane worker pool", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{{}}}}}
			Expect(HasExtensionExposure(shoot)).To(BeFalse())
		})

		It("should return false when control plane worker pool has no Exposure", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{}},
			}}}}
			Expect(HasExtensionExposure(shoot)).To(BeFalse())
		})

		It("should return false when Exposure is set but Extension is nil (DNS exposure)", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{Exposure: &gardencorev1beta1.Exposure{DNS: &gardencorev1beta1.DNSExposure{}}}},
			}}}}
			Expect(HasExtensionExposure(shoot)).To(BeFalse())
		})

		It("should return true when control plane worker pool has Exposure.Extension set", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{Exposure: &gardencorev1beta1.Exposure{Extension: &gardencorev1beta1.ExtensionExposure{Type: new("local")}}}},
			}}}}
			Expect(HasExtensionExposure(shoot)).To(BeTrue())
		})
	})

	Describe("#ControlPlaneExposureForShoot", func() {
		It("should return nil when shoot has no control plane worker pool", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{{}}}}}
			Expect(ControlPlaneExposureForShoot(shoot)).To(BeNil())
		})

		It("should return nil when the control plane worker pool has no Exposure", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{}},
			}}}}
			Expect(ControlPlaneExposureForShoot(shoot)).To(BeNil())
		})

		It("should return the Exposure when it is set", func() {
			exposure := &gardencorev1beta1.Exposure{DNS: &gardencorev1beta1.DNSExposure{}}
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{Exposure: exposure}},
			}}}}
			Expect(ControlPlaneExposureForShoot(shoot)).To(BeIdenticalTo(exposure))
		})
	})

	Describe("#HasDNSExposure", func() {
		It("should return false when shoot has no exposure", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{}},
			}}}}
			Expect(HasDNSExposure(shoot)).To(BeFalse())
		})

		It("should return false for extension-based exposure", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{Exposure: &gardencorev1beta1.Exposure{Extension: &gardencorev1beta1.ExtensionExposure{Type: new("local")}}}},
			}}}}
			Expect(HasDNSExposure(shoot)).To(BeFalse())
		})

		It("should return true for DNS-based exposure", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{Exposure: &gardencorev1beta1.Exposure{DNS: &gardencorev1beta1.DNSExposure{}}}},
			}}}}
			Expect(HasDNSExposure(shoot)).To(BeTrue())
		})
	})

	Describe("#SelfHostedShootExposureExtensionType", func() {
		It("should default to the provider type when no exposure is configured", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{
				Type:    "local",
				Workers: []gardencorev1beta1.Worker{{ControlPlane: &gardencorev1beta1.WorkerControlPlane{}}},
			}}}
			Expect(SelfHostedShootExposureExtensionType(shoot)).To(Equal("local"))
		})

		It("should default to the provider type for DNS-based exposure (no extension)", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{
				Type:    "local",
				Workers: []gardencorev1beta1.Worker{{ControlPlane: &gardencorev1beta1.WorkerControlPlane{Exposure: &gardencorev1beta1.Exposure{DNS: &gardencorev1beta1.DNSExposure{}}}}},
			}}}
			Expect(SelfHostedShootExposureExtensionType(shoot)).To(Equal("local"))
		})

		It("should default to the provider type when the extension type is unset", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{
				Type:    "local",
				Workers: []gardencorev1beta1.Worker{{ControlPlane: &gardencorev1beta1.WorkerControlPlane{Exposure: &gardencorev1beta1.Exposure{Extension: &gardencorev1beta1.ExtensionExposure{}}}}},
			}}}
			Expect(SelfHostedShootExposureExtensionType(shoot)).To(Equal("local"))
		})

		It("should return the configured extension type", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{
				Type:    "local",
				Workers: []gardencorev1beta1.Worker{{ControlPlane: &gardencorev1beta1.WorkerControlPlane{Exposure: &gardencorev1beta1.Exposure{Extension: &gardencorev1beta1.ExtensionExposure{Type: new("custom-lb")}}}}},
			}}}
			Expect(SelfHostedShootExposureExtensionType(shoot)).To(Equal("custom-lb"))
		})
	})

	Describe("#ControlPlaneWorkerPoolForShoot", func() {
		It("should return nil because shoot has no workers", func() {
			shoot := &gardencorev1beta1.Shoot{}
			Expect(ControlPlaneWorkerPoolForShoot(shoot.Spec.Provider.Workers)).To(BeNil())
		})

		It("should return nil because shoot has no worker marked for control plane", func() {
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{{}}}}}
			Expect(ControlPlaneWorkerPoolForShoot(shoot.Spec.Provider.Workers)).To(BeNil())
		})

		It("should return the worker pool", func() {
			worker := gardencorev1beta1.Worker{
				ControlPlane: &gardencorev1beta1.WorkerControlPlane{},
				Name:         "cp",
			}
			shoot := &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{worker}}}}
			Expect(ControlPlaneWorkerPoolForShoot(shoot.Spec.Provider.Workers)).To(PointTo(Equal(worker)))
		})
	})

	Describe("#ControlPlaneNamespaceForShoot", func() {
		It("should return kube-system for self-hosted shoots", func() {
			shoot := &gardencorev1beta1.Shoot{
				Spec:   gardencorev1beta1.ShootSpec{Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{{ControlPlane: &gardencorev1beta1.WorkerControlPlane{}}}}},
				Status: gardencorev1beta1.ShootStatus{TechnicalID: "shoot--foo--bar"},
			}
			Expect(ControlPlaneNamespaceForShoot(shoot)).To(Equal("kube-system"))
		})

		It("should return the technical ID for regular shoots", func() {
			shoot := &gardencorev1beta1.Shoot{
				Status: gardencorev1beta1.ShootStatus{TechnicalID: "shoot--foo--bar"},
			}
			Expect(ControlPlaneNamespaceForShoot(shoot)).To(Equal("shoot--foo--bar"))
		})
	})

	DescribeTable("#IsUpdateStrategyInPlace",
		func(updateStrategy *gardencorev1beta1.MachineUpdateStrategy, expected bool) {
			Expect(IsUpdateStrategyInPlace(updateStrategy)).To(Equal(expected))
		},

		Entry("with nil", nil, false),
		Entry("with AutoRollingUpdate update strategy", new(gardencorev1beta1.AutoRollingUpdate), false),
		Entry("with AutoInPlaceUpdate update strategy", new(gardencorev1beta1.AutoInPlaceUpdate), true),
		Entry("with ManualInPlaceUpdate  update strategy", new(gardencorev1beta1.ManualInPlaceUpdate), true),
	)

	DescribeTable("#IsUpdateStrategyManualInPlace",
		func(updateStrategy *gardencorev1beta1.MachineUpdateStrategy, expected bool) {
			Expect(IsUpdateStrategyManualInPlace(updateStrategy)).To(Equal(expected))
		},

		Entry("with nil", nil, false),
		Entry("with AutoRollingUpdate update strategy", new(gardencorev1beta1.AutoRollingUpdate), false),
		Entry("with AutoInPlaceUpdate update strategy", new(gardencorev1beta1.AutoInPlaceUpdate), false),
		Entry("with ManualInPlaceUpdate  update strategy", new(gardencorev1beta1.ManualInPlaceUpdate), true),
	)

	Describe("#IsShootIstioTLSTerminationEnabled", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{}
		})

		It("should return true when shoot has no annotations", func() {
			Expect(IsShootIstioTLSTerminationEnabled(shoot)).To(BeTrue())
		})

		It("should return false when annotation is set to true", func() {
			shoot.Annotations = map[string]string{"shoot.gardener.cloud/disable-istio-tls-termination": "true"}
			Expect(IsShootIstioTLSTerminationEnabled(shoot)).To(BeFalse())
		})

		It("should return true when annotation is set to false", func() {
			shoot.Annotations = map[string]string{"shoot.gardener.cloud/disable-istio-tls-termination": "false"}
			Expect(IsShootIstioTLSTerminationEnabled(shoot)).To(BeTrue())
		})

		It("should return true when annotation is set to a bogus value", func() {
			shoot.Annotations = map[string]string{"shoot.gardener.cloud/disable-istio-tls-termination": "foobar"}
			Expect(IsShootIstioTLSTerminationEnabled(shoot)).To(BeTrue())
		})

		It("should return false for self-hosted shoot regardless of annotation", func() {
			shoot.Annotations = map[string]string{"shoot.gardener.cloud/disable-istio-tls-termination": "false"}
			shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{
				{ControlPlane: &gardencorev1beta1.WorkerControlPlane{}},
			}
			Expect(IsShootIstioTLSTerminationEnabled(shoot)).To(BeFalse())
		})
	})

	Describe("#GetBackupConfigForShoot", func() {
		var (
			seedBackup  = &gardencorev1beta1.Backup{Provider: "seed"}
			shootBackup = &gardencorev1beta1.Backup{Provider: "shoot"}

			seed  *gardencorev1beta1.Seed
			shoot *gardencorev1beta1.Shoot
		)

		BeforeEach(func() {
			seed = &gardencorev1beta1.Seed{Spec: gardencorev1beta1.SeedSpec{Backup: seedBackup}}
			shoot = &gardencorev1beta1.Shoot{}
		})

		It("should return the seed backup config because shoot is not self-hosted", func() {
			Expect(GetBackupConfigForShoot(shoot, seed)).To(Equal(seedBackup))
		})

		It("should return the shoot backup config because shoot is self-hosted", func() {
			shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, gardencorev1beta1.Worker{
				ControlPlane: &gardencorev1beta1.WorkerControlPlane{Backup: shootBackup},
			})

			Expect(GetBackupConfigForShoot(shoot, seed)).To(Equal(shootBackup))
		})
	})

	DescribeTable("#IsKubeProxyIPVSMode",
		func(kubeProxyConfig *gardencorev1beta1.KubeProxyConfig, expected bool) {
			Expect(IsKubeProxyIPVSMode(kubeProxyConfig)).To(Equal(expected))
		},
		Entry("with KubeProxy in IPVS mode", nil, false),
		Entry("with KubeProxy in IPVS mode", &gardencorev1beta1.KubeProxyConfig{}, false),
		Entry("with KubeProxy in IPVS mode", &gardencorev1beta1.KubeProxyConfig{Enabled: new(false), Mode: new(gardencorev1beta1.ProxyModeIPVS)}, false),
		Entry("with KubeProxy in IPVS mode", &gardencorev1beta1.KubeProxyConfig{Enabled: new(true), Mode: new(gardencorev1beta1.ProxyModeIPVS)}, true),
		Entry("with KubeProxy in IPTables mode", &gardencorev1beta1.KubeProxyConfig{Enabled: new(true), Mode: new(gardencorev1beta1.ProxyModeIPTables)}, false),
	)

	DescribeTable("#IsOneWorkerPoolLowerKubernetes134",
		func(controlplaneVersion *semver.Version, workers []gardencorev1beta1.Worker, expected bool) {
			Expect(IsOneWorkerPoolLowerKubernetes134(controlplaneVersion, workers)).To(Equal(expected))
		},
		Entry("with control plane version lower than 1.34", semver.MustParse("1.31.0"), []gardencorev1beta1.Worker{{}}, true),
		Entry("with control plane version 1.34", semver.MustParse("1.34.0"), []gardencorev1beta1.Worker{{}}, false),
		Entry("with control plane version 1.33 and one worker pool with lower version", semver.MustParse("1.33.0"), []gardencorev1beta1.Worker{{Kubernetes: &gardencorev1beta1.WorkerKubernetes{Version: new("1.31.0")}}}, true),
		Entry("with control plane version 1.34 and one worker pool with lower version", semver.MustParse("1.34.0"), []gardencorev1beta1.Worker{{Kubernetes: &gardencorev1beta1.WorkerKubernetes{Version: new("1.31.0")}}}, true),
		Entry("with control plane version 1.34 and one worker pool with lower version", semver.MustParse("1.34.0"), []gardencorev1beta1.Worker{{Kubernetes: &gardencorev1beta1.WorkerKubernetes{Version: new("1.34.0")}}}, false),
	)

	DescribeTable("#GetShootEncryptedResourcesInStatus",
		func(status gardencorev1beta1.ShootStatus, expected []string) {
			Expect(GetShootEncryptedResourcesInStatus(status)).To(Equal(expected))
		},
		Entry("no credentials field", gardencorev1beta1.ShootStatus{}, nil),
		Entry("without resources", gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{}}, nil),
		Entry("with resources", gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{EncryptionAtRest: &gardencorev1beta1.EncryptionAtRest{Resources: []string{"configmaps", "shoots.core.gardener.cloud"}}}}, []string{"configmaps", "shoots.core.gardener.cloud"}),
	)

	DescribeTable("#GetShootEncryptedResourcesInSpec",
		func(spec gardencorev1beta1.ShootSpec, expected []string) {
			Expect(GetShootEncryptedResourcesInSpec(spec)).To(Equal(expected))
		},
		Entry("no kubeAPIServer field", gardencorev1beta1.ShootSpec{}, nil),
		Entry("no encryptionConfig field", gardencorev1beta1.ShootSpec{Kubernetes: gardencorev1beta1.Kubernetes{KubeAPIServer: &gardencorev1beta1.KubeAPIServerConfig{}}}, nil),
		Entry("without resources", gardencorev1beta1.ShootSpec{Kubernetes: gardencorev1beta1.Kubernetes{KubeAPIServer: &gardencorev1beta1.KubeAPIServerConfig{EncryptionConfig: &gardencorev1beta1.EncryptionConfig{}}}}, nil),
		Entry("with resources", gardencorev1beta1.ShootSpec{Kubernetes: gardencorev1beta1.Kubernetes{KubeAPIServer: &gardencorev1beta1.KubeAPIServerConfig{EncryptionConfig: &gardencorev1beta1.EncryptionConfig{Resources: []string{"configmaps", "shoots.core.gardener.cloud"}}}}}, []string{"configmaps", "shoots.core.gardener.cloud"}),
	)

	Describe("#EncryptionProvider", func() {
		const EncryptionProviderType gardencorev1beta1.EncryptionProviderType = "foo"

		DescribeTable("#GetEncryptionProviderType",
			func(kubeAPIServerConfig *gardencorev1beta1.KubeAPIServerConfig, expectedProvider string) {
				Expect(string(GetEncryptionProviderType(kubeAPIServerConfig))).To(Equal(expectedProvider))
			},

			Entry("kubeAPIServerConfig is nil", nil, ""),
			Entry("encryptionConfig is nil", &gardencorev1beta1.KubeAPIServerConfig{}, ""),
			Entry("Provider is empty", &gardencorev1beta1.KubeAPIServerConfig{EncryptionConfig: &gardencorev1beta1.EncryptionConfig{}}, ""),
			Entry("Type is nil", &gardencorev1beta1.KubeAPIServerConfig{
				EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
					Provider: gardencorev1beta1.EncryptionProvider{
						Type: nil,
					},
				},
			}, ""),
			Entry("Type is set", &gardencorev1beta1.KubeAPIServerConfig{
				EncryptionConfig: &gardencorev1beta1.EncryptionConfig{
					Provider: gardencorev1beta1.EncryptionProvider{
						Type: new(EncryptionProviderType),
					},
				},
			}, "foo"),
		)

		DescribeTable("#GetEncryptionProviderInStatus",
			func(status gardencorev1beta1.ShootStatus, expected string) {
				Expect(string(GetEncryptionProviderTypeInStatus(status))).To(Equal(expected))
			},
			Entry("no credentials field", gardencorev1beta1.ShootStatus{}, ""),
			Entry("without provider", gardencorev1beta1.ShootStatus{Credentials: &gardencorev1beta1.ShootCredentials{}}, ""),
			Entry("with provider", gardencorev1beta1.ShootStatus{
				Credentials: &gardencorev1beta1.ShootCredentials{
					EncryptionAtRest: &gardencorev1beta1.EncryptionAtRest{
						Provider: gardencorev1beta1.EncryptionProviderStatus{
							Type: EncryptionProviderType,
						},
					},
				},
			}, "foo"),
		)
	})

	DescribeTable("#GetShootGardenerOperations",
		func(annotations map[string]string, expectedResult []string) {
			Expect(GetShootGardenerOperations(annotations)).To(Equal(expectedResult))
		},
		Entry("annotations are empty", nil, nil),
		Entry("gardener.cloud/operation annotation is not set", map[string]string{
			"maintenance.gardener.cloud/operation": "foo",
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

	DescribeTable("#GetShootMaintenanceOperations",
		func(annotations map[string]string, expectedResult []string) {
			Expect(GetShootMaintenanceOperations(annotations)).To(Equal(expectedResult))
		},
		Entry("annotations are empty", nil, nil),
		Entry("maintenance.gardener.cloud/operation annotation is not set", map[string]string{
			"gardener.cloud/operation": "foo",
		}, nil),
		Entry("maintenance.gardener.cloud/operation annotation is empty", map[string]string{
			"maintenance.gardener.cloud/operation": "",
		}, nil),
		Entry("maintenance.gardener.cloud/operation has single operation", map[string]string{
			"maintenance.gardener.cloud/operation": "reconcile",
		}, []string{"reconcile"}),
		Entry("maintenance.gardener.cloud/operation has multiple operations", map[string]string{
			"maintenance.gardener.cloud/operation": "reconcile;rotate-credentials-start;rotate-ssh-keypair",
		}, []string{"reconcile", "rotate-credentials-start", "rotate-ssh-keypair"}),
		Entry("maintenance.gardener.cloud/operation has whitespaces", map[string]string{
			"maintenance.gardener.cloud/operation": "reconcile ;rotate-credentials-start  ; rotate-ssh-keypair;   ",
		}, []string{"reconcile", "rotate-credentials-start", "rotate-ssh-keypair", ""}),
	)

	DescribeTable("#RemoveOperation",
		func(operations, operationsToRemove, newOperations, expectedResult []string) {
			result := RemoveOperation(operations, operationsToRemove...)

			Expect(operations).To(Equal(newOperations))
			Expect(result).To(Equal(expectedResult))
		},

		Entry("remove single operation from list",
			[]string{"rotate-ssh-keypair", "rotate-ca-start", "rotate-observability-credentials"},
			[]string{"rotate-ca-start"},
			[]string{"rotate-ssh-keypair", "rotate-observability-credentials", ""},
			[]string{"rotate-ssh-keypair", "rotate-observability-credentials"}),

		Entry("remove multiple operations from list",
			[]string{"rotate-ssh-keypair", "rotate-ca-start", "rotate-observability-credentials", "reconcile"},
			[]string{"rotate-ca-start", "reconcile"},
			[]string{"rotate-ssh-keypair", "rotate-observability-credentials", "", ""},
			[]string{"rotate-ssh-keypair", "rotate-observability-credentials"}),

		Entry("remove operation that doesn't exist",
			[]string{"rotate-ssh-keypair", "rotate-ca-start"},
			[]string{"non-existent-operation"},
			[]string{"rotate-ssh-keypair", "rotate-ca-start"},
			[]string{"rotate-ssh-keypair", "rotate-ca-start"}),

		Entry("remove from empty list",
			[]string{},
			[]string{"rotate-ssh-keypair"},
			[]string{},
			[]string{}),

		Entry("remove all operations",
			[]string{"rotate-ssh-keypair", "rotate-ca-start"},
			[]string{"rotate-ssh-keypair", "rotate-ca-start"},
			[]string{"", ""},
			[]string{}),

		Entry("remove no operations (empty remove list)",
			[]string{"rotate-ssh-keypair", "rotate-ca-start"},
			[]string{},
			[]string{"rotate-ssh-keypair", "rotate-ca-start"},
			[]string{"rotate-ssh-keypair", "rotate-ca-start"}),

		Entry("remove duplicate operation from list with duplicates",
			[]string{"rotate-ssh-keypair", "rotate-ca-start", "rotate-ssh-keypair"},
			[]string{"rotate-ssh-keypair"},
			[]string{"rotate-ca-start", "", ""},
			[]string{"rotate-ca-start"}),
	)

	DescribeTable("#GetDomainFromAPIServerURL",
		func(url, expected string) {
			Expect(GetDomainFromAPIServerURL(url)).To(Equal(expected))
		},

		Entry("reverses GetAPIServerDomain", "https://"+GetAPIServerDomain("foo.example.com"), "foo.example.com"),
		Entry("url without scheme", "api.foo.example.com", "foo.example.com"),
		Entry("url without api prefix", "https://foo.example.com", "foo.example.com"),
		Entry("empty url", "", ""),
	)
})
