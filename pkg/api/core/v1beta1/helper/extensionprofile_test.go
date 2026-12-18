// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package helper_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	. "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
)

var _ = Describe("ExtensionProfile Helper", func() {
	var now = time.Now()

	Describe("#ExtensionVersionToExpirableVersion", func() {
		It("should convert the version and lifecycle", func() {
			lifecycle := []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationSupported}}

			Expect(ExtensionVersionToExpirableVersion(gardencorev1beta1.ExtensionVersion{Version: "1.2.3", Lifecycle: lifecycle})).To(Equal(gardencorev1beta1.ExpirableVersion{
				Version:   "1.2.3",
				Lifecycle: lifecycle,
			}))
		})
	})

	Describe("#FindExtensionProfileComponent", func() {
		spec := &gardencorev1beta1.ExtensionProfileSpec{
			Components: []gardencorev1beta1.ExtensionProfileComponent{{Name: "foo"}, {Name: "bar"}},
		}

		It("should find the component", func() {
			Expect(FindExtensionProfileComponent(spec, "bar")).To(BeIdenticalTo(&spec.Components[1]))
		})

		It("should return nil if the component does not exist", func() {
			Expect(FindExtensionProfileComponent(spec, "baz")).To(BeNil())
		})
	})

	Describe("#DurationUntilNextExtensionVersionTransition", func() {
		stage := func(classification gardencorev1beta1.VersionClassification, offset time.Duration) gardencorev1beta1.LifecycleStage {
			return gardencorev1beta1.LifecycleStage{Classification: classification, StartTime: new(metav1.NewTime(now.Add(offset)))}
		}

		It("should return 0 without upcoming transition", func() {
			spec := &gardencorev1beta1.ExtensionProfileSpec{
				Components: []gardencorev1beta1.ExtensionProfileComponent{{
					Name: "foo",
					Versions: []gardencorev1beta1.ExtensionVersion{{
						Version:   "1.0.0",
						Lifecycle: []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationSupported}, stage(gardencorev1beta1.ClassificationDeprecated, -time.Hour)},
					}},
				}},
			}

			Expect(DurationUntilNextExtensionVersionTransition(spec, now)).To(BeZero())
		})

		It("should return the duration until the earliest upcoming transition across all components", func() {
			spec := &gardencorev1beta1.ExtensionProfileSpec{
				Components: []gardencorev1beta1.ExtensionProfileComponent{
					{
						Name: "foo",
						Versions: []gardencorev1beta1.ExtensionVersion{{
							Version:   "1.0.0",
							Lifecycle: []gardencorev1beta1.LifecycleStage{stage(gardencorev1beta1.ClassificationSupported, -time.Hour), stage(gardencorev1beta1.ClassificationDeprecated, 3*time.Hour)},
						}},
					},
					{
						Name: "bar",
						Versions: []gardencorev1beta1.ExtensionVersion{{
							Version:   "2.0.0",
							Lifecycle: []gardencorev1beta1.LifecycleStage{stage(gardencorev1beta1.ClassificationSupported, 2*time.Hour)},
						}},
					},
				},
			}

			Expect(DurationUntilNextExtensionVersionTransition(spec, now)).To(BeNumerically("~", 2*time.Hour, 100*time.Millisecond))
		})
	})
})
