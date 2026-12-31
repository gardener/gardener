// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package maintenance_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/rand"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Shoot Maintenance controller extension component tests", func() {
	const componentName = "traefik"

	var (
		cloudProfile     *gardencorev1beta1.CloudProfile
		extensionProfile *gardencorev1beta1.ExtensionProfile
		shoot            *gardencorev1beta1.Shoot

		supported = []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationSupported}}
		preview   = []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationPreview}}
	)

	componentVersion := func() string {
		return *shoot.Spec.Extensions[0].Components[0].Version
	}

	BeforeEach(func() {
		cloudProfile = &gardencorev1beta1.CloudProfile{
			ObjectMeta: metav1.ObjectMeta{GenerateName: testID + "-"},
			Spec: gardencorev1beta1.CloudProfileSpec{
				Kubernetes: gardencorev1beta1.KubernetesSettings{
					Versions: []gardencorev1beta1.ExpirableVersion{{Version: "1.34.0"}, {Version: "1.34.1"}},
				},
				MachineImages: []gardencorev1beta1.MachineImage{{
					Name: "foo-image",
					Versions: []gardencorev1beta1.MachineImageVersion{{
						ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"},
						CRI:              []gardencorev1beta1.CRI{{Name: gardencorev1beta1.CRINameContainerD}},
						Architectures:    []string{v1beta1constants.ArchitectureAMD64},
					}},
				}},
				MachineTypes: []gardencorev1beta1.MachineType{{Name: "large"}},
				Regions:      []gardencorev1beta1.Region{{Name: "foo-region"}},
				Type:         "foo-type",
			},
		}

		By("Create CloudProfile")
		Expect(testClient.Create(ctx, cloudProfile)).To(Succeed())
		DeferCleanup(func() {
			By("Delete CloudProfile")
			Expect(client.IgnoreNotFound(testClient.Delete(ctx, cloudProfile))).To(Succeed())
		})

		extensionProfile = &gardencorev1beta1.ExtensionProfile{
			ObjectMeta: metav1.ObjectMeta{Name: "ext-" + rand.String(8)},
			Spec: gardencorev1beta1.ExtensionProfileSpec{
				UpdateStrategy: gardencorev1beta1.ExtensionUpdateStrategy{
					Default:   new(gardencorev1beta1.UpdateStrategyPatch),
					Supported: []gardencorev1beta1.UpdateStrategy{gardencorev1beta1.UpdateStrategyPatch, gardencorev1beta1.UpdateStrategyMinor},
				},
				Components: []gardencorev1beta1.ExtensionProfileComponent{{
					Name: componentName,
					Versions: []gardencorev1beta1.ExtensionVersion{
						{Version: "3.1.0", Lifecycle: supported},
						{Version: "3.1.1", Lifecycle: supported},
						{Version: "3.1.2", Lifecycle: preview},
						{Version: "3.2.0", Lifecycle: supported},
					},
				}},
			},
		}

		shoot = &gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{GenerateName: "test-", Namespace: testNamespace.Name},
			Spec: gardencorev1beta1.ShootSpec{
				CredentialsBindingName: new("my-provider-account"),
				CloudProfile:           &gardencorev1beta1.CloudProfileReference{Name: cloudProfile.Name},
				Region:                 "foo-region",
				Provider: gardencorev1beta1.Provider{
					Type: "foo-provider",
					Workers: []gardencorev1beta1.Worker{{
						Name:    "cpu-worker",
						Minimum: 1,
						Maximum: 1,
						Machine: gardencorev1beta1.Machine{
							Image:        &gardencorev1beta1.ShootMachineImage{Name: "foo-image", Version: new("1.0.0")},
							Type:         "large",
							Architecture: new(v1beta1constants.ArchitectureAMD64),
						},
					}},
				},
				Kubernetes: gardencorev1beta1.Kubernetes{Version: "1.34.0"},
				Networking: &gardencorev1beta1.Networking{Type: new("foo-networking")},
				Maintenance: &gardencorev1beta1.Maintenance{
					AutoUpdate: &gardencorev1beta1.MaintenanceAutoUpdate{
						KubernetesVersion:   false,
						MachineImageVersion: new(false),
					},
				},
				Extensions: []gardencorev1beta1.Extension{{
					Type:       extensionProfile.Name,
					Components: []gardencorev1beta1.ShootExtensionComponent{{Name: componentName, Version: new("3.1.0")}},
				}},
			},
		}
	})

	JustBeforeEach(func() {
		By("Create ExtensionProfile")
		Expect(testClient.Create(ctx, extensionProfile)).To(Succeed())
		DeferCleanup(func() {
			By("Delete ExtensionProfile")
			// The ExtensionProfile admission plugin checks for shoots pinning a version via an informer cache, which
			// might not have observed the shoot deletion yet, hence retry.
			Eventually(func() error {
				return client.IgnoreNotFound(testClient.Delete(ctx, extensionProfile))
			}).Should(Succeed())
		})

		By("Create Shoot")
		// The ExtensionProfile admission plugin looks up the ExtensionProfile via an informer cache, which might not have
		// observed the ExtensionProfile creation yet, hence retry.
		Eventually(func() error {
			return testClient.Create(ctx, shoot)
		}).Should(Succeed())
		log.Info("Created shoot for test", "shoot", client.ObjectKeyFromObject(shoot))

		DeferCleanup(func() {
			By("Delete Shoot")
			Expect(client.IgnoreNotFound(testClient.Delete(ctx, shoot))).To(Succeed())
			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)
			}).Should(BeNotFoundError())
		})
	})

	triggerMaintenance := func() {
		By("Trigger maintenance")
		Expect(kubernetesutils.SetAnnotationAndUpdate(ctx, testClient, shoot, v1beta1constants.GardenerOperation, v1beta1constants.ShootOperationMaintain)).To(Succeed())
		waitForShootToBeMaintained(shoot)
	}

	It("should update the component to the latest supported patch version", func() {
		triggerMaintenance()

		Expect(componentVersion()).To(Equal("3.1.1"))
		expectLastMaintenance(shoot, gardencorev1beta1.LastOperationStateSucceeded, `Updated version from "3.1.0" to "3.1.1"`)
	})

	Context("strategy minor", func() {
		BeforeEach(func() {
			shoot.Spec.Extensions[0].Components[0].Version = new("3.1.1")
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true, UpdateStrategy: new(gardencorev1beta1.UpdateStrategyMinor)}
		})

		It("should update the component to the latest minor version", func() {
			triggerMaintenance()

			Expect(componentVersion()).To(Equal("3.2.0"))
		})
	})

	Context("compatibility", func() {
		BeforeEach(func() {
			extensionProfile.Spec.Components[0].Versions[1].Compatibility = &gardencorev1beta1.ExtensionCompatibility{
				Validations: []gardencorev1beta1.ExtensionCompatibilityValidation{{Rule: "shoot.spec.kubernetes.version == '1.34.1'"}},
			}
		})

		It("should not update to a version incompatible with the shoot", func() {
			triggerMaintenance()

			Expect(componentVersion()).To(Equal("3.1.0"))
			expectLastMaintenance(shoot, gardencorev1beta1.LastOperationStateSucceeded, "")
		})

		Context("Kubernetes auto-update", func() {
			BeforeEach(func() {
				shoot.Spec.Maintenance.AutoUpdate.KubernetesVersion = true
			})

			It("should update to a version compatible with the maintained Kubernetes version", func() {
				triggerMaintenance()

				Expect(shoot.Spec.Kubernetes.Version).To(Equal("1.34.1"))
				Expect(componentVersion()).To(Equal("3.1.1"))
			})
		})
	})

	Context("expired version", func() {
		expireVersion := func(index int) {
			By("Expire version in ExtensionProfile")
			patch := client.MergeFrom(extensionProfile.DeepCopy())
			extensionProfile.Spec.Components[0].Versions[index].Lifecycle = append(extensionProfile.Spec.Components[0].Versions[index].Lifecycle, gardencorev1beta1.LifecycleStage{
				Classification: gardencorev1beta1.ClassificationExpired,
				StartTime:      &metav1.Time{Time: time.Now().Add(-time.Minute)},
			})
			Expect(testClient.Patch(ctx, extensionProfile, patch)).To(Succeed())

			By("Wait for manager cache to observe the expired version")
			Eventually(func(g Gomega) []gardencorev1beta1.LifecycleStage {
				cached := &gardencorev1beta1.ExtensionProfile{}
				g.Expect(mgrClient.Get(ctx, client.ObjectKeyFromObject(extensionProfile), cached)).To(Succeed())
				return cached.Spec.Components[0].Versions[index].Lifecycle
			}).Should(HaveLen(2))
		}

		BeforeEach(func() {
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: false}
		})

		It("should force-update the component even if auto-update is disabled", func() {
			expireVersion(0)
			triggerMaintenance()

			Expect(componentVersion()).To(Equal("3.1.1"))
			expectLastMaintenance(shoot, gardencorev1beta1.LastOperationStateSucceeded, "Extension component version expired - force update required")

			By("Ensure event was recorded")
			Eventually(func(g Gomega) []string {
				eventList := &eventsv1.EventList{}
				g.Expect(testClient.List(ctx, eventList, client.InNamespace(shoot.Namespace))).To(Succeed())

				var notes []string
				for _, event := range eventList.Items {
					if event.Regarding.Name == shoot.Name && event.Reason == gardencorev1beta1.ShootEventExtensionComponentVersionMaintenance {
						notes = append(notes, event.Note)
					}
				}
				return notes
			}).Should(ContainElement(ContainSubstring(`Updated version from "3.1.0" to "3.1.1"`)))
		})

		Context("without a compatible target version", func() {
			BeforeEach(func() {
				shoot.Spec.Extensions[0].Components[0].Version = new("3.2.0")
			})

			It("should keep the version and mark the maintenance as failed", func() {
				expireVersion(3)
				triggerMaintenance()

				Expect(componentVersion()).To(Equal("3.2.0"))
				expectLastMaintenance(shoot, gardencorev1beta1.LastOperationStateFailed, "version maintenance failed")
				Expect(shoot.Status.LastMaintenance.FailureReason).To(PointTo(ContainSubstring(`cannot perform forceful update of version "3.2.0"`)))
			})
		})
	})

	Context("auto-update disabled", func() {
		BeforeEach(func() {
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: false}
		})

		It("should not update the component", func() {
			triggerMaintenance()

			Expect(componentVersion()).To(Equal("3.1.0"))
		})
	})
})

func expectLastMaintenance(shoot *gardencorev1beta1.Shoot, state gardencorev1beta1.LastOperationState, description string) {
	EventuallyWithOffset(1, func(g Gomega) {
		g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
		g.Expect(shoot.Status.LastMaintenance).NotTo(BeNil())
		g.Expect(shoot.Status.LastMaintenance.State).To(Equal(state))
		g.Expect(shoot.Status.LastMaintenance.Description).To(ContainSubstring(description))
	}).Should(Succeed())
}
