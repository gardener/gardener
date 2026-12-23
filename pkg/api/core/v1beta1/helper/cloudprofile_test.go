// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package helper_test

import (
	"time"

	"github.com/Masterminds/semver/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	. "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	"github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
)

var _ = Describe("CloudProfile Helper", func() {
	var (
		trueVar                  = true
		expirationDateInThePast  = metav1.Time{Time: time.Now().AddDate(0, 0, -1)}
		startTimeDateInTheFuture = metav1.Time{Time: time.Now().AddDate(0, 0, +1)}
		now                      = time.Now()
	)

	Context("CurrentLifecycleClassification", func() {
		var now = time.Now()

		When("only the version is specified", func() {
			It("should default to supported", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Version: "1.33.0",
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationSupported))
				Expect(VersionIsActive(version)).To(BeTrue())
			})
		})

		When("legacy classification fields are used", func() {
			It("should return supported", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Classification: new(gardencorev1beta1.ClassificationSupported),
					Version:        "1.28.0",
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationSupported))
				Expect(VersionIsActive(version)).To(BeTrue())
			})

			It("should default to supported when only a future expiration date is set", func() {
				version := gardencorev1beta1.ExpirableVersion{
					ExpirationDate: new(metav1.NewTime(now.Add(1 * time.Hour))),
					Version:        "1.28.0",
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationSupported))
				Expect(VersionIsActive(version)).To(BeTrue())
			})

			It("should return preview when the expiration date is in the future", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Classification: new(gardencorev1beta1.ClassificationPreview),
					Version:        "1.28.0",
					ExpirationDate: new(metav1.NewTime(now.Add(3 * time.Hour))),
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationPreview))
				Expect(VersionIsActive(version)).To(BeTrue())
			})

			It("should return deprecated when the expiration date is in the future", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Classification: new(gardencorev1beta1.ClassificationDeprecated),
					ExpirationDate: new(metav1.NewTime(now.Add(1 * time.Hour))),
					Version:        "1.28.0",
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationDeprecated))
				Expect(VersionIsActive(version)).To(BeTrue())
			})

			It("should return expired when the expiration date is in the past", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Classification: new(gardencorev1beta1.ClassificationDeprecated),
					ExpirationDate: new(metav1.NewTime(now.Add(-1 * time.Hour))),
					Version:        "1.28.0",
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationExpired))
				Expect(VersionIsActive(version)).To(BeFalse())
			})

			It("should return expired when the expiration date is in the past and classification is nil", func() {
				version := gardencorev1beta1.ExpirableVersion{
					ExpirationDate: new(metav1.NewTime(now.Add(-1 * time.Hour))),
					Version:        "1.28.0",
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationExpired))
				Expect(VersionIsActive(version)).To(BeFalse())
			})
		})

		When("lifecycle stages are used", func() {
			It("should treat the first lifecycle stage without a start time as active", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Version: "1.28.5",
					Lifecycle: []gardencorev1beta1.LifecycleStage{
						{
							Classification: gardencorev1beta1.ClassificationPreview,
						},
						{
							Classification: gardencorev1beta1.ClassificationSupported,
							StartTime:      new(metav1.NewTime(now.Add(3 * time.Hour))),
						},
						{
							Classification: gardencorev1beta1.ClassificationDeprecated,
							StartTime:      new(metav1.NewTime(now.Add(4 * time.Hour))),
						},
						{
							Classification: gardencorev1beta1.ClassificationExpired,
							StartTime:      new(metav1.NewTime(now.Add(5 * time.Hour))),
						},
					},
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationPreview))
				Expect(VersionIsActive(version)).To(BeTrue())
			})

			It("should return unavailable when the first lifecycle stage starts in the future", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Version: "1.33.0",
					Lifecycle: []gardencorev1beta1.LifecycleStage{
						{
							Classification: gardencorev1beta1.ClassificationSupported,
							StartTime:      new(metav1.NewTime(now.Add(3 * time.Hour))),
						},
					},
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationUnavailable))
				Expect(VersionIsActive(version)).To(BeFalse())
				Expect(VersionIsUnavailable(version)).To(BeTrue())
			})

			It("should return preview when the version is in the preview stage", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Version: "1.33.0",
					Lifecycle: []gardencorev1beta1.LifecycleStage{
						{
							Classification: gardencorev1beta1.ClassificationPreview,
							StartTime:      new(metav1.NewTime(now.Add(-1 * time.Hour))),
						},
						{
							Classification: gardencorev1beta1.ClassificationSupported,
							StartTime:      new(metav1.NewTime(now.Add(3 * time.Hour))),
						},
					},
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationPreview))
				Expect(VersionIsActive(version)).To(BeTrue())
			})

			It("should return supported when the version is in the supported stage", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Version: "1.33.0",
					Lifecycle: []gardencorev1beta1.LifecycleStage{
						{
							Classification: gardencorev1beta1.ClassificationPreview,
							StartTime:      new(metav1.NewTime(now.Add(-3 * time.Hour))),
						},
						{
							Classification: gardencorev1beta1.ClassificationSupported,
							StartTime:      new(metav1.NewTime(now.Add(-1 * time.Hour))),
						},
						{
							Classification: gardencorev1beta1.ClassificationDeprecated,
							StartTime:      new(metav1.NewTime(now.Add(5 * time.Hour))),
						},
						{
							Classification: gardencorev1beta1.ClassificationExpired,
							StartTime:      new(metav1.NewTime(now.Add(8 * time.Hour))),
						},
					},
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationSupported))
				Expect(VersionIsActive(version)).To(BeTrue())
			})

			It("should return deprecated when the version is in the deprecated stage", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Version: "1.33.0",
					Lifecycle: []gardencorev1beta1.LifecycleStage{
						{
							Classification: gardencorev1beta1.ClassificationSupported,
							StartTime:      new(metav1.NewTime(now.Add(-4 * time.Hour))),
						},
						{
							Classification: gardencorev1beta1.ClassificationDeprecated,
							StartTime:      new(metav1.NewTime(now.Add(-3 * time.Hour))),
						},
						{
							Classification: gardencorev1beta1.ClassificationExpired,
							StartTime:      new(metav1.NewTime(now.Add(1 * time.Hour))),
						},
					},
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationDeprecated))
				Expect(VersionIsActive(version)).To(BeTrue())
			})

			It("should return expired when the version is in the expired stage", func() {
				version := gardencorev1beta1.ExpirableVersion{
					Version: "1.33.0",
					Lifecycle: []gardencorev1beta1.LifecycleStage{
						{
							Classification: gardencorev1beta1.ClassificationSupported,
							StartTime:      new(metav1.NewTime(now.Add(-4 * time.Hour))),
						},
						{
							Classification: gardencorev1beta1.ClassificationDeprecated,
							StartTime:      new(metav1.NewTime(now.Add(-3 * time.Hour))),
						},
						{
							Classification: gardencorev1beta1.ClassificationExpired,
							StartTime:      new(metav1.NewTime(now.Add(-1 * time.Hour))),
						},
					},
				}
				Expect(CurrentLifecycleClassification(version)).To(Equal(gardencorev1beta1.ClassificationExpired))
				Expect(VersionIsActive(version)).To(BeFalse())
			})
		})
	})

	Context("FindNewlyUnavailableExpirableVersions", func() {
		It("should return only newly unavailable versions", func() {
			oldVersions := []gardencorev1beta1.ExpirableVersion{
				{
					Version: "1.0.0",
					Lifecycle: []gardencorev1beta1.LifecycleStage{{
						Classification: gardencorev1beta1.ClassificationSupported,
					}},
				},
				{
					Version: "2.0.0",
					Lifecycle: []gardencorev1beta1.LifecycleStage{{
						Classification: gardencorev1beta1.ClassificationExpired,
					}},
				},
				{
					Version: "3.0.0",
					Lifecycle: []gardencorev1beta1.LifecycleStage{{
						Classification: gardencorev1beta1.ClassificationUnavailable,
					}},
				},
			}
			newVersions := []gardencorev1beta1.ExpirableVersion{
				{
					Version: "1.0.0",
					Lifecycle: []gardencorev1beta1.LifecycleStage{{
						Classification: gardencorev1beta1.ClassificationUnavailable,
					}},
				},
				{
					Version: "2.0.0",
					Lifecycle: []gardencorev1beta1.LifecycleStage{{
						Classification: gardencorev1beta1.ClassificationUnavailable,
					}},
				},
				{
					Version: "3.0.0", // Already unavailable version is ignored
					Lifecycle: []gardencorev1beta1.LifecycleStage{{
						Classification: gardencorev1beta1.ClassificationUnavailable,
					}},
				},
				{
					Version: "4.0.0", // New added version is ignored
					Lifecycle: []gardencorev1beta1.LifecycleStage{{
						Classification: gardencorev1beta1.ClassificationUnavailable,
					}},
				},
			}

			result := FindNewlyUnavailableExpirableVersions(newVersions, oldVersions)
			Expect(result.UnsortedList()).To(ConsistOf("1.0.0", "2.0.0"))
		})
	})

	Context("ToLifecycleStages", func() {
		It("returns unchanged lifecycle when lifecycle stages are already defined", func() {
			stages := []gardencorev1beta1.LifecycleStage{
				{Classification: gardencorev1beta1.ClassificationPreview},
				{Classification: gardencorev1beta1.ClassificationSupported, StartTime: new(metav1.NewTime(now.Add(time.Hour)))},
			}
			result := ToLifecycleStages(gardencorev1beta1.ExpirableVersion{
				Version:   "1.28.0",
				Lifecycle: stages,
			})
			Expect(result).To(Equal(stages))
		})

		It("returns supported stage when no lifecycle stages and no legacy classification fields are present", func() {
			result := ToLifecycleStages(gardencorev1beta1.ExpirableVersion{
				Version: "1.28.0",
			})
			Expect(result).To(Equal([]gardencorev1beta1.LifecycleStage{
				{Classification: gardencorev1beta1.ClassificationSupported},
			}))
		})

		It("converts legacy classification without expiration date", func() {
			result := ToLifecycleStages(gardencorev1beta1.ExpirableVersion{
				Version:        "1.28.0",
				Classification: new(gardencorev1beta1.ClassificationPreview),
			})
			Expect(result).To(Equal([]gardencorev1beta1.LifecycleStage{
				{Classification: gardencorev1beta1.ClassificationPreview},
			}))
		})

		It("converts legacy expiration date without classification", func() {
			expiry := new(metav1.NewTime(now.Add(time.Hour)))
			result := ToLifecycleStages(gardencorev1beta1.ExpirableVersion{
				Version:        "1.28.0",
				ExpirationDate: expiry,
			})
			Expect(result).To(Equal([]gardencorev1beta1.LifecycleStage{
				{Classification: gardencorev1beta1.ClassificationSupported},
				{Classification: gardencorev1beta1.ClassificationExpired, StartTime: expiry},
			}))
		})

		It("converts both legacy classification and expiration date", func() {
			expiry := new(metav1.NewTime(now.Add(time.Hour)))
			result := ToLifecycleStages(gardencorev1beta1.ExpirableVersion{
				Version:        "1.28.0",
				Classification: new(gardencorev1beta1.ClassificationDeprecated),
				ExpirationDate: expiry,
			})
			Expect(result).To(Equal([]gardencorev1beta1.LifecycleStage{
				{Classification: gardencorev1beta1.ClassificationDeprecated},
				{Classification: gardencorev1beta1.ClassificationExpired, StartTime: expiry},
			}))
		})
	})

	Describe("Get the duration until the next lifecycle stage from the CloudProfile", func() {
		var (
			now              = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
			cloudProfileSpec gardencorev1beta1.CloudProfileSpec
		)

		BeforeEach(func() {
			cloudProfileSpec =
				gardencorev1beta1.CloudProfileSpec{
					Kubernetes: gardencorev1beta1.KubernetesSettings{
						Versions: []gardencorev1beta1.ExpirableVersion{
							{},
						},
					},
					MachineImages: []gardencorev1beta1.MachineImage{
						{
							Versions: []gardencorev1beta1.MachineImageVersion{
								{},
							},
						},
					},
				}
		})

		addK8sLifecycles := func(ts ...time.Duration) {
			for _, t := range ts {
				cloudProfileSpec.Kubernetes.Versions[0].Lifecycle = append(
					cloudProfileSpec.Kubernetes.Versions[0].Lifecycle,
					gardencorev1beta1.LifecycleStage{
						StartTime: new(metav1.NewTime(now.Add(t))),
					},
				)
			}
		}

		addMachineLifecycles := func(ts ...time.Duration) {
			for _, t := range ts {
				cloudProfileSpec.MachineImages[0].Versions[0].Lifecycle = append(
					cloudProfileSpec.MachineImages[0].Versions[0].Lifecycle,
					gardencorev1beta1.LifecycleStage{
						StartTime: new(metav1.NewTime(now.Add(t))),
					},
				)
			}
		}

		It("should prefer lifecycle over expiration ", func() {
			addK8sLifecycles(2*time.Hour, 5*time.Hour)
			cloudProfileSpec.Kubernetes.Versions[0].ExpirationDate = new(metav1.NewTime(now.Add(1 * time.Hour)))
			Expect(DurationUntilNextVersionTransition(&cloudProfileSpec, now)).To(
				BeNumerically("~", 2*time.Hour, 100*time.Millisecond),
			)
		})

		It("should use expiration if now lifecycle is set", func() {
			cloudProfileSpec.Kubernetes.Versions[0].ExpirationDate = new(metav1.NewTime(now.Add(1 * time.Hour)))
			Expect(DurationUntilNextVersionTransition(&cloudProfileSpec, now)).To(
				BeNumerically("~", 1*time.Hour, 100*time.Millisecond),
			)
		})

		It("should return the duration of the next k8s version lifecycle based on a chronological order", func() {
			addK8sLifecycles(2*time.Hour, 5*time.Hour)
			Expect(DurationUntilNextVersionTransition(&cloudProfileSpec, now)).To(
				BeNumerically("~", 2*time.Hour, 100*time.Millisecond),
			)
		})

		It("should return the duration of the next k8s version lifecycle without a chronological order", func() {
			addK8sLifecycles(3*time.Hour, 1*time.Hour)
			Expect(DurationUntilNextVersionTransition(&cloudProfileSpec, now)).To(
				BeNumerically("~", 1*time.Hour, 100*time.Millisecond),
			)
		})

		It("should return the duration of the next k8s version lifecycle with start time in the past", func() {
			addK8sLifecycles(3*time.Hour, -1*time.Hour)
			Expect(DurationUntilNextVersionTransition(&cloudProfileSpec, now)).To(
				BeNumerically("~", 3*time.Hour, 100*time.Millisecond),
			)
		})

		It("should return the duration of the next machine version lifecycle based on a chronological order", func() {
			addMachineLifecycles(2*time.Hour, 5*time.Hour)
			Expect(DurationUntilNextVersionTransition(&cloudProfileSpec, now)).To(
				BeNumerically("~", 2*time.Hour, 100*time.Millisecond),
			)
		})

		It("should return the duration of the next machine version lifecycle without a chronological order", func() {
			addMachineLifecycles(3*time.Hour, 1*time.Hour)
			Expect(DurationUntilNextVersionTransition(&cloudProfileSpec, now)).To(
				BeNumerically("~", 1*time.Hour, 100*time.Millisecond),
			)
		})

		It("should return the duration of the next machine version lifecycle with start time in the past", func() {
			addMachineLifecycles(3*time.Hour, -1*time.Hour)
			Expect(DurationUntilNextVersionTransition(&cloudProfileSpec, now)).To(
				BeNumerically("~", 3*time.Hour, 100*time.Millisecond),
			)
		})

		It("should return the duration of the next k8s and machine version lifecycle", func() {
			addK8sLifecycles(1*time.Hour, 2*time.Hour)
			addMachineLifecycles(3*time.Hour, 4*time.Hour)
			Expect(DurationUntilNextVersionTransition(&cloudProfileSpec, now)).To(
				BeNumerically("~", 1*time.Hour, 100*time.Millisecond),
			)
		})
	})

	Describe("#FindMachineImageVersion", func() {
		var machineImages []gardencorev1beta1.MachineImage

		BeforeEach(func() {
			machineImages = []gardencorev1beta1.MachineImage{
				{
					Name: "coreos",
					Versions: []gardencorev1beta1.MachineImageVersion{
						{
							ExpirableVersion: gardencorev1beta1.ExpirableVersion{
								Version: "0.0.2",
							},
						},
						{
							ExpirableVersion: gardencorev1beta1.ExpirableVersion{
								Version: "0.0.3",
							},
						},
					},
				},
			}
		})

		It("should find the machine image version when it exists", func() {
			expected := gardencorev1beta1.MachineImageVersion{
				ExpirableVersion: gardencorev1beta1.ExpirableVersion{
					Version: "0.0.3",
				},
			}

			actual, ok := FindMachineImageVersion(machineImages, "coreos", "0.0.3")
			Expect(ok).To(BeTrue())
			Expect(actual).To(Equal(expected))
		})

		It("should return false when machine image with the given name does not exist", func() {
			actual, ok := FindMachineImageVersion(machineImages, "foo", "0.0.3")
			Expect(ok).To(BeFalse())
			Expect(actual).To(Equal(gardencorev1beta1.MachineImageVersion{}))
		})

		It("should return false when machine image version with the given version does not exist", func() {
			actual, ok := FindMachineImageVersion(machineImages, "coreos", "0.0.4")
			Expect(ok).To(BeFalse())
			Expect(actual).To(Equal(gardencorev1beta1.MachineImageVersion{}))
		})
	})

	Describe("#ShootMachineImageVersionExists", func() {
		var (
			constraint        gardencorev1beta1.MachineImage
			shootMachineImage gardencorev1beta1.ShootMachineImage
		)

		BeforeEach(func() {
			constraint = gardencorev1beta1.MachineImage{
				Name: "coreos",
				Versions: []gardencorev1beta1.MachineImageVersion{
					{
						ExpirableVersion: gardencorev1beta1.ExpirableVersion{
							Version: "0.0.2",
						},
					},
					{
						ExpirableVersion: gardencorev1beta1.ExpirableVersion{
							Version: "0.0.3",
						},
					},
				},
			}

			shootMachineImage = gardencorev1beta1.ShootMachineImage{
				Name:    "coreos",
				Version: new("0.0.2"),
			}
		})

		It("should determine that the version exists", func() {
			exists, index := ShootMachineImageVersionExists(constraint, shootMachineImage)
			Expect(exists).To(Equal(trueVar))
			Expect(index).To(Equal(0))
		})

		It("should determine that the version does not exist", func() {
			shootMachineImage.Name = "xy"
			exists, _ := ShootMachineImageVersionExists(constraint, shootMachineImage)
			Expect(exists).To(BeFalse())
		})

		It("should determine that the version does not exist", func() {
			shootMachineImage.Version = new("0.0.4")
			exists, _ := ShootMachineImageVersionExists(constraint, shootMachineImage)
			Expect(exists).To(BeFalse())
		})
	})

	DescribeTable("#FindMachineTypeByName",
		func(machines []gardencorev1beta1.MachineType, name string, expectedMachine *gardencorev1beta1.MachineType) {
			Expect(FindMachineTypeByName(machines, name)).To(Equal(expectedMachine))
		},

		Entry("no workers", nil, "", nil),
		Entry("worker not found", []gardencorev1beta1.MachineType{{Name: "foo"}}, "bar", nil),
		Entry("worker found", []gardencorev1beta1.MachineType{{Name: "foo"}}, "foo", &gardencorev1beta1.MachineType{Name: "foo"}),
	)

	var (
		previewClassification    = gardencorev1beta1.ClassificationPreview
		deprecatedClassification = gardencorev1beta1.ClassificationDeprecated
		supportedClassification  = gardencorev1beta1.ClassificationSupported
		unavailableLifecycle     = []gardencorev1beta1.LifecycleStage{{
			Classification: supportedClassification,
			StartTime:      &startTimeDateInTheFuture,
		}}
	)

	DescribeTable("#GetOverallLatestVersionForAutoUpdate",
		func(versions []gardencorev1beta1.ExpirableVersion, currentVersion string, foundVersion bool, expectedVersion string, expectError bool) {
			qualifyingVersionFound, latestVersion, err := GetOverallLatestVersionForAutoUpdate(versions, currentVersion)
			if expectError {
				Expect(err).To(HaveOccurred())
				return
			}
			Expect(err).ToNot(HaveOccurred())
			Expect(qualifyingVersionFound).To(Equal(foundVersion))
			Expect(latestVersion).To(Equal(expectedVersion))
		},
		Entry("Get latest version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "1.17.1",
				},
				{
					Version: "1.15.0",
				},
				{
					Version: "1.14.3",
				},
				{
					Version: "1.13.1",
				},
			},
			"1.14.3",
			true,
			"1.17.1",
			false,
		),
		Entry("Get latest version across major versions",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "3.0.1",
				},
				{
					Version:        "2.1.1",
					Classification: &deprecatedClassification,
				},
				{
					Version:        "2.0.0",
					Classification: &supportedClassification,
				},
				{
					Version: "0.4.1",
				},
			},
			"0.4.1",
			true,
			"3.0.1",
			false,
		),
		Entry("Get latest version across major versions, preferring lower supported version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:        "3.0.1",
					Classification: &deprecatedClassification,
				},
				{
					Version:        "2.1.1",
					Classification: &deprecatedClassification,
				},
				{
					Version:        "2.0.0",
					Classification: &supportedClassification,
				},
				{
					Version: "0.4.1",
				},
			},
			"0.4.1",
			true,
			"2.0.0",
			false,
		),
		Entry("Expect no higher version than the current version to be found, as already on the latest version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "1.17.1",
				},
				{
					Version: "1.15.0",
				},
				{
					Version: "1.14.3",
				},
				{
					Version: "1.13.1",
				},
			},
			"1.17.1",
			false,
			"",
			false,
		),
		Entry("Expect to first update to the latest patch version of the same minor before updating to the overall latest version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "1.17.1",
				},
				{
					Version: "1.15.3",
				},
				{
					Version: "1.15.0",
				},
			},
			"1.15.0",
			true,
			"1.15.3",
			false,
		),
		Entry("Expect no qualifying version to be found - machine image has only versions in preview and expired versions",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:        "1.17.1",
					Classification: &previewClassification,
				},
				{
					Version:        "1.15.0",
					Classification: &previewClassification,
				},
				{
					Version:        "1.14.3",
					ExpirationDate: &expirationDateInThePast,
				},
				{
					Version:        "1.13.1",
					ExpirationDate: &expirationDateInThePast,
				},
			},
			"1.13.1",
			false,
			"",
			false,
		),
		Entry("Expect no qualifying version to be found - machine image has only unavailable and expired versions",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:   "1.17.1",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version:   "1.15.0",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version:        "1.14.3",
					ExpirationDate: &expirationDateInThePast,
				},
				{
					Version:        "1.13.1",
					ExpirationDate: &expirationDateInThePast,
				},
			},
			"1.13.1",
			false,
			"",
			false,
		),
		Entry("Expect unavailable higher versions to be skipped when selecting latest supported version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:   "3.0.0",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version:   "1.18.0",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version:        "1.17.1",
					Classification: &supportedClassification,
				},
				{
					Version: "1.15.0",
				},
			},
			"1.15.0",
			true,
			"1.17.1",
			false,
		),
		Entry("Expect older but supported version to be preferred over newer but deprecated one",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:        "1.17.1",
					Classification: &deprecatedClassification,
				},
				{
					Version:        "1.16.1",
					Classification: &supportedClassification,
				},
				{
					Version:        "1.15.0",
					Classification: &previewClassification,
				},
				{
					Version:        "1.14.3",
					ExpirationDate: &expirationDateInThePast,
				},
				{
					Version:        "1.13.1",
					ExpirationDate: &expirationDateInThePast,
				},
			},
			"1.13.1",
			true,
			"1.16.1",
			false,
		),
		Entry("Expect latest deprecated version to be selected when there is no supported version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:   "1.17.4",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version:        "1.17.3",
					Classification: &previewClassification,
				},
				{
					Version:        "1.17.2",
					ExpirationDate: &expirationDateInThePast,
				},
				{
					Version:        "1.17.1",
					Classification: &deprecatedClassification,
				},
				{
					Version:        "1.16.1",
					Classification: &deprecatedClassification,
				},
				{
					Version:        "1.15.0",
					Classification: &previewClassification,
				},
				{
					Version:        "1.14.3",
					ExpirationDate: &expirationDateInThePast,
				},
			},
			"1.14.3",
			true,
			"1.17.1",
			false,
		),
	)

	DescribeTable("#GetLatestQualifyingVersion",
		func(original []gardencorev1beta1.ExpirableVersion, expectVersionToBeFound bool, expected *gardencorev1beta1.ExpirableVersion, expectError bool) {
			qualifyingVersionFound, latestVersion, err := GetLatestQualifyingVersion(original, nil)
			if expectError {
				Expect(err).To(HaveOccurred())
				return
			}
			Expect(err).ToNot(HaveOccurred())
			Expect(qualifyingVersionFound).To(Equal(expectVersionToBeFound))
			Expect(latestVersion).To(Equal(expected))
		},
		Entry("Get latest non-preview and non-unavailable version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:   "1.18.0",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version:        "1.17.2",
					Classification: &previewClassification,
				},
				{
					Version: "1.17.1",
				},
				{
					Version: "1.15.0",
				},
				{
					Version: "1.14.3",
				},
				{
					Version: "1.13.1",
				},
			},
			true,
			&gardencorev1beta1.ExpirableVersion{
				Version: "1.17.1",
			},
			false,
		),
		Entry("Expect no qualifying version to be found - only unavailable versions available",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:   "1.18.0",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version:   "1.17.2",
					Lifecycle: unavailableLifecycle,
				},
			},
			false,
			nil,
			false,
		),
		Entry("Expect no qualifying version to be found - no latest version could be found",
			[]gardencorev1beta1.ExpirableVersion{},
			false,
			nil,
			false,
		),
		Entry("Expect error, because contains invalid semVer",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "1.213123xx",
				},
			},
			false,
			nil,
			true,
		),
	)

	DescribeTable("#GetQualifyingVersionForNextHigher",
		func(original []gardencorev1beta1.ExpirableVersion, currentVersion string, getNextHigherMinor bool, expectVersionToBeFound bool, expected *string, expectedNextMinorOrMajorVersion uint64, expectError bool) {
			var (
				majorMinor    GetMajorOrMinor
				filterSmaller VersionPredicate
			)

			currentSemVerVersion := semver.MustParse(currentVersion)

			// setup filter for smaller minor or smaller major
			if getNextHigherMinor {
				majorMinor = func(v semver.Version) uint64 { return v.Minor() }
				filterSmaller = FilterEqualAndSmallerMinorVersion(*currentSemVerVersion)
			} else {
				majorMinor = func(v semver.Version) uint64 { return v.Major() }
				filterSmaller = FilterEqualAndSmallerMajorVersion(*currentSemVerVersion)
			}

			foundVersion, qualifyingVersion, nextMinorOrMajorVersion, err := GetQualifyingVersionForNextHigher(original, majorMinor, currentSemVerVersion, filterSmaller)
			if expectError {
				Expect(err).To(HaveOccurred())
				return
			}
			Expect(nextMinorOrMajorVersion).To(Equal(expectedNextMinorOrMajorVersion))
			Expect(err).ToNot(HaveOccurred())
			Expect(foundVersion).To(Equal(expectVersionToBeFound))
			if foundVersion {
				Expect(qualifyingVersion.Version).To(Equal(*expected))
			}
		},
		Entry("Get latest non-preview and non-unavailable version for next higher minor version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:   "1.3.3",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version:        "1.3.2",
					Classification: &previewClassification,
				},
				{
					Version:        "1.3.2",
					ExpirationDate: &expirationDateInThePast,
				},
				{
					Version:        "1.3.1",
					ExpirationDate: &expirationDateInThePast,
				},
				{
					Version: "1.1.1",
				},
				{
					Version: "1.0.0",
				},
			},
			"1.1.0",
			true, // target minor
			true,
			new("1.3.2"),
			uint64(3), // next minor version to be found
			false,
		),
		Entry("Get latest non-preview and non-unavailable version for next higher major version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:   "4.5.0",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version:        "4.4.2",
					Classification: &previewClassification,
				},
				{
					Version:        "4.3.2",
					ExpirationDate: &expirationDateInThePast,
				},
				{
					Version:        "4.3.1",
					ExpirationDate: &expirationDateInThePast,
				},
				{
					Version: "1.1.0",
				},
				{
					Version: "1.0.0",
				},
			},
			"1.1.0",
			false, // target major
			true,
			new("4.3.2"),
			uint64(4), // next major version to be found
			false,
		),
		Entry("Skip next higher minor version if contains no qualifying version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "1.4.2",
				},
				{
					Version:        "1.3.2",
					Classification: &previewClassification,
				},
				{
					Version: "1.1.1",
				},
				{
					Version: "1.0.0",
				},
			},
			"1.1.0",
			true, // target minor
			true,
			new("1.4.2"),
			uint64(3), // next minor version to be found
			false,
		),
		Entry("Skip next higher major version if contains no qualifying version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "4.4.2",
				},
				{
					Version:        "3.3.2",
					Classification: &previewClassification,
				},
				{
					Version: "1.1.1",
				},
				{
					Version: "1.0.0",
				},
			},
			"1.1.0",
			false, // target major
			true,
			new("4.4.2"),
			uint64(3), // next major version to be found
			false,
		),
		Entry("Skip next higher minor version if contains only unavailable versions",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "1.4.2",
				},
				{
					Version:   "1.3.2",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version: "1.1.1",
				},
				{
					Version: "1.0.0",
				},
			},
			"1.1.0",
			true, // target minor
			true,
			new("1.4.2"),
			uint64(3), // next minor version to be found
			false,
		),
		Entry("Skip next higher major version if contains only unavailable versions",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "4.4.2",
				},
				{
					Version:   "3.3.2",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version: "1.1.1",
				},
				{
					Version: "1.0.0",
				},
			},
			"1.1.0",
			false, // target major
			true,
			new("4.4.2"),
			uint64(3), // next major version to be found
			false,
		),
		Entry("Expect no qualifying version to be found - only unavailable versions in higher minor",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version:   "1.3.2",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version:   "1.2.0",
					Lifecycle: unavailableLifecycle,
				},
				{
					Version: "1.1.1",
				},
				{
					Version: "1.0.0",
				},
			},
			"1.1.0",
			true, // target minor
			false,
			nil,
			uint64(2), // next minor version to be found
			false,
		),
		Entry("Expect no version to be found: already on highest version in major",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "2.0.0",
				},
				{
					Version:        "1.3.2",
					Classification: &previewClassification,
				},
				{
					Version: "1.1.1",
				},
				{
					Version: "1.0.0",
				},
			},
			"1.1.0",
			true, // target minor
			false,
			nil,
			uint64(3), // next minor version to be found
			false,
		),
		Entry("Expect no version to be found: already on overall highest version",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "2.0.0",
				},
			},
			"2.0.0",
			false, // target major
			false,
			nil,
			uint64(0), // next minor version to be found
			false,
		),
		Entry("Expect no qualifying version to be found - no latest version could be found",
			[]gardencorev1beta1.ExpirableVersion{},
			"1.1.0",
			true, // target minor
			false,
			nil,
			uint64(0),
			false,
		),
		Entry("Expect error, because contains invalid semVer",
			[]gardencorev1beta1.ExpirableVersion{
				{
					Version: "1.213123xx",
				},
			},
			"1.1.0",
			false,
			false,
			nil,
			uint64(1),
			true,
		),
	)

	Describe("#Expirable Version Helper", func() {
		classificationPreview := gardencorev1beta1.ClassificationPreview

		DescribeTable("#GetLatestVersionForPatchAutoUpdate",
			func(currentVersion string, cloudProfileVersions []gardencorev1beta1.ExpirableVersion, expectedVersion string, qualifyingVersionFound bool) {
				ok, newVersion, err := GetLatestVersionForPatchAutoUpdate(cloudProfileVersions, currentVersion)
				Expect(err).ToNot(HaveOccurred())
				Expect(ok).To(Equal(qualifyingVersionFound))
				Expect(newVersion).To(Equal(expectedVersion))
			},
			Entry("Do not consider preview / unavailable versions for patch update.",
				"1.12.2",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{
						Version:   "1.12.11",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1.12.9",
						Classification: &previewClassification,
					},
					{
						Version:        "1.12.4",
						Classification: &previewClassification,
					},
					// latest qualifying version for updating version 1.12.2
					{Version: "1.12.3"},
					{Version: "1.12.2"},
				},
				"1.12.3",
				true,
			),
			Entry("Do not consider expired versions for patch update.",
				"1.12.2",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{
						Version:        "1.12.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.12.4",
						ExpirationDate: &expirationDateInThePast,
					},
					// latest qualifying version for updating version 1.12.2
					{Version: "1.12.3"},
					{Version: "1.12.2"},
				},
				"1.12.3",
				true,
			),
			Entry("Should not find qualifying version - no higher version available that is not expired, preview or unavailable.",
				"1.12.2",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{
						Version:   "1.12.10",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1.12.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.12.4",
						Classification: &previewClassification,
					},
					{Version: "1.12.2"},
				},
				"",
				false,
			),
			Entry("Should not find qualifying version - is already highest version of minor.",
				"1.12.2",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.2"},
					{Version: "1.12.1"},
				},
				"",
				false,
			),
			Entry("Should not find qualifying version - is already on latest version of latest minor.",
				"1.15.1",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.2"},
				},
				"",
				false,
			),
		)

		DescribeTable("#GetLatestVersionForMinorAutoUpdate",
			func(currentVersion string, cloudProfileVersions []gardencorev1beta1.ExpirableVersion, expectedVersion string, qualifyingVersionFound bool) {
				foundVersion, newVersion, err := GetLatestVersionForMinorAutoUpdate(cloudProfileVersions, currentVersion)
				Expect(err).ToNot(HaveOccurred())
				Expect(foundVersion).To(Equal(qualifyingVersionFound))
				Expect(newVersion).To(Equal(expectedVersion))
			},
			Entry("Should find qualifying version - the latest version for the major.",
				"1.12.2",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.0.0"},
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.2"},
				},
				"1.15.1",
				true,
			),
			Entry("Should find qualifying version - the latest version for the major.",
				"0.2.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.0.0"},
					{Version: "1.15.1"},
					{Version: "0.4.1"},
					{Version: "0.4.0"},
					{Version: "0.2.3"},
				},
				"0.4.1",
				true,
			),
			Entry("Should find qualifying version - do not consider preview or unavailable versions for auto updates.",
				"1.12.2",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.0.0"},
					{
						Version:   "1.16.0",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1.15.2",
						Classification: &previewClassification,
					},
					// latest qualifying version for updating version 1.12.2 to the latest version for the major
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
				},
				"1.15.1",
				true,
			),
			Entry("Should find qualifying version - always first update to latest patch of minor.",
				"1.12.2",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.0.0"},
					{
						Version:        "1.15.2",
						Classification: &previewClassification,
					},
					// latest qualifying version for updating version 1.12.2 to the latest version for the major
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.3"},
					{Version: "1.12.2"},
				},
				"1.12.3",
				true,
			),
			Entry("Should find qualifying version - do not consider expired versions for auto updates.",
				"1.1.2",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.0.0"},
					{
						Version:        "1.12.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.12.4",
						ExpirationDate: &expirationDateInThePast,
					},
					// latest qualifying version for updating version 1.1.2
					{Version: "1.10.3"},
					{Version: "1.10.2"},
					{Version: "1.1.2"},
					{Version: "1.0.2"},
				},
				"1.10.3",
				true,
			),
			Entry("Should not find qualifying version - no higher version available that is not expired, preview or unavailable.",
				"1.12.2",
				[]gardencorev1beta1.ExpirableVersion{
					{
						Version:   "1.17.1",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1.15.1",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.15.0",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.14.4",
						Classification: &previewClassification,
					},
					{Version: "1.12.2"},
				},
				"",
				false,
			),
			Entry("Should not find qualifying version - is already highest version of major.",
				"1.15.1",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.0.0"},
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.2"},
					{Version: "1.12.1"},
				},
				"",
				false,
			),
			Entry("Should not find qualifying version - current version is higher than any given version in major.",
				"1.17.1",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.0.0"},
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.2"},
					{Version: "1.12.1"},
				},
				"",
				false,
			),
		)

		DescribeTable("#GetVersionForForcefulUpdateToConsecutiveMinor",
			func(currentVersion string, cloudProfileVersions []gardencorev1beta1.ExpirableVersion, expectedVersion string, qualifyingVersionFound bool) {
				ok, newVersion, err := GetVersionForForcefulUpdateToConsecutiveMinor(cloudProfileVersions, currentVersion)
				Expect(err).ToNot(HaveOccurred())
				Expect(ok).To(Equal(qualifyingVersionFound))
				Expect(newVersion).To(Equal(expectedVersion))
			},
			Entry("Do not consider preview or unavailable versions of the consecutive minor version.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{
						Version:   "1.12.10",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1.12.9",
						Classification: &previewClassification,
					},
					{
						Version:        "1.12.4",
						Classification: &previewClassification,
					},
					// latest qualifying version for minor version update for version 1.11.3
					{Version: "1.12.3"},
					{Version: "1.12.2"},
					{Version: "1.11.3"},
				},
				"1.12.3",
				true,
			),
			Entry("Should find qualifying version - latest non-expired version of the consecutive minor version.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{
						Version:        "1.12.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.12.4",
						ExpirationDate: &expirationDateInThePast,
					},
					// latest qualifying version for updating version 1.11.3
					{Version: "1.12.3"},
					{Version: "1.12.2"},
					{Version: "1.11.3"},
					{Version: "1.10.1"},
					{Version: "1.9.0"},
				},
				"1.12.3",
				true,
			),
			// check that multiple consecutive minor versions are possible
			Entry("Should find qualifying version if there are only expired versions available in the consecutive minor version - pick latest expired version of that minor.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					// latest qualifying version for updating version 1.11.3
					{
						Version:        "1.12.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.12.4",
						ExpirationDate: &expirationDateInThePast,
					},
					{Version: "1.11.3"},
				},
				"1.12.9",
				true,
			),
			Entry("Should pick latest expired version of the consecutive minor version and skip unavailable versions.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{
						Version:   "1.12.10",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1.12.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.12.4",
						ExpirationDate: &expirationDateInThePast,
					},
					{Version: "1.11.3"},
				},
				"1.12.9",
				true,
			),
			Entry("Should not find qualifying version - consecutive minor version only has unavailable versions.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{
						Version:   "1.12.1",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:   "1.12.0",
						Lifecycle: unavailableLifecycle,
					},
					{Version: "1.11.3"},
				},
				"",
				false,
			),
			Entry("Should not find qualifying version - there is no consecutive minor version available.",
				"1.10.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.0.0"},
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{
						Version:        "1.12.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.12.4",
						ExpirationDate: &expirationDateInThePast,
					},
					{Version: "1.12.3"},
					{Version: "1.12.2"},
					{Version: "1.10.3"},
				},
				"",
				false,
			),
			Entry("Should not find qualifying version - already on latest minor version.",
				"1.15.1",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.2"},
				},
				"",
				false,
			),
			Entry("Should not find qualifying version - is already on latest version of latest minor version.",
				"1.15.1",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.2"},
				},
				"",
				false,
			),
		)

		DescribeTable("#GetVersionForForcefulUpdateToNextHigherMinor",
			func(currentVersion string, cloudProfileVersions []gardencorev1beta1.ExpirableVersion, expectedVersion string, qualifyingVersionFound bool) {
				ok, newVersion, err := GetVersionForForcefulUpdateToNextHigherMinor(cloudProfileVersions, currentVersion)
				Expect(err).ToNot(HaveOccurred())
				Expect(ok).To(Equal(qualifyingVersionFound))
				Expect(newVersion).To(Equal(expectedVersion))
			},
			Entry("Should find qualifying version - but do not consider preview or unavailable versions of the next minor version.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{
						Version:   "1.13.10",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1.13.9",
						Classification: &previewClassification,
					},
					{
						Version:        "1.13.4",
						Classification: &previewClassification,
					},
					// latest qualifying version for minor version update for version 1.11.3
					{Version: "1.13.3"},
					{Version: "1.13.2"},
					{Version: "1.11.3"},
				},
				"1.13.3",
				true,
			),
			Entry("Should find qualifying version - latest non-expired version of the next minor version.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{
						Version:        "1.12.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.12.4",
						ExpirationDate: &expirationDateInThePast,
					},
					// latest qualifying version for updating version 1.11.3
					{Version: "1.12.3"},
					{Version: "1.12.2"},
					{Version: "1.11.3"},
					{Version: "1.10.1"},
					{Version: "1.9.0"},
				},
				"1.12.3",
				true,
			),
			Entry("Should find qualifying version if the latest version in next minor is expired - pick latest non-expired version of that minor.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					// latest qualifying version for updating version 1.11.3
					{
						Version:        "1.13.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version: "1.13.4",
					},
					{Version: "1.11.3"},
				},
				"1.13.4",
				true,
			),
			// check that multiple consecutive minor versions are possible
			Entry("Should find qualifying version if there are only expired versions available in the next minor version - pick latest expired version of that minor.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					// latest qualifying version for updating version 1.11.3
					{
						Version:        "1.13.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.13.4",
						ExpirationDate: &expirationDateInThePast,
					},
					{Version: "1.11.3"},
				},
				"1.13.9",
				true,
			),
			Entry("Should find qualifying version - there is a next higher minor version available.",
				"1.10.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{
						Version:        "1.12.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.12.4",
						ExpirationDate: &expirationDateInThePast,
					},
					{Version: "1.12.3"},
					{Version: "1.12.2"},
					{Version: "1.10.3"},
				},
				"1.12.3",
				true,
			),
			Entry("Should pick latest expired version of the next minor version and skip unavailable versions.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{
						Version:   "1.13.10",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1.13.9",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1.13.4",
						ExpirationDate: &expirationDateInThePast,
					},
					{Version: "1.11.3"},
				},
				"1.13.9",
				true,
			),
			Entry("Should find qualifying version - but skip over next higher minor as it does not contain qualifying versions.",
				"1.10.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{
						Version:        "1.12.9",
						Classification: &classificationPreview,
					},
					{
						Version:        "1.12.4",
						Classification: &classificationPreview,
					},
					{Version: "1.10.3"},
				},
				"1.15.1",
				true,
			),
			Entry("Should find qualifying version - skip over next higher minor as it only contains unavailable versions.",
				"1.10.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{
						Version:   "1.12.9",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:   "1.12.4",
						Lifecycle: unavailableLifecycle,
					},
					{Version: "1.10.3"},
				},
				"1.15.1",
				true,
			),
			Entry("Should not find qualifying version - higher minor versions are only unavailable.",
				"1.11.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.0.0"},
					{
						Version:   "1.15.1",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:   "1.13.0",
						Lifecycle: unavailableLifecycle,
					},
					{Version: "1.11.3"},
				},
				"",
				false,
			),
			Entry("Should not find qualifying version - already on latest minor version.",
				"1.17.1",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.0.0"},
					{Version: "1.17.1"},
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.2"},
				},
				"",
				false,
			),
			Entry("Should not find qualifying version - is already on latest version of latest minor version.",
				"1.15.1",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.2"},
				},
				"",
				false,
			),
		)

		DescribeTable("#GetVersionForForcefulUpdateToNextHigherMajor",
			func(currentVersion string, cloudProfileVersions []gardencorev1beta1.ExpirableVersion, expectedVersion string, qualifyingVersionFound bool) {
				ok, newVersion, err := GetVersionForForcefulUpdateToNextHigherMajor(cloudProfileVersions, currentVersion)
				Expect(err).ToNot(HaveOccurred())
				Expect(ok).To(Equal(qualifyingVersionFound))
				Expect(newVersion).To(Equal(expectedVersion))
			},
			Entry("Should find qualifying version - but do not consider preview or unavailable versions of the next major version.",
				"534.6.3",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1096.0.0"},
					// latest qualifying version for minor version update for version 1.11.3
					{Version: "1034.1.1"},
					{Version: "1034.0.0"},
					{
						Version:   "1034.2.0",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1034.0.9",
						Classification: &previewClassification,
					},
					{
						Version:        "1034.1.4",
						Classification: &previewClassification,
					},
					{Version: "534.6.3"},
					{Version: "534.5.0"},
					{Version: "1.11.3"},
				},
				"1034.1.1",
				true,
			),
			Entry("Should find qualifying version - latest non-expired version of the next major version.",
				"534.0.0",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1096.0.0"},
					{Version: "1034.5.1"},
					{Version: "1034.5.0"},
					{Version: "1034.2.0"},
					{
						Version:        "1034.1.0",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1034.0.0",
						ExpirationDate: &expirationDateInThePast,
					},
					{Version: "534.0.0"},
				},
				"1034.5.1",
				true,
			),
			Entry("Should find qualifying version if the latest version in next major is expired - pick latest non-expired version of that major.",
				"534.0.0",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1096.0.1"},
					{Version: "1096.0.0"},
					// latest qualifying version for updating version 1.11.3
					{
						Version:        "1034.1.1",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version: "1034.1.0",
					},
					{
						Version:        "1034.0.1",
						ExpirationDate: &expirationDateInThePast,
					},
					{Version: "534.0.0"},
				},
				"1034.1.0",
				true,
			),
			Entry("Should find qualifying version if there are only expired versions available in the next major version - pick latest expired version of that major.",
				"534.0.0",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1096.0.1"},
					{Version: "1096.0.0"},
					// latest qualifying version for updating version 1.11.3
					{
						Version:        "1034.1.1",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1034.1.0",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1034.0.1",
						ExpirationDate: &expirationDateInThePast,
					},
					{Version: "534.0.0"},
				},
				"1034.1.1",
				true,
			),
			Entry("Should pick latest expired version of the next major version and skip unavailable versions.",
				"534.0.0",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1096.0.1"},
					{Version: "1096.0.0"},
					{
						Version:   "1034.2.0",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1034.1.1",
						ExpirationDate: &expirationDateInThePast,
					},
					{
						Version:        "1034.1.0",
						ExpirationDate: &expirationDateInThePast,
					},
					{Version: "534.0.0"},
				},
				"1034.1.1",
				true,
			),
			Entry("Should find qualifying version - skip over next higher major as it contains no qualifying version.",
				"534.0.0",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1096.1.0"},
					{Version: "1096.0.0"},
					{
						Version:        "1034.1.0",
						Classification: &previewClassification,
					},
					{
						Version:        "1034.0.0",
						Classification: &previewClassification,
					},
					{Version: "534.0.0"},
				},
				"1096.1.0",
				true,
			),
			Entry("Should find qualifying version - skip over next higher major as it only contains unavailable versions.",
				"534.0.0",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "1096.1.0"},
					{Version: "1096.0.0"},
					{
						Version:   "1034.1.0",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:   "1034.0.0",
						Lifecycle: unavailableLifecycle,
					},
					{Version: "534.0.0"},
				},
				"1096.1.0",
				true,
			),
			Entry("Should not find qualifying version - higher major versions are only unavailable.",
				"534.0.0",
				[]gardencorev1beta1.ExpirableVersion{
					{
						Version:   "1096.0.0",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:   "1034.0.0",
						Lifecycle: unavailableLifecycle,
					},
					{Version: "534.0.0"},
				},
				"",
				false,
			),
			Entry("Should not find qualifying version - already on latest overall version.",
				"2.1.0",
				[]gardencorev1beta1.ExpirableVersion{
					{Version: "2.1.0"},
					{Version: "2.0.0"},
					{Version: "1.17.1"},
					{Version: "1.15.1"},
					{Version: "1.15.0"},
					{Version: "1.14.4"},
					{Version: "1.12.2"},
				},
				"",
				false,
			),
		)

		DescribeTable("Test version filter predicates",
			func(predicate VersionPredicate, version *semver.Version, expirableVersion gardencorev1beta1.ExpirableVersion, expectFilterVersion, expectError bool) {
				shouldFilter, err := predicate(expirableVersion, version)
				if expectError {
					Expect(err).To(HaveOccurred())
					return
				}
				Expect(err).ToNot(HaveOccurred())
				Expect(shouldFilter).To(Equal(expectFilterVersion))
			},

			// #FilterDifferentMajorMinorVersionAndLowerPatchVersionsOfSameMinor
			Entry("Should filter version - has not the same major.minor.",
				FilterDifferentMajorMinorVersionAndLowerPatchVersionsOfSameMinor(*semver.MustParse("1.2.0")),
				semver.MustParse("1.1.1"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should filter version - version has same major.minor but is lower",
				FilterDifferentMajorMinorVersionAndLowerPatchVersionsOfSameMinor(*semver.MustParse("1.1.2")),
				semver.MustParse("1.1.1"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should not filter version - has the same major.minor.",
				FilterDifferentMajorMinorVersionAndLowerPatchVersionsOfSameMinor(*semver.MustParse("1.1.0")),
				semver.MustParse("1.1.1"),
				gardencorev1beta1.ExpirableVersion{},
				false,
				false,
			),

			// #FilterNonConsecutiveMinorVersion
			Entry("Should filter version - has not the consecutive minor version.",
				FilterNonConsecutiveMinorVersion(*semver.MustParse("1.3.0")),
				semver.MustParse("1.1.1"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should filter version - has the same minor version.",
				FilterNonConsecutiveMinorVersion(*semver.MustParse("1.1.0")),
				semver.MustParse("1.1.1"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should not filter version - has consecutive minor.",
				FilterNonConsecutiveMinorVersion(*semver.MustParse("1.1.0")),
				semver.MustParse("1.2.0"),
				gardencorev1beta1.ExpirableVersion{},
				false,
				false,
			),

			// #FilterSameVersion
			Entry("Should filter version.",
				FilterSameVersion(*semver.MustParse("1.1.1")),
				semver.MustParse("1.1.1"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should not filter version.",
				FilterSameVersion(*semver.MustParse("1.1.1")),
				semver.MustParse("1.1.2"),
				gardencorev1beta1.ExpirableVersion{},
				false,
				false,
			),

			// #FilterExpiredVersion
			Entry("Should filter expired version.",
				FilterExpiredVersion(),
				nil,
				gardencorev1beta1.ExpirableVersion{
					ExpirationDate: &expirationDateInThePast,
				},
				true,
				false,
			),
			Entry("Should not filter version - expiration date is not expired",
				FilterExpiredVersion(),
				nil,
				gardencorev1beta1.ExpirableVersion{
					ExpirationDate: &metav1.Time{Time: time.Now().Add(time.Hour)},
				},
				false,
				false,
			),
			Entry("Should not filter version - version is unavailable",
				FilterExpiredVersion(),
				nil,
				gardencorev1beta1.ExpirableVersion{
					Lifecycle: unavailableLifecycle,
				},
				false,
				false,
			),
			Entry("Should not filter version.",
				FilterExpiredVersion(),
				nil,
				gardencorev1beta1.ExpirableVersion{},
				false,
				false,
			),
			// #FilterDeprecatedVersion
			Entry("Should filter version - version is deprecated",
				FilterDeprecatedVersion(),
				nil,
				gardencorev1beta1.ExpirableVersion{Classification: &deprecatedClassification},
				true,
				false,
			),
			Entry("Should not filter version - version has preview classification",
				FilterDeprecatedVersion(),
				nil,
				gardencorev1beta1.ExpirableVersion{Classification: &previewClassification},
				false,
				false,
			),
			Entry("Should not filter version - version has supported classification",
				FilterDeprecatedVersion(),
				nil,
				gardencorev1beta1.ExpirableVersion{Classification: &supportedClassification},
				false,
				false,
			),
			Entry("Should not filter version - version is unavailable",
				FilterDeprecatedVersion(),
				nil,
				gardencorev1beta1.ExpirableVersion{Lifecycle: unavailableLifecycle},
				false,
				false,
			),
			Entry("Should not filter version - version has no classification",
				FilterDeprecatedVersion(),
				nil,
				gardencorev1beta1.ExpirableVersion{},
				false,
				false,
			),
			// #FilterLowerVersion
			Entry("Should filter version - version is lower",
				FilterLowerVersion(*semver.MustParse("1.1.1")),
				semver.MustParse("1.1.0"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should not filter version - version is higher / equal",
				FilterLowerVersion(*semver.MustParse("1.1.1")),
				semver.MustParse("1.1.2"),
				gardencorev1beta1.ExpirableVersion{},
				false,
				false,
			),
			// #FilterEqualAndSmallerMinorVersion
			Entry("Should filter version - version has the same minor version",
				FilterEqualAndSmallerMinorVersion(*semver.MustParse("1.1.5")),
				semver.MustParse("1.1.6"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should filter version - version has smaller minor version",
				FilterEqualAndSmallerMinorVersion(*semver.MustParse("1.1.5")),
				semver.MustParse("1.0.0"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should not filter version - version has higher minor version",
				FilterEqualAndSmallerMinorVersion(*semver.MustParse("1.1.5")),
				semver.MustParse("1.2.0"),
				gardencorev1beta1.ExpirableVersion{},
				false,
				false,
			),
			// #FilterEqualAndSmallerMajorVersion
			Entry("Should filter version - version has the same major version",
				FilterEqualAndSmallerMajorVersion(*semver.MustParse("2.1.5")),
				semver.MustParse("2.3.6"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should filter version - version has smaller major version",
				FilterEqualAndSmallerMajorVersion(*semver.MustParse("2.1.5")),
				semver.MustParse("1.0.0"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should not filter version - version has higher major version",
				FilterEqualAndSmallerMajorVersion(*semver.MustParse("1.1.5")),
				semver.MustParse("2.2.0"),
				gardencorev1beta1.ExpirableVersion{},
				false,
				false,
			),
			// #FilterDifferentMajorVersion
			Entry("Should filter version - version has the higher major version",
				FilterDifferentMajorVersion(*semver.MustParse("1.1.5")),
				semver.MustParse("2.3.6"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should filter version - version has smaller major version",
				FilterDifferentMajorVersion(*semver.MustParse("2.1.5")),
				semver.MustParse("1.0.0"),
				gardencorev1beta1.ExpirableVersion{},
				true,
				false,
			),
			Entry("Should not filter version - version has the same major version",
				FilterDifferentMajorVersion(*semver.MustParse("2.1.5")),
				semver.MustParse("2.2.0"),
				gardencorev1beta1.ExpirableVersion{},
				false,
				false,
			),
		)

		DescribeTable("#GetArchitecturesFromImageVersion",
			func(architecturesFromFlavors, valuesInArchitecturesField, expectedResult []string) {
				imageVersion := gardencorev1beta1.MachineImageVersion{
					Architectures: valuesInArchitecturesField,
				}

				for _, architecture := range architecturesFromFlavors {
					imageVersion.CapabilityFlavors = append(imageVersion.CapabilityFlavors, gardencorev1beta1.MachineImageFlavor{
						Capabilities: gardencorev1beta1.Capabilities{"architecture": gardencorev1beta1.CapabilityValues{architecture}},
					})
				}

				Expect(GetArchitecturesFromImageVersion(imageVersion, []gardencorev1beta1.CapabilityDefinition{})).To(ConsistOf(expectedResult))
			},
			Entry("Should return nil", nil, nil, nil),
			Entry("Should return architecture in set", []string{"amd64", "arm64"}, []string{"ia-64"}, []string{"amd64", "arm64"}),
			Entry("Should fall back to architectures field", nil, []string{"amd64", "arm64"}, []string{"amd64", "arm64"}),
		)

		DescribeTable("#ArchitectureSupportedByImageVersion",
			func(supportedArchitectures []string, requestedArchitecture string, expectedResult bool) {
				imageVersion := gardencorev1beta1.MachineImageVersion{
					Architectures: supportedArchitectures,
				}

				for _, architecture := range supportedArchitectures {
					imageVersion.CapabilityFlavors = append(imageVersion.CapabilityFlavors, gardencorev1beta1.MachineImageFlavor{
						Capabilities: gardencorev1beta1.Capabilities{"architecture": gardencorev1beta1.CapabilityValues{architecture}},
					})
				}

				Expect(ArchitectureSupportedByImageVersion(imageVersion, requestedArchitecture, []gardencorev1beta1.CapabilityDefinition{})).To(Equal(expectedResult))
			},
			Entry("Should be false for void architectures", nil, "arm64", false),
			Entry("Should be false for unsupported architecture", []string{"amd64", "arm64"}, "ia-64", false),
			Entry("Should be true for supported architecture", []string{"amd64", "arm64"}, "arm64", true),
		)

		Describe("#GetImageFlavorsWithAppliedDefaults", func() {
			It("should apply defaults when capabilityFlavors are empty", func() {
				var imageFlavors []gardencorev1beta1.MachineImageFlavor
				capabilityDefinitions := []gardencorev1beta1.CapabilityDefinition{
					{Name: "capability1", Values: []string{"value1", "value2"}},
					{Name: "architecture", Values: []string{"amd64"}},
				}

				result := GetImageFlavorsWithAppliedDefaults(imageFlavors, capabilityDefinitions)

				Expect(result).To(HaveLen(1))
				Expect(result[0].Capabilities).To(Equal(gardencorev1beta1.Capabilities{
					"capability1":  []string{"value1", "value2"},
					"architecture": []string{"amd64"},
				}))
			})

			It("should retain existing values and apply defaults for missing capabilities in sets", func() {
				imageFlavors := []gardencorev1beta1.MachineImageFlavor{
					{Capabilities: gardencorev1beta1.Capabilities{"capability1": []string{"value1"}}},
					{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{"arm64"}}},
				}
				capabilityDefinitions := []gardencorev1beta1.CapabilityDefinition{
					{Name: "capability1", Values: []string{"value1", "value2"}},
					{Name: "architecture", Values: []string{"amd64", "arm64"}},
				}

				result := GetImageFlavorsWithAppliedDefaults(imageFlavors, capabilityDefinitions)

				Expect(result).To(HaveLen(2))
				Expect(result[0].Capabilities).To(Equal(gardencorev1beta1.Capabilities{
					"capability1":  []string{"value1"},
					"architecture": []string{"amd64", "arm64"},
				}))
				Expect(result[1].Capabilities).To(Equal(gardencorev1beta1.Capabilities{
					"capability1":  []string{"value1", "value2"},
					"architecture": []string{"arm64"},
				}))
			})
		})

		Describe("#GetCapabilitiesIntersection", func() {
			It("should return the intersection of multiple capabilities", func() {
				capabilities1 := gardencorev1beta1.Capabilities{
					"capability1": []string{"value1", "value2"},
					"capability2": []string{"value3"},
				}
				capabilities2 := gardencorev1beta1.Capabilities{
					"capability1": []string{"value2", "value3", "value4"},
					"capability2": []string{"value3", "value4"},
					"capability3": []string{"value4"},
				}
				capabilities3 := gardencorev1beta1.Capabilities{
					"capability1": []string{"value2", "value4"},
					"capability2": []string{"value3", "value4"},
					"capability3": []string{"value5"},
				}
				expectedIntersection := gardencorev1beta1.Capabilities{
					"capability1": []string{"value2"},
					"capability2": []string{"value3"},
				}

				result := GetCapabilitiesIntersection(capabilities1, capabilities2, capabilities3)
				Expect(result).To(Equal(expectedIntersection))
			})

			It("should return an empty intersection when no capabilities match", func() {
				capabilities1 := gardencorev1beta1.Capabilities{
					"capability1": []string{"value1"},
				}
				capabilities2 := gardencorev1beta1.Capabilities{
					"capability1": []string{"value2"},
				}
				expectedIntersection := gardencorev1beta1.Capabilities{
					"capability1": []string{},
				}

				result := GetCapabilitiesIntersection(capabilities1, capabilities2)
				Expect(result).To(Equal(expectedIntersection))
			})

			It("should return the capabilities of a single parameter provided", func() {
				capabilities := gardencorev1beta1.Capabilities{
					"capability1": []string{"value1"},
					"capability2": []string{"value1", "value2"},
				}

				result := GetCapabilitiesIntersection(capabilities)
				Expect(result).To(Equal(capabilities))
			})
		})

		Describe("#AreCapabilitiesSupportedByImageFlavors", func() {
			capabilityDefinitions := []gardencorev1beta1.CapabilityDefinition{
				{Name: "capability1", Values: []string{"value1", "value2"}},
				{Name: "capability2", Values: []string{"value3", "value4"}},
			}

			It("should return true when capabilities are supported by a image flavor", func() {
				capabilities := gardencorev1beta1.Capabilities{
					"capability1": []string{"value1"},
					"capability2": []string{"value3"},
				}
				imageFlavors := []gardencorev1beta1.MachineImageFlavor{
					{Capabilities: gardencorev1beta1.Capabilities{
						"capability1": []string{"value2"},
						"capability2": []string{"value3", "value4"},
					}},
					{Capabilities: gardencorev1beta1.Capabilities{
						"capability1": []string{"value1"},
					}},
				}

				result := AreCapabilitiesSupportedByImageFlavors(capabilities, imageFlavors, capabilityDefinitions)
				Expect(result).To(BeTrue())
			})

			It("should return false when capabilities are not supported by any image flavor", func() {
				capabilities := gardencorev1beta1.Capabilities{
					"capability1": []string{"value1"},
					"capability2": []string{"value5"},
				}
				imageFlavors := []gardencorev1beta1.MachineImageFlavor{
					{Capabilities: gardencorev1beta1.Capabilities{
						"capability2": []string{"value3", "value4"},
					}},
					{Capabilities: gardencorev1beta1.Capabilities{
						"capability1": []string{"value1", "value2"},
						"capability2": []string{"value3", "value6"},
					}},
				}
				result := AreCapabilitiesSupportedByImageFlavors(capabilities, imageFlavors, capabilityDefinitions)
				Expect(result).To(BeFalse())
			})

			It("should return true when image capabilityFlavors are not defined and defaults are used", func() {
				capabilities := gardencorev1beta1.Capabilities{
					"capability1": []string{"value1"},
				}
				var imageFlavors []gardencorev1beta1.MachineImageFlavor

				result := AreCapabilitiesSupportedByImageFlavors(capabilities, imageFlavors, capabilityDefinitions)
				Expect(result).To(BeTrue())
			})

			It("should return true when Capabilities are not defined and defaults are used", func() {
				capabilities := gardencorev1beta1.Capabilities{}
				imageFlavors := []gardencorev1beta1.MachineImageFlavor{
					{Capabilities: gardencorev1beta1.Capabilities{
						"capability1": []string{"value1"},
						"capability2": []string{"value3"},
					}},
				}
				result := AreCapabilitiesSupportedByImageFlavors(capabilities, imageFlavors, capabilityDefinitions)
				Expect(result).To(BeTrue())
			})
		})
		Describe("#AreCapabilitiesEqual", func() {
			It("should return true for equal capabilities", func() {
				a := gardencorev1beta1.Capabilities{
					"key1": {"value1"},
					"key2": {"valueA", "valueB"},
				}
				b := gardencorev1beta1.Capabilities{
					"key1": {"value1"},
					"key2": {"valueA", "valueB"},
				}

				result := AreCapabilitiesEqual(a, b)
				Expect(result).To(BeTrue())
			})

			It("should return false for capabilities with different keys", func() {
				a := gardencorev1beta1.Capabilities{"key1": {"value1"}}
				b := gardencorev1beta1.Capabilities{"key2": {"value1"}}

				result := AreCapabilitiesEqual(a, b)
				Expect(result).To(BeFalse())
			})

			It("should return false for capabilities with different values", func() {
				a := gardencorev1beta1.Capabilities{
					"key1": {"value1"},
					"key2": {"valueA", "valueB"},
				}
				b := gardencorev1beta1.Capabilities{
					"key1": {"value2"},
					"key2": {"valueA", "valueB"},
				}

				result := AreCapabilitiesEqual(a, b)
				Expect(result).To(BeFalse())
			})
		})
	})

	Describe("#ConvertV1beta1CapabilityDefinitions", func() {
		It("should convert core.CapabilityDefinition to v1beta1.CapabilityDefinition", func() {
			coreDefs := []core.CapabilityDefinition{{
				Name:   "arch",
				Values: []string{"amd64", "arm64"},
			}, {
				Name:   "cap1",
				Values: []string{"value1", "value2"},
			}}
			v1beta1Defs, err := ConvertV1beta1CapabilityDefinitions(coreDefs)
			Expect(err).ToNot(HaveOccurred())
			Expect(v1beta1Defs).To(HaveLen(2))
			Expect(v1beta1Defs[0].Name).To(Equal("arch"))
			Expect(v1beta1Defs[0].Values).To(ConsistOf("amd64", "arm64"))
			Expect(v1beta1Defs[1].Name).To(Equal("cap1"))
			Expect(v1beta1Defs[1].Values).To(ConsistOf("value1", "value2"))
		})

		It("should return an empty slice when input is empty", func() {
			v1beta1Defs, err := ConvertV1beta1CapabilityDefinitions([]core.CapabilityDefinition{})
			Expect(err).ToNot(HaveOccurred())
			Expect(v1beta1Defs).To(BeEmpty())
		})
	})
})
