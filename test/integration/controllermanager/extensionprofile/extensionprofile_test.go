// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package extensionprofile_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/rand"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("ExtensionProfile controller tests", func() {
	var extensionProfile *gardencorev1beta1.ExtensionProfile

	BeforeEach(func() {
		extensionProfile = &gardencorev1beta1.ExtensionProfile{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "ext-" + rand.String(8),
				Labels: map[string]string{testID: testRunID},
			},
			Spec: gardencorev1beta1.ExtensionProfileSpec{
				UpdateStrategy: gardencorev1beta1.ExtensionUpdateStrategy{
					Default:   new(gardencorev1beta1.UpdateStrategyPatch),
					Supported: []gardencorev1beta1.UpdateStrategy{gardencorev1beta1.UpdateStrategyPatch},
				},
				Components: []gardencorev1beta1.ExtensionProfileComponent{{
					Name: "traefik",
					Versions: []gardencorev1beta1.ExtensionVersion{
						{
							Version:   "3.1.0",
							Lifecycle: []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationSupported}},
						},
						{
							Version: "3.2.0",
							Lifecycle: []gardencorev1beta1.LifecycleStage{
								{Classification: gardencorev1beta1.ClassificationPreview},
								{Classification: gardencorev1beta1.ClassificationSupported, StartTime: &metav1.Time{Time: time.Now().Add(24 * time.Hour)}},
							},
						},
					},
				}},
			},
		}

		By("Create ExtensionProfile")
		Expect(testClient.Create(ctx, extensionProfile)).To(Succeed())
		log.Info("Created ExtensionProfile for test", "extensionProfile", client.ObjectKeyFromObject(extensionProfile))

		DeferCleanup(func() {
			By("Delete ExtensionProfile")
			Expect(testClient.Delete(ctx, extensionProfile)).To(Or(Succeed(), BeNotFoundError()))
		})
	})

	It("should compute the status classifications and update them on spec changes", func() {
		By("Ensure status got computed")
		Eventually(func(g Gomega) []gardencorev1beta1.ExtensionProfileComponentStatus {
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(extensionProfile), extensionProfile)).To(Succeed())
			return extensionProfile.Status.Components
		}).Should(Equal([]gardencorev1beta1.ExtensionProfileComponentStatus{{
			Name: "traefik",
			Versions: []gardencorev1beta1.ExpirableVersionStatus{
				{Version: "3.1.0", Classification: gardencorev1beta1.ClassificationSupported},
				{Version: "3.2.0", Classification: gardencorev1beta1.ClassificationPreview},
			},
		}}))

		By("Deprecate version")
		patch := client.MergeFrom(extensionProfile.DeepCopy())
		extensionProfile.Spec.Components[0].Versions[0].Lifecycle = append(extensionProfile.Spec.Components[0].Versions[0].Lifecycle, gardencorev1beta1.LifecycleStage{
			Classification: gardencorev1beta1.ClassificationDeprecated,
			StartTime:      &metav1.Time{Time: time.Now().Add(-time.Minute)},
		})
		Expect(testClient.Patch(ctx, extensionProfile, patch)).To(Succeed())

		By("Ensure status got updated")
		Eventually(func(g Gomega) []gardencorev1beta1.ExpirableVersionStatus {
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(extensionProfile), extensionProfile)).To(Succeed())
			return extensionProfile.Status.Components[0].Versions
		}).Should(ContainElement(gardencorev1beta1.ExpirableVersionStatus{Version: "3.1.0", Classification: gardencorev1beta1.ClassificationDeprecated}))
	})
})
