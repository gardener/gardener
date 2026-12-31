// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package namespacedcloudprofile_test

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/gardener/gardener/pkg/apis/core"
	"github.com/gardener/gardener/pkg/apiserver/registry/core/namespacedcloudprofile"
	"github.com/gardener/gardener/pkg/features"
	"github.com/gardener/gardener/pkg/utils/test"
)

var _ = Describe("Strategy", func() {
	var (
		ctx      = context.Background()
		strategy rest.RESTCreateUpdateStrategy

		validExpirationDate1   *metav1.Time
		validExpirationDate2   *metav1.Time
		expiredExpirationDate1 *metav1.Time
		expiredExpirationDate2 *metav1.Time
		startTimeInTheFuture   *metav1.Time
		unavailableLifecycle   []core.LifecycleStage

		kubernetesSettings *core.KubernetesSettings
		machineImages      []core.MachineImage
	)

	BeforeEach(func() {
		DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
		strategy = namespacedcloudprofile.Strategy

		validExpirationDate1 = &metav1.Time{Time: time.Now().Add(144 * time.Hour)}
		validExpirationDate2 = &metav1.Time{Time: time.Now().Add(24 * time.Hour)}
		expiredExpirationDate1 = &metav1.Time{Time: time.Now().Add(-time.Hour)}
		expiredExpirationDate2 = &metav1.Time{Time: time.Now().Add(-24 * time.Hour)}
		startTimeInTheFuture = &metav1.Time{Time: time.Now().Add(144 * time.Hour)}
		unavailableLifecycle = []core.LifecycleStage{{
			Classification: core.ClassificationSupported,
			StartTime:      startTimeInTheFuture,
		}}

		kubernetesSettings = &core.KubernetesSettings{
			Versions: []core.ExpirableVersion{
				{
					Version:   "1.28.0",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version: "1.27.3",
				},
				{
					Version:        "1.26.4",
					ExpirationDate: validExpirationDate1,
				},
				{
					Version: "1.25.6",
					Lifecycle: []core.LifecycleStage{
						{
							Classification: core.ClassificationSupported,
						},
						{
							Classification: core.ClassificationExpired,
							StartTime:      validExpirationDate2,
						},
					},
				},
				{
					Version:        "1.24.8",
					ExpirationDate: expiredExpirationDate1,
				},
				{
					Version: "1.24.6",
					Lifecycle: []core.LifecycleStage{
						{
							Classification: core.ClassificationSupported,
						},
						{
							Classification: core.ClassificationExpired,
							StartTime:      expiredExpirationDate2,
						},
					},
				},
			},
		}

		machineImages = []core.MachineImage{
			{
				Name: "machineImage1",
				Versions: []core.MachineImageVersion{
					{
						Version: "2.1.0",
					},
					{
						Version:        "2.0.3",
						ExpirationDate: validExpirationDate1,
					},
					{
						Version:        "1.9.7",
						ExpirationDate: expiredExpirationDate2,
					},
				},
			},
			{
				Name: "machineImage2",
				Versions: []core.MachineImageVersion{
					{
						Version:        "4.3.0",
						ExpirationDate: validExpirationDate2,
					},
					{
						Version: "4.2.3",
					},
					{
						Version:        "4.1.8",
						ExpirationDate: expiredExpirationDate1,
					},
				},
			},
			{
				Name: "machineImage3",
				Versions: []core.MachineImageVersion{
					{
						Version:   "1.4.0",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version: "1.3.0",
						Lifecycle: []core.LifecycleStage{
							{
								Classification: core.ClassificationSupported,
							},
							{
								Classification: core.ClassificationExpired,
								StartTime:      validExpirationDate1,
							},
						},
					},
					{
						Version: "1.2.3",
						Lifecycle: []core.LifecycleStage{
							{
								Classification: core.ClassificationSupported,
							},
						},
					},
					{
						Version: "1.1.8",
						Lifecycle: []core.LifecycleStage{
							{
								Classification: core.ClassificationSupported,
							},
							{
								Classification: core.ClassificationExpired,
								StartTime:      expiredExpirationDate1,
							},
						},
					},
				},
			},
		}
	})

	Describe("#PrepareForCreate", func() {
		var namespacedCloudProfile *core.NamespacedCloudProfile

		BeforeEach(func() {
			namespacedCloudProfile = &core.NamespacedCloudProfile{}
		})

		DescribeTable("should drop expired versions from the NamespacedCloudProfile",
			func(useKubernetesSettings, useMachineImages bool) {
				if useKubernetesSettings {
					namespacedCloudProfile.Spec.Kubernetes = kubernetesSettings
				}
				if useMachineImages {
					namespacedCloudProfile.Spec.MachineImages = machineImages
				}

				strategy.PrepareForCreate(ctx, namespacedCloudProfile)

				if useKubernetesSettings {
					Expect(namespacedCloudProfile.Spec.Kubernetes.Versions).To(ConsistOf(
						MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.28.0"),
						}), MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.27.3"),
						}), MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.26.4"),
						}), MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.25.6"),
						}),
					))
				}
				if useMachineImages {
					Expect(namespacedCloudProfile.Spec.MachineImages).To(ConsistOf(
						MatchFields(IgnoreExtras, Fields{
							"Name": Equal("machineImage1"),
							"Versions": ConsistOf(MatchFields(IgnoreExtras, Fields{
								"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
									"Version": Equal("2.1.0"),
								})},
							), MatchFields(IgnoreExtras, Fields{
								"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
									"Version": Equal("2.0.3"),
								})},
							)),
						}), MatchFields(IgnoreExtras, Fields{
							"Name": Equal("machineImage2"),
							"Versions": ConsistOf(MatchFields(IgnoreExtras, Fields{
								"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
									"Version": Equal("4.3.0"),
								})},
							), MatchFields(IgnoreExtras, Fields{
								"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
									"Version": Equal("4.2.3"),
								})},
							)),
						}), MatchFields(IgnoreExtras, Fields{
							"Name": Equal("machineImage3"),
							"Versions": ConsistOf(MatchFields(IgnoreExtras, Fields{
								"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
									"Version": Equal("1.4.0"),
								})},
							), MatchFields(IgnoreExtras, Fields{
								"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
									"Version": Equal("1.3.0"),
								})},
							), MatchFields(IgnoreExtras, Fields{
								"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
									"Version": Equal("1.2.3"),
								})},
							)),
						}),
					))
				}
			},

			Entry("only machineImage set", false, true),
			Entry("only kubernetes set", true, false),
			Entry("both kubernetes and machineImages set", true, true),
		)

		It("should not drop expired lifecycle versions when VersionClassificationLifecycle feature gate is disabled", func() {
			DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, false))
			namespacedCloudProfile.Spec.Kubernetes = kubernetesSettings
			namespacedCloudProfile.Spec.MachineImages = machineImages

			strategy.PrepareForCreate(ctx, namespacedCloudProfile)

			Expect(namespacedCloudProfile.Spec.Kubernetes.Versions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Version": Equal("1.24.6"),
			})))
			Expect(namespacedCloudProfile.Spec.Kubernetes.Versions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Version": Equal("1.24.8"),
			})))
			Expect(namespacedCloudProfile.Spec.MachineImages).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Name": Equal("machineImage3"),
				"Versions": ContainElement(MatchFields(IgnoreExtras, Fields{
					"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
						"Version": Equal("1.1.8"),
					}),
				})),
			})))
		})

		It("should drop empty machine image entries from NamespacedCloudProfile after dropping expired versions", func() {
			namespacedCloudProfile.Spec.MachineImages = []core.MachineImage{
				{Name: "machineImage1", Versions: []core.MachineImageVersion{
					{Version: "1.0.0", ExpirationDate: expiredExpirationDate1},
				}},
				{Name: "machineImage2", Versions: []core.MachineImageVersion{
					{Version: "1.2.0"},
				}},
			}

			strategy.PrepareForCreate(ctx, namespacedCloudProfile)

			Expect(namespacedCloudProfile.Spec.MachineImages).To(Equal([]core.MachineImage{
				{Name: "machineImage2", Versions: []core.MachineImageVersion{
					{Version: "1.2.0"},
				}},
			}))
		})

		It("should not drop a machine image entry from NamespacedCloudProfile if the updateStrategy is set", func() {
			namespacedCloudProfile.Spec.MachineImages = []core.MachineImage{
				{
					Name:           "machineImage1",
					UpdateStrategy: new(core.UpdateStrategyMajor),
					Versions: []core.MachineImageVersion{
						{Version: "1.0.0", ExpirationDate: expiredExpirationDate1},
					},
				},
				{
					Name:           "machineImage2",
					UpdateStrategy: new(core.UpdateStrategyMajor),
				},
			}

			strategy.PrepareForCreate(ctx, namespacedCloudProfile)

			Expect(namespacedCloudProfile.Spec.MachineImages).To(Equal([]core.MachineImage{
				{Name: "machineImage1", UpdateStrategy: new(core.UpdateStrategyMajor)},
				{Name: "machineImage2", UpdateStrategy: new(core.UpdateStrategyMajor)},
			}))
		})

		Describe("generation increment", func() {
			It("should set generation to 1 initially", func() {
				strategy.PrepareForCreate(ctx, namespacedCloudProfile)

				Expect(namespacedCloudProfile.Generation).To(Equal(int64(1)))
			})
		})
	})

	Describe("#PrepareForUpdate", func() {
		var (
			newNamespacedCloudProfile *core.NamespacedCloudProfile
			oldNamespacedCloudProfile *core.NamespacedCloudProfile
		)

		BeforeEach(func() {
			oldNamespacedCloudProfile = &core.NamespacedCloudProfile{}
			newNamespacedCloudProfile = &core.NamespacedCloudProfile{}
		})

		It("should drop expired Kubernetes versions not already present in the NamespacedCloudProfile", func() {
			newNamespacedCloudProfile.Spec.Kubernetes = kubernetesSettings

			strategy.PrepareForUpdate(ctx, newNamespacedCloudProfile, oldNamespacedCloudProfile)

			Expect(newNamespacedCloudProfile.Spec.Kubernetes.Versions).To(ConsistOf(
				MatchFields(IgnoreExtras, Fields{
					"Version": Equal("1.28.0"),
				}), MatchFields(IgnoreExtras, Fields{
					"Version": Equal("1.27.3"),
				}), MatchFields(IgnoreExtras, Fields{
					"Version": Equal("1.26.4"),
				}), MatchFields(IgnoreExtras, Fields{
					"Version": Equal("1.25.6"),
				}),
			))
		})

		It("should not drop expired Kubernetes versions already present in the NamespacedCloudProfile", func() {
			oldNamespacedCloudProfile.Spec.Kubernetes = kubernetesSettings
			newNamespacedCloudProfile.Spec.Kubernetes = kubernetesSettings

			strategy.PrepareForUpdate(ctx, newNamespacedCloudProfile, oldNamespacedCloudProfile)

			Expect(newNamespacedCloudProfile.Spec.Kubernetes.Versions).To(ConsistOf(
				MatchFields(IgnoreExtras, Fields{
					"Version": Equal("1.28.0"),
				}), MatchFields(IgnoreExtras, Fields{
					"Version": Equal("1.27.3"),
				}), MatchFields(IgnoreExtras, Fields{
					"Version": Equal("1.26.4"),
				}), MatchFields(IgnoreExtras, Fields{
					"Version": Equal("1.25.6"),
				}), MatchFields(IgnoreExtras, Fields{
					"Version": Equal("1.24.8"),
				}), MatchFields(IgnoreExtras, Fields{
					"Version": Equal("1.24.6"),
				}),
			))
		})

		It("should drop expired MachineImage versions not already present in the NamespacedCloudProfile", func() {
			newNamespacedCloudProfile.Spec.MachineImages = machineImages

			strategy.PrepareForUpdate(ctx, newNamespacedCloudProfile, oldNamespacedCloudProfile)

			Expect(newNamespacedCloudProfile.Spec.MachineImages).To(ConsistOf(
				MatchFields(IgnoreExtras, Fields{
					"Name": Equal("machineImage1"),
					"Versions": ConsistOf(MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("2.1.0"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("2.0.3"),
						})},
					)),
				}), MatchFields(IgnoreExtras, Fields{
					"Name": Equal("machineImage2"),
					"Versions": ConsistOf(MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("4.3.0"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("4.2.3"),
						})},
					)),
				}), MatchFields(IgnoreExtras, Fields{
					"Name": Equal("machineImage3"),
					"Versions": ConsistOf(MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.4.0"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.3.0"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.2.3"),
						})},
					)),
				}),
			))
		})

		It("should not drop expired MachineImage versions already present in the NamespacedCloudProfile", func() {
			oldNamespacedCloudProfile.Spec.MachineImages = machineImages
			newNamespacedCloudProfile.Spec.MachineImages = machineImages

			strategy.PrepareForUpdate(ctx, newNamespacedCloudProfile, oldNamespacedCloudProfile)

			Expect(newNamespacedCloudProfile.Spec.MachineImages).To(ConsistOf(
				MatchFields(IgnoreExtras, Fields{
					"Name": Equal("machineImage1"),
					"Versions": ConsistOf(MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("2.1.0"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("2.0.3"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.9.7"),
						})},
					)),
				}), MatchFields(IgnoreExtras, Fields{
					"Name": Equal("machineImage2"),
					"Versions": ConsistOf(MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("4.3.0"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("4.2.3"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("4.1.8"),
						})},
					)),
				}), MatchFields(IgnoreExtras, Fields{
					"Name": Equal("machineImage3"),
					"Versions": ConsistOf(MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.4.0"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.3.0"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.2.3"),
						})},
					), MatchFields(IgnoreExtras, Fields{
						"ExpirableVersion": MatchFields(IgnoreExtras, Fields{
							"Version": Equal("1.1.8"),
						})},
					)),
				}),
			))
		})

		Describe("generation increment", func() {
			It("should not increment generation if spec has not changed", func() {
				strategy.PrepareForUpdate(ctx, newNamespacedCloudProfile, oldNamespacedCloudProfile)

				Expect(newNamespacedCloudProfile.Generation).To(Equal(oldNamespacedCloudProfile.Generation))
			})

			It("should increment generation if spec has changed", func() {
				newNamespacedCloudProfile.Spec.Parent = core.CloudProfileReference{
					Kind: "abc",
					Name: "def",
				}

				strategy.PrepareForUpdate(ctx, newNamespacedCloudProfile, oldNamespacedCloudProfile)

				Expect(newNamespacedCloudProfile.Generation).To(Equal(oldNamespacedCloudProfile.Generation + 1))
			})

			It("should increment generation if deletion timestamp is set", func() {
				newNamespacedCloudProfile.DeletionTimestamp = &metav1.Time{Time: time.Now()}

				strategy.PrepareForUpdate(ctx, newNamespacedCloudProfile, oldNamespacedCloudProfile)

				Expect(newNamespacedCloudProfile.Generation).To(Equal(oldNamespacedCloudProfile.Generation + 1))
			})
		})

		It("should not allow editing the status", func() {
			newNamespacedCloudProfile.Status = core.NamespacedCloudProfileStatus{
				CloudProfileSpec: core.CloudProfileSpec{
					Kubernetes: core.KubernetesSettings{Versions: []core.ExpirableVersion{
						{Version: "1.27.3"},
					}},
				},
			}

			strategy.PrepareForUpdate(ctx, newNamespacedCloudProfile, oldNamespacedCloudProfile)

			Expect(newNamespacedCloudProfile.Status).To(Equal(oldNamespacedCloudProfile.Status))
		})
	})
})
