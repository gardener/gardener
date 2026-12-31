// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validator_test

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	"github.com/onsi/gomega/types"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/admission"

	gardencore "github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	gardencoreinformers "github.com/gardener/gardener/pkg/client/core/informers/externalversions"
	"github.com/gardener/gardener/pkg/features"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
	. "github.com/gardener/gardener/plugin/pkg/namespacedcloudprofile/validator"
)

var _ = Describe("Admission", func() {
	Describe("#Validate", func() {
		var (
			ctx                 context.Context
			admissionHandler    *ValidateNamespacedCloudProfile
			coreInformerFactory gardencoreinformers.SharedInformerFactory

			parentCloudProfile           *gardencorev1beta1.CloudProfile
			namespacedCloudProfileParent gardencore.CloudProfileReference
			namespacedCloudProfile       *gardencore.NamespacedCloudProfile

			machineType     gardencorev1beta1.MachineType
			machineTypeCore gardencore.MachineType

			expiredExpirationDate *metav1.Time
			validExpirationDate   *metav1.Time
		)

		BeforeEach(func() {
			ctx = context.Background()

			parentCloudProfile = &gardencorev1beta1.CloudProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name: "parent-profile",
				},
				Spec: gardencorev1beta1.CloudProfileSpec{
					Kubernetes: gardencorev1beta1.KubernetesSettings{Versions: []gardencorev1beta1.ExpirableVersion{
						{Version: "1.32.0", Classification: new(gardencorev1beta1.ClassificationPreview)},
						{Version: "1.31.0", Classification: new(gardencorev1beta1.ClassificationSupported)},
						{Version: "1.30.0"},
					}},
					MachineImages: []gardencorev1beta1.MachineImage{
						{
							Name: "test-image",
							Versions: []gardencorev1beta1.MachineImageVersion{{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"},
								CRI:              []gardencorev1beta1.CRI{{Name: "containerd"}},
							}},
						},
					},
				},
			}
			gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)

			namespacedCloudProfileParent = gardencore.CloudProfileReference{
				Kind: "CloudProfile",
				Name: parentCloudProfile.Name,
			}
			namespacedCloudProfile = &gardencore.NamespacedCloudProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name: "profile",
				},
				Spec: gardencore.NamespacedCloudProfileSpec{
					Parent: namespacedCloudProfileParent,
				},
			}

			machineType = gardencorev1beta1.MachineType{
				Name:         "my-machine",
				Architecture: new("arm64"),
			}
			machineTypeCore = gardencore.MachineType{
				Name:         "my-machine",
				Architecture: new("arm64"),
			}

			admissionHandler = New()
			admissionHandler.AssignReadyFunc(func() bool { return true })
			coreInformerFactory = gardencoreinformers.NewSharedInformerFactory(nil, 0)
			admissionHandler.SetCoreInformerFactory(coreInformerFactory)

			expiredExpirationDate = &metav1.Time{Time: time.Now().Add(-24 * time.Hour)}
			validExpirationDate = &metav1.Time{Time: time.Now().Add(24 * time.Hour)}
		})

		for _, machineImage := range []bool{false, true} {
			kind := "Kubernetes"
			if machineImage {
				kind = "machine image"
			}
			DescribeTable(kind+" expired lifecycle updates", func(oldExpiry, newExpiry string, oldVersionExists, allowed bool) {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				version := "1.30.0"
				if machineImage {
					version = "1.0.0"
				}
				withExpiry := func(expiry string) gardencore.ExpirableVersion {
					stage := gardencore.LifecycleStage{Classification: gardencore.ClassificationExpired}
					switch expiry {
					case "past":
						stage.StartTime = expiredExpirationDate.DeepCopy()
					case "earlier":
						stage.StartTime = new(metav1.NewTime(expiredExpirationDate.Add(-time.Hour)))
					case "absent":
						stage.Classification = gardencore.ClassificationSupported
					}
					return gardencore.ExpirableVersion{Version: version, Lifecycle: []gardencore.LifecycleStage{stage}}
				}
				oldVersion, newVersion := withExpiry(oldExpiry), withExpiry(newExpiry)
				oldProfile := namespacedCloudProfile.DeepCopy()
				updatedProfile := namespacedCloudProfile.DeepCopy()
				// Exercise validation even when the expiration is unchanged.
				updatedProfile.Labels = map[string]string{"test": "updated"}
				if machineImage {
					oldProfile.Spec.MachineImages = []gardencore.MachineImage{{Name: "test-image", Versions: []gardencore.MachineImageVersion{{ExpirableVersion: oldVersion}}}}
					updatedProfile.Spec.MachineImages = []gardencore.MachineImage{{Name: "test-image", Versions: []gardencore.MachineImageVersion{{ExpirableVersion: newVersion}}}}
					if oldVersionExists {
						oldProfile.Status.CloudProfileSpec.MachineImages = oldProfile.Spec.MachineImages
					}
				} else {
					oldProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{oldVersion}}
					updatedProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{newVersion}}
					if oldVersionExists {
						oldProfile.Status.CloudProfileSpec.Kubernetes = *oldProfile.Spec.Kubernetes
					}
				}
				attrs := admission.NewAttributesRecord(updatedProfile, oldProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", updatedProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				if allowed {
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				} else {
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("is in the past")))
				}
			},
				Entry("allows unchanged nil start times", "nil", "nil", true, true),
				Entry("allows equal past start times", "past", "past", true, true),
				Entry("rejects nil changed to a past start time", "nil", "past", true, false),
				Entry("rejects a past start time changed to nil", "past", "nil", true, false),
				Entry("rejects changed past start times", "past", "earlier", true, false),
				Entry("rejects a newly introduced expired stage", "absent", "nil", true, false),
				Entry("rejects an expired version missing from the previous status", "nil", "nil", false, false),
			)
		}

		for _, scenario := range []string{"override", "new version", "new image", "added to parent"} {
			DescribeTable("machine image lifecycle fields: "+scenario, func(operation admission.Operation, fields string) {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				image := gardencore.MachineImage{Name: "test-image", Versions: []gardencore.MachineImageVersion{{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.0"}}}}
				if scenario == "new version" {
					image.Versions[0].Version = "2.0.0"
				}
				if scenario == "new image" {
					image.Name = "new-image"
					image.UpdateStrategy = new(gardencore.UpdateStrategyPatch)
				}
				if scenario != "override" {
					image.Versions[0].CRI = []gardencore.CRI{{Name: "containerd"}}
					image.Versions[0].Architectures = []string{"amd64"}
				}
				oldProfile := namespacedCloudProfile.DeepCopy()
				if scenario == "added to parent" {
					operation = admission.Update
					oldProfile.Spec.MachineImages = []gardencore.MachineImage{*image.DeepCopy()}
				}
				if fields != "expirationDate" {
					image.Versions[0].Lifecycle = []gardencore.LifecycleStage{{Classification: gardencore.ClassificationSupported}}
				}
				if fields != "lifecycle" {
					image.Versions[0].ExpirationDate = validExpirationDate
				}
				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{image}
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", operation, nil, false, nil)
				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			},
				Entry("allows lifecycle alone", admission.Update, "lifecycle"),
				Entry("allows expirationDate alone", admission.Update, "expirationDate"),
			)
		}

		Describe("parent", func() {
			It("should not allow creating a NamespacedCloudProfile with an invalid parent reference", func() {
				namespacedCloudProfile.Spec.Parent = gardencore.CloudProfileReference{Kind: "CloudProfile", Name: "idontexist"}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("parent CloudProfile could not be found")))
			})

			It("should allow creating a NamespacedCloudProfile with a valid parent reference", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			Context("Capabilities in Parent CloudProfile", func() {

				BeforeEach(func() {
					parentCloudProfile.Spec.MachineCapabilities = []gardencorev1beta1.CapabilityDefinition{
						{Name: constants.ArchitectureName, Values: []string{"amd64", "arm64"}},
						{Name: "capability2", Values: []string{"value1", "value2"}},
					}
				})

				Describe("Adding machineImage Versions and machineTypes NOT defined in the parent CloudProfile", func() {
					When("Architecture capability has one supported value", func() {
						BeforeEach(func() {
							parentCloudProfile.Spec.MachineCapabilities = []gardencorev1beta1.CapabilityDefinition{
								{Name: constants.ArchitectureName, Values: []string{"amd64"}},
								{Name: "capability2", Values: []string{"value1", "value2"}},
							}
							namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
								{
									Name: "test-image",
									Versions: []gardencore.MachineImageVersion{{
										ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.1"},
										CRI:              []gardencore.CRI{{Name: "containerd"}},
									}}}}
						})

						It("should allow adding a machineImage without Capabilities as architecture defaults from capabilityDefinition", func() {
							Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
							attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})

						It("should allow machineTypes without Capabilities as architecture defaults to capabilityDefinition", func() {
							Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
							namespacedCloudProfile.Spec.MachineTypes = []gardencore.MachineType{{Name: "my-other-machine"}}

							attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})
					})

					When("Architecture capability has multiple supported values", func() {
						BeforeEach(func() {
							parentCloudProfile.Spec.MachineImages[0].Versions[0].CapabilityFlavors = []gardencorev1beta1.MachineImageFlavor{
								{Capabilities: gardencorev1beta1.Capabilities{constants.ArchitectureName: []string{"amd64"}}},
							}
							namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
								{
									Name: "test-image",
									Versions: []gardencore.MachineImageVersion{{
										ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.1"},
										CRI:              []gardencore.CRI{{Name: "containerd"}},
										CapabilityFlavors: []gardencore.MachineImageFlavor{{
											Capabilities: gardencore.Capabilities{constants.ArchitectureName: []string{"amd64"}},
										}},
									}}}}
						})

						It("should allow adding a machineImage with Capabilities", func() {
							Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
							namespacedCloudProfile.Spec.MachineImages[0].Versions[0].CapabilityFlavors = []gardencore.MachineImageFlavor{
								{Capabilities: gardencore.Capabilities{"architecture": []string{"arm64"}}},
							}
							attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})

						It("should reject a machineImage with Capabilities or CapabilityValues not in the parent CloudProfile", func() {
							Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
							namespacedCloudProfile.Spec.MachineImages[0].Versions[0].CapabilityFlavors = []gardencore.MachineImageFlavor{
								{Capabilities: gardencore.Capabilities{
									// Unsupported CapabilityValue
									"capability2": []string{"value3"},
									// Unsupported Capability
									"not-in-parent": []string{"value1", "value2"}}},
							}

							attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(And(
								ContainSubstring(`capability2[0]: Unsupported value: "value3": supported values: "value1", "value2"`),
								ContainSubstring(`Unsupported value: "not-in-parent": supported values:`),
							)))
						})

						It("should reject machineTypes if it conflicts with Capabilities.Architecture", func() {
							Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
							namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{}

							namespacedCloudProfile.Spec.MachineTypes = []gardencore.MachineType{{Name: "my-other-machine",
								Architecture: new("amd64"),
								Capabilities: gardencore.Capabilities{constants.ArchitectureName: []string{"arm64"}},
							}}

							attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(And(
								ContainSubstring("status.cloudProfileSpec.machineTypes[0].architecture"),
								ContainSubstring("machine type architecture (amd64) conflicts with the capability architecture (arm64)"),
							)))
						})

						It("should reject unsupported Capabilities or CapabilityValues in machineTypes", func() {
							Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
							namespacedCloudProfile.Spec.MachineTypes = []gardencore.MachineType{{Name: "my-other-machine",
								Capabilities: gardencore.Capabilities{
									constants.ArchitectureName: []string{"arm64"},
									// Unsupported CapabilityValue
									"capability2": []string{"value3"},
									// Unsupported Capability
									"not-in-parent": []string{"value1", "value2"}},
							}}

							attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(And(
								ContainSubstring(`capability2[0]: Unsupported value: "value3": supported values: "value1", "value2"`),
								ContainSubstring(`Unsupported value: "not-in-parent": supported values:`),
							)))
						})
					})
				})

				Describe("Adding machineImages defined in the parent CloudProfile", func() {
					BeforeEach(func() {
						parentCloudProfile.Spec.MachineImages[0].Versions[0].CapabilityFlavors = []gardencorev1beta1.MachineImageFlavor{{
							Capabilities: gardencorev1beta1.Capabilities{constants.ArchitectureName: []string{"amd64"}},
						}}
						namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{{
							Name: "test-image",
							Versions: []gardencore.MachineImageVersion{{
								ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.0", ExpirationDate: validExpirationDate},
							}},
						}}
					})

					It("should allow to add a machineImage without Capabilities", func() {
						Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
						attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should NOT allow to add a machineImage with Capabilities", func() {
						Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

						namespacedCloudProfile.Spec.MachineImages[0].Versions[0].CapabilityFlavors = []gardencore.MachineImageFlavor{
							{Capabilities: gardencore.Capabilities{"architecture": []string{"arm64"}}},
						}

						attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)
						err := admissionHandler.Validate(ctx, attrs, nil)
						Expect(err).To(BeInvalidError())
						Expect(err.(*apierrors.StatusError).ErrStatus.Details.Causes).To(ConsistOf(MatchFields(IgnoreExtras, Fields{
							"Type":    Equal(metav1.CauseType(field.ErrorTypeForbidden)),
							"Field":   Equal("spec.machineImages[0].versions[0].capabilityFlavors"),
							"Message": ContainSubstring("must not provide capabilities to an extended machine image in NamespacedCloudProfile"),
						})))
					})
				})
			})
		})

		Describe("Kubernetes versions", func() {
			It("allows a supported override alongside an inherited supported version in the same minor version", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				parentCloudProfile.Spec.Kubernetes.Versions = append(parentCloudProfile.Spec.Kubernetes.Versions, gardencorev1beta1.ExpirableVersion{
					Version: "1.31.1", Classification: new(gardencorev1beta1.ClassificationPreview),
				})
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.31.1", Lifecycle: []gardencore.LifecycleStage{{Classification: gardencore.ClassificationSupported}}},
				}}
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)
				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should not allow creating a (Namespaced)CloudProfile if the resulting Kubernetes versions are empty", func() {
				parentCloudProfile.Spec.Kubernetes.Versions = []gardencorev1beta1.ExpirableVersion{}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("must provide at least one Kubernetes version")))
			})

			It("should fail if the latest Kubernetes version has an expiration date", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.32.0", ExpirationDate: validExpirationDate},
				}}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				err := admissionHandler.Validate(ctx, attrs, nil)
				Expect(err).To(BeForbiddenError())
				Expect(err).To(MatchError(ContainSubstring("expiration date of latest kubernetes version ('1.32.0') must not be set")))
			})

			It("should allow creating a NamespacedCloudProfile that specifies a Kubernetes version from the parent CloudProfile and extends the expiration date", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.31.0", ExpirationDate: validExpirationDate},
				}}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should fail for creating a NamespacedCloudProfile that specifies a Kubernetes version not in the parent CloudProfile", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.25.0", ExpirationDate: validExpirationDate},
				}}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("invalid kubernetes version specified: '1.25.0' does not exist in parent")))
			})

			It("should fail for creating a NamespacedCloudProfile that specifies a Kubernetes version without an expiration date", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.31.0"},
				}}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				err := admissionHandler.Validate(ctx, attrs, nil)
				Expect(err).To(BeForbiddenError())
				Expect(err).To(MatchError(ContainSubstring("specified version '1.31.0' does not set expiration date")))
			})

			It("should allow creation with past expiration dates", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.31.0", ExpirationDate: expiredExpirationDate},
				}}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow updates to a NamespacedCloudProfile even if one unchanged overridden Kubernetes version is already expired", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.30.0", ExpirationDate: expiredExpirationDate},
				}}
				updatedNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()

				namespacedCloudProfile.Status.CloudProfileSpec.Kubernetes.Versions = []gardencore.ExpirableVersion{
					{Version: "1.30.0", ExpirationDate: expiredExpirationDate},
					{Version: "1.31.0"},
					{Version: "1.32.0"},
				}
				updatedNamespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.30.0", ExpirationDate: expiredExpirationDate},
					{Version: "1.31.0", ExpirationDate: validExpirationDate},
				}}

				attrs := admission.NewAttributesRecord(updatedNamespacedCloudProfile, namespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should fail for updating a expiration date to a still invalid value", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.30.0", ExpirationDate: expiredExpirationDate},
				}}
				updatedNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()

				namespacedCloudProfile.Status.CloudProfileSpec.Kubernetes.Versions = []gardencore.ExpirableVersion{
					{Version: "1.30.0", ExpirationDate: expiredExpirationDate}, {Version: "1.31.0"}, {Version: "1.32.0"},
				}
				stillExpiredDate := &metav1.Time{Time: time.Now().Add(-30 * time.Minute)}
				updatedNamespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.30.0", ExpirationDate: stillExpiredDate},
				}}

				attrs := admission.NewAttributesRecord(updatedNamespacedCloudProfile, namespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("expiration date for version \"1.30.0\" is in the past")))
			})

			It("should fail for updating a NamespacedCloudProfile with lifecycle that specifies an expired Kubernetes version", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.30.0", Lifecycle: []gardencore.LifecycleStage{
						{Classification: gardencore.ClassificationSupported},
						{Classification: gardencore.ClassificationExpired, StartTime: validExpirationDate},
					}},
				}}
				updatedNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()

				namespacedCloudProfile.Status.CloudProfileSpec.Kubernetes.Versions = []gardencore.ExpirableVersion{
					{Version: "1.30.0", Lifecycle: []gardencore.LifecycleStage{
						{Classification: gardencore.ClassificationSupported},
						{Classification: gardencore.ClassificationExpired, StartTime: validExpirationDate},
					}},
					{Version: "1.31.0"},
					{Version: "1.32.0"},
				}
				updatedNamespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.30.0", Lifecycle: []gardencore.LifecycleStage{
						{Classification: gardencore.ClassificationSupported},
						{Classification: gardencore.ClassificationExpired, StartTime: expiredExpirationDate},
					}},
				}}

				attrs := admission.NewAttributesRecord(updatedNamespacedCloudProfile, namespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("expiration date for version \"1.30.0\" is in the past")))
			})

			It("should allow creating a NamespacedCloudProfile that overrides a Kubernetes version with a lifecycle that has no expired stage", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
					{Version: "1.31.0", Lifecycle: []gardencore.LifecycleStage{
						{Classification: gardencore.ClassificationSupported},
					}},
				}}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})
		})

		for _, target := range []string{"control plane", "worker Kubernetes", "worker image"} {
			DescribeTable("referencing Shoot protection for "+target, func(removeOverride bool, reference string, gateEnabled bool) {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, gateEnabled))
				namespacedCloudProfile.Namespace = "garden-test"
				shoot := &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{Name: "shoot", Namespace: namespacedCloudProfile.Namespace},
					Spec: gardencorev1beta1.ShootSpec{
						CloudProfile: &gardencorev1beta1.CloudProfileReference{Kind: constants.CloudProfileReferenceKindNamespacedCloudProfile, Name: namespacedCloudProfile.Name},
						Kubernetes:   gardencorev1beta1.Kubernetes{Version: "1.32.0"},
					},
				}
				switch reference {
				case "other namespaced profile":
					shoot.Spec.CloudProfile.Name = "another-profile"
				case "parent":
					shoot.Spec.CloudProfile = &gardencorev1beta1.CloudProfileReference{Kind: constants.CloudProfileReferenceKindCloudProfile, Name: parentCloudProfile.Name}
				}
				available := gardencore.ExpirableVersion{Version: "1.31.0", Lifecycle: []gardencore.LifecycleStage{{Classification: gardencore.ClassificationSupported}}}
				unavailable := []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationSupported, StartTime: validExpirationDate}}
				if target == "worker image" {
					available.Version = "1.0.0"
					namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{{Name: "test-image", Versions: []gardencore.MachineImageVersion{{ExpirableVersion: available}}}}
					namespacedCloudProfile.Status.CloudProfileSpec.MachineImages = namespacedCloudProfile.Spec.MachineImages
					shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{Name: "worker", Machine: gardencorev1beta1.Machine{Image: &gardencorev1beta1.ShootMachineImage{Name: "test-image", Version: new("1.0.0")}}}}
					if removeOverride {
						parentCloudProfile.Spec.MachineImages[0].Versions[0].Classification = nil
						parentCloudProfile.Spec.MachineImages[0].Versions[0].Lifecycle = unavailable
					}
				} else {
					namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{available}}
					namespacedCloudProfile.Status.CloudProfileSpec.Kubernetes = *namespacedCloudProfile.Spec.Kubernetes
					if target == "control plane" {
						shoot.Spec.Kubernetes.Version = available.Version
					} else {
						shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{Name: "worker", Kubernetes: &gardencorev1beta1.WorkerKubernetes{Version: new(available.Version)}}}
					}
					if removeOverride {
						parentCloudProfile.Spec.Kubernetes.Versions[1].Classification = nil
						parentCloudProfile.Spec.Kubernetes.Versions[1].Lifecycle = unavailable
					}
				}
				updated := namespacedCloudProfile.DeepCopy()
				if removeOverride {
					updated.Spec.Kubernetes = nil
					updated.Spec.MachineImages = nil
				} else if target == "worker image" {
					updated.Spec.MachineImages[0].Versions[0].Lifecycle[0].StartTime = validExpirationDate
				} else {
					updated.Spec.Kubernetes.Versions[0].Lifecycle[0].StartTime = validExpirationDate
				}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shoot)).To(Succeed())
				attrs := admission.NewAttributesRecord(updated, namespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), updated.Namespace, updated.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Validate(ctx, attrs, nil)
				switch {
				case !gateEnabled:
					Expect(err).To(MatchError(ContainSubstring("lifecycles are not allowed with disabled VersionClassificationLifecycle feature gate")))
				case reference == "this profile":
					Expect(err).To(MatchError(ContainSubstring("would become unavailable")))
				default:
					Expect(err).NotTo(HaveOccurred())
				}
			},
				Entry("rejects removing an override needed by a Shoot", true, "this profile", true),
				Entry("ignores another NamespacedCloudProfile when removing an override", true, "other namespaced profile", true),
				Entry("ignores the parent CloudProfile when removing an override", true, "parent", true),
				Entry("ignores another NamespacedCloudProfile when changing a lifecycle", false, "other namespaced profile", true),
				Entry("ignores the parent CloudProfile when changing a lifecycle", false, "parent", true),
				Entry("rejects lifecycle overrides with the feature gate disabled", false, "this profile", false),
			)
		}

		It("allows legacy overrides with referencing Shoots and the lifecycle feature gate disabled", func() {
			DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, false))
			namespacedCloudProfile.Namespace = "garden-test"
			oldProfile := namespacedCloudProfile.DeepCopy()
			namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{{Version: "1.31.0", ExpirationDate: validExpirationDate}}}
			namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{{Name: "test-image", Versions: []gardencore.MachineImageVersion{{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.0", ExpirationDate: validExpirationDate}}}}}
			shoot := &gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{Name: "shoot", Namespace: namespacedCloudProfile.Namespace},
				Spec: gardencorev1beta1.ShootSpec{
					CloudProfile: &gardencorev1beta1.CloudProfileReference{Kind: constants.CloudProfileReferenceKindNamespacedCloudProfile, Name: namespacedCloudProfile.Name},
					Kubernetes:   gardencorev1beta1.Kubernetes{Version: "1.31.0"},
					Provider:     gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{{Name: "worker", Kubernetes: &gardencorev1beta1.WorkerKubernetes{Version: new("1.31.0")}, Machine: gardencorev1beta1.Machine{Image: &gardencorev1beta1.ShootMachineImage{Name: "test-image", Version: new("1.0.0")}}}}},
				},
			}
			Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
			Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shoot)).To(Succeed())
			attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
			Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
		})

		Context("when a Shoot references the NamespacedCloudProfile", func() {
			var (
				shoot                         *gardencorev1beta1.Shoot
				updatedNamespacedCloudProfile *gardencore.NamespacedCloudProfile
			)

			BeforeEach(func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				namespacedCloudProfile.Namespace = "greenhouse"

				shoot = &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "bed",
						Namespace: namespacedCloudProfile.Namespace,
					},
					Spec: gardencorev1beta1.ShootSpec{
						CloudProfile: &gardencorev1beta1.CloudProfileReference{
							Kind: constants.CloudProfileReferenceKindNamespacedCloudProfile,
							Name: namespacedCloudProfile.Name,
						},
						Kubernetes: gardencorev1beta1.Kubernetes{
							Version: "1.31.0",
						},
					},
				}
			})

			for _, target := range []string{"control-plane Kubernetes", "worker Kubernetes", "worker machine image"} {
				It("allows an unrelated update when a referenced "+target+" version is already unavailable", func() {
					unavailable := []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationSupported, StartTime: validExpirationDate}}
					if target == "worker machine image" {
						parentCloudProfile.Spec.MachineImages[0].Versions[0].Lifecycle = unavailable
						shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{
							Name: "tomato",
							Machine: gardencorev1beta1.Machine{Image: &gardencorev1beta1.ShootMachineImage{
								Name: "test-image", Version: new("1.0.0"),
							}},
						}}
						namespacedCloudProfile.Status.CloudProfileSpec.MachineImages = []gardencore.MachineImage{{
							Name: "test-image", Versions: []gardencore.MachineImageVersion{{
								ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.0", Lifecycle: []gardencore.LifecycleStage{{Classification: gardencore.ClassificationSupported}}},
							}},
						}}
					} else {
						parentCloudProfile.Spec.Kubernetes.Versions[1].Classification = nil
						parentCloudProfile.Spec.Kubernetes.Versions[1].Lifecycle = unavailable
						namespacedCloudProfile.Status.CloudProfileSpec.Kubernetes.Versions = []gardencore.ExpirableVersion{{
							Version: "1.31.0", Lifecycle: []gardencore.LifecycleStage{{Classification: gardencore.ClassificationSupported}},
						}}
						if target == "worker Kubernetes" {
							shoot.Spec.Kubernetes.Version = "1.30.0"
							shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{
								Name: "tomato", Kubernetes: &gardencorev1beta1.WorkerKubernetes{Version: new("1.31.0")},
							}}
						}
					}

					Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shoot)).To(Succeed())
					updated := namespacedCloudProfile.DeepCopy()
					updated.Labels = map[string]string{"test": "updated"}
					attrs := admission.NewAttributesRecord(updated, namespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), updated.Namespace, updated.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})
			}

			It("rejects creating a profile when a Shoot references an unavailable Kubernetes version", func() {
				parentCloudProfile.Spec.Kubernetes.Versions[1].Classification = nil
				parentCloudProfile.Spec.Kubernetes.Versions[1].Lifecycle = []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationSupported, StartTime: validExpirationDate}}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shoot)).To(Succeed())
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)
				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring(`kubernetes version "1.31.0" currently used by shoot "bed" would become unavailable`)))
			})

			Context("when Kubernetes version is in use", func() {
				BeforeEach(func() {
					Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

					// Existing NSCP: 1.31.0 is supported.
					namespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{Versions: []gardencore.ExpirableVersion{
						{Version: "1.31.0", Lifecycle: []gardencore.LifecycleStage{
							{
								Classification: gardencore.ClassificationSupported,
							},
						}},
					}}
					namespacedCloudProfile.Status.CloudProfileSpec.Kubernetes.Versions = []gardencore.ExpirableVersion{
						{Version: "1.31.0", Lifecycle: []gardencore.LifecycleStage{
							{
								Classification: gardencore.ClassificationSupported,
							},
						}},
					}

					// Updated NSCP: 1.31.0 will be unavailable.
					updatedNamespacedCloudProfile = namespacedCloudProfile.DeepCopy()
					updatedNamespacedCloudProfile.Spec.Kubernetes = &gardencore.KubernetesSettings{
						Versions: []gardencore.ExpirableVersion{
							{
								Version: "1.31.0", Lifecycle: []gardencore.LifecycleStage{
									{
										Classification: gardencore.ClassificationSupported,
										StartTime:      validExpirationDate,
									},
								},
							},
						},
					}
				})

				It("should fail for updating a NamespacedCloudProfile with lifecycle that specifies an unavailable Kubernetes version that is used by a shoot", func() {
					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shoot)).To(Succeed())

					attrs := admission.NewAttributesRecord(
						updatedNamespacedCloudProfile,
						namespacedCloudProfile,
						gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"),
						namespacedCloudProfile.Namespace,
						namespacedCloudProfile.Name,
						gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"),
						"",
						admission.Update,
						&metav1.UpdateOptions{},
						false,
						nil,
					)

					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(
						MatchError(ContainSubstring("kubernetes version \"1.31.0\" currently used by shoot \"bed\" would become unavailable")),
					)
				})

				It("should fail for updating a NamespacedCloudProfile with lifecycle that specifies an unavailable Kubernetes version that is used by a worker-pool", func() {
					shoot.Spec.Kubernetes.Version = "1.30.0"
					shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{
						Kubernetes: &gardencorev1beta1.WorkerKubernetes{
							Version: new("1.31.0"),
						},
						Name: "tomato",
					}}

					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shoot)).To(Succeed())

					attrs := admission.NewAttributesRecord(
						updatedNamespacedCloudProfile,
						namespacedCloudProfile,
						gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"),
						namespacedCloudProfile.Namespace,
						namespacedCloudProfile.Name,
						gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"),
						"",
						admission.Update,
						&metav1.UpdateOptions{},
						false,
						nil,
					)

					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(
						MatchError(ContainSubstring("kubernetes version \"1.31.0\" currently used by worker-pool \"tomato\" of shoot \"bed\" would become unavailable")),
					)
				})

			})

			Context("when machine image is in use", func() {
				BeforeEach(func() {
					parentCloudProfile.Spec.MachineImages[0].Name = "roma"
					parentCloudProfile.Spec.MachineImages = append(parentCloudProfile.Spec.MachineImages, *parentCloudProfile.Spec.MachineImages[0].DeepCopy())
					parentCloudProfile.Spec.MachineImages[1].Name = "cherry"
					Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

					shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{
						Name: "tomato",
						Machine: gardencorev1beta1.Machine{
							Image: &gardencorev1beta1.ShootMachineImage{
								Name:    "roma",
								Version: new("1.0.0"),
							},
						},
					}}

					// Existing NSCP: roma@1.0.0 is supported.
					namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{{
						Name: "roma",
						Versions: []gardencore.MachineImageVersion{{
							ExpirableVersion: gardencore.ExpirableVersion{
								Version: "1.0.0",
								Lifecycle: []gardencore.LifecycleStage{{
									Classification: gardencore.ClassificationSupported,
								}},
							},
						}},
					}}
					namespacedCloudProfile.Status.CloudProfileSpec.MachineImages = namespacedCloudProfile.Spec.MachineImages

					// Updated NSCP: roma@1.0.0 will be unavailable.
					updatedNamespacedCloudProfile = namespacedCloudProfile.DeepCopy()
					updatedNamespacedCloudProfile.Spec.MachineImages[0].Versions[0].Lifecycle[0].StartTime = validExpirationDate
				})

				It("should fail for updating a NamespacedCloudProfile with lifecycle that specifies an unavailable MachineImage version that is used by a worker-pool", func() {
					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shoot)).To(Succeed())

					attrs := admission.NewAttributesRecord(
						updatedNamespacedCloudProfile,
						namespacedCloudProfile,
						gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"),
						namespacedCloudProfile.Namespace,
						namespacedCloudProfile.Name,
						gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"),
						"",
						admission.Update,
						&metav1.UpdateOptions{},
						false,
						nil,
					)

					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(
						MatchError(ContainSubstring("machine image \"roma@1.0.0\" currently used by worker-pool \"tomato\" of shoot \"bed\" would become unavailable")),
					)
				})

				It("should allow updating a NamespacedCloudProfile when a worker-pool uses a different MachineImage with the same version", func() {
					shoot.Spec.Provider.Workers[0].Machine.Image.Name = "cherry"
					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shoot)).To(Succeed())

					attrs := admission.NewAttributesRecord(
						updatedNamespacedCloudProfile,
						namespacedCloudProfile,
						gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"),
						namespacedCloudProfile.Namespace,
						namespacedCloudProfile.Name,
						gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"),
						"",
						admission.Update,
						&metav1.UpdateOptions{},
						false,
						nil,
					)

					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})
			})
		})

		Describe("machineType", func() {
			It("should allow creating a NamespacedCloudProfile that defines a different machineType than the parent CloudProfile", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineTypes = []gardencore.MachineType{{Name: "my-other-machine", Architecture: new("amd64")}}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow a same-named machineType when the NamespacedCloudProfile is created first and the parent CloudProfile gains the entry afterwards", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineTypes = []gardencore.MachineType{machineTypeCore}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())

				parentMachineType := machineType.DeepCopy()
				parentMachineType.Usable = new(false)
				parentCloudProfile.Spec.MachineTypes = []gardencorev1beta1.MachineType{*parentMachineType}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Update(parentCloudProfile)).To(Succeed())

				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				namespacedCloudProfile.Generation++

				attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow a same-named machineType when the parent CloudProfile already contains the entry and the NamespacedCloudProfile adds it afterwards with a differing spec", func() {
				parentMachineType := machineType.DeepCopy()
				parentMachineType.GPU = resource.MustParse("0")
				parentCloudProfile.Spec.MachineTypes = []gardencorev1beta1.MachineType{*parentMachineType}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineTypes = []gardencore.MachineType{machineTypeCore}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow updates that add or mutate a NamespacedCloudProfile machineType colliding with the parent CloudProfile", func() {
				parentCloudProfile.Spec.MachineTypes = []gardencorev1beta1.MachineType{machineType}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				namespacedCloudProfile.Spec.MachineTypes = []gardencore.MachineType{machineTypeCore}
				namespacedCloudProfile.Generation++

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())

				oldNamespacedCloudProfile = namespacedCloudProfile.DeepCopy()
				namespacedCloudProfile.Spec.MachineTypes[0].Architecture = new("amd64")
				namespacedCloudProfile.Generation++

				attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})
		})

		Describe("volumeType", func() {
			It("should allow a NamespacedCloudProfile to specify a VolumeType, if it has been added to the parent CloudProfile only afterwards", func() {
				volumeName, volumeClass := "volume-type-1", "super-premium"
				parentCloudProfile.Spec.VolumeTypes = []gardencorev1beta1.VolumeType{{Name: volumeName, Class: volumeClass}}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.VolumeTypes = []gardencore.VolumeType{{Name: volumeName, Class: volumeClass}}
				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				namespacedCloudProfile.Generation++ // Increase generation to trigger full validation check.

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})
		})

		Describe("machineImages", func() {
			It("should allow creating a NamespacedCloudProfile that specifies a MachineImage version from the parent CloudProfile, overriding the updateStrategy and the expiration date", func() {
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}}}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{
						Name:           "test-image",
						UpdateStrategy: new(gardencore.UpdateStrategyPatch),
						Versions:       []gardencore.MachineImageVersion{{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.0", ExpirationDate: new(metav1.Now())}}},
					},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow updating a NamespacedCloudProfile that specifies a MachineImage version with an expiration date override by setting a new expiration date", func() {
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}}}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				oldExpirationTime := metav1.Time{Time: metav1.Now().Add(time.Minute)}
				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{
						Name:           "test-image",
						UpdateStrategy: new(gardencore.UpdateStrategyPatch),
						Versions:       []gardencore.MachineImageVersion{{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.0", ExpirationDate: &oldExpirationTime}}},
					},
				}
				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				newExpirationTime := metav1.Time{Time: metav1.Now().Add(time.Minute)}
				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{
						Name:           "test-image",
						UpdateStrategy: new(gardencore.UpdateStrategyPatch),
						Versions:       []gardencore.MachineImageVersion{{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.0", ExpirationDate: &newExpirationTime}}},
					},
				}
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow creating a NamespacedCloudProfile that specifies a new MachineImage entry not in the parent CloudProfile", func() {
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}}}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{
						Name: "another-image",
						Versions: []gardencore.MachineImageVersion{
							{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.0", ExpirationDate: new(metav1.Now())}, CRI: []gardencore.CRI{{Name: "containerd"}}, Architectures: []string{"amd64"}},
						},
						UpdateStrategy: new(gardencore.UpdateStrategyMajor),
					},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should fail creating a NamespacedCloudProfile that specifies a new MachineImage entry not in the parent CloudProfile without image versions", func() {
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}}}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{
						Name:           "another-image",
						Versions:       []gardencore.MachineImageVersion{},
						UpdateStrategy: new(gardencore.UpdateStrategyMajor),
					},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("must provide at least one version for the machine image 'another-image'")))
			})

			It("should succeed for creating a NamespacedCloudProfile that specifies a new version to an existing MachineImage from the parent CloudProfile", func() {
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}}}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.2.0", ExpirationDate: new(metav1.Now())}, CRI: []gardencore.CRI{{Name: "containerd"}}, Architectures: []string{"amd64"}}}},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should fail for creating a NamespacedCloudProfile that overrides an existing MachineImage version without specifying an expiration date", func() {
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.2.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.0"}}}},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				err := admissionHandler.Validate(ctx, attrs, nil)
				Expect(err).To(BeInvalidError())
				Expect(err).To(MatchError(ContainSubstring("expiration date for version \"1.0.0\" must be set")))
			})

			It("should fail for updating a NamespacedCloudProfile machine image override to clear its lifecycle without setting an expiration date", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				oldNamespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{{
						ExpirableVersion: gardencore.ExpirableVersion{
							Version:   "1.0.0",
							Lifecycle: []gardencore.LifecycleStage{{Classification: gardencore.ClassificationSupported}},
						},
					}}},
				}
				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{{
						ExpirableVersion: gardencore.ExpirableVersion{Version: "1.0.0"},
					}}},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				err := admissionHandler.Validate(ctx, attrs, nil)
				Expect(err).To(BeInvalidError())
				Expect(err).To(MatchError(ContainSubstring("expiration date for version \"1.0.0\" must be set")))
			})

			It("should succeed for creating a NamespacedCloudProfile that overrides an existing MachineImage version specifying lifecycle", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.2.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{{ExpirableVersion: gardencore.ExpirableVersion{
						Version: "1.0.0",
						Lifecycle: []gardencore.LifecycleStage{
							{Classification: gardencore.ClassificationSupported},
							{Classification: gardencore.ClassificationExpired, StartTime: validExpirationDate},
						},
					}}}},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should succeed for creating a NamespacedCloudProfile that overrides an existing MachineImage version with a lifecycle that has no expired stage", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.2.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{{ExpirableVersion: gardencore.ExpirableVersion{
						Version: "1.0.0",
						Lifecycle: []gardencore.LifecycleStage{
							{Classification: gardencore.ClassificationSupported},
						},
					}}}},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			DescribeTable("should fail for creating a NamespacedCloudProfile that overrides an existing MachineImage version and specifies classification/cri/arch/flavors/kubeletVersionConstraint/inPlaceUpdates", func(parentUsesCapabilities bool) {
				var additionalMatcher types.GomegaMatcher
				if parentUsesCapabilities {
					parentCloudProfile.Spec.MachineCapabilities = []gardencorev1beta1.CapabilityDefinition{{
						Name:   "architecture",
						Values: []string{"amd64", "arm64"},
					}}
					// capabilityFlavors will be deleted on transform in transformation to parent format
					additionalMatcher = MatchFields(IgnoreExtras, Fields{
						"Type":    Equal(metav1.CauseType(field.ErrorTypeForbidden)),
						"Field":   Equal("spec.machineImages[0].versions[0].capabilityFlavors"),
						"Message": ContainSubstring("must not provide capabilities to an extended machine image in NamespacedCloudProfile"),
					})
				}
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.1.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.2.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{
						{
							ExpirableVersion:         gardencore.ExpirableVersion{Version: "1.1.0", ExpirationDate: expiredExpirationDate, Classification: new(gardencore.ClassificationSupported)},
							CRI:                      []gardencore.CRI{{Name: "containerd"}},
							Architectures:            []string{"amd64"},
							CapabilityFlavors:        []gardencore.MachineImageFlavor{{Capabilities: gardencore.Capabilities{"architecture": []string{"amd64"}}}},
							KubeletVersionConstraint: new(">=1.31.0"),
							InPlaceUpdates:           &gardencore.InPlaceUpdates{Supported: true},
						},
					}},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				matchers := []types.GomegaMatcher{MatchFields(IgnoreExtras, Fields{
					"Type":    Equal(metav1.CauseType(field.ErrorTypeForbidden)),
					"Field":   Equal("spec.machineImages[0].versions[0].cri"),
					"Message": ContainSubstring("must not provide a cri to an extended machine image in NamespacedCloudProfile"),
				}), MatchFields(IgnoreExtras, Fields{
					"Type":    Equal(metav1.CauseType(field.ErrorTypeForbidden)),
					"Field":   Equal("spec.machineImages[0].versions[0].classification"),
					"Message": ContainSubstring("must not provide a classification to an extended machine image in NamespacedCloudProfile"),
				}), MatchFields(IgnoreExtras, Fields{
					"Type":    Equal(metav1.CauseType(field.ErrorTypeForbidden)),
					"Field":   Equal("spec.machineImages[0].versions[0].kubeletVersionConstraint"),
					"Message": ContainSubstring("must not provide a kubelet version constraint to an extended machine image in NamespacedCloudProfile"),
				}), MatchFields(IgnoreExtras, Fields{
					"Type":    Equal(metav1.CauseType(field.ErrorTypeForbidden)),
					"Field":   Equal("spec.machineImages[0].versions[0].inPlaceUpdates"),
					"Message": ContainSubstring("must not provide inPlaceUpdates to an extended machine image in NamespacedCloudProfile"),
				}), MatchFields(IgnoreExtras, Fields{
					"Type":    Equal(metav1.CauseType(field.ErrorTypeForbidden)),
					"Field":   Equal("spec.machineImages[0].versions[0].architectures"),
					"Message": ContainSubstring("must not provide an architecture to an extended machine image in NamespacedCloudProfile"),
				})}

				if parentUsesCapabilities {
					matchers = append(matchers, additionalMatcher)
				}
				err := admissionHandler.Validate(ctx, attrs, nil)
				Expect(err).To(BeInvalidError())
				Expect(err.(*apierrors.StatusError).ErrStatus.Details.Causes).To(ConsistOf(matchers))
			},
				Entry("parent without capabilities", false),
				Entry("parent with capabilities", true),
			)

			It("should fail for updating a NamespacedCloudProfile that specifies an already expired MachineImage version", func() {
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.1.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.2.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{
						{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.1.0", ExpirationDate: expiredExpirationDate}},
					}},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("expiration date for version \"1.1.0\" is in the past")))
			})

			It("should fail for updating a NamespacedCloudProfile with lifecycle that specifies an already expired MachineImage version", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.1.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.2.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{
						{ExpirableVersion: gardencore.ExpirableVersion{
							Version: "1.1.0",
							Lifecycle: []gardencore.LifecycleStage{
								{Classification: gardencore.ClassificationSupported},
								{Classification: gardencore.ClassificationExpired, StartTime: expiredExpirationDate},
							},
						}},
					}},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("expiration date for version \"1.1.0\" is in the past")))
			})

			It("should allow creating a NamespacedCloudProfile that specifies an already expired MachineImage version", func() {
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.1.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.2.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{
						{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.1.0", ExpirationDate: expiredExpirationDate}},
					}},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow a NamespacedCloudProfile to specify a MachineImage, if it has been added to the parent CloudProfile only afterwards", func() {
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.1.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{
						{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.1.0"}, CRI: []gardencore.CRI{{Name: "containerd"}}, Architectures: []string{"amd64", "arm64"}},
					}},
				}
				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				namespacedCloudProfile.Generation++ // Increase generation to trigger full validation check.

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should not allow any changes to a MachineImage in a NamespacedCloudProfile, if it has been added to the parent CloudProfile in the meantime", func() {
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.1.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{
						{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.1.0"}, CRI: []gardencore.CRI{{Name: "containerd"}}},
					}},
				}
				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				namespacedCloudProfile.Spec.MachineImages[0].UpdateStrategy = new(gardencore.UpdateStrategyMajor)
				namespacedCloudProfile.Spec.MachineImages[0].Versions[0].Architectures = []string{"amd64", "arm64"}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				err := admissionHandler.Validate(ctx, attrs, nil)
				Expect(err).To(BeInvalidError())
				Expect(err.(*apierrors.StatusError).ErrStatus.Details.Causes).To(ConsistOf(MatchFields(IgnoreExtras, Fields{
					"Type":    Equal(metav1.CauseType(field.ErrorTypeForbidden)),
					"Field":   Equal("spec.machineImages[0].updateStrategy"),
					"Message": ContainSubstring("cannot update the machine image update strategy of \"test-image\", as this version has been added to the parent CloudProfile by now"),
				}), MatchFields(IgnoreExtras, Fields{
					"Type":    Equal(metav1.CauseType(field.ErrorTypeForbidden)),
					"Field":   Equal("spec.machineImages[0].versions[0]"),
					"Message": ContainSubstring("cannot update the machine image version spec (except for the expiration date or lifecycle) of \"test-image@1.1.0\", as this version has been added to the parent CloudProfile by now"),
				})))
			})

			It("should allow a NamespacedCloudProfile to change only the lifecycle of a MachineImage version, if it has been added to the parent CloudProfile in the meantime", func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))
				parentCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
					{Name: "test-image", Versions: []gardencorev1beta1.MachineImageVersion{
						{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.1.0"}, CRI: []gardencorev1beta1.CRI{{Name: "containerd"}}},
					}},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile.Spec.MachineImages = []gardencore.MachineImage{
					{Name: "test-image", Versions: []gardencore.MachineImageVersion{
						{ExpirableVersion: gardencore.ExpirableVersion{Version: "1.1.0"}, CRI: []gardencore.CRI{{Name: "containerd"}}},
					}},
				}
				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				namespacedCloudProfile.Spec.MachineImages[0].Versions[0].Lifecycle = []gardencore.LifecycleStage{
					{Classification: gardencore.ClassificationSupported},
					{Classification: gardencore.ClassificationExpired, StartTime: validExpirationDate},
				}

				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), "", namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})
		})

		Describe("limits", func() {
			BeforeEach(func() {
				parentCloudProfile.Spec.Limits = &gardencorev1beta1.Limits{
					MaxNodesTotal: new(int32(5)),
				}
				namespacedCloudProfile.Spec.Limits = &gardencore.Limits{
					MaxNodesTotal: new(int32(5)),
				}
			})

			It("should allow creating a NamespacedCloudProfile with equal limits as the CloudProfile", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow creating a NamespacedCloudProfile with nil limits", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				namespacedCloudProfile.Spec.Limits = nil
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow creating a NamespacedCloudProfile with limits if the parent CloudProfile has nil limits", func() {
				parentCloudProfile.Spec.Limits = nil
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow creating a NamespacedCloudProfile with empty limits", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				namespacedCloudProfile.Spec.Limits = &gardencore.Limits{}
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow creating a NamespacedCloudProfile with a lower limit than in the CloudProfile", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				namespacedCloudProfile.Spec.Limits.MaxNodesTotal = new(int32(4))
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow creating a NamespacedCloudProfile with a higher limit than in the CloudProfile", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				namespacedCloudProfile.Spec.Limits.MaxNodesTotal = new(int32(6))
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, nil, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			It("should allow updating a NamespacedCloudProfile without changing the already higher value compared to the CloudProfile", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())
				namespacedCloudProfile.Spec.Limits.MaxNodesTotal = new(int32(6))
				oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
				attrs := admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, gardencorev1beta1.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, gardencorev1beta1.Resource("namespacedcloudprofile").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})
		})

		Context("simulated NamespacedCloudProfile status", func() {
			var (
				parentCloudProfileName     string
				namespacedCloudProfileName string
				namespaceName              string

				parentCloudProfile     *gardencorev1beta1.CloudProfile
				namespacedCloudProfile *gardencorev1beta1.NamespacedCloudProfile

				machineTypesConstraint []gardencorev1beta1.MachineType
				volumeTypesConstraint  []gardencorev1beta1.VolumeType

				supportedClassification  = gardencorev1beta1.ClassificationSupported
				previewClassification    = gardencorev1beta1.ClassificationPreview
				deprecatedClassification = gardencorev1beta1.ClassificationDeprecated
			)

			BeforeEach(func() {
				DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.VersionClassificationLifecycle, true))

				parentCloudProfileName = "cloudprofile1"
				namespacedCloudProfileName = "namespaced-profile"
				namespaceName = "garden-test"

				machineType = gardencorev1beta1.MachineType{
					Name:         "machine-type-1",
					CPU:          resource.MustParse("2"),
					GPU:          resource.MustParse("0"),
					Memory:       resource.MustParse("100Gi"),
					Architecture: new("amd64"),
				}
				machineTypesConstraint = []gardencorev1beta1.MachineType{
					machineType,
				}
				volumeTypesConstraint = []gardencorev1beta1.VolumeType{
					{
						Name:  "volume-type-1",
						Class: "super-premium",
					},
				}

				parentCloudProfile = &gardencorev1beta1.CloudProfile{
					ObjectMeta: metav1.ObjectMeta{
						Name: parentCloudProfileName,
					},
					Spec: gardencorev1beta1.CloudProfileSpec{
						Kubernetes: gardencorev1beta1.KubernetesSettings{
							Versions: []gardencorev1beta1.ExpirableVersion{{Version: "1.11.4"}},
						},
						MachineImages: []gardencorev1beta1.MachineImage{
							{
								Name: "test-image",
								Versions: []gardencorev1beta1.MachineImageVersion{
									{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"}},
									{ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.1.2"}},
								},
							},
						},
					},
				}
				gardencorev1beta1.SetObjectDefaults_CloudProfile(parentCloudProfile)

				namespacedCloudProfile = &gardencorev1beta1.NamespacedCloudProfile{
					ObjectMeta: metav1.ObjectMeta{
						Name:      namespacedCloudProfileName,
						Namespace: namespaceName,
					},
					Spec: gardencorev1beta1.NamespacedCloudProfileSpec{
						Parent: gardencorev1beta1.CloudProfileReference{
							Kind: "CloudProfile",
							Name: parentCloudProfileName,
						},
						Kubernetes: &gardencorev1beta1.KubernetesSettings{
							Versions: []gardencorev1beta1.ExpirableVersion{{
								Version: "1.11.4",
							}},
						},
						MachineImages: []gardencorev1beta1.MachineImage{
							{
								Name: "test-image",
								Versions: []gardencorev1beta1.MachineImageVersion{
									{
										ExpirableVersion: gardencorev1beta1.ExpirableVersion{
											Version: "1.0.0",
										},
									},
								},
							},
						},
						MachineTypes: machineTypesConstraint,
						VolumeTypes:  volumeTypesConstraint,
					},
				}
			})

			It("should not return any errors", func() {
				_, errorList := ValidateSimulatedNamespacedCloudProfileStatus(parentCloudProfile, namespacedCloudProfile)

				Expect(errorList).To(BeEmpty())
			})

			Context("kubernetes version constraints", func() {
				It("should enforce that at least one version has been defined", func() {
					parentCloudProfile.Spec.Kubernetes.Versions = []gardencorev1beta1.ExpirableVersion{}
					namespacedCloudProfile.Spec.Kubernetes.Versions = []gardencorev1beta1.ExpirableVersion{}

					_, errorList := ValidateSimulatedNamespacedCloudProfileStatus(parentCloudProfile, namespacedCloudProfile)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("status.cloudProfileSpec.kubernetes.versions"),
					})), PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("status.cloudProfileSpec.kubernetes.versions"),
					}))))
				})

				It("should forbid expiration date on latest kubernetes version", func() {
					expirationDate := &metav1.Time{Time: time.Now().AddDate(0, 0, 1)}
					parentCloudProfile.Spec.Kubernetes.Versions = []gardencorev1beta1.ExpirableVersion{
						{
							Version:        "1.1.0",
							Classification: &supportedClassification,
						},
						{
							Version:        "1.2.0",
							Classification: &deprecatedClassification,
						},
					}
					namespacedCloudProfile.Spec.Kubernetes.Versions = []gardencorev1beta1.ExpirableVersion{
						{
							Version:        "1.1.0",
							Classification: &supportedClassification,
						},
						{
							Version:        "1.2.0",
							Classification: &deprecatedClassification,
							ExpirationDate: expirationDate,
						},
					}

					_, errorList := ValidateSimulatedNamespacedCloudProfileStatus(parentCloudProfile, namespacedCloudProfile)

					Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("status.cloudProfileSpec.kubernetes.versions[].expirationDate"),
					}))))
				})
			})

			Context("machine image validation", func() {
				It("should allow an empty list of machine images", func() {
					namespacedCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{}

					_, errorList := ValidateSimulatedNamespacedCloudProfileStatus(parentCloudProfile, namespacedCloudProfile)

					Expect(errorList).To(BeEmpty())
				})

				It("should allow expiration date on latest machine image version within NamespacedCloudProfile spec", func() {
					expirationDate := &metav1.Time{Time: time.Now().AddDate(0, 0, 1)}
					namespacedCloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
						{
							Name: "test-image",
							Versions: []gardencorev1beta1.MachineImageVersion{
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version:        "0.1.2",
										ExpirationDate: expirationDate,
										Classification: &previewClassification,
									},
									CRI:           []gardencorev1beta1.CRI{{Name: "containerd"}},
									Architectures: []string{"amd64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: "1.0.0",
									},
								},
							},
						},
						{
							Name: "xy",
							Versions: []gardencorev1beta1.MachineImageVersion{
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version:        "0.1.1",
										ExpirationDate: expirationDate,
										Classification: &supportedClassification,
									},
									CRI:           []gardencorev1beta1.CRI{{Name: "containerd"}},
									Architectures: []string{"amd64"},
								},
							},
							UpdateStrategy: new(gardencorev1beta1.UpdateStrategyMajor),
						},
					}

					_, errorList := ValidateSimulatedNamespacedCloudProfileStatus(parentCloudProfile, namespacedCloudProfile)
					Expect(errorList).To(BeEmpty())
				})
			})

			Context("machine types validation", func() {
				It("should allow an empty machine type list", func() {
					namespacedCloudProfile.Spec.MachineTypes = []gardencorev1beta1.MachineType{}

					_, errorList := ValidateSimulatedNamespacedCloudProfileStatus(parentCloudProfile, namespacedCloudProfile)

					Expect(errorList).To(BeEmpty())
				})
			})
		})
	})

	Describe("#Register", func() {
		It("should register the plugin", func() {
			plugins := admission.NewPlugins()
			Register(plugins)

			registered := plugins.Registered()
			Expect(registered).To(HaveLen(1))
			Expect(registered).To(ContainElement("NamespacedCloudProfileValidator"))
		})
	})

	Describe("#New", func() {
		It("should only handle CREATE and UPDATE operations", func() {
			dr := New()
			Expect(dr.Handles(admission.Create)).To(BeTrue())
			Expect(dr.Handles(admission.Update)).To(BeTrue())
			Expect(dr.Handles(admission.Connect)).To(BeFalse())
			Expect(dr.Handles(admission.Delete)).To(BeFalse())
		})
	})
})
