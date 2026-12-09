// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation_test

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	gomegatypes "github.com/onsi/gomega/types"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation/field"

	. "github.com/gardener/gardener/pkg/api/seedmanagement/validation"
	"github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/apis/seedmanagement"
)

var _ = Describe("ManagedSeedSet Validation Tests", func() {
	var (
		managedSeed = &seedmanagement.ManagedSeed{
			ObjectMeta: metav1.ObjectMeta{
				Labels: map[string]string{
					"foo": "bar",
				},
			},
			Spec: seedmanagement.ManagedSeedSpec{
				Gardenlet: seedmanagement.GardenletConfig{},
			},
		}
		shoot = &core.Shoot{
			ObjectMeta: metav1.ObjectMeta{
				Labels: map[string]string{
					"foo": "bar",
				},
			},
			Spec: core.ShootSpec{
				CloudProfileName: new("foo"),
				Kubernetes: core.Kubernetes{
					Version: "1.18.14",
				},
				Networking: &core.Networking{
					Type:  new("foo"),
					Nodes: new("10.181.0.0/18"),
				},
				Provider: core.Provider{
					Type: "foo",
					Workers: []core.Worker{
						{
							Name: "some-worker",
							Machine: core.Machine{
								Type:         "some-machine-type",
								Architecture: new("amd64"),
							},
							Maximum:        2,
							Minimum:        1,
							MaxUnavailable: new(intstr.FromInt32(1)),
						},
					},
				},
				Region:            "some-region",
				SecretBindingName: new("shoot-operator-foo"),
			},
		}

		managedSeedSet *seedmanagement.ManagedSeedSet

		tooManyWorkerPoolsError = PointTo(MatchFields(IgnoreExtras, Fields{
			"Type":  Equal(field.ErrorTypeTooMany),
			"Field": Equal("spec.shootTemplate.spec.provider.workers"),
		}))

		workersWithCount = func(count int) []core.Worker {
			workers := make([]core.Worker, 0, count)
			for i := range count {
				w := shoot.Spec.Provider.Workers[0].DeepCopy()
				w.Name = fmt.Sprintf("worker-%d", i)
				workers = append(workers, *w)
			}
			return workers
		}
	)

	BeforeEach(func() {
		managedSeedSet = &seedmanagement.ManagedSeedSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:       name,
				Namespace:  namespace,
				Generation: 1,
			},
			Spec: seedmanagement.ManagedSeedSetSpec{
				Replicas: new(int32(1)),
				Selector: *metav1.SetAsLabelSelector(labels.Set{
					"foo": "bar",
				}),
				Template: seedmanagement.ManagedSeedTemplate{
					ObjectMeta: managedSeed.ObjectMeta,
					Spec:       managedSeed.Spec,
				},
				ShootTemplate: core.ShootTemplate{
					ObjectMeta: shoot.ObjectMeta,
					Spec:       shoot.Spec,
				},
				UpdateStrategy: &seedmanagement.UpdateStrategy{
					Type: new(seedmanagement.RollingUpdateStrategyType),
					RollingUpdate: &seedmanagement.RollingUpdateStrategy{
						Partition: new(int32(0)),
					},
				},
				RevisionHistoryLimit: new(int32(10)),
			},
			Status: seedmanagement.ManagedSeedSetStatus{
				ObservedGeneration: 1,
				Replicas:           1,
				ReadyReplicas:      1,
				NextReplicaNumber:  2,
				CurrentReplicas:    0,
				UpdatedReplicas:    1,
				CollisionCount:     new(int32(1)),
			},
		}
	})

	Describe("#ValidateManagedSeedSet", func() {
		It("should allow valid resources", func() {
			errorList := ValidateManagedSeedSet(managedSeedSet)

			Expect(errorList).To(BeEmpty())
		})

		It("should forbid hibernation schedules that never fire in shootTemplate", func() {
			managedSeedSet.Spec.ShootTemplate.Spec.Hibernation = &core.Hibernation{Schedules: []core.HibernationSchedule{{Start: new("35 15 30 2 *")}}}

			Expect(ValidateManagedSeedSet(managedSeedSet)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeInvalid),
				"Field":  Equal("spec.shootTemplate.spec.hibernation.schedules[0].start"),
				"Detail": Equal("cron spec does not fire within the next five years"),
			}))))
		})

		DescribeTable("ManagedSeedSet metadata",
			func(objectMeta metav1.ObjectMeta, matcher gomegatypes.GomegaMatcher) {
				managedSeedSet.ObjectMeta = objectMeta

				errorList := ValidateManagedSeedSet(managedSeedSet)

				Expect(errorList).To(matcher)
			},

			Entry("should forbid ManagedSeedSet with empty metadata",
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
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("metadata.namespace"),
					})),
				),
			),
			Entry("should forbid ManagedSeedSet with empty name",
				metav1.ObjectMeta{Name: "", Namespace: namespace},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("metadata.name"),
				}))),
			),
			Entry("should allow ManagedSeedSet with '.' in the name",
				metav1.ObjectMeta{Name: "managedseedset.test", Namespace: namespace},
				BeEmpty(),
			),
			Entry("should forbid ManagedSeedSet with '_' in the name (not a DNS-1123 label compliant name)",
				metav1.ObjectMeta{Name: "managedseedset_test", Namespace: namespace},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("metadata.name"),
				}))),
			),
			Entry("should forbid ManagedSeedSet with namespace different from garden",
				metav1.ObjectMeta{Name: name, Namespace: "foo"},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("metadata.namespace"),
				}))),
			),
		)

		It("should forbid negative replicas, updateStrategy.rollingUpdate.partition, and revisionHistoryLimit", func() {
			managedSeedSet.Spec.Replicas = new(int32(-1))
			managedSeedSet.Spec.UpdateStrategy.RollingUpdate.Partition = new(int32(-1))
			managedSeedSet.Spec.RevisionHistoryLimit = new(int32(-1))

			errorList := ValidateManagedSeedSet(managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.replicas"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.updateStrategy.rollingUpdate.partition"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.revisionHistoryLimit"),
				})),
			))
		})

		It("should forbid empty selector", func() {
			managedSeedSet.Spec.Selector = metav1.LabelSelector{}

			errorList := ValidateManagedSeedSet(managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.selector"),
				})),
			))
		})

		It("should forbid empty updateStrategy.type", func() {
			managedSeedSet.Spec.UpdateStrategy.Type = new(seedmanagement.UpdateStrategyType(""))

			errorList := ValidateManagedSeedSet(managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.updateStrategy.type"),
				})),
			))
		})

		It("should forbid unsupported updateStrategy.type", func() {
			managedSeedSet.Spec.UpdateStrategy.Type = new(seedmanagement.UpdateStrategyType("OnDelete"))

			errorList := ValidateManagedSeedSet(managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("spec.updateStrategy.type"),
				})),
			))
		})

		It("should forbid templates if labels don't match selector", func() {
			managedSeedSet.Spec.Selector = *metav1.SetAsLabelSelector(labels.Set{
				"bar": "baz",
			})
			managedSeedSet.Spec.Template.Spec.Gardenlet = seedmanagement.GardenletConfig{
				Config: gardenletConfiguration(&gardencorev1beta1.Seed{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							"foo": "bar",
						},
					},
				}, nil),
			}

			errorList := ValidateManagedSeedSet(managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.template.metadata.labels"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.template.spec.gardenlet.config.seedConfig.metadata.labels"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.shootTemplate.metadata.labels"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("spec.template.spec.gardenlet.config.seedConfig.spec.dns.internal"),
					"Detail": Equal("internal DNS configuration is required"),
				})),
			))
		})

		It("should forbid empty or invalid fields in template", func() {
			managedSeedCopy := managedSeed.DeepCopy()
			managedSeedCopy.Spec.Shoot = &seedmanagement.Shoot{}
			managedSeedCopy.Spec.Gardenlet = seedmanagement.GardenletConfig{
				Config: gardenletConfiguration(&gardencorev1beta1.Seed{
					ObjectMeta: metav1.ObjectMeta{
						Name: "foo",
						Labels: map[string]string{
							"foo": "bar",
						},
					},
				}, nil),
			}
			managedSeedSet.Spec.Template.Spec = managedSeedCopy.Spec

			errorList := ValidateManagedSeedSet(managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.template.spec.shoot"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.template.spec.gardenlet.config.seedConfig.metadata.name"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeRequired),
					"Field":  Equal("spec.template.spec.gardenlet.config.seedConfig.spec.dns.internal"),
					"Detail": Equal("internal DNS configuration is required"),
				})),
			))
		})

		It("should forbid empty or invalid fields in shootTemplate", func() {
			shootCopy := shoot.DeepCopy()
			shootCopy.Spec.Provider.Type = ""
			managedSeedSet.Spec.ShootTemplate.Spec = shootCopy.Spec

			errorList := ValidateManagedSeedSet(managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.shootTemplate.spec.provider.type"),
				})),
			))
		})

		It("should forbid workerless Shoot in shootTemplate", func() {
			shootCopy := shoot.DeepCopy()
			shootCopy.Spec.Provider.Workers = []core.Worker{}
			managedSeedSet.Spec.ShootTemplate.Spec = shootCopy.Spec

			errorList := ValidateManagedSeedSet(managedSeedSet)

			Expect(errorList).To(ContainElement(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.shootTemplate.spec.provider.workers"),
					"Detail": ContainSubstring("workers cannot be empty in the Shoot template for a ManagedSeedSet"),
				})),
			))
		})

		It("should forbid more than the maximum number of worker pools in shootTemplate", func() {
			managedSeedSet.Spec.ShootTemplate.Spec.Provider.Workers = workersWithCount(301)

			Expect(ValidateManagedSeedSet(managedSeedSet)).To(ConsistOf(tooManyWorkerPoolsError))
		})
	})

	Describe("#ValidateManagedSeedSetUpdate", func() {
		var (
			newManagedSeedSet *seedmanagement.ManagedSeedSet
		)

		BeforeEach(func() {
			newManagedSeedSet = managedSeedSet.DeepCopy()
			newManagedSeedSet.ResourceVersion = "1"
		})

		It("should allow valid updates", func() {
			errorList := ValidateManagedSeedSetUpdate(newManagedSeedSet, managedSeedSet)

			Expect(errorList).To(BeEmpty())
		})

		It("should forbid changes to immutable metadata fields", func() {
			newManagedSeedSet.Name = name + "x"

			errorList := ValidateManagedSeedSetUpdate(newManagedSeedSet, managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("metadata.name"),
					"Detail": Equal("field is immutable"),
				})),
			))
		})

		It("should forbid changes to immutable spec fields", func() {
			newManagedSeedSet.Spec.Selector = *metav1.SetAsLabelSelector(labels.Set{
				"bar": "baz",
			})
			newManagedSeedSet.Spec.RevisionHistoryLimit = new(int32(20))

			errorList := ValidateManagedSeedSetUpdate(newManagedSeedSet, managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.selector"),
					"Detail": Equal("field is immutable"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.revisionHistoryLimit"),
					"Detail": Equal("field is immutable"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.template.metadata.labels"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.shootTemplate.metadata.labels"),
				})),
			))
		})

		It("should forbid changes to immutable fields in shootTemplate", func() {
			shootCopy := shoot.DeepCopy()
			shootCopy.Spec.Region = "other-region"
			shootCopy.Spec.Networking.Nodes = new("10.181.0.0/16")
			newManagedSeedSet.Spec.ShootTemplate.Spec = shootCopy.Spec

			errorList := ValidateManagedSeedSetUpdate(newManagedSeedSet, managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.shootTemplate.spec.region"),
					"Detail": Equal("field is immutable"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("spec.shootTemplate.spec.networking.nodes"),
					"Detail": Equal("field is immutable"),
				})),
			))
		})

		It("should allow invalid accepted issuer URLs in shootTemplate on update if they are unchanged", func() {
			shootCopy := shoot.DeepCopy()
			shootCopy.Spec.Kubernetes.KubeAPIServer = &core.KubeAPIServerConfig{
				ServiceAccountConfig: &core.ServiceAccountConfig{
					AcceptedIssuers: []string{"http://issuer.com"},
				},
			}
			managedSeedSet.Spec.ShootTemplate.Spec = shootCopy.Spec
			newManagedSeedSet.Spec.ShootTemplate.Spec = shootCopy.Spec

			errorList := ValidateManagedSeedSetUpdate(newManagedSeedSet, managedSeedSet)
			Expect(errorList).To(BeEmpty())
		})

		It("should not allow invalid accepted issuer URLs in shootTemplate on update if they are changed", func() {
			shootCopy := shoot.DeepCopy()
			shootCopy.Spec.Kubernetes.KubeAPIServer = &core.KubeAPIServerConfig{
				ServiceAccountConfig: &core.ServiceAccountConfig{
					AcceptedIssuers: []string{"http://issuer.com"},
				},
			}
			managedSeedSet.Spec.ShootTemplate.Spec = shootCopy.Spec

			newShoot := shootCopy.DeepCopy()
			newShoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
				AcceptedIssuers: []string{"https://issuer.com#fragment"},
			}
			newManagedSeedSet.Spec.ShootTemplate.Spec = newShoot.Spec

			errorList := ValidateManagedSeedSetUpdate(newManagedSeedSet, managedSeedSet)
			Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeInvalid),
				"Field":  Equal("spec.shootTemplate.spec.kubernetes.kubeAPIServer.serviceAccountConfig.acceptedIssuers[0]"),
				"Detail": Equal("must not contain a fragment"),
			}))))
		})

		It("should allow invalid accepted issuer URLs in shootTemplate to be updated with valid ones", func() {
			shootCopy := shoot.DeepCopy()
			shootCopy.Spec.Kubernetes.KubeAPIServer = &core.KubeAPIServerConfig{
				ServiceAccountConfig: &core.ServiceAccountConfig{
					AcceptedIssuers: []string{"http://issuer.com"},
				},
			}
			managedSeedSet.Spec.ShootTemplate.Spec = shootCopy.Spec

			newShoot := shootCopy.DeepCopy()
			newShoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig = &core.ServiceAccountConfig{
				AcceptedIssuers: []string{"https://issuer.com"},
			}
			newManagedSeedSet.Spec.ShootTemplate.Spec = newShoot.Spec

			Expect(ValidateManagedSeedSetUpdate(newManagedSeedSet, managedSeedSet)).To(BeEmpty())
		})

		It("should allow hibernation schedules that never fire in shootTemplate on update if they are unchanged", func() {
			managedSeedSet.Spec.ShootTemplate.Spec.Hibernation = &core.Hibernation{Schedules: []core.HibernationSchedule{{Start: new("35 15 30 2 *")}}}
			newManagedSeedSet.Spec.ShootTemplate.Spec.Hibernation = &core.Hibernation{Schedules: []core.HibernationSchedule{{Start: new("35 15 30 2 *")}}}

			Expect(ValidateManagedSeedSetUpdate(newManagedSeedSet, managedSeedSet)).To(BeEmpty())
		})

		It("should forbid hibernation schedules that never fire in shootTemplate on update if they are changed", func() {
			managedSeedSet.Spec.ShootTemplate.Spec.Hibernation = &core.Hibernation{Schedules: []core.HibernationSchedule{{Start: new("35 15 30 2 *")}}}
			newManagedSeedSet.Spec.ShootTemplate.Spec.Hibernation = &core.Hibernation{Schedules: []core.HibernationSchedule{{Start: new("35 15 30 2 *"), End: new("0 8 * * *")}}}

			Expect(ValidateManagedSeedSetUpdate(newManagedSeedSet, managedSeedSet)).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal("spec.shootTemplate.spec.hibernation.schedules[0].start"),
			}))))
		})

		DescribeTable("worker pools count in shootTemplate",
			func(kubernetesVersion string, oldCount, newCount int, matcher gomegatypes.GomegaMatcher) {
				managedSeedSet.Spec.ShootTemplate.Spec.Kubernetes.Version = kubernetesVersion
				managedSeedSet.Spec.ShootTemplate.Spec.Provider.Workers = workersWithCount(oldCount)
				newManagedSeedSet = managedSeedSet.DeepCopy()
				newManagedSeedSet.ResourceVersion = "1"
				newManagedSeedSet.Spec.ShootTemplate.Spec.Provider.Workers = workersWithCount(newCount)

				Expect(ValidateManagedSeedSetUpdate(newManagedSeedSet, managedSeedSet)).To(matcher)
			},

			Entry("should allow an unchanged worker pools count above the maximum for Kubernetes version < 1.38", "1.18.14", 301, 301, BeEmpty()),
			Entry("should forbid changing a worker pools count which stays above the maximum for Kubernetes version < 1.38", "1.18.14", 301, 302, ConsistOf(tooManyWorkerPoolsError)),
			Entry("should forbid an unchanged worker pools count above the maximum for Kubernetes version >= 1.38", "1.38.0", 301, 301, ContainElement(tooManyWorkerPoolsError)),
		)
	})

	Describe("#ValidateManagedSeedSetStatusUpdate", func() {
		var (
			newManagedSeedSet *seedmanagement.ManagedSeedSet
		)

		BeforeEach(func() {
			newManagedSeedSet = managedSeedSet.DeepCopy()
			newManagedSeedSet.ResourceVersion = "1"
		})

		It("should allow valid status updates", func() {
			errorList := ValidateManagedSeedSetStatusUpdate(newManagedSeedSet, managedSeedSet)

			Expect(errorList).To(BeEmpty())
		})

		It("should forbid negative integer fields", func() {
			newManagedSeedSet.Status.ObservedGeneration = -1
			newManagedSeedSet.Status.Replicas = -1
			newManagedSeedSet.Status.ReadyReplicas = -1
			newManagedSeedSet.Status.CurrentReplicas = -1
			newManagedSeedSet.Status.UpdatedReplicas = -1

			errorList := ValidateManagedSeedSetStatusUpdate(newManagedSeedSet, managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.observedGeneration"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.replicas"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.readyReplicas"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.currentReplicas"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.updatedReplicas"),
				})),
			))
		})

		It("should forbid invalid number of ready, current, or update replicas", func() {
			newManagedSeedSet.Status.ReadyReplicas = 2
			newManagedSeedSet.Status.CurrentReplicas = 2
			newManagedSeedSet.Status.UpdatedReplicas = 2

			errorList := ValidateManagedSeedSetStatusUpdate(newManagedSeedSet, managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.readyReplicas"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.currentReplicas"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.updatedReplicas"),
				})),
			))
		})

		It("should forbid decrementing the next replica number or the collision count", func() {
			newManagedSeedSet.Status.NextReplicaNumber = 1
			newManagedSeedSet.Status.CollisionCount = new(int32(0))

			errorList := ValidateManagedSeedSetStatusUpdate(newManagedSeedSet, managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.nextReplicaNumber"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.collisionCount"),
				})),
			))
		})

		It("should forbid invalid pending replica", func() {
			newManagedSeedSet.Status.PendingReplica = &seedmanagement.PendingReplica{
				Name:    "foo",
				Reason:  "unknown",
				Retries: new(int32(-1)),
			}

			errorList := ValidateManagedSeedSetStatusUpdate(newManagedSeedSet, managedSeedSet)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.pendingReplica.name"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotSupported),
					"Field": Equal("status.pendingReplica.reason"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("status.pendingReplica.retries"),
				})),
			))
		})
	})
})
