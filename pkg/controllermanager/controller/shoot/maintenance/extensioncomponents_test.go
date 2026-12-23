// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package maintenance

import (
	"context"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	celutils "github.com/gardener/gardener/pkg/utils/cel"
)

var _ = Describe("Extension component maintenance", func() {
	const (
		extensionType = "shoot-traefik"
		componentName = "traefik"
	)

	key := extensionComponentKey{extensionType: extensionType, componentName: componentName}

	var (
		ctx = context.Background()
		log = logr.Discard()

		fakeClient       client.Client
		r                *Reconciler
		extensionProfile *gardencorev1beta1.ExtensionProfile
		shoot            *gardencorev1beta1.Shoot

		supported  = []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationSupported}}
		preview    = []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationPreview}}
		deprecated = []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationDeprecated}}
		expired    = []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationExpired}}
	)

	unavailable := func() []gardencorev1beta1.LifecycleStage {
		return []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationSupported, StartTime: &metav1.Time{Time: time.Now().Add(time.Hour)}}}
	}

	componentVersion := func() string {
		return *shoot.Spec.Extensions[0].Components[0].Version
	}

	run := func() map[extensionComponentKey]updateResult {
		fakeClient = fakeclient.NewClientBuilder().WithScheme(newTestScheme()).WithObjects(extensionProfile).Build()
		r = &Reconciler{Client: fakeClient, CELCompiler: celutils.MustNewCompiler()}
		return r.maintainExtensionComponentVersions(ctx, log, shoot)
	}

	BeforeEach(func() {
		extensionProfile = &gardencorev1beta1.ExtensionProfile{
			ObjectMeta: metav1.ObjectMeta{Name: extensionType},
			Spec: gardencorev1beta1.ExtensionProfileSpec{
				UpdateStrategy: gardencorev1beta1.ExtensionUpdateStrategy{
					Default:   new(gardencorev1beta1.UpdateStrategyPatch),
					Supported: []gardencorev1beta1.UpdateStrategy{gardencorev1beta1.UpdateStrategyPatch, gardencorev1beta1.UpdateStrategyMinor, gardencorev1beta1.UpdateStrategyMajor},
				},
				Components: []gardencorev1beta1.ExtensionProfileComponent{{
					Name: componentName,
					Versions: []gardencorev1beta1.ExtensionVersion{
						{Version: "3.1.0", Lifecycle: supported},
						{Version: "3.1.1", Lifecycle: deprecated},
						{Version: "3.1.2", Lifecycle: supported},
						{Version: "3.1.3", Lifecycle: preview},
						{Version: "3.1.4", Lifecycle: unavailable()},
						{Version: "3.1.5", Lifecycle: expired},
						{Version: "3.2.0", Lifecycle: supported},
						{Version: "4.0.0", Lifecycle: supported},
					},
				}},
			},
		}

		shoot = &gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{Name: "shoot", Namespace: "garden-test"},
			Spec: gardencorev1beta1.ShootSpec{
				Kubernetes: gardencorev1beta1.Kubernetes{Version: "1.34.0"},
				Extensions: []gardencorev1beta1.Extension{{
					Type:       extensionType,
					Components: []gardencorev1beta1.ShootExtensionComponent{{Name: componentName, Version: new("3.1.0")}},
				}},
			},
		}
	})

	It("should do nothing if no component version is pinned", func() {
		shoot.Spec.Extensions[0].Components[0].Version = nil
		shoot.Spec.Extensions[0].Components[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true}

		Expect(run()).To(BeEmpty())
	})

	It("should fail if the ExtensionProfile does not exist", func() {
		extensionProfile.Name = "other"

		Expect(run()).To(Equal(map[extensionComponentKey]updateResult{key: {
			description: `ExtensionProfile "shoot-traefik" not found`,
			reason:      "Extension component version maintenance",
		}}))
		Expect(componentVersion()).To(Equal("3.1.0"))
	})

	It("should fail if the component is not offered by the ExtensionProfile", func() {
		extensionProfile.Spec.Components[0].Name = "other"

		results := run()
		Expect(results).To(HaveKeyWithValue(key, updateResult{
			description: `component "traefik" is not offered by ExtensionProfile "shoot-traefik"`,
			reason:      "Extension component version maintenance",
		}))
	})

	Describe("auto-update", func() {
		It("should update to the latest supported patch version by default", func() {
			Expect(run()).To(Equal(map[extensionComponentKey]updateResult{key: {
				description:  `Updated version from "3.1.0" to "3.1.2"`,
				reason:       "Automatic update of the extension component version is configured (update strategy: patch)",
				isSuccessful: true,
			}}))
			Expect(componentVersion()).To(Equal("3.1.2"))
		})

		It("should prefer the latest patch version with strategy minor", func() {
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true, UpdateStrategy: new(gardencorev1beta1.UpdateStrategyMinor)}

			Expect(run()[key].isSuccessful).To(BeTrue())
			Expect(componentVersion()).To(Equal("3.1.2"))
		})

		It("should update to the latest minor version with strategy minor if the current version is the latest patch version", func() {
			shoot.Spec.Extensions[0].Components[0].Version = new("3.1.2")
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true, UpdateStrategy: new(gardencorev1beta1.UpdateStrategyMinor)}

			Expect(run()[key].isSuccessful).To(BeTrue())
			Expect(componentVersion()).To(Equal("3.2.0"))
		})

		It("should update to the overall latest version with strategy major if the current version is the latest minor version", func() {
			shoot.Spec.Extensions[0].Components[0].Version = new("3.2.0")
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true, UpdateStrategy: new(gardencorev1beta1.UpdateStrategyMajor)}

			Expect(run()[key].isSuccessful).To(BeTrue())
			Expect(componentVersion()).To(Equal("4.0.0"))
		})

		It("should update to a deprecated version if no supported version is available", func() {
			extensionProfile.Spec.Components[0].Versions[2].Lifecycle = preview

			Expect(run()[key].isSuccessful).To(BeTrue())
			Expect(componentVersion()).To(Equal("3.1.1"))
		})

		It("should do nothing if the version is already the latest", func() {
			shoot.Spec.Extensions[0].Components[0].Version = new("3.1.2")

			Expect(run()).To(BeEmpty())
			Expect(componentVersion()).To(Equal("3.1.2"))
		})

		It("should do nothing if auto-update is disabled on the extension", func() {
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: false}

			Expect(run()).To(BeEmpty())
			Expect(componentVersion()).To(Equal("3.1.0"))
		})

		It("should do nothing if auto-update is disabled on the component", func() {
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true}
			shoot.Spec.Extensions[0].Components[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: false}

			Expect(run()).To(BeEmpty())
			Expect(componentVersion()).To(Equal("3.1.0"))
		})

		It("should fail if the update strategy is not supported", func() {
			extensionProfile.Spec.Components[0].UpdateStrategy = &gardencorev1beta1.ExtensionUpdateStrategy{Supported: []gardencorev1beta1.UpdateStrategy{gardencorev1beta1.UpdateStrategyPatch}}
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true, UpdateStrategy: new(gardencorev1beta1.UpdateStrategyMajor)}

			Expect(run()).To(Equal(map[extensionComponentKey]updateResult{key: {
				description: `update strategy "major" is not supported by ExtensionProfile "shoot-traefik"`,
				reason:      "Automatic update of the extension component version is configured (update strategy: major)",
			}}))
			Expect(componentVersion()).To(Equal("3.1.0"))
		})
	})

	Describe("force-update", func() {
		const forceReason = "Extension component version expired - force update required"

		BeforeEach(func() {
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: false}
		})

		It("should update an expired version to the latest patch version even if auto-update is disabled", func() {
			extensionProfile.Spec.Components[0].Versions[0].Lifecycle = expired

			Expect(run()).To(Equal(map[extensionComponentKey]updateResult{key: {
				description:  `Updated version from "3.1.0" to "3.1.2"`,
				reason:       forceReason,
				isSuccessful: true,
			}}))
			Expect(componentVersion()).To(Equal("3.1.2"))
		})

		It("should update an expired version to the next minor version if there is no higher patch version", func() {
			shoot.Spec.Extensions[0].Components[0].Version = new("3.1.2")
			extensionProfile.Spec.Components[0].Versions[2].Lifecycle = expired

			Expect(run()[key].isSuccessful).To(BeTrue())
			Expect(componentVersion()).To(Equal("3.2.0"))
		})

		It("should update an expired version to the next major version if there is no higher minor version", func() {
			shoot.Spec.Extensions[0].Components[0].Version = new("3.2.0")
			extensionProfile.Spec.Components[0].Versions[6].Lifecycle = expired

			Expect(run()).To(Equal(map[extensionComponentKey]updateResult{key: {
				description:  `Updated version from "3.2.0" to "4.0.0"`,
				reason:       forceReason,
				isSuccessful: true,
			}}))
			Expect(componentVersion()).To(Equal("4.0.0"))
		})

		It("should update an expired version according to the configured strategy if auto-update is enabled", func() {
			shoot.Spec.Extensions[0].Components[0].Version = new("3.1.2")
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true, UpdateStrategy: new(gardencorev1beta1.UpdateStrategyMajor)}
			extensionProfile.Spec.Components[0].Versions[2].Lifecycle = expired

			Expect(run()).To(Equal(map[extensionComponentKey]updateResult{key: {
				description:  `Updated version from "3.1.2" to "4.0.0"`,
				reason:       forceReason,
				isSuccessful: true,
			}}))
			Expect(componentVersion()).To(Equal("4.0.0"))
		})

		It("should force-update a version which does not exist in the ExtensionProfile", func() {
			shoot.Spec.Extensions[0].Components[0].Version = new("3.0.9")

			Expect(run()).To(Equal(map[extensionComponentKey]updateResult{key: {
				description:  `Updated version from "3.0.9" to "3.1.2"`,
				reason:       "Version does not exist in ExtensionProfile - force update required",
				isSuccessful: true,
			}}))
		})

		It("should force-update within the patch boundary if the strategy is not supported", func() {
			extensionProfile.Spec.UpdateStrategy.Supported = []gardencorev1beta1.UpdateStrategy{gardencorev1beta1.UpdateStrategyPatch}
			shoot.Spec.Extensions[0].AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true, UpdateStrategy: new(gardencorev1beta1.UpdateStrategyMajor)}
			extensionProfile.Spec.Components[0].Versions[0].Lifecycle = expired

			Expect(run()[key].isSuccessful).To(BeTrue())
			Expect(componentVersion()).To(Equal("3.1.2"))
		})

		It("should keep the version and fail if there is no compatible version to update to", func() {
			shoot.Spec.Extensions[0].Components[0].Version = new("3.1.2")
			extensionProfile.Spec.Components[0].Versions[2].Lifecycle = expired
			incompatible := &gardencorev1beta1.ExtensionCompatibility{
				Validations: []gardencorev1beta1.ExtensionCompatibilityValidation{{Rule: "false"}},
			}
			extensionProfile.Spec.Components[0].Versions[6].Compatibility = incompatible
			extensionProfile.Spec.Components[0].Versions[7].Compatibility = incompatible

			Expect(run()).To(Equal(map[extensionComponentKey]updateResult{key: {
				description: `failed to determine the target version: cannot perform forceful update of version "3.1.2", no supported and compatible higher version found in ExtensionProfile`,
				reason:      forceReason,
			}}))
			Expect(componentVersion()).To(Equal("3.1.2"))
		})
	})

	Describe("compatibility", func() {
		compatibility := func(rule string) *gardencorev1beta1.ExtensionCompatibility {
			return &gardencorev1beta1.ExtensionCompatibility{Validations: []gardencorev1beta1.ExtensionCompatibilityValidation{{Rule: rule}}}
		}

		It("should skip candidates whose compatibility rules do not hold", func() {
			extensionProfile.Spec.Components[0].Versions[2].Compatibility = compatibility("shoot.spec.kubernetes.version == '1.35.0'")

			Expect(run()[key].isSuccessful).To(BeTrue())
			Expect(componentVersion()).To(Equal("3.1.1"))
		})

		It("should update to candidates whose compatibility rules hold", func() {
			extensionProfile.Spec.Components[0].Versions[2].Compatibility = compatibility("shoot.spec.kubernetes.version == '1.34.0'")

			Expect(run()[key].isSuccessful).To(BeTrue())
			Expect(componentVersion()).To(Equal("3.1.2"))
		})

		It("should skip candidates whose compatibility rules cannot be evaluated", func() {
			extensionProfile.Spec.Components[0].Versions[1].Compatibility = compatibility("shoot.spec.doesNotExist == 'foo'")
			extensionProfile.Spec.Components[0].Versions[2].Compatibility = compatibility("shoot.spec.doesNotExist == 'foo'")

			Expect(run()).To(BeEmpty())
			Expect(componentVersion()).To(Equal("3.1.0"))
		})
	})

	Describe("#reconcile", func() {
		It("should update the component version against the maintained shoot and record it in the last maintenance", func() {
			cloudProfile := &gardencorev1beta1.CloudProfile{
				ObjectMeta: metav1.ObjectMeta{Name: "profile"},
				Spec: gardencorev1beta1.CloudProfileSpec{
					Kubernetes: gardencorev1beta1.KubernetesSettings{Versions: []gardencorev1beta1.ExpirableVersion{{Version: "1.34.0"}, {Version: "1.34.1"}}},
				},
			}
			shoot.Annotations = map[string]string{v1beta1constants.GardenerOperation: v1beta1constants.ShootOperationMaintain}
			shoot.Spec.CloudProfileName = new("profile")
			shoot.Spec.Maintenance = &gardencorev1beta1.Maintenance{AutoUpdate: &gardencorev1beta1.MaintenanceAutoUpdate{KubernetesVersion: true, MachineImageVersion: new(false)}}
			// The rule only holds for the Kubernetes version set by the same maintenance run.
			extensionProfile.Spec.Components[0].Versions[2].Compatibility = &gardencorev1beta1.ExtensionCompatibility{
				Validations: []gardencorev1beta1.ExtensionCompatibilityValidation{{Rule: "shoot.spec.kubernetes.version == '1.34.1'"}},
			}

			fakeClient = fakeclient.NewClientBuilder().
				WithScheme(newTestScheme()).
				WithObjects(cloudProfile, extensionProfile, shoot).
				WithStatusSubresource(&gardencorev1beta1.Shoot{}).
				Build()
			recorder := &events.FakeRecorder{Events: make(chan string, 10)}
			r = &Reconciler{Client: fakeClient, Clock: testclock.NewFakeClock(time.Now()), Recorder: recorder, CELCompiler: celutils.MustNewCompiler()}

			Expect(r.reconcile(ctx, log, shoot)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
			Expect(shoot.Spec.Kubernetes.Version).To(Equal("1.34.1"))
			Expect(componentVersion()).To(Equal("3.1.2"))
			Expect(shoot.Status.LastMaintenance.State).To(Equal(gardencorev1beta1.LastOperationStateSucceeded))
			Expect(shoot.Status.LastMaintenance.Description).To(ContainSubstring(`Extension "shoot-traefik" component "traefik": Updated version from "3.1.0" to "3.1.2". Reason: Automatic update of the extension component version is configured (update strategy: patch)`))

			close(recorder.Events)
			var recordedEvents []string
			for event := range recorder.Events {
				recordedEvents = append(recordedEvents, event)
			}
			Expect(recordedEvents).To(ContainElement(`Normal ExtensionComponentVersionMaintenance Extension "shoot-traefik" component "traefik": Updated version from "3.1.0" to "3.1.2". Reason: Automatic update of the extension component version is configured (update strategy: patch).`))
		})
	})

	Describe("#recordMaintenanceEventsForExtensionComponents", func() {
		It("should record events for successful and failed updates", func() {
			recorder := &events.FakeRecorder{Events: make(chan string, 2)}
			r = &Reconciler{Recorder: recorder}

			r.recordMaintenanceEventsForExtensionComponents(map[extensionComponentKey]updateResult{key: {description: "no suitable version found", reason: "Extension component version expired - force update required"}}, shoot)
			Expect(recorder.Events).To(Receive(Equal(`Warning ExtensionComponentVersionMaintenance Extension "shoot-traefik" component "traefik": version maintenance failed. Reason for update: Extension component version expired - force update required. Error: no suitable version found`)))

			r.recordMaintenanceEventsForExtensionComponents(map[extensionComponentKey]updateResult{key: {description: `Updated version from "3.1.0" to "3.1.1"`, reason: "Extension component version expired - force update required", isSuccessful: true}}, shoot)
			Expect(recorder.Events).To(Receive(Equal(`Normal ExtensionComponentVersionMaintenance Extension "shoot-traefik" component "traefik": Updated version from "3.1.0" to "3.1.1". Reason: Extension component version expired - force update required.`)))
		})
	})

	Describe("#effectiveExtensionAutoUpdate", func() {
		var (
			profileComponent *gardencorev1beta1.ExtensionProfileComponent
			extension        *gardencorev1beta1.Extension
			component        *gardencorev1beta1.ShootExtensionComponent
		)

		BeforeEach(func() {
			profileComponent = &extensionProfile.Spec.Components[0]
			extension = &shoot.Spec.Extensions[0]
			component = &extension.Components[0]
		})

		It("should fall back to patch and enabled", func() {
			extensionProfile.Spec.UpdateStrategy.Default = nil

			enabled, strategy := effectiveExtensionAutoUpdate(extensionProfile, profileComponent, extension, component)
			Expect(enabled).To(BeTrue())
			Expect(strategy).To(Equal(gardencorev1beta1.UpdateStrategyPatch))
		})

		It("should resolve the strategy in the expected order", func() {
			strategy := func() gardencorev1beta1.UpdateStrategy {
				_, s := effectiveExtensionAutoUpdate(extensionProfile, profileComponent, extension, component)
				return s
			}

			extensionProfile.Spec.UpdateStrategy.Default = new(gardencorev1beta1.UpdateStrategyMinor)
			Expect(strategy()).To(Equal(gardencorev1beta1.UpdateStrategyMinor))

			profileComponent.UpdateStrategy = &gardencorev1beta1.ExtensionUpdateStrategy{Default: new(gardencorev1beta1.UpdateStrategyMajor)}
			Expect(strategy()).To(Equal(gardencorev1beta1.UpdateStrategyMajor))

			extension.AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true, UpdateStrategy: new(gardencorev1beta1.UpdateStrategyPatch)}
			Expect(strategy()).To(Equal(gardencorev1beta1.UpdateStrategyPatch))

			component.AutoUpdate = &gardencorev1beta1.ExtensionAutoUpdate{Enabled: true, UpdateStrategy: new(gardencorev1beta1.UpdateStrategyMinor)}
			Expect(strategy()).To(Equal(gardencorev1beta1.UpdateStrategyMinor))

			component.UpdateStrategy = new(gardencorev1beta1.UpdateStrategyMajor)
			Expect(strategy()).To(Equal(gardencorev1beta1.UpdateStrategyMajor))
		})
	})
})

func newTestScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	Expect(gardencorev1beta1.AddToScheme(s)).To(Succeed())
	return s
}
