// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation_test

import (
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	gomegatypes "github.com/onsi/gomega/types"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation/field"

	. "github.com/gardener/gardener/pkg/api/core/validation"
	"github.com/gardener/gardener/pkg/apis/core"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/features"
	"github.com/gardener/gardener/pkg/utils"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Shoot Validation Tests", func() {
	var (
		providerType   = "test"
		region         = "some-region"
		shootNamespace = "my-namespace"
	)

	Describe("#ValidateShoot, #ValidateShootUpdate", func() {
		var (
			shoot *core.Shoot

			domain          = "my-cluster.example.com"
			dnsProviderType = "some-provider"
			purpose         = core.ShootPurposeEvaluation
			addon           = core.Addon{Enabled: true}

			maxSurge         = intstr.FromInt32(1)
			maxUnavailable   = intstr.FromInt32(0)
			systemComponents = &core.WorkerSystemComponents{Allow: true}
			worker           = core.Worker{
				Name: "worker-name",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				Minimum:          1,
				Maximum:          1,
				MaxSurge:         &maxSurge,
				MaxUnavailable:   &maxUnavailable,
				SystemComponents: systemComponents,
				UpdateStrategy:   new(core.AutoRollingUpdate),
			}
			invalidWorker = core.Worker{
				Name: "",
				Machine: core.Machine{
					Type:         "",
					Architecture: new("amd64"),
				},
				Minimum:          -1,
				Maximum:          -2,
				MaxSurge:         &maxSurge,
				MaxUnavailable:   &maxUnavailable,
				SystemComponents: systemComponents,
			}
			invalidWorkerName = core.Worker{
				Name: "not_compliant",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				Minimum:          1,
				Maximum:          1,
				MaxSurge:         &maxSurge,
				MaxUnavailable:   &maxUnavailable,
				SystemComponents: systemComponents,
			}
			invalidWorkerTooLongName = core.Worker{
				Name: "worker-name-is-too-long",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				Minimum:          1,
				Maximum:          1,
				MaxSurge:         &maxSurge,
				MaxUnavailable:   &maxUnavailable,
				SystemComponents: systemComponents,
			}
			workerAutoScalingMinZero = core.Worker{
				Name: "cpu-worker",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				Minimum:          0,
				Maximum:          2,
				MaxSurge:         &maxSurge,
				MaxUnavailable:   &maxUnavailable,
				SystemComponents: systemComponents,
			}
			workerAutoScalingMinMaxZero = core.Worker{
				Name: "cpu-worker",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				Minimum:          0,
				Maximum:          0,
				MaxSurge:         &maxSurge,
				MaxUnavailable:   &maxUnavailable,
				SystemComponents: systemComponents,
			}
		)

		BeforeEach(func() {
			shoot = &core.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "shoot",
					Namespace: shootNamespace,
				},
				Spec: core.ShootSpec{
					CloudProfileName:  new("test-profile"),
					Region:            region,
					SecretBindingName: new("my-secret"),
					Purpose:           &purpose,
					DNS: &core.DNS{
						Providers: []core.DNSProvider{
							{
								Type:    &dnsProviderType,
								Primary: new(true),
							},
						},
						Domain: &domain,
					},
					Kubernetes: core.Kubernetes{
						Version: "1.31.0",
						ETCD: &core.ETCD{
							Main: &core.ETCDConfig{
								Autoscaling: &core.ControlPlaneAutoscaling{
									MinAllowed: map[corev1.ResourceName]resource.Quantity{
										"cpu": resource.MustParse("2"),
									},
								},
							},
							Events: &core.ETCDConfig{
								Autoscaling: &core.ControlPlaneAutoscaling{
									MinAllowed: map[corev1.ResourceName]resource.Quantity{
										"cpu": resource.MustParse("1"),
									},
								},
							},
						},
						KubeAPIServer: &core.KubeAPIServerConfig{
							AdmissionPlugins: []core.AdmissionPlugin{
								{
									Name: "PodNodeSelector",
									Config: &runtime.RawExtension{
										Raw: []byte(`podNodeSelectorPluginConfig:
  clusterDefaultNodeSelector: <node-selectors-labels>
  namespace1: <node-selectors-labels>
	namespace2: <node-selectors-labels>`),
									},
								},
							},
							AuditConfig: &core.AuditConfig{
								AuditPolicy: &core.AuditPolicy{
									ConfigMapRef: &corev1.ObjectReference{
										Name: "audit-policy-config",
									},
								},
							},
							Autoscaling: &core.ControlPlaneAutoscaling{
								MinAllowed: map[corev1.ResourceName]resource.Quantity{
									"cpu":    resource.MustParse("20m"),
									"memory": resource.MustParse("200M"),
								},
							},
						},
						KubeControllerManager: &core.KubeControllerManagerConfig{
							NodeCIDRMaskSize: new(int32(22)),
							HorizontalPodAutoscalerConfig: &core.HorizontalPodAutoscalerConfig{
								SyncPeriod: &metav1.Duration{Duration: 30 * time.Second},
								Tolerance:  new(0.1),
							},
						},
					},
					Networking: &core.Networking{
						Type: new("some-network-plugin"),
					},
					Provider: core.Provider{
						Type:    providerType,
						Workers: []core.Worker{worker},
					},
					Maintenance: &core.Maintenance{
						AutoUpdate: &core.MaintenanceAutoUpdate{
							KubernetesVersion: true,
						},
						TimeWindow: &core.MaintenanceTimeWindow{
							Begin: "220000+0100",
							End:   "230000+0100",
						},
					},
					Monitoring: &core.Monitoring{
						Alerting: &core.Alerting{},
					},
					Tolerations: []core.Toleration{
						{Key: "foo"},
					},
				},
				Status: core.ShootStatus{
					Credentials: &core.ShootCredentials{
						EncryptionAtRest: &core.EncryptionAtRest{},
					},
				},
			}
		})

		DescribeTable("Shoot metadata",
			func(objectMeta metav1.ObjectMeta, matcher gomegatypes.GomegaMatcher) {
				shoot.ObjectMeta = objectMeta

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(matcher)
			},

			Entry("should forbid Shoot with empty metadata",
				metav1.ObjectMeta{},
				ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("metadata.name"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("metadata.namespace"),
					})),
				),
			),
			Entry("should forbid Shoot with empty name",
				metav1.ObjectMeta{Name: "", Namespace: "my-namespace"},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("metadata.name"),
				}))),
			),
			Entry("should forbid Shoot with '.' in the name (not a DNS-1123 label compliant name)",
				metav1.ObjectMeta{Name: "shoot.test", Namespace: "my-namespace"},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("metadata.name"),
				}))),
			),
			Entry("should forbid Shoot with '_' in the name (not a DNS-1123 subdomain)",
				metav1.ObjectMeta{Name: "shoot_test", Namespace: "my-namespace"},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("metadata.name"),
				}))),
			),
			Entry("should forbid Shoot with name containing two consecutive hyphens",
				metav1.ObjectMeta{Name: "sho--oot", Namespace: "my-namespace"},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("metadata.name"),
				}))),
			),
		)

		Context("extension component versions", func() {
			It("should accept valid extension components", func() {
				shoot.Spec.Extensions = []core.Extension{
					{
						Type: "shoot-traefik",
						Components: []core.ShootExtensionComponent{
							{Name: "traefik", Version: new("3.1.4")},
						},
					},
				}

				Expect(ValidateShoot(shoot)).To(BeEmpty())
			})

			It("should reject duplicate component names within one extension", func() {
				shoot.Spec.Extensions = []core.Extension{
					{
						Type: "shoot-traefik",
						Components: []core.ShootExtensionComponent{
							{Name: "traefik", Version: new("3.1.4")},
							{Name: "traefik", Version: new("3.1.4")},
						},
					},
				}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.extensions[0].components[1].name"),
				}))))
			})

			It("should reject a component entry that pins nothing", func() {
				shoot.Spec.Extensions = []core.Extension{
					{
						Type: "shoot-traefik",
						Components: []core.ShootExtensionComponent{
							{Name: "traefik"},
						},
					},
				}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.extensions[0].components[0]"),
				}))))
			})

			It("should reject an empty pinned version", func() {
				shoot.Spec.Extensions = []core.Extension{
					{
						Type: "shoot-traefik",
						Components: []core.ShootExtensionComponent{
							{Name: "traefik", Version: new("")},
						},
					},
				}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.extensions[0].components[0].version"),
				}))))
			})

			It("should reject an unsupported auto-update strategy", func() {
				shoot.Spec.Extensions = []core.Extension{
					{
						Type: "shoot-traefik",
						AutoUpdate: &core.ExtensionAutoUpdate{
							Enabled:        true,
							UpdateStrategy: new(core.MachineImageUpdateStrategy("weekly")),
						},
					},
				}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("spec.extensions[0].autoUpdate.updateStrategy"),
				}))))
			})
		})

		It("should forbid empty Shoot resources", func() {
			shoot := &core.Shoot{
				ObjectMeta: metav1.ObjectMeta{},
				Spec:       core.ShootSpec{},
			}

			errorList := ValidateShoot(shoot)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("metadata.name"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("metadata.namespace"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.kubernetes.version"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.provider.type"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.cloudProfile.name"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.region"),
				})),
			))
		})

		Context("#ValidateShootHAControlPlaneUpdate", func() {
			It("should pass as Shoot ControlPlane Spec with HA set to zone has not changed", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}}}
				newShoot := prepareShootForUpdate(shoot)
				errorList := ValidateShootHAConfigUpdate(newShoot, shoot)
				Expect(errorList).To(BeEmpty())
			})

			It("should pass as non-HA Shoot ControlPlane Spec has not changed", func() {
				newShoot := prepareShootForUpdate(shoot)
				errorList := ValidateShootHAConfigUpdate(newShoot, shoot)
				Expect(errorList).To(BeEmpty())
			})

			It("should allow upgrading from non-HA to HA Shoot ControlPlane.HighAvailability Spec", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{}
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}}}
				errorList := ValidateShootHAConfigUpdate(newShoot, shoot)
				Expect(errorList).To(BeEmpty())
			})

			Context("shoot is scheduled", func() {
				BeforeEach(func() {
					shoot.Spec.SeedName = new("someSeed")
				})

				It("should forbid to change the Shoot ControlPlane spec", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}}}
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeNode}}}

					errorList := ValidateShootHAConfigUpdate(newShoot, shoot)
					Expect(errorList).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":     Equal(field.ErrorTypeInvalid),
							"BadValue": Equal(core.FailureToleranceTypeNode),
							"Field":    Equal("spec.controlPlane.highAvailability.failureTolerance.type"),
						})),
					))
				})

				It("should forbid to unset of Shoot ControlPlane", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}}}
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.ControlPlane = nil

					errorList := ValidateShootHAConfigUpdate(newShoot, shoot)

					Expect(errorList).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("spec.controlPlane.highAvailability.failureTolerance.type"),
						})),
					))
				})
			})

			Context("shoot is not scheduled", func() {
				It("should allow to change the Shoot ControlPlane spec", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}}}
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeNode}}}

					Expect(ValidateShootHAConfigUpdate(newShoot, shoot)).To(BeEmpty())
				})

				It("should allow to unset of Shoot ControlPlane", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}}}
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.ControlPlane = nil

					Expect(ValidateShootHAConfigUpdate(newShoot, shoot)).To(BeEmpty())
				})
			})

			Context("shoot is hibernated", func() {
				It("should not allow upgrading from non-HA to HA when Spec.Hibernation.Enabled is set to `true`", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{}
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}}}
					newShoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}
					errorList := ValidateShootHAConfigUpdate(newShoot, shoot)
					Expect(errorList).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.controlPlane.highAvailability.failureTolerance.type"),
							"Detail": Equal("Shoot is currently hibernated and cannot be scaled up to HA. Please make sure your cluster has woken up before scaling it up to HA"),
						})),
					))
				})

				It("should not allow upgrading from non-HA to HA when Status.IsHibernation is set to `true`", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{}
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeNode}}}
					newShoot.Status.IsHibernated = true
					errorList := ValidateShootHAConfigUpdate(newShoot, shoot)
					Expect(errorList).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.controlPlane.highAvailability.failureTolerance.type"),
							"Detail": Equal("Shoot is currently hibernated and cannot be scaled up to HA. Please make sure your cluster has woken up before scaling it up to HA"),
						})),
					))
				})

				It("should not allow upgrading from non-HA to HA when Spec.Hibernation.Enabled is set to `false` and Status.IsHibernation is set to `true`", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{}
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeNode}}}
					newShoot.Spec.Hibernation = &core.Hibernation{Enabled: new(false)}
					newShoot.Status.IsHibernated = true
					errorList := ValidateShootHAConfigUpdate(newShoot, shoot)
					Expect(errorList).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.controlPlane.highAvailability.failureTolerance.type"),
							"Detail": Equal("Shoot is currently hibernated and cannot be scaled up to HA. Please make sure your cluster has woken up before scaling it up to HA"),
						})),
					))
				})

				It("should allow upgrading from non-HA to HA when Spec.Hibernation.Enabled is set to `false` and Status.IsHibernation is set to `false`", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{}
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeNode}}}
					newShoot.Spec.Hibernation = &core.Hibernation{Enabled: new(false)}
					newShoot.Status.IsHibernated = false
					errorList := ValidateShootHAConfigUpdate(newShoot, shoot)
					Expect(errorList).To(BeEmpty())
				})
			})
		})

		Context("#ValidateShootHAConfig", func() {
			It("should forbid to set unsupported failure tolerance type", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{}
				unsupportedFailureTolerance := core.FailureToleranceType("not-supported-value")
				shoot.Spec.ControlPlane = &core.ControlPlane{HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: unsupportedFailureTolerance}}}
				errorList := ValidateShootHAConfig(shoot)
				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeNotSupported),
						"Field": Equal("spec.controlPlane.highAvailability.failureTolerance.type"),
					})),
				))
			})
		})

		Context("#ValidateForceDeletion", func() {
			It("should not allow setting the force-deletion annotation if the Shoot does not have a deletionTimestamp", func() {
				newShoot := prepareShootForUpdate(shoot)

				metav1.SetMetaDataAnnotation(&newShoot.ObjectMeta, v1beta1constants.AnnotationConfirmationForceDeletion, "1")

				Expect(ValidateForceDeletion(newShoot, shoot)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[confirmation.gardener.cloud/force-deletion]"),
						"Detail": Equal("force-deletion annotation cannot be set when Shoot deletionTimestamp is nil"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[confirmation.gardener.cloud/force-deletion]"),
						"Detail": Equal("force-deletion annotation cannot be set when Shoot status does not contain one of these error codes: [ERR_CLEANUP_CLUSTER_RESOURCES ERR_CONFIGURATION_PROBLEM ERR_INFRA_DEPENDENCIES ERR_INFRA_UNAUTHENTICATED ERR_INFRA_UNAUTHORIZED]"),
					})),
				))
			})

			It("should not allow setting the force-deletion annotation if the Shoot status does not have an error code", func() {
				newShoot := prepareShootForUpdate(shoot)

				metav1.SetMetaDataAnnotation(&newShoot.ObjectMeta, v1beta1constants.AnnotationConfirmationForceDeletion, "T")
				newShoot.DeletionTimestamp = &metav1.Time{Time: time.Now()}

				Expect(ValidateForceDeletion(newShoot, shoot)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[confirmation.gardener.cloud/force-deletion]"),
						"Detail": Equal("force-deletion annotation cannot be set when Shoot status does not contain one of these error codes: [ERR_CLEANUP_CLUSTER_RESOURCES ERR_CONFIGURATION_PROBLEM ERR_INFRA_DEPENDENCIES ERR_INFRA_UNAUTHENTICATED ERR_INFRA_UNAUTHORIZED]"),
					})),
				))
			})

			It("should not allow setting the force-deletion annotation if the Shoot status does not have a required error code", func() {
				newShoot := prepareShootForUpdate(shoot)

				metav1.SetMetaDataAnnotation(&newShoot.ObjectMeta, v1beta1constants.AnnotationConfirmationForceDeletion, "T")
				newShoot.DeletionTimestamp = &metav1.Time{Time: time.Now()}
				newShoot.Status = core.ShootStatus{
					LastErrors: []core.LastError{
						{
							Codes: []core.ErrorCode{core.ErrorProblematicWebhook},
						},
					},
				}

				Expect(ValidateForceDeletion(newShoot, shoot)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[confirmation.gardener.cloud/force-deletion]"),
						"Detail": Equal("force-deletion annotation cannot be set when Shoot status does not contain one of these error codes: [ERR_CLEANUP_CLUSTER_RESOURCES ERR_CONFIGURATION_PROBLEM ERR_INFRA_DEPENDENCIES ERR_INFRA_UNAUTHENTICATED ERR_INFRA_UNAUTHORIZED]"),
					})),
				))
			})

			It("should not do anything if the both new and old Shoot have the annotation", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.AnnotationConfirmationForceDeletion, "true")
				shoot.DeletionTimestamp = &metav1.Time{Time: time.Now()}
				newShoot := shoot.DeepCopy()

				Expect(ValidateForceDeletion(newShoot, shoot)).To(BeEmpty())
			})

			It("should forbid to remove the annotation once set", func() {
				newShoot := shoot.DeepCopy()

				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.AnnotationConfirmationForceDeletion, "true")
				newShoot.DeletionTimestamp = &metav1.Time{Time: time.Now()}

				err := ValidateForceDeletion(newShoot, shoot)
				Expect(err).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("metadata.annotations[confirmation.gardener.cloud/force-deletion]"),
					"Detail": Equal("force-deletion annotation cannot be removed once set"),
				}))))
			})

			It("should allow setting the force-deletion annotation if the Shoot has a deletionTimestamp and the status has a required ErrorCode", func() {
				newShoot := shoot.DeepCopy()
				metav1.SetMetaDataAnnotation(&newShoot.ObjectMeta, v1beta1constants.AnnotationConfirmationForceDeletion, "true")
				newShoot.DeletionTimestamp = &metav1.Time{Time: time.Now()}
				newShoot.Status = core.ShootStatus{
					LastErrors: []core.LastError{
						{
							Codes: []core.ErrorCode{core.ErrorConfigurationProblem},
						},
					},
				}

				Expect(ValidateForceDeletion(newShoot, shoot)).To(BeEmpty())
			})
		})

		Context("exposure class", func() {
			It("should forbid invalid exposure class names", func() {
				shoot.Spec.ExposureClassName = new("$invalid.class.[]name{}/")
				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.exposureClassName"),
					})),
				))
			})

			It("should allow valid exposure class name", func() {
				shoot.Spec.ExposureClassName = new("exposure-class-1")
				errorList := ValidateShoot(shoot)
				Expect(errorList).To(BeEmpty())
			})

			It("should pass as exposure class is not changed", func() {
				shoot.Spec.ExposureClassName = new("exposure-class-1")
				newShoot := prepareShootForUpdate(shoot)

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should allow to change the exposure class", func() {
				shoot.Spec.ExposureClassName = new("exposure-class-1")
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.ExposureClassName = new("exposure-class-2")

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(BeEmpty())
			})
		})

		DescribeTable("purpose validation",
			func(purpose core.ShootPurpose, namespace string, matcher gomegatypes.GomegaMatcher) {
				shootCopy := shoot.DeepCopy()
				shootCopy.Namespace = namespace
				shootCopy.Spec.Purpose = &purpose
				shootCopy.Spec.Addons = nil
				errorList := ValidateShoot(shootCopy)
				Expect(errorList).To(matcher)
			},

			Entry("evaluation purpose", core.ShootPurposeEvaluation, "dev", BeEmpty()),
			Entry("testing purpose", core.ShootPurposeTesting, "dev", BeEmpty()),
			Entry("development purpose", core.ShootPurposeDevelopment, "dev", BeEmpty()),
			Entry("production purpose", core.ShootPurposeProduction, "dev", BeEmpty()),
			Entry("infrastructure purpose in garden namespace", core.ShootPurposeInfrastructure, "garden", BeEmpty()),
			Entry("infrastructure purpose in other namespace", core.ShootPurposeInfrastructure, "dev", ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeNotSupported),
				"Field": Equal("spec.purpose"),
			})))),
			Entry("unknown purpose", core.ShootPurpose("foo"), "dev", ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeNotSupported),
				"Field": Equal("spec.purpose"),
			})))),
		)

		Context("Addons validation", func() {
			DescribeTable("addons validation",
				func(purpose core.ShootPurpose, kubernetesVersion string, allowed bool) {
					shootCopy := shoot.DeepCopy()
					shootCopy.Spec.Addons = &core.Addons{KubernetesDashboard: &core.KubernetesDashboard{Addon: addon}}
					shootCopy.Spec.Purpose = &purpose
					shootCopy.Spec.Kubernetes.Version = kubernetesVersion

					errorList := ValidateShoot(shootCopy)

					expect := Expect(errorList).To
					if allowed {
						expect = Expect(errorList).NotTo
					}

					expect(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeForbidden),
						"Field": Equal("spec.addons"),
					}))))
				},
				Entry("should allow addons on evaluation shoots", core.ShootPurposeEvaluation, "1.34.0", true),
				Entry("should forbid addons on testing shoots", core.ShootPurposeTesting, "1.34.0", false),
				Entry("should forbid addons on development shoots", core.ShootPurposeDevelopment, "1.34.0", false),
				Entry("should forbid addons on production shoots", core.ShootPurposeProduction, "1.34.0", false),
				Entry("should forbid addons starting with Kubernetes 1.35", core.ShootPurposeEvaluation, "1.35.0", false),
			)

			It("should forbid addon configuration if the shoot is workerless", func() {
				shoot.Spec.Provider.Workers = []core.Worker{}
				shoot.Spec.Addons = &core.Addons{}
				shoot.Spec.Kubernetes.KubeControllerManager = nil

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.addons"),
					"Detail": ContainSubstring("addons cannot be enabled for Workerless Shoot clusters"),
				}))))
			})

			It("should forbid unsupported addon configuration", func() {
				shoot.Spec.Kubernetes.Version = "1.34.0"
				shoot.Spec.Addons = &core.Addons{KubernetesDashboard: &core.KubernetesDashboard{
					Addon:              addon,
					AuthenticationMode: new("does-not-exist"),
				}}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("spec.addons.kubernetesDashboard.authenticationMode"),
				}))))
			})
		})

		It("should forbid unsupported specification (provider independent)", func() {
			shoot.Spec.CloudProfileName = nil
			shoot.Spec.Region = ""
			shoot.Spec.SecretBindingName = new("")
			shoot.Spec.SeedName = new("")
			shoot.Spec.SeedSelector = &core.SeedSelector{
				LabelSelector: metav1.LabelSelector{MatchLabels: map[string]string{"foo": "no/slash/allowed"}},
			}
			shoot.Spec.Provider.Type = ""

			errorList := ValidateShoot(shoot)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.cloudProfile.name"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.region"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.secretBindingName"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.seedName"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.seedSelector.matchLabels"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.provider.type"),
				})),
			))
		})

		Context("SecretBindingName/CredentialsBinding validation", func() {
			It("should forbid adding secretBindingName in case of workerless shoot", func() {
				shoot.Spec.Provider.Workers = nil
				shoot.Spec.SecretBindingName = new("foo")

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.secretBindingName"),
					"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
				}))))
			})

			It("should forbid adding credentialsBindingName in case of workerless shoot", func() {
				shoot.Spec.Provider.Workers = nil
				shoot.Spec.CredentialsBindingName = new("foo")

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.credentialsBindingName"),
					"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
				}))))
			})

			It("should allow nil secretBindingName in case of workerless shoot", func() {
				shoot.Spec.Provider.Workers = nil
				shoot.Spec.Addons = nil
				shoot.Spec.SecretBindingName = nil
				shoot.Spec.Kubernetes.KubeControllerManager = nil
				shoot.Spec.Networking = nil
				shoot.Spec.Kubernetes.KubeControllerManager = nil

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should allow nil credentialsBindingName in case of workerless shoot", func() {
				shoot.Spec.Provider.Workers = nil
				shoot.Spec.Addons = nil
				shoot.Spec.SecretBindingName = nil
				shoot.Spec.CredentialsBindingName = nil
				shoot.Spec.Kubernetes.KubeControllerManager = nil
				shoot.Spec.Networking = nil
				shoot.Spec.Kubernetes.KubeControllerManager = nil

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should forbid setting both secretBindingName and credentialsBindingName", func() {
				shoot.Spec.SecretBindingName = new("foo")
				shoot.Spec.CredentialsBindingName = new("foo")

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.secretBindingName"),
					"Detail": Equal("is incompatible with credentialsBindingName"),
				}))))
			})

			It("should forbid not setting at least one of secretBindingName or credentialsBindingName", func() {
				shoot.Spec.SecretBindingName = nil
				shoot.Spec.CredentialsBindingName = nil

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("spec.secretBindingName"),
					"Detail": Equal("must be set when credentialsBindingName is not"),
				}))))
			})

			It("should forbid updating secretBindingName when not migrating to credentialsBindingName", func() {
				newShoot := prepareShootForUpdate(shoot)
				shoot.Spec.SecretBindingName = new("another-reference")

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.secretBindingName"),
					})),
				))
			})

			It("should allow updating credentialsBindingName", func() {
				shoot.Spec.SecretBindingName = nil
				shoot.Spec.CredentialsBindingName = new("foo")
				newShoot := prepareShootForUpdate(shoot)
				shoot.Spec.CredentialsBindingName = new("another-reference")

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should allow switching from secretBindingName to credentialsBindingName", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.SecretBindingName = nil
				newShoot.Spec.CredentialsBindingName = new("another-reference")

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should not allow switching from credentialsBindingName to secretBindingName", func() {
				shoot.Spec.SecretBindingName = nil
				shoot.Spec.CredentialsBindingName = new("another-reference")
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.SecretBindingName = new("foo")
				newShoot.Spec.CredentialsBindingName = nil

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.secretBindingName"),
						"Detail": Equal("field is immutable"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.credentialsBindingName"),
						"Detail": Equal("the field cannot be unset"),
					})),
				))
			})

			DescribeTable("secretBindingName validation for Kubernetes >= 1.34",
				func(kubernetesVersion string) {
					shoot.Spec.SecretBindingName = new("my-secret")
					shoot.Spec.Kubernetes.Version = kubernetesVersion

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.secretBindingName"),
						"Detail": Equal("for Kubernetes versions >= 1.34, secretBindingName field is no longer supported, use spec.credentialsBindingName instead"),
					}))))
				},
				Entry("should forbid secretBindingName for Kubernetes = 1.34", "1.34.0"),
				Entry("should forbid secretBindingName for Kubernetes > 1.34", "1.35.0"),
			)
		})

		It("should forbid adding invalid/duplicate emails", func() {
			shoot.Spec.Monitoring.Alerting.EmailReceivers = []string{
				"z",
				"foo@bar.baz",
				"foo@bar.baz",
			}

			errorList := ValidateShoot(shoot)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.monitoring.alerting.emailReceivers[0]"),
					"Detail": Equal("must provide a valid email"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.monitoring.alerting.emailReceivers[2]"),
				})),
			))
		})

		It("should forbid invalid tolerations", func() {
			shoot.Spec.Tolerations = []core.Toleration{
				{},
				{Key: "foo"},
				{Key: "foo"},
				{Key: "bar", Value: new("baz")},
				{Key: "bar", Value: new("baz")},
				{Key: "!nvalid", Value: new("va!ue")},
				{Key: strings.Repeat("n", 64)},
			}

			errorList := ValidateShoot(shoot)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.tolerations[0].key"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.tolerations[2]"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.tolerations[4]"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.tolerations[5].key"),
					"BadValue": Equal("!nvalid"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.tolerations[5].value"),
					"BadValue": Equal("va!ue"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.tolerations[6].key"),
					"BadValue": Equal(strings.Repeat("n", 64)),
					"Detail":   Equal("name part must be no more than 63 bytes"),
				})),
			))
		})

		It("should forbid invalid provider type", func() {
			shoot.Spec.Provider.Type = "!nvalid"

			errorList := ValidateShoot(shoot)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.provider.type"),
					"BadValue": Equal("!nvalid"),
				})),
			))
		})

		It("should forbid updating some cloud keys", func() {
			newShoot := prepareShootForUpdate(shoot)
			shoot.Spec.CloudProfileName = new("another-profile")
			shoot.Spec.Region = "another-region"
			// shoot.Spec.SecretBindingName = new("another-reference")
			// shoot.Spec.CredentialsBindingName = new("another-reference")
			shoot.Spec.Provider.Type = "another-provider"

			errorList := ValidateShootUpdate(newShoot, shoot)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.region"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.provider.type"),
				})),
			))
		})

		Context("Extensions validation", func() {
			It("should forbid passing an extension w/o type information", func() {
				extension := core.Extension{}
				shoot.Spec.Extensions = append(shoot.Spec.Extensions, extension)

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("spec.extensions[0].type"),
					}))))
			})

			It("should forbid passing an extension w/ invalid type information", func() {
				extension := core.Extension{
					Type: "!nvalid",
				}
				shoot.Spec.Extensions = append(shoot.Spec.Extensions, extension)

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":     Equal(field.ErrorTypeInvalid),
						"Field":    Equal("spec.extensions[0].type"),
						"BadValue": Equal("!nvalid"),
					}))))
			})

			It("should allow passing an extension w/ type information", func() {
				extension := core.Extension{
					Type: "arbitrary",
				}
				shoot.Spec.Extensions = append(shoot.Spec.Extensions, extension)

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should forbid passing an extension of same type more than once", func() {
				extension := core.Extension{
					Type: "arbitrary",
				}
				shoot.Spec.Extensions = append(shoot.Spec.Extensions, extension, extension)

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeDuplicate),
						"Field": Equal("spec.extensions[1].type"),
					}))))
			})

			It("should allow passing more than one extension of different type", func() {
				extension := core.Extension{
					Type: "arbitrary",
				}
				shoot.Spec.Extensions = append(shoot.Spec.Extensions, extension, extension)
				shoot.Spec.Extensions[1].Type = "arbitrary-2"

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})
		})

		Context("Resources validation", func() {
			It("should forbid resources w/o names or w/ invalid references", func() {
				ref := core.NamedResourceReference{}
				shoot.Spec.Resources = append(shoot.Spec.Resources, ref)

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("spec.resources[0].name"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("spec.resources[0].resourceRef.kind"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("spec.resources[0].resourceRef.name"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("spec.resources[0].resourceRef.apiVersion"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeNotSupported),
						"Field": Equal("spec.resources[0].resourceRef"),
					})),
				))
			})

			It("should forbid resources of kind other than Secret/ConfigMap/WorkloadIdentity", func() {
				ref := core.NamedResourceReference{
					Name: "test",
					ResourceRef: autoscalingv1.CrossVersionObjectReference{
						Kind:       "ServiceAccount",
						Name:       "test-sa",
						APIVersion: "v1",
					},
				}
				shoot.Spec.Resources = append(shoot.Spec.Resources, ref)

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":     Equal(field.ErrorTypeNotSupported),
						"Field":    Equal("spec.resources[0].resourceRef"),
						"BadValue": Equal("/v1, Kind=ServiceAccount"),
					})),
				))
			})

			It("should forbid resources with non-unique names", func() {
				ref := core.NamedResourceReference{
					Name: "test",
					ResourceRef: autoscalingv1.CrossVersionObjectReference{
						Kind:       "Secret",
						Name:       "test-secret",
						APIVersion: "v1",
					},
				}
				shoot.Spec.Resources = append(shoot.Spec.Resources, ref, ref)

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeDuplicate),
						"Field": Equal("spec.resources[1].name"),
					})),
				))
			})

			It("should allow resources w/ names and valid references", func() {
				ref := core.NamedResourceReference{
					Name: "test",
					ResourceRef: autoscalingv1.CrossVersionObjectReference{
						Kind:       "Secret",
						Name:       "test-secret",
						APIVersion: "v1",
					},
				}

				ref2 := core.NamedResourceReference{
					Name: "test-cm",
					ResourceRef: autoscalingv1.CrossVersionObjectReference{
						Kind:       "ConfigMap",
						Name:       "test-cm",
						APIVersion: "v1",
					},
				}

				ref3 := core.NamedResourceReference{
					Name: "test-wi",
					ResourceRef: autoscalingv1.CrossVersionObjectReference{
						Kind:       "WorkloadIdentity",
						Name:       "test-wi",
						APIVersion: "security.gardener.cloud/v1alpha1",
					},
				}

				shoot.Spec.Resources = append(shoot.Spec.Resources, ref, ref2, ref3)

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})
		})

		It("should allow updating the seed if it has not been set previously", func() {
			newShoot := prepareShootForUpdate(shoot)
			newShoot.Spec.SeedName = new("another-seed")
			shoot.Spec.SeedName = nil

			errorList := ValidateShootUpdate(newShoot, shoot)

			Expect(errorList).To(BeEmpty())
		})

		Context("Provider validation", func() {
			BeforeEach(func() {
				provider := core.Provider{
					Type:    "foo",
					Workers: []core.Worker{worker},
				}

				shoot.Spec.Provider = provider
			})

			It("should not return any errors", func() {
				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should enforce unique worker names", func() {
				shoot.Spec.Provider.Workers = []core.Worker{worker, worker}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.provider.workers[1].name"),
				}))))
			})

			Describe("worker pools count", func() {
				var (
					tooManyWorkerPoolsError = PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeTooMany),
						"Field":  Equal("spec.provider.workers"),
						"Detail": Equal("must have at most 300 items"),
					}))

					workersWithCount = func(count int) []core.Worker {
						workers := make([]core.Worker, 0, count)
						for i := range count {
							w := worker.DeepCopy()
							w.Name = fmt.Sprintf("worker-%d", i)
							workers = append(workers, *w)
						}
						return workers
					}
				)

				BeforeEach(func() {
					shoot.Spec.CloudProfileName = nil
					shoot.Spec.CloudProfile = &core.CloudProfileReference{Kind: "CloudProfile", Name: "test-profile"}
					shoot.Spec.SecretBindingName = nil
					shoot.Spec.CredentialsBindingName = new("my-credentials")
				})

				It("should allow creating a Shoot with the maximum number of worker pools", func() {
					shoot.Spec.Provider.Workers = workersWithCount(300)

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should forbid creating a Shoot with more than the maximum number of worker pools", func() {
					shoot.Spec.Provider.Workers = workersWithCount(301)

					Expect(ValidateShoot(shoot)).To(ConsistOf(tooManyWorkerPoolsError))
				})

				DescribeTable("updating a Shoot with Kubernetes version < 1.38",
					func(oldCount, newCount int, matcher gomegatypes.GomegaMatcher) {
						shoot.Spec.Kubernetes.Version = "1.37.0"
						shoot.Spec.Provider.Workers = workersWithCount(oldCount)
						newShoot := prepareShootForUpdate(shoot)
						newShoot.Spec.Provider.Workers = workersWithCount(newCount)

						Expect(ValidateShootUpdate(newShoot, shoot)).To(matcher)
					},

					Entry("should allow increasing the worker pools count up to the maximum", 299, 300, BeEmpty()),
					Entry("should forbid increasing the worker pools count above the maximum", 300, 301, ConsistOf(tooManyWorkerPoolsError)),
					Entry("should allow an unchanged worker pools count above the maximum", 301, 301, BeEmpty()),
					Entry("should forbid increasing a worker pools count which is already above the maximum", 301, 302, ConsistOf(tooManyWorkerPoolsError)),
					Entry("should forbid decreasing a worker pools count which stays above the maximum", 302, 301, ConsistOf(tooManyWorkerPoolsError)),
					Entry("should allow decreasing a worker pools count to the maximum", 301, 300, BeEmpty()),
				)

				It("should forbid an unchanged worker pools count above the maximum for Kubernetes version >= 1.38", func() {
					shoot.Spec.Kubernetes.Version = "1.38.0"
					shoot.Spec.Provider.Workers = workersWithCount(301)
					newShoot := prepareShootForUpdate(shoot)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(tooManyWorkerPoolsError))
				})

				It("should forbid updating the Kubernetes version to 1.38 when the worker pools count is above the maximum", func() {
					shoot.Spec.Kubernetes.Version = "1.37.0"
					shoot.Spec.Provider.Workers = workersWithCount(301)
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.Version = "1.38.0"

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(tooManyWorkerPoolsError))
				})
			})

			It("should forbid invalid worker configuration", func() {
				w := invalidWorker.DeepCopy()
				shoot.Spec.Provider.Workers = []core.Worker{*w}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].name"),
						"Detail": ContainSubstring("a lowercase RFC 1123 label must consist of lower case alphanumeric characters or"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeRequired),
						"Field":  Equal("spec.provider.workers[0].machine.type"),
						"Detail": ContainSubstring("must specify a machine type"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeRequired),
						"Field":  Equal("spec.provider.workers[0].machine.image"),
						"Detail": ContainSubstring("must specify a machine image"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].minimum"),
						"Detail": ContainSubstring("minimum value must not be negative"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].maximum"),
						"Detail": ContainSubstring("maximum value must not be negative"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.provider.workers[0].maximum"),
						"Detail": ContainSubstring("maximum value must not be less than minimum value"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.provider.workers[0].maximum"),
						"Detail": ContainSubstring("maximum node count should be greater than or equal to the number of zones specified for this pool"),
					})),
				))
			})

			It("should allow workers min = 0 if max > 0", func() {
				shoot.Spec.Provider.Workers = []core.Worker{workerAutoScalingMinZero, worker}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should allow workers having min=max=0 if at least one pool is active", func() {
				shoot.Spec.Provider.Workers = []core.Worker{worker, workerAutoScalingMinMaxZero}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should allow workers having min=0", func() {
				shoot.Spec.Provider.Workers[0].Minimum = 0
				errorList := ValidateShoot(shoot)
				Expect(errorList).To(BeEmpty())
			})

			It("should forbid too long worker names", func() {
				shoot.Spec.Provider.Workers[0] = invalidWorkerTooLongName

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeTooLong),
					"Field": Equal("spec.provider.workers[0].name"),
				}))))
			})

			It("should forbid worker pools with names that are not DNS-1123 label compliant", func() {
				shoot.Spec.Provider.Workers = []core.Worker{invalidWorkerName}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.provider.workers[0].name"),
				}))))
			})

			It("should not allow adding a worker pool to a workerless shoot", func() {
				shoot.Spec.Provider.Workers = []core.Worker{}
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Provider.Workers = append(newShoot.Spec.Provider.Workers, worker)

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers"),
					"Detail": ContainSubstring("cannot switch from a workerless Shoot to a Shoot with workers"),
				}))))
			})

			It("should not allow switching from a Shoot with workers to a workerless Shoot", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Provider.Workers = []core.Worker{}

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers"),
					"Detail": ContainSubstring("cannot switch from a Shoot with workers to a workerless Shoot"),
				}))))
			})

			It("should allow adding a worker pool", func() {
				newShoot := prepareShootForUpdate(shoot)

				worker := *shoot.Spec.Provider.Workers[0].DeepCopy()
				worker.Name = "second-worker"

				newShoot.Spec.Provider.Workers = append(newShoot.Spec.Provider.Workers, worker)

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should allow removing a worker pool", func() {
				newShoot := prepareShootForUpdate(shoot)

				worker := *shoot.Spec.Provider.Workers[0].DeepCopy()
				worker.Name = "second-worker"

				shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, worker)

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should allow swapping worker pools", func() {
				newShoot := prepareShootForUpdate(shoot)

				worker := *shoot.Spec.Provider.Workers[0].DeepCopy()
				worker.Name = "second-worker"

				newShoot.Spec.Provider.Workers = append(newShoot.Spec.Provider.Workers, worker)
				shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, worker)

				newShoot.Spec.Provider.Workers = []core.Worker{newShoot.Spec.Provider.Workers[1], newShoot.Spec.Provider.Workers[0]}

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should prevent setting InfrastructureConfig for workerless Shoot", func() {
				shoot.Spec.Provider.Workers = nil
				shoot.Spec.Addons = nil
				shoot.Spec.Kubernetes.KubeControllerManager = nil

				shoot.Spec.Provider.InfrastructureConfig = &runtime.RawExtension{
					Raw: []byte("foo"),
				}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.infrastructureConfig"),
					"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
				}))))
			})

			It("should prevent setting ControlPlaneConfig for workerless Shoot", func() {
				shoot.Spec.Provider.Workers = nil
				shoot.Spec.Addons = nil
				shoot.Spec.Kubernetes.KubeControllerManager = nil

				shoot.Spec.Provider.ControlPlaneConfig = &runtime.RawExtension{
					Raw: []byte("foo"),
				}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.controlPlaneConfig"),
					"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
				}))))
			})

			Describe("WorkersSettings validation", func() {
				It("should not allow setting it for workerless Shoots", func() {
					shoot.Spec.Provider.Workers = []core.Worker{}
					shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.provider.workersSettings"),
						"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
					}))))
				})

				It("should be able to set it for Shoots with worker", func() {
					shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(BeEmpty())
				})

				It("should allow valid global sysctls", func() {
					shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{
						Sysctls: map[string]string{"net.ipv4.tcp_wmem": "4096 131072 16777216"},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should reject invalid global sysctls", func() {
					shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{
						Sysctls: map[string]string{"net.ipv4.tcp_wmem": ""},
					}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Field": Equal("spec.provider.workersSettings.sysctls.net.ipv4.tcp_wmem"),
					}))))
				})
			})

			Context("self-hosted shoots", func() {
				BeforeEach(func() {
					// Self-hosted shoots are required to reside in the garden namespace.
					shoot.Namespace = "garden"

					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)
					shoot.Spec.Provider.Workers[0].MaxSurge = new(intstr.FromInt32(0))
					shoot.Spec.Provider.Workers[0].MaxUnavailable = new(intstr.FromInt32(1))

					w := worker
					w.Name = "worker-2"
					w.UpdateStrategy = nil
					shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, w)
				})

				It("should allow 'ControlPlane' field for worker pool", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should prevent creating a self-hosted shoot outside the garden namespace", func() {
					shoot.Namespace = "other-namespace"
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("metadata.namespace"),
						"Detail": ContainSubstring(`self-hosted shoots must be in the "garden" namespace`),
					}))))
				})

				It("should prevent having more then one 'ControlPlane' worker pool", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, core.Worker{ControlPlane: &core.WorkerControlPlane{}})

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[2].controlPlane"),
						"Detail": ContainSubstring("cannot have more than one worker pool marked for control plane components"),
					}))))
				})

				It("should prevent setting a seed name", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.SeedName = new("foo")

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.seedName"),
						"Detail": ContainSubstring("cannot set seedName for self-hosted shoots"),
					}))))
				})

				It("should prevent maximum != 1 without high availability", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].Maximum = 3

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].maximum"),
						"Detail": ContainSubstring("control plane worker pool must have maximum=1 when high availability is not configured"),
					}))))
				})

				It("should allow minimum=maximum=1 without high availability", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should prevent maxSurge != 0 without high availability and AutoInPlaceUpdate update strategy", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].MaxSurge = new(intstr.FromInt32(1))

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].maxSurge"),
						"Detail": ContainSubstring("control plane worker pool must have maxSurge=0 when update strategy is AutoInPlaceUpdate"),
					}))))
				})

				It("should prevent maxUnavailable != 1 without high availability and AutoInPlaceUpdate update strategy", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].MaxUnavailable = new(intstr.FromInt32(2))

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].maxUnavailable"),
						"Detail": ContainSubstring("control plane worker pool must have maxUnavailable=1 when update strategy is AutoInPlaceUpdate"),
					}))))
				})

				It("should prevent minimum != maximum", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].Minimum = 0

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].minimum"),
						"Detail": ContainSubstring("control plane worker pool must have minimum=maximum"),
					}))))
				})

				It("should allow minimum=maximum=3 with high availability", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].Minimum = 3
					shoot.Spec.Provider.Workers[0].Maximum = 3
					shoot.Spec.Provider.Workers[0].MaxSurge = new(intstr.FromInt32(0))
					shoot.Spec.Provider.Workers[0].MaxUnavailable = new(intstr.FromInt32(1))
					shoot.Spec.ControlPlane = &core.ControlPlane{
						HighAvailability: &core.HighAvailability{
							FailureTolerance: core.FailureTolerance{
								Type: core.FailureToleranceTypeNode,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should prevent maximum != 3 with high availability", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].Minimum = 5
					shoot.Spec.Provider.Workers[0].Maximum = 5
					shoot.Spec.ControlPlane = &core.ControlPlane{
						HighAvailability: &core.HighAvailability{
							FailureTolerance: core.FailureTolerance{
								Type: core.FailureToleranceTypeNode,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].maximum"),
						"Detail": ContainSubstring("control plane worker pool must have maximum=3 when high availability is configured"),
					}))))
				})

				It("should allow maxSurge=0 and maxUnavailable=1 with high availability and in-place update strategy", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].Minimum = 3
					shoot.Spec.Provider.Workers[0].Maximum = 3
					shoot.Spec.Provider.Workers[0].MaxSurge = new(intstr.FromInt32(0))
					shoot.Spec.Provider.Workers[0].MaxUnavailable = new(intstr.FromInt32(1))
					shoot.Spec.ControlPlane = &core.ControlPlane{
						HighAvailability: &core.HighAvailability{
							FailureTolerance: core.FailureTolerance{
								Type: core.FailureToleranceTypeNode,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should prevent maxSurge != 0 with high availability and in-place update strategy", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].Minimum = 3
					shoot.Spec.Provider.Workers[0].Maximum = 3
					shoot.Spec.Provider.Workers[0].MaxSurge = new(intstr.FromInt32(1))
					shoot.Spec.Provider.Workers[0].MaxUnavailable = new(intstr.FromInt32(1))
					shoot.Spec.ControlPlane = &core.ControlPlane{
						HighAvailability: &core.HighAvailability{
							FailureTolerance: core.FailureTolerance{
								Type: core.FailureToleranceTypeNode,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].maxSurge"),
						"Detail": ContainSubstring("control plane worker pool must have maxSurge=0 when update strategy is AutoInPlaceUpdate"),
					}))))
				})

				It("should prevent maxUnavailable != 1 with high availability and in-place update strategy", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].Minimum = 3
					shoot.Spec.Provider.Workers[0].Maximum = 3
					shoot.Spec.Provider.Workers[0].MaxSurge = new(intstr.FromInt32(0))
					shoot.Spec.Provider.Workers[0].MaxUnavailable = new(intstr.FromInt32(2))
					shoot.Spec.ControlPlane = &core.ControlPlane{
						HighAvailability: &core.HighAvailability{
							FailureTolerance: core.FailureTolerance{
								Type: core.FailureToleranceTypeNode,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].maxUnavailable"),
						"Detail": ContainSubstring("control plane worker pool must have maxUnavailable=1 when update strategy is AutoInPlaceUpdate"),
					}))))
				})

				It("should prevent maxSurge != 1 with high availability and rolling update strategy", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoRollingUpdate)
					shoot.Spec.Provider.Workers[0].Minimum = 3
					shoot.Spec.Provider.Workers[0].Maximum = 3
					shoot.Spec.Provider.Workers[0].MaxSurge = new(intstr.FromInt32(2))
					shoot.Spec.ControlPlane = &core.ControlPlane{
						HighAvailability: &core.HighAvailability{
							FailureTolerance: core.FailureTolerance{
								Type: core.FailureToleranceTypeNode,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].maxSurge"),
						"Detail": ContainSubstring("control plane worker pool must have maxSurge=1 when high availability is configured"),
					}))))
				})

				It("should require maxSurge to equal the number of zones with high availability and rolling update strategy", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoRollingUpdate)
					shoot.Spec.Provider.Workers[0].Minimum = 3
					shoot.Spec.Provider.Workers[0].Maximum = 3
					shoot.Spec.Provider.Workers[0].MaxSurge = new(intstr.FromInt32(1))
					shoot.Spec.Provider.Workers[0].Zones = []string{"a", "b", "c"}
					shoot.Spec.ControlPlane = &core.ControlPlane{
						HighAvailability: &core.HighAvailability{
							FailureTolerance: core.FailureTolerance{
								Type: core.FailureToleranceTypeZone,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].maxSurge"),
						"Detail": ContainSubstring("control plane worker pool must have maxSurge=3 when high availability is configured"),
					}))))
				})

				It("should prevent maxUnavailable != 0 with high availability and rolling update strategy", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoRollingUpdate)
					shoot.Spec.Provider.Workers[0].Minimum = 3
					shoot.Spec.Provider.Workers[0].Maximum = 3
					shoot.Spec.Provider.Workers[0].MaxUnavailable = new(intstr.FromInt32(1))
					shoot.Spec.ControlPlane = &core.ControlPlane{
						HighAvailability: &core.HighAvailability{
							FailureTolerance: core.FailureTolerance{
								Type: core.FailureToleranceTypeNode,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].maxUnavailable"),
						"Detail": ContainSubstring("control plane worker pool must have maxUnavailable=0 when high availability is configured"),
					}))))
				})

				It("should prevent zone failure tolerance without 3 zones", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoRollingUpdate)
					shoot.Spec.Provider.Workers[0].Minimum = 3
					shoot.Spec.Provider.Workers[0].Maximum = 3
					shoot.Spec.Provider.Workers[0].MaxSurge = new(intstr.FromInt32(2))
					shoot.Spec.Provider.Workers[0].Zones = []string{"a", "b"}
					shoot.Spec.ControlPlane = &core.ControlPlane{
						HighAvailability: &core.HighAvailability{
							FailureTolerance: core.FailureTolerance{
								Type: core.FailureToleranceTypeZone,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].zones"),
						"Detail": ContainSubstring("control plane worker pool must have exactly 3 zones when failure tolerance type is zone"),
					}))))
				})

				It("should allow zone failure tolerance with 3 zones", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoRollingUpdate)
					shoot.Spec.Provider.Workers[0].Minimum = 3
					shoot.Spec.Provider.Workers[0].Maximum = 3
					shoot.Spec.Provider.Workers[0].MaxSurge = new(intstr.FromInt32(3))
					shoot.Spec.Provider.Workers[0].MaxUnavailable = new(intstr.FromInt32(0))
					shoot.Spec.Provider.Workers[0].Zones = []string{"a", "b", "c"}
					shoot.Spec.ControlPlane = &core.ControlPlane{
						HighAvailability: &core.HighAvailability{
							FailureTolerance: core.FailureTolerance{
								Type: core.FailureToleranceTypeZone,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should prevent marking a shoot as 'self-hosted' after creation", func() {
					newShoot := prepareShootForUpdate(shoot)
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.provider.workers"),
						"Detail": ContainSubstring("cannot switch a Shoot between self-hosted and hosted mode"),
					}))))
				})

				It("should prevent marking a shoot as 'normal' after creation", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Provider.Workers[0].ControlPlane = nil

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.provider.workers"),
						"Detail": ContainSubstring("cannot switch a Shoot between self-hosted and hosted mode"),
					}))))
				})

				It("should prevent changing the control plane worker pool", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					newShoot := prepareShootForUpdate(shoot)
					// Move ControlPlane to the second pool (worker-2), keeping shoot self-hosted.
					// This checks that renaming the CP pool is forbidden.
					newShoot.Spec.Provider.Workers[0].ControlPlane = nil
					newShoot.Spec.Provider.Workers[1].ControlPlane = &core.WorkerControlPlane{}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.provider.workers"),
						"Detail": ContainSubstring("cannot change control plane worker pool"),
					}))))
				})

				Context("backup settings", func() {
					BeforeEach(func() {
						shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{Backup: &core.Backup{
							Provider: "foo",
							Region:   &region,
							CredentialsRef: &corev1.ObjectReference{
								APIVersion: "v1",
								Kind:       "Secret",
								Name:       "backup-foo",
								Namespace:  "garden",
							},
						}}
					})

					It("should forbid invalid settings", func() {
						shoot.Spec.Provider.Workers[0].ControlPlane.Backup.CredentialsRef = nil
						shoot.Spec.Provider.Workers[0].ControlPlane.Backup.Provider = ""

						Expect(ValidateShoot(shoot)).To(ContainElements(
							PointTo(MatchFields(IgnoreExtras, Fields{
								"Type":   Equal(field.ErrorTypeRequired),
								"Field":  Equal("spec.provider.workers[0].controlPlane.backup.provider"),
								"Detail": Equal(`must provide a backup cloud provider name`),
							})),
							PointTo(MatchFields(IgnoreExtras, Fields{
								"Type":   Equal(field.ErrorTypeRequired),
								"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef"),
								"Detail": Equal(`must be set to refer a Secret or WorkloadIdentity`),
							})),
						))
					})

					Context("backup credentialsRef and secretRef", func() {
						It("should require credentialsRef to be set", func() {
							shoot.Spec.Provider.Workers[0].ControlPlane.Backup.CredentialsRef = nil

							Expect(ValidateShoot(shoot)).To(ConsistOf(
								PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeRequired),
									"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef"),
									"Detail": Equal("must be set to refer a Secret or WorkloadIdentity"),
								})),
							))
						})

						It("should forbid credentialsRef to refer a WorkloadIdentity", func() {
							shoot.Spec.Provider.Workers[0].ControlPlane.Backup.CredentialsRef = &corev1.ObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Namespace: "garden", Name: "backup"}

							Expect(ValidateShoot(shoot)).To(ConsistOf(
								PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeForbidden),
									"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef"),
									"Detail": Equal("support for WorkloadIdentity as backup credentials is not yet implemented"),
								})),
							))
						})

						It("should allow credentialsRef to refer a Secret", func() {
							shoot.Spec.Provider.Workers[0].ControlPlane.Backup.CredentialsRef = &corev1.ObjectReference{APIVersion: "v1", Kind: "Secret", Namespace: "garden", Name: "backup"}

							Expect(ValidateShoot(shoot)).To(BeEmpty())
						})

						It("should forbid invalid values objectReference fields", func() {
							shoot.Spec.Provider.Workers[0].ControlPlane.Backup.CredentialsRef = &corev1.ObjectReference{APIVersion: "", Kind: "", Namespace: "", Name: ""}

							Expect(ValidateShoot(shoot)).To(ConsistOf(
								PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeRequired),
									"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef.apiVersion"),
									"Detail": Equal("must provide an apiVersion"),
								})),
								PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeRequired),
									"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef.kind"),
									"Detail": Equal("must provide a kind"),
								})),
								PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeRequired),
									"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef.name"),
									"Detail": Equal("must provide a name"),
								})),
								PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeInvalid),
									"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef.name"),
									"Detail": ContainSubstring("a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters"),
								})),
								PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeRequired),
									"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef.namespace"),
									"Detail": Equal("must provide a namespace"),
								})),
								PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeInvalid),
									"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef.namespace"),
									"Detail": ContainSubstring("a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters"),
								})),
								PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeForbidden),
									"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef.namespace"),
									"Detail": Equal("must reference credentials in the same namespace as the Shoot"),
								})),
								PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeNotSupported),
									"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef"),
									"Detail": Equal(`supported values: "security.gardener.cloud/v1alpha1.WorkloadIdentity", "v1.Secret"`),
								})),
							))
						})

						It("should enforce credentials in the same namespace", func() {
							shoot.Spec.Provider.Workers[0].ControlPlane.Backup.CredentialsRef = &corev1.ObjectReference{APIVersion: "v1", Kind: "Secret", Namespace: "other-namespace", Name: "backup"}

							Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
								"Type":   Equal(field.ErrorTypeForbidden),
								"Field":  Equal("spec.provider.workers[0].controlPlane.backup.credentialsRef.namespace"),
								"Detail": Equal("must reference credentials in the same namespace as the Shoot"),
							}))
						})
					})

					It("should forbid invalid updates", func() {
						newShoot := prepareShootForUpdate(shoot)
						newShoot.Spec.Provider.Workers[0].ControlPlane.Backup.Region = new("other-backup-region")
						newShoot.Spec.Provider.Workers[0].ControlPlane.Backup.Provider = "other-provider"

						Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElements(
							PointTo(MatchFields(IgnoreExtras, Fields{
								"Type":   Equal(field.ErrorTypeInvalid),
								"Field":  Equal("spec.provider.workers[0].controlPlane.backup.region"),
								"Detail": Equal(`field is immutable`),
							})),
							PointTo(MatchFields(IgnoreExtras, Fields{
								"Type":   Equal(field.ErrorTypeInvalid),
								"Field":  Equal("spec.provider.workers[0].controlPlane.backup.provider"),
								"Detail": Equal(`field is immutable`),
							})),
						))
					})

					It("should allow adding backup settings", func() {
						backup := shoot.Spec.Provider.Workers[0].ControlPlane.Backup.DeepCopy()
						shoot.Spec.Provider.Workers[0].ControlPlane.Backup = nil
						newShoot := prepareShootForUpdate(shoot)
						newShoot.Spec.Provider.Workers[0].ControlPlane.Backup = backup

						Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
					})

					It("should forbid removing backup settings", func() {
						newShoot := prepareShootForUpdate(shoot)
						newShoot.Spec.Provider.Workers[0].ControlPlane.Backup = nil

						Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOfFields(Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.provider.workers[0].controlPlane.backup"),
							"Detail": Equal(`field is immutable`),
						}))
					})

					It("should enforce region if backup provider is different", func() {
						shoot.Spec.Provider.Workers[0].ControlPlane.Backup.Provider = "bar"
						shoot.Spec.Provider.Workers[0].ControlPlane.Backup.Region = nil

						Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
							"Type":   Equal(field.ErrorTypeRequired),
							"Field":  Equal("spec.provider.workers[0].controlPlane.backup.region"),
							"Detail": Equal("region must be specified for if backup provider is different from shoot provider used in `spec.provider.type`"),
						}))
					})
				})

				It("should allow not referencing a SecretBinding and CredentialsBinding", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, core.Worker{
						Name:             "worker2",
						Minimum:          1,
						Maximum:          1,
						MaxSurge:         &maxSurge,
						MaxUnavailable:   &maxUnavailable,
						SystemComponents: systemComponents,
						Machine: core.Machine{
							Type: "large",
							Image: &core.ShootMachineImage{
								Name:    "image-name",
								Version: "1.0.0",
							},
							Architecture: new("amd64"),
						},
					})
					shoot.Spec.SecretBindingName = nil
					shoot.Spec.CredentialsBindingName = nil

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should fail because extension and dns are set", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
						Exposure: &core.Exposure{
							Extension: &core.ExtensionExposure{
								Type: new("stackit"),
							},
							DNS: &core.DNSExposure{},
						},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].controlPlane.exposure"),
						"Detail": Equal("cannot have dns and extension set at the same time"),
					}))
				})

				It("should fail because extension exposure type is not set", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
						Exposure: &core.Exposure{
							Extension: &core.ExtensionExposure{
								Type: nil,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeRequired),
						"Field":  Equal("spec.provider.workers[0].controlPlane.exposure.type"),
						"Detail": Equal("must specify a provider type"),
					}))
				})

				It("should fail because extension exposure type is set to an empty string", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
						Exposure: &core.Exposure{
							Extension: &core.ExtensionExposure{
								Type: new(""),
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeRequired),
						"Field":  Equal("spec.provider.workers[0].controlPlane.exposure.type"),
						"Detail": Equal("must specify a provider type"),
					}))
				})

				It("should fail because extension exposure type contains an invalid DNS1123 string", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
						Exposure: &core.Exposure{
							Extension: &core.ExtensionExposure{
								Type: new("My_Service"),
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.provider.workers[0].controlPlane.exposure.type"),
					}))
				})

				It("should work with dns set", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
						Exposure: &core.Exposure{
							DNS: &core.DNSExposure{},
						},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should work with an empty exposure", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
						Exposure: &core.Exposure{},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should work with extension set", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
						Exposure: &core.Exposure{
							Extension: &core.ExtensionExposure{
								Type: new("stackit"),
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should work with extension and config set", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
						Exposure: &core.Exposure{
							Extension: &core.ExtensionExposure{
								Type:           new("local"),
								ProviderConfig: &runtime.RawExtension{Raw: []byte(`{"apiVersion": "v1", "kind": "Configuration"}`)},
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				Describe("LoadBalancerServices validation", func() {
					It("should allow a fully populated LoadBalancerServices", func() {
						shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
							LoadBalancerServices: &core.ControlPlaneLoadBalancerServices{
								Annotations:           map[string]string{"foo": "bar"},
								ExternalTrafficPolicy: new(corev1.ServiceExternalTrafficPolicyLocal),
								ProxyProtocol:         &core.LoadBalancerServicesProxyProtocol{Allowed: true},
								Class:                 new("my-lb-class"),
							},
						}

						Expect(ValidateShoot(shoot)).To(BeEmpty())
					})

					It("should allow an empty LoadBalancerServices", func() {
						shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
							LoadBalancerServices: &core.ControlPlaneLoadBalancerServices{},
						}

						Expect(ValidateShoot(shoot)).To(BeEmpty())
					})

					It("should allow the external traffic policy 'Cluster'", func() {
						shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
							LoadBalancerServices: &core.ControlPlaneLoadBalancerServices{ExternalTrafficPolicy: new(corev1.ServiceExternalTrafficPolicyCluster)},
						}

						Expect(ValidateShoot(shoot)).To(BeEmpty())
					})

					It("should allow the external traffic policy 'Local'", func() {
						shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
							LoadBalancerServices: &core.ControlPlaneLoadBalancerServices{ExternalTrafficPolicy: new(corev1.ServiceExternalTrafficPolicyLocal)},
						}

						Expect(ValidateShoot(shoot)).To(BeEmpty())
					})

					It("should forbid an unsupported external traffic policy", func() {
						shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
							LoadBalancerServices: &core.ControlPlaneLoadBalancerServices{ExternalTrafficPolicy: new(corev1.ServiceExternalTrafficPolicy("something-else"))},
						}

						Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
							"Type":  Equal(field.ErrorTypeNotSupported),
							"Field": Equal("spec.provider.workers[0].controlPlane.loadBalancerServices.externalTrafficPolicy"),
						}))
					})

					It("should forbid invalid annotations", func() {
						shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
							LoadBalancerServices: &core.ControlPlaneLoadBalancerServices{
								Annotations: map[string]string{"foo/bar/baz": "value"},
							},
						}

						Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("spec.provider.workers[0].controlPlane.loadBalancerServices.annotations"),
						}))
					})

					It("should forbid an invalid load balancer class", func() {
						shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{
							LoadBalancerServices: &core.ControlPlaneLoadBalancerServices{
								Class: new("invalid class"),
							},
						}

						Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("spec.provider.workers[0].controlPlane.loadBalancerServices.class"),
						}))
					})
				})
			})

			Context("controlPlane exposure", func() {
				It("should allow L7 load-balancing for a regular shoot", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{Exposure: &core.ControlPlaneExposure{LoadBalancingMode: new(core.LoadBalancingL7)}}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should allow L4 load-balancing for a regular shoot", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{Exposure: &core.ControlPlaneExposure{LoadBalancingMode: new(core.LoadBalancingL4)}}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				DescribeTable("should forbid unsupported load-balancing modes",
					func(mode core.LoadBalancingMode) {
						shoot.Spec.ControlPlane = &core.ControlPlane{Exposure: &core.ControlPlaneExposure{LoadBalancingMode: &mode}}

						Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":     Equal(field.ErrorTypeNotSupported),
							"Field":    Equal("spec.controlPlane.exposure.loadBalancingMode"),
							"BadValue": Equal(mode),
						}))))
					},
					Entry("empty", core.LoadBalancingMode("")),
					Entry("upper case", core.LoadBalancingMode("L7")),
					Entry("unknown", core.LoadBalancingMode("foo")),
				)

				It("should allow an unset control plane", func() {
					shoot.Spec.ControlPlane = nil

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should allow an unset exposure", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should allow an unset load-balancing mode", func() {
					shoot.Spec.ControlPlane = &core.ControlPlane{Exposure: &core.ControlPlaneExposure{}}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should forbid L7 load-balancing for self-hosted shoots", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.ControlPlane = &core.ControlPlane{Exposure: &core.ControlPlaneExposure{LoadBalancingMode: new(core.LoadBalancingL7)}}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.controlPlane.exposure.loadBalancingMode"),
						"Detail": ContainSubstring("self-hosted shoots support L4 load-balancing only"),
					}))))
				})

				It("should allow L4 load-balancing for self-hosted shoots", func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.ControlPlane = &core.ControlPlane{Exposure: &core.ControlPlaneExposure{LoadBalancingMode: new(core.LoadBalancingL4)}}

					Expect(ValidateShoot(shoot)).NotTo(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Field": Equal("spec.controlPlane.exposure.loadBalancingMode"),
					}))))
				})

				It("should forbid L7 load-balancing when the disable-istio-tls-termination annotation is true", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.ShootDisableIstioTLSTermination, "true")
					shoot.Spec.ControlPlane = &core.ControlPlane{Exposure: &core.ControlPlaneExposure{LoadBalancingMode: new(core.LoadBalancingL7)}}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.controlPlane.exposure.loadBalancingMode"),
						"Detail": ContainSubstring("must not be set to \"true\" when loadBalancingMode is \"l7\""),
					}))))
				})

				It("should allow L4 load-balancing when the disable-istio-tls-termination annotation is true", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.ShootDisableIstioTLSTermination, "true")
					shoot.Spec.ControlPlane = &core.ControlPlane{Exposure: &core.ControlPlaneExposure{LoadBalancingMode: new(core.LoadBalancingL4)}}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should forbid L4 load-balancing when the disable-istio-tls-termination annotation is false", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.ShootDisableIstioTLSTermination, "false")
					shoot.Spec.ControlPlane = &core.ControlPlane{Exposure: &core.ControlPlaneExposure{LoadBalancingMode: new(core.LoadBalancingL4)}}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.controlPlane.exposure.loadBalancingMode"),
						"Detail": ContainSubstring("must not be set to \"false\" when loadBalancingMode is \"l4\""),
					}))))
				})

				It("should allow L7 load-balancing when the disable-istio-tls-termination annotation is false", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.ShootDisableIstioTLSTermination, "false")
					shoot.Spec.ControlPlane = &core.ControlPlane{Exposure: &core.ControlPlaneExposure{LoadBalancingMode: new(core.LoadBalancingL7)}}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})
			})

			Describe("ClusterAutoscaler options validation", func() {
				var (
					negativeDuration = metav1.Duration{Duration: -time.Second}
					positiveDuration = metav1.Duration{Duration: time.Second}
				)

				DescribeTable("cluster autoscaler values",
					func(caOptions core.ClusterAutoscalerOptions, matcher gomegatypes.GomegaMatcher) {
						Expect(ValidateClusterAutoscalerOptions(&caOptions, nil)).To(matcher)
					},
					Entry("valid with empty options", core.ClusterAutoscalerOptions{}, BeEmpty()),
					Entry("valid with nil options", nil, BeEmpty()),
					Entry("valid with all options", core.ClusterAutoscalerOptions{
						ScaleDownUtilizationThreshold:    new(0.5),
						ScaleDownGpuUtilizationThreshold: new(0.5),
						ScaleDownUnneededTime:            new(positiveDuration),
						ScaleDownUnreadyTime:             new(positiveDuration),
						MaxNodeProvisionTime:             new(positiveDuration),
					}, BeEmpty()),
					Entry("valid with ScaleDownUtilizationThreshold", core.ClusterAutoscalerOptions{
						ScaleDownUtilizationThreshold: new(0.5),
					}, BeEmpty()),
					Entry("invalid negative ScaleDownUtilizationThreshold", core.ClusterAutoscalerOptions{
						ScaleDownUtilizationThreshold: new(-0.5),
					}, ConsistOf(field.Invalid(field.NewPath("scaleDownUtilizationThreshold"), -0.5, "can not be negative"))),
					Entry("invalid > 1 ScaleDownUtilizationThreshold", core.ClusterAutoscalerOptions{
						ScaleDownUtilizationThreshold: new(1.5),
					}, ConsistOf(field.Invalid(field.NewPath("scaleDownUtilizationThreshold"), 1.5, "can not be greater than 1.0"))),
					Entry("valid with ScaleDownGpuUtilizationThreshold", core.ClusterAutoscalerOptions{
						ScaleDownGpuUtilizationThreshold: new(0.5),
					}, BeEmpty()),
					Entry("invalid negative ScaleDownGpuUtilizationThreshold", core.ClusterAutoscalerOptions{
						ScaleDownGpuUtilizationThreshold: new(-0.5),
					}, ConsistOf(field.Invalid(field.NewPath("scaleDownGpuUtilizationThreshold"), -0.5, "can not be negative"))),
					Entry("invalid > 1 ScaleDownGpuUtilizationThreshold", core.ClusterAutoscalerOptions{
						ScaleDownGpuUtilizationThreshold: new(1.5),
					}, ConsistOf(field.Invalid(field.NewPath("scaleDownGpuUtilizationThreshold"), 1.5, "can not be greater than 1.0"))),
					Entry("valid with ScaleDownUnneededTime", core.ClusterAutoscalerOptions{
						ScaleDownUnneededTime: new(metav1.Duration{Duration: time.Minute}),
					}, BeEmpty()),
					Entry("invalid negative ScaleDownUnneededTime", core.ClusterAutoscalerOptions{
						ScaleDownUnneededTime: new(negativeDuration),
					}, ConsistOf(field.Invalid(field.NewPath("scaleDownUnneededTime"), negativeDuration, "can not be negative"))),
					Entry("valid with ScaleDownUnreadyTime", core.ClusterAutoscalerOptions{
						ScaleDownUnreadyTime: new(metav1.Duration{Duration: time.Minute}),
					}, BeEmpty()),
					Entry("invalid negative ScaleDownUnreadyTime", core.ClusterAutoscalerOptions{
						ScaleDownUnreadyTime: new(negativeDuration),
					}, ConsistOf(field.Invalid(field.NewPath("scaleDownUnreadyTime"), negativeDuration, "can not be negative"))),
					Entry("valid with MaxNodeProvisionTime", core.ClusterAutoscalerOptions{
						MaxNodeProvisionTime: new(metav1.Duration{Duration: time.Minute}),
					}, BeEmpty()),
					Entry("invalid negative MaxNodeProvisionTime", core.ClusterAutoscalerOptions{
						MaxNodeProvisionTime: new(negativeDuration),
					}, ConsistOf(field.Invalid(field.NewPath("maxNodeProvisionTime"), negativeDuration, "can not be negative"))),
				)
			})
		})

		Context("DNS section", func() {
			var (
				dnsSecretName           string
				dnsWorkloadIdentityName string
				dnsSecretRef            autoscalingv1.CrossVersionObjectReference
				dnsWorkloadIdentityRef  autoscalingv1.CrossVersionObjectReference
			)

			BeforeEach(func() {
				dnsSecretName = "dns-secret"
				dnsWorkloadIdentityName = "dns-wi"
				dnsSecretRef = autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: dnsSecretName}
				dnsWorkloadIdentityRef = autoscalingv1.CrossVersionObjectReference{APIVersion: "security.gardener.cloud/v1alpha1", Kind: "WorkloadIdentity", Name: dnsWorkloadIdentityName}
			})

			It("should forbid specifying a provider without a domain", func() {
				shoot.Spec.DNS.Domain = nil

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("spec.dns.domain"),
					"Detail": Equal("domain must be set when primary provider type is not set to \"unmanaged\""),
				}))))
			})

			It("should allow specifying the 'unmanaged' provider without a domain", func() {
				shoot.Spec.DNS.Domain = nil
				shoot.Spec.DNS.Providers = []core.DNSProvider{
					{
						Type:    new(core.DNSUnmanaged),
						Primary: new(true),
					},
				}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should forbid specifying invalid domain", func() {
				shoot.Spec.DNS.Providers = nil
				shoot.Spec.DNS.Domain = new("foo/bar.baz")

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.dns.domain"),
					"Detail": ContainSubstring("a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters"),
				}))))
			})

			It("should forbid specifying a credentialsRef when provider equals 'unmanaged'", func() {
				shoot.Spec.DNS.Providers = []core.DNSProvider{
					{
						Type:           new(core.DNSUnmanaged),
						CredentialsRef: &dnsSecretRef,
						SecretName:     &dnsSecretName,
					},
				}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.dns.providers[0].credentialsRef"),
					"Detail": Equal("credentialsRef must not be set when type is \"unmanaged\""),
				}))))
			})

			It("should require a provider if a secret name is given", func() {
				shoot.Spec.DNS.Providers = []core.DNSProvider{
					{
						CredentialsRef: &dnsSecretRef,
						SecretName:     &dnsSecretName,
					},
				}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("spec.dns.providers[0].type"),
					"Detail": Equal("type must be set when credentialsRef is set"),
				}))))
			})

			It("should allow assigning the dns domain (dns nil)", func() {
				oldShoot := prepareShootForUpdate(shoot)
				oldShoot.Spec.DNS = nil
				newShoot := prepareShootForUpdate(oldShoot)
				newShoot.Spec.DNS = &core.DNS{
					Domain: new("some-domain.com"),
				}

				errorList := ValidateShootUpdate(newShoot, oldShoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should allow assigning the dns domain (dns non-nil)", func() {
				oldShoot := prepareShootForUpdate(shoot)
				oldShoot.Spec.DNS = &core.DNS{}
				newShoot := prepareShootForUpdate(oldShoot)
				newShoot.Spec.DNS.Domain = new("some-domain.com")

				errorList := ValidateShootUpdate(newShoot, oldShoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should forbid removing the dns section", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.DNS = nil

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.dns"),
					"Detail": Equal("field is immutable"),
				}))))
			})

			It("should forbid updating the dns domain", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.DNS.Domain = new("another-domain.com")

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.dns.domain"),
					"Detail": Equal("field is immutable"),
				}))))
			})

			Context("changing the domain", func() {
				var newShoot *core.Shoot

				BeforeEach(func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.MutableShootDomains, true))

					shoot.Status.LastOperation = &core.LastOperation{Type: core.LastOperationTypeReconcile, State: core.LastOperationStateSucceeded}
					shoot.Spec.Addons = nil

					newShoot = prepareShootForUpdate(shoot)
					newShoot.Spec.DNS.Domain = new("another-domain.com")
				})

				It("should forbid updating the dns domain without an operation annotation", func() {
					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeForbidden),
						"Field": Equal("spec.dns.domain"),
					}))))
				})

				DescribeTable("should allow updating the dns domain together with the start of a CA rotation",
					func(operation string) {
						metav1.SetMetaDataAnnotation(&newShoot.ObjectMeta, "gardener.cloud/operation", operation)

						Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
					},

					Entry("rotate-ca-start", "rotate-ca-start"),
					Entry("rotate-ca-start-without-workers-rollout", "rotate-ca-start-without-workers-rollout"),
					Entry("rotate-credentials-start", "rotate-credentials-start"),
					Entry("rotate-credentials-start-without-workers-rollout", "rotate-credentials-start-without-workers-rollout"),
				)

				It("should forbid updating the dns domain with an unrelated operation annotation", func() {
					metav1.SetMetaDataAnnotation(&newShoot.ObjectMeta, "gardener.cloud/operation", "reconcile")

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeForbidden),
						"Field": Equal("spec.dns.domain"),
					}))))
				})

				It("should forbid unsetting the dns domain", func() {
					metav1.SetMetaDataAnnotation(&newShoot.ObjectMeta, "gardener.cloud/operation", "rotate-ca-start")
					newShoot.Spec.DNS.Domain = nil

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.dns.domain"),
						"Detail": Equal("the domain cannot be unset"),
					}))))
				})

				It("should forbid updating the dns domain of a self-hosted shoot", func() {
					metav1.SetMetaDataAnnotation(&newShoot.ObjectMeta, "gardener.cloud/operation", "rotate-ca-start")
					newShoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.dns.domain"),
						"Detail": Equal("changing the domain is not supported for self-hosted shoots"),
					}))))
				})

				It("should forbid updating the dns providers while the domain is changed", func() {
					metav1.SetMetaDataAnnotation(&newShoot.ObjectMeta, "gardener.cloud/operation", "rotate-ca-start")
					newShoot.Spec.DNS.Providers[0].Domains = &core.DNSIncludeExclude{Include: []string{"foo.example.com"}}

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.dns.providers"),
						"Detail": Equal("the DNS providers cannot be changed while the domain is changed"),
					}))))
				})

				It("should forbid updating the dns domain while a CA rotation is in progress", func() {
					metav1.SetMetaDataAnnotation(&newShoot.ObjectMeta, "gardener.cloud/operation", "rotate-ca-start")
					newShoot.Status.Credentials = &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{Phase: core.RotationPrepared},
						},
					}

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": Equal("cannot start CA rotation if .status.credentials.rotation.certificateAuthorities.phase is not 'Completed'"),
					}))))
				})
			})

			It("should forbid updating the dns providers", func() {
				oldShoot := shoot.DeepCopy()
				oldShoot.Spec.DNS.Providers[0].Type = new("some-dns-provider")

				newShoot := prepareShootForUpdate(oldShoot)
				newShoot.Spec.SeedName = new("seed")
				newShoot.Spec.DNS.Providers = nil

				errorList := ValidateShootUpdate(newShoot, oldShoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.dns.providers"),
					"Detail": Equal("removing a primary provider is not allowed"),
				}))))
			})

			It("should forbid to unset the primary DNS provider type", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.SeedName = new("seed")
				newShoot.Spec.DNS.Providers[0].Type = nil

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.dns.providers"),
					"Detail": Equal("removing the primary provider type is not allowed"),
				}))))
			})

			It("should forbid to remove the primary DNS provider", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.SeedName = new("seed")
				newShoot.Spec.DNS.Providers[0].Primary = new(false)

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.dns.providers"),
					"Detail": Equal("removing a primary provider is not allowed"),
				}))))
			})

			It("should forbid adding another primary provider", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.SeedName = new("seed")
				newShoot.Spec.DNS.Providers = append(newShoot.Spec.DNS.Providers, core.DNSProvider{
					Primary: new(true),
				})

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.dns.providers[1].primary"),
					"Detail": Equal("multiple primary DNS providers are not supported"),
				}))))
			})

			It("should forbid having a provider with invalid secretName", func() {
				invalidSecretName := "foo/bar"

				shoot.Spec.DNS.Providers = []core.DNSProvider{
					{
						SecretName:     &dnsSecretName,
						CredentialsRef: &dnsSecretRef,
						Type:           &dnsProviderType,
					},
					{
						SecretName:     &invalidSecretName,
						CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: invalidSecretName},
						Type:           &dnsProviderType,
					},
				}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.dns.providers[1].credentialsRef.name"),
						"Detail": ContainSubstring("a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters"),
					})),
				))
			})

			It("should forbid having the same provider multiple times", func() {
				shoot.Spec.DNS.Providers = []core.DNSProvider{
					{
						SecretName:     &dnsSecretName,
						CredentialsRef: &dnsSecretRef,
						Type:           &dnsProviderType,
					},
					{
						SecretName:     &dnsSecretName,
						CredentialsRef: &dnsSecretRef,
						Type:           &dnsProviderType,
					},
				}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.dns.providers[1]"),
					"Detail": Equal("combination of .credentialsRef and .type must be unique across dns providers"),
				}))))
			})

			It("should allow updating the dns secret name", func() {
				newShoot := prepareShootForUpdate(shoot)
				newSecretName := "my-dns-secret"
				newShoot.Spec.DNS.Providers[0].SecretName = &newSecretName
				newShoot.Spec.DNS.Providers[0].CredentialsRef = &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: newSecretName}

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should forbid having more than one primary provider", func() {
				shoot.Spec.DNS.Providers = append(shoot.Spec.DNS.Providers, core.DNSProvider{
					Primary: new(true),
				})

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.dns.providers[1].primary"),
					"Detail": Equal("multiple primary DNS providers are not supported"),
				}))))
			})

			It("should allow WorkloadIdentity credentials", func() {
				shoot.Spec.DNS.Providers[0].CredentialsRef = &dnsWorkloadIdentityRef

				Expect(ValidateShoot(shoot)).To(BeEmpty())
			})

			It("should forbid functionless non-primary DNS providers", func() {
				shoot.Spec.DNS.Providers = []core.DNSProvider{
					{
						Type: &providerType,
					},
					{
						Type:           &providerType,
						SecretName:     &dnsSecretName,
						CredentialsRef: &dnsSecretRef,
					},
					{
						SecretName:     &dnsSecretName,
						CredentialsRef: &dnsSecretRef,
					},
				}

				Expect(ValidateShoot(shoot)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeRequired),
						"Field":  Equal("spec.dns.providers[0].credentialsRef"),
						"Detail": Equal("non-primary DNS providers must specify `credentialsRef`"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeRequired),
						"Field":  Equal("spec.dns.providers[2].type"),
						"Detail": Equal("type must be set when credentialsRef is set"),
					})),
				))
			})

			Context("#validateDNSCredentialsRef", func() {
				It("should forbid to unset credentialsRef when secretName is set for Kubernetes version < 1.35", func() {
					shoot.Spec.Kubernetes.Version = "1.34.0"
					shoot.Spec.DNS.Providers[0].CredentialsRef = nil
					shoot.Spec.DNS.Providers[0].SecretName = &dnsSecretName

					Expect(ValidateShoot(shoot)).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.dns.providers[0].secretName"),
						"Detail": ContainSubstring("must not be set when `credentialsRef` is not set"),
					}))))
				})

				It("should allow both credentialsRef and secretName to be unset", func() {
					shoot.Spec.DNS.Providers[0].CredentialsRef = nil
					shoot.Spec.DNS.Providers[0].SecretName = nil

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				DescribeTable("forbid invalid credentialsRef fields", func(ref autoscalingv1.CrossVersionObjectReference, matcher gomegatypes.GomegaMatcher) {
					shoot.Spec.DNS.Providers[0].CredentialsRef = &ref
					if ref.APIVersion == "v1 " && ref.Kind == "Secret" {
						shoot.Spec.DNS.Providers[0].SecretName = &ref.Name
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},
					Entry("empty APIVersion",
						autoscalingv1.CrossVersionObjectReference{APIVersion: "", Kind: "Secret", Name: dnsSecretName},
						ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeRequired),
							"Field":  Equal("spec.dns.providers[0].credentialsRef.apiVersion"),
							"Detail": Equal("must provide an apiVersion"),
						}))),
					),
					Entry("empty Kind",
						autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "", Name: dnsSecretName},
						ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeRequired),
							"Field":  Equal("spec.dns.providers[0].credentialsRef.kind"),
							"Detail": Equal("must provide a kind"),
						}))),
					),
					Entry("empty Name",
						autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: ""},
						ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeRequired),
							"Field":  Equal("spec.dns.providers[0].credentialsRef.name"),
							"Detail": Equal("must provide a name"),
						}))),
					),
					Entry("invalid Name",
						autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo/bar"},
						ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.dns.providers[0].credentialsRef.name"),
							"Detail": ContainSubstring("a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters"),
						}))),
					),
					Entry("unsupported APIVersion and Kind",
						autoscalingv1.CrossVersionObjectReference{APIVersion: "foo/v1", Kind: "Bar", Name: dnsSecretName},
						ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeNotSupported),
							"Field":  Equal("spec.dns.providers[0].credentialsRef"),
							"Detail": Equal(`supported values: "security.gardener.cloud/v1alpha1.WorkloadIdentity", "v1.Secret"`),
						}))),
					),
					Entry("InternalSecret",
						autoscalingv1.CrossVersionObjectReference{APIVersion: "core.gardener.cloud/v1beta1", Kind: "InternalSecret", Name: dnsSecretName},
						ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeNotSupported),
							"Field":  Equal("spec.dns.providers[0].credentialsRef"),
							"Detail": Equal(`supported values: "security.gardener.cloud/v1alpha1.WorkloadIdentity", "v1.Secret"`),
						}))),
					),
				)

				It("should forbid credentialsRef and secretName to refer different secret", func() {
					shoot.Spec.DNS.Providers[0].CredentialsRef = &dnsSecretRef
					shoot.Spec.DNS.Providers[0].SecretName = new("other")

					Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.dns.providers[0].secretName"),
						"Detail": ContainSubstring("must refer to the same secret as `credentialsRef`"),
					}))))
				})

				It("should forbid secretName to be set when credentialsRef refer to resource othan than secret", func() {
					shoot.Spec.DNS.Providers[0].CredentialsRef = &dnsWorkloadIdentityRef
					shoot.Spec.DNS.Providers[0].SecretName = &dnsSecretName

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.dns.providers[0].secretName"),
						"Detail": ContainSubstring("must not be set when `credentialsRef` does not refer to secret resource"),
					}))))
				})

				It("should allow secretName to be unset for Kubernetes >= 1.35", func() {
					shoot.Spec.Kubernetes.Version = "1.35.0"
					shoot.Spec.DNS.Providers[0].SecretName = nil
					shoot.Spec.DNS.Providers[0].CredentialsRef = &dnsSecretRef

					Expect(ValidateShoot(shoot)).ToNot(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.dns.providers[0].secretName"),
						"Detail": Equal("for Kubernetes versions >= 1.35, secretName field is no longer supported; the 'secretName' field must be removed with the same request upgrading the kubernetes version"),
					}))))
				})
			})

			DescribeTable("secretName validation for Kubernetes >= 1.35",
				func(kubernetesVersion string, expectForbidden bool) {
					shoot.Spec.Kubernetes.Version = kubernetesVersion
					shoot.Spec.DNS.Providers[0].SecretName = &dnsSecretName
					shoot.Spec.DNS.Providers[0].CredentialsRef = &dnsSecretRef

					matcher := ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.dns.providers[0].secretName"),
						"Detail": Equal("for Kubernetes versions >= 1.35, secretName field is no longer supported; the 'secretName' field must be removed with the same request upgrading the kubernetes version"),
					})))

					if !expectForbidden {
						matcher = Not(matcher)
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},
				Entry("should allow secretName for Kubernetes < 1.35", "1.34.0", false),
				Entry("should forbid secretName for Kubernetes = 1.35", "1.35.0", true),
				Entry("should forbid secretName for Kubernetes > 1.35", "1.36.0", true),
			)
		})

		Context("ETCD validation", func() {
			Context("Autoscaling validation", func() {
				It("should succeed defining minAllowed values", func() {
					shoot.Spec.Kubernetes.ETCD = &core.ETCD{
						Main: &core.ETCDConfig{
							Autoscaling: &core.ControlPlaneAutoscaling{
								MinAllowed: corev1.ResourceList{
									"memory": resource.MustParse("300M"),
								},
							},
						},
						Events: &core.ETCDConfig{
							Autoscaling: &core.ControlPlaneAutoscaling{
								MinAllowed: corev1.ResourceList{
									"memory": resource.MustParse("60M"),
								},
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should not allow minAllowed values below minimum", func() {
					shoot.Spec.Kubernetes.ETCD = &core.ETCD{
						Main: &core.ETCDConfig{
							Autoscaling: &core.ControlPlaneAutoscaling{
								MinAllowed: corev1.ResourceList{
									"memory": resource.MustParse("299M"),
								},
							},
						},
						Events: &core.ETCDConfig{
							Autoscaling: &core.ControlPlaneAutoscaling{
								MinAllowed: corev1.ResourceList{
									"memory": resource.MustParse("59M"),
								},
							},
						},
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":     Equal(field.ErrorTypeInvalid),
							"Field":    Equal("spec.kubernetes.etcd.main.autoscaling.minAllowed.memory"),
							"BadValue": Equal(resource.MustParse("299M")),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":     Equal(field.ErrorTypeInvalid),
							"Field":    Equal("spec.kubernetes.etcd.events.autoscaling.minAllowed.memory"),
							"BadValue": Equal(resource.MustParse("59M")),
						})),
					))
				})
			})
		})

		Context("KubeAPIServer validation", func() {
			DescribeTable("EnableAnonymousAuthentication validation",
				func(k8sVersion string, enableAnonymousAuth *bool, expectError bool) {
					shoot.Spec.Kubernetes.Version = k8sVersion
					shoot.Spec.Kubernetes.KubeAPIServer.EnableAnonymousAuthentication = enableAnonymousAuth
					shoot.Spec.CloudProfileName = nil
					shoot.Spec.CloudProfile = &core.CloudProfileReference{
						Kind: "CloudProfile",
						Name: "test-profile",
					}
					shoot.Spec.SecretBindingName = nil
					shoot.Spec.CredentialsBindingName = new("my-secret")

					errorList := ValidateShoot(shoot)

					expect := Expect(errorList).NotTo
					if expectError {
						expect = Expect(errorList).To
					}

					expect(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.kubernetes.kubeAPIServer.enableAnonymousAuthentication"),
						"Detail": Equal("for Kubernetes versions >= 1.35, enableAnonymousAuthentication field is no longer supported"),
					}))))
				},
				Entry("should allow setting enableAnonymousAuthentication for Kubernetes version < 1.35", "1.34.0", new(true), false),
				Entry("should forbid setting enableAnonymousAuthentication to true for Kubernetes version >= 1.35", "1.35.0", new(true), true),
				Entry("should forbid setting enableAnonymousAuthentication to false for Kubernetes version >= 1.35", "1.35.0", new(false), true),
				Entry("should allow not setting enableAnonymousAuthentication for Kubernetes version >= 1.35", "1.35.0", nil, false),
			)

			Context("AdmissionPlugins validation", func() {
				It("should allow not specifying admission plugins", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.AdmissionPlugins = nil

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(BeEmpty())
				})

				It("should forbid specifying admission plugins without a name", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.AdmissionPlugins = []core.AdmissionPlugin{
						{
							Name: "",
						},
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(HaveLen(1))
					Expect(*errorList[0]).To(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("spec.kubernetes.kubeAPIServer.admissionPlugins[0].name"),
					}))
				})

				It("should forbid disabling the required plugins", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.AdmissionPlugins = []core.AdmissionPlugin{
						{
							Name:     "MutatingAdmissionWebhook",
							Disabled: new(true),
						},
						{
							Name:     "NamespaceLifecycle",
							Disabled: new(false),
						},
						{
							Name:     "NodeRestriction",
							Disabled: new(true),
						},
					}
					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.kubernetes.kubeAPIServer.admissionPlugins[0]"),
						"Detail": Equal(fmt.Sprintf("admission plugin %q cannot be disabled", shoot.Spec.Kubernetes.KubeAPIServer.AdmissionPlugins[0].Name)),
					})), PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.kubernetes.kubeAPIServer.admissionPlugins[2]"),
						"Detail": Equal(fmt.Sprintf("admission plugin %q cannot be disabled", shoot.Spec.Kubernetes.KubeAPIServer.AdmissionPlugins[2].Name)),
					}))))
				})
			})

			Context("EncryptionConfig validation", func() {
				It("should allow specifying valid resources", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"configmaps", "nonexistingresource", "postgres.fancyoperator.io"},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should deny using capital letters for resources", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"ConfigMaps", "deployments.Apps"},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[0]"),
							"Detail": Equal("resource must be lower case"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[1]"),
							"Detail": Equal("resource must be lower case"),
						})),
					))
				})

				It("should deny using non-encryptable resources", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"apiserveripinfo", "serviceipallocations", "servicenodeportallocations"},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[0]"),
							"Detail": Equal("resources which do not have REST API/s cannot be encrypted"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[1]"),
							"Detail": Equal("resources which do not have REST API/s cannot be encrypted"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[2]"),
							"Detail": Equal("resources which do not have REST API/s cannot be encrypted"),
						})),
					))
				})

				It("should deny using specific groups", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"foo.extensions", "events.events.k8s.io"},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[0]"),
							"Detail": Equal("'extensions' group has been removed and cannot be used for encryption"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[1]"),
							"Detail": Equal("'*.events.k8s.io' objects are stored using the 'events' API group in etcd. Use 'events' instead"),
						})),
					))
				})

				It("should deny specifying duplicated resources", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"configmaps", "configmaps", "services", "services"},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeDuplicate),
							"Field": Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[1]"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeDuplicate),
							"Field": Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[3]"),
						})),
					))
				})

				It("should deny resources with '.' suffix", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"configmaps.", "deployment.apps.", "services"},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[0]"),
							"Detail": Equal("resource should not end with '.'"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[1]"),
							"Detail": Equal("resource should not end with '.'"),
						})),
					))
				})

				It("should deny specifying 'secrets' resource in resources", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"configmaps", "secrets"},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[1]"),
							"Detail": Equal("\"secrets\" are always encrypted"),
						})),
					))
				})

				It("should deny specifying wildcard resources", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"*.apps", "*.*", "pods.*", "foo.*.bar"},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[0]"),
							"Detail": Equal("wildcards are not supported"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[1]"),
							"Detail": Equal("wildcards are not supported"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[2]"),
							"Detail": Equal("wildcards are not supported"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources[3]"),
							"Detail": Equal("wildcards are not supported"),
						})),
					))
				})

				DescribeTable("allowed encryption provider types",
					func(providerType core.EncryptionProviderType) {
						shoot.Spec.Maintenance.AutoRotation = &core.MaintenanceAutoRotation{
							Credentials: &core.MaintenanceCredentialsAutoRotation{
								ETCDEncryptionKey: &core.MaintenanceRotationConfig{
									RotationPeriod: &metav1.Duration{Duration: 30 * 24 * time.Hour},
								},
							},
						}

						shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
							Provider: core.EncryptionProvider{
								Type: new(providerType),
							},
						}

						Expect(ValidateShoot(shoot)).To(BeEmpty())
					},

					Entry("aescbc", core.EncryptionProviderTypeAESCBC),
					Entry("aesgcm", core.EncryptionProviderTypeAESGCM),
					Entry("secretbox", core.EncryptionProviderTypeSecretbox),
				)

				It("should deny specifying unavailable provider type", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Provider: core.EncryptionProvider{
							Type: new(core.EncryptionProviderType("fake")),
						},
					}

					Expect(ValidateShoot(shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeNotSupported),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.provider.type"),
							"Detail": Equal("supported values: \"aescbc\", \"aesgcm\", \"secretbox\""),
						})),
					))
				})

				DescribeTable("aesgcm encryption provider type",
					func(rotationConfig *core.MaintenanceRotationConfig, providerType *core.EncryptionProviderType, matcher gomegatypes.GomegaMatcher) {
						shoot.Spec.Maintenance.AutoRotation = &core.MaintenanceAutoRotation{
							Credentials: &core.MaintenanceCredentialsAutoRotation{
								ETCDEncryptionKey: rotationConfig,
							},
						}

						shoot.Spec.Kubernetes.KubeAPIServer = &core.KubeAPIServerConfig{
							EncryptionConfig: &core.EncryptionConfig{
								Provider: core.EncryptionProvider{
									Type: providerType,
								},
							},
						}

						Expect(ValidateShoot(shoot)).To(matcher)
					},

					Entry("should fail when encryption provider type is aesgcm and auto rotation is not enabled",
						nil, new(core.EncryptionProviderTypeAESGCM),
						ContainElements(
							PointTo(MatchFields(IgnoreExtras, Fields{
								"Type":   Equal(field.ErrorTypeForbidden),
								"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.provider.type"),
								"Detail": ContainSubstring("etcdEncryptionKey auto rotation must be enabled when encryption at rest provider is AES-GCM"),
							})))),
					Entry("should pass when encryption provider type is aesgcm and auto rotation is enabled",
						&core.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 30 * 24 * time.Hour},
						}, new(core.EncryptionProviderTypeAESGCM), BeEmpty()),
					Entry("should fail when encryption provider type is aesgcm and auto rotation is enabled with rotation period beyond 90 days",
						&core.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 91 * 24 * time.Hour},
						}, new(core.EncryptionProviderTypeAESGCM),
						ContainElements(
							PointTo(MatchFields(IgnoreExtras, Fields{
								"Type":   Equal(field.ErrorTypeInvalid),
								"Field":  Equal("spec.maintenance.autoRotation.credentials.etcdEncryptionKey.rotationPeriod"),
								"Detail": ContainSubstring("value must be either 0 to disable rotation or between 30m and 90d"),
							})))),
					Entry("should pass when encryption provider type is not aesgcm and auto rotation is not enabled",
						nil, new(core.EncryptionProviderTypeSecretbox), BeEmpty()),
					Entry("should pass when encryption provider type is not aesgcm and auto rotation is enabled",
						&core.MaintenanceRotationConfig{
							RotationPeriod: &metav1.Duration{Duration: 30 * 24 * time.Hour},
						}, new(core.EncryptionProviderTypeSecretbox), BeEmpty()),
					Entry("should pass when encryption provider type is not set and auto rotation is not enabled",
						nil, nil, BeEmpty()),
				)

				It("should deny changing items when resources in the spec and status are not equal", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"configmaps", "deployments.apps"},
					}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Resources = []string{"configmaps", "new.fancyresource.io"}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources"),
							"Detail": Equal("resources cannot be changed because a previous encryption configuration change is currently being rolled out"),
						})),
					))
				})

				It("should deny changing resources when provider types in the spec and status are not equal", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"configmaps", "deployments.apps"},
						Provider: core.EncryptionProvider{
							Type: new(core.EncryptionProviderTypeAESCBC),
						},
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = []string{"deployments.apps", "configmaps"}
					shoot.Status.Credentials.EncryptionAtRest.Provider.Type = core.EncryptionProviderTypeSecretbox

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Resources = []string{"configmaps", "new.fancyresource.io"}
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Provider.Type = new(core.EncryptionProviderTypeAESCBC)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources"),
							"Detail": Equal("resources cannot be changed because a previous encryption configuration change is currently being rolled out"),
						})),
					))
				})

				It("should allow changing items when resources in the spec and status are equal", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: []string{"configmaps", "deployments.apps"},
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = []string{"deployments.apps", "configmaps"}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Resources = []string{"configmaps", "new.fancyresource.io"}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
				})

				It("should deny changing items when shoot is in hibernation", func() {
					resources := []string{"configmaps", "deployments.apps"}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: resources,
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = resources
					shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Resources = []string{"configmaps", "new.fancyresource.io"}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources"),
							"Detail": Equal("resources cannot be changed when shoot is in hibernation"),
						})),
					))
				})

				It("should allow changing items when shoot is waking up", func() {
					resources := []string{"configmaps", "deployments.apps"}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: resources,
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = resources
					shoot.Status.IsHibernated = true

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Hibernation = &core.Hibernation{Enabled: new(false)}
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Resources = []string{"configmaps", "new.fancyresource.io"}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
				})

				It("should deny changing items during ETCD Encryption Key rotation", func() {
					resources := []string{"configmaps", "deployments.apps"}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: resources,
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = resources

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Resources = []string{"configmaps", "new.fancyresource.io"}
					newShoot.Status.Credentials.Rotation = &core.ShootCredentialsRotation{
						ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
							Phase: core.RotationPreparing,
						},
					}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.resources"),
							"Detail": Equal("resources cannot be changed when .status.credentials.rotation.etcdEncryptionKey.phase is not \"Completed\""),
						})),
					))
				})

				It("should allow changing items if ETCD Encryption Key rotation is in phase Completed or was never rotated", func() {
					resources := []string{"configmaps", "deployments.apps"}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: resources,
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = resources

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Resources = []string{"deployments.apps", "newresource.fancyresource.io"}
					newShoot.Status.Credentials.Rotation = nil

					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())

					newShoot.Status.Credentials.Rotation = &core.ShootCredentialsRotation{
						ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
							Phase: core.RotationCompleted,
						},
					}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
				})

				It("should deny removing autoRotation configuration when provider type is aesgcm", func() {
					shoot.Spec.Maintenance.AutoRotation = &core.MaintenanceAutoRotation{
						Credentials: &core.MaintenanceCredentialsAutoRotation{
							ETCDEncryptionKey: &core.MaintenanceRotationConfig{
								RotationPeriod: &metav1.Duration{Duration: 30 * 24 * time.Hour},
							},
						},
					}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Provider: core.EncryptionProvider{
							Type: new(core.EncryptionProviderTypeAESGCM),
						},
					}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Maintenance.AutoRotation = nil

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.provider.type"),
						"Detail": ContainSubstring("etcdEncryptionKey auto rotation must be enabled when encryption at rest provider is AES-GCM"),
					}))
				})

				It("should allow changing provider type", func() {
					resources := []string{"configmaps", "deployments.apps"}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: resources,
						Provider: core.EncryptionProvider{
							Type: new(core.EncryptionProviderTypeAESCBC),
						},
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = resources
					shoot.Status.Credentials.EncryptionAtRest.Provider.Type = core.EncryptionProviderTypeAESCBC
					shoot.Status.LastOperation = &core.LastOperation{Type: core.LastOperationTypeReconcile}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Provider.Type = new(core.EncryptionProviderTypeSecretbox)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
				})

				It("should deny changing provider type when shoot is not ready for reconciliation", func() {
					resources := []string{"configmaps", "deployments.apps"}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: resources,
						Provider: core.EncryptionProvider{
							Type: new(core.EncryptionProviderTypeAESCBC),
						},
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = resources
					shoot.Status.Credentials.EncryptionAtRest.Provider.Type = core.EncryptionProviderTypeAESCBC
					shoot.Status.LastOperation = &core.LastOperation{Type: core.LastOperationTypeCreate, State: core.LastOperationStateProcessing}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Provider.Type = new(core.EncryptionProviderTypeSecretbox)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.provider.type"),
							"Detail": Equal("provider type cannot be changed if resource was not yet created successfully or is not ready for reconciliation"),
						})),
					))
				})

				It("should deny changing provider type during ETCD encryption key rotation", func() {
					resources := []string{"configmaps", "deployments.apps"}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: resources,
						Provider: core.EncryptionProvider{
							Type: new(core.EncryptionProviderTypeAESCBC),
						},
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = resources
					shoot.Status.Credentials.EncryptionAtRest.Provider.Type = core.EncryptionProviderTypeAESCBC
					shoot.Status.LastOperation = &core.LastOperation{Type: core.LastOperationTypeReconcile}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Provider.Type = new(core.EncryptionProviderTypeSecretbox)
					newShoot.Status.Credentials.Rotation = &core.ShootCredentialsRotation{
						ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
							Phase: core.RotationPreparing,
						},
					}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.provider.type"),
							"Detail": Equal(`provider type cannot be changed when .status.credentials.rotation.etcdEncryptionKey.phase is not "Completed"`),
						})),
					))
				})

				It("should deny changing provider type when a previous encryption configuration change is being rolled out", func() {
					resources := []string{"configmaps", "deployments.apps"}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: resources,
						Provider: core.EncryptionProvider{
							Type: new(core.EncryptionProviderTypeAESCBC),
						},
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = resources
					shoot.Status.Credentials.EncryptionAtRest.Provider.Type = core.EncryptionProviderTypeSecretbox
					shoot.Status.LastOperation = &core.LastOperation{Type: core.LastOperationTypeReconcile}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Provider.Type = new(core.EncryptionProviderTypeSecretbox)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.provider.type"),
							"Detail": Equal("provider type cannot be changed because a previous encryption configuration change is currently being rolled out"),
						})),
					))
				})

				It("should deny changing provider type when shoot is in hibernation", func() {
					resources := []string{"configmaps", "deployments.apps"}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: resources,
						Provider: core.EncryptionProvider{
							Type: new(core.EncryptionProviderTypeAESCBC),
						},
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = resources
					shoot.Status.Credentials.EncryptionAtRest.Provider.Type = core.EncryptionProviderTypeAESCBC
					shoot.Status.LastOperation = &core.LastOperation{Type: core.LastOperationTypeReconcile}
					shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Provider.Type = new(core.EncryptionProviderTypeSecretbox)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.provider.type"),
							"Detail": Equal("provider type cannot be changed when shoot is in hibernation"),
						})),
					))
				})

				It("should deny changing provider type and resources simultaneously", func() {
					resources := []string{"configmaps", "deployments.apps"}
					shoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig = &core.EncryptionConfig{
						Resources: resources,
						Provider: core.EncryptionProvider{
							Type: new(core.EncryptionProviderTypeAESCBC),
						},
					}
					shoot.Status.Credentials.EncryptionAtRest.Resources = resources
					shoot.Status.Credentials.EncryptionAtRest.Provider.Type = core.EncryptionProviderTypeAESCBC
					shoot.Status.LastOperation = &core.LastOperation{Type: core.LastOperationTypeReconcile}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Provider.Type = new(core.EncryptionProviderTypeSecretbox)
					newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Resources = []string{"configmaps", "new.fancyresource.io"}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeAPIServer.encryptionConfig.provider.type"),
							"Detail": Equal("provider type and resources cannot be changed simultaneously"),
						})),
					))
				})
			})

			Context("WatchCacheSizes validation", func() {
				var negativeSize int32 = -1

				DescribeTable("watch cache size validation",
					func(version string, sizes *core.WatchCacheSizes, matcher gomegatypes.GomegaMatcher) {
						Expect(ValidateWatchCacheSizes(sizes, version, nil)).To(matcher)
					},

					Entry("valid (unset)", "1.34.0", nil, BeEmpty()),
					Entry("valid (fields unset)", "1.34.0", &core.WatchCacheSizes{}, BeEmpty()),
					Entry("valid (default=0)", "1.34.0", &core.WatchCacheSizes{
						Default: new(int32(0)),
					}, BeEmpty()),
					Entry("valid (default>0)", "1.34.0", &core.WatchCacheSizes{
						Default: new(int32(42)),
					}, BeEmpty()),
					Entry("invalid (default<0)", "1.34.0", &core.WatchCacheSizes{
						Default: new(negativeSize),
					}, ConsistOf(
						field.Invalid(field.NewPath("default"), int64(negativeSize), apivalidation.IsNegativeErrorMsg).WithOrigin("minimum"),
					)),
					Entry("invalid (default for k8s >= 1.35)", "1.35.0", &core.WatchCacheSizes{
						Default: new(int32(50)),
					}, ConsistOf(
						field.Forbidden(field.NewPath("default"), `for Kubernetes versions >= 1.35, configuring the default watch cache size is no longer supported`),
					)),

					// APIGroup unset (core group)
					Entry("valid (core/secrets=0)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							Resource:  "secrets",
							CacheSize: 0,
						}},
					}, BeEmpty()),
					Entry("valid (API group empty)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							APIGroup:  new(""),
							Resource:  "secrets",
							CacheSize: 0,
						}},
					}, BeEmpty()),
					Entry("valid (core/secrets=>0)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							Resource:  "secrets",
							CacheSize: 42,
						}},
					}, BeEmpty()),
					Entry("invalid (core/secrets=<0)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							Resource:  "secrets",
							CacheSize: negativeSize,
						}},
					}, ConsistOf(
						field.Invalid(field.NewPath("resources[0].size"), int64(negativeSize), apivalidation.IsNegativeErrorMsg).WithOrigin("minimum"),
					)),
					Entry("invalid (core resource empty)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							Resource:  "",
							CacheSize: 42,
						}},
					}, ConsistOf(
						field.Required(field.NewPath("resources[0].resource"), "must not be empty"),
					)),
					Entry("invalid (core resource with casing)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							Resource:  "Secrets",
							CacheSize: 42,
						}},
					}, ConsistOf(
						field.Invalid(field.NewPath("resources[0].resource"), "Secrets", "must be lower case"),
					)),
					Entry("invalid (core resource with illegal character)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							Resource:  "secrets#",
							CacheSize: 42,
						}},
					}, ConsistOf(
						field.Invalid(field.NewPath("resources[0].resource"), "secrets#", `must not contain any of the following characters: ",. #"`),
					)),

					// APIGroup set
					Entry("valid (apps/deployments=0)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							APIGroup:  new("apps"),
							Resource:  "deployments",
							CacheSize: 0,
						}},
					}, BeEmpty()),
					Entry("valid (apps/deployments=>0)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							APIGroup:  new("apps"),
							Resource:  "deployments",
							CacheSize: 42,
						}},
					}, BeEmpty()),
					Entry("valid (coordination.k8s.io/leases=0)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							APIGroup:  new("coordination.k8s.io"),
							Resource:  "leases",
							CacheSize: 0,
						}},
					}, BeEmpty()),
					Entry("invalid (apps/deployments=<0)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							APIGroup:  new("apps"),
							Resource:  "deployments",
							CacheSize: negativeSize,
						}},
					}, ConsistOf(
						field.Invalid(field.NewPath("resources[0].size"), int64(negativeSize), apivalidation.IsNegativeErrorMsg).WithOrigin("minimum"),
					)),
					Entry("invalid (apps resource empty)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							APIGroup:  new("apps"),
							Resource:  "",
							CacheSize: 42,
						}},
					}, ConsistOf(
						field.Required(field.NewPath("resources[0].resource"), "must not be empty"),
					)),
					Entry("invalid (apps API group with casing)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							APIGroup:  new("Apps"),
							Resource:  "deployments",
							CacheSize: 42,
						}},
					}, ConsistOf(
						field.Invalid(field.NewPath("resources[0].apiGroup"), "Apps", "must be lower case"),
					)),
					Entry("invalid (apps API group with illegal character)", "1.34.0", &core.WatchCacheSizes{
						Resources: []core.ResourceWatchCacheSize{{
							APIGroup:  new("apps#"),
							Resource:  "deployments",
							CacheSize: 42,
						}},
					}, ConsistOf(
						field.Invalid(field.NewPath("resources[0].apiGroup"), "apps#", `must not contain any of the following characters: ", #"`),
					)),
				)
			})

			Context("APIServerLogging validation", func() {
				var negativeSize int32 = -1

				DescribeTable("APIServerLogging validation",
					func(loggingConfig *core.APIServerLogging, matcher gomegatypes.GomegaMatcher) {
						Expect(ValidateAPIServerLogging(loggingConfig, nil)).To(matcher)
					},

					Entry("valid (unset)", nil, BeEmpty()),
					Entry("valid (fields unset)", &core.APIServerLogging{}, BeEmpty()),
					Entry("valid (verbosity=0)", &core.APIServerLogging{
						Verbosity: new(int32(0)),
					}, BeEmpty()),
					Entry("valid (httpAccessVerbosity=0)", &core.APIServerLogging{
						HTTPAccessVerbosity: new(int32(0)),
					}, BeEmpty()),
					Entry("valid (verbosity>0)", &core.APIServerLogging{
						Verbosity: new(int32(3)),
					}, BeEmpty()),
					Entry("valid (httpAccessVerbosity>0)", &core.APIServerLogging{
						HTTPAccessVerbosity: new(int32(3)),
					}, BeEmpty()),
					Entry("invalid (verbosity<0)", &core.APIServerLogging{
						Verbosity: new(negativeSize),
					}, ConsistOf(
						field.Invalid(field.NewPath("verbosity"), int64(negativeSize), apivalidation.IsNegativeErrorMsg).WithOrigin("minimum"),
					)),
					Entry("invalid (httpAccessVerbosity<0)", &core.APIServerLogging{
						HTTPAccessVerbosity: new(negativeSize),
					}, ConsistOf(
						field.Invalid(field.NewPath("httpAccessVerbosity"), int64(negativeSize), apivalidation.IsNegativeErrorMsg).WithOrigin("minimum"),
					)),
				)
			})

			Context("Requests validation", func() {
				It("should not allow too high values for max inflight requests fields", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.Requests = &core.APIServerRequests{
						MaxNonMutatingInflight: new(int32(123123123)),
						MaxMutatingInflight:    new(int32(412412412)),
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubeAPIServer.requests.maxNonMutatingInflight"),
					})), PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubeAPIServer.requests.maxMutatingInflight"),
					}))))
				})

				It("should not allow negative values for max inflight requests fields", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.Requests = &core.APIServerRequests{
						MaxNonMutatingInflight: new(int32(-1)),
						MaxMutatingInflight:    new(int32(-1)),
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubeAPIServer.requests.maxNonMutatingInflight"),
					})), PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubeAPIServer.requests.maxMutatingInflight"),
					}))))
				})
			})

			Context("ServiceAccountConfig validation", func() {
				It("should not allow to specify a negative max token duration", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						MaxTokenExpiration: &metav1.Duration{Duration: -1},
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubeAPIServer.serviceAccountConfig.maxTokenExpiration"),
					}))))
				})

				It("should forbid too low values for the max token duration", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						MaxTokenExpiration: &metav1.Duration{Duration: time.Hour},
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeForbidden),
						"Field": Equal("spec.kubernetes.kubeAPIServer.serviceAccountConfig.maxTokenExpiration"),
					}))))
				})

				It("should forbid too high values for the max token duration", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						MaxTokenExpiration: &metav1.Duration{Duration: 3000 * time.Hour},
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeForbidden),
						"Field": Equal("spec.kubernetes.kubeAPIServer.serviceAccountConfig.maxTokenExpiration"),
					}))))
				})

				It("should not allow to specify duplicates in accepted issuers", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						AcceptedIssuers: []string{
							"https://issuer.example/auth",
							"https://issuer.example/auth",
						},
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeDuplicate),
						"Field": Equal("spec.kubernetes.kubeAPIServer.serviceAccountConfig.acceptedIssuers[1]"),
					}))))
				})

				It("should not allow to duplicate the issuer in accepted issuers", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						Issuer:          new("https://issuer.example/auth"),
						AcceptedIssuers: []string{"https://issuer.example/auth"},
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeAPIServer.serviceAccountConfig.acceptedIssuers[0]"),
						"Detail": ContainSubstring("acceptedIssuers cannot contains the issuer field value: https://issuer.example/auth"),
					}))))
				})

				It("should reject invalid issuer URL", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						Issuer: new("http://issuer.invalid"),
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubeAPIServer.serviceAccountConfig.issuer"),
					}))))
				})

				DescribeTable("should reject invalid accepted issuer URLs",
					func(bad string) {
						shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
							AcceptedIssuers: []string{bad},
						}

						errorList := ValidateShoot(shoot)

						Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("spec.kubernetes.kubeAPIServer.serviceAccountConfig.acceptedIssuers[0]"),
						}))))
					},
					Entry("plain string", "foo"),
					Entry("non-https scheme", "http://issuer.com"),
					Entry("contains fragment", "https://issuer.com#fragment"),
					Entry("contains userinfo", "https://user:pass@issuer.com"),
					Entry("contains query", "https://issuer.com?x=1"),
				)

				It("should allow invalid accepted issuer URLs on shoot update if they are unchanged", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						AcceptedIssuers: []string{"http://issuer.com"},
					}
					newShoot := prepareShootForUpdate(shoot)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
				})

				It("should not allow invalid accepted issuer URLs on shoot update if they are changed", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						AcceptedIssuers: []string{"http://issuer.com"},
					}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						AcceptedIssuers: []string{"https://issuer.com#fragment"},
					}

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeAPIServer.serviceAccountConfig.acceptedIssuers[0]"),
						"Detail": Equal("must not contain a fragment"),
					}))))
				})

				It("should allow invalid accepted issuer URLs to be updated with valid ones on shoot update", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						AcceptedIssuers: []string{"http://issuer.com"},
					}

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
						AcceptedIssuers: []string{"https://issuer.com"},
					}

					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
				})
			})

			Context("Autoscaling validation", func() {
				It("should succeed defining minAllowed values", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.Autoscaling = &core.ControlPlaneAutoscaling{
						MinAllowed: corev1.ResourceList{
							"cpu":    resource.MustParse("20m"),
							"memory": resource.MustParse("200M"),
						},
					}

					Expect(ValidateShoot(shoot)).To(BeEmpty())
				})

				It("should not allow minAllowed values below minimum", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.Autoscaling = &core.ControlPlaneAutoscaling{
						MinAllowed: corev1.ResourceList{
							"cpu": resource.MustParse("19m"),
						},
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":     Equal(field.ErrorTypeInvalid),
						"Field":    Equal("spec.kubernetes.kubeAPIServer.autoscaling.minAllowed.cpu"),
						"BadValue": Equal(resource.MustParse("19m")),
					}))))
				})
			})

			Context("Audience validation", func() {
				It("should allow specifying individual audiences", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.APIAudiences = []string{"foo", "bar"}

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(BeEmpty())
				})

				It("should not allow specifying audiences with the delimiter included", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.APIAudiences = []string{"foo,baz", "bar"}

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeAPIServer.apiAudiences[0]"),
						"Detail": Equal("audience must not contain commas"),
					}))))
				})

				It("should not contain duplicates", func() {
					shoot.Spec.Kubernetes.KubeAPIServer.APIAudiences = []string{"foo", "bar", "foo"}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":     Equal(field.ErrorTypeDuplicate),
						"Field":    Equal("spec.kubernetes.kubeAPIServer.apiAudiences[2]"),
						"BadValue": Equal("foo"),
					}))))
				})
			})

			It("should not allow to specify a negative event ttl duration", func() {
				shoot.Spec.Kubernetes.KubeAPIServer.EventTTL = &metav1.Duration{Duration: -1}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.kubernetes.kubeAPIServer.eventTTL"),
					"Detail": Equal("can not be negative"),
				}))))
			})

			It("should not allow to specify an event ttl duration longer than 24h", func() {
				shoot.Spec.Kubernetes.KubeAPIServer.EventTTL = &metav1.Duration{Duration: time.Hour * 24 * 2}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.kubernetes.kubeAPIServer.eventTTL"),
					"Detail": Equal("can not be longer than 24h"),
				}))))
			})

			DescribeTable("should not allow unsupported or invalid TLS min versions",
				func(version string) {
					shoot.Spec.Kubernetes.KubeAPIServer.TLSMinVersion = &version

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeNotSupported),
						"Field": Equal("spec.kubernetes.kubeAPIServer.tlsMinVersion"),
					}))))
				},
				Entry("VersionTLS10", "VersionTLS10"),
				Entry("VersionTLS11", "VersionTLS11"),
				Entry("VersionTLS00", "VersionTLS00"),
			)

			DescribeTable("should allow all valid TLS min versions",
				func(version string) {
					shoot.Spec.Kubernetes.KubeAPIServer.TLSMinVersion = &version

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(BeEmpty())
				},
				Entry("VersionTLS12", "VersionTLS12"),
				Entry("VersionTLS13", "VersionTLS13"),
			)

			It("should not allow to specify a negative defaultNotReadyTolerationSeconds", func() {
				shoot.Spec.Kubernetes.KubeAPIServer.DefaultNotReadyTolerationSeconds = new(int64(-1))

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.kubernetes.kubeAPIServer.defaultNotReadyTolerationSeconds"),
				}))))
			})

			It("should allow to specify a valid defaultNotReadyTolerationSeconds", func() {
				shoot.Spec.Kubernetes.KubeAPIServer.DefaultNotReadyTolerationSeconds = new(int64(120))

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should not allow to specify a negative defaultUnreachableTolerationSeconds", func() {
				shoot.Spec.Kubernetes.KubeAPIServer.DefaultUnreachableTolerationSeconds = new(int64(-1))

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.kubernetes.kubeAPIServer.defaultUnreachableTolerationSeconds"),
				}))))
			})

			It("should allow to specify a valid defaultUnreachableTolerationSeconds", func() {
				shoot.Spec.Kubernetes.KubeAPIServer.DefaultUnreachableTolerationSeconds = new(int64(120))

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})
		})

		Context("KubeControllerManager validation", func() {
			Context("for workerless shoots", func() {
				BeforeEach(func() {
					shoot.Spec.Provider.Workers = []core.Worker{}
				})

				It("should prevent setting nodeCIDRMaskSize", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(23))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSize"),
						"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
					}))))
				})

				It("should prevent setting horizontalPodAutoscaler", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.HorizontalPodAutoscalerConfig = &core.HorizontalPodAutoscalerConfig{
						CPUInitializationPeriod: &metav1.Duration{Duration: 5 * time.Minute},
					}

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.horizontalPodAutoscaler"),
						"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
					}))))
				})

				It("should prevent setting nodeCIDRMaskSizeIPv6", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(80))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSizeIPv6"),
						"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
					}))))
				})

				It("should prevent setting nodeMonitorGracePeriod", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeMonitorGracePeriod = &metav1.Duration{Duration: 5 * time.Minute}

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeMonitorGracePeriod"),
						"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
					}))))
				})
			})

			It("should forbid unsupported HPA configuration", func() {
				shoot.Spec.Kubernetes.KubeControllerManager.HorizontalPodAutoscalerConfig.DownscaleStabilization = &metav1.Duration{Duration: -1 * time.Second}
				shoot.Spec.Kubernetes.KubeControllerManager.HorizontalPodAutoscalerConfig.InitialReadinessDelay = &metav1.Duration{Duration: -1 * time.Second}
				shoot.Spec.Kubernetes.KubeControllerManager.HorizontalPodAutoscalerConfig.CPUInitializationPeriod = &metav1.Duration{Duration: -1 * time.Second}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.kubernetes.kubeControllerManager.horizontalPodAutoscaler.downscaleStabilization"),
				})), PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.kubernetes.kubeControllerManager.horizontalPodAutoscaler.initialReadinessDelay"),
				})), PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.kubernetes.kubeControllerManager.horizontalPodAutoscaler.cpuInitializationPeriod"),
				}))))
			})

			It("should succeed when using valid configuration parameters", func() {
				shoot.Spec.Kubernetes.KubeControllerManager.HorizontalPodAutoscalerConfig.DownscaleStabilization = &metav1.Duration{Duration: 5 * time.Minute}
				shoot.Spec.Kubernetes.KubeControllerManager.HorizontalPodAutoscalerConfig.InitialReadinessDelay = &metav1.Duration{Duration: 30 * time.Second}
				shoot.Spec.Kubernetes.KubeControllerManager.HorizontalPodAutoscalerConfig.CPUInitializationPeriod = &metav1.Duration{Duration: 5 * time.Minute}

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(BeEmpty())
			})

			It("should fail updating immutable fields", func() {
				shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(24))

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(22))

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSize"),
					"Detail": ContainSubstring(`field is immutable`),
				}))
			})

			It("should succeed not changing immutable fields", func() {
				shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(24))

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(24))

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(BeEmpty())
			})

			Describe("nodeCIDRMaskSize validation", func() {
				It("should fail updating immutable NodeCIDRMaskSizeIPv6 field", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4, core.IPFamilyIPv6}
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(80))

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(72))

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSizeIPv6"),
						"Detail": ContainSubstring(`field is immutable`),
					}))
				})

				It("should allow setting NodeCIDRMaskSizeIPv6 while migrating from IPv4 to dual-stack", func() {
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4}
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = nil

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4, core.IPFamilyIPv6}
					newShoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(80))

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(BeEmpty())
				})

				It("should fail setting NodeCIDRMaskSizeIPv6 once the cluster is already dual-stack", func() {
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4, core.IPFamilyIPv6}
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = nil

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(80))

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSizeIPv6"),
						"Detail": ContainSubstring(`field is immutable`),
					}))
				})

				It("should fail changing NodeCIDRMaskSizeIPv6 on a single-stack IPv6 cluster where it was already set", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(80))

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(72))

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSizeIPv6"),
						"Detail": ContainSubstring(`field is immutable`),
					}))
				})

				It("should fail setting NodeCIDRMaskSizeIPv6 on an existing single-stack IPv6 cluster where it was not set before", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = nil

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(80))

					errorList := ValidateShootUpdate(newShoot, shoot)

					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSizeIPv6"),
						"Detail": ContainSubstring(`field is immutable`),
					}))
				})

				It("should fail when nodeCIDRMaskSize is out of upper boundary", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(32))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSize"),
						"Detail": ContainSubstring("nodeCIDRMaskSize must be between 16 and 28"),
					}))))
				})

				It("should fail when nodeCIDRMaskSize is out of lower boundary", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(0))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSize"),
						"Detail": ContainSubstring("nodeCIDRMaskSize must be between 16 and 28"),
					}))))
				})

				It("should succeed when nodeCIDRMaskSize is within boundaries", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(22))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(BeEmpty())
				})

				Context("cross validation with maxPods", func() {
					var (
						defaultNodeCIDRMaskSize  int32
						tooLargeNodeCIDRMaskSize int32
					)

					BeforeEach(func() {
						shoot.Spec.Kubernetes.Kubelet = &core.KubeletConfig{MaxPods: new(int32(110))}

						firstWorker := shoot.Spec.Provider.Workers[0].DeepCopy()
						firstWorker.Kubernetes = &core.WorkerKubernetes{
							Kubelet: &core.KubeletConfig{
								MaxPods: new(int32(110)),
							},
						}

						secondWorker := firstWorker.DeepCopy()
						secondWorker.Name += "2"
						secondWorker.Kubernetes.Kubelet.MaxPods = new(int32(220))
						shoot.Spec.Provider.Workers = []core.Worker{*firstWorker, *secondWorker}
					})

					Context("IPv4", func() {
						BeforeEach(func() {
							// /24 CIDR can host 254 pod IPs (prefix is small enough for the largest maxPods setting)
							defaultNodeCIDRMaskSize = 24
							// /25 CIDR can host 126 pod IPs (prefix is too large for the largest maxPods setting)
							tooLargeNodeCIDRMaskSize = 25
							shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(defaultNodeCIDRMaskSize)
						})

						It("should allow the default maxPods and nodeCIDRMaskSize", func() {
							Expect(ValidateShoot(shoot)).To(BeEmpty())
						})

						It("should deny too large nodeCIDRMaskSize", func() {
							shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(tooLargeNodeCIDRMaskSize)

							Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
								"Type":   Equal(field.ErrorTypeInvalid),
								"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSize"),
								"Detail": ContainSubstring("only supports 126 IP addresses"),
							}))
						})
					})

					Context("IPv6", func() {
						BeforeEach(func() {
							shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}

							// /64 CIDR can host a lot of pod IPs (prefix is small enough for the largest maxPods setting)
							defaultNodeCIDRMaskSize = 64
							// /121 CIDR can host 126 pod IPs (prefix is too large for the largest maxPods setting)
							tooLargeNodeCIDRMaskSize = 121
							shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(defaultNodeCIDRMaskSize)
						})

						It("should allow the default maxPods and nodeCIDRMaskSize", func() {
							Expect(ValidateShoot(shoot)).To(BeEmpty())
						})

						It("should deny too large nodeCIDRMaskSize", func() {
							shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(tooLargeNodeCIDRMaskSize)

							Expect(ValidateShoot(shoot)).To(ConsistOfFields(Fields{
								"Type":   Equal(field.ErrorTypeInvalid),
								"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSize"),
								"Detail": ContainSubstring("only supports 126 IP addresses"),
							}))
						})
					})
				})
			})

			Describe("nodeCIDRMaskSizeIPv6 validation", func() {
				BeforeEach(func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = nil
					// Set up dual-stack networking for IPv6 tests
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4, core.IPFamilyIPv6}
				})

				It("should fail when nodeCIDRMaskSizeIPv6 is out of upper boundary", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(129))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSizeIPv6"),
						"Detail": ContainSubstring("nodeCIDRMaskSizeIPv6 must be between 64 and 124"),
					}))))
				})

				It("should fail when nodeCIDRMaskSizeIPv6 is out of lower boundary", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(63))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSizeIPv6"),
						"Detail": ContainSubstring("nodeCIDRMaskSizeIPv6 must be between 64 and 124"),
					}))))
				})

				It("should succeed when nodeCIDRMaskSizeIPv6 is within boundaries", func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(80))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(BeEmpty())
				})

				It("should fail when both nodeCIDRMaskSize and nodeCIDRMaskSizeIPv6 are set for IPv4 single-stack", func() {
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4}
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(24))
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(80))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSizeIPv6"),
							"Detail": ContainSubstring("nodeCIDRMaskSizeIPv6 cannot be set for IPv4 single-stack clusters"),
						})),
					))
				})

				It("should fail when both nodeCIDRMaskSize and nodeCIDRMaskSizeIPv6 are set for IPv6 single-stack", func() {
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(24))
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(80))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSize"),
							"Detail": ContainSubstring("nodeCIDRMaskSize must be between 64 and 124"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSize"),
							"Detail": ContainSubstring("only one of nodeCIDRMaskSize or nodeCIDRMaskSizeIPv6 can be set for single-stack clusters"),
						})),
					))
				})

				It("should succeed when NodeCIDRMaskSize is set for IPv6 single-stack", func() {
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = new(int32(80))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(BeEmpty())
				})

				It("should fail when NodeCIDRMaskSizeIPv6 is set for IPv4 single-stack", func() {
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4}
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSizeIPv6 = new(int32(80))

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("spec.kubernetes.kubeControllerManager.nodeCIDRMaskSizeIPv6"),
							"Detail": ContainSubstring("nodeCIDRMaskSizeIPv6 cannot be set for IPv4 single-stack clusters"),
						})),
					))
				})
			})

			It("should prevent setting a negative node monitor grace period", func() {
				shoot.Spec.Kubernetes.KubeControllerManager.NodeMonitorGracePeriod = &metav1.Duration{Duration: -1}

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.kubernetes.kubeControllerManager.nodeMonitorGracePeriod"),
				}))))
			})

			It("should prevent setting the node monitor grace period to 0", func() {
				shoot.Spec.Kubernetes.KubeControllerManager.NodeMonitorGracePeriod = &metav1.Duration{}

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.kubernetes.kubeControllerManager.nodeMonitorGracePeriod"),
				}))))
			})
		})

		Context("KubeScheduler validation", func() {
			BeforeEach(func() {
				shoot.Spec.Kubernetes.KubeScheduler = &core.KubeSchedulerConfig{}
			})

			It("should prevent setting kubescheduler config for workerless shoots", func() {
				profile := core.SchedulingProfileBinPacking
				shoot.Spec.Provider.Workers = []core.Worker{}
				shoot.Spec.Kubernetes.KubeScheduler = &core.KubeSchedulerConfig{
					Profile: &profile,
				}

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.kubernetes.kubeScheduler"),
					"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
				}))))

			})

			It("should succeed when using valid scheduling profile", func() {
				profile := core.SchedulingProfileBalanced
				shoot.Spec.Kubernetes.KubeScheduler.Profile = &profile

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(BeEmpty())
			})

			It("should succeed when using nil scheduling profile", func() {
				shoot.Spec.Kubernetes.KubeScheduler.Profile = nil

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(BeEmpty())
			})

			It("should fail when using unknown scheduling profile", func() {
				profile := core.SchedulingProfile("foo")
				shoot.Spec.Kubernetes.KubeScheduler.Profile = &profile

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("spec.kubernetes.kubeScheduler.profile"),
				}))))
			})

			It("should succeed when setting valid kubeMaxPDVols", func() {
				shoot.Spec.Kubernetes.KubeScheduler.KubeMaxPDVols = new("127")

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(BeEmpty())
			})

			It("should fail when setting invalid kubeMaxPDVols", func() {
				shoot.Spec.Kubernetes.KubeScheduler.KubeMaxPDVols = new("foo")

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.kubernetes.kubeScheduler.kubeMaxPDVols"),
					"BadValue": Equal("foo"),
					"Detail":   Equal("conversion error: strconv.Atoi: parsing \"foo\": invalid syntax"),
				}))))
			})

			It("should fail when setting kubeMaxPDVols for kubernetes >= 1.35", func() {
				shoot.Spec.Kubernetes.Version = "1.35.0"
				shoot.Spec.Kubernetes.KubeScheduler.KubeMaxPDVols = new("foo")

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.kubernetes.kubeScheduler.kubeMaxPDVols"),
				}))))
			})

			It("should fail when setting invalid non positive kubeMaxPDVols", func() {
				shoot.Spec.Kubernetes.KubeScheduler.KubeMaxPDVols = new("0")

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.kubernetes.kubeScheduler.kubeMaxPDVols"),
					"BadValue": Equal("0"),
					"Detail":   Equal("must be positive"),
				}))))
			})
		})

		Context("KubeProxy validation", func() {
			BeforeEach(func() {
				shoot.Spec.Kubernetes.KubeProxy = &core.KubeProxyConfig{}
			})

			It("should prevent setting kubeproxy config for workerless shoots", func() {
				shoot.Spec.Provider.Workers = []core.Worker{}
				shoot.Spec.Kubernetes.KubeProxy = &core.KubeProxyConfig{
					KubernetesConfig: core.KubernetesConfig{
						FeatureGates: nil,
					},
				}

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.kubernetes.kubeProxy"),
					"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
				}))))
			})

			It("should succeed when using IPTables mode", func() {
				mode := core.ProxyModeIPTables
				shoot.Spec.Kubernetes.KubeProxy.Mode = &mode
				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should succeed when using IPVS mode", func() {
				mode := core.ProxyModeIPVS
				shoot.Spec.Kubernetes.KubeProxy.Mode = &mode
				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should fail when using nil proxy mode", func() {
				shoot.Spec.Kubernetes.KubeProxy.Mode = nil
				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.kubernetes.kubeProxy.mode"),
				}))))
			})

			It("should fail when using unknown proxy mode", func() {
				m := core.ProxyMode("fooMode")
				shoot.Spec.Kubernetes.KubeProxy.Mode = &m
				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("spec.kubernetes.kubeProxy.mode"),
				}))))
			})

			It("should be successful when proxy mode is changed", func() {
				mode := core.ProxyMode("IPVS")
				kubernetesConfig := core.KubernetesConfig{}
				config := core.KubeProxyConfig{
					KubernetesConfig: kubernetesConfig,
					Mode:             &mode,
				}
				shoot.Spec.Kubernetes.KubeProxy = &config
				shoot.Spec.Kubernetes.Version = "1.33.1"
				oldMode := core.ProxyMode("IPTables")
				oldConfig := core.KubeProxyConfig{
					KubernetesConfig: kubernetesConfig,
					Mode:             &oldMode,
				}
				shoot.Spec.Kubernetes.KubeProxy.Mode = &mode
				oldShoot := shoot.DeepCopy()
				oldShoot.Spec.Kubernetes.KubeProxy = &oldConfig

				errorList := ValidateShootSpecUpdate(&shoot.Spec, &oldShoot.Spec, metav1.ObjectMeta{}, field.NewPath("spec"))
				Expect(errorList).To(BeEmpty())
			})

			It("should not fail when kube-proxy is switched off", func() {
				kubernetesConfig := core.KubernetesConfig{}
				disabled := false
				config := core.KubeProxyConfig{
					KubernetesConfig: kubernetesConfig,
					Enabled:          &disabled,
				}
				shoot.Spec.Kubernetes.KubeProxy = &config
				enabled := true
				oldConfig := core.KubeProxyConfig{
					KubernetesConfig: kubernetesConfig,
					Enabled:          &enabled,
				}
				oldShoot := shoot.DeepCopy()
				oldShoot.Spec.Kubernetes.KubeProxy = &oldConfig

				errorList := ValidateShootSpecUpdate(&shoot.Spec, &oldShoot.Spec, metav1.ObjectMeta{}, field.NewPath("spec"))

				Expect(errorList).To(BeEmpty())
			})
		})

		var (
			negativeDuration                    = metav1.Duration{Duration: -time.Second}
			negativeInteger               int32 = -100
			positiveInteger               int32 = 100
			expanderLeastWaste                  = core.ClusterAutoscalerExpanderLeastWaste
			expanderMostPods                    = core.ClusterAutoscalerExpanderMostPods
			expanderPriority                    = core.ClusterAutoscalerExpanderPriority
			expanderRandom                      = core.ClusterAutoscalerExpanderRandom
			expanderLeastNodes                  = core.ClusterAutoscalerExpanderLeastNodes
			expanderPriorityAndLeastWaste       = core.ClusterAutoscalerExpanderPriority + "," + core.ClusterAutoscalerExpanderLeastWaste
			invalidExpander                     = core.ClusterAutoscalerExpanderPriority + ", test-expander"
			invalidMultipleExpanderString       = core.ClusterAutoscalerExpanderPriority + ", " + core.ClusterAutoscalerExpanderLeastWaste
			taintsUnique                        = []string{"taint-1", "taint-2"}
			taintsDuplicate                     = []string{"taint-1", "taint-1"}
			taintsInvalid                       = []string{"taint 1", "taint-1"}
			version_1_31                        = "1.31.0"
			version_1_32                        = "1.32.0"
			version_1_33                        = "1.33.0"
		)

		Context("ClusterAutoscaler validation", func() {
			DescribeTable("cluster autoscaler values",
				func(clusterAutoscaler core.ClusterAutoscaler, version string, matcher gomegatypes.GomegaMatcher) {
					Expect(ValidateClusterAutoscaler(clusterAutoscaler, nil, version, nil)).To(matcher)
				},
				Entry("valid", core.ClusterAutoscaler{}, version_1_31, BeEmpty()),
				Entry("valid", core.ClusterAutoscaler{}, version_1_32, BeEmpty()),
				Entry("valid", core.ClusterAutoscaler{}, version_1_33, BeEmpty()),
				Entry("valid with threshold", core.ClusterAutoscaler{
					ScaleDownUtilizationThreshold: new(0.5),
				}, version_1_31, BeEmpty()),
				Entry("invalid negative threshold", core.ClusterAutoscaler{
					ScaleDownUtilizationThreshold: new(-0.5),
				}, version_1_31, ConsistOf(field.Invalid(field.NewPath("scaleDownUtilizationThreshold"), -0.5, "can not be negative"))),
				Entry("invalid > 1 threshold", core.ClusterAutoscaler{
					ScaleDownUtilizationThreshold: new(1.5),
				}, version_1_31, ConsistOf(field.Invalid(field.NewPath("scaleDownUtilizationThreshold"), 1.5, "can not be greater than 1.0"))),
				Entry("valid with maxNodeProvisionTime", core.ClusterAutoscaler{
					MaxNodeProvisionTime: &metav1.Duration{Duration: time.Minute},
				}, version_1_31, BeEmpty()),
				Entry("invalid with negative maxNodeProvisionTime", core.ClusterAutoscaler{
					MaxNodeProvisionTime: &negativeDuration,
				}, version_1_31, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("maxNodeProvisionTime"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("valid with maxGracefulTerminationSeconds", core.ClusterAutoscaler{
					MaxGracefulTerminationSeconds: &positiveInteger,
				}, version_1_31, BeEmpty()),
				Entry("invalid with negative maxGracefulTerminationSeconds", core.ClusterAutoscaler{
					MaxGracefulTerminationSeconds: &negativeInteger,
				}, version_1_31, ConsistOf(field.Invalid(field.NewPath("maxGracefulTerminationSeconds"), int64(negativeInteger), "must be greater than or equal to 0").WithOrigin("minimum"))),
				Entry("valid with expander least waste", core.ClusterAutoscaler{
					Expander: &expanderLeastWaste,
				}, version_1_31, BeEmpty()),
				Entry("valid with expander most pods", core.ClusterAutoscaler{
					Expander: &expanderMostPods,
				}, version_1_31, BeEmpty()),
				Entry("valid with expander priority", core.ClusterAutoscaler{
					Expander: &expanderPriority,
				}, version_1_31, BeEmpty()),
				Entry("valid with expander random", core.ClusterAutoscaler{
					Expander: &expanderRandom,
				}, version_1_31, BeEmpty()),
				Entry("valid with expander least nodes", core.ClusterAutoscaler{
					Expander: &expanderLeastNodes,
				}, version_1_31, BeEmpty()),
				Entry("valid with startup taint", core.ClusterAutoscaler{
					StartupTaints: taintsUnique,
				}, version_1_31, BeEmpty()),
				Entry("duplicate startup taint", core.ClusterAutoscaler{
					StartupTaints: taintsDuplicate,
				}, version_1_31, ConsistOf(field.Duplicate(field.NewPath("startupTaints").Index(1), taintsDuplicate[1]))),
				Entry("invalid with startup taint",
					core.ClusterAutoscaler{
						StartupTaints: taintsInvalid,
					}, version_1_31,
					ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("startupTaints[0]"),
					}))),
				),
				Entry("valid with status taint", core.ClusterAutoscaler{
					StatusTaints: taintsUnique,
				}, version_1_31, BeEmpty()),
				Entry("duplicate status taint", core.ClusterAutoscaler{
					StatusTaints: taintsDuplicate,
				}, version_1_31, ConsistOf(field.Duplicate(field.NewPath("statusTaints").Index(1), taintsDuplicate[1]))),
				Entry("invalid with status taint",
					core.ClusterAutoscaler{
						StatusTaints: taintsInvalid,
					}, version_1_31,
					ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("statusTaints[0]"),
					}))),
				),
				Entry("invalid with ignore taint on K8S v1.32", core.ClusterAutoscaler{
					IgnoreTaints: taintsUnique,
				}, version_1_32, ConsistOf(field.Forbidden(field.NewPath("ignoreTaints.IgnoreTaints"), "not supported in Kubernetes version 1.32.0"))),
				Entry("valid with ignore taint", core.ClusterAutoscaler{
					IgnoreTaints: taintsUnique,
				}, version_1_31, BeEmpty()),
				Entry("duplicate ignore taint", core.ClusterAutoscaler{
					IgnoreTaints: taintsDuplicate,
				}, version_1_31, ConsistOf(field.Duplicate(field.NewPath("ignoreTaints").Index(1), taintsDuplicate[1]))),
				Entry("invalid with ignore taint",
					core.ClusterAutoscaler{
						IgnoreTaints: taintsInvalid,
					}, version_1_31,
					ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("ignoreTaints[0]"),
					}))),
				),
				Entry("valid with expander priority and least-waste", core.ClusterAutoscaler{Expander: &expanderPriorityAndLeastWaste}, version_1_31, BeEmpty()),
				Entry("invalid expander in multiple expander string",
					core.ClusterAutoscaler{
						Expander: &invalidExpander,
					}, version_1_31,
					ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeNotSupported),
						"Field": Equal("expander"),
					}))),
				),
				Entry("incorrect multiple expander string",
					core.ClusterAutoscaler{
						Expander: &invalidMultipleExpanderString,
					}, version_1_31,
					ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeNotSupported),
						"Field": Equal("expander"),
					}))),
				),
				Entry("valid with newPodScaleUpDelay", core.ClusterAutoscaler{
					NewPodScaleUpDelay: &metav1.Duration{Duration: time.Minute},
				}, version_1_31, BeEmpty()),
				Entry("invalid with negative newPodScaleUpDelay", core.ClusterAutoscaler{
					NewPodScaleUpDelay: &negativeDuration,
				}, version_1_31, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("newPodScaleUpDelay"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("valid with maxScaleDownParallelism", core.ClusterAutoscaler{
					MaxScaleDownParallelism: &positiveInteger,
				}, version_1_32, BeEmpty()),
				Entry("invalid with negative maxScaleDownParallelism", core.ClusterAutoscaler{
					MaxScaleDownParallelism: &negativeInteger,
				}, version_1_32, ConsistOf(field.Invalid(field.NewPath("maxScaleDownParallelism"), int64(negativeInteger), "must be greater than or equal to 0").WithOrigin("minimum"))),
				Entry("valid with maxDrainParallelism", core.ClusterAutoscaler{
					MaxDrainParallelism: &positiveInteger,
				}, version_1_32, BeEmpty()),
				Entry("invalid with negative maxDrainParallelism", core.ClusterAutoscaler{
					MaxDrainParallelism: &negativeInteger,
				}, version_1_32, ConsistOf(field.Invalid(field.NewPath("maxDrainParallelism"), int64(negativeInteger), "must be greater than or equal to 0").WithOrigin("minimum"))),
				Entry("invalid with negative scaleDownDelayAfterAdd", core.ClusterAutoscaler{
					ScaleDownDelayAfterAdd: &metav1.Duration{Duration: -2 * time.Minute},
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("scaleDownDelayAfterAdd"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("invalid with negative ScaleDownDelayAfterDelete", core.ClusterAutoscaler{
					ScaleDownDelayAfterDelete: &metav1.Duration{Duration: -2 * time.Minute},
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("scaleDownDelayAfterDelete"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("invalid with negative ScaleDownDelayAfterFailure", core.ClusterAutoscaler{
					ScaleDownDelayAfterFailure: &metav1.Duration{Duration: -2 * time.Minute},
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("scaleDownDelayAfterFailure"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("invalid with negative ScaleDownUnneededTime", core.ClusterAutoscaler{
					ScaleDownUnneededTime: &metav1.Duration{Duration: -2 * time.Minute},
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("scaleDownUnneededTime"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("invalid with negative ScanInterval", core.ClusterAutoscaler{
					ScanInterval: &metav1.Duration{Duration: -2 * time.Minute},
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("scanInterval"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("valid with verbosity", core.ClusterAutoscaler{
					Verbosity: &positiveInteger,
				}, version_1_32, BeEmpty()),
				Entry("invalid with negative verbosity", core.ClusterAutoscaler{
					Verbosity: &negativeInteger,
				}, version_1_32, ConsistOf(field.Invalid(field.NewPath("verbosity"), int64(negativeInteger), "must be greater than or equal to 0").WithOrigin("minimum"))),
				Entry("valid with initialNodeGroupBackoffDuration", core.ClusterAutoscaler{
					InitialNodeGroupBackoffDuration: &metav1.Duration{Duration: time.Minute},
				}, version_1_32, BeEmpty()),
				Entry("invalid with negative initialNodeGroupBackoffDuration", core.ClusterAutoscaler{
					InitialNodeGroupBackoffDuration: &negativeDuration,
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("initialNodeGroupBackoffDuration"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("valid with maxNodeGroupBackoffDuration", core.ClusterAutoscaler{
					MaxNodeGroupBackoffDuration: &metav1.Duration{Duration: time.Minute},
				}, version_1_32, BeEmpty()),
				Entry("invalid with negative maxNodeGroupBackoffDuration", core.ClusterAutoscaler{
					MaxNodeGroupBackoffDuration: &negativeDuration,
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("maxNodeGroupBackoffDuration"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("valid with nodeGroupBackoffResetTimeout", core.ClusterAutoscaler{
					NodeGroupBackoffResetTimeout: &metav1.Duration{Duration: time.Minute},
				}, version_1_32, BeEmpty()),
				Entry("invalid with negative nodeGroupBackoffResetTimeout", core.ClusterAutoscaler{
					NodeGroupBackoffResetTimeout: &negativeDuration,
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("nodeGroupBackoffResetTimeout"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("valid with maxBinpackingTime", core.ClusterAutoscaler{
					MaxBinpackingTime: &metav1.Duration{Duration: time.Minute},
				}, version_1_32, BeEmpty()),
				Entry("invalid with negative maxBinpackingTime", core.ClusterAutoscaler{
					MaxBinpackingTime: &negativeDuration,
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("maxBinpackingTime"),
					"Detail": Equal("must be non-negative"),
				})))),
				Entry("valid with autoscaling minAllowed", core.ClusterAutoscaler{
					Autoscaling: &core.ControlPlaneAutoscaling{
						MinAllowed: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("100m"),
							corev1.ResourceMemory: resource.MustParse("500Mi"),
						},
					},
				}, version_1_32, BeEmpty()),
				Entry("invalid autoscaling with empty minAllowed", core.ClusterAutoscaler{
					Autoscaling: &core.ControlPlaneAutoscaling{
						MinAllowed: corev1.ResourceList{},
					},
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("autoscaling.minAllowed"),
					"Detail": Equal("must provide minAllowed"),
				})))),
				Entry("invalid autoscaling with unsupported resource in minAllowed", core.ClusterAutoscaler{
					Autoscaling: &core.ControlPlaneAutoscaling{
						MinAllowed: corev1.ResourceList{
							"hugepages-1Gi": resource.MustParse("1"),
						},
					},
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("autoscaling.minAllowed.hugepages-1Gi"),
				})))),
				Entry("invalid autoscaling with below minRequired cpu resource in minAllowed", core.ClusterAutoscaler{
					Autoscaling: &core.ControlPlaneAutoscaling{
						MinAllowed: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("5m"),
							corev1.ResourceMemory: resource.MustParse("500Mi"),
						},
					},
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("autoscaling.minAllowed.cpu"),
				})))),
				Entry("invalid autoscaling with below minRequired memory resource in minAllowed", core.ClusterAutoscaler{
					Autoscaling: &core.ControlPlaneAutoscaling{
						MinAllowed: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("100m"),
							corev1.ResourceMemory: resource.MustParse("5Mi"),
						},
					},
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("autoscaling.minAllowed.memory"),
				})))),
				Entry("valid with okTotalUnreadyCount", core.ClusterAutoscaler{
					OkTotalUnreadyCount: new(int32(5)),
				}, version_1_32, BeEmpty()),
				Entry("invalid with negative okTotalUnreadyCount", core.ClusterAutoscaler{
					OkTotalUnreadyCount: new(int32(-2)),
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("okTotalUnreadyCount"),
					"Detail": Equal("must be greater than or equal to 0"),
				})))),
				Entry("valid with maxTotalUnreadyPercentage", core.ClusterAutoscaler{
					MaxTotalUnreadyPercentage: new(50.0),
				}, version_1_32, BeEmpty()),
				Entry("valid with maxTotalUnreadyPercentage", core.ClusterAutoscaler{
					MaxTotalUnreadyPercentage: new(50.0),
				}, version_1_32, BeEmpty()),
				Entry("invalid with zero maxTotalUnreadyPercentage", core.ClusterAutoscaler{
					MaxTotalUnreadyPercentage: new(0.0),
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("maxTotalUnreadyPercentage"),
					"Detail": Equal("must be greater than zero"),
				})))),
				Entry("invalid with negative maxTotalUnreadyPercentage", core.ClusterAutoscaler{
					MaxTotalUnreadyPercentage: new(-0.09),
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("maxTotalUnreadyPercentage"),
					"Detail": Equal("must be greater than zero"),
				})))),
				Entry("invalid with maxTotalUnreadyPercentage more than 100.0", core.ClusterAutoscaler{
					MaxTotalUnreadyPercentage: new(120.0),
				}, version_1_32, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("maxTotalUnreadyPercentage"),
					"Detail": Equal("cannot be greater than 100.0"),
				})))),
			)

			Describe("taint validation", func() {
				var (
					clusterAutoscaler core.ClusterAutoscaler
					version           = "1.28.4"
					fldPath           *field.Path
				)

				It("should allow empty ignore taints list", func() {
					errList := ValidateClusterAutoscaler(clusterAutoscaler, nil, version, fldPath)

					Expect(errList).To(BeEmpty())
				})

				It("should allow valid ignore taints list", func() {
					clusterAutoscaler.IgnoreTaints = []string{
						"allowed-1",
						"allowed-2",
					}

					errList := ValidateClusterAutoscaler(clusterAutoscaler, nil, version, fldPath)

					Expect(errList).To(BeEmpty())
				})

				It("should deny reserved taint keys", func() {
					clusterAutoscaler.IgnoreTaints = []string{
						"node.gardener.cloud/critical-components-not-ready",
						"allowed-1",
					}
					errList := ValidateClusterAutoscaler(clusterAutoscaler, nil, version, fldPath)

					Expect(errList).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("ignoreTaints[0]"),
							"Detail": Equal("taint key is reserved by gardener"),
						})),
					))
				})
			})
		})

		Context("VerticalPodAutoscaler validation", func() {
			var (
				percentileLessThanZero   = -1.0
				percentileGreaterThanOne = 3.14
			)

			DescribeTable("verticalPod autoscaler values",
				func(verticalPodAutoscaler core.VerticalPodAutoscaler, matcher gomegatypes.GomegaMatcher) {
					Expect(ValidateVerticalPodAutoscaler(verticalPodAutoscaler, nil)).To(matcher)
				},
				Entry("with empty field",
					core.VerticalPodAutoscaler{},
					BeEmpty(),
				),
				Entry("with invalid evictAfterOOMThreshold field",
					core.VerticalPodAutoscaler{EvictAfterOOMThreshold: &negativeDuration},
					ConsistOf(field.Invalid(field.NewPath("evictAfterOOMThreshold"), negativeDuration.Duration.String(), "must be non-negative")),
				),
				Entry("with invalid evictionRateBurst field",
					core.VerticalPodAutoscaler{EvictionRateBurst: new(int32(-1))},
					ConsistOf(field.Invalid(field.NewPath("evictionRateBurst"), int32(-1), "must be non-negative")),
				),
				Entry("with invalid evictionTolerance field",
					core.VerticalPodAutoscaler{EvictionTolerance: new(-0.1)},
					ConsistOf(field.Invalid(field.NewPath("evictionTolerance"), -0.1, "fraction value must be in the range [0, 1)")),
				),
				Entry("with invalid recommendationMarginFraction field",
					core.VerticalPodAutoscaler{RecommendationMarginFraction: new(1.0)},
					ConsistOf(field.Invalid(field.NewPath("recommendationMarginFraction"), 1.0, "fraction value must be in the range [0, 1)")),
				),
				Entry("with invalid updaterInterval field",
					core.VerticalPodAutoscaler{UpdaterInterval: &negativeDuration},
					ConsistOf(field.Invalid(field.NewPath("updaterInterval"), negativeDuration.Duration.String(), "must be non-negative")),
				),
				Entry("with invalid recommenderInterval field",
					core.VerticalPodAutoscaler{RecommenderInterval: &negativeDuration},
					ConsistOf(field.Invalid(field.NewPath("recommenderInterval"), negativeDuration.Duration.String(), "must be non-negative")),
				),
				Entry("with invalid targetCPUPercentile field",
					core.VerticalPodAutoscaler{TargetCPUPercentile: &percentileLessThanZero},
					ConsistOf(field.Invalid(field.NewPath("targetCPUPercentile"), percentileLessThanZero, "percentile value must be in the range [0, 1]")),
				),
				Entry("with invalid recommendationLowerBoundCPUPercentile field",
					core.VerticalPodAutoscaler{RecommendationLowerBoundCPUPercentile: &percentileLessThanZero},
					ConsistOf(field.Invalid(field.NewPath("recommendationLowerBoundCPUPercentile"), percentileLessThanZero, "percentile value must be in the range [0, 1]")),
				),
				Entry("with invalid recommendationUpperBoundCPUPercentile field",
					core.VerticalPodAutoscaler{RecommendationUpperBoundCPUPercentile: &percentileGreaterThanOne},
					ConsistOf(field.Invalid(field.NewPath("recommendationUpperBoundCPUPercentile"), percentileGreaterThanOne, "percentile value must be in the range [0, 1]")),
				),
				Entry("with invalid targetMemoryPercentile field",
					core.VerticalPodAutoscaler{TargetMemoryPercentile: &percentileGreaterThanOne},
					ConsistOf(field.Invalid(field.NewPath("targetMemoryPercentile"), percentileGreaterThanOne, "percentile value must be in the range [0, 1]")),
				),
				Entry("with invalid recommendationLowerBoundMemoryPercentile field",
					core.VerticalPodAutoscaler{RecommendationLowerBoundMemoryPercentile: &percentileLessThanZero},
					ConsistOf(field.Invalid(field.NewPath("recommendationLowerBoundMemoryPercentile"), percentileLessThanZero, "percentile value must be in the range [0, 1]")),
				),
				Entry("with invalid recommendationUpperBoundMemoryPercentile field",
					core.VerticalPodAutoscaler{RecommendationUpperBoundMemoryPercentile: &percentileGreaterThanOne},
					ConsistOf(field.Invalid(field.NewPath("recommendationUpperBoundMemoryPercentile"), percentileGreaterThanOne, "percentile value must be in the range [0, 1]")),
				),
				Entry("with invalid cpuHistogramDecayHalfLife field",
					core.VerticalPodAutoscaler{CPUHistogramDecayHalfLife: &negativeDuration},
					ConsistOf(field.Invalid(field.NewPath("cpuHistogramDecayHalfLife"), negativeDuration.Duration.String(), "must be non-negative")),
				),
				Entry("with invalid memoryHistogramDecayHalfLife field",
					core.VerticalPodAutoscaler{MemoryHistogramDecayHalfLife: &negativeDuration},
					ConsistOf(field.Invalid(field.NewPath("memoryHistogramDecayHalfLife"), negativeDuration.Duration.String(), "must be non-negative")),
				),
				Entry("with invalid memoryAggregationInterval field",
					core.VerticalPodAutoscaler{MemoryAggregationInterval: &negativeDuration},
					ConsistOf(field.Invalid(field.NewPath("memoryAggregationInterval"), negativeDuration.Duration.String(), "must be non-negative")),
				),
				Entry("with invalid memoryAggregationIntervalCount field",
					core.VerticalPodAutoscaler{MemoryAggregationIntervalCount: new(int64(-1))},
					ConsistOf(field.Invalid(field.NewPath("memoryAggregationIntervalCount"), int64(-1), "must be greater than or equal to 0").WithOrigin("minimum")),
				),
				Entry("with unknown feature gate",
					core.VerticalPodAutoscaler{FeatureGates: map[string]bool{"Foo": true}},
					ConsistOf(field.Invalid(field.NewPath("featureGates.Foo"), "Foo", "unknown feature gate")),
				),
				Entry("with unsupported maxAllowed resource",
					core.VerticalPodAutoscaler{MaxAllowed: map[corev1.ResourceName]resource.Quantity{"storage": {}}},
					ConsistOf(field.NotSupported(field.NewPath("maxAllowed.storage"), corev1.ResourceName("storage"), []corev1.ResourceName{"cpu", "memory"})),
				),
				Entry("with invalid maxAllowed resource quantity value",
					core.VerticalPodAutoscaler{MaxAllowed: map[corev1.ResourceName]resource.Quantity{"cpu": resource.MustParse("-100m"), "memory": resource.MustParse("-100Mi")}},
					ConsistOf(
						field.Invalid(field.NewPath("maxAllowed.cpu"), "-100m", "must be greater than or equal to 0"),
						field.Invalid(field.NewPath("maxAllowed.memory"), "-100Mi", "must be greater than or equal to 0"),
					),
				),
				Entry("with invalid recommenderUpdateWorkerCount value",
					core.VerticalPodAutoscaler{RecommenderUpdateWorkerCount: new(int64(0))},
					ConsistOf(field.Invalid(field.NewPath("recommenderUpdateWorkerCount"), int64(0), "must be greater than 0")),
				),
				Entry("with valid fields",
					core.VerticalPodAutoscaler{
						EvictAfterOOMThreshold:                   &metav1.Duration{Duration: 5 * time.Minute},
						EvictionRateBurst:                        new(int32(1)),
						EvictionTolerance:                        new(0.4),
						RecommendationMarginFraction:             new(0.1),
						UpdaterInterval:                          &metav1.Duration{Duration: 2 * time.Minute},
						RecommenderInterval:                      &metav1.Duration{Duration: 2 * time.Minute},
						TargetCPUPercentile:                      new(0.333),
						RecommendationLowerBoundCPUPercentile:    new(0.303),
						RecommendationUpperBoundCPUPercentile:    new(0.393),
						TargetMemoryPercentile:                   new(0.444),
						RecommendationLowerBoundMemoryPercentile: new(0.404),
						RecommendationUpperBoundMemoryPercentile: new(0.494),
						CPUHistogramDecayHalfLife:                &metav1.Duration{Duration: 2 * time.Minute},
						MemoryHistogramDecayHalfLife:             &metav1.Duration{Duration: 7 * time.Second},
						MemoryAggregationInterval:                &metav1.Duration{Duration: 22 * time.Minute},
						MemoryAggregationIntervalCount:           new(int64(42)),
						FeatureGates:                             map[string]bool{"PerVPAConfig": true},
						MaxAllowed: map[corev1.ResourceName]resource.Quantity{
							"cpu":    resource.MustParse("8"),
							"memory": resource.MustParse("32Gi"),
						},
						RecommenderUpdateWorkerCount: new(int64(42)),
					},
					BeEmpty(),
				),
			)
		})

		Context("AuditConfig validation", func() {
			It("should forbid empty name", func() {
				shoot.Spec.Kubernetes.KubeAPIServer.AuditConfig.AuditPolicy.ConfigMapRef.Name = ""
				errorList := ValidateShoot(shoot)

				Expect(errorList).ToNot(BeEmpty())
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.kubernetes.kubeAPIServer.auditConfig.auditPolicy.configMapRef.name"),
				}))))
			})

			It("should allow nil AuditConfig", func() {
				shoot.Spec.Kubernetes.KubeAPIServer.AuditConfig = nil
				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})
		})

		Context("Authentication validation", func() {
			It("should forbid empty name", func() {
				shoot.Spec.Kubernetes.Version = "v1.31.0"
				shoot.Spec.Kubernetes.KubeAPIServer.StructuredAuthentication = &core.StructuredAuthentication{}
				errorList := ValidateShoot(shoot)

				Expect(errorList).ToNot(BeEmpty())
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.kubernetes.kubeAPIServer.structuredAuthentication.configMapName"),
					"Detail": Equal("must provide a name"),
				}))))
			})

			It("should forbid setting structured authentication when feature gate is disabled", func() {
				shoot.Spec.Kubernetes.Version = "v1.31.0"
				shoot.Spec.Kubernetes.KubeAPIServer.StructuredAuthentication = &core.StructuredAuthentication{
					ConfigMapName: "foo",
				}
				shoot.Spec.Kubernetes.KubeAPIServer.FeatureGates = map[string]bool{
					"StructuredAuthenticationConfiguration": false,
				}
				errorList := ValidateShoot(shoot)

				Expect(errorList).ToNot(BeEmpty())
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.kubernetes.kubeAPIServer.structuredAuthentication"),
					"Detail": Equal("requires feature gate StructuredAuthenticationConfiguration to be enabled"),
				}))))
			})

			It("should allow when config is valid", func() {
				shoot.Spec.Kubernetes.Version = "v1.31.0"
				shoot.Spec.Kubernetes.KubeAPIServer.StructuredAuthentication = &core.StructuredAuthentication{
					ConfigMapName: "foo",
				}

				Expect(ValidateShoot(shoot)).To(BeEmpty())
			})
		})

		Context("Authorization validation", func() {
			It("should forbid empty name", func() {
				shoot.Spec.Kubernetes.Version = "v1.31.0"
				shoot.Spec.Kubernetes.KubeAPIServer.StructuredAuthorization = &core.StructuredAuthorization{}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.kubernetes.kubeAPIServer.structuredAuthorization.configMapName"),
					"Detail": Equal("must provide a name"),
				}))))
			})

			It("should forbid empty list of kubeconfig references", func() {
				shoot.Spec.Kubernetes.Version = "v1.31.0"
				shoot.Spec.Kubernetes.KubeAPIServer.StructuredAuthorization = &core.StructuredAuthorization{
					ConfigMapName: "foo",
				}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("spec.kubernetes.kubeAPIServer.structuredAuthorization.kubeconfigs"),
					"Detail": Equal("must provide kubeconfig secret references if an authorization config is configured"),
				}))))
			})

			It("should allow when config is valid", func() {
				shoot.Spec.Kubernetes.Version = "v1.31.0"
				shoot.Spec.Kubernetes.KubeAPIServer.StructuredAuthorization = &core.StructuredAuthorization{
					ConfigMapName: "foo",
					Kubeconfigs: []core.AuthorizerKubeconfigReference{{
						AuthorizerName: "some-authz",
						SecretName:     "some-secret",
					}},
				}

				Expect(ValidateShoot(shoot)).To(BeEmpty())
			})
		})

		Context("FeatureGates validation", func() {
			It("should forbid invalid feature gates", func() {
				featureGates := map[string]bool{
					"AnyVolumeDataSource":  true,
					"GracefulNodeShutdown": true,
					"Foo":                  true,
				}
				shoot.Spec.Kubernetes.Version = "1.31.1"
				shoot.Spec.Kubernetes.KubeAPIServer.FeatureGates = featureGates
				shoot.Spec.Kubernetes.KubeControllerManager.FeatureGates = featureGates
				shoot.Spec.Kubernetes.KubeScheduler = &core.KubeSchedulerConfig{
					KubernetesConfig: core.KubernetesConfig{
						FeatureGates: featureGates,
					},
				}
				proxyMode := core.ProxyModeIPTables
				shoot.Spec.Kubernetes.KubeProxy = &core.KubeProxyConfig{
					KubernetesConfig: core.KubernetesConfig{
						FeatureGates: featureGates,
					},
					Mode: &proxyMode,
				}
				shoot.Spec.Kubernetes.Kubelet = &core.KubeletConfig{
					KubernetesConfig: core.KubernetesConfig{
						FeatureGates: featureGates,
					},
				}

				errorList := ValidateShoot(shoot)

				Expect(errorList).ToNot(BeEmpty())
				Expect(errorList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubeAPIServer.featureGates.Foo"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubeControllerManager.featureGates.Foo"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubeScheduler.featureGates.Foo"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubeProxy.featureGates.Foo"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.kubernetes.kubelet.featureGates.Foo"),
					})),
				))
			})
		})

		Context("Kubernetes Version", func() {
			It("should require a kubernetes version", func() {
				shoot.Spec.Kubernetes.Version = ""

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(HaveLen(1))
				Expect(*errorList[0]).To(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.kubernetes.version"),
				}))
			})

			It("should forbid removing the kubernetes version", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Kubernetes.Version = ""

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElements(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.version"),
						"Detail": Equal("cannot validate kubernetes version upgrade because it is unset"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].kubernetes.version"),
						"Detail": Equal("cannot validate kubernetes version upgrade because it is unset"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeRequired),
						"Field":  Equal("spec.kubernetes.version"),
						"Detail": Equal("kubernetes version must not be empty"),
					})),
				))
			})

			It("should forbid kubernetes version downgrades", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Kubernetes.Version = "1.7.2"

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.kubernetes.version"),
						"Detail": Equal("kubernetes version downgrade is not supported"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.provider.workers[0].kubernetes.version"),
						"Detail": Equal("kubernetes version downgrade is not supported"),
					})),
				))
			})

			It("should forbid kubernetes version upgrades skipping a minor version", func() {
				shoot.Spec.Kubernetes.Version = "1.25.2"
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Kubernetes.Version = "1.27.1"

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.kubernetes.version"),
						"Detail": Equal("kubernetes version upgrade cannot skip a minor version"),
					})),
				))
			})
		})

		Context("worker pool kubernetes version", func() {
			It("should forbid worker pool kubernetes version higher than control plane", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.31.1")}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers[0].kubernetes.version"),
					"Detail": Equal("worker group kubernetes version must not be higher than control plane version"),
				}))))
			})

			It("should allow to set worker pool kubernetes version equal to control plane version", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: &shoot.Spec.Kubernetes.Version}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			It("should allow to set worker pool kubernetes version lower one minor than control plane version", func() {
				shoot.Spec.Kubernetes.Version = "1.26.2"
				shoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.26.2")}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Kubernetes.Version = "1.27.2"

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			It("should allow to set worker pool kubernetes version lower two minor than control plane version", func() {
				shoot.Spec.Kubernetes.Version = "1.25.0"
				shoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.24.2")}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Kubernetes.Version = "1.26.0"

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			It("allow to set worker pool kubernetes version lower three minor than control plane version", func() {
				shoot.Spec.Kubernetes.Version = "1.27.0"
				shoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.25.2")}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Kubernetes.Version = "1.28.0"

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			It("forbid to set worker pool kubernetes version lower four minor than control plane version", func() {
				shoot.Spec.Kubernetes.Version = "1.27.0"
				shoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.24.2")}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Kubernetes.Version = "1.28.0"

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers[0].kubernetes.version"),
					"Detail": Equal("worker group kubernetes version must be at most three minor versions behind control plane version"),
				}))))
			})

			It("should allow to skip minor versions during worker pool kubernetes version upgrade", func() {
				shoot.Spec.Kubernetes.Version = "1.28.0"
				shoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.25.2")}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.27.0")}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			It("should prevent skipping minor versions during Kubernetes version upgrades in worker pools when the update strategy is set to AutoInPlaceUpdate or ManualInPlaceUpdate", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))

				shoot.Spec.Kubernetes.Version = "1.28.0"
				shoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.25.2")}
				shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.27.0")}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers[0].kubernetes.version"),
					"Detail": Equal("kubernetes version upgrade cannot skip a minor version"),
				}))))
			})

			It("should allow to set worker pool kubernetes version to nil with one minor difference", func() {
				shoot.Spec.Kubernetes.Version = "1.25.0"
				shoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.24.2")}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: nil}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			It("should allow to set worker pool kubernetes version to nil with more than one minor difference", func() {
				shoot.Spec.Kubernetes.Version = "1.28.0"
				shoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.25.2")}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: nil}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})
		})

		Context("networking section", func() {
			Context("Workerless Shoots", func() {
				It("should forbid setting networking.type, networking.providerConfig, networking.pods, networking.nodes", func() {
					shoot.Spec.Provider.Workers = nil
					shoot.Spec.SecretBindingName = nil
					shoot.Spec.Addons = nil
					shoot.Spec.Kubernetes.KubeControllerManager = nil
					shoot.Spec.Networking = &core.Networking{
						Type: new("some-type"),
						ProviderConfig: &runtime.RawExtension{
							Raw: []byte("foo"),
						},
						Pods:       new("0.0.0.0/0"),
						Nodes:      new("0.0.0.0/0"),
						Services:   new("0.0.0.0/0"),
						IPFamilies: []core.IPFamily{core.IPFamilyIPv4},
					}

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.networking.type"),
						"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.networking.providerConfig"),
						"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.networking.pods"),
						"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.networking.nodes"),
						"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
					}))
				})
			})

			It("should forbid empty Network configuration if shoot is having workers", func() {
				shoot.Spec.Networking = nil

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("spec.networking"),
					"Detail": ContainSubstring("networking should not be nil for a Shoot with workers"),
				}))))
			})

			It("should forbid not specifying a networking type", func() {
				shoot.Spec.Networking.Type = new("")

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.networking.type"),
				}))))
			})

			It("should forbid specifying a networking type with invalid characters", func() {
				shoot.Spec.Networking.Type = new("$/()[]{}")

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.networking.type"),
				}))))
			})

			It("should forbid specifying a very long networking type", func() {
				shoot.Spec.Networking.Type = new("my-extremely-long-networking-type-that-exceeds-the-maximum-length")

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.networking.type"),
				}))))
			})

			It("should forbid changing the networking type", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Networking.Type = new("some-other-type")

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.networking.type"),
				}))))
			})

			It("should allow increasing the networking nodes range", func() {
				shoot.Spec.Networking.Nodes = new("10.181.0.0/18")
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Networking.Nodes = new("10.181.0.0/16")

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should forbid specifying unsupported IP family", func() {
				shoot.Spec.Networking.IPFamilies = []core.IPFamily{"IPv5"}

				errorList := ValidateShoot(shoot)
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("spec.networking.ipFamilies[0]"),
				}))))
			})

			Context("IPv4", func() {
				It("should allow valid networking configuration", func() {
					shoot.Spec.Networking.Nodes = new("10.250.0.0/16")
					shoot.Spec.Networking.Services = new("100.64.0.0/13")
					shoot.Spec.Networking.Pods = new("100.96.0.0/11")

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(BeEmpty())
				})

				It("should forbid invalid network CIDRs", func() {
					invalidCIDR := "invalid-cidr"

					shoot.Spec.Networking.Nodes = &invalidCIDR
					shoot.Spec.Networking.Services = &invalidCIDR
					shoot.Spec.Networking.Pods = &invalidCIDR

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.nodes"),
						"Detail": ContainSubstring("invalid CIDR address"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.pods"),
						"Detail": ContainSubstring("invalid CIDR address"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.services"),
						"Detail": ContainSubstring("invalid CIDR address"),
					}))
				})

				It("should forbid IPv6 CIDRs with IPv4 IP family", func() {
					shoot.Spec.Networking.Pods = new("2001:db8:1::/48")
					shoot.Spec.Networking.Nodes = new("2001:db8:2::/48")
					shoot.Spec.Networking.Services = new("2001:db8:3::/48")

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.nodes"),
						"Detail": ContainSubstring("must be a valid IPv4 address"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.pods"),
						"Detail": ContainSubstring("must be a valid IPv4 address"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.services"),
						"Detail": ContainSubstring("must be a valid IPv4 address"),
					}))
				})

				It("should forbid non canonical CIDRs", func() {
					shoot.Spec.Networking.Nodes = new("10.250.0.3/16")
					shoot.Spec.Networking.Services = new("100.64.0.5/13")
					shoot.Spec.Networking.Pods = new("100.96.0.4/11")

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.nodes"),
						"Detail": Equal("must be valid canonical CIDR"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.pods"),
						"Detail": Equal("must be valid canonical CIDR"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.services"),
						"Detail": Equal("must be valid canonical CIDR"),
					}))
				})
			})

			Context("IPv6", func() {
				BeforeEach(func() {
					shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
					shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}
				})

				It("should allow valid networking configuration", func() {
					shoot.Spec.Networking.Pods = new("2001:db8:1::/48")
					shoot.Spec.Networking.Nodes = new("2001:db8:2::/48")
					shoot.Spec.Networking.Services = new("2001:db8:3::/48")

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(BeEmpty())
				})

				It("should forbid invalid network CIDRs", func() {
					invalidCIDR := "invalid-cidr"

					shoot.Spec.Networking.Nodes = &invalidCIDR
					shoot.Spec.Networking.Services = &invalidCIDR
					shoot.Spec.Networking.Pods = &invalidCIDR

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.nodes"),
						"Detail": ContainSubstring("invalid CIDR address"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.pods"),
						"Detail": ContainSubstring("invalid CIDR address"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.services"),
						"Detail": ContainSubstring("invalid CIDR address"),
					}))
				})

				It("should forbid IPv4 CIDRs with IPv6 IP family", func() {
					shoot.Spec.Networking.Nodes = new("10.250.0.0/16")
					shoot.Spec.Networking.Services = new("100.64.0.0/13")
					shoot.Spec.Networking.Pods = new("100.96.0.0/11")

					errorList := ValidateShoot(shoot)
					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.nodes"),
						"Detail": ContainSubstring("must be a valid IPv6 address"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.pods"),
						"Detail": ContainSubstring("must be a valid IPv6 address"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.services"),
						"Detail": ContainSubstring("must be a valid IPv6 address"),
					}))
				})

				It("should forbid non canonical CIDRs", func() {
					shoot.Spec.Networking.Pods = new("2001:db8:1::1/48")
					shoot.Spec.Networking.Nodes = new("2001:db8:2::2/48")
					shoot.Spec.Networking.Services = new("2001:db8:3::3/48")

					errorList := ValidateShoot(shoot)

					Expect(errorList).To(ConsistOfFields(Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.nodes"),
						"Detail": Equal("must be valid canonical CIDR"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.pods"),
						"Detail": Equal("must be valid canonical CIDR"),
					}, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.networking.services"),
						"Detail": Equal("must be valid canonical CIDR"),
					}))
				})
			})

			It("should allow updating ipfamilies from IPv4 to dual-stack [IPv4, IPv6]", func() {
				shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
				shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4, core.IPFamilyIPv6}

				errorList := ValidateShootUpdate(newShoot, shoot)
				Expect(errorList).To(BeEmpty())
			})
			It("should forbid changing ipfamilies from IPv6 to dual-stack [IPv6, IPv4]", func() {
				shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
				shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6, core.IPFamilyIPv4}
				errorList := ValidateShootUpdate(newShoot, shoot)
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.networking.ipFamilies"),
					"Detail": Equal("unsupported IP family update: oldIPFamilies=[IPv6], newIPFamilies=[IPv6 IPv4]"),
				}))))
			})
			It("should forbid changing ipfamilies from single-stack IPv4 to dual-stack [IPv6, IPv4]", func() {
				shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
				shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4}
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6, core.IPFamilyIPv4}
				errorList := ValidateShootUpdate(newShoot, shoot)
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.networking.ipFamilies"),
					"Detail": Equal("unsupported IP family update: oldIPFamilies=[IPv4], newIPFamilies=[IPv6 IPv4]"),
				}))))
			})
			It("should forbid changing ipfamilies from dual-stack [IPv4, IPv6] to single-stack [IPv6]", func() {
				shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
				shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4, core.IPFamilyIPv6}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}
				errorList := ValidateShootUpdate(newShoot, shoot)
				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.networking.ipFamilies"),
					"Detail": Equal("unsupported IP family update: oldIPFamilies=[IPv4 IPv6], newIPFamilies=[IPv6]"),
				}))))
			})
			It("should allow changing ipfamilies from dual-stack [IPv4, IPv6] to single-stack [IPv4]", func() {
				shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4, core.IPFamilyIPv6}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv4}
				errorList := ValidateShootUpdate(newShoot, shoot)
				Expect(errorList).To(BeEmpty())
			})
		})

		Context("dual-stack", func() {
			BeforeEach(func() {
				shoot.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = nil
				shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6, core.IPFamilyIPv4}
			})

			It("should allow IPv4 networking configuration", func() {
				shoot.Spec.Networking.Nodes = new("10.250.0.0/16")
				shoot.Spec.Networking.Services = new("100.64.0.0/13")
				shoot.Spec.Networking.Pods = new("100.96.0.0/11")
				errorList := ValidateShoot(shoot)
				Expect(errorList).To(BeEmpty())
			})
		})

		Context("maintenance section", func() {
			It("should forbid invalid formats for the time window begin and end values", func() {
				shoot.Spec.Maintenance.TimeWindow.Begin = "invalidformat"
				shoot.Spec.Maintenance.TimeWindow.End = "invalidformat"

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.maintenance.timeWindow.begin/end"),
				}))))
			})

			It("should forbid time windows greater than 6 hours", func() {
				shoot.Spec.Maintenance.TimeWindow.Begin = "145000+0100"
				shoot.Spec.Maintenance.TimeWindow.End = "215000+0100"

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.maintenance.timeWindow"),
				}))))
			})

			It("should forbid time windows smaller than 30 minutes", func() {
				shoot.Spec.Maintenance.TimeWindow.Begin = "225000+0100"
				shoot.Spec.Maintenance.TimeWindow.End = "231000+0100"

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.maintenance.timeWindow"),
				}))))
			})

			It("should allow time windows which overlap over two days", func() {
				shoot.Spec.Maintenance.TimeWindow.Begin = "230000+0100"
				shoot.Spec.Maintenance.TimeWindow.End = "010000+0100"

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(BeEmpty())
			})

			It("should not allow setting machineImageVersion for autoUpdate if it's a workerless Shoot", func() {
				shoot.Spec.Provider.Workers = nil
				shoot.Spec.Maintenance.AutoUpdate.MachineImageVersion = new(true)

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.maintenance.autoUpdate.machineImageVersion"),
					"Detail": ContainSubstring("this field should not be set for workerless Shoot cluster"),
				}))))
			})

			DescribeTable("observability credentials auto-rotation period", func(rotationPeriod *metav1.Duration, isAllowed bool) {
				shoot.Spec.Maintenance.AutoRotation = &core.MaintenanceAutoRotation{
					Credentials: &core.MaintenanceCredentialsAutoRotation{
						Observability: &core.MaintenanceRotationConfig{
							RotationPeriod: rotationPeriod,
						},
					},
				}

				errorList := ValidateShoot(shoot)

				if isAllowed {
					Expect(errorList).To(BeEmpty())
				} else {
					Expect(errorList).To(ContainElements(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":     Equal(field.ErrorTypeInvalid),
							"Field":    Equal("spec.maintenance.autoRotation.credentials.observability.rotationPeriod"),
							"Detail":   ContainSubstring("value must be either 0 to disable rotation or between 30m and 90d"),
							"BadValue": Equal(rotationPeriod.Duration.String()),
						}))))
				}
			},
				Entry("should pass when autoRotation is nil", nil, true),
				Entry("should pass when rotationPeriod is nil", nil, true),
				Entry("should pass when autoRotation is between 30m and 90d", &metav1.Duration{Duration: 64 * 24 * time.Hour}, true),
				Entry("should pass when autoRotation is 0", &metav1.Duration{Duration: 0}, true),
				Entry("should fail when autoRotation is below 30m", &metav1.Duration{Duration: 16 * time.Minute}, false),
				Entry("should fail when autoRotation is above 90d", &metav1.Duration{Duration: 128 * 24 * time.Hour}, false),
				Entry("should fail when autoRotation is a negative duration", &metav1.Duration{Duration: -64 * 24 * time.Hour}, false),
			)

			DescribeTable("sshKeypair auto-rotation period", func(rotationPeriod *metav1.Duration, isAllowed bool) {
				shoot.Spec.Maintenance.AutoRotation = &core.MaintenanceAutoRotation{
					Credentials: &core.MaintenanceCredentialsAutoRotation{
						SSHKeypair: &core.MaintenanceRotationConfig{
							RotationPeriod: rotationPeriod,
						},
					},
				}

				errorList := ValidateShoot(shoot)

				if isAllowed {
					Expect(errorList).To(BeEmpty())
				} else {
					Expect(errorList).To(ContainElements(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":     Equal(field.ErrorTypeInvalid),
							"Field":    Equal("spec.maintenance.autoRotation.credentials.sshKeypair.rotationPeriod"),
							"Detail":   ContainSubstring("value must be either 0 to disable rotation or between 30m and 90d"),
							"BadValue": Equal(rotationPeriod.Duration.String()),
						}))))
				}
			},
				Entry("should pass when autoRotation is nil", nil, true),
				Entry("should pass when rotationPeriod is nil", nil, true),
				Entry("should pass when autoRotation is between 30m and 90d", &metav1.Duration{Duration: 64 * 24 * time.Hour}, true),
				Entry("should pass when autoRotation is 0", &metav1.Duration{Duration: 0}, true),
				Entry("should fail when autoRotation is below 30m", &metav1.Duration{Duration: 16 * time.Minute}, false),
				Entry("should fail when autoRotation is above 90d", &metav1.Duration{Duration: 128 * 24 * time.Hour}, false),
				Entry("should fail when autoRotation is a negative duration", &metav1.Duration{Duration: -64 * 24 * time.Hour}, false),
			)

			It("should not allow setting sshKeypair for autoRotation if it's a workerless Shoot", func() {
				shoot.Spec.Provider.Workers = nil
				shoot.Spec.Maintenance.AutoRotation = &core.MaintenanceAutoRotation{
					Credentials: &core.MaintenanceCredentialsAutoRotation{
						SSHKeypair: &core.MaintenanceRotationConfig{},
					},
				}

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ContainElements(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.maintenance.autoRotation.credentials.sshKeypair"),
					"Detail": ContainSubstring("this field should not be set for workerless Shoot cluster"),
				}))))
			})

			DescribeTable("etcdEncryptionKey auto-rotation period", func(rotationPeriod *metav1.Duration, isAllowed bool) {
				shoot.Spec.Maintenance.AutoRotation = &core.MaintenanceAutoRotation{
					Credentials: &core.MaintenanceCredentialsAutoRotation{
						ETCDEncryptionKey: &core.MaintenanceRotationConfig{
							RotationPeriod: rotationPeriod,
						},
					},
				}

				errorList := ValidateShoot(shoot)

				if isAllowed {
					Expect(errorList).To(BeEmpty())
				} else {
					Expect(errorList).To(ContainElements(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":     Equal(field.ErrorTypeInvalid),
							"Field":    Equal("spec.maintenance.autoRotation.credentials.etcdEncryptionKey.rotationPeriod"),
							"Detail":   ContainSubstring("value must be either 0 to disable rotation or between 30m and 90d"),
							"BadValue": Equal(rotationPeriod.Duration.String()),
						}))))
				}
			},
				Entry("should pass when autoRotation is nil", nil, true),
				Entry("should pass when rotationPeriod is nil", nil, true),
				Entry("should pass when autoRotation is between 30m and 90d", &metav1.Duration{Duration: 64 * 24 * time.Hour}, true),
				Entry("should pass when autoRotation is 0", &metav1.Duration{Duration: 0}, true),
				Entry("should fail when autoRotation is below 30m", &metav1.Duration{Duration: 16 * time.Minute}, false),
				Entry("should fail when autoRotation is above 90d", &metav1.Duration{Duration: 128 * 24 * time.Hour}, false),
				Entry("should fail when autoRotation is a negative duration", &metav1.Duration{Duration: -64 * 24 * time.Hour}, false),
			)
		})

		It("should forbid updating the spec for shoots with deletion timestamp", func() {
			newShoot := prepareShootForUpdate(shoot)
			deletionTimestamp := metav1.NewTime(time.Now())
			shoot.DeletionTimestamp = &deletionTimestamp
			newShoot.DeletionTimestamp = &deletionTimestamp
			newShoot.Spec.Maintenance.AutoUpdate.KubernetesVersion = false

			errorList := ValidateShootUpdate(newShoot, shoot)

			Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeForbidden),
				"Field":  Equal("spec"),
				"Detail": Equal("cannot update shoot spec if deletion timestamp is set. Requested changes: Maintenance.AutoUpdate.KubernetesVersion: false != true"),
			}))))
		})

		It("should allow updating the metadata for shoots with deletion timestamp", func() {
			newShoot := prepareShootForUpdate(shoot)
			deletionTimestamp := metav1.NewTime(time.Now())
			shoot.DeletionTimestamp = &deletionTimestamp
			newShoot.DeletionTimestamp = &deletionTimestamp
			newShoot.Labels = map[string]string{
				"new-key": "new-value",
			}

			errorList := ValidateShootUpdate(newShoot, shoot)

			Expect(errorList).To(BeEmpty())
		})

		Describe("#ValidateSystemComponents", func() {
			DescribeTable("validate system components",
				func(systemComponents *core.SystemComponents, workerlessShoot bool, matcher gomegatypes.GomegaMatcher) {
					Expect(ValidateSystemComponents(systemComponents, nil, workerlessShoot)).To(matcher)
				},
				Entry("no system components", nil, false, BeEmpty()),
				Entry("no system components Workerless Shoot", nil, false, BeEmpty()),
				Entry("system components Workerless Shoot", &core.SystemComponents{}, true, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Detail": ContainSubstring("this field should not be set for workerless Shoot clusters"),
				})))),
				Entry("empty system components", &core.SystemComponents{}, false, BeEmpty()),
				Entry("empty core dns", &core.SystemComponents{CoreDNS: &core.CoreDNS{}}, false, BeEmpty()),
				Entry("horizontal core dns autoscaler", &core.SystemComponents{CoreDNS: &core.CoreDNS{Autoscaling: &core.CoreDNSAutoscaling{Mode: core.CoreDNSAutoscalingModeHorizontal}}}, false, BeEmpty()),
				Entry("cluster proportional core dns autoscaler", &core.SystemComponents{CoreDNS: &core.CoreDNS{Autoscaling: &core.CoreDNSAutoscaling{Mode: core.CoreDNSAutoscalingModeHorizontal}}}, false, BeEmpty()),
				Entry("incorrect core dns autoscaler", &core.SystemComponents{CoreDNS: &core.CoreDNS{Autoscaling: &core.CoreDNSAutoscaling{Mode: "dummy"}}}, false, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type": Equal(field.ErrorTypeNotSupported),
				})))),
			)
		})

		Describe("#ValidateCoreDNSRewritingCommonSuffixes", func() {
			DescribeTable("validate core dns rewriting common suffixes",
				func(commonSuffixes []string, matcher gomegatypes.GomegaMatcher) {
					Expect(ValidateCoreDNSRewritingCommonSuffixes(commonSuffixes, nil)).To(matcher)
				},
				Entry("should allow no common suffixes", nil, BeEmpty()),
				Entry("should allow empty common suffixes", []string{}, BeEmpty()),
				Entry("should allow normal common suffixes", []string{"gardener.cloud", "github.com", ".example.com"}, BeEmpty()),
				Entry("should not allow too few dots", []string{"foo", "foo.bar"}, ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":     Equal(field.ErrorTypeInvalid),
						"BadValue": Equal("foo"),
						"Detail":   ContainSubstring("must contain at least one non-leading dot"),
					})),
				)),
				Entry("should not allow duplicate entries", []string{"foo.bar.", ".foo.bar."}, ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":     Equal(field.ErrorTypeDuplicate),
						"BadValue": Equal("foo.bar."),
					})),
				)),
				Entry("should not allow extremely long domains", []string{"extremely-long-domain-name-with-repeating-subdomains.extremely-long-domain-name-with-repeating-subdomains.extremely-long-domain-name-with-repeating-subdomains.extremely-long-domain-name-with-repeating-subdomains.extremely-long-domain-name-with-repeating-subdomains.bar"}, ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Detail": ContainSubstring("must be a valid DNS subdomain"),
					})),
				)),
				Entry("should not allow invalid characters", []string{"foo/$()[]{}.bar"}, ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Detail": ContainSubstring("must be a valid DNS subdomain"),
					})),
				)),
			)
		})

		Context("operation validation", func() {
			It("should do nothing if the operation annotation is not set", func() {
				Expect(ValidateShoot(shoot)).To(BeEmpty())
			})

			DescribeTable("allow specifying some operation annotations",
				func(key, value string) {
					shoot.Status.LastOperation = &core.LastOperation{Type: core.LastOperationTypeCreate, State: core.LastOperationStateSucceeded}
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, key, value)
					Expect(ValidateShoot(shoot)).To(BeEmpty())
				},

				Entry("gardener.cloud/operation=rotate-credentials-start-without-workers-rollout", "gardener.cloud/operation", "rotate-credentials-start-without-workers-rollout"),
				Entry("gardener.cloud/operation=rotate-ca-start-without-workers-rollout", "gardener.cloud/operation", "rotate-ca-start-without-workers-rollout"),
				Entry("gardener.cloud/operation=rotate-serviceaccount-key-start-without-workers-rollout", "gardener.cloud/operation", "rotate-serviceaccount-key-start-without-workers-rollout"),
				Entry("maintenance.gardener.cloud/operation=rotate-credentials-start-without-workers-rollout", "maintenance.gardener.cloud/operation", "rotate-credentials-start-without-workers-rollout"),
				Entry("maintenance.gardener.cloud/operation=rotate-ca-start-without-workers-rollout", "maintenance.gardener.cloud/operation", "rotate-ca-start-without-workers-rollout"),
				Entry("maintenance.gardener.cloud/operation=rotate-serviceaccount-key-start-without-workers-rollout", "maintenance.gardener.cloud/operation", "rotate-serviceaccount-key-start-without-workers-rollout"),
			)

			DescribeTable("validate specifying valid rollout worker operation annotations",
				func(key, value string) {
					shoot.Spec.Provider.Workers = []core.Worker{
						{
							Name: "worker-1",
							Machine: core.Machine{
								Type: "xlarge",
								Image: &core.ShootMachineImage{
									Name:    "image-name",
									Version: "1.0.0",
								},
							},
							Maximum:  1,
							Minimum:  0,
							MaxSurge: &maxSurge,
						},
						{
							Name: "worker-2",
							Machine: core.Machine{
								Type: "xlarge",
								Image: &core.ShootMachineImage{
									Name:    "image-name",
									Version: "1.0.0",
								},
							},
							Maximum:  1,
							Minimum:  0,
							MaxSurge: &maxSurge,
						},
					}

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, key, value)
					Expect(ValidateShoot(shoot)).To(BeEmpty())
				},

				Entry("gardener.cloud/operation=rollout-workers=worker-1", "gardener.cloud/operation", "rollout-workers=worker-1"),
				Entry("gardener.cloud/operation=rollout-workers=worker-2", "gardener.cloud/operation", "rollout-workers=worker-2"),
				Entry("gardener.cloud/operation=rollout-workers=worker-1,worker-2", "gardener.cloud/operation", "rollout-workers=worker-1,worker-2"),
				Entry("gardener.cloud/operation=rollout-workers=worker-2,worker-1", "gardener.cloud/operation", "rollout-workers=worker-2,worker-1"),
				Entry("gardener.cloud/operation=rollout-workers=*", "gardener.cloud/operation", "rollout-workers=*"),
			)

			DescribeTable("validate specifying bad rollout worker operation annotations",
				func(key, value string) {
					shoot.Spec.Provider.Workers = []core.Worker{
						{
							Name: "worker-1",
							Machine: core.Machine{
								Type: "xlarge",
							},
							Maximum: 1,
							Minimum: 0,
						},
						{
							Name: "worker-2",
							Machine: core.Machine{
								Type: "xlarge",
							},
							Maximum: 1,
							Minimum: 0,
						},
					}

					matcher := ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal(fmt.Sprintf("metadata.annotations[%s]", key)),
						"Detail": ContainSubstring(("worker pool name unknown-worker does not exist")),
					})))

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, key, value)
					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("gardener.cloud/operation=rollout-workers=unknown-worker", "gardener.cloud/operation", "rollout-workers=unknown-worker"),
			)

			DescribeTable("validate specifying '*' alongside other worker names in rollout worker operation annotations",
				func(key, value string) {
					shoot.Spec.Provider.Workers = []core.Worker{
						{
							Name: "worker-1",
							Machine: core.Machine{
								Type: "xlarge",
							},
							Maximum: 1,
							Minimum: 0,
						},
						{
							Name: "worker-2",
							Machine: core.Machine{
								Type: "xlarge",
							},
							Maximum: 1,
							Minimum: 0,
						},
					}

					matcher := ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal(fmt.Sprintf("metadata.annotations[%s]", key)),
						"Detail": ContainSubstring(("if '*' is provided, no other pool names are allowed")),
					})))

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, key, value)
					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("gardener.cloud/operation=rollout-workers=*,worker-1", "gardener.cloud/operation", "rollout-workers=*,worker-1"),
				Entry("gardener.cloud/operation=rollout-workers=worker-1,*", "gardener.cloud/operation", "rollout-workers=worker-1,*"),
				Entry("gardener.cloud/operation=rollout-workers=worker-1,*,worker-2", "gardener.cloud/operation", "rollout-workers=worker-1,*,worker-2"),
			)

			DescribeTable("validate specifying a rollout for a worker with an `inPlaceUpdate` strategy",
				func(key, value string) {
					shoot.Spec.Provider.Workers = []core.Worker{
						{
							Name: "worker-1",
							Machine: core.Machine{
								Type: "xlarge",
							},
							Maximum:        1,
							Minimum:        0,
							UpdateStrategy: new(core.AutoInPlaceUpdate),
						},
						{
							Name: "worker-2",
							Machine: core.Machine{
								Type: "xlarge",
							},
							Maximum:        1,
							Minimum:        0,
							UpdateStrategy: new(core.ManualInPlaceUpdate),
						},
					}

					matcher := ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal(fmt.Sprintf("metadata.annotations[%s]", key)),
						"Detail": ContainSubstring(("using in-place update strategy; manual worker pool rollout is not supported for such pools")),
					})))

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, key, value)
					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("gardener.cloud/operation=rollout-workers=worker-1", "gardener.cloud/operation", "rollout-workers=worker-1"),
				Entry("gardener.cloud/operation=rollout-workers=worker-2", "gardener.cloud/operation", "rollout-workers=worker-2"),
			)

			DescribeTable("starting rotation of all credentials",
				func(allowed bool, status core.ShootStatus) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-credentials-start")
					shoot.Status = status

					matcher := BeEmpty()
					if !allowed {
						matcher = ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeForbidden),
							"Field": Equal("metadata.annotations[gardener.cloud/operation]"),
						})))
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("shoot was never created successfully", false, core.ShootStatus{}),
				Entry("shoot is still being created", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateProcessing,
					},
				}),
				Entry("shoot was created successfully", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateSucceeded,
					},
				}),
				Entry("shoot is in reconciliation phase", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
				}),
				Entry("shoot is in deletion phase", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeDelete,
					},
				}),
				Entry("shoot is in migration phase", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeMigrate,
					},
				}),
				Entry("shoot is in restoration phase", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeRestore,
					},
				}),
				Entry("shoot was restored successfully", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeRestore,
						State: core.LastOperationStateSucceeded,
					},
				}),
				Entry("ca rotation phase is preparing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("sa rotation phase is preparing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("etcd key rotation phase is preparing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("ca rotation phase is prepared", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("sa rotation phase is prepared", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("etcd key rotation phase is prepared", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("ca rotation phase is completing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("sa rotation phase is completing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("etcd key rotation phase is completing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("ca rotation phase is completed", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
				Entry("sa rotation phase is completed", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
				Entry("etcd key rotation phase is completed", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
				Entry("when shoot spec encrypted resources and status encrypted resources are not equal", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						EncryptionAtRest: &core.EncryptionAtRest{
							Resources: []string{"configmaps"},
						},
					},
				}),
				Entry("when AutoInPlaceUpdate workers rollout is pending", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					InPlaceUpdates: &core.InPlaceUpdatesStatus{
						PendingWorkerUpdates: &core.PendingWorkerUpdates{
							AutoInPlaceUpdate: []string{"worker-1"},
						},
					},
				}),
				Entry("when ManualInPlaceUpdate workers rollout is pending", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					InPlaceUpdates: &core.InPlaceUpdatesStatus{
						PendingWorkerUpdates: &core.PendingWorkerUpdates{
							ManualInPlaceUpdate: []string{"worker-1"},
						},
					},
				}),
			)

			DescribeTable("completing rotation of all credentials",
				func(allowed bool, status core.ShootStatus) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "rotate-credentials-complete")
					status.Credentials.Rotation.SSHKeypair = &core.ShootSSHKeypairRotation{Phase: new(core.RotationPrepared)}
					shoot.Status = status

					matcher := BeEmpty()
					if !allowed {
						matcher = ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeForbidden),
							"Field": Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
						})))
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("ca rotation phase is preparing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPreparing,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("sa rotation phase is preparing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPreparing,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("etcd key rotation phase is preparing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("all rotation phases are prepared", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("ca rotation phase is completing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationCompleting,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("sa rotation phase is completing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationCompleting,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("etcd key rotation phase is completing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("ca rotation phase is completed", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationCompleted,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("sa rotation phase is completed", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationCompleted,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("etcd key rotation phase is completed", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
			)

			DescribeTable("starting CA rotation",
				func(allowed bool, status core.ShootStatus) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "rotate-ca-start")
					shoot.Status = status

					matcher := BeEmpty()
					if !allowed {
						matcher = ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeForbidden),
							"Field": Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
						})))
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("shoot was never created successfully", false, core.ShootStatus{}),
				Entry("shoot is still being created", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateProcessing,
					},
				}),
				Entry("shoot was created successfully", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateSucceeded,
					},
				}),
				Entry("shoot is in reconciliation phase", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
				}),
				Entry("shoot is in deletion phase", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeDelete,
					},
				}),
				Entry("shoot is in migration phase", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeMigrate,
					},
				}),
				Entry("shoot is in restoration phase", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeRestore,
					},
				}),
				Entry("shoot was restored successfully", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeRestore,
						State: core.LastOperationStateSucceeded,
					},
				}),
				Entry("ca rotation phase is preparing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("ca rotation phase is prepared", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("ca rotation phase is completing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("ca rotation phase is completed", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
				Entry("when AutoInPlaceUpdate workers rollout is pending", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					InPlaceUpdates: &core.InPlaceUpdatesStatus{
						PendingWorkerUpdates: &core.PendingWorkerUpdates{
							AutoInPlaceUpdate: []string{"worker-1"},
						},
					},
				}),
				Entry("when ManualInPlaceUpdate workers rollout is pending", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					InPlaceUpdates: &core.InPlaceUpdatesStatus{
						PendingWorkerUpdates: &core.PendingWorkerUpdates{
							ManualInPlaceUpdate: []string{"worker-1"},
						},
					},
				}),
			)

			DescribeTable("completing CA rotation",
				func(allowed bool, status core.ShootStatus) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-ca-complete")
					shoot.Status = status

					matcher := BeEmpty()
					if !allowed {
						matcher = ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeForbidden),
							"Field": Equal("metadata.annotations[gardener.cloud/operation]"),
						})))
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("ca rotation phase is preparing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("ca rotation phase is prepared", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("ca rotation phase is completing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("ca rotation phase is completed", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
			)

			DescribeTable("starting service account key rotation",
				func(allowed bool, status core.ShootStatus) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-serviceaccount-key-start")
					shoot.Status = status

					matcher := BeEmpty()
					if !allowed {
						matcher = ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeForbidden),
							"Field": Equal("metadata.annotations[gardener.cloud/operation]"),
						})))
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("shoot was never created successfully", false, core.ShootStatus{}),
				Entry("shoot is still being created", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateProcessing,
					},
				}),
				Entry("shoot was created successfully", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateSucceeded,
					},
				}),
				Entry("shoot is in reconciliation phase", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
				}),
				Entry("shoot is in deletion phase", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeDelete,
					},
				}),
				Entry("shoot is in migration phase", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeMigrate,
					},
				}),
				Entry("shoot is in restoration phase", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeRestore,
					},
				}),
				Entry("shoot was restored successfully", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeRestore,
						State: core.LastOperationStateSucceeded,
					},
				}),
				Entry("rotation phase is preparing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("rotation phase is prepared", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("rotation phase is completing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("rotation phase is completed", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
				Entry("when AutoInPlaceUpdate workers rollout is pending", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					InPlaceUpdates: &core.InPlaceUpdatesStatus{
						PendingWorkerUpdates: &core.PendingWorkerUpdates{
							AutoInPlaceUpdate: []string{"worker-1"},
						},
					},
				}),
				Entry("when ManualInPlaceUpdate workers rollout is pending", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					InPlaceUpdates: &core.InPlaceUpdatesStatus{
						PendingWorkerUpdates: &core.PendingWorkerUpdates{
							ManualInPlaceUpdate: []string{"worker-1"},
						},
					},
				}),
			)

			DescribeTable("completing service account key rotation",
				func(allowed bool, status core.ShootStatus) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "rotate-serviceaccount-key-complete")
					shoot.Status = status

					matcher := BeEmpty()
					if !allowed {
						matcher = ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeForbidden),
							"Field": Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
						})))
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("rotation phase is preparing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("rotation phase is prepared", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("rotation phase is completing", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("rotation phase is completed", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
			)

			It("should allow to complete credentials rotation when etcd rotation is not prepared and k8s version is >= 1.34", func() {
				shoot.Spec.Kubernetes.Version = "1.34.0"
				shoot.Spec.CloudProfileName = nil
				shoot.Spec.CloudProfile = &core.CloudProfileReference{
					Kind: "CloudProfile",
					Name: "my-profile",
				}
				shoot.Spec.SecretBindingName = nil
				shoot.Spec.CredentialsBindingName = new("creds")
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-credentials-complete")
				shoot.Status = core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationPrepared,
							},
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPrepared,
							},
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleted,
							},
							SSHKeypair: &core.ShootSSHKeypairRotation{
								Phase: new(core.RotationPrepared),
							},
						},
					},
				}

				Expect(ValidateShoot(shoot)).To(BeEmpty())
			})

			It("should forbid setting rotate-etcd-encryption-key-start annotation when k8s version is >= v1.34", func() {
				shoot.Spec.Kubernetes.Version = "1.34.0"
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-etcd-encryption-key-start")
				Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
					"Detail": Equal("for Kubernetes versions >= 1.34, operation 'rotate-etcd-encryption-key-start' is no longer supported, please use 'rotate-etcd-encryption-key' instead, which performs a complete etcd encryption key rotation"),
				}))))
			})

			It("should forbid setting rotate-etcd-encryption-key-complete annotation when k8s version is >= v1.34", func() {
				shoot.Spec.Kubernetes.Version = "1.34.0"
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-etcd-encryption-key-complete")
				Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
					"Detail": Equal("for Kubernetes versions >= 1.34, operation 'rotate-etcd-encryption-key-complete' is no longer supported, please use 'rotate-etcd-encryption-key' instead, which performs a complete etcd encryption key rotation"),
				}))))
			})

			DescribeTable("starting ETCD encryption key rotation with automatic completion",
				func(allowed bool, encryptionResources []string, status core.ShootStatus) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "rotate-etcd-encryption-key")
					if encryptionResources != nil {
						shoot.Spec.Kubernetes.KubeAPIServer = &core.KubeAPIServerConfig{
							EncryptionConfig: &core.EncryptionConfig{
								Resources: encryptionResources,
							},
						}
					}
					shoot.Status = status

					matcher := BeEmpty()
					if !allowed {
						matcher = ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeForbidden),
							"Field": Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
						})))
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("shoot was never created successfully", false, nil, core.ShootStatus{}),
				Entry("shoot is still being created", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateProcessing,
					},
				}),
				Entry("shoot was created successfully", true, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateSucceeded,
					},
				}),
				Entry("shoot is in reconciliation phase", true, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
				}),
				Entry("shoot is in deletion phase", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeDelete,
					},
				}),
				Entry("shoot is in migration phase", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeMigrate,
					},
				}),
				Entry("shoot is in restoration phase", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeRestore,
					},
				}),
				Entry("shoot was restored successfully", true, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeRestore,
						State: core.LastOperationStateSucceeded,
					},
				}),
				Entry("rotation phase is prepare", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("rotation phase is prepared", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("rotation phase is complete", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("rotation phase is completed", true, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
				Entry("when shoot spec encrypted resources and status encrypted resources are not equal", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						EncryptionAtRest: &core.EncryptionAtRest{
							Resources: []string{"configmaps"},
						},
					},
				}),
				Entry("when shoot spec encrypted resources and status encrypted resources are not equal", false,
					[]string{"pods"}, core.ShootStatus{
						LastOperation: &core.LastOperation{
							Type: core.LastOperationTypeReconcile,
						},
						Credentials: &core.ShootCredentials{
							EncryptionAtRest: &core.EncryptionAtRest{
								Resources: []string{"configmaps"},
							},
						},
					}),
				Entry("when shoot spec encrypted resources and status encrypted resources are equal", true,
					[]string{"configmaps"}, core.ShootStatus{
						LastOperation: &core.LastOperation{
							Type: core.LastOperationTypeReconcile,
						},
						Credentials: &core.ShootCredentials{
							EncryptionAtRest: &core.EncryptionAtRest{
								Resources: []string{"configmaps"},
							},
						},
					}),
				Entry("when shoot spec encrypted resources and status encrypted resources are equal", true,
					[]string{"configmaps"}, core.ShootStatus{
						LastOperation: &core.LastOperation{
							Type: core.LastOperationTypeReconcile,
						},
						Credentials: &core.ShootCredentials{
							EncryptionAtRest: &core.EncryptionAtRest{
								Resources: []string{"configmaps."},
							},
						},
					}),
			)

			DescribeTable("starting ETCD encryption key rotation",
				func(allowed bool, encryptionResources []string, status core.ShootStatus) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "rotate-etcd-encryption-key-start")
					if encryptionResources != nil {
						shoot.Spec.Kubernetes.KubeAPIServer = &core.KubeAPIServerConfig{
							EncryptionConfig: &core.EncryptionConfig{
								Resources: encryptionResources,
							},
						}
					}
					shoot.Status = status

					matcher := BeEmpty()
					if !allowed {
						matcher = ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeForbidden),
							"Field": Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
						})))
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("shoot was never created successfully", false, nil, core.ShootStatus{}),
				Entry("shoot is still being created", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateProcessing,
					},
				}),
				Entry("shoot was created successfully", true, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateSucceeded,
					},
				}),
				Entry("shoot is in reconciliation phase", true, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
				}),
				Entry("shoot is in deletion phase", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeDelete,
					},
				}),
				Entry("shoot is in migration phase", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeMigrate,
					},
				}),
				Entry("shoot is in restoration phase", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeRestore,
					},
				}),
				Entry("shoot was restored successfully", true, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeRestore,
						State: core.LastOperationStateSucceeded,
					},
				}),
				Entry("rotation phase is prepare", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("rotation phase is prepared", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("rotation phase is complete", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("rotation phase is completed", true, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
				Entry("when shoot spec encrypted resources and status encrypted resources are not equal", false, nil, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						EncryptionAtRest: &core.EncryptionAtRest{
							Resources: []string{"configmaps"},
						},
					},
				}),
				Entry("when shoot spec encrypted resources and status encrypted resources are not equal", false,
					[]string{"pods"}, core.ShootStatus{
						LastOperation: &core.LastOperation{
							Type: core.LastOperationTypeReconcile,
						},
						Credentials: &core.ShootCredentials{
							EncryptionAtRest: &core.EncryptionAtRest{
								Resources: []string{"configmaps"},
							},
						},
					}),
				Entry("when shoot spec encrypted resources and status encrypted resources are equal", true,
					[]string{"configmaps"}, core.ShootStatus{
						LastOperation: &core.LastOperation{
							Type: core.LastOperationTypeReconcile,
						},
						Credentials: &core.ShootCredentials{
							EncryptionAtRest: &core.EncryptionAtRest{
								Resources: []string{"configmaps"},
							},
						},
					}),
				Entry("when shoot spec encrypted resources and status encrypted resources are equal", true,
					[]string{"configmaps"}, core.ShootStatus{
						LastOperation: &core.LastOperation{
							Type: core.LastOperationTypeReconcile,
						},
						Credentials: &core.ShootCredentials{
							EncryptionAtRest: &core.EncryptionAtRest{
								Resources: []string{"configmaps."},
							},
						},
					}),
			)

			DescribeTable("SSH keypair rotation lifecycle",
				func(operation string, phase core.CredentialsRotationPhase, allowed bool) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", operation)
					shoot.Status.LastOperation = &core.LastOperation{}
					shoot.Status.Credentials = &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{SSHKeypair: &core.ShootSSHKeypairRotation{Phase: new(phase)}}}
					if allowed {
						Expect(ValidateShoot(shoot)).To(BeEmpty())
					} else {
						Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{"Type": Equal(field.ErrorTypeForbidden), "Field": Equal("metadata.annotations[gardener.cloud/operation]")}))))
					}
				},
				Entry("start initially", "rotate-ssh-keypair-start", core.CredentialsRotationPhase(""), true),
				Entry("start after completion", "rotate-ssh-keypair-start", core.RotationCompleted, true),
				Entry("cannot restart prepared rotation", "rotate-ssh-keypair-start", core.RotationPrepared, false),
				Entry("cannot complete with empty phase", "rotate-ssh-keypair-complete", core.CredentialsRotationPhase(""), false),
				Entry("cannot complete before preparation", "rotate-ssh-keypair-complete", core.RotationPreparing, false),
				Entry("complete prepared rotation", "rotate-ssh-keypair-complete", core.RotationPrepared, true),
				Entry("cannot complete twice", "rotate-ssh-keypair-complete", core.RotationCompleted, false),
				Entry("legacy starts initially", "rotate-ssh-keypair", core.CredentialsRotationPhase(""), true),
				Entry("legacy completes prepared rotation", "rotate-ssh-keypair", core.RotationPrepared, true),
				Entry("legacy cannot interrupt preparing", "rotate-ssh-keypair", core.RotationPreparing, false),
				Entry("legacy cannot interrupt completing", "rotate-ssh-keypair", core.RotationCompleting, false),
				Entry("conflicting phases", "rotate-ssh-keypair-start;rotate-ssh-keypair-complete", core.RotationPrepared, false),
				Entry("conflicting phases with empty phase", "rotate-ssh-keypair-start;rotate-ssh-keypair-complete", core.CredentialsRotationPhase(""), false),
			)

			DescribeTable("completing credentials rotation accepts prepared or empty SSH phase when SSH is enabled",
				func(annotation string, sshEnabled bool, rotation *core.ShootSSHKeypairRotation, allowed bool) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, annotation, "rotate-credentials-complete")
					shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: sshEnabled}}
					shoot.Status.Credentials = &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{
						CertificateAuthorities: &core.CARotation{Phase: core.RotationPrepared},
						ServiceAccountKey:      &core.ServiceAccountKeyRotation{Phase: core.RotationPrepared},
						ETCDEncryptionKey:      &core.ETCDEncryptionKeyRotation{Phase: core.RotationPrepared},
						SSHKeypair:             rotation,
					}}

					if allowed {
						Expect(ValidateShoot(shoot)).To(BeEmpty())
					} else {
						Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("metadata.annotations[" + annotation + "]"),
							"Detail": Equal("cannot complete rotation of all credentials if .status.credentials.rotation.sshKeypair.phase is not 'Prepared'"),
						}))))
					}
				},
				Entry("missing SSH rotation", "gardener.cloud/operation", true, (*core.ShootSSHKeypairRotation)(nil), true),
				Entry("empty SSH phase", "gardener.cloud/operation", true, &core.ShootSSHKeypairRotation{}, true),
				Entry("explicitly empty SSH phase", "gardener.cloud/operation", true, &core.ShootSSHKeypairRotation{Phase: new(core.CredentialsRotationPhase(""))}, true),
				Entry("preparing SSH phase", "gardener.cloud/operation", true, &core.ShootSSHKeypairRotation{Phase: new(core.RotationPreparing)}, false),
				Entry("prepared SSH phase", "gardener.cloud/operation", true, &core.ShootSSHKeypairRotation{Phase: new(core.RotationPrepared)}, true),
				Entry("completed SSH phase", "gardener.cloud/operation", true, &core.ShootSSHKeypairRotation{Phase: new(core.RotationCompleted)}, false),
				Entry("SSH disabled", "gardener.cloud/operation", false, (*core.ShootSSHKeypairRotation)(nil), true),
				Entry("maintenance with empty SSH phase", "maintenance.gardener.cloud/operation", true, &core.ShootSSHKeypairRotation{}, true),
				Entry("maintenance with prepared SSH phase", "maintenance.gardener.cloud/operation", true, &core.ShootSSHKeypairRotation{Phase: new(core.RotationPrepared)}, true),
			)

			DescribeTable("SSH rotation combinations are validated by phase and ignored when SSH is disabled",
				func(operations string, sshPhase, credentialsPhase core.CredentialsRotationPhase) {
					for _, annotation := range []string{"gardener.cloud/operation", "maintenance.gardener.cloud/operation"} {
						metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, annotation, operations)
						for _, sshEnabled := range []bool{true, false} {
							shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: sshEnabled}}
							shoot.Status.LastOperation = &core.LastOperation{Type: core.LastOperationTypeReconcile}
							shoot.Status.Credentials = &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{
								CertificateAuthorities: &core.CARotation{Phase: credentialsPhase},
								ServiceAccountKey:      &core.ServiceAccountKeyRotation{Phase: credentialsPhase},
								ETCDEncryptionKey:      &core.ETCDEncryptionKeyRotation{Phase: credentialsPhase},
								SSHKeypair:             &core.ShootSSHKeypairRotation{Phase: new(sshPhase)},
							}}

							if sshEnabled {
								Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
									"Type":   Equal(field.ErrorTypeForbidden),
									"Field":  Equal("metadata.annotations[" + annotation + "]"),
									"Detail": ContainSubstring(".status.credentials.rotation.sshKeypair.phase"),
								}))))
							} else {
								Expect(ValidateShoot(shoot)).To(BeEmpty())
							}
						}
						delete(shoot.Annotations, annotation)
					}
				},
				Entry("SSH start and complete", "rotate-ssh-keypair-start;rotate-ssh-keypair-complete", core.RotationPrepared, core.RotationCompleted),
				Entry("SSH start and complete with empty phase", "rotate-ssh-keypair-start;rotate-ssh-keypair-complete", core.CredentialsRotationPhase(""), core.RotationCompleted),
				Entry("credentials start and SSH complete", "rotate-credentials-start;rotate-ssh-keypair-complete", core.RotationPrepared, core.RotationCompleted),
				Entry("credentials start without workers rollout and SSH complete", "rotate-credentials-start-without-workers-rollout;rotate-ssh-keypair-complete", core.RotationPrepared, core.RotationCompleted),
			)

			DescribeTable("credentials completion cannot be combined with SSH rotation start",
				func(operations string, rotation *core.ShootSSHKeypairRotation) {
					for _, annotation := range []string{"gardener.cloud/operation", "maintenance.gardener.cloud/operation"} {
						metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, annotation, operations)
						for _, sshEnabled := range []bool{true, false} {
							shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: sshEnabled}}
							shoot.Status.Credentials = &core.ShootCredentials{Rotation: &core.ShootCredentialsRotation{
								CertificateAuthorities: &core.CARotation{Phase: core.RotationPrepared},
								ServiceAccountKey:      &core.ServiceAccountKeyRotation{Phase: core.RotationPrepared},
								ETCDEncryptionKey:      &core.ETCDEncryptionKeyRotation{Phase: core.RotationPrepared},
								SSHKeypair:             rotation,
							}}
							Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
								"Type":   Equal(field.ErrorTypeForbidden),
								"Field":  Equal("metadata.annotations[" + annotation + "]"),
								"Detail": ContainSubstring("operation 'rotate-credentials-complete' is not permitted to be run together with rotate-ssh-keypair-start"),
							}))))
						}
						delete(shoot.Annotations, annotation)
					}
				},
				Entry("missing SSH rotation", "rotate-credentials-complete;rotate-ssh-keypair-start", (*core.ShootSSHKeypairRotation)(nil)),
				Entry("nil SSH phase", "rotate-credentials-complete;rotate-ssh-keypair-start", &core.ShootSSHKeypairRotation{}),
				Entry("empty SSH phase", "rotate-credentials-complete;rotate-ssh-keypair-start", &core.ShootSSHKeypairRotation{Phase: new(core.CredentialsRotationPhase(""))}),
				Entry("prepared SSH phase", "rotate-credentials-complete;rotate-ssh-keypair-start", &core.ShootSSHKeypairRotation{Phase: new(core.RotationPrepared)}),
				Entry("reverse order", "rotate-ssh-keypair-start;rotate-credentials-complete", &core.ShootSSHKeypairRotation{}),
			)

			DescribeTable("completing ETCD encryption key rotation",
				func(allowed bool, status core.ShootStatus) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-etcd-encryption-key-complete")
					shoot.Status = status

					matcher := BeEmpty()
					if !allowed {
						matcher = ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeForbidden),
							"Field": Equal("metadata.annotations[gardener.cloud/operation]"),
						})))
					}

					Expect(ValidateShoot(shoot)).To(matcher)
				},

				Entry("rotation phase is prepare", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("rotation phase is prepared", true, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPrepared,
							},
						},
					},
				}),
				Entry("rotation phase is complete", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("rotation phase is completed", false, core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type: core.LastOperationTypeReconcile,
					},
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleted,
							},
						},
					},
				}),
			)

			It("should return an error if the operation annotation is invalid", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "foo-bar")
				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("metadata.annotations[gardener.cloud/operation]"),
				}))))
			})

			It("should return an error only on first invalid operation annotation", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "foo-bar;baz")
				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeNotSupported),
					"Field":    Equal("metadata.annotations[gardener.cloud/operation]"),
					"BadValue": Equal("foo-bar"),
				}))))
			})

			It("should return an error if the maintenance operation annotation is invalid", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "foo-bar")
				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
				}))))
			})

			It("should return an error only on first invalid maintenance operation annotation", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "foo-bar;baz")
				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeNotSupported),
					"Field":    Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
					"BadValue": Equal("foo-bar"),
				}))))
			})

			It("should return an error if maintenance annotation is not allowed in this context", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "rotate-etcd-encryption-key-complete")
				shoot.Status = core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateSucceeded,
					},
				}
				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
				}))))
			})

			It("should return an error if both operation annotations have the same value", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-etcd-encryption-key-start")
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "rotate-etcd-encryption-key-start")
				shoot.Status = core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateSucceeded,
					},
				}
				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("metadata.annotations"),
				}))))
			})

			It("should return nothing if maintenance annotation is valid", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "reconcile")
				Expect(ValidateShoot(shoot)).To(BeEmpty())
			})

			It("should return nothing if both operation annotations are valid and do not have the same value", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-serviceaccount-key-start")
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "rotate-etcd-encryption-key-start")
				shoot.Status = core.ShootStatus{
					LastOperation: &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateSucceeded,
					},
				}
				Expect(ValidateShoot(shoot)).To(BeEmpty())
			})

			DescribeTable("It should forbid setting certain operation annotations when shoot has a maintenance annotation",
				func(maintenanceOpAnnotation, operationAnnotation, errString string) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", maintenanceOpAnnotation)
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", operationAnnotation)

					shoot.Status = core.ShootStatus{
						LastOperation: &core.LastOperation{
							Type:  core.LastOperationTypeCreate,
							State: core.LastOperationStateSucceeded,
						},
					}

					if sets.New(v1beta1constants.OperationRotateCredentialsComplete,
						v1beta1constants.OperationRotateCAComplete,
						v1beta1constants.OperationRotateServiceAccountKeyComplete,
						v1beta1constants.OperationRotateETCDEncryptionKeyComplete).HasAny(utils.SplitAndTrimString(maintenanceOpAnnotation, v1beta1constants.GardenerOperationsSeparator)...) {
						shoot.Status.Credentials = &core.ShootCredentials{
							Rotation: &core.ShootCredentialsRotation{
								CertificateAuthorities: &core.CARotation{
									Phase: core.RotationPrepared,
								},
								ServiceAccountKey: &core.ServiceAccountKeyRotation{
									Phase: core.RotationPrepared,
								},
								ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
									Phase: core.RotationPrepared,
								},
								SSHKeypair: &core.ShootSSHKeypairRotation{
									Phase: new(core.RotationPrepared),
								},
							},
						}
					}

					Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": ContainSubstring(errString),
					}))))

					delete(shoot.Annotations, "maintenance.gardener.cloud/operation")
					delete(shoot.Annotations, "gardener.cloud/operation")
				},

				Entry("rotate-ca-start", "rotate-credentials-start", "rotate-ca-start", "operation 'rotate-ca-start' is not permitted when maintenance operation is 'rotate-credentials-start'"),
				Entry("rotate-ca-start-without-workers-rollout", "rotate-credentials-start", "rotate-ca-start-without-workers-rollout", "operation 'rotate-ca-start-without-workers-rollout' is not permitted when maintenance operation is 'rotate-credentials-start'"),
				Entry("rotate-serviceaccount-key-start", "rotate-credentials-start", "rotate-serviceaccount-key-start", "operation 'rotate-serviceaccount-key-start' is not permitted when maintenance operation is 'rotate-credentials-start'"),
				Entry("rotate-serviceaccount-key-start-without-workers-rollout", "rotate-credentials-start", "rotate-serviceaccount-key-start-without-workers-rollout", "operation 'rotate-serviceaccount-key-start-without-workers-rollout' is not permitted when maintenance operation is 'rotate-credentials-start'"),
				Entry("rotate-etcd-encryption-key-start", "rotate-credentials-start", "rotate-etcd-encryption-key-start", "operation 'rotate-etcd-encryption-key-start' is not permitted when maintenance operation is 'rotate-credentials-start'"),
				Entry("rotate-etcd-encryption-key", "rotate-credentials-start", "rotate-etcd-encryption-key", "operation 'rotate-etcd-encryption-key' is not permitted when maintenance operation is 'rotate-credentials-start'"),
				Entry("rotate-ca-start & rotate-etcd-encryption-key", "rotate-credentials-start", "rotate-ca-start; rotate-etcd-encryption-key", "operation 'rotate-ca-start, rotate-etcd-encryption-key' is not permitted when maintenance operation is 'rotate-credentials-start'"),

				Entry("rotate-ca-complete", "rotate-credentials-complete", "rotate-ca-complete", "operation 'rotate-ca-complete' is not permitted when maintenance operation is 'rotate-credentials-complete'"),
				Entry("rotate-serviceaccount-key-complete", "rotate-credentials-complete", "rotate-serviceaccount-key-complete", "operation 'rotate-serviceaccount-key-complete' is not permitted when maintenance operation is 'rotate-credentials-complete'"),
				Entry("rotate-etcd-encryption-key-complete", "rotate-credentials-complete", "rotate-etcd-encryption-key-complete", "operation 'rotate-etcd-encryption-key-complete' is not permitted when maintenance operation is 'rotate-credentials-complete'"),
				Entry("rotate-ca-complete & rotate-serviceaccount-key-complete", "rotate-credentials-complete", "rotate-ca-complete; rotate-serviceaccount-key-complete", "operation 'rotate-ca-complete, rotate-serviceaccount-key-complete' is not permitted when maintenance operation is 'rotate-credentials-complete'"),

				Entry("rotate-credentials-start", "rotate-ca-start", "rotate-credentials-start", "operation 'rotate-credentials-start' is not permitted when maintenance operation is 'rotate-ca-start'"),
				Entry("rotate-credentials-start", "rotate-serviceaccount-key-start", "rotate-credentials-start", "operation 'rotate-credentials-start' is not permitted when maintenance operation is 'rotate-serviceaccount-key-start'"),
				Entry("rotate-credentials-start", "rotate-etcd-encryption-key-start", "rotate-credentials-start", "operation 'rotate-credentials-start' is not permitted when maintenance operation is 'rotate-etcd-encryption-key-start'"),
				Entry("rotate-credentials-start", "rotate-etcd-encryption-key", "rotate-credentials-start", "operation 'rotate-credentials-start' is not permitted when maintenance operation is 'rotate-etcd-encryption-key'"),
				Entry("rotate-credentials-start", "rotate-ca-start; rotate-etcd-encryption-key", "rotate-credentials-start", "operation 'rotate-credentials-start' is not permitted when maintenance operation is 'rotate-ca-start, rotate-etcd-encryption-key'"),
				Entry("rotate-credentials-start-without-workers-rollout", "rotate-ca-start", "rotate-credentials-start-without-workers-rollout", "operation 'rotate-credentials-start-without-workers-rollout' is not permitted when maintenance operation is 'rotate-ca-start'"),
				Entry("rotate-credentials-start-without-workers-rollout", "rotate-serviceaccount-key-start", "rotate-credentials-start-without-workers-rollout", "operation 'rotate-credentials-start-without-workers-rollout' is not permitted when maintenance operation is 'rotate-serviceaccount-key-start'"),
				Entry("rotate-credentials-start-without-workers-rollout", "rotate-etcd-encryption-key-start", "rotate-credentials-start-without-workers-rollout", "operation 'rotate-credentials-start-without-workers-rollout' is not permitted when maintenance operation is 'rotate-etcd-encryption-key-start'"),
				Entry("rotate-credentials-start-without-workers-rollout", "rotate-etcd-encryption-key", "rotate-credentials-start-without-workers-rollout", "operation 'rotate-credentials-start-without-workers-rollout' is not permitted when maintenance operation is 'rotate-etcd-encryption-key'"),

				Entry("rotate-credentials-complete", "rotate-ca-complete", "rotate-credentials-complete", "operation 'rotate-credentials-complete' is not permitted when maintenance operation is 'rotate-ca-complete'"),
				Entry("rotate-credentials-complete", "rotate-serviceaccount-key-complete", "rotate-credentials-complete", "operation 'rotate-credentials-complete' is not permitted when maintenance operation is 'rotate-serviceaccount-key-complete'"),
				Entry("rotate-credentials-complete", "rotate-etcd-encryption-key-complete", "rotate-credentials-complete", "operation 'rotate-credentials-complete' is not permitted when maintenance operation is 'rotate-etcd-encryption-key-complete'"),
				Entry("rotate-credentials-complete", "rotate-ca-complete; rotate-serviceaccount-key-complete", "rotate-credentials-complete", "operation 'rotate-credentials-complete' is not permitted when maintenance operation is 'rotate-ca-complete, rotate-serviceaccount-key-complete'"),
			)

			DescribeTable("forbid certain rotation operations when shoot is hibernated",
				func(operation, forbiddenOp string) {
					shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", operation)
					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": ContainSubstring(fmt.Sprintf("operation '%s' is not permitted when shoot is hibernated or is waking up", forbiddenOp)),
					}))))
					delete(shoot.Annotations, "gardener.cloud/operation")

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", operation)
					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
						"Detail": ContainSubstring(fmt.Sprintf("operation '%s' is not permitted when shoot is hibernated or is waking up", forbiddenOp)),
					}))))
					delete(shoot.Annotations, "maintenance.gardener.cloud/operation")
				},

				Entry("rotate-credentials-start", "rotate-credentials-start", "rotate-credentials-start"),
				Entry("rotate-credentials-start-without-workers-rollout", "rotate-credentials-start-without-workers-rollout", "rotate-credentials-start-without-workers-rollout"),
				Entry("rotate-credentials-complete", "rotate-credentials-complete", "rotate-credentials-complete"),
				Entry("rotate-etcd-encryption-key", "rotate-etcd-encryption-key", "rotate-etcd-encryption-key"),
				Entry("rotate-etcd-encryption-key-start", "rotate-etcd-encryption-key-start", "rotate-etcd-encryption-key-start"),
				Entry("rotate-etcd-encryption-key-complete", "rotate-etcd-encryption-key-complete", "rotate-etcd-encryption-key-complete"),
				Entry("rotate-serviceaccount-key-start", "rotate-serviceaccount-key-start", "rotate-serviceaccount-key-start"),
				Entry("rotate-serviceaccount-key-start-without-workers-rollout", "rotate-serviceaccount-key-start-without-workers-rollout", "rotate-serviceaccount-key-start-without-workers-rollout"),
				Entry("rotate-serviceaccount-key-complete", "rotate-serviceaccount-key-complete", "rotate-serviceaccount-key-complete"),
				Entry("rotate-rollout-workers", "rotate-rollout-workers=worker-name", "rotate-rollout-workers=worker-name"),
				Entry("multiple-operations", "rotate-ssh-keypair;rotate-etcd-encryption-key-start", "rotate-etcd-encryption-key-start"),
			)

			Context("trigger workers rollout", func() {
				It("should forbid triggering workers rollout when pool does not exist", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-rollout-workers=foo")

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": Equal("worker pool name foo does not exist in .spec.provider.workers[]"),
					}))))
				})

				It("should forbid triggering workers rollout when rotation phase is not in 'WaitingForWorkersRollout'", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-rollout-workers=worker-name")

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": Equal("either .status.credentials.rotation.certificateAuthorities.phase or .status.credentials.rotation.serviceAccountKey.phase must be in 'WaitingForWorkersRollout' in order to trigger workers rollout"),
					}))))
				})

				It("should forbid triggering workers rollout when shoot is hibernated", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-rollout-workers=worker-name")
					shoot.Status.Credentials = &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationWaitingForWorkersRollout,
							},
						},
					}
					shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": Equal("operation 'rotate-rollout-workers=worker-name' is not permitted when shoot is hibernated or is waking up"),
					}))))
				})

				It("should forbid triggering workers rollout when shoot is waking up", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-rollout-workers=worker-name")
					shoot.Status.Credentials = &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationWaitingForWorkersRollout,
							},
						},
					}
					shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(false)}
					shoot.Status = core.ShootStatus{IsHibernated: true}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": Equal("operation 'rotate-rollout-workers=worker-name' is not permitted when shoot is hibernated or is waking up"),
					}))))
				})

				It("should forbid triggering workers rollout without stating any pool", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-rollout-workers=")
					shoot.Status.Credentials = &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationWaitingForWorkersRollout,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeRequired),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": Equal("must provide at least one pool name via rotate-rollout-workers=<poolName1>[,<poolName2>,...]"),
					}))))
				})

				It("should forbid triggering workers rollout with duplicate pool names", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-rollout-workers=worker-name,worker-name")
					shoot.Status.Credentials = &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							CertificateAuthorities: &core.CARotation{
								Phase: core.RotationWaitingForWorkersRollout,
							},
						},
					}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":     Equal(field.ErrorTypeDuplicate),
						"Field":    Equal("metadata.annotations[gardener.cloud/operation]"),
						"BadValue": Equal("pool name worker-name was specified multiple times"),
					}))))
				})
			})

			DescribeTable("forbid certain rotation operations when shoot is waking up",
				func(operation, forbiddenOp string) {
					shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(false)}
					shoot.Status = core.ShootStatus{
						IsHibernated: true,
					}

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", operation)
					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": ContainSubstring(fmt.Sprintf("operation '%s' is not permitted when shoot is hibernated or is waking up", forbiddenOp)),
					}))))
					delete(shoot.Annotations, "gardener.cloud/operation")

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", operation)
					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
						"Detail": ContainSubstring(fmt.Sprintf("operation '%s' is not permitted when shoot is hibernated or is waking up", forbiddenOp)),
					}))))
					delete(shoot.Annotations, "maintenance.gardener.cloud/operation")
				},

				Entry("rotate-credentials-start", "rotate-credentials-start", "rotate-credentials-start"),
				Entry("rotate-credentials-start-without-workers-rollout", "rotate-credentials-start-without-workers-rollout", "rotate-credentials-start-without-workers-rollout"),
				Entry("rotate-credentials-complete", "rotate-credentials-complete", "rotate-credentials-complete"),
				Entry("rotate-etcd-encryption-key", "rotate-etcd-encryption-key", "rotate-etcd-encryption-key"),
				Entry("rotate-etcd-encryption-key-start", "rotate-etcd-encryption-key-start", "rotate-etcd-encryption-key-start"),
				Entry("rotate-etcd-encryption-key-complete", "rotate-etcd-encryption-key-complete", "rotate-etcd-encryption-key-complete"),
				Entry("rotate-serviceaccount-key-start", "rotate-serviceaccount-key-start", "rotate-serviceaccount-key-start"),
				Entry("rotate-serviceaccount-key-start-without-workers-rollout", "rotate-serviceaccount-key-start-without-workers-rollout", "rotate-serviceaccount-key-start-without-workers-rollout"),
				Entry("rotate-serviceaccount-key-complete", "rotate-serviceaccount-key-complete", "rotate-serviceaccount-key-complete"),
				Entry("multiple-operations", "rotate-ssh-keypair;rotate-etcd-encryption-key-start", "rotate-etcd-encryption-key-start"),
			)

			DescribeTable("not forbid certain rotation maintenance operations when shoot is in deletion",
				func(operation string) {
					shoot.DeletionTimestamp = &metav1.Time{}

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", operation)
					Expect(ValidateShoot(shoot)).To(BeEmpty())
					delete(shoot.Annotations, "maintenance.gardener.cloud/operation")
				},

				Entry("rotate-credentials-start", "rotate-credentials-start"),
				Entry("rotate-credentials-start-without-workers-rollout", "rotate-credentials-start-without-workers-rollout"),
				Entry("rotate-credentials-complete", "rotate-credentials-complete"),
				Entry("rotate-etcd-encryption-key", "rotate-etcd-encryption-key"),
				Entry("rotate-etcd-encryption-key-start", "rotate-etcd-encryption-key-start"),
				Entry("rotate-etcd-encryption-key-complete", "rotate-etcd-encryption-key-complete"),
				Entry("rotate-serviceaccount-key-start", "rotate-serviceaccount-key-start"),
				Entry("rotate-serviceaccount-key-start-without-workers-rollout", "rotate-serviceaccount-key-start-without-workers-rollout"),
				Entry("rotate-serviceaccount-key-complete", "rotate-serviceaccount-key-complete"),
			)

			DescribeTable("forbid hibernating the shoot when certain rotation maintenance operations are set",
				func(operation string) {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", operation)
					shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}

					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.hibernation.enabled"),
						"Detail": ContainSubstring(fmt.Sprintf("shoot cannot be hibernated when maintenance.gardener.cloud/operation annotation contains %s operation", operation)),
					}))))
				},

				Entry("rotate-credentials-start", "rotate-credentials-start"),
				Entry("rotate-credentials-start-without-workers-rollout", "rotate-credentials-start-without-workers-rollout"),
				Entry("rotate-credentials-complete", "rotate-credentials-complete"),
				Entry("rotate-etcd-encryption-key", "rotate-etcd-encryption-key"),
				Entry("rotate-etcd-encryption-key-start", "rotate-etcd-encryption-key-start"),
				Entry("rotate-etcd-encryption-key-complete", "rotate-etcd-encryption-key-complete"),
				Entry("rotate-serviceaccount-key-start", "rotate-serviceaccount-key-start"),
				Entry("rotate-serviceaccount-key-start-without-workers-rollout", "rotate-serviceaccount-key-start-without-workers-rollout"),
				Entry("rotate-serviceaccount-key-complete", "rotate-serviceaccount-key-complete"),
			)

			DescribeTable("forbid hibernating the shoot when certain rotation operations are in progress",
				func(status core.ShootStatus) {
					shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}
					shoot.Status = status

					oldShoot := shoot.DeepCopy()
					oldShoot.Spec.Hibernation = &core.Hibernation{Enabled: new(false)}

					Expect(ValidateShootUpdate(shoot, oldShoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeForbidden),
						"Field": Equal("spec.hibernation.enabled"),
						"Detail": And(
							ContainSubstring("shoot cannot be hibernated"),
							Or(
								ContainSubstring("phase is %q", "Preparing"),
								ContainSubstring("phase is %q", "Completing"),
							),
						),
					}))))
				},
				Entry("ETCD encryption key rotation is in Preparing phase", core.ShootStatus{
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("ETCD encryption key rotation is in Completing phase", core.ShootStatus{
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ETCDEncryptionKey: &core.ETCDEncryptionKeyRotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
				Entry("ServiceAccount key rotation is in Preparing phase", core.ShootStatus{
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPreparing,
							},
						},
					},
				}),
				Entry("ServiceAccount key rotation is in Completing phase", core.ShootStatus{
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationCompleting,
							},
						},
					},
				}),
			)

			It("should forbid hibernating the shoot when ServiceAccount key rotation is in PreparingWithoutWorkersRollout phase", func() {
				shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}
				shoot.Status = core.ShootStatus{
					Credentials: &core.ShootCredentials{
						Rotation: &core.ShootCredentialsRotation{
							ServiceAccountKey: &core.ServiceAccountKeyRotation{
								Phase: core.RotationPreparingWithoutWorkersRollout,
							},
						},
					},
				}

				oldShoot := shoot.DeepCopy()
				oldShoot.Spec.Hibernation = &core.Hibernation{Enabled: new(false)}

				Expect(ValidateShootUpdate(shoot, oldShoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.hibernation.enabled"),
					"Detail": And(
						ContainSubstring("shoot cannot be hibernated"),
						ContainSubstring("phase is %q", "PreparingWithoutWorkersRollout"),
					),
				}))))
			})

			It("should forbid hibernation when the spec encryption config and status encryption config are different", func() {
				shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(false)}
				shoot.Spec.Kubernetes.KubeAPIServer = &core.KubeAPIServerConfig{
					EncryptionConfig: &core.EncryptionConfig{
						Resources: []string{"events", "configmaps"},
					},
				}
				shoot.Status.Credentials.EncryptionAtRest.Resources = []string{"events"}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.hibernation.enabled"),
					"Detail": ContainSubstring("when spec.kubernetes.kubeAPIServer.encryptionConfig.resources and status.credentials.encryptionAtRest.resources are not equal"),
				}))))
			})

			It("should allow hibernation when the spec encryption config and status encryption config are the same", func() {
				shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(false)}
				shoot.Spec.Kubernetes.KubeAPIServer = &core.KubeAPIServerConfig{
					EncryptionConfig: &core.EncryptionConfig{
						Resources: []string{"events", "configmaps"},
					},
				}
				shoot.Status.Credentials.EncryptionAtRest.Resources = []string{"configmaps.", "events"}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			Context("multiple operations", func() {
				BeforeEach(func() {
					shoot.Status.LastOperation = &core.LastOperation{
						Type:  core.LastOperationTypeCreate,
						State: core.LastOperationStateSucceeded,
					}
				})

				DescribeTable("should accept valid multiple operations",
					func(operation string) {
						metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", operation)
						Expect(ValidateShoot(shoot)).To(BeEmpty())
						delete(shoot.Annotations, "gardener.cloud/operation")

						metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", operation)
						Expect(ValidateShoot(shoot)).To(BeEmpty())
						delete(shoot.Annotations, "maintenance.gardener.cloud/operation")
					},

					Entry("single gardener operation", "rotate-ssh-keypair"),
					Entry("two parallel operations", "rotate-ssh-keypair;rotate-observability-credentials"),
					Entry("three parallel operations", "rotate-ssh-keypair;rotate-observability-credentials;rotate-ca-start"),
					Entry("operations with spaces", " rotate-ssh-keypair ; rotate-observability-credentials "),
				)

				DescribeTable("should reject operations not allowed to run in parallel",
					func(operation, expectedOperation string) {
						metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", operation)
						Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
							"Detail": ContainSubstring(fmt.Sprintf("operation '%s' is not permitted to be run in parallel with other operations", expectedOperation)),
						}))))
						delete(shoot.Annotations, "gardener.cloud/operation")
					},

					Entry("retry with other operation", "retry;rotate-ssh-keypair", "retry"),
					Entry("maintain with other operation", "rotate-ssh-keypair; maintain", "maintain"),
				)

				It("should return an error on first not allowed to be run in parallel operation", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "retry;reconcile;maintain")
					Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": ContainSubstring("operation 'retry' is not permitted to be run in parallel with other operations"),
					}))))
				})

				DescribeTable("should reject forbidden operation combinations",
					func(operation, notCompatibleOperation, notCompatibleWith string) {
						metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", operation)
						Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
							"Detail": ContainSubstring(fmt.Sprintf("operation '%s' is not permitted to be run together with %s operations", notCompatibleOperation, notCompatibleWith)),
						}))))
						delete(shoot.Annotations, "gardener.cloud/operation")

						metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", operation)
						Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeForbidden),
							"Field":  Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
							"Detail": ContainSubstring(fmt.Sprintf("operation '%s' is not permitted to be run together with %s maintenance operations", notCompatibleOperation, notCompatibleWith)),
						}))))
						delete(shoot.Annotations, "maintenance.gardener.cloud/operation")
					},

					Entry("rotate-credentials-start with rotate-credentials-start-without-workers-rollout", "rotate-credentials-start;rotate-credentials-start-without-workers-rollout",
						"rotate-credentials-start", "rotate-ca-start-without-workers-rollout, rotate-serviceaccount-key-start-without-workers-rollout, rotate-credentials-start-without-workers-rollout"),
					Entry("rotate-credentials-start with rotate-ca-start-without-workers-rollout", "rotate-credentials-start;rotate-ca-start-without-workers-rollout",
						"rotate-credentials-start", "rotate-ca-start-without-workers-rollout, rotate-serviceaccount-key-start-without-workers-rollout, rotate-credentials-start-without-workers-rollout"),
					Entry("rotate-credentials-start with rotate-serviceaccount-key-start-without-workers-rollout", "rotate-credentials-start;rotate-serviceaccount-key-start-without-workers-rollout",
						"rotate-credentials-start", "rotate-ca-start-without-workers-rollout, rotate-serviceaccount-key-start-without-workers-rollout, rotate-credentials-start-without-workers-rollout"),
					Entry("rotate-credentials-start-without-workers-rollout with rotate-ca-start", "rotate-credentials-start-without-workers-rollout;rotate-ca-start",
						"rotate-credentials-start-without-workers-rollout", "rotate-ca-start, rotate-serviceaccount-key-start"),
					Entry("rotate-credentials-start-without-workers-rollout with rotate-serviceaccount-key-start", "rotate-credentials-start-without-workers-rollout;rotate-serviceaccount-key-start",
						"rotate-credentials-start-without-workers-rollout", "rotate-ca-start, rotate-serviceaccount-key-start"),
					Entry("rotate-ca-start with rotate-ca-start-without-workers-rollout", "rotate-ca-start;rotate-ca-start-without-workers-rollout",
						"rotate-ca-start", "rotate-ca-start-without-workers-rollout"),
					Entry("rotate-serviceaccount-key-start with rotate-serviceaccount-key-start-without-workers-rollout", "rotate-serviceaccount-key-start;rotate-serviceaccount-key-start-without-workers-rollout",
						"rotate-serviceaccount-key-start", "rotate-serviceaccount-key-start-without-workers-rollout"),
					Entry("rotate-etcd-encryption-key with rotate-etcd-encryption-key-start", "rotate-etcd-encryption-key;rotate-etcd-encryption-key-start",
						"rotate-etcd-encryption-key", "rotate-etcd-encryption-key-start"),
				)

				It("should prevent duplicate operations across annotations", func() {
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", "rotate-observability-credentials;rotate-ssh-keypair")
					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", "rotate-etcd-encryption-key-start;rotate-ssh-keypair")
					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations"),
						"Detail": ContainSubstring("must not have any equal operations"),
					}))))
				})
			})

			DescribeTable("forbid certain operations when shoot is self-hosted",
				func(operation, forbiddenOp string) {
					shoot.Namespace = "garden"
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.SecretBindingName = nil

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "gardener.cloud/operation", operation)
					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[gardener.cloud/operation]"),
						"Detail": ContainSubstring(fmt.Sprintf("operation '%s' is not permitted for self-hosted shoot clusters with unmanaged infrastructure", forbiddenOp)),
					}))))
					delete(shoot.Annotations, "gardener.cloud/operation")

					metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "maintenance.gardener.cloud/operation", operation)
					Expect(ValidateShoot(shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("metadata.annotations[maintenance.gardener.cloud/operation]"),
						"Detail": ContainSubstring(fmt.Sprintf("operation '%s' is not permitted for self-hosted shoot clusters with unmanaged infrastructure", forbiddenOp)),
					}))))
					delete(shoot.Annotations, "maintenance.gardener.cloud/operation")
				},

				Entry("rotate-rollout-workers", "rotate-rollout-workers", "rotate-rollout-workers"),
				Entry("rollout-workers", "rollout-workers", "rollout-workers"),
			)
		})

		Context("scheduler name", func() {
			It("forbid setting an invalid scheduler name", func() {
				shoot.Spec.SchedulerName = new("!nvalid")

				errorList := ValidateShoot(shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.schedulerName"),
					"BadValue": Equal("!nvalid"),
				}))))
			})

			It("allow setting the default scheduler name when name was 'nil'", func() {
				shoot.Spec.SchedulerName = nil
				oldShoot := shoot.DeepCopy()
				shoot.Spec.SchedulerName = new("default-scheduler")

				errorList := ValidateShootSpecUpdate(&shoot.Spec, &oldShoot.Spec, metav1.ObjectMeta{}, field.NewPath("spec"))

				Expect(errorList).To(BeEmpty())
			})

			It("forbid changing the scheduler name when name was 'nil'", func() {
				shoot.Spec.SchedulerName = nil
				oldShoot := shoot.DeepCopy()
				oldShoot.Spec.SchedulerName = new("foo-scheduler")

				errorList := ValidateShootSpecUpdate(&shoot.Spec, &oldShoot.Spec, metav1.ObjectMeta{}, field.NewPath("spec"))

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.schedulerName"),
				}))))
			})

			It("forbid changing the scheduler name when configured before", func() {
				shoot.Spec.SchedulerName = new("foo-scheduler")
				oldShoot := shoot.DeepCopy()
				oldShoot.Spec.SchedulerName = new("bar-scheduler")

				errorList := ValidateShootSpecUpdate(&shoot.Spec, &oldShoot.Spec, metav1.ObjectMeta{}, field.NewPath("spec"))

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.schedulerName"),
				}))))
			})
		})

		Context("node-local-dns update", func() {
			It("the node-local-dns setting cannot be changed if the shoot has at least one worker pool with an update strategy of either AutoInPlaceUpdate or ManualInPlaceUpdate, and is running a Kubernetes version below 1.34.0 or if kube-proxy runs in IPVS mode.", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
				shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, shoot.Spec.Provider.Workers[0])
				shoot.Spec.Provider.Workers[1].Name = "worker-2"
				shoot.Spec.Provider.Workers[1].UpdateStrategy = new(core.AutoInPlaceUpdate)
				shoot.Spec.SystemComponents = &core.SystemComponents{
					NodeLocalDNS: &core.NodeLocalDNS{
						Enabled: false,
					},
				}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.SystemComponents.NodeLocalDNS.Enabled = true

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.systemComponents.nodeLocalDNS"),
					"Detail": Equal("the node-local-dns setting cannot be changed if the shoot has at least one worker pool with an update strategy of either AutoInPlaceUpdate or ManualInPlaceUpdate, and is running a Kubernetes version below 1.34.0 or if kube-proxy runs in IPVS mode."),
				}))))

				shoot.Spec.SystemComponents = &core.SystemComponents{
					NodeLocalDNS: &core.NodeLocalDNS{
						Enabled: true,
					},
				}

				newShoot = prepareShootForUpdate(shoot)
				newShoot.Spec.SystemComponents.NodeLocalDNS = nil

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.systemComponents.nodeLocalDNS"),
					"Detail": Equal("the node-local-dns setting cannot be changed if the shoot has at least one worker pool with an update strategy of either AutoInPlaceUpdate or ManualInPlaceUpdate, and is running a Kubernetes version below 1.34.0 or if kube-proxy runs in IPVS mode."),
				}))))
			})

			It("should allow toggling the node-local-dns if none of the worker pool has updateStrategy AutoInPlaceUpdate/ManualInPlaceUpdate", func() {
				shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, shoot.Spec.Provider.Workers[0])
				shoot.Spec.Provider.Workers[1].Name = "worker-2"
				shoot.Spec.SystemComponents = &core.SystemComponents{
					NodeLocalDNS: &core.NodeLocalDNS{
						Enabled: false,
					},
				}

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.SystemComponents.NodeLocalDNS.Enabled = true

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			It("should allow toggling the node-local-dns if one of the worker pool has updateStrategy AutoInPlaceUpdate/ManualInPlaceUpdate but k8s version >= 1.34.0", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
				shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, shoot.Spec.Provider.Workers[0])
				shoot.Spec.Provider.Workers[1].Name = "worker-2"
				shoot.Spec.Provider.Workers[1].UpdateStrategy = new(core.AutoInPlaceUpdate)
				shoot.Spec.SystemComponents = &core.SystemComponents{
					NodeLocalDNS: &core.NodeLocalDNS{
						Enabled: false,
					},
				}
				shoot.Spec.Kubernetes.KubeAPIServer = nil
				shoot.Spec.Kubernetes.Version = "1.34.0"
				shoot.Spec.SecretBindingName = nil
				shoot.Spec.CredentialsBindingName = new("creds")
				shoot.Spec.CloudProfileName = nil
				cloudProfileRef := &core.CloudProfileReference{
					Kind: "CloudProfile",
					Name: "my-profile",
				}
				shoot.Spec.CloudProfile = cloudProfileRef

				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.SystemComponents.NodeLocalDNS.Enabled = true
				newShoot.Spec.CloudProfileName = nil
				newShoot.Spec.CloudProfile = cloudProfileRef

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})
		})

		Describe("#ValidateProviderUpdate", func() {
			Context("worker pool updateStrategy", func() {
				It("should forbid changing the update strategy from AutoRollingUpdate to AutoInPlaceUpdate/ManualInPlaceUpdate", func() {
					newShoot := prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].updateStrategy"),
						"Detail": Equal("update strategy cannot be changed from AutoRollingUpdate to AutoInPlaceUpdate/ManualInPlaceUpdate"),
					}))))

					newShoot = prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.ManualInPlaceUpdate)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].updateStrategy"),
						"Detail": Equal("update strategy cannot be changed from AutoRollingUpdate to AutoInPlaceUpdate/ManualInPlaceUpdate"),
					}))))
				})

				It("should forbid changing the update strategy from AutoInPlaceUpdate/ManualInPlaceUpdate to AutoRollingUpdate", func() {
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.ManualInPlaceUpdate)
					newShoot := prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoRollingUpdate)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].updateStrategy"),
						"Detail": Equal("update strategy cannot be changed from AutoInPlaceUpdate/ManualInPlaceUpdate to AutoRollingUpdate"),
					}))))

					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)
					newShoot = prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoRollingUpdate)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].updateStrategy"),
						"Detail": Equal("update strategy cannot be changed from AutoInPlaceUpdate/ManualInPlaceUpdate to AutoRollingUpdate"),
					}))))
				})

				It("should allow changing the update strategy from AutoInPlaceUpdate to ManualInPlaceUpdate", func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)
					newShoot := prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.ManualInPlaceUpdate)
					newShoot.Spec.Provider.Workers[0].MaxSurge = nil
					newShoot.Spec.Provider.Workers[0].MaxUnavailable = nil

					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
				})

				It("should allow changing the update strategy from ManualInPlaceUpdate to AutoInPlaceUpdate", func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.ManualInPlaceUpdate)
					newShoot := prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
				})

				It("should forbid setting in-place update strategy for a new worker pool if the InPlaceNodeUpdates feature gate is disabled", func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, false))
					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Provider.Workers = append(newShoot.Spec.Provider.Workers, newShoot.Spec.Provider.Workers[0])
					newShoot.Spec.Provider.Workers[1].Name = "worker-2"
					newShoot.Spec.Provider.Workers[1].UpdateStrategy = new(core.AutoInPlaceUpdate)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[1].updateStrategy"),
						"Detail": Equal("can not configure `AutoInPlaceUpdate` or `ManualInPlaceUpdate` update strategies when the `InPlaceNodeUpdates` feature gate is disabled."),
					}))))
				})

				It("should allow using the in-place update strategy for an existing worker pool even if the InPlaceNodeUpdates feature gate is disabled", func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, false))
					shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, shoot.Spec.Provider.Workers[0])
					shoot.Spec.Provider.Workers[1].Name = "worker-2"
					shoot.Spec.Provider.Workers[1].UpdateStrategy = new(core.AutoInPlaceUpdate)
					newShoot := prepareShootForUpdate(shoot)

					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
				})
			})

			Context("worker pool update strategy is either AutoInplaceUpdate or ManualInPlaceUpdate", func() {
				It("should forbid changing the machine type", func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)
					newShoot := prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].Machine.Type = "foo"

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].machine.type"),
						"Detail": Equal("machine type cannot be changed if update strategy is AutoInPlaceUpdate/ManualInPlaceUpdate"),
					}))))
				})

				It("should forbid changing the machine image", func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)
					newShoot := prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].Machine.Image.Name = "foo"

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].machine.image.name"),
						"Detail": Equal("machine image name cannot be changed if update strategy is AutoInPlaceUpdate/ManualInPlaceUpdate"),
					}))))
				})

				It("should forbid changing the cri", func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)
					shoot.Spec.Provider.Workers[0].CRI = &core.CRI{Name: "foo"}
					newShoot := prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].CRI.Name = "bar"

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].cri.name"),
						"Detail": Equal("CRI name cannot be changed if update strategy is AutoInPlaceUpdate/ManualInPlaceUpdate"),
					}))))
				})

				It("should forbid changing the volume details", func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)
					shoot.Spec.Provider.Workers[0].Volume = &core.Volume{Name: new("foo")}
					newShoot := prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].Volume.Name = new("bar")

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].volume"),
						"Detail": Equal("volume cannot be changed if update strategy is AutoInPlaceUpdate/ManualInPlaceUpdate"),
					}))))
				})
			})

			Context("Machine image version update", func() {
				It("should allow downgrading the machine image version in case of rolling update strategy", func() {
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoRollingUpdate)
					shoot.Spec.Provider.Workers[0].Machine.Image.Version = "2.0.0"

					newShoot := prepareShootForUpdate(shoot)
					newShoot.Spec.Provider.Workers[0].Machine.Image.Version = "1.0.0"
					Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
				})

				It("should forbid downgrading the machine image version in case of in-place update strategy", func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
					shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)
					shoot.Spec.Provider.Workers[0].Machine.Image.Version = "2.0.0"

					newShoot := prepareShootForUpdate(shoot)

					newShoot.Spec.Provider.Workers[0].Machine.Image.Version = "1.0.0"

					Expect(ValidateShootUpdate(newShoot, shoot)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.provider.workers[0].machine.image.version"),
						"Detail": Equal("machine image version downgrade is not supported when the update strategy is AutoInPlaceUpdate or ManualInPlaceUpdate"),
					}))))
				})
			})
		})

		Context("spec.controlPlane.zones", func() {
			It("should allow setting a single zone without HA", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{Zones: []string{"a"}}

				Expect(ValidateShoot(shoot)).To(BeEmpty())
			})

			It("should forbid more than 1 zone without zone failure tolerance", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{Zones: []string{"a", "b"}}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.controlPlane.zones"),
				}))))
			})

			It("should forbid more than 1 zone with 'node' failure tolerance", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{
					HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeNode}},
					Zones:            []string{"a", "b"},
				}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.controlPlane.zones"),
				}))))
			})

			It("should forbid duplicate zones", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{Zones: []string{"a", "a"}}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.controlPlane.zones[1]"),
				}))))
			})

			It("should forbid fewer than 3 zones when failure tolerance type is 'zone'", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{
					HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}},
					Zones:            []string{"a", "b"},
				}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.controlPlane.zones"),
				}))))
			})

			It("should forbid more than 3 zones when failure tolerance type is 'zone'", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{
					HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}},
					Zones:            []string{"a", "b", "c", "d"},
				}

				Expect(ValidateShoot(shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.controlPlane.zones"),
				}))))
			})

			It("should allow exactly 3 zones when failure tolerance type is 'zone'", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{
					HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}},
					Zones:            []string{"a", "b", "c"},
				}

				Expect(ValidateShoot(shoot)).To(BeEmpty())
			})

			It("should forbid changing zones once set", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{Zones: []string{"a"}}
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.ControlPlane = &core.ControlPlane{Zones: []string{"b"}}

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.controlPlane.zones"),
				}))))
			})

			It("should allow clearing zones once set", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{Zones: []string{"a"}}
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.ControlPlane = &core.ControlPlane{}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			It("should forbid setting zones on update when not set at creation", func() {
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.ControlPlane = &core.ControlPlane{Zones: []string{"a"}}

				errorList := ValidateShootUpdate(newShoot, shoot)

				Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.controlPlane.zones"),
				}))))
			})

			It("should allow zones remaining unchanged on update", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{Zones: []string{"a"}}
				newShoot := prepareShootForUpdate(shoot)

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			It("should allow expanding zones from 1 to 3 when upgrading to zone failure tolerance", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{Zones: []string{"a"}}
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.ControlPlane = &core.ControlPlane{
					HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}},
					Zones:            []string{"a", "b", "c"},
				}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(BeEmpty())
			})

			It("should forbid removing existing zones when expanding for zone failure tolerance upgrade", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{Zones: []string{"a"}}
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.ControlPlane = &core.ControlPlane{
					HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}},
					Zones:            []string{"b", "c", "d"},
				}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.controlPlane.zones"),
				}))))
			})

			It("should forbid changing zones when already at zone failure tolerance", func() {
				shoot.Spec.ControlPlane = &core.ControlPlane{
					HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}},
					Zones:            []string{"a", "b", "c"},
				}
				newShoot := prepareShootForUpdate(shoot)
				newShoot.Spec.ControlPlane = &core.ControlPlane{
					HighAvailability: &core.HighAvailability{FailureTolerance: core.FailureTolerance{Type: core.FailureToleranceTypeZone}},
					Zones:            []string{"a", "b", "d"},
				}

				Expect(ValidateShootUpdate(newShoot, shoot)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.controlPlane.zones"),
				}))))
			})
		})
	})

	Describe("#ValidateShootStatus, #ValidateShootStatusUpdate", func() {
		var (
			shoot    *core.Shoot
			newShoot *core.Shoot
		)
		BeforeEach(func() {
			shoot = &core.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "shoot",
					Namespace: "my-namespace",
				},
				Spec:   core.ShootSpec{},
				Status: core.ShootStatus{},
			}

			newShoot = prepareShootForUpdate(shoot)
		})

		Context("uid checks", func() {
			It("should allow setting the uid", func() {
				newShoot.Status.UID = "1234"

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)

				Expect(errorList).To(BeEmpty())
			})

			It("should forbid changing the uid", func() {
				shoot.Status.UID = "1234"
				newShoot.Status.UID = "1235"

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)

				Expect(errorList).To(HaveLen(1))
				Expect(*errorList[0]).To(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.uid"),
				}))
			})
		})

		Context("technical id checks", func() {
			It("should allow setting the technical id", func() {
				newShoot.Status.TechnicalID = "shoot--foo--bar"

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)

				Expect(errorList).To(BeEmpty())
			})

			It("should forbid changing the technical id", func() {
				shoot.Status.TechnicalID = "shoot-foo-bar"
				newShoot.Status.TechnicalID = "shoot--foo--bar"

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)

				Expect(errorList).To(HaveLen(1))
				Expect(*errorList[0]).To(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.technicalID"),
				}))
			})
		})

		Context("validate shoot cluster identity update", func() {
			clusterIdentity := "newClusterIdentity"
			It("should not fail to set the cluster identity if it is missing", func() {
				newShoot.Status.ClusterIdentity = &clusterIdentity
				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(BeEmpty())
			})

			It("should fail to set the cluster identity if it is already set", func() {
				newShoot.Status.ClusterIdentity = &clusterIdentity
				shoot.Status.ClusterIdentity = new("oldClusterIdentity")
				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(HaveLen(1))
				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.clusterIdentity"),
					"Detail": ContainSubstring(`field is immutable`),
				}))
			})
		})

		Context("validate shoot advertise address update", func() {
			It("should fail for empty name", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: ""},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(HaveLen(1))
				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("status.advertisedAddresses[0].name"),
					"Detail": ContainSubstring(`field must not be empty`),
				}))
			})

			It("should fail for duplicate name", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "https://foo.bar"},
					{Name: "a", URL: "https://foo.bar"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(HaveLen(1))
				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("status.advertisedAddresses[1].name"),
				}))
			})

			It("should fail for invalid URL", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "://foo.bar"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(HaveLen(1))
				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("status.advertisedAddresses[0].url"),
					"Detail": ContainSubstring(`url must be a valid URL:`),
				}))
			})

			It("should fail for http URL", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "http://foo.bar"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(HaveLen(1))
				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.advertisedAddresses[0].url"),
					"Detail": ContainSubstring(`'https' is the only allowed URL scheme`),
				}))
			})

			It("should fail for URL without host", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "https://"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(HaveLen(1))
				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.advertisedAddresses[0].url"),
					"Detail": ContainSubstring(`host must be provided`),
				}))
			})

			It("should not fail for URL with path", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "https://foo.bar/baz"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(BeEmpty())
			})

			It("should fail for URL with user information", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "https://john:doe@foo.bar"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(HaveLen(1))
				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.advertisedAddresses[0].url"),
					"Detail": ContainSubstring(`user information is not permitted in the URL`),
				}))
			})

			It("should fail for URL with fragment", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "https://foo.bar#some-fragment"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(HaveLen(1))
				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.advertisedAddresses[0].url"),
					"Detail": ContainSubstring(`fragments are not permitted in the URL`),
				}))
			})

			It("should fail for URL with query parameters", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "https://foo.bar?some=query"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(HaveLen(1))
				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.advertisedAddresses[0].url"),
					"Detail": ContainSubstring(`query parameters are not permitted in the URL`),
				}))
			})

			It("should succeed correct addresses", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "https://foo.bar"},
					{Name: "b", URL: "https://foo.bar:443"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(BeEmpty())
			})

			It("should not fail for duplicate application (grouping)", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "https://foo.bar", Application: new("app")},
					{Name: "b", URL: "https://bar.foo", Application: new("app")},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(BeEmpty())
			})

			It("should succeed with unique applications", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "https://foo.bar", Application: new("app-a")},
					{Name: "b", URL: "https://bar.foo", Application: new("app-b")},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(BeEmpty())
			})

			It("should succeed with empty applications", func() {
				newShoot.Status.AdvertisedAddresses = []core.ShootAdvertisedAddress{
					{Name: "a", URL: "https://foo.bar", Application: nil},
					{Name: "b", URL: "https://bar.foo", Application: nil},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(BeEmpty())
			})
		})

		Context("validate shoot networking status", func() {
			It("should allow valid networking configuration", func() {
				newShoot.Status.Networking = &core.NetworkingStatus{
					Nodes:       []string{"10.250.0.0/16"},
					Pods:        []string{"100.96.0.0/11"},
					Services:    []string{"100.64.0.0/13"},
					EgressCIDRs: []string{"1.2.3.4/32"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(BeEmpty())
			})

			It("should forbid invalid network CIDRs", func() {
				invalidCIDR := "invalid-cidr"

				newShoot.Status.Networking = &core.NetworkingStatus{
					Nodes:       []string{invalidCIDR},
					Pods:        []string{invalidCIDR},
					Services:    []string{invalidCIDR},
					EgressCIDRs: []string{invalidCIDR},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)
				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.networking.nodes[0]"),
					"Detail": ContainSubstring("invalid CIDR address"),
				}, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.networking.pods[0]"),
					"Detail": ContainSubstring("invalid CIDR address"),
				}, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.networking.services[0]"),
					"Detail": ContainSubstring("invalid CIDR address"),
				}, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.networking.egressCIDRs[0]"),
					"Detail": ContainSubstring("invalid CIDR address"),
				}))
			})

			It("should forbid non-canonical CIDRs", func() {
				newShoot.Status.Networking = &core.NetworkingStatus{
					Nodes:       []string{"10.250.0.3/16"},
					Pods:        []string{"100.64.0.5/13"},
					Services:    []string{"100.96.0.4/11"},
					EgressCIDRs: []string{"1.2.3.4/24"},
				}

				errorList := ValidateShootStatusUpdate(newShoot.Status, shoot.Status)

				Expect(errorList).To(ConsistOfFields(Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.networking.nodes[0]"),
					"Detail": Equal("must be valid canonical CIDR"),
				}, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.networking.pods[0]"),
					"Detail": Equal("must be valid canonical CIDR"),
				}, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.networking.services[0]"),
					"Detail": Equal("must be valid canonical CIDR"),
				}, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("status.networking.egressCIDRs[0]"),
					"Detail": Equal("must be valid canonical CIDR"),
				}))
			})
		})
	})

	Describe("#ValidateWorker", func() {
		DescribeTable("validate worker machine",
			func(machine core.Machine, matcher gomegatypes.GomegaMatcher) {
				maxSurge := intstr.FromInt32(1)
				maxUnavailable := intstr.FromInt32(0)
				worker := core.Worker{
					Name:           "worker-name",
					Machine:        machine,
					MaxSurge:       &maxSurge,
					MaxUnavailable: &maxUnavailable,
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)

				Expect(errList).To(matcher)
			},

			Entry("empty machine type",
				core.Machine{
					Type: "",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("machine.type"),
					"Detail": Equal("must specify a machine type"),
				}))),
			),
			Entry("nil machine image",
				core.Machine{
					Type:         "large",
					Image:        nil,
					Architecture: new("amd64"),
				},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("machine.image"),
					"Detail": Equal("must specify a machine image"),
				}))),
			),
			Entry("empty machine image name",
				core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("machine.image.name"),
					"Detail": Equal("must specify a machine image name"),
				}))),
			),
			Entry("empty machine image version",
				core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "",
					},
					Architecture: new("amd64"),
				},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("machine.image.version"),
					"Detail": Equal("must specify a machine image version"),
				}))),
			),
			Entry("nil machine architecture",
				core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: nil,
				},
				BeEmpty(),
			),
		)

		DescribeTable("reject when maxUnavailable and maxSurge are invalid",
			func(updateStrategy core.MachineUpdateStrategy, maxUnavailable, maxSurge *intstr.IntOrString, expectType field.ErrorType) {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
				worker := core.Worker{
					Name: "worker-name",
					Machine: core.Machine{
						Type: "large",
						Image: &core.ShootMachineImage{
							Name:    "image-name",
							Version: "1.0.0",
						},
						Architecture: new("amd64"),
					},
					MaxSurge:       maxSurge,
					MaxUnavailable: maxUnavailable,
					UpdateStrategy: &updateStrategy,
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)

				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type": Equal(expectType),
				}))))
			},

			// double zero values (percent or int)
			Entry("two zero integers", core.AutoRollingUpdate, new(intstr.FromInt32(0)), new(intstr.FromInt32(0)), field.ErrorTypeInvalid),
			Entry("zero int and zero percent", core.AutoRollingUpdate, new(intstr.FromInt32(0)), new(intstr.FromString("0%")), field.ErrorTypeInvalid),
			Entry("zero percent and zero int", core.AutoRollingUpdate, new(intstr.FromString("0%")), new(intstr.FromInt32(0)), field.ErrorTypeInvalid),
			Entry("two zero percents", core.AutoRollingUpdate, new(intstr.FromString("0%")), new(intstr.FromString("0%")), field.ErrorTypeInvalid),

			// greater than 100
			Entry("maxUnavailable greater than 100 percent", core.AutoRollingUpdate, new(intstr.FromString("101%")), new(intstr.FromString("100%")), field.ErrorTypeInvalid),

			// below zero tests
			Entry("values are not below zero", core.AutoRollingUpdate, new(intstr.FromInt32(-1)), new(intstr.FromInt32(0)), field.ErrorTypeInvalid),
			Entry("percentage is not less than zero", core.AutoRollingUpdate, new(intstr.FromString("-90%")), new(intstr.FromString("90%")), field.ErrorTypeInvalid),

			// manual in-place update tests
			Entry("maxSurge is not nil in case of ManualInplaceUpdate update strategy", core.ManualInPlaceUpdate, nil, new(intstr.FromInt32(1)), field.ErrorTypeInvalid),
			Entry("maxUnavailable is not nil in case of ManualInplaceUpdate update strategy", core.ManualInPlaceUpdate, new(intstr.FromInt32(0)), nil, field.ErrorTypeInvalid),
		)

		DescribeTable("reject when labels are invalid",
			func(labels map[string]string, expectType field.ErrorType) {
				maxSurge := intstr.FromInt32(1)
				maxUnavailable := intstr.FromInt32(0)
				worker := core.Worker{
					Name: "worker-name",
					Machine: core.Machine{
						Type: "large",
						Image: &core.ShootMachineImage{
							Name:    "image-name",
							Version: "1.0.0",
						},
						Architecture: new("amd64"),
					},
					MaxSurge:       &maxSurge,
					MaxUnavailable: &maxUnavailable,
					Labels:         labels,
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)

				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type": Equal(expectType),
				}))))
			},

			// invalid keys
			Entry("missing prefix", map[string]string{"/foo": "bar"}, field.ErrorTypeInvalid),
			Entry("too long name", map[string]string{"foo/somethingthatiswaylongerthanthelimitofthiswhichissixtythreecharacters": "baz"}, field.ErrorTypeInvalid),
			Entry("too many parts", map[string]string{"foo/bar/baz": "null"}, field.ErrorTypeInvalid),
			Entry("invalid name", map[string]string{"foo/bar%baz": "null"}, field.ErrorTypeInvalid),

			// invalid values
			Entry("too long", map[string]string{"foo": "somethingthatiswaylongerthanthelimitofthiswhichissixtythreecharacters"}, field.ErrorTypeInvalid),
			Entry("invalid", map[string]string{"foo": "no/slashes/allowed"}, field.ErrorTypeInvalid),
		)

		DescribeTable("reject when annotations are invalid",
			func(annotations map[string]string, expectType field.ErrorType) {
				maxSurge := intstr.FromInt32(1)
				maxUnavailable := intstr.FromInt32(0)
				worker := core.Worker{
					Name: "worker-name",
					Machine: core.Machine{
						Type: "large",
						Image: &core.ShootMachineImage{
							Name:    "image-name",
							Version: "1.0.0",
						},
						Architecture: new("amd64"),
					},
					MaxSurge:       &maxSurge,
					MaxUnavailable: &maxUnavailable,
					Annotations:    annotations,
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)

				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type": Equal(expectType),
				}))))
			},

			// invalid keys
			Entry("missing prefix", map[string]string{"/foo": "bar"}, field.ErrorTypeInvalid),
			Entry("too long name", map[string]string{"foo/somethingthatiswaylongerthanthelimitofthiswhichissixtythreecharacters": "baz"}, field.ErrorTypeInvalid),
			Entry("too many parts", map[string]string{"foo/bar/baz": "null"}, field.ErrorTypeInvalid),
			Entry("invalid name", map[string]string{"foo/bar%baz": "null"}, field.ErrorTypeInvalid),

			// invalid value
			Entry("too long", map[string]string{"foo": strings.Repeat("a", 262142)}, field.ErrorTypeTooLong),
		)

		DescribeTable("reject when taints are invalid",
			func(taints []corev1.Taint, expectType field.ErrorType) {
				maxSurge := intstr.FromInt32(1)
				maxUnavailable := intstr.FromInt32(0)
				worker := core.Worker{
					Name: "worker-name",
					Machine: core.Machine{
						Type: "large",
						Image: &core.ShootMachineImage{
							Name:    "image-name",
							Version: "1.0.0",
						},
						Architecture: new("amd64"),
					},
					MaxSurge:       &maxSurge,
					MaxUnavailable: &maxUnavailable,
					Taints:         taints,
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)

				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type": Equal(expectType),
				}))))
			},

			// invalid keys
			Entry("missing prefix", []corev1.Taint{{Key: "/foo", Value: "bar", Effect: corev1.TaintEffectNoSchedule}}, field.ErrorTypeInvalid),
			Entry("missing prefix", []corev1.Taint{{Key: "/foo", Value: "bar", Effect: corev1.TaintEffectNoSchedule}}, field.ErrorTypeInvalid),
			Entry("too long name", []corev1.Taint{{Key: "foo/somethingthatiswaylongerthanthelimitofthiswhichissixtythreecharacters", Value: "bar", Effect: corev1.TaintEffectNoSchedule}}, field.ErrorTypeInvalid),
			Entry("too many parts", []corev1.Taint{{Key: "foo/bar/baz", Value: "bar", Effect: corev1.TaintEffectNoSchedule}}, field.ErrorTypeInvalid),
			Entry("invalid name", []corev1.Taint{{Key: "foo/bar%baz", Value: "bar", Effect: corev1.TaintEffectNoSchedule}}, field.ErrorTypeInvalid),

			// invalid values
			Entry("too long", []corev1.Taint{{Key: "foo", Value: "somethingthatiswaylongerthanthelimitofthiswhichissixtythreecharacters", Effect: corev1.TaintEffectNoSchedule}}, field.ErrorTypeInvalid),
			Entry("invalid", []corev1.Taint{{Key: "foo", Value: "no/slashes/allowed", Effect: corev1.TaintEffectNoSchedule}}, field.ErrorTypeInvalid),

			// invalid effects
			Entry("no effect", []corev1.Taint{{Key: "foo", Value: "bar"}}, field.ErrorTypeRequired),
			Entry("non-existing", []corev1.Taint{{Key: "foo", Value: "bar", Effect: "does-not-exist"}}, field.ErrorTypeNotSupported),

			// uniqueness by key/effect
			Entry("not unique", []corev1.Taint{{Key: "foo", Value: "bar", Effect: corev1.TaintEffectNoSchedule}, {Key: "foo", Value: "baz", Effect: corev1.TaintEffectNoSchedule}}, field.ErrorTypeDuplicate),
		)

		It("should reject if volume is undefined and data volumes are defined", func() {
			maxSurge := intstr.FromInt32(1)
			maxUnavailable := intstr.FromInt32(0)
			dataVolumes := []core.DataVolume{{Name: "vol1-name", VolumeSize: "75Gi"}}
			worker := core.Worker{
				Name: "worker-name",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				MaxSurge:       &maxSurge,
				MaxUnavailable: &maxUnavailable,
				DataVolumes:    dataVolumes,
			}
			errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)
			Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeRequired),
				"Field": Equal("volume"),
			}))))
		})

		It("should reject if volume size does not match size regex", func() {
			maxSurge := intstr.FromInt32(1)
			maxUnavailable := intstr.FromInt32(0)
			name := "vol1-name"
			vol := core.Volume{Name: &name, VolumeSize: "12MiB"}
			worker := core.Worker{
				Name: "worker-name",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				MaxSurge:       &maxSurge,
				MaxUnavailable: &maxUnavailable,
				Volume:         &vol,
			}
			errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)
			Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":     Equal(field.ErrorTypeInvalid),
				"Field":    Equal("volume.size"),
				"BadValue": Equal("12MiB"),
			}))))
		})

		DescribeTable("volume name validation", func(name string, errType field.ErrorType) {
			maxSurge := intstr.FromInt32(1)
			maxUnavailable := intstr.FromInt32(0)
			vol := core.Volume{Name: &name, VolumeSize: "75Gi"}
			worker := core.Worker{
				Name: "worker-name",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				MaxSurge:       &maxSurge,
				MaxUnavailable: &maxUnavailable,
				Volume:         &vol,
			}
			errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)
			Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(errType),
				"Field": Equal("volume.name"),
			}))))
		},
			Entry("too long name", "vol1-name-is-too-long-for-test", field.ErrorTypeTooLong),
			Entry("invalid name", "not%dns/1123", field.ErrorTypeInvalid),
			Entry("empty name", "", field.ErrorTypeRequired),
		)

		It("should reject if data volume size does not match size regex", func() {
			maxSurge := intstr.FromInt32(1)
			maxUnavailable := intstr.FromInt32(0)
			name := "vol1-name"
			vol := core.Volume{Name: &name, VolumeSize: "75Gi"}
			dataVolumes := []core.DataVolume{{Name: name, VolumeSize: "75Gi"}, {Name: "vol2-name", VolumeSize: "12MiB"}}
			worker := core.Worker{
				Name: "worker-name",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				MaxSurge:       &maxSurge,
				MaxUnavailable: &maxUnavailable,
				Volume:         &vol,
				DataVolumes:    dataVolumes,
			}
			errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)
			Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":     Equal(field.ErrorTypeInvalid),
				"Field":    Equal("dataVolumes[1].size"),
				"BadValue": Equal("12MiB"),
			}))))
		})

		It("should reject if data volume name is invalid", func() {
			maxSurge := intstr.FromInt32(1)
			maxUnavailable := intstr.FromInt32(0)
			name1 := "vol1-name-is-too-long-for-test"
			name2 := "not%dns/1123"
			vol := core.Volume{VolumeSize: "75Gi"}
			dataVolumes := []core.DataVolume{{VolumeSize: "75Gi"}, {Name: name1, VolumeSize: "75Gi"}, {Name: name2, VolumeSize: "75Gi"}}
			worker := core.Worker{
				Name: "worker-name",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				MaxSurge:       &maxSurge,
				MaxUnavailable: &maxUnavailable,
				Volume:         &vol,
				DataVolumes:    dataVolumes,
			}
			errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)
			Expect(errList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("dataVolumes[0].name"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeTooLong),
					"Field": Equal("dataVolumes[1].name"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("dataVolumes[2].name"),
				})),
			))
		})

		It("should accept if kubeletDataVolumeName refers to defined data volume", func() {
			maxSurge := intstr.FromInt32(1)
			maxUnavailable := intstr.FromInt32(0)
			name := "vol1-name"
			vol := core.Volume{Name: &name, VolumeSize: "75Gi"}
			dataVolumes := []core.DataVolume{{Name: name, VolumeSize: "75Gi"}}
			worker := core.Worker{
				Name: "worker-name",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				MaxSurge:              &maxSurge,
				MaxUnavailable:        &maxUnavailable,
				Volume:                &vol,
				DataVolumes:           dataVolumes,
				KubeletDataVolumeName: &name,
			}
			errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)
			Expect(errList).To(ConsistOf())
		})

		It("should reject if kubeletDataVolumeName refers to undefined data volume", func() {
			maxSurge := intstr.FromInt32(1)
			maxUnavailable := intstr.FromInt32(0)
			name1 := "vol1-name"
			name2 := "vol2-name"
			name3 := "vol3-name"
			vol := core.Volume{Name: &name1, VolumeSize: "75Gi"}
			dataVolumes := []core.DataVolume{{Name: name1, VolumeSize: "75Gi"}, {Name: name2, VolumeSize: "75Gi"}}
			worker := core.Worker{
				Name: "worker-name",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				MaxSurge:              &maxSurge,
				MaxUnavailable:        &maxUnavailable,
				Volume:                &vol,
				DataVolumes:           dataVolumes,
				KubeletDataVolumeName: &name3,
			}
			errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)
			Expect(errList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("kubeletDataVolumeName"),
				})),
			))
		})

		It("should reject if data volume names are duplicated", func() {
			maxSurge := intstr.FromInt32(1)
			maxUnavailable := intstr.FromInt32(0)
			name1 := "vol1-name"
			name2 := "vol2-name"
			vol := core.Volume{Name: &name1, VolumeSize: "75Gi"}
			dataVolumes := []core.DataVolume{{Name: name1, VolumeSize: "75Gi"}, {Name: name1, VolumeSize: "75Gi"}, {Name: name2, VolumeSize: "75Gi"}, {Name: name1, VolumeSize: "75Gi"}}
			worker := core.Worker{
				Name: "worker-name",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				MaxSurge:       &maxSurge,
				MaxUnavailable: &maxUnavailable,
				Volume:         &vol,
				DataVolumes:    dataVolumes,
			}
			errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)
			Expect(errList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("dataVolumes[1].name"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("dataVolumes[3].name"),
				})),
			))
		})

		It("should reject if kubelet feature gates are invalid", func() {
			maxSurge := intstr.FromInt32(1)
			maxUnavailable := intstr.FromInt32(0)
			worker := core.Worker{
				Name: "worker-name",
				Machine: core.Machine{
					Type: "large",
					Image: &core.ShootMachineImage{
						Name:    "image-name",
						Version: "1.0.0",
					},
					Architecture: new("amd64"),
				},
				MaxSurge:       &maxSurge,
				MaxUnavailable: &maxUnavailable,
				Kubernetes: &core.WorkerKubernetes{
					Kubelet: &core.KubeletConfig{
						KubernetesConfig: core.KubernetesConfig{
							FeatureGates: map[string]bool{
								"AnyVolumeDataSource": true,
								"Foo":                 true,
							},
						},
					},
				},
			}
			errList := ValidateWorker(worker, core.Kubernetes{Version: "1.33.3"}, shootNamespace, providerType, nil, false, true)
			Expect(errList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("kubernetes.kubelet.featureGates.Foo"),
				})),
			))
		})

		DescribeTable("validate CRI name depending on the kubernetes version",
			func(name core.CRIName, matcher gomegatypes.GomegaMatcher) {
				worker := core.Worker{
					Name: "worker",
					CRI:  &core.CRI{Name: name},
				}

				errList := ValidateCRI(worker.CRI, field.NewPath("cri"))

				Expect(errList).To(matcher)
			},

			Entry("containerd is a valid CRI name", core.CRINameContainerD, BeEmpty()),
			Entry("docker is NOT a valid CRI name", core.CRIName("docker"), ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeNotSupported),
				"Field": Equal("cri.name"),
			})))),
			Entry("not valid CRI name", core.CRIName("other"), ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeNotSupported),
				"Field": Equal("cri.name"),
			})))),
		)

		DescribeTable("validate architecture",
			func(arch *string, matcher gomegatypes.GomegaMatcher) {
				errList := ValidateArchitecture(arch, field.NewPath("architecture"))
				Expect(errList).To(matcher)
			},

			Entry("amd64 is a valid architecture name", new(v1beta1constants.ArchitectureAMD64), BeEmpty()),
			Entry("arm64 is a valid architecture name", new(v1beta1constants.ArchitectureARM64), BeEmpty()),
			Entry("foo is an invalid architecture name", new("foo"), ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeNotSupported),
				"Field": Equal("architecture"),
			})))),
		)

		It("validate that container runtime has a type", func() {
			worker := core.Worker{
				Name: "worker",
				CRI: &core.CRI{
					Name:              core.CRINameContainerD,
					ContainerRuntimes: []core.ContainerRuntime{{Type: "gVisor"}, {Type: ""}},
				},
			}

			errList := ValidateCRI(worker.CRI, field.NewPath("cri"))
			Expect(errList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("cri.containerruntimes[1].type"),
				})),
			))
		})

		It("validate duplicate container runtime types", func() {
			worker := core.Worker{
				Name: "worker",
				CRI: &core.CRI{
					Name:              core.CRINameContainerD,
					ContainerRuntimes: []core.ContainerRuntime{{Type: "gVisor"}, {Type: "gVisor"}},
				},
			}

			errList := ValidateCRI(worker.CRI, field.NewPath("cri"))
			Expect(errList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("cri.containerruntimes[1].type"),
				})),
			))
		})

		Describe("taint validation", func() {
			var (
				worker     core.Worker
				kubernetes core.Kubernetes
				fldPath    *field.Path
			)

			BeforeEach(func() {
				worker = core.Worker{
					Name:           "worker1",
					MaxUnavailable: new(intstr.FromInt32(1)),
					Machine: core.Machine{
						Type: "xlarge",
						Image: &core.ShootMachineImage{
							Name:    "image-name",
							Version: "1.0.0",
						},
					},
				}
				fldPath = field.NewPath("workers").Index(0)
			})

			It("should allow worker without taints", func() {
				errList := ValidateWorker(worker, kubernetes, shootNamespace, providerType, fldPath, false, true)

				Expect(errList).To(BeEmpty())
			})

			It("should allow valid taints", func() {
				worker.Taints = []corev1.Taint{{
					Key:    "my-taint-1",
					Effect: "NoSchedule",
				}, {
					Key:    "my-taint-2",
					Effect: "NoExecute",
				}}

				errList := ValidateWorker(worker, kubernetes, shootNamespace, providerType, fldPath, false, true)

				Expect(errList).To(BeEmpty())
			})

			It("should forbid reserved taint keys", func() {
				worker.Taints = []corev1.Taint{{
					Key:    "node.gardener.cloud/critical-components-not-ready",
					Effect: "NoSchedule",
				}, {
					Key:    "node.gardener.cloud/critical-components-not-ready",
					Effect: "NoExecute",
				}, {
					Key:    "allowed-key",
					Effect: "NoExecute",
				}}

				errList := ValidateWorker(worker, kubernetes, shootNamespace, providerType, fldPath, false, true)

				Expect(errList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("workers[0].taints[0].key"),
						"Detail": Equal("taint key is reserved by gardener"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("workers[0].taints[1].key"),
						"Detail": Equal("taint key is reserved by gardener"),
					})),
				))
			})
		})

		Describe("#ValidateCloudProfileReference", func() {
			var fldPath *field.Path

			BeforeEach(func() {
				fldPath = field.NewPath("spec")
			})

			It("should not allow using no cloudProfile reference", func() {
				errList := ValidateCloudProfileReference(nil, nil, "", fldPath)

				Expect(errList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeRequired),
						"Field":  Equal("spec.cloudProfile.name"),
						"Detail": Equal("must specify a cloud profile"),
					}))))
			})

			It("should not allow using an empty cloudProfile reference", func() {
				cloudProfileReference := &core.CloudProfileReference{
					Kind: "",
					Name: "",
				}

				errList := ValidateCloudProfileReference(cloudProfileReference, nil, "", fldPath)

				Expect(errList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeRequired),
						"Field":  Equal("spec.cloudProfile.name"),
						"Detail": Equal("must specify a cloud profile"),
					}))))
			})

			It("should not allow using other Kind apart from CloudProfile and NamespacedCloudProfile", func() {
				cloudProfileReference := &core.CloudProfileReference{
					Kind: "Secret",
					Name: "my-profile",
				}

				errList := ValidateCloudProfileReference(cloudProfileReference, nil, "", fldPath)

				Expect(errList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeNotSupported),
						"Field":  Equal("spec.cloudProfile.kind"),
						"Detail": Equal("supported values: \"CloudProfile\", \"NamespacedCloudProfile\""),
					}))))
			})

			It("should allow creation using a CloudProfile", func() {
				cloudProfileReference := &core.CloudProfileReference{
					Kind: "CloudProfile",
					Name: "my-profile",
				}

				errList := ValidateCloudProfileReference(cloudProfileReference, nil, "", fldPath)

				Expect(errList).To(BeEmpty())
			})

			It("should allow creation using a NamespacedCloudProfile", func() {
				cloudProfileReference := &core.CloudProfileReference{
					Kind: "NamespacedCloudProfile",
					Name: "my-profile",
				}

				errList := ValidateCloudProfileReference(cloudProfileReference, nil, "", fldPath)

				Expect(errList).To(BeEmpty())
			})

			It("should still allow creation using the cloudProfileName for k8s < v1.34", func() {
				cloudProfileReference := &core.CloudProfileReference{
					Kind: "CloudProfile",
					Name: "my-profile",
				}

				errList := ValidateCloudProfileReference(cloudProfileReference, new(cloudProfileReference.Name), "v1.33.0", fldPath)

				Expect(errList).To(BeEmpty())
			})

			It("should not allow creation using the cloudProfileName for k8s >= v1.34", func() {
				cloudProfileReference := &core.CloudProfileReference{
					Kind: "CloudProfile",
					Name: "my-profile",
				}

				errList := ValidateCloudProfileReference(cloudProfileReference, new(cloudProfileReference.Name), "v1.34.0", fldPath)

				Expect(errList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal("spec.cloudProfileName"),
						"Detail": ContainSubstring("cloudProfileName field is no longer supported"),
					}))))
			})
		})

		Describe("update strategy validation", func() {
			var (
				worker             core.Worker
				fldPath            *field.Path
				testUpdateStrategy core.MachineUpdateStrategy = "testStrategy"
			)

			BeforeEach(func() {
				worker = core.Worker{
					Name:           "worker-1",
					MaxUnavailable: new(intstr.FromInt32(1)),
					Machine: core.Machine{
						Type: "xlarge",
						Image: &core.ShootMachineImage{
							Name:    "image-name",
							Version: "1.0.0",
						},
					},
				}

				fldPath = field.NewPath("workers").Index(0)
			})

			It("should fail if the update strategy is not supported", func() {
				worker.UpdateStrategy = new(testUpdateStrategy)

				Expect(ValidateWorker(worker, core.Kubernetes{}, shootNamespace, providerType, fldPath, false, true)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeNotSupported),
						"Field":  Equal("workers[0].updateStrategy"),
						"Detail": Equal("supported values: \"AutoInPlaceUpdate\", \"AutoRollingUpdate\", \"ManualInPlaceUpdate\""),
					})),
				))
			})

			It("should succeed if the update strategy is supported", func() {
				worker.UpdateStrategy = new(core.AutoInPlaceUpdate)

				Expect(ValidateWorker(worker, core.Kubernetes{}, shootNamespace, providerType, fldPath, false, true)).To(BeEmpty())
			})
		})

		Describe("#ValidateInPlaceUpdateStrategyOnCreation", func() {
			var (
				shoot = &core.Shoot{
					Spec: core.ShootSpec{
						Provider: core.Provider{
							Workers: []core.Worker{
								{
									Name: "worker-1",
									Machine: core.Machine{
										Type: "xlarge",
									},
									UpdateStrategy: new(core.AutoInPlaceUpdate),
								},
								{
									Name: "worker-2",
									Machine: core.Machine{
										Type: "xlarge",
									},
									UpdateStrategy: new(core.ManualInPlaceUpdate),
								},
							},
						},
					},
				}
			)

			It("should not allow to set update strategy to AutoInPlaceUpdate/ManualInPlaceUpdate if feature gate is disabled", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, false))

				Expect(ValidateInPlaceUpdateStrategyOnCreation(shoot)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[0].updateStrategy"),
						"Detail": Equal("can not configure `AutoInPlaceUpdate` or `ManualInPlaceUpdate` update strategies when the `InPlaceNodeUpdates` feature gate is disabled."),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.provider.workers[1].updateStrategy"),
						"Detail": Equal("can not configure `AutoInPlaceUpdate` or `ManualInPlaceUpdate` update strategies when the `InPlaceNodeUpdates` feature gate is disabled."),
					})),
				))
			})

			It("should allow to set update strategy to AutoInPlaceUpdate/ManualInPlaceUpdate if feature gate is enabled", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))

				Expect(ValidateInPlaceUpdateStrategyOnCreation(shoot)).To(BeEmpty())
			})
		})

		Describe("#ValidateAutoPreservationParameters", func() {
			var (
				shoot = &core.Shoot{
					Spec: core.ShootSpec{
						Provider: core.Provider{
							Workers: []core.Worker{
								{
									Name: "worker-1",
									MachineControllerManagerSettings: &core.MachineControllerManagerSettings{
										AutoPreserveFailedMachineMax: new(int32(2)),
									},
									Maximum: 4,
								},
								{
									Name: "worker-2",
									MachineControllerManagerSettings: &core.MachineControllerManagerSettings{
										AutoPreserveFailedMachineMax: new(int32(3)),
									},
									Maximum: 4,
								},
							},
						},
						Kubernetes: core.Kubernetes{
							ClusterAutoscaler: &core.ClusterAutoscaler{},
						},
					},
				}

				fldPath = field.NewPath("spec", "kubernetes", "clusterAutoscaler", "maxTotalUnreadyPercentage")
			)

			It("should not allow to set clusterAutoscaler maxTotalUnreadyPercentage to a smaller value than both worker's autoPreserveFailedMachineMax/Maximum", func() {
				shoot.Spec.Kubernetes.ClusterAutoscaler.MaxTotalUnreadyPercentage = new(40.000)

				Expect(ValidateAutoPreservationParameters(shoot.Spec.Provider.Workers, shoot.Spec.Kubernetes.ClusterAutoscaler.MaxTotalUnreadyPercentage, fldPath)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.clusterAutoscaler.maxTotalUnreadyPercentage"),
						"Detail": Equal("cannot be less than autoPreserveFailedMachineMax/Maximum for worker worker-1"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.clusterAutoscaler.maxTotalUnreadyPercentage"),
						"Detail": Equal("cannot be less than autoPreserveFailedMachineMax/Maximum for worker worker-2"),
					})),
				))
			})

			It("should not allow to set clusterAutoscaler maxTotalUnreadyPercentage to a smaller value than a worker's autoPreserveFailedMachineMax/Maximum", func() {
				shoot.Spec.Kubernetes.ClusterAutoscaler.MaxTotalUnreadyPercentage = new(60.000)

				Expect(ValidateAutoPreservationParameters(shoot.Spec.Provider.Workers, shoot.Spec.Kubernetes.ClusterAutoscaler.MaxTotalUnreadyPercentage, fldPath)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("spec.kubernetes.clusterAutoscaler.maxTotalUnreadyPercentage"),
						"Detail": Equal("cannot be less than autoPreserveFailedMachineMax/Maximum for worker worker-2"),
					})),
				))
			})

			It("should allow setting clusterAutoscaler maxTotalUnreadyPercentage to a larger value than all worker's autoPreserveFailedMachineMax/Maximum", func() {
				shoot.Spec.Kubernetes.ClusterAutoscaler.MaxTotalUnreadyPercentage = new(80.000)

				errList := ValidateAutoPreservationParameters(shoot.Spec.Provider.Workers, shoot.Spec.Kubernetes.ClusterAutoscaler.MaxTotalUnreadyPercentage, fldPath)
				Expect(errList).To(BeEmpty())
			})
		})

		Describe("machine controller manager settings validation", func() {
			var (
				worker  core.Worker
				fldPath *field.Path
			)

			BeforeEach(func() {
				worker = core.Worker{
					Name:           "worker-1",
					MaxUnavailable: new(intstr.FromInt32(1)),
					Machine: core.Machine{
						Type: "xlarge",
						Image: &core.ShootMachineImage{
							Name:    "image-name",
							Version: "1.0.0",
						},
					},
				}

				fldPath = field.NewPath("workers").Index(0)
			})

			It("should succeed if MachineControllerManagerSettings is nil", func() {
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(BeEmpty())
			})

			It("should allow setting DisableHealthTimeout to false for update strategy AutoRollingUpdate", func() {
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					DisableHealthTimeout: new(false),
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(BeEmpty())
			})

			It("should forbid setting DisableHealthTimeout to true for update strategy AutoRollingUpdate", func() {
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					DisableHealthTimeout: new(true),
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("workers[0].machineControllerManagerSettings.disableHealthTimeout"),
					"Detail": Equal("can only be set to true when the update strategy is `AutoInPlaceUpdate` or `ManualInPlaceUpdate`"),
				}))))
			})

			It("should allow setting DisableHealthTimeout to false for update strategy AutoInPlaceUpdate", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
				worker.UpdateStrategy = new(core.AutoInPlaceUpdate)
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					DisableHealthTimeout: new(false),
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(BeEmpty())
			})

			It("should allow setting DisableHealthTimeout to true for update strategy AutoInPlaceUpdate", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
				worker.UpdateStrategy = new(core.AutoInPlaceUpdate)
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					DisableHealthTimeout: new(true),
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(BeEmpty())
			})

			It("should forbid setting MachineDrainTimeout to a negative value", func() {
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					MachineDrainTimeout: &metav1.Duration{Duration: time.Minute * -2},
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers[0].machineControllerManagerSettings.machineDrainTimeout"),
					"Detail": Equal("must be non-negative"),
				}))))
			})

			It("should forbid setting MachineHealthTimeout to a negative value", func() {
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					MachineHealthTimeout: &metav1.Duration{Duration: time.Minute * -2},
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers[0].machineControllerManagerSettings.machineHealthTimeout"),
					"Detail": Equal("must be non-negative"),
				}))))
			})

			It("should forbid setting MachineCreationTimeout to a negative value", func() {
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					MachineCreationTimeout: &metav1.Duration{Duration: time.Minute * -2},
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers[0].machineControllerManagerSettings.machineCreationTimeout"),
					"Detail": Equal("must be non-negative"),
				}))))
			})

			It("should forbid setting MachineInPlaceUpdateTimeout if update strategy is AutoRollingUpdate", func() {
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					MachineInPlaceUpdateTimeout: &metav1.Duration{Duration: time.Minute * 2},
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("workers[0].machineControllerManagerSettings.inPlaceUpdateTimeout"),
					"Detail": Equal("can only be set when the update strategy is `AutoInPlaceUpdate` or `ManualInPlaceUpdate`"),
				}))))
			})

			It("should allow setting MachineInPlaceUpdateTimeout to positive value for update strategy AutoInPlaceUpdate", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
				worker.UpdateStrategy = new(core.AutoInPlaceUpdate)
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					MachineInPlaceUpdateTimeout: &metav1.Duration{Duration: time.Minute * 2},
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(BeEmpty())
			})

			It("should forbid setting MachineInPlaceUpdateTimeout to negative value for update strategy AutoInPlaceUpdate", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
				worker.UpdateStrategy = new(core.AutoInPlaceUpdate)
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					MachineInPlaceUpdateTimeout: &metav1.Duration{Duration: time.Minute * -2},
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers[0].machineControllerManagerSettings.inPlaceUpdateTimeout"),
					"Detail": Equal("must be non-negative"),
				}))))
			})
			It("should forbid setting MaxEvictRetries to a negative value", func() {
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					MaxEvictRetries: new(int32(-2)),
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(field.Invalid(field.NewPath("workers[0].machineControllerManagerSettings.maxEvictRetries"), int64(-2), "must be greater than or equal to 0").WithOrigin("minimum")))
			})

			It("should forbid setting machinePreserveTimeout to negative value", func() {
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					MachinePreserveTimeout: &metav1.Duration{Duration: time.Minute * -2},
				}

				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers[0].machineControllerManagerSettings.machinePreserveTimeout"),
					"Detail": Equal("must be non-negative"),
				}))))
			})

			It("should allow setting autoPreserveFailedMachineMax to maximum if system components are not allowed", func() {
				worker.SystemComponents = &core.WorkerSystemComponents{Allow: false}
				worker.Maximum = 4
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					AutoPreserveFailedMachineMax: new(worker.Maximum),
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(BeEmpty())
			})

			It("should allow setting autoPreserveFailedMachineMax to maximum-1 if system components are allowed", func() {
				worker.SystemComponents = &core.WorkerSystemComponents{Allow: true}
				worker.Maximum = 4
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					AutoPreserveFailedMachineMax: new(worker.Maximum - 1),
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(BeEmpty())
			})

			It("should not allow setting autoPreserveFailedMachineMax > maximum if system components are not allowed", func() {
				worker.SystemComponents = &core.WorkerSystemComponents{Allow: false}
				worker.Maximum = 4
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					AutoPreserveFailedMachineMax: new(worker.Maximum + 1),
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers[0].machineControllerManagerSettings.autoPreserveFailedMachineMax"),
					"Detail": Equal("must not be greater than maximum value"),
				}))))
			})

			It("should not allow setting autoPreserveFailedMachineMax > maximum -1 if system components are allowed", func() {
				worker.SystemComponents = &core.WorkerSystemComponents{Allow: true}
				worker.Maximum = 4
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					AutoPreserveFailedMachineMax: new(worker.Maximum + 1),
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers[0].machineControllerManagerSettings.autoPreserveFailedMachineMax"),
					"Detail": Equal("must not be greater than maximum-1 value when system components are allowed, need at least one machine to run system components"),
				}))))
			})

			It("should allow setting autoPreserveFailedMachineMax to 0", func() {
				worker.SystemComponents = &core.WorkerSystemComponents{Allow: true}
				worker.Maximum = 4
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					AutoPreserveFailedMachineMax: new(int32(0)),
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(BeEmpty())
			})

			It("should not allow setting autoPreserveFailedMachineMax to negative value", func() {
				worker.SystemComponents = &core.WorkerSystemComponents{Allow: true}
				worker.Maximum = 4
				worker.MachineControllerManagerSettings = &core.MachineControllerManagerSettings{
					AutoPreserveFailedMachineMax: new(int32(-1)),
				}
				errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, fldPath, false, true)
				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers[0].machineControllerManagerSettings.autoPreserveFailedMachineMax"),
					"Detail": Equal("must not be negative"),
				}))))
			})
		})
	})
	It("should fail when priority is set to value less than -1", func() {
		worker := core.Worker{
			Name: "worker",
			Machine: core.Machine{
				Type: "xlarge",
				Image: &core.ShootMachineImage{
					Name:    "image-name",
					Version: "1.0.0",
				},
			},
			MaxUnavailable: new(intstr.FromInt(1)),
			Priority:       new(int32(-2)),
		}

		errList := ValidateWorker(worker, core.Kubernetes{Version: ""}, shootNamespace, providerType, nil, false, true)
		Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
			"Type":   Equal(field.ErrorTypeInvalid),
			"Field":  Equal("priority"),
			"Detail": Equal("can not be less than -1"),
		}))))
	})

	DescribeTable("sysctl setting validation", func(sysctls map[string]string, matcher gomegatypes.GomegaMatcher) {
		errList := ValidateSysctls(sysctls, field.NewPath("sysctls"))
		Expect(errList).To(matcher)
	},
		Entry("accept valid sysctl keys",
			map[string]string{
				"foo.bar":                        "123",
				"fs.aio-nr":                      "192",
				"fs.binfmt_misc.python3/13":      "enabled",
				"net.ipv4.conf.eth0.forwarding":  "1",
				"net.ipv4.tcp_mem":               "374874	499832	749748",
				"-net.ipv4.conf.all.proxy_arp":   "0",
				"net.ipv4.conf.*.route_localnet": "1",
			},
			BeEmpty(),
		),
		Entry("reject invalid sysctl keys not matching regex",
			map[string]string{
				".foo.bar":   "123",
				"foo..bar":   "abc",
				"foo.bar.":   "123",
				"foo.bar_":   "abc",
				"foo.bar/":   "123",
				"foo.bar-":   "abc",
				"foo\"bar":   "123",
				"foo=bar":    "abc",
				"foo;bar":    "123",
				"foo.**.bar": "abc",
				"foo.bar*":   "123",
				"foo.bar.*":  "abc",
				"_foo.bar":   "123",
				"/foo.bar":   "abc",
			}, SatisfyAll(
				HaveLen(14),
				HaveEach(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  ContainSubstring("sysctls."),
					"Detail": ContainSubstring("sysctl key must must match regex"),
				}))),
			),
		),
		Entry("reject sysctl keys with too long subkeys",
			map[string]string{
				func(size int) string {
					// create a very long string
					var b strings.Builder
					for range size {
						fmt.Fprint(&b, "s")
					}
					return b.String()
				}(256): "abc",
			}, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeInvalid),
				"Field":  ContainSubstring("sysctls.sss"),
				"Detail": Equal("sub key of sysctl must not exceed 255 bytes"),
			}))),
		),
		Entry("reject empty sysctl values",
			map[string]string{
				"foo": "",
			}, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("sysctls.foo"),
				})),
			),
		),
	)

	Describe("#ValidateWorkers", func() {
		It("should succeed checking workers", func() {
			workers := []core.Worker{
				{Name: "worker1"},
				{Name: "worker2"},
			}

			Expect(ValidateWorkers(workers, false, nil)).To(BeEmpty())
		})

		It("should fail because worker name is duplicated", func() {
			workers := []core.Worker{
				{Name: "worker1"},
				{Name: "worker2"},
				{Name: "worker1"},
			}

			Expect(ValidateWorkers(workers, false, field.NewPath("workers"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("workers[2].name"),
				})),
			))
		})

		It("should fail because more than one worker pool is marked for control plane components", func() {
			workers := []core.Worker{
				{Name: "worker1", Minimum: 1, ControlPlane: &core.WorkerControlPlane{}},
				{Name: "worker2", Minimum: 1, ControlPlane: &core.WorkerControlPlane{}},
			}

			Expect(ValidateWorkers(workers, false, field.NewPath("workers"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("workers[1].controlPlane"),
				})),
			))
		})

		It("should fail because a self-hosted shoot with unmanaged infra uses a non-AutoInPlaceUpdate strategy", func() {
			autoRolling := core.AutoRollingUpdate
			workers := []core.Worker{
				{Name: "worker1", Minimum: 1, ControlPlane: &core.WorkerControlPlane{}},
				{Name: "worker2", Minimum: 1, UpdateStrategy: &autoRolling},
			}

			Expect(ValidateWorkers(workers, false, field.NewPath("workers"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("workers[1].updateStrategy"),
				})),
			))
		})

		It("should succeed for a self-hosted shoot with unmanaged infra and AutoInPlaceUpdate strategy", func() {
			autoInPlace := core.AutoInPlaceUpdate
			workers := []core.Worker{
				{Name: "worker1", Minimum: 1, ControlPlane: &core.WorkerControlPlane{}},
				{Name: "worker2", Minimum: 1, UpdateStrategy: &autoInPlace},
			}

			Expect(ValidateWorkers(workers, false, field.NewPath("workers"))).To(BeEmpty())
		})

		It("should not restrict update strategy for a self-hosted shoot with managed infra", func() {
			autoRolling := core.AutoRollingUpdate
			workers := []core.Worker{
				{Name: "worker1", Minimum: 1, ControlPlane: &core.WorkerControlPlane{}},
				{Name: "worker2", Minimum: 1, UpdateStrategy: &autoRolling},
			}

			Expect(ValidateWorkers(workers, true, field.NewPath("workers"))).To(BeEmpty())
		})

		It("should fail for a self-hosted shoot when total minimum is less than 2", func() {
			workers := []core.Worker{
				{Name: "worker1", Minimum: 1, ControlPlane: &core.WorkerControlPlane{}},
			}

			Expect(ValidateWorkers(workers, false, field.NewPath("workers"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers"),
					"Detail": ContainSubstring("must have a total minimum of at least 2 worker nodes"),
				})),
			))
		})

		It("should fail for a self-hosted shoot when control-plane pool min=1 and additional pool min=0", func() {
			workers := []core.Worker{
				{Name: "worker1", Minimum: 1, ControlPlane: &core.WorkerControlPlane{}},
				{Name: "worker2", Minimum: 0},
			}

			Expect(ValidateWorkers(workers, false, field.NewPath("workers"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers"),
					"Detail": ContainSubstring("must have a total minimum of at least 2 worker nodes"),
				})),
			))
		})

		It("should succeed for a self-hosted shoot when control-plane pool has min>1", func() {
			workers := []core.Worker{
				{Name: "worker1", Minimum: 2, ControlPlane: &core.WorkerControlPlane{}},
			}

			Expect(ValidateWorkers(workers, false, field.NewPath("workers"))).To(BeEmpty())
		})

		It("should enforce minimum node count for a self-hosted shoot with managed infra", func() {
			workers := []core.Worker{
				{Name: "worker1", Minimum: 1, ControlPlane: &core.WorkerControlPlane{}},
			}

			Expect(ValidateWorkers(workers, true, field.NewPath("workers"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers"),
					"Detail": ContainSubstring("must have a total minimum of at least 2 worker nodes"),
				})),
			))
		})
	})

	Describe("#ValidateSystemComponentWorkers", func() {
		const (
			zero = iota
			one
			two
			three
		)

		DescribeTable("validate that at least one active worker pool is configured",
			func(min1, max1, min2, max2 int, matcher gomegatypes.GomegaMatcher) {
				systemComponents := &core.WorkerSystemComponents{
					Allow: true,
				}
				workers := []core.Worker{
					{
						Name:             "one",
						Minimum:          int32(min1),
						Maximum:          int32(max1),
						SystemComponents: systemComponents,
					},
					{
						Name:             "two",
						Minimum:          int32(min2),
						Maximum:          int32(max2),
						SystemComponents: systemComponents,
					},
				}

				Expect(ValidateSystemComponentWorkers(workers, field.NewPath("workers"))).To(matcher)
			},

			Entry("at least one worker pool min>0, max>0", zero, zero, one, one, BeEmpty()),
			Entry("all worker pools min=max=0", zero, zero, zero, zero, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("workers"),
					"Detail": ContainSubstring("at least one active (workers[i].maximum > 0) worker pool with systemComponents.allow=true needed"),
				})),
			)),
		)

		DescribeTable("validate that at least one worker pool is able to host system components",
			func(min1, max1, min2, max2 int, allowSystemComponents1, allowSystemComponents2 bool, matcher gomegatypes.GomegaMatcher) {
				workers := []core.Worker{
					{
						Name:    "one-active",
						Minimum: int32(min1),
						Maximum: int32(max1),
						SystemComponents: &core.WorkerSystemComponents{
							Allow: allowSystemComponents1,
						},
					},
					{
						Name:    "two-active",
						Minimum: int32(min2),
						Maximum: int32(max2),
						SystemComponents: &core.WorkerSystemComponents{
							Allow: allowSystemComponents2,
						},
					},
				}

				Expect(ValidateSystemComponentWorkers(workers, field.NewPath("workers"))).To(matcher)
			},

			Entry("all worker pools min=max=0", zero, zero, zero, zero, true, true, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("workers"),
					"Detail": ContainSubstring("at least one active (workers[i].maximum > 0) worker pool with systemComponents.allow=true needed"),
				})),
			)),
			Entry("at least one worker pool allows system components", zero, zero, one, one, true, true, BeEmpty()),
		)

		DescribeTable("validate maximum node count",
			func(max1, max2 int, allowSystemComponents1, allowSystemComponents2 bool, zones1, zones2 []string, matcher gomegatypes.GomegaMatcher) {
				workers := []core.Worker{
					{
						Name:    "one-active",
						Minimum: one,
						Maximum: int32(max1),
						SystemComponents: &core.WorkerSystemComponents{
							Allow: allowSystemComponents1,
						},
						Zones: zones1,
					},
					{
						Name:    "two-active",
						Minimum: one,
						Maximum: int32(max2),
						SystemComponents: &core.WorkerSystemComponents{
							Allow: allowSystemComponents2,
						},
						Zones: zones2,
					},
				}

				Expect(ValidateSystemComponentWorkers(workers, field.NewPath("workers"))).To(matcher)
			},

			Entry("maximum == len(zones)", three, one, true, false, []string{"1", "2", "3"}, []string{"1"}, BeEmpty()),
			Entry("maximum == len(zones) with multiple system component worker pools and smaller group first", one, three, true, true, []string{"1", "2", "3"}, []string{"1", "2", "3"}, BeEmpty()),
			Entry("maximum == len(zones) with multiple system component worker pools and smaller group last", three, one, true, true, []string{"1", "2", "3"}, []string{"1", "2", "3"}, BeEmpty()),
			Entry("maximum < len(zones)", two, one, true, false, []string{"1", "2", "3"}, []string{"1"}, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("workers[0].maximum"),
				})),
			)),
			Entry("maximum < len(zones) with multiple system component worker pools in different zones", two, one, true, true, []string{"1", "2", "3"}, []string{"3", "4", "5"}, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("workers[0].maximum"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("workers[1].maximum"),
				})),
			)),
			Entry("maximum < len(zones) with multiple system component worker pools in same zones", two, one, true, false, []string{"1", "2", "3"}, []string{"3", "1", "2"}, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("workers[0].maximum"),
				})),
			)),
		)

		Context("systemComponents setting", func() {
			var workers []core.Worker

			BeforeEach(func() {
				workers = []core.Worker{
					{
						Name:    "control-plane",
						Minimum: three,
						Maximum: three,
						SystemComponents: &core.WorkerSystemComponents{
							Allow: true,
						},
						ControlPlane: &core.WorkerControlPlane{},
					},
					{
						Name:    "system-components",
						Minimum: one,
						Maximum: three,
						SystemComponents: &core.WorkerSystemComponents{
							Allow: true,
						},
					},
				}
			})

			It("should allow systemComponents on control plane worker pool", func() {
				Expect(ValidateSystemComponentWorkers(workers, field.NewPath("workers"))).To(BeEmpty())
			})

			It("should allow unset systemComponents on control plane worker pool", func() {
				workers[0].SystemComponents = nil

				Expect(ValidateSystemComponentWorkers(workers, field.NewPath("workers"))).To(BeEmpty())
			})

			It("should forbid disallowing systemComponents on the control plane worker pool", func() {
				workers[0].SystemComponents = &core.WorkerSystemComponents{Allow: false}

				Expect(ValidateSystemComponentWorkers(workers, field.NewPath("workers"))).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("workers[0].systemComponents.allow"),
					"Detail": ContainSubstring("the control plane worker pool must allow system components"),
				}))))
			})

			It("should allow systemComponents on non control-plane worker pool if its zones are equal to the control-plane worker pool zones", func() {
				workers[0].Zones = []string{"1"}
				workers[1].Zones = []string{"1"}

				Expect(ValidateSystemComponentWorkers(workers, field.NewPath("workers"))).To(BeEmpty())
			})

			It("should allow systemComponents on worker pools whose zones are a subset of the control-plane worker pool zones", func() {
				workers[0].Zones = []string{"1", "2"}
				workers[1].Zones = []string{"1"}

				Expect(ValidateSystemComponentWorkers(workers, field.NewPath("workers"))).To(BeEmpty())
			})

			It("should forbid systemComponents on worker pools whose zones are not a subset of the control-plane worker pool zones", func() {
				workers[0].Zones = []string{"1"}
				workers[1].Zones = []string{"1", "2"}

				Expect(ValidateSystemComponentWorkers(workers, field.NewPath("workers"))).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("workers[1].systemComponents"),
					"Detail": ContainSubstring("workers that enable systemComponents must use a subset of the zones of control plane worker"),
				}))))
			})
		})
	})

	Describe("#ValidateKubeletConfiguration", func() {
		validResourceQuantityValueMi := "100Mi"
		validResourceQuantityValueKi := "100"
		invalidResourceQuantityValue := "-100Mi"
		validPercentValue := "5%"
		invalidPercentValueLow := "-5%"
		invalidPercentValueHigh := "110%"
		invalidValue := "5X"

		DescribeTable("CPUManagerPolicy",
			func(cpuManagerPolicy *string, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					CPUManagerPolicy: cpuManagerPolicy,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", field.NewPath("kubelet"))
				Expect(errList).To(matcher)
			},
			Entry("should allow empty cpuManagerPolicy", nil, BeEmpty()),
			Entry("should allow cpuManagerPolicy to be 'none'", new("none"), BeEmpty()),
			Entry("should allow cpuManagerPolicy to be 'static'", new("static"), BeEmpty()),
			Entry("should not allow cpuManagerPolicy to be 'foo'", new("foo"), ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeNotSupported),
				"Field":  Equal("kubelet.cpuManagerPolicy"),
				"Detail": Equal("supported values: \"none\", \"static\""),
			})))),
		)

		DescribeTable("StreamingConnectionIdleTimeout",
			func(streamingConnectionIdleTimeout *metav1.Duration, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					StreamingConnectionIdleTimeout: streamingConnectionIdleTimeout,
				}
				errList := ValidateKubeletConfig(kubeletConfig, "", nil)
				Expect(errList).To(matcher)
			},

			Entry("should allow empty streamingConnectionIdleTimeout", nil, BeEmpty()),
			Entry("should allow streamingConnectionIdleTimeout to be in the 30s - 4h range", &metav1.Duration{Duration: time.Minute * 5}, BeEmpty()),
			Entry("should not allow streamingConnectionIdleTimeout to be with default metav1.Duration value", &metav1.Duration{}, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeInvalid),
				"Field":  Equal("streamingConnectionIdleTimeout"),
				"Detail": Equal("value must be between 30s and 4h"),
			})))),
			Entry("should not allow streamingConnectionIdleTimeout to be lower than 30s", &metav1.Duration{Duration: time.Second}, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeInvalid),
				"Field":  Equal("streamingConnectionIdleTimeout"),
				"Detail": Equal("value must be between 30s and 4h"),
			})))),
			Entry("should not allow streamingConnectionIdleTimeout to be greater than 4h", &metav1.Duration{Duration: time.Minute * 241}, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeInvalid),
				"Field":  Equal("streamingConnectionIdleTimeout"),
				"Detail": Equal("value must be between 30s and 4h"),
			})))),
		)

		DescribeTable("MemorySwap",
			func(allowSwap bool, swapBehavior *string, version string, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{}
				if swapBehavior != nil {
					kubeletConfig.MemorySwap = &core.MemorySwapConfiguration{SwapBehavior: (*core.SwapBehavior)(swapBehavior)}
				}

				kubeletConfig.FailSwapOn = new(true)

				if allowSwap {
					kubeletConfig.FeatureGates = map[string]bool{"NodeSwap": true}
					kubeletConfig.FailSwapOn = new(false)
				}

				errList := ValidateKubeletConfig(kubeletConfig, version, nil)
				Expect(errList).To(matcher)
			},

			Entry("should allow empty memory swap", false, nil, "1.35", BeEmpty()),
			Entry("should allow empty memory swap - NodeSwap set and FailSwap=false", true, nil, "1.35", BeEmpty()),
			Entry("should allow LimitedSwap behavior", true, new("LimitedSwap"), "1.35", BeEmpty()),
			Entry("should forbid random behavior", true, new("MagicSwap"), "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeNotSupported),
					"Field":  Equal("memorySwap.swapBehavior"),
					"Detail": Equal("supported values: \"NoSwap\", \"LimitedSwap\""),
				})),
			)),
			Entry("should allow NoSwap behavior", true, new("NoSwap"), "1.35", BeEmpty()),
			Entry("should forbid configuration of swap behaviour if either the feature gate NodeSwap is not set or FailSwap=true", false, new("LimitedSwap"), "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("memorySwap"),
					"Detail": Equal("configuring swap behaviour is not available when the kubelet is configured with 'FailSwapOn=true'"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("memorySwap"),
					"Detail": Equal("configuring swap behaviour is not available when kubelet's 'NodeSwap' feature gate is not set"),
				}))),
			),
		)

		DescribeTable("ImagePullCredentialsVerificationPolicy",
			func(policy *string, featureGates map[string]bool, version string, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					KubernetesConfig: core.KubernetesConfig{
						FeatureGates: featureGates,
					},
				}
				if policy != nil {
					kubeletConfig.ImagePullCredentialsVerificationPolicy = (*core.ImagePullCredentialsVerificationPolicy)(policy)
				}

				errList := ValidateKubeletConfig(kubeletConfig, version, nil)
				Expect(errList).To(matcher)
			},

			Entry("should allow empty policy", nil, nil, "1.35", BeEmpty()),
			Entry("should allow NeverVerify on 1.35", new("NeverVerify"), nil, "1.35", BeEmpty()),
			Entry("should allow NeverVerifyPreloadedImages on 1.35", new("NeverVerifyPreloadedImages"), nil, "1.35", BeEmpty()),
			Entry("should allow NeverVerifyAllowlistedImages on 1.35", new("NeverVerifyAllowlistedImages"), nil, "1.35", BeEmpty()),
			Entry("should allow AlwaysVerify on 1.35", new("AlwaysVerify"), nil, "1.35", BeEmpty()),
			Entry("should allow the policy when the feature gate is explicitly enabled", new("NeverVerify"), map[string]bool{"KubeletEnsureSecretPulledImages": true}, "1.35", BeEmpty()),
			Entry("should forbid the field on Kubernetes < 1.35", new("NeverVerify"), nil, "1.34", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("imagePullCredentialsVerificationPolicy"),
					"Detail": Equal("imagePullCredentialsVerificationPolicy is only available for Kubernetes versions >= 1.35"),
				}))),
			),
			Entry("should forbid the policy when the KubeletEnsureSecretPulledImages feature gate is disabled", new("NeverVerify"), map[string]bool{"KubeletEnsureSecretPulledImages": false}, "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("imagePullCredentialsVerificationPolicy"),
					"Detail": Equal("imagePullCredentialsVerificationPolicy may not be set when the KubeletEnsureSecretPulledImages feature gate is disabled"),
				}))),
			),
			Entry("should forbid an unsupported value", new("MagicVerify"), nil, "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("imagePullCredentialsVerificationPolicy"),
				}))),
			),
		)

		DescribeTable("PreloadedImagesVerificationAllowlist",
			func(policy *string, allowlist []string, version string, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					PreloadedImagesVerificationAllowlist: allowlist,
				}
				if policy != nil {
					kubeletConfig.ImagePullCredentialsVerificationPolicy = (*core.ImagePullCredentialsVerificationPolicy)(policy)
				}

				errList := ValidateKubeletConfig(kubeletConfig, version, nil)
				Expect(errList).To(matcher)
			},

			Entry("should allow an empty allowlist", new("NeverVerifyAllowlistedImages"), nil, "1.35", BeEmpty()),
			Entry("should allow the allowlist with NeverVerifyAllowlistedImages on 1.35", new("NeverVerifyAllowlistedImages"), []string{"registry.example.com/foo", "registry.example.com/bar/*"}, "1.35", BeEmpty()),
			Entry("should forbid the policy (and hence the allowlist) on Kubernetes < 1.35", new("NeverVerifyAllowlistedImages"), []string{"registry.example.com/foo"}, "1.34", ContainElement(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("imagePullCredentialsVerificationPolicy"),
					"Detail": Equal("imagePullCredentialsVerificationPolicy is only available for Kubernetes versions >= 1.35"),
				}))),
			),
			Entry("should forbid the allowlist when policy is not NeverVerifyAllowlistedImages", new("NeverVerifyPreloadedImages"), []string{"registry.example.com/foo"}, "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("preloadedImagesVerificationAllowlist"),
					"Detail": Equal("preloadedImagesVerificationAllowlist may only be set when imagePullCredentialsVerificationPolicy is set to NeverVerifyAllowlistedImages"),
				}))),
			),
			Entry("should forbid the allowlist when policy is not set", nil, []string{"registry.example.com/foo"}, "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("preloadedImagesVerificationAllowlist"),
					"Detail": Equal("preloadedImagesVerificationAllowlist may only be set when imagePullCredentialsVerificationPolicy is set to NeverVerifyAllowlistedImages"),
				}))),
			),
			Entry("should forbid an entry with leading/trailing spaces", new("NeverVerifyAllowlistedImages"), []string{" registry.example.com/foo"}, "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("preloadedImagesVerificationAllowlist[0]"),
					"Detail": Equal("leading/trailing spaces are not allowed"),
				}))),
			),
			Entry("should forbid an empty entry", new("NeverVerifyAllowlistedImages"), []string{""}, "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("preloadedImagesVerificationAllowlist[0]"),
					"Detail": Equal("the supplied pattern is too short"),
				}))),
			),
			Entry("should forbid a non-suffix wildcard", new("NeverVerifyAllowlistedImages"), []string{"registry.example.com/*/foo"}, "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("preloadedImagesVerificationAllowlist[0]"),
					"Detail": Equal("not a valid wildcard pattern, only patterns ending with '/*' are allowed"),
				}))),
			),
			Entry("should forbid a wildcard without a registry hostname", new("NeverVerifyAllowlistedImages"), []string{"/*"}, "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("preloadedImagesVerificationAllowlist[0]"),
					"Detail": Equal("at least registry hostname is required"),
				}))),
			),
			Entry("should forbid an entry with a tag", new("NeverVerifyAllowlistedImages"), []string{"registry.example.com/foo:latest"}, "1.35", ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("preloadedImagesVerificationAllowlist[0]"),
					"Detail": Equal("neither tag nor digest is accepted in an image reference"),
				}))),
			),
		)

		DescribeTable("EvictionHard & EvictionSoft",
			func(memoryAvailable, imagefsAvailable, imagefsInodesFree, nodefsAvailable, nodefsInodesFree string, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					EvictionHard: &core.KubeletConfigEviction{
						MemoryAvailable:   &memoryAvailable,
						ImageFSAvailable:  &imagefsAvailable,
						ImageFSInodesFree: &imagefsInodesFree,
						NodeFSAvailable:   &nodefsAvailable,
						NodeFSInodesFree:  &nodefsInodesFree,
					},
					EvictionSoft: &core.KubeletConfigEviction{
						MemoryAvailable:   &memoryAvailable,
						ImageFSAvailable:  &imagefsAvailable,
						ImageFSInodesFree: &imagefsInodesFree,
						NodeFSAvailable:   &nodefsAvailable,
						NodeFSInodesFree:  &nodefsInodesFree,
					},
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(matcher)
			},

			Entry("valid configuration", validResourceQuantityValueMi, validResourceQuantityValueKi, validPercentValue, validPercentValue, validPercentValue, BeEmpty()),
			Entry("only allow resource.Quantity or percent value for any value", invalidValue, validPercentValue, validPercentValue, validPercentValue, validPercentValue, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionHard.memoryAvailable").String()),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionSoft.memoryAvailable").String()),
				})))),
			Entry("do not allow negative resource.Quantity", invalidResourceQuantityValue, validPercentValue, validPercentValue, validPercentValue, validPercentValue, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionHard.memoryAvailable").String()),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionSoft.memoryAvailable").String()),
				})))),
			Entry("do not allow negative percentages", invalidPercentValueLow, validPercentValue, validPercentValue, validPercentValue, validPercentValue, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionHard.memoryAvailable").String()),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionSoft.memoryAvailable").String()),
				})))),
			Entry("do not allow percentages > 100", invalidPercentValueHigh, validPercentValue, validPercentValue, validPercentValue, validPercentValue, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionHard.memoryAvailable").String()),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionSoft.memoryAvailable").String()),
				})))),
		)

		Describe("pod pids limits", func() {
			It("should ensure pod pids limits are non-negative", func() {
				var podPIDsLimit int64 = -1
				kubeletConfig := core.KubeletConfig{
					PodPIDsLimit: &podPIDsLimit,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("podPIDsLimit"),
				}))))
			})

			It("should ensure pod pids limits are at least 100", func() {
				var podPIDsLimit int64 = 99
				kubeletConfig := core.KubeletConfig{
					PodPIDsLimit: &podPIDsLimit,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("podPIDsLimit"),
				}))))
			})

			It("should allow pod pids limits of at least 100", func() {
				var podPIDsLimit int64 = 100
				kubeletConfig := core.KubeletConfig{
					PodPIDsLimit: &podPIDsLimit,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(BeEmpty())
			})
		})

		validResourceQuantity := resource.MustParse(validResourceQuantityValueMi)
		invalidResourceQuantity := resource.MustParse(invalidResourceQuantityValue)

		DescribeTable("EvictionMinimumReclaim",
			func(memoryAvailable, imagefsAvailable, imagefsInodesFree, nodefsAvailable, nodefsInodesFree resource.Quantity, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					EvictionMinimumReclaim: &core.KubeletConfigEvictionMinimumReclaim{
						MemoryAvailable:   &memoryAvailable,
						ImageFSAvailable:  &imagefsAvailable,
						ImageFSInodesFree: &imagefsInodesFree,
						NodeFSAvailable:   &nodefsAvailable,
						NodeFSInodesFree:  &nodefsInodesFree,
					},
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(matcher)
			},

			Entry("valid configuration", validResourceQuantity, validResourceQuantity, validResourceQuantity, validResourceQuantity, validResourceQuantity, BeEmpty()),
			Entry("only allow positive resource.Quantity for any value", invalidResourceQuantity, validResourceQuantity, validResourceQuantity, validResourceQuantity, validResourceQuantity, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal(field.NewPath("evictionMinimumReclaim.memoryAvailable").String()),
			})))),
		)

		validDuration := metav1.Duration{Duration: 2 * time.Minute}
		invalidDuration := metav1.Duration{Duration: -2 * time.Minute}
		DescribeTable("KubeletConfigEvictionSoftGracePeriod",
			func(memoryAvailable, imagefsAvailable, imagefsInodesFree, nodefsAvailable, nodefsInodesFree metav1.Duration, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					EvictionSoftGracePeriod: &core.KubeletConfigEvictionSoftGracePeriod{
						MemoryAvailable:   &memoryAvailable,
						ImageFSAvailable:  &imagefsAvailable,
						ImageFSInodesFree: &imagefsInodesFree,
						NodeFSAvailable:   &nodefsAvailable,
						NodeFSInodesFree:  &nodefsInodesFree,
					},
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(matcher)
			},

			Entry("valid configuration", validDuration, validDuration, validDuration, validDuration, validDuration, BeEmpty()),
			Entry("only allow positive Duration for any value", invalidDuration, validDuration, validDuration, validDuration, validDuration, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionSoftGracePeriod.memoryAvailable").String()),
				})))),
		)

		DescribeTable("EvictionPressureTransitionPeriod",
			func(evictionPressureTransitionPeriod metav1.Duration, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					EvictionPressureTransitionPeriod: &evictionPressureTransitionPeriod,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(matcher)
			},

			Entry("valid configuration", validDuration, BeEmpty()),
			Entry("only allow positive Duration", invalidDuration, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionPressureTransitionPeriod").String()),
				})),
			)),
		)

		Context("reserved", func() {
			DescribeTable("KubeReserved",
				func(cpu, memory, ephemeralStorage, pid *resource.Quantity, matcher gomegatypes.GomegaMatcher) {
					kubeletConfig := core.KubeletConfig{
						KubeReserved: &core.KubeletConfigReserved{
							CPU:              cpu,
							Memory:           memory,
							EphemeralStorage: ephemeralStorage,
							PID:              pid,
						},
					}
					Expect(ValidateKubeletConfig(kubeletConfig, "", nil)).To(matcher)
				},

				Entry("valid configuration (cpu)", &validResourceQuantity, nil, nil, nil, BeEmpty()),
				Entry("valid configuration (memory)", nil, &validResourceQuantity, nil, nil, BeEmpty()),
				Entry("valid configuration (storage)", nil, nil, &validResourceQuantity, nil, BeEmpty()),
				Entry("valid configuration (pid)", nil, nil, nil, &validResourceQuantity, BeEmpty()),
				Entry("valid configuration (all)", &validResourceQuantity, &validResourceQuantity, &validResourceQuantity, &validResourceQuantity, BeEmpty()),
				Entry("only allow positive resource.Quantity for any value", &invalidResourceQuantity, &validResourceQuantity, &validResourceQuantity, &validResourceQuantity, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("kubeReserved.cpu").String()),
				})))),
			)
		})

		DescribeTable("ImageGCHighThresholdPercent",
			func(imageGCHighThresholdPercent int, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					ImageGCHighThresholdPercent: new(int32(imageGCHighThresholdPercent)),
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(matcher)
			},

			Entry("0 <= value <= 100", 1, BeEmpty()),
			Entry("value < 0", -1, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("imageGCHighThresholdPercent").String()),
				})),
			)),
			Entry("value > 100", 101, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("imageGCHighThresholdPercent").String()),
				})),
			)),
		)

		DescribeTable("ImageGCLowThresholdPercent",
			func(imageGCLowThresholdPercent int, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					ImageGCLowThresholdPercent: new(int32(imageGCLowThresholdPercent)),
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(matcher)
			},

			Entry("0 <= value <= 100", 1, BeEmpty()),
			Entry("value < 0", -1, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("imageGCLowThresholdPercent").String()),
				})),
			)),
			Entry("value > 100", 101, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("imageGCLowThresholdPercent").String()),
				})),
			)),
		)

		It("should prevent that imageGCLowThresholdPercent is not less than imageGCHighThresholdPercent", func() {
			kubeletConfig := core.KubeletConfig{
				ImageGCLowThresholdPercent:  new(int32(2)),
				ImageGCHighThresholdPercent: new(int32(1)),
			}

			errList := ValidateKubeletConfig(kubeletConfig, "", nil)

			Expect(errList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal(field.NewPath("imageGCLowThresholdPercent").String()),
				})),
			))
		})

		DescribeTable("ImageMinimumGCAge",
			func(imageMinimumGCAge metav1.Duration, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					ImageMinimumGCAge: &imageMinimumGCAge,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(matcher)
			},

			Entry("should allow nil value", nil, BeEmpty()),
			Entry("should allow positive duration", metav1.Duration{Duration: time.Minute}, BeEmpty()),
			Entry("should not allow negative duration", metav1.Duration{Duration: -time.Minute}, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("imageMinimumGCAge").String()),
				})),
			)),
		)

		DescribeTable("ImageMaximumGCAge",
			func(imageMaximumGCAge *metav1.Duration, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					ImageMaximumGCAge: imageMaximumGCAge,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(matcher)
			},

			Entry("should allow nil value", nil, BeEmpty()),
			Entry("should allow positive duration", &metav1.Duration{Duration: time.Minute}, BeEmpty()),
			Entry("should not allow negative duration", &metav1.Duration{Duration: -time.Minute}, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("imageMaximumGCAge").String()),
				})),
			)),
		)

		DescribeTable("EvictionMaxPodGracePeriod",
			func(evictionMaxPodGracePeriod int32, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					EvictionMaxPodGracePeriod: &evictionMaxPodGracePeriod,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(matcher)
			},

			Entry("valid configuration", int32(90), BeEmpty()),
			Entry("only allow positive number", int32(-3), ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("evictionMaxPodGracePeriod").String()),
				})),
			)),
		)

		DescribeTable("MaxPods",
			func(maxPods int32, matcher gomegatypes.GomegaMatcher) {
				kubeletConfig := core.KubeletConfig{
					MaxPods: &maxPods,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(matcher)
			},

			Entry("valid configuration", int32(110), BeEmpty()),
			Entry("only allow positive number", int32(-3), ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal(field.NewPath("maxPods").String()),
				})),
			)),
		)

		Describe("registryPullQPS, registryBurst", func() {
			It("should allow positive values", func() {
				Expect(ValidateKubeletConfig(core.KubeletConfig{
					RegistryPullQPS: new(int32(10)),
					RegistryBurst:   new(int32(20)),
				}, "", nil)).To(BeEmpty())
			})

			It("should not allow negative values", func() {
				Expect(ValidateKubeletConfig(core.KubeletConfig{
					RegistryPullQPS: new(int32(-10)),
					RegistryBurst:   new(int32(-20)),
				}, "", nil)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal(field.NewPath("registryPullQPS").String()),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal(field.NewPath("registryBurst").String()),
					})),
				))
			})
		})

		Describe("#ContainerLog", func() {
			It("should not accept invalid  containerLogMaxFiles", func() {
				maxSize := resource.MustParse("100Mi")
				kubeletConfig := core.KubeletConfig{
					ContainerLogMaxFiles: new(int32(1)),
					ContainerLogMaxSize:  &maxSize,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal(field.NewPath("containerLogMaxFiles").String()),
					})),
				))
			})

			It("should accept valid containerLogMaxFiles", func() {
				maxSize := resource.MustParse("100Mi")
				kubeletConfig := core.KubeletConfig{
					ContainerLogMaxFiles: new(int32(5)),
					ContainerLogMaxSize:  &maxSize,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)

				Expect(errList).To(BeEmpty())
			})

			It("should not accept invalid containerLogMaxSize", func() {
				maxSize := resource.MustParse("-1Mi")
				kubeletConfig := core.KubeletConfig{
					ContainerLogMaxSize: &maxSize,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)
				Expect(errList).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal(field.NewPath("containerLogMaxSize").String()),
					})),
				))
			})

			It("should accept valid containerLogMaxSize", func() {
				maxSize := resource.MustParse("100Mi")
				kubeletConfig := core.KubeletConfig{
					ContainerLogMaxSize: &maxSize,
				}

				errList := ValidateKubeletConfig(kubeletConfig, "", nil)
				Expect(errList).To(BeEmpty())
			})

			It("should accept empty containerLogMaxSize and containerLogMaxFiles", func() {
				kubeletConfig := core.KubeletConfig{
					ContainerLogMaxSize:  nil,
					ContainerLogMaxFiles: nil,
				}
				errList := ValidateKubeletConfig(kubeletConfig, "", nil)
				Expect(errList).To(BeEmpty())
			})
		})

		Describe("maxParallelImagePulls", func() {
			It("should allow positive values", func() {
				Expect(ValidateKubeletConfig(core.KubeletConfig{
					MaxParallelImagePulls: new(int32(10)),
				}, "", nil)).To(BeEmpty())
			})

			It("should not allow negative values", func() {
				Expect(ValidateKubeletConfig(core.KubeletConfig{
					MaxParallelImagePulls: new(int32(-10)),
				}, "", nil)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal(field.NewPath("maxParallelImagePulls").String()),
					})),
				))
			})

			It("should not allow maxParallelImagePulls > 1 when serializeImagePulls is set to true", func() {
				Expect(ValidateKubeletConfig(core.KubeletConfig{
					MaxParallelImagePulls: new(int32(10)),
					SerializeImagePulls:   new(true),
				}, "", nil)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeForbidden),
						"Field":  Equal(field.NewPath("maxParallelImagePulls").String()),
						"Detail": Equal("maxParallelImagePulls cannot be larger than 1 when serializeImagePulls is set to true"),
					})),
				))
			})
		})
	})

	Describe("#ValidateHibernation", func() {
		DescribeTable("validate hibernation",
			func(hibernation *core.Hibernation, annotations map[string]string, isSelfHosted bool, matcher gomegatypes.GomegaMatcher) {
				Expect(ValidateHibernation(annotations, hibernation, isSelfHosted, nil)).To(matcher)
			},
			Entry("nil hibernation", nil, nil, false, BeEmpty()),
			Entry("hosted hibernation", &core.Hibernation{Enabled: new(true)}, nil, false, BeEmpty()),
			Entry("self-hosted hibernation", &core.Hibernation{Enabled: new(true)}, nil, true, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeForbidden),
				"Detail": Equal("hibernation is not supported for self-hosted shoots"),
			})))),
			Entry("forbidden annotation", &core.Hibernation{Enabled: new(true)}, map[string]string{"maintenance.gardener.cloud/operation": "rotate-credentials-start"}, false, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeForbidden),
				"Detail": Equal("shoot cannot be hibernated when maintenance.gardener.cloud/operation annotation contains rotate-credentials-start operation"),
			})))),
			Entry("multiple forbidden annotations", &core.Hibernation{Enabled: new(true)}, map[string]string{"maintenance.gardener.cloud/operation": "rotate-etcd-encryption-key;rotate-serviceaccount-key-start"}, false, ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Detail": Equal("shoot cannot be hibernated when maintenance.gardener.cloud/operation annotation contains rotate-etcd-encryption-key operation"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Detail": Equal("shoot cannot be hibernated when maintenance.gardener.cloud/operation annotation contains rotate-serviceaccount-key-start operation"),
				})),
			)),
		)
	})

	Describe("#ValidateHibernationSchedules", func() {
		DescribeTable("validate hibernation schedules",
			func(schedules []core.HibernationSchedule, matcher gomegatypes.GomegaMatcher) {
				Expect(ValidateHibernationSchedules(schedules, nil)).To(matcher)
			},
			Entry("valid schedules", []core.HibernationSchedule{{Start: new("1 * * * *"), End: new("2 * * * *")}}, BeEmpty()),
			Entry("nil schedules", nil, BeEmpty()),
			Entry("duplicate start and end value in same schedule",
				[]core.HibernationSchedule{{Start: new("* * * * *"), End: new("* * * * *")}},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type": Equal(field.ErrorTypeDuplicate),
				})))),
			Entry("duplicate start and end value in different schedules",
				[]core.HibernationSchedule{{Start: new("1 * * * *"), End: new("2 * * * *")}, {Start: new("1 * * * *"), End: new("3 * * * *")}},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type": Equal(field.ErrorTypeDuplicate),
				})))),
			Entry("invalid schedule",
				[]core.HibernationSchedule{{Start: new("foo"), End: new("* * * * *")}},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type": Equal(field.ErrorTypeInvalid),
				})))),
		)
	})

	Describe("#ValidateHibernationCronSpec", func() {
		DescribeTable("validate cron spec",
			func(seenSpecs sets.Set[string], spec string, matcher gomegatypes.GomegaMatcher) {
				Expect(ValidateHibernationCronSpec(seenSpecs, spec, nil)).To(matcher)
			},
			Entry("invalid spec", sets.New[string](), "foo", ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(field.ErrorTypeInvalid),
			})))),
			Entry("duplicate spec", sets.New("* * * * *"), "* * * * *", ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(field.ErrorTypeDuplicate),
			})))),
		)

		It("should add the inspected cron spec to the set if there were no issues", func() {
			var (
				s    = sets.New[string]()
				spec = "* * * * *"
			)
			Expect(ValidateHibernationCronSpec(s, spec, nil)).To(BeEmpty())
			Expect(s.Has(spec)).To(BeTrue())
		})

		It("should not add the inspected cron spec to the set if there were issues", func() {
			var (
				s    = sets.New[string]()
				spec = "foo"
			)
			Expect(ValidateHibernationCronSpec(s, spec, nil)).NotTo(BeEmpty())
			Expect(s.Has(spec)).To(BeFalse())
		})
	})

	Describe("#ValidateHibernationScheduleLocation", func() {
		DescribeTable("validate hibernation schedule location",
			func(location string, matcher gomegatypes.GomegaMatcher) {
				Expect(ValidateHibernationScheduleLocation(location, nil)).To(matcher)
			},
			Entry("utc location", "UTC", BeEmpty()),
			Entry("empty location -> utc", "", BeEmpty()),
			Entry("invalid location", "should not exist", ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(field.ErrorTypeInvalid),
			})))),
		)
	})

	Describe("#ValidateHibernationSchedule", func() {
		DescribeTable("validate schedule",
			func(seenSpecs sets.Set[string], schedule *core.HibernationSchedule, matcher gomegatypes.GomegaMatcher) {
				errList := ValidateHibernationSchedule(seenSpecs, schedule, nil)
				Expect(errList).To(matcher)
			},

			Entry("valid schedule", sets.New[string](), &core.HibernationSchedule{Start: new("1 * * * *"), End: new("2 * * * *")}, BeEmpty()),
			Entry("invalid start value", sets.New[string](), &core.HibernationSchedule{Start: new(""), End: new("* * * * *")}, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal(field.NewPath("start").String()),
			})))),
			Entry("invalid end value", sets.New[string](), &core.HibernationSchedule{Start: new("* * * * *"), End: new("")}, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal(field.NewPath("end").String()),
			})))),
			Entry("invalid location", sets.New[string](), &core.HibernationSchedule{Start: new("1 * * * *"), End: new("2 * * * *"), Location: new("foo")}, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal(field.NewPath("location").String()),
			})))),
			Entry("equal start and end value", sets.New[string](), &core.HibernationSchedule{Start: new("* * * * *"), End: new("* * * * *")}, ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeDuplicate),
				"Field": Equal(field.NewPath("end").String()),
			})))),
			Entry("nil start", sets.New[string](), &core.HibernationSchedule{End: new("* * * * *")}, BeEmpty()),
			Entry("nil end", sets.New[string](), &core.HibernationSchedule{Start: new("* * * * *")}, BeEmpty()),
			Entry("start and end nil", sets.New[string](), &core.HibernationSchedule{},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type": Equal(field.ErrorTypeRequired),
				})))),
			Entry("invalid start and end value", sets.New[string](), &core.HibernationSchedule{Start: new(""), End: new("")},
				ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal(field.NewPath("start").String()),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal(field.NewPath("end").String()),
					})),
				)),
		)
	})

	Describe("#ValidateFinalizersOnCreation", func() {
		It("should return error if the finalizers contain forbidden finalizers", func() {
			finalizers := []string{
				"some-finalizer",
				"gardener.cloud/reference-protection",
				"gardener",
				"random",
			}

			Expect(ValidateFinalizersOnCreation(finalizers, field.NewPath("metadata", "finalizers"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("metadata.finalizers[1]"),
					"Detail": ContainSubstring("finalizer %q cannot be added on creation", "gardener.cloud/reference-protection"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("metadata.finalizers[2]"),
					"Detail": ContainSubstring("finalizer %q cannot be added on creation", "gardener"),
				})),
			))
		})
	})

	Describe("#ValidateOIDCIssuerURL", func() {
		DescribeTable("test valid and invalid issuer URLs", func(issuerURL string, detail string) {
			errorList := ValidateOIDCIssuerURL(issuerURL, field.NewPath("issuerURL"))

			if detail == "" {
				Expect(errorList).To(BeEmpty())
			} else {
				Expect(errorList).To(ConsistOf(PointTo(
					MatchFields(IgnoreExtras, Fields{
						"Type":   Equal(field.ErrorTypeInvalid),
						"Field":  Equal("issuerURL"),
						"Detail": Equal(detail),
					}),
				)))
			}

		},
			Entry("should succeed if issuer URL is valid", "https://issuer.com/auth", ""),
			Entry("should fail if issuerURL URL scheme is not https", "http://issuer.com", "must have https scheme"),
			Entry("should fail if issuerURL URL contains a fragment", "https://issuer.com#fragment", "must not contain a fragment"),
			Entry("should fail if issuerURL URL contains a username and password", "https://user:pass@issuer.com", "must not contain a username or password"),
			Entry("should fail if issuerURL URL contains a query", "https://issuer.com?query=value", "must not contain a query"),
		)
	})

	Describe("#ValidateControlPlaneAutoscaling", func() {
		It("should succeed for valid resources", func() {
			autoscaling := &core.ControlPlaneAutoscaling{
				MinAllowed: map[corev1.ResourceName]resource.Quantity{
					"cpu":    {},
					"memory": {},
				},
			}

			Expect(ValidateControlPlaneAutoscaling(autoscaling, nil, nil)).To(BeEmpty())
		})

		It("should fail when minAllowed is not specified", func() {
			autoscaling := &core.ControlPlaneAutoscaling{}

			Expect(ValidateControlPlaneAutoscaling(autoscaling, nil, field.NewPath("autoscaling"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("autoscaling.minAllowed"),
				})),
			))
		})

		It("should fail for unsupported resources", func() {
			autoscaling := &core.ControlPlaneAutoscaling{
				MinAllowed: map[corev1.ResourceName]resource.Quantity{
					"storage": {},
				},
			}

			Expect(ValidateControlPlaneAutoscaling(autoscaling, nil, field.NewPath("autoscaling"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("autoscaling.minAllowed.storage"),
				})),
			))
		})

		It("should fail for memory values that are not a whole number of bytes", func() {
			autoscaling := &core.ControlPlaneAutoscaling{
				MinAllowed: map[corev1.ResourceName]resource.Quantity{
					"cpu":    resource.MustParse("10m"),
					"memory": resource.MustParse("7118908293120m"),
				},
			}

			Expect(ValidateControlPlaneAutoscaling(autoscaling, nil, field.NewPath("autoscaling"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("autoscaling.minAllowed.memory"),
					"BadValue": Equal("7118908293120m"),
					"Detail":   Equal("must be a whole number of bytes"),
				})),
			))
		})

		It("should fail for CPU values that are not a whole number of milli CPUs", func() {
			autoscaling := &core.ControlPlaneAutoscaling{
				MinAllowed: map[corev1.ResourceName]resource.Quantity{
					"cpu":    resource.MustParse("100u"),
					"memory": resource.MustParse("50Mi"),
				},
			}

			Expect(ValidateControlPlaneAutoscaling(autoscaling, nil, field.NewPath("autoscaling"))).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("autoscaling.minAllowed.cpu"),
					"BadValue": Equal("100u"),
					"Detail":   Equal("must be a whole number of milli CPUs"),
				})),
			))
		})

		When("minimum required values are configured", func() {
			var minRequired corev1.ResourceList

			BeforeEach(func() {
				minRequired = corev1.ResourceList{
					"cpu":    resource.MustParse("10m"),
					"memory": resource.MustParse("50Mi"),
				}
			})

			It("should succeed if value match", func() {
				autoscaling := &core.ControlPlaneAutoscaling{
					MinAllowed: map[corev1.ResourceName]resource.Quantity{
						"cpu":    resource.MustParse("10m"),
						"memory": resource.MustParse("50Mi"),
					},
				}

				Expect(ValidateControlPlaneAutoscaling(autoscaling, minRequired, nil)).To(BeEmpty())
			})

			It("should fail for values falling below minimum", func() {
				autoscaling := &core.ControlPlaneAutoscaling{
					MinAllowed: map[corev1.ResourceName]resource.Quantity{
						"cpu":    resource.MustParse("9m"),
						"memory": resource.MustParse("50Mi"),
					},
				}

				Expect(ValidateControlPlaneAutoscaling(autoscaling, minRequired, field.NewPath("autoscaling"))).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":     Equal(field.ErrorTypeInvalid),
						"Field":    Equal("autoscaling.minAllowed.cpu"),
						"BadValue": Equal(resource.MustParse("9m")),
					})),
				))
			})

			It("should fail for negative values", func() {
				autoscaling := &core.ControlPlaneAutoscaling{
					MinAllowed: map[corev1.ResourceName]resource.Quantity{
						"cpu":    resource.MustParse("-100m"),
						"memory": resource.MustParse("50Mi"),
					},
				}

				Expect(ValidateControlPlaneAutoscaling(autoscaling, nil, field.NewPath("autoscaling"))).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":     Equal(field.ErrorTypeInvalid),
						"Field":    Equal("autoscaling.minAllowed.cpu"),
						"BadValue": Equal("-100m"),
					})),
				))
			})
		})
	})

	Describe("#ValidateInPlaceUpdates", func() {
		var newShoot, oldShoot *core.Shoot

		BeforeEach(func() {
			oldShoot = &core.Shoot{
				Spec: core.ShootSpec{
					Kubernetes: core.Kubernetes{
						Version: "1.31.0",
						Kubelet: &core.KubeletConfig{
							EvictionHard: &core.KubeletConfigEviction{
								MemoryAvailable:  new("100Mi"),
								ImageFSAvailable: new("100Mi"),
							},
						},
					},
					Provider: core.Provider{
						Workers: []core.Worker{
							{
								Name:           "worker-1",
								UpdateStrategy: new(core.AutoInPlaceUpdate),
								Kubernetes: &core.WorkerKubernetes{
									Version: new("1.35.0"),
									Kubelet: &core.KubeletConfig{
										EvictionHard: &core.KubeletConfigEviction{
											MemoryAvailable:  new("200Mi"),
											ImageFSAvailable: new("200Mi"),
										},
									},
								},
								Machine: core.Machine{
									Image: &core.ShootMachineImage{
										Version: "1.5.0",
									},
								},
							},
							{
								Name:           "worker-2",
								UpdateStrategy: new(core.AutoInPlaceUpdate),
								Machine: core.Machine{
									Image: &core.ShootMachineImage{
										Version: "1.5.0",
									},
								},
							},
						},
					},
				},
				Status: core.ShootStatus{
					InPlaceUpdates: &core.InPlaceUpdatesStatus{
						PendingWorkerUpdates: &core.PendingWorkerUpdates{
							AutoInPlaceUpdate:   []string{"worker-1"},
							ManualInPlaceUpdate: []string{"worker-2"},
						},
					},
				},
			}

			newShoot = oldShoot.DeepCopy()

			newShoot.Spec.Provider.Workers[0].Machine.Image.Version = "1.5.1"
			newShoot.Spec.Provider.Workers[1].Machine.Image.Version = "1.5.1"
		})

		It("should return no errors if force-update annotation is present", func() {
			newShoot.Annotations = map[string]string{
				v1beta1constants.GardenerOperation: v1beta1constants.ShootOperationForceInPlaceUpdate,
			}

			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(BeEmpty())
		})

		It("should return no errors if there are no pending in-place updates", func() {
			newShoot.Status.InPlaceUpdates.PendingWorkerUpdates = nil

			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(BeEmpty())
		})

		It("should return an error if the Kubernetes version is invalid", func() {
			oldShoot.Spec.Kubernetes.Version = "invalid-version"

			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.kubernetes.version"),
					"Detail": Equal("failed to parse old control plane kubernetes version: invalid semantic version"),
				})),
			))
		})

		It("should return an error if the new Kubernetes version is invalid", func() {
			newShoot.Spec.Kubernetes.Version = "invalid-version"

			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.kubernetes.version"),
					"Detail": Equal("failed to parse new control plane kubernetes version: invalid semantic version"),
				})),
			))
		})

		It("should return an error if the old worker Kubernetes version is invalid", func() {
			oldShoot.Spec.Provider.Workers[0].Kubernetes.Version = new("invalid-version")
			newShoot.Spec.Provider.Workers[1].Machine.Image.Version = oldShoot.Spec.Provider.Workers[1].Machine.Image.Version

			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers[0]"),
					"Detail": ContainSubstring("failed to calculate effective kubernetes version for old worker"),
				})),
			))
		})

		It("should return an error if the new worker Kubernetes version is invalid", func() {
			newShoot.Spec.Provider.Workers[0].Kubernetes.Version = new("invalid-version")
			newShoot.Spec.Provider.Workers[1].Machine.Image.Version = oldShoot.Spec.Provider.Workers[1].Machine.Image.Version

			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers[0]"),
					"Detail": ContainSubstring("failed to calculate effective kubernetes version for new worker"),
				})),
			))
		})

		It("should return an error if the worker pool is undergoing an in-place update and changes are made", func() {
			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers[0]"),
					"Detail": Equal("the worker pool \"worker-1\" is currently undergoing an in-place update. No changes are allowed to the worker pool, the Shoot Kubernetes version, or the Shoot kubelet configuration. You can force an update with annotating the Shoot with 'gardener.cloud/operation=force-in-place-update'"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers[1]"),
					"Detail": Equal("the worker pool \"worker-2\" is currently undergoing an in-place update. No changes are allowed to the worker pool, the Shoot Kubernetes version, or the Shoot kubelet configuration. You can force an update with annotating the Shoot with 'gardener.cloud/operation=force-in-place-update'"),
				})),
			))
		})

		It("should return an error if the worker pool is undergoing an in-place update and changes are made to the Shoot kubelet config", func() {
			newShoot.Spec.Kubernetes.Kubelet.EvictionHard.MemoryAvailable = new("150Mi")
			newShoot.Spec.Provider.Workers[0].Machine.Image.Version = oldShoot.Spec.Provider.Workers[0].Machine.Image.Version

			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers[1]"),
					"Detail": Equal("the worker pool \"worker-2\" is currently undergoing an in-place update. No changes are allowed to the worker pool, the Shoot Kubernetes version, or the Shoot kubelet configuration. You can force an update with annotating the Shoot with 'gardener.cloud/operation=force-in-place-update'"),
				})),
			))
		})

		It("should return an error if the worker pool is undergoing an in-place update and changes are made to the Shoot kubernetes version", func() {
			newShoot.Spec.Kubernetes.Version = "1.32.0"
			newShoot.Spec.Provider.Workers[0].Machine.Image.Version = oldShoot.Spec.Provider.Workers[0].Machine.Image.Version

			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers[1]"),
					"Detail": Equal("the worker pool \"worker-2\" is currently undergoing an in-place update. No changes are allowed to the worker pool, the Shoot Kubernetes version, or the Shoot kubelet configuration. You can force an update with annotating the Shoot with 'gardener.cloud/operation=force-in-place-update'"),
				})),
			))
		})

		It("should return no errors if the worker pool is not undergoing an in-place update", func() {
			newShoot.Spec.Provider.Workers[0] = oldShoot.Spec.Provider.Workers[0]
			newShoot.Spec.Provider.Workers[1] = oldShoot.Spec.Provider.Workers[1]

			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(BeEmpty())
		})

		It("should return no errors if the worker pool is newly added", func() {
			oldShoot.Spec.Provider.Workers = []core.Worker{
				{
					Name:           "worker-2",
					UpdateStrategy: new(core.AutoInPlaceUpdate),
					Machine: core.Machine{
						Image: &core.ShootMachineImage{
							Version: "1.5.0",
						},
					},
				},
				{
					Name:           "worker-3",
					UpdateStrategy: new(core.AutoInPlaceUpdate),
					Machine: core.Machine{
						Image: &core.ShootMachineImage{
							Version: "1.5.0",
						},
					},
				},
			}

			newShoot.Spec.Provider.Workers = []core.Worker{
				{
					Name:           "worker-1",
					UpdateStrategy: new(core.AutoInPlaceUpdate),
					Machine: core.Machine{
						Image: &core.ShootMachineImage{
							Version: "1.5.1",
						},
					},
				},
				{
					Name:           "worker-3",
					UpdateStrategy: new(core.AutoInPlaceUpdate),
					Machine: core.Machine{
						Image: &core.ShootMachineImage{
							Version: "1.5.1",
						},
					},
				},
			}

			newShoot.Status.InPlaceUpdates.PendingWorkerUpdates.AutoInPlaceUpdate = []string{"worker-1", "worker-2", "worker-3"}

			Expect(ValidateInPlaceUpdates(newShoot, oldShoot)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.provider.workers[1]"),
					"Detail": Equal("the worker pool \"worker-3\" is currently undergoing an in-place update. No changes are allowed to the worker pool, the Shoot Kubernetes version, or the Shoot kubelet configuration. You can force an update with annotating the Shoot with 'gardener.cloud/operation=force-in-place-update'"),
				})),
			))
		})
	})
})

func prepareShootForUpdate(shoot *core.Shoot) *core.Shoot {
	s := shoot.DeepCopy()
	s.ResourceVersion = "1"
	return s
}
