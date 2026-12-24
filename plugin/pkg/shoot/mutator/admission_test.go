// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package mutator_test

import (
	"context"
	"net"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/types"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authentication/user"

	"github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	gardencoreinformers "github.com/gardener/gardener/pkg/client/core/informers/externalversions"
	"github.com/gardener/gardener/pkg/controllerutils"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
	. "github.com/gardener/gardener/plugin/pkg/shoot/mutator"
)

var _ = Describe("mutator", func() {
	Describe("#Register", func() {
		It("should register the plugin", func() {
			plugins := admission.NewPlugins()
			Register(plugins)

			registered := plugins.Registered()
			Expect(registered).To(HaveLen(1))
			Expect(registered).To(ContainElement("ShootMutator"))
		})
	})

	Describe("#New", func() {
		It("should handle CREATE and UPDATE operations", func() {
			admissionHandler := New()
			Expect(admissionHandler.Handles(admission.Create)).To(BeTrue())
			Expect(admissionHandler.Handles(admission.Update)).To(BeTrue())
			Expect(admissionHandler.Handles(admission.Connect)).To(BeFalse())
			Expect(admissionHandler.Handles(admission.Delete)).To(BeFalse())
		})
	})

	Describe("#ValidateInitialization", func() {
		It("should return error if a lister is missing", func() {
			admissionHandler := New()

			err := admissionHandler.ValidateInitialization()
			Expect(err).To(MatchError("missing cloudProfile lister"))
		})

		It("should not return error if all listers are set", func() {
			admissionHandler := New()
			coreInformerFactory := gardencoreinformers.NewSharedInformerFactory(nil, 0)
			admissionHandler.SetCoreInformerFactory(coreInformerFactory)

			Expect(admissionHandler.ValidateInitialization()).To(Succeed())
		})
	})

	Describe("#Admit", func() {
		var (
			ctx context.Context

			userInfo              = &user.DefaultInfo{Name: "foo"}
			validMachineImageName = "some-machine-image"
			unavailableLifecycle  []gardencorev1beta1.LifecycleStage

			cloudProfile gardencorev1beta1.CloudProfile
			seed         gardencorev1beta1.Seed
			shoot        core.Shoot

			coreInformerFactory gardencoreinformers.SharedInformerFactory

			admissionHandler *MutateShoot
		)

		BeforeEach(func() {
			ctx = context.Background()
			unavailableLifecycle = []gardencorev1beta1.LifecycleStage{{
				Classification: gardencorev1beta1.ClassificationSupported,
				StartTime:      &metav1.Time{Time: metav1.Now().Add(time.Second * 1000)},
			}}

			cloudProfile = gardencorev1beta1.CloudProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name: "profile",
				},
				Spec: gardencorev1beta1.CloudProfileSpec{
					MachineImages: []gardencorev1beta1.MachineImage{
						{
							Name: validMachineImageName,
							Versions: []gardencorev1beta1.MachineImageVersion{
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: "0.0.1",
									},
									CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
										{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
										{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
									},
									Architectures: []string{"amd64", "arm64"},
								},
							},
						},
					},
					MachineTypes: []gardencorev1beta1.MachineType{
						{
							Name:         "machine-type-1",
							CPU:          resource.MustParse("2"),
							GPU:          resource.MustParse("0"),
							Memory:       resource.MustParse("100Gi"),
							Architecture: new("amd64"),
							Usable:       new(true),
							Capabilities: gardencorev1beta1.Capabilities{
								"architecture":   []string{v1beta1constants.ArchitectureAMD64},
								"someCapability": []string{"value2"},
							},
						},
					},
				},
			}
			seed = gardencorev1beta1.Seed{
				ObjectMeta: metav1.ObjectMeta{
					Name: "seed",
				},
			}
			shoot = core.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "shoot",
					Namespace: "garden-my-project",
				},
				Spec: core.ShootSpec{
					CloudProfileName: new("profile"),
					Kubernetes: core.Kubernetes{
						Version: "1.6.4",
					},
					Provider: core.Provider{
						Workers: []core.Worker{
							{
								Name: "worker-name",
								Machine: core.Machine{
									Type: "machine-type-1",
									Image: &core.ShootMachineImage{
										Name:    validMachineImageName,
										Version: "0.0.1",
									},
									Architecture: new("amd64"),
								},
							},
						},
					},
				},
			}

			admissionHandler = New()
			admissionHandler.AssignReadyFunc(func() bool { return true })
			coreInformerFactory = gardencoreinformers.NewSharedInformerFactory(nil, 0)
			admissionHandler.SetCoreInformerFactory(coreInformerFactory)
		})

		It("should ignore a kind other than shoot", func() {
			project := core.Project{
				ObjectMeta: metav1.ObjectMeta{
					Name: "my-project",
				},
			}
			attrs := admission.NewAttributesRecord(&project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)

			Expect(admissionHandler.Admit(ctx, attrs, nil)).NotTo(HaveOccurred())
		})

		It("should fail when object is not shoot", func() {
			project := core.Project{
				ObjectMeta: metav1.ObjectMeta{
					Name: "my-project",
				},
			}
			attrs := admission.NewAttributesRecord(&project, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)

			err := admissionHandler.Admit(ctx, attrs, nil)
			Expect(err).To(BeBadRequestError())
			Expect(err).To(MatchError("could not convert object to Shoot"))
		})

		It("should fail when old object is not shoot", func() {
			project := core.Project{
				ObjectMeta: metav1.ObjectMeta{
					Name: "my-project",
				},
			}
			attrs := admission.NewAttributesRecord(&shoot, &project, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)

			err := admissionHandler.Admit(ctx, attrs, nil)
			Expect(err).To(BeBadRequestError())
			Expect(err).To(MatchError("could not convert old object to Shoot"))
		})

		Context("reference checks", func() {
			It("should reject because the referenced cloud profile was not found", func() {
				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(BeInternalServerError())
			})

			It("should exit early if CloudProfile is not set", func() {
				shoot.Spec.CloudProfileName = nil
				shoot.Spec.CloudProfile = nil

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)

				err := admissionHandler.Admit(ctx, attrs, nil)
				Expect(err).NotTo(HaveOccurred())
			})

			It("should reject because the referenced seed was not found", func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())

				shoot.Spec.SeedName = new("seed")
				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)

				err := admissionHandler.Admit(ctx, attrs, nil)
				Expect(err).To(BeInternalServerError())
			})

			Context("CloudProfile reference and CloudProfileName", func() {
				It("should fail when both cloudProfileName and cloudProfile are provided for a new shoot", func() {
					shoot.Spec.CloudProfileName = new("profile")
					shoot.Spec.CloudProfile = &core.CloudProfileReference{
						Kind: "CloudProfile",
						Name: "profile",
					}
					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(MatchError(ContainSubstring("new shoot can only specify either cloudProfileName or cloudProfile reference")))
				})
			})
		})

		Context("created-by annotation", func() {
			BeforeEach(func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())
			})

			It("should add the created-by annotation on shoot creation", func() {
				Expect(shoot.Annotations).NotTo(HaveKeyWithValue(v1beta1constants.GardenCreatedBy, userInfo.Name))

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)

				Expect(admissionHandler.Admit(ctx, attrs, nil)).NotTo(HaveOccurred())
				Expect(shoot.Annotations).To(HaveKeyWithValue(v1beta1constants.GardenCreatedBy, userInfo.Name))
			})

			It("should not add the created-by annotation on shoot update", func() {
				oldShoot := shoot.DeepCopy()
				Expect(shoot.Annotations).NotTo(HaveKeyWithValue(v1beta1constants.GardenCreatedBy, userInfo.Name))

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)

				Expect(admissionHandler.Admit(ctx, attrs, nil)).NotTo(HaveOccurred())
				Expect(shoot.Annotations).NotTo(HaveKey(v1beta1constants.GardenCreatedBy))
			})
		})

		Context("shoot maintenance checks", func() {
			var (
				oldShoot           *core.Shoot
				confineEnabled     = true
				specUpdate         = true
				operationFailed    = &core.LastOperation{State: core.LastOperationStateFailed}
				operationSucceeded = &core.LastOperation{State: core.LastOperationStateSucceeded}
			)
			BeforeEach(func() {
				shoot.Spec.Maintenance = &core.Maintenance{}
				shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: true}}
				oldShoot = shoot.DeepCopy()

				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())
			})

			DescribeTable("confine spec roll-out checks",
				func(specChange, oldConfine, confine bool, oldOperation, operation *core.LastOperation, matcher types.GomegaMatcher) {
					oldShoot.Spec.Maintenance.ConfineSpecUpdateRollout = new(oldConfine)
					oldShoot.Status.LastOperation = oldOperation
					shoot.Spec.Maintenance.ConfineSpecUpdateRollout = new(confine)
					shoot.Status.LastOperation = operation
					if specChange {
						shoot.Spec.Kubernetes.KubeControllerManager = &core.KubeControllerManagerConfig{
							NodeMonitorGracePeriod: &metav1.Duration{Duration: 100 * time.Second},
						}
					}

					attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())

					Expect(shoot.Annotations).To(matcher)
				},
				Entry(
					"should add annotation for failed shoot",
					specUpdate, confineEnabled, confineEnabled, operationFailed, operationFailed,
					HaveKeyWithValue(v1beta1constants.FailedShootNeedsRetryOperation, "true"),
				),
				Entry(
					"should not add annotation for failed shoot because of missing spec change",
					!specUpdate, confineEnabled, confineEnabled, operationFailed, operationFailed,
					Not(HaveKey(v1beta1constants.FailedShootNeedsRetryOperation)),
				),
				Entry(
					"should not add annotation for succeeded shoot",
					specUpdate, confineEnabled, confineEnabled, operationFailed, operationSucceeded,
					Not(HaveKey(v1beta1constants.FailedShootNeedsRetryOperation)),
				),
				Entry(
					"should not add annotation for shoot w/o confine spec roll-out enabled",
					specUpdate, confineEnabled, !confineEnabled, operationFailed, operationFailed,
					Not(HaveKey(v1beta1constants.FailedShootNeedsRetryOperation)),
				),
				Entry(
					"should not add annotation for shoot w/o last operation",
					specUpdate, confineEnabled, confineEnabled, nil, nil,
					Not(HaveKey(v1beta1constants.FailedShootNeedsRetryOperation)),
				),
			)
		})

		Context("default maintenance window", func() {
			BeforeEach(func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())
			})

			DescribeTable("should default maintenance auto rotation settings on create",
				func(maintenance *core.Maintenance, shouldDefault bool) {
					expectedMaintenance := maintenance.DeepCopy()
					shoot.Spec.Maintenance = maintenance

					if shouldDefault {
						expectedMaintenance = &core.Maintenance{
							AutoRotation: &core.MaintenanceAutoRotation{
								Credentials: &core.MaintenanceCredentialsAutoRotation{
									ETCDEncryptionKey: &core.MaintenanceRotationConfig{
										RotationPeriod: &metav1.Duration{Duration: 28 * 24 * time.Hour},
									},
								},
							},
						}
					}

					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())

					Expect(shoot.Spec.Maintenance).To(Equal(expectedMaintenance))
				},
				Entry("should default all fields when maintenance is nil", nil, true),
				Entry("should default all fields when maintenance is empty", &core.Maintenance{}, true),
				Entry("should default ETCDEncryptionKey when Credentials is nil",
					&core.Maintenance{
						AutoRotation: &core.MaintenanceAutoRotation{},
					}, true,
				),
				Entry("should not override existing ETCDEncryptionKey configuration",
					&core.Maintenance{
						AutoRotation: &core.MaintenanceAutoRotation{
							Credentials: &core.MaintenanceCredentialsAutoRotation{
								ETCDEncryptionKey: &core.MaintenanceRotationConfig{
									RotationPeriod: &metav1.Duration{Duration: 14 * 24 * time.Hour},
								},
							},
						},
					}, false,
				),
			)

			It("should not modify maintenance settings on update", func() {
				oldShoot := shoot.DeepCopy()
				shoot.Spec.Maintenance = nil

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
				Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())

				Expect(shoot.Spec.Maintenance).To(BeNil())
			})
		})

		Context("networking settings", func() {
			var (
				podsCIDR     = "100.96.0.0/11"
				servicesCIDR = "100.64.0.0/13"
			)

			BeforeEach(func() {
				seed.Spec.Networks.ShootDefaults = &gardencorev1beta1.ShootNetworks{
					Pods:     &podsCIDR,
					Services: &servicesCIDR,
				}
				shoot.Spec.SeedName = new(seed.Name)
				shoot.Spec.Networking = &core.Networking{
					Pods:       nil,
					Services:   nil,
					IPFamilies: []core.IPFamily{core.IPFamilyIPv4},
				}

				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())
			})

			It("should not default shoot networks if shoot .spec.seedName is nil", func() {
				shoot.Spec.SeedName = nil

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).NotTo(HaveOccurred())
				Expect(shoot.Spec.Networking.Pods).To(BeNil())
				Expect(shoot.Spec.Networking.Services).To(BeNil())
			})

			It("should not default shoot networks if seed .spec.networks.shootDefaults is empty", func() {
				seed.Spec.Networks.ShootDefaults = &gardencorev1beta1.ShootNetworks{}

				Expect(coreInformerFactory.Core().V1beta1().Seeds().Informer().GetStore().Add(&seed)).To(Succeed())

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).NotTo(HaveOccurred())
				Expect(shoot.Spec.Networking.Pods).To(BeNil())
				Expect(shoot.Spec.Networking.Services).To(BeNil())
			})

			It("should skip pod network defaulting but default service network for workerless shoots", func() {
				shoot.Spec.Provider.Workers = nil

				Expect(coreInformerFactory.Core().V1beta1().Seeds().Informer().GetStore().Add(&seed)).To(Succeed())

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).NotTo(HaveOccurred())
				Expect(shoot.Spec.Networking.Pods).To(BeNil())
				Expect(shoot.Spec.Networking.Services).To(Equal(&servicesCIDR))
			})

			It("should generate ULA services CIDR for workerless IPv6 shoots without seed defaults", func() {
				shoot.Spec.Provider.Workers = nil
				shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}
				Expect(coreInformerFactory.Core().V1beta1().Seeds().Informer().GetStore().Add(&seed)).To(Succeed())

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).NotTo(HaveOccurred())
				Expect(shoot.Spec.Networking.Pods).To(BeNil())

				Expect(shoot.Spec.Networking.Services).NotTo(BeNil())
				servicesCIDR := *shoot.Spec.Networking.Services
				_, ipNet, parseErr := net.ParseCIDR(servicesCIDR)
				Expect(parseErr).NotTo(HaveOccurred(), "Generated services CIDR should be valid")
				Expect(ipNet.IP.To16()).NotTo(BeNil(), "Generated services CIDR should be IPv6")
				Expect(ipNet.IP[0]).To(Equal(byte(0xfd)), "Generated services CIDR should be in ULA range (fd00::/8)")
				Expect(shoot.Spec.Networking.Services).To(Equal(&servicesCIDR))
			})

			It("should use seed defaults for workerless IPv6 shoots when available", func() {
				servicesCIDR := "2001:db8:10::/112"
				seed.Spec.Networks.ShootDefaults.Services = new(servicesCIDR)
				shoot.Spec.Provider.Workers = nil
				shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}
				Expect(coreInformerFactory.Core().V1beta1().Seeds().Informer().GetStore().Add(&seed)).To(Succeed())

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).NotTo(HaveOccurred())
				Expect(shoot.Spec.Networking.Pods).To(BeNil())

				Expect(shoot.Spec.Networking.Services).NotTo(BeNil())
				Expect(shoot.Spec.Networking.Services).To(Equal(&servicesCIDR))
			})

			It("should not default shoot networks if shoot IP family does not match seed .spec.networks.shootDefaults", func() {
				shoot.Spec.Networking.IPFamilies = []core.IPFamily{core.IPFamilyIPv6}

				Expect(coreInformerFactory.Core().V1beta1().Seeds().Informer().GetStore().Add(&seed)).To(Succeed())

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).NotTo(HaveOccurred())
				Expect(shoot.Spec.Networking.Pods).To(BeNil())
				Expect(shoot.Spec.Networking.Services).To(BeNil())
			})

			It("should default shoot networks if all conditions are met", func() {
				Expect(coreInformerFactory.Core().V1beta1().Seeds().Informer().GetStore().Add(&seed)).To(Succeed())

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).NotTo(HaveOccurred())
				Expect(shoot.Spec.Networking.Pods).To(Equal(&podsCIDR))
				Expect(shoot.Spec.Networking.Services).To(Equal(&servicesCIDR))
			})
		})

		Context("kubernetes version", func() {
			BeforeEach(func() {
				cloudProfile.Spec.Kubernetes.Versions = []gardencorev1beta1.ExpirableVersion{
					{
						Version:   "1.29.0",
						Lifecycle: unavailableLifecycle,
					},
					{
						Version:        "1.28.0",
						Classification: new(gardencorev1beta1.ClassificationPreview),
					},
					{Version: "1.27.3"},
					{Version: "1.27.2"},
					{
						Version:        "1.26.8",
						Classification: new(gardencorev1beta1.ClassificationDeprecated),
						ExpirationDate: &metav1.Time{Time: metav1.Now().Add(time.Second * -1000)},
					},
					{Version: "1.26.7"},
					{Version: "1.26.6"},
					{Version: "1.25.11"},
					{
						Version:        "1.24.12",
						Classification: new(gardencorev1beta1.ClassificationDeprecated),
						ExpirationDate: &metav1.Time{Time: metav1.Now().Add(time.Second * -1000)},
					},
				}

				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())
			})

			It("should throw an error because of an invalid major version", func() {
				shoot.Spec.Kubernetes.Version = "foo"

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(MatchError(ContainSubstring("must be a semantic version")))
			})

			It("should throw an error because of an invalid minor version", func() {
				shoot.Spec.Kubernetes.Version = "1.bar"

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(MatchError(ContainSubstring("must be a semantic version")))
			})

			It("should default a kubernetes version to latest major.minor.patch version", func() {
				shoot.Spec.Kubernetes.Version = ""

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(shoot.Spec.Kubernetes.Version).To(Equal("1.27.3"))
			})

			It("should default a major kubernetes version to latest minor.patch version", func() {
				shoot.Spec.Kubernetes.Version = "1"

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(shoot.Spec.Kubernetes.Version).To(Equal("1.27.3"))
			})

			It("should default a major.minor kubernetes version to latest patch version", func() {
				shoot.Spec.Kubernetes.Version = "1.26"

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(shoot.Spec.Kubernetes.Version).To(Equal("1.26.7"))
			})

			It("should reject defaulting a major.minor kubernetes version if there is no higher non-preview version available for defaulting", func() {
				shoot.Spec.Kubernetes.Version = "1.24"

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(MatchError(ContainSubstring("couldn't find a suitable version for 1.24")))
			})

			It("should reject defaulting a major.minor kubernetes version if only an unavailable version exists for that minor", func() {
				shoot.Spec.Kubernetes.Version = "1.29"

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(MatchError(ContainSubstring("couldn't find a suitable version for 1.29")))
			})

			It("should be able to explicitly pick preview versions", func() {
				shoot.Spec.Kubernetes.Version = "1.28.0"

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
			})

			It("should reject: default only exactly matching minor kubernetes version", func() {
				shoot.Spec.Kubernetes.Version = "1.2"

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(MatchError(ContainSubstring("couldn't find a suitable version for 1.2")))
			})

			Context("worker kubernetes version", func() {
				It("should not choose the default kubernetes version if version is not specified", func() {
					shoot.Spec.Kubernetes.Version = "1.26"
					shoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{}

					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(shoot.Spec.Provider.Workers[0].Kubernetes.Version).To(BeNil())
				})

				It("should choose the default kubernetes version if only major.minor is given in a worker group", func() {
					shoot.Spec.Kubernetes.Version = "1.26"
					shoot.Spec.Provider.Workers[0].Kubernetes = &core.WorkerKubernetes{Version: new("1.26")}

					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(*shoot.Spec.Provider.Workers[0].Kubernetes.Version).To(Equal("1.26.7"))
				})
			})
		})

		Context("worker architecture defaulting", func() {
			BeforeEach(func() {
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())
			})

			It("should not change architecture if it is already set", func() {
				shoot.Spec.Provider.Workers[0].Machine.Architecture = new(v1beta1constants.ArchitectureARM64)

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())
				Expect(shoot.Spec.Provider.Workers[0].Machine.Architecture).To(Equal(new(v1beta1constants.ArchitectureARM64)))
			})

			It("should infer architecture from machine type when architecture is nil and machine type supports exactly one architecture", func() {
				shoot.Spec.Provider.Workers[0].Machine.Architecture = nil
				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())
				Expect(shoot.Spec.Provider.Workers[0].Machine.Architecture).To(Equal(new(v1beta1constants.ArchitectureAMD64)))
			})

			It("should infer arm64 architecture for an arm64-only machine type when architecture is nil", func() {
				cloudProfile.Spec.MachineTypes = append(cloudProfile.Spec.MachineTypes, gardencorev1beta1.MachineType{
					Name:         "arm64-only-type",
					CPU:          resource.MustParse("2"),
					GPU:          resource.MustParse("0"),
					Memory:       resource.MustParse("8Gi"),
					Architecture: new(v1beta1constants.ArchitectureARM64),
					Usable:       new(true),
					Capabilities: gardencorev1beta1.Capabilities{
						"architecture": []string{v1beta1constants.ArchitectureARM64},
					},
				})
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Update(&cloudProfile)).To(Succeed())

				shoot.Spec.Provider.Workers[0].Machine.Type = "arm64-only-type"
				shoot.Spec.Provider.Workers[0].Machine.Architecture = nil

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())
				Expect(shoot.Spec.Provider.Workers[0].Machine.Architecture).To(Equal(new(v1beta1constants.ArchitectureARM64)))
			})

			It("should default to amd64 when machine type is not found in cloud profile and architecture is nil", func() {
				shoot.Spec.Provider.Workers[0].Machine.Type = "unknown-machine-type"
				shoot.Spec.Provider.Workers[0].Machine.Architecture = nil

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())
				Expect(shoot.Spec.Provider.Workers[0].Machine.Architecture).To(Equal(new(v1beta1constants.ArchitectureAMD64)))
			})

			It("should default to amd64 when machine type supports multiple architectures and architecture is nil", func() {
				cloudProfile.Spec.MachineTypes = append(cloudProfile.Spec.MachineTypes, gardencorev1beta1.MachineType{
					Name:   "multi-arch-type",
					CPU:    resource.MustParse("2"),
					GPU:    resource.MustParse("0"),
					Memory: resource.MustParse("8Gi"),
					Usable: new(true),
					Capabilities: gardencorev1beta1.Capabilities{
						"architecture": []string{v1beta1constants.ArchitectureAMD64, v1beta1constants.ArchitectureARM64},
					},
				})
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Update(&cloudProfile)).To(Succeed())

				shoot.Spec.Provider.Workers[0].Machine.Type = "multi-arch-type"
				shoot.Spec.Provider.Workers[0].Machine.Architecture = nil

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())
				Expect(shoot.Spec.Provider.Workers[0].Machine.Architecture).To(Equal(new(v1beta1constants.ArchitectureAMD64)))
			})

			It("should infer arm64 from legacy Architecture field when no capabilities are defined", func() {
				cloudProfile.Spec.MachineTypes = append(cloudProfile.Spec.MachineTypes, gardencorev1beta1.MachineType{
					Name:         "arm64-legacy-type",
					CPU:          resource.MustParse("2"),
					GPU:          resource.MustParse("0"),
					Memory:       resource.MustParse("8Gi"),
					Architecture: new(v1beta1constants.ArchitectureARM64),
					Usable:       new(true),
				})
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Update(&cloudProfile)).To(Succeed())

				shoot.Spec.Provider.Workers[0].Machine.Type = "arm64-legacy-type"
				shoot.Spec.Provider.Workers[0].Machine.Architecture = nil

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())
				Expect(shoot.Spec.Provider.Workers[0].Machine.Architecture).To(Equal(new(v1beta1constants.ArchitectureARM64)))
			})

			It("should default to amd64 when no capabilities and no legacy Architecture field are defined on the machine type", func() {
				cloudProfile.Spec.MachineTypes = append(cloudProfile.Spec.MachineTypes, gardencorev1beta1.MachineType{
					Name:   "no-arch-type",
					CPU:    resource.MustParse("2"),
					GPU:    resource.MustParse("0"),
					Memory: resource.MustParse("8Gi"),
					Usable: new(true),
				})
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Update(&cloudProfile)).To(Succeed())

				shoot.Spec.Provider.Workers[0].Machine.Type = "no-arch-type"
				shoot.Spec.Provider.Workers[0].Machine.Architecture = nil

				attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())
				Expect(shoot.Spec.Provider.Workers[0].Machine.Architecture).To(Equal(new(v1beta1constants.ArchitectureAMD64)))
			})
		})

		DescribeTableSubtree("machine image", func(isCapabilityCloudProfile bool) {
			var (
				classificationPreview = gardencorev1beta1.ClassificationPreview

				imageName1 = validMachineImageName
				imageName2 = "other-image"

				expiredVersion                                  = "1.1.1"
				expiringVersion                                 = "1.2.1"
				nonExpiredVersion                               = "2.0.0"
				latestNonExpiredVersionThatSupportsCapabilities = "2.0.1"
				latestNonExpiredVersion                         = "2.1.0"
				previewVersion                                  = "3.0.0"
				unavailableVersion                              = "4.0.0"

				cloudProfileMachineImages []gardencorev1beta1.MachineImage
			)

			BeforeEach(func() {
				machineCapabilities := []gardencorev1beta1.CapabilityDefinition{
					{Name: "architecture", Values: []string{v1beta1constants.ArchitectureAMD64}},
					{Name: "someCapability", Values: []string{"value1", "value2"}},
				}
				cloudProfileMachineImages = []gardencorev1beta1.MachineImage{
					{
						Name: validMachineImageName,
						Versions: []gardencorev1beta1.MachineImageVersion{
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version:        previewVersion,
									Classification: &classificationPreview,
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version: latestNonExpiredVersion,
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{
										Capabilities: gardencorev1beta1.Capabilities{
											"architecture":   []string{v1beta1constants.ArchitectureAMD64},
											"someCapability": []string{"value1"},
										},
									},
									{
										Capabilities: gardencorev1beta1.Capabilities{
											"architecture":   []string{v1beta1constants.ArchitectureARM64},
											"someCapability": []string{"value1"},
										},
									},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version: latestNonExpiredVersionThatSupportsCapabilities,
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version: nonExpiredVersion,
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version:        expiringVersion,
									ExpirationDate: &metav1.Time{Time: metav1.Now().Add(time.Second * 1000)},
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version:        expiredVersion,
									ExpirationDate: &metav1.Time{Time: metav1.Now().Add(time.Second * -1000)},
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version:   unavailableVersion,
									Lifecycle: unavailableLifecycle,
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
						},
					},
					{
						Name: imageName2,
						Versions: []gardencorev1beta1.MachineImageVersion{
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version:        previewVersion,
									Classification: &classificationPreview,
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version: latestNonExpiredVersion,
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{
										Capabilities: gardencorev1beta1.Capabilities{
											"architecture":   []string{v1beta1constants.ArchitectureARM64},
											"someCapability": []string{"value1"},
										},
									},
									{
										Capabilities: gardencorev1beta1.Capabilities{
											"architecture":   []string{v1beta1constants.ArchitectureAMD64},
											"someCapability": []string{"value1"},
										},
									},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version: latestNonExpiredVersionThatSupportsCapabilities,
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version: nonExpiredVersion,
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version:        expiringVersion,
									ExpirationDate: &metav1.Time{Time: metav1.Now().Add(time.Second * 1000)},
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
							{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{
									Version:        expiredVersion,
									ExpirationDate: &metav1.Time{Time: metav1.Now().Add(time.Second * -1000)},
								},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								},
							},
						},
					},
				}

				if !isCapabilityCloudProfile {
					machineCapabilities = nil
					cloudProfileMachineImages = []gardencorev1beta1.MachineImage{
						{
							Name: validMachineImageName,
							Versions: []gardencorev1beta1.MachineImageVersion{
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version:        previewVersion,
										Classification: &classificationPreview,
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: latestNonExpiredVersion,
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: nonExpiredVersion,
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: latestNonExpiredVersionThatSupportsCapabilities,
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version:        expiringVersion,
										ExpirationDate: &metav1.Time{Time: metav1.Now().Add(time.Second * 1000)},
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version:        expiredVersion,
										ExpirationDate: &metav1.Time{Time: metav1.Now().Add(time.Second * -1000)},
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version:   unavailableVersion,
										Lifecycle: unavailableLifecycle,
									},
									Architectures: []string{"amd64", "arm64"},
								},
							},
						},
						{
							Name: imageName2,
							Versions: []gardencorev1beta1.MachineImageVersion{
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version:        previewVersion,
										Classification: &classificationPreview,
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: latestNonExpiredVersion,
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: nonExpiredVersion,
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: latestNonExpiredVersionThatSupportsCapabilities,
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version:        expiringVersion,
										ExpirationDate: &metav1.Time{Time: metav1.Now().Add(time.Second * 1000)},
									},
									Architectures: []string{"amd64", "arm64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version:        expiredVersion,
										ExpirationDate: &metav1.Time{Time: metav1.Now().Add(time.Second * -1000)},
									},
									Architectures: []string{"amd64", "arm64"},
								},
							},
						},
					}
				}

				cloudProfile.Spec.MachineCapabilities = machineCapabilities
				cloudProfile.Spec.MachineImages = cloudProfileMachineImages
			})

			Context("create Shoot", func() {
				BeforeEach(func() {
					shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, core.Worker{
						Name: "worker-name-1",
						Machine: core.Machine{
							Type: "machine-type-3",
							Image: &core.ShootMachineImage{
								Name: validMachineImageName,
							},
							Architecture: new("arm64"),
						},
						Minimum: 1,
						Maximum: 1,
						Zones:   []string{"europe-a"},
					})

					Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())
				})

				It("should reject due to an invalid machine image (not present in cloudprofile)", func() {
					shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name:    "not-supported",
						Version: "not-supported",
					}

					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(BeForbiddenError())
					Expect(err.Error()).To(ContainSubstring("image is not supported"))
				})

				It("should reject due to an invalid machine image (version unset)", func() {
					shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name: "not-supported",
					}

					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("spec.provider.workers[0]: Invalid value: %q: image is not supported", "not-supported"))
				})

				It("should default version to latest supported non-preview version as shoot does not specify one", func() {
					expectedImageVersion := latestNonExpiredVersionThatSupportsCapabilities
					if !isCapabilityCloudProfile {
						expectedImageVersion = latestNonExpiredVersion
					}
					shoot.Spec.Provider.Workers[0].Machine.Image = nil
					shoot.Spec.Provider.Workers[1].Machine.Image = nil

					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(shoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName1,
						Version: expectedImageVersion,
					}))
					Expect(shoot.Spec.Provider.Workers[1].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName1,
						Version: latestNonExpiredVersion,
					}))
				})

				It("should skip the first machine image if it only has unavailable versions and default to the next active machine image", func() {
					expectedImageVersion := latestNonExpiredVersionThatSupportsCapabilities
					if !isCapabilityCloudProfile {
						expectedImageVersion = latestNonExpiredVersion
					}
					lastIdx := len(cloudProfile.Spec.MachineImages[0].Versions) - 1
					cloudProfile.Spec.MachineImages[0].Versions = []gardencorev1beta1.MachineImageVersion{cloudProfile.Spec.MachineImages[0].Versions[lastIdx]}
					Expect(cloudProfile.Spec.MachineImages[0].Versions[0].Version).To(Equal(unavailableVersion))
					Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Update(&cloudProfile)).To(Succeed())

					shoot.Spec.Provider.Workers[0].Machine.Image = nil
					shoot.Spec.Provider.Workers[1].Machine.Image = nil

					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(shoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName2,
						Version: expectedImageVersion,
					}))
					Expect(shoot.Spec.Provider.Workers[1].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName2,
						Version: latestNonExpiredVersion,
					}))
				})

				It("should default version to latest supported non-preview version as shoot only specifies name", func() {
					expectedImageVersion := latestNonExpiredVersionThatSupportsCapabilities
					if !isCapabilityCloudProfile {
						expectedImageVersion = latestNonExpiredVersion
					}
					shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name: imageName1,
					}
					shoot.Spec.Provider.Workers[1].Machine.Image = &core.ShootMachineImage{
						Name: imageName1,
					}

					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(shoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName1,
						Version: expectedImageVersion,
					}))
					Expect(shoot.Spec.Provider.Workers[1].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName1,
						Version: latestNonExpiredVersion,
					}))
				})

				Context("default machine image version", func() {
					var (
						suffixedVersion = "2.1.1-suffixed"
					)

					BeforeEach(func() {
						cloudProfile.Spec.MachineImages[0].Versions = append(cloudProfile.Spec.MachineImages[0].Versions,
							gardencorev1beta1.MachineImageVersion{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: suffixedVersion},
								CapabilityFlavors: []gardencorev1beta1.MachineImageFlavor{
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureAMD64}}},
									{Capabilities: gardencorev1beta1.Capabilities{"architecture": []string{v1beta1constants.ArchitectureARM64}}},
								}},
						)

						if !isCapabilityCloudProfile {
							cloudProfile.Spec.MachineImages[0].Versions = append(cloudProfile.Spec.MachineImages[0].Versions,
								gardencorev1beta1.MachineImageVersion{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: suffixedVersion},
									Architectures:    []string{"amd64", "arm64"},
								},
							)
						}
					})

					It("should throw an error because of an invalid major version", func() {
						shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
							Name:    imageName1,
							Version: "foo",
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(MatchError(ContainSubstring("must be a semantic version")))
					})

					It("should throw an error because of an invalid minor version", func() {
						shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
							Name:    imageName1,
							Version: "1.bar",
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(MatchError(ContainSubstring("must be a semantic version")))
					})

					It("should default a machine image version to latest major.minor.patch version", func() {
						shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
							Name: imageName1,
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(Not(HaveOccurred()))
						Expect(shoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal(suffixedVersion))
					})

					It("should default a major machine image version to latest minor.patch version", func() {
						shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
							Name:    imageName1,
							Version: "1",
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(Not(HaveOccurred()))
						Expect(shoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal(expiringVersion))
					})

					It("should default a major.minor machine image version to latest supported patch version", func() {
						shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
							Name:    imageName1,
							Version: "2.0",
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(Not(HaveOccurred()))
						Expect(shoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal(latestNonExpiredVersionThatSupportsCapabilities))
					})

					It("should reject defaulting a major.minor machine image version if there is no higher non-preview version available for defaulting", func() {
						shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
							Name:    imageName1,
							Version: "3",
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(MatchError(ContainSubstring("failed to determine latest machine image from cloud profile")))
					})

					It("should reject defaulting a major machine image version if only an unavailable version exists for that major", func() {
						shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
							Name:    imageName1,
							Version: "4",
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(MatchError(ContainSubstring("failed to determine latest machine image from cloud profile")))
					})

					It("should be able to explicitly pick preview versions", func() {
						shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
							Name:    imageName1,
							Version: "3.0.0",
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(Not(HaveOccurred()))
						Expect(shoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal(previewVersion))
					})

					It("should reject: default only exactly matching minor machine image version", func() {
						shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
							Name:    imageName1,
							Version: "1.0",
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(MatchError(ContainSubstring("failed to determine latest machine image from cloud profile")))
					})

					It("should reject defaulting a machine image version for worker pool with inplace update strategy if there is no machine image available in the cloud profile supporting inplace update", func() {
						shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
							Name: imageName1,
						}
						shoot.Spec.Provider.Workers[0].UpdateStrategy = new(core.AutoInPlaceUpdate)

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(MatchError(ContainSubstring("failed to determine latest machine image from cloud profile")))
					})

					It("should not default a machine image if shorthand version is explicitly contained in the cloud profile", func() {
						cloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
							{
								Name: validMachineImageName,
								Versions: []gardencorev1beta1.MachineImageVersion{
									{
										ExpirableVersion: gardencorev1beta1.ExpirableVersion{
											Version: "24.0",
										},
										Architectures: []string{"amd64"},
									},
									{
										ExpirableVersion: gardencorev1beta1.ExpirableVersion{
											Version: "24.0.20260101",
										},
										Architectures: []string{"amd64"},
									},
								},
							},
						}

						shoot.Spec.Provider.Workers = []core.Worker{
							{
								Machine: core.Machine{
									Type: "machine-type-1",
									Image: &core.ShootMachineImage{
										Name:    validMachineImageName,
										Version: "24.0",
									},
									Architecture: new("amd64"),
								},
							},
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(Not(HaveOccurred()))
						Expect(shoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal("24.0"))
					})

					It("should default a machine image to the longer version if also a shorthand version is defined in the cloud profile", func() {
						cloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
							{
								Name: validMachineImageName,
								Versions: []gardencorev1beta1.MachineImageVersion{
									{
										ExpirableVersion: gardencorev1beta1.ExpirableVersion{
											Version: "24.0",
										},
										Architectures: []string{"amd64"},
									},
									{
										ExpirableVersion: gardencorev1beta1.ExpirableVersion{
											Version: "24.0.20260101",
										},
										Architectures: []string{"amd64"},
									},
								},
							},
						}
						shoot.Spec.Provider.Workers = []core.Worker{
							{
								Machine: core.Machine{
									Type: "machine-type-1",
									Image: &core.ShootMachineImage{
										Name:    validMachineImageName,
										Version: "24",
									},
									Architecture: new("amd64"),
								},
							},
						}
						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)
						Expect(err).To(Not(HaveOccurred()))
						Expect(shoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal("24.0.20260101"))
					})

					It("should default a machine image to the longer version if also a shorthand version is defined in the cloud profile", func() {
						cloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
							{
								Name: validMachineImageName,
								Versions: []gardencorev1beta1.MachineImageVersion{
									{
										ExpirableVersion: gardencorev1beta1.ExpirableVersion{
											Version: "24.0",
										},
										Architectures: []string{"amd64"},
									},
									{
										ExpirableVersion: gardencorev1beta1.ExpirableVersion{
											Version: "24.1",
										},
										Architectures: []string{"amd64"},
									},
								},
							},
						}

						shoot.Spec.Provider.Workers = []core.Worker{
							{
								Machine: core.Machine{
									Type: "machine-type-1",
									Image: &core.ShootMachineImage{
										Name:    validMachineImageName,
										Version: "24",
									},
									Architecture: new("amd64"),
								},
							},
						}

						attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(Not(HaveOccurred()))
						Expect(shoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal("24.1"))
					})
				})

				It("should not default machine image version for self-hosted shoot without managed infrastructure", func() {
					shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name: imageName1,
					}
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}

					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(shoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name: imageName1,
					}))
				})

				It("should default machine image version for self-hosted shoot that has managed infrastructure", func() {
					expectedImageVersion := latestNonExpiredVersionThatSupportsCapabilities
					if !isCapabilityCloudProfile {
						expectedImageVersion = latestNonExpiredVersion
					}
					shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name: imageName1,
					}
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					shoot.Spec.CredentialsBindingName = new("binding")

					attrs := admission.NewAttributesRecord(&shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(shoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName1,
						Version: expectedImageVersion,
					}))
				})
			})

			Context("update Shoot", func() {
				BeforeEach(func() {
					shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name:    imageName1,
						Version: nonExpiredVersion,
					}
					shoot.Spec.Provider.Workers[0].Machine.Architecture = new("amd64")

					Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())
				})

				It("should keep machine image of the old shoot (unset in new shoot)", func() {
					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Image = nil

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(shoot.Spec.Provider.Workers[0].Machine.Image))
				})

				It("should keep machine image of the old shoot (version unset in new shoot)", func() {
					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name: imageName1,
					}
					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(shoot.Spec.Provider.Workers[0].Machine.Image))
				})

				It("should use updated machine image version as specified", func() {
					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name:    imageName1,
						Version: latestNonExpiredVersionThatSupportsCapabilities,
					}

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName1,
						Version: latestNonExpiredVersionThatSupportsCapabilities,
					}))
				})

				It("should use updated machine image providerConfig even if name and version are unchanged", func() {
					shoot.Spec.Provider.Workers[0].Machine.Image.ProviderConfig = &runtime.RawExtension{Raw: []byte(`{"foo":"old-value"}`)}

					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Image.ProviderConfig = &runtime.RawExtension{Raw: []byte(`{"foo":"new-value"}`)}

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:           imageName1,
						Version:        nonExpiredVersion,
						ProviderConfig: &runtime.RawExtension{Raw: []byte(`{"foo":"new-value"}`)},
					}))
				})

				It("should default a version prefix of an existing worker pool to the latest supported non-preview version", func() {
					expectedImageVersion := latestNonExpiredVersionThatSupportsCapabilities
					if !isCapabilityCloudProfile {
						expectedImageVersion = latestNonExpiredVersion
					}
					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name:    imageName1,
						Version: "2",
					}

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal(expectedImageVersion))
				})

				It("should default a version prefix of a new image of an existing worker pool to the latest supported non-preview version", func() {
					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name:    imageName2,
						Version: "2.0",
					}

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal(latestNonExpiredVersionThatSupportsCapabilities))
				})

				It("should default version of new worker pool to latest supported non-preview version", func() {
					expectedImageVersion := latestNonExpiredVersionThatSupportsCapabilities
					if !isCapabilityCloudProfile {
						expectedImageVersion = latestNonExpiredVersion
					}
					newShoot := shoot.DeepCopy()
					newWorker := newShoot.Spec.Provider.Workers[0].DeepCopy()
					newWorker2 := newShoot.Spec.Provider.Workers[0].DeepCopy()
					newWorker.Name = "second-worker"
					newWorker2.Name = "third-worker"
					newWorker.Machine.Image = nil
					newWorker2.Machine.Image = nil
					newWorker2.Machine.Type = "machine-type-3"
					newWorker2.Machine.Architecture = new("arm64")
					newShoot.Spec.Provider.Workers = append(newShoot.Spec.Provider.Workers, *newWorker, *newWorker2)

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), newShoot.Namespace, newShoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0]).To(Equal(shoot.Spec.Provider.Workers[0]))
					Expect(newShoot.Spec.Provider.Workers[1].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName1,
						Version: expectedImageVersion,
					}))
					Expect(newShoot.Spec.Provider.Workers[2].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName1,
						Version: latestNonExpiredVersion,
					}))
				})

				It("should default version of new worker pool to latest supported non-preview version (version unset)", func() {
					expectedImageVersion := latestNonExpiredVersionThatSupportsCapabilities
					if !isCapabilityCloudProfile {
						expectedImageVersion = latestNonExpiredVersion
					}

					newShoot := shoot.DeepCopy()
					newWorker := newShoot.Spec.Provider.Workers[0].DeepCopy()
					newWorker2 := newShoot.Spec.Provider.Workers[0].DeepCopy()
					newWorker.Name = "second-worker"
					newWorker2.Name = "third-worker"
					newWorker2.Machine.Type = "machine-type-3"
					newWorker2.Machine.Architecture = new("arm64")
					newWorker.Machine.Image = &core.ShootMachineImage{
						Name: imageName2,
					}
					newWorker2.Machine.Image = &core.ShootMachineImage{
						Name: imageName2,
					}
					newShoot.Spec.Provider.Workers = append(newShoot.Spec.Provider.Workers, *newWorker, *newWorker2)

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), newShoot.Namespace, newShoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0]).To(Equal(shoot.Spec.Provider.Workers[0]))
					Expect(newShoot.Spec.Provider.Workers[1].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName2,
						Version: expectedImageVersion,
					}))
					Expect(newShoot.Spec.Provider.Workers[2].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName2,
						Version: latestNonExpiredVersion,
					}))
				})

				It("should default version of worker pool to latest supported non-preview version when machine architecture is changed", func() {
					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Type = "machine-type-3"
					newShoot.Spec.Provider.Workers[0].Machine.Image = nil
					newShoot.Spec.Provider.Workers[0].Machine.Architecture = new("arm64")

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), newShoot.Namespace, newShoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName1,
						Version: nonExpiredVersion,
					}))
				})

				It("should use version of new worker pool as specified", func() {
					newShoot := shoot.DeepCopy()
					newWorker := newShoot.Spec.Provider.Workers[0].DeepCopy()
					newWorker.Name = "second-worker"
					newWorker.Machine.Image = &core.ShootMachineImage{
						Name:    imageName2,
						Version: nonExpiredVersion,
					}
					newShoot.Spec.Provider.Workers = append(newShoot.Spec.Provider.Workers, *newWorker)

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), newShoot.Namespace, newShoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0]).To(Equal(shoot.Spec.Provider.Workers[0]))
					Expect(newShoot.Spec.Provider.Workers[1].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName2,
						Version: nonExpiredVersion,
					}))
				})

				It("should default version of new image to latest supported non-preview version (version unset)", func() {
					expectedImageVersion := latestNonExpiredVersionThatSupportsCapabilities
					if !isCapabilityCloudProfile {
						expectedImageVersion = latestNonExpiredVersion
					}

					shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name:    imageName1,
						Version: latestNonExpiredVersionThatSupportsCapabilities,
					}

					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name: imageName2,
					}

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), newShoot.Namespace, newShoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName2,
						Version: expectedImageVersion,
					}))
				})

				It("should use version of new image as specified", func() {
					shoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name:    imageName1,
						Version: latestNonExpiredVersionThatSupportsCapabilities,
					}

					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name:    imageName2,
						Version: latestNonExpiredVersionThatSupportsCapabilities,
					}

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), newShoot.Namespace, newShoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName2,
						Version: latestNonExpiredVersionThatSupportsCapabilities,
					}))
				})

				It("should not change the machine image if shorthand version is explicitly contained in the cloud profile", func() {
					cloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
						{
							Name: validMachineImageName,
							Versions: []gardencorev1beta1.MachineImageVersion{
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: "24.0",
									},
									Architectures: []string{"amd64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: "24.0.20260101",
									},
									Architectures: []string{"amd64"},
								},
							},
						},
					}

					shoot.Spec.Provider.Workers = []core.Worker{
						{
							Machine: core.Machine{
								Type: "machine-type-1",
								Image: &core.ShootMachineImage{
									Name:    validMachineImageName,
									Version: "24.0",
								},
								Architecture: new("amd64"),
							},
						},
					}

					newShoot := shoot.DeepCopy()
					newShoot.Annotations = map[string]string{ // it requires at least some change in the shoot spec to run through the whole validator code
						"a": "b",
					}

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), newShoot.Namespace, newShoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal("24.0"))
				})

				It("should allow updating to a machine image with shorthand version if it is explicitly contained in the cloud profile", func() {
					cloudProfile.Spec.MachineImages = []gardencorev1beta1.MachineImage{
						{
							Name: validMachineImageName,
							Versions: []gardencorev1beta1.MachineImageVersion{
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: "24.0",
									},
									Architectures: []string{"amd64"},
								},
								{
									ExpirableVersion: gardencorev1beta1.ExpirableVersion{
										Version: "24.0.20260101",
									},
									Architectures: []string{"amd64"},
								},
							},
						},
					}

					shoot.Spec.Provider.Workers = []core.Worker{
						{
							Machine: core.Machine{
								Type: "machine-type-1",
								Image: &core.ShootMachineImage{
									Name:    validMachineImageName,
									Version: "24.0.20260101",
								},
								Architecture: new("amd64"),
							},
						},
					}

					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Image.Version = "24.0"

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), newShoot.Namespace, newShoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image.Version).To(Equal("24.0"))
				})

				It("should not default machine image version for self-hosted shoot without managed infrastructure", func() {
					newShoot := shoot.DeepCopy()
					newShoot.Spec.Provider.Workers[0].Machine.Image = &core.ShootMachineImage{
						Name: imageName1,
					}
					newShoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), newShoot.Namespace, newShoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					Expect(newShoot.Spec.Provider.Workers[0].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name: imageName1,
					}))
				})

				It("should default machine image version for self-hosted shoot that has managed infrastructure", func() {
					expectedImageVersion := latestNonExpiredVersionThatSupportsCapabilities
					if !isCapabilityCloudProfile {
						expectedImageVersion = latestNonExpiredVersion
					}
					newShoot := shoot.DeepCopy()
					newWorker := newShoot.Spec.Provider.Workers[0].DeepCopy()
					newWorker.Name = "cp-worker"
					newWorker.Machine.Image = &core.ShootMachineImage{
						Name: imageName1,
					}
					newWorker.ControlPlane = &core.WorkerControlPlane{}
					newShoot.Spec.Provider.Workers = append(newShoot.Spec.Provider.Workers, *newWorker)
					newShoot.Spec.CredentialsBindingName = new("binding")

					attrs := admission.NewAttributesRecord(newShoot, &shoot, core.Kind("Shoot").WithVersion("version"), newShoot.Namespace, newShoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).NotTo(HaveOccurred())
					cpWorkerIdx := len(newShoot.Spec.Provider.Workers) - 1
					Expect(newShoot.Spec.Provider.Workers[cpWorkerIdx].Machine.Image).To(Equal(&core.ShootMachineImage{
						Name:    imageName1,
						Version: expectedImageVersion,
					}))
				})
			})
		},
			Entry("Cloudprofile is using Capabilities", true),
			Entry("Cloudprofile is NOT using Capabilities", false),
		)

		Context("sshAccess defaulting", func() {
			BeforeEach(func() {
				cloudProfile.Spec.Kubernetes.Versions = []gardencorev1beta1.ExpirableVersion{
					{Version: "1.38.0"},
					{Version: "1.37.0"},
				}

				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())
			})

			admit := func(operation admission.Operation, oldShoot *core.Shoot) {
				GinkgoHelper()

				var oldObj runtime.Object
				if oldShoot != nil {
					oldObj = oldShoot
				}

				attrs := admission.NewAttributesRecord(&shoot, oldObj, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", operation, nil, false, userInfo)
				Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())
			}

			DescribeTable("should default sshAccess.enabled on creation based on the Kubernetes version",
				func(version string, expected bool) {
					shoot.Spec.Kubernetes.Version = version

					admit(admission.Create, nil)

					Expect(shoot.Spec.Provider.WorkersSettings).To(Equal(&core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: expected}}))
				},
				Entry("Kubernetes < 1.38", "1.37.0", true),
				Entry("Kubernetes >= 1.38", "1.38.0", false),
				Entry("defaulted Kubernetes version >= 1.38", "", false),
				Entry("defaulted major.minor Kubernetes version < 1.38", "1.37", true),
			)

			It("should not overwrite an explicitly set value", func() {
				shoot.Spec.Kubernetes.Version = "1.38.0"
				shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: true}}

				admit(admission.Create, nil)

				Expect(shoot.Spec.Provider.WorkersSettings).To(Equal(&core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: true}}))
			})

			It("should not default sshAccess for a workerless Shoot", func() {
				shoot.Spec.Kubernetes.Version = "1.38.0"
				shoot.Spec.Provider.Workers = nil

				admit(admission.Create, nil)

				Expect(shoot.Spec.Provider.WorkersSettings).To(BeNil())
			})

			It("should default sshAccess.enabled to true for a self-hosted Shoot with managed infrastructure", func() {
				shoot.Spec.Kubernetes.Version = "1.38.0"
				shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
				shoot.Spec.CredentialsBindingName = new("credentials")

				admit(admission.Create, nil)

				Expect(shoot.Spec.Provider.WorkersSettings).To(Equal(&core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: true}}))
			})

			It("should default sshAccess.enabled to false for a self-hosted Shoot with unmanaged infrastructure", func() {
				shoot.Spec.Kubernetes.Version = "1.38.0"
				shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}

				admit(admission.Create, nil)

				Expect(shoot.Spec.Provider.WorkersSettings).To(Equal(&core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: false}}))
			})

			DescribeTable("should default sshAccess.enabled on update when it is omitted",
				func(version string, expected bool) {
					shoot.Spec.Kubernetes.Version = version
					oldShoot := shoot.DeepCopy()
					oldShoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: !expected}}

					admit(admission.Update, oldShoot)

					Expect(shoot.Spec.Provider.WorkersSettings).To(Equal(&core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: expected}}))
				},
				Entry("Kubernetes < 1.38", "1.37.0", true),
				Entry("Kubernetes >= 1.38", "1.38.0", false),
			)

			It("should not change the stored value on update when it is set", func() {
				shoot.Spec.Kubernetes.Version = "1.38.0"
				shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: true}}
				oldShoot := shoot.DeepCopy()
				oldShoot.Spec.Kubernetes.Version = "1.37.0"

				admit(admission.Update, oldShoot)

				Expect(shoot.Spec.Provider.WorkersSettings).To(Equal(&core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: true}}))
			})
		})

		Context("metadata annotations", func() {
			var (
				oldShoot *core.Shoot
			)

			BeforeEach(func() {
				oldShoot = shoot.DeepCopy()

				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(&cloudProfile)).To(Succeed())
			})

			It("should add deploy tasks because shoot is being created", func() {
				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordInternal")).To(BeTrue())
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordExternal")).To(BeTrue())
			})

			It("should add deploy tasks because shoot is waking up from hibernation", func() {
				oldShoot.Spec.Hibernation = &core.Hibernation{
					Enabled: new(true),
				}
				shoot.Spec.Hibernation = &core.Hibernation{
					Enabled: new(false),
				}

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordInternal")).To(BeTrue())
			})

			It("should add deploy infrastructure task because infrastructure config has changed", func() {
				shoot.Spec.Provider.InfrastructureConfig = &runtime.RawExtension{
					Raw: []byte("infrastructure"),
				}

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
			})

			It("should add deploy infrastructure task because ipFamilies have changed", func() {
				oldShoot.Spec.Networking = &core.Networking{
					IPFamilies: []core.IPFamily{core.IPFamilyIPv4},
				}
				shoot.Spec.Networking = &core.Networking{
					IPFamilies: []core.IPFamily{core.IPFamilyIPv4, core.IPFamilyIPv6},
				}
				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
			})

			It("should add deploy infrastructure task because SSHAccess in WorkersSettings config has changed", func() {
				oldShoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{
					SSHAccess: &core.SSHAccess{
						Enabled: true,
					},
				}
				shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{
					SSHAccess: &core.SSHAccess{
						Enabled: false,
					},
				}

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
			})

			It("should not add deploy infrastructure task when SSHAccess is omitted and defaulted to the stored value", func() {
				shoot.Spec.Kubernetes.Version = "1.38.0"
				oldShoot.Spec.Kubernetes.Version = "1.38.0"
				oldShoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: false}}
				shoot.Spec.Provider.WorkersSettings = nil

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeFalse())
			})

			It("should not panic when SSHAccess is omitted on update of a Shoot in deletion", func() {
				oldShoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: true}}
				shoot.DeletionTimestamp = &metav1.Time{Time: time.Now()}
				shoot.Spec.Provider.WorkersSettings = nil

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

				Expect(admissionHandler.Admit(ctx, attrs, nil)).To(Succeed())
				Expect(shoot.Spec.Provider.WorkersSettings).To(BeNil())
			})

			It("should add deploy infrastructure task when SSHAccess becomes explicitly disabled from an unset (enabled) state", func() {
				oldShoot.Spec.Provider.WorkersSettings = nil
				shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: false}}

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
			})

			It("should add deploy dnsrecord tasks because dns config has changed", func() {
				shoot.Spec.DNS = &core.DNS{}

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordInternal")).To(BeTrue())
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordExternal")).To(BeTrue())
			})

			It("should add deploy infrastructure task because shoot operation annotation to rotate ssh keypair was set", func() {
				shoot.Annotations = make(map[string]string)
				shoot.Annotations[v1beta1constants.GardenerOperation] = v1beta1constants.ShootOperationRotateSSHKeypair

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
			})

			It("should add deploy infrastructure task because shoot operation annotation to rotate all credentials was set", func() {
				shoot.Annotations = make(map[string]string)
				shoot.Annotations[v1beta1constants.GardenerOperation] = v1beta1constants.OperationRotateCredentialsStart

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
			})

			It("should add deploy infrastructure task because shoot operation annotation to rotate all credentials w/o workers rollout was set", func() {
				shoot.Annotations = make(map[string]string)
				shoot.Annotations[v1beta1constants.GardenerOperation] = v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout

				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
			})

			It("should not add deploy tasks because spec has not changed", func() {
				attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
				err := admissionHandler.Admit(ctx, attrs, nil)

				Expect(err).To(Not(HaveOccurred()))
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeFalse())
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordInternal")).To(BeFalse())
				Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordExternal")).To(BeFalse())
			})

			When("shoot is self-hosted", func() {
				BeforeEach(func() {
					shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}
					oldShoot = shoot.DeepCopy()
				})

				It("should not add deploy tasks on creation", func() {
					attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeFalse())
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordInternal")).To(BeFalse())
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordExternal")).To(BeFalse())
				})

				It("should not add deploy tasks when waking up from hibernation", func() {
					oldShoot.Spec.Hibernation = &core.Hibernation{Enabled: new(true)}
					shoot.Spec.Hibernation = &core.Hibernation{Enabled: new(false)}

					attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeFalse())
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordInternal")).To(BeFalse())
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordExternal")).To(BeFalse())
				})

				It("should not add deploy infrastructure task when infrastructure config has changed", func() {
					shoot.Spec.Provider.InfrastructureConfig = &runtime.RawExtension{Raw: []byte("infrastructure")}

					attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeFalse())
				})

				It("should not add deploy infrastructure task when ipFamilies have changed", func() {
					oldShoot.Spec.Networking = &core.Networking{IPFamilies: []core.IPFamily{core.IPFamilyIPv4}}
					shoot.Spec.Networking = &core.Networking{IPFamilies: []core.IPFamily{core.IPFamilyIPv4, core.IPFamilyIPv6}}

					attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeFalse())
				})

				It("should not add deploy infrastructure task when SSHAccess has changed", func() {
					oldShoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: true}}
					shoot.Spec.Provider.WorkersSettings = &core.WorkersSettings{SSHAccess: &core.SSHAccess{Enabled: false}}

					attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeFalse())
				})

				It("should not add deploy dnsrecord tasks when dns config has changed", func() {
					shoot.Spec.DNS = &core.DNS{}

					attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordInternal")).To(BeFalse())
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployDNSRecordExternal")).To(BeFalse())
				})

				It("should not add deploy infrastructure task when operation annotation to rotate ssh keypair was set", func() {
					shoot.Annotations = map[string]string{v1beta1constants.GardenerOperation: v1beta1constants.ShootOperationRotateSSHKeypair}

					attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeFalse())
				})

				It("should not add deploy infrastructure task when operation annotation to rotate all credentials was set", func() {
					shoot.Annotations = map[string]string{v1beta1constants.GardenerOperation: v1beta1constants.OperationRotateCredentialsStart}

					attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeFalse())
				})

				It("should not add deploy infrastructure task when operation annotation to rotate all credentials w/o workers rollout was set", func() {
					shoot.Annotations = map[string]string{v1beta1constants.GardenerOperation: v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout}

					attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
					err := admissionHandler.Admit(ctx, attrs, nil)

					Expect(err).To(Not(HaveOccurred()))
					Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeFalse())
				})

				When("with managed infrastructure", func() {
					BeforeEach(func() {
						shoot.Spec.CredentialsBindingName = new("credentials")
						oldShoot = shoot.DeepCopy()
					})

					It("should add deploy infrastructure task on creation", func() {
						attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(Not(HaveOccurred()))
						Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
					})

					It("should add deploy infrastructure task when infrastructure config has changed", func() {
						shoot.Spec.Provider.InfrastructureConfig = &runtime.RawExtension{Raw: []byte("infrastructure")}

						attrs := admission.NewAttributesRecord(&shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
						err := admissionHandler.Admit(ctx, attrs, nil)

						Expect(err).To(Not(HaveOccurred()))
						Expect(controllerutils.HasTask(shoot.ObjectMeta.Annotations, "deployInfrastructure")).To(BeTrue())
					})
				})
			})
		})
	})
})
