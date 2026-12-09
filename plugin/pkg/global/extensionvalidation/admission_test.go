// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package extensionvalidation_test

import (
	"context"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/admission"

	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	"github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/apis/seedmanagement"
	gardencoreinformers "github.com/gardener/gardener/pkg/client/core/informers/externalversions"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
	. "github.com/gardener/gardener/plugin/pkg/global/extensionvalidation"
)

var _ = Describe("ExtensionValidator", func() {
	var (
		coreInformerFactory gardencoreinformers.SharedInformerFactory
		admissionHandler    *ExtensionValidator
	)

	BeforeEach(func() {
		admissionHandler = New()
		admissionHandler.AssignReadyFunc(func() bool { return true })

		coreInformerFactory = gardencoreinformers.NewSharedInformerFactory(nil, 0)
		admissionHandler.SetCoreInformerFactory(coreInformerFactory)
	})

	It("should do nothing because the resource is not BackupBucket, BackupEntry, Seed, ManagedSeed, ManagedSeedSet, Gardenlet, or Shoot", func() {
		attrs := admission.NewAttributesRecord(nil, nil, core.Kind("Foo").WithVersion("version"), "", "", core.Resource("foos").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

		err := admissionHandler.Validate(context.TODO(), attrs, nil)

		Expect(err).NotTo(HaveOccurred())
	})

	Context("BackupBucket", func() {
		var backupBucket = &core.BackupBucket{
			ObjectMeta: metav1.ObjectMeta{
				Name: "bb",
			},
			Spec: core.BackupBucketSpec{
				Provider: core.BackupBucketProvider{
					Type: "foo",
				},
			},
		}

		It("should allow to create the object", func() {
			controllerRegistration := createControllerRegistrationForKindType(extensionsv1alpha1.BackupBucketResource, backupBucket.Spec.Provider.Type, true, nil)
			Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())

			attrs := admission.NewAttributesRecord(backupBucket, nil, core.Kind("BackupBucket").WithVersion("version"), backupBucket.Namespace, backupBucket.Name, core.Resource("backupbuckets").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).NotTo(HaveOccurred())
		})

		It("should prevent the object from being created because no primary extension is registered for type", func() {
			controllerRegistration := createControllerRegistrationForKindType(extensionsv1alpha1.BackupBucketResource, backupBucket.Spec.Provider.Type, false, nil)
			Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())

			attrs := admission.NewAttributesRecord(backupBucket, nil, core.Kind("BackupBucket").WithVersion("version"), backupBucket.Namespace, backupBucket.Name, core.Resource("backupbuckets").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).To(HaveOccurred())
		})

		It("should prevent the object from being created because extension type is not registered", func() {
			controllerRegistration := createControllerRegistrationForKindType(extensionsv1alpha1.BackupBucketResource, "some-other-type", true, nil)
			Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())

			attrs := admission.NewAttributesRecord(backupBucket, nil, core.Kind("BackupBucket").WithVersion("version"), backupBucket.Namespace, backupBucket.Name, core.Resource("backupbuckets").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).To(HaveOccurred())
		})

		It("should prevent the object from being created because extension type is not registered", func() {
			attrs := admission.NewAttributesRecord(backupBucket, nil, core.Kind("BackupBucket").WithVersion("version"), backupBucket.Namespace, backupBucket.Name, core.Resource("backupbuckets").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).To(HaveOccurred())
		})

		It("should do nothing because the spec has not changed", func() {
			attrs := admission.NewAttributesRecord(backupBucket, backupBucket, core.Kind("BackupBucket").WithVersion("version"), backupBucket.Namespace, backupBucket.Name, core.Resource("backupbuckets").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
			Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
		})
	})

	Context("BackupEntry", func() {
		var (
			backupBucket = &gardencorev1beta1.BackupBucket{
				ObjectMeta: metav1.ObjectMeta{
					Name: "bb",
				},
				Spec: gardencorev1beta1.BackupBucketSpec{
					Provider: gardencorev1beta1.BackupBucketProvider{
						Type: "foo",
					},
				},
			}
			backupEntry = &core.BackupEntry{
				ObjectMeta: metav1.ObjectMeta{
					Name: "be",
				},
				Spec: core.BackupEntrySpec{
					BucketName: backupBucket.Name,
				},
			}
		)

		It("should allow to create the object", func() {
			controllerRegistration := createControllerRegistrationForKindType(extensionsv1alpha1.BackupEntryResource, backupBucket.Spec.Provider.Type, true, nil)
			Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())
			Expect(coreInformerFactory.Core().V1beta1().BackupBuckets().Informer().GetStore().Add(backupBucket)).To(Succeed())

			attrs := admission.NewAttributesRecord(backupEntry, nil, core.Kind("BackupEntry").WithVersion("version"), backupEntry.Namespace, backupEntry.Name, core.Resource("backupentries").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).NotTo(HaveOccurred())
		})

		It("should prevent the object from being created because no primary extension is registered for type", func() {
			controllerRegistration := createControllerRegistrationForKindType(extensionsv1alpha1.BackupEntryResource, backupBucket.Spec.Provider.Type, false, nil)
			Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())
			Expect(coreInformerFactory.Core().V1beta1().BackupBuckets().Informer().GetStore().Add(backupBucket)).To(Succeed())

			attrs := admission.NewAttributesRecord(backupEntry, nil, core.Kind("BackupEntry").WithVersion("version"), backupEntry.Namespace, backupEntry.Name, core.Resource("backupentries").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).To(HaveOccurred())
		})

		It("should prevent the object from being created because extension type is not registered", func() {
			controllerRegistration := createControllerRegistrationForKindType(extensionsv1alpha1.BackupEntryResource, "some-other-type", true, nil)
			Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())

			attrs := admission.NewAttributesRecord(backupEntry, nil, core.Kind("BackupEntry").WithVersion("version"), backupEntry.Namespace, backupEntry.Name, core.Resource("backupentries").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).To(HaveOccurred())
		})

		It("should prevent the object from being created because extension type is not registered", func() {
			attrs := admission.NewAttributesRecord(backupEntry, nil, core.Kind("BackupEntry").WithVersion("version"), backupEntry.Namespace, backupEntry.Name, core.Resource("backupentries").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).To(HaveOccurred())
		})

		It("should do nothing because the spec has not changed", func() {
			attrs := admission.NewAttributesRecord(backupEntry, backupEntry, core.Kind("BackupEntry").WithVersion("version"), backupEntry.Namespace, backupEntry.Name, core.Resource("backupentries").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
			Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
		})
	})

	Context("Seed", func() {
		var (
			seed = &core.Seed{
				ObjectMeta: metav1.ObjectMeta{
					Name: "seed",
				},
				Spec: core.SeedSpec{
					Provider: core.SeedProvider{
						Type: "foo",
					},
					Backup: &core.Backup{
						Provider: "bar",
					},
					Ingress: &core.Ingress{},
					DNS: core.SeedDNS{
						Provider: &core.SeedDNSProvider{
							Type: "baz",
						},
					},
					Extensions: []core.Extension{
						{Type: "foo1"},
					},
				},
			}
		)

		var (
			kindToTypes = []struct {
				extensionKind, extensionType string
				clusterCompatibility         []gardencorev1beta1.ClusterType
			}{
				{extensionsv1alpha1.ControlPlaneResource, seed.Spec.Provider.Type, nil},
				{extensionsv1alpha1.BackupBucketResource, seed.Spec.Backup.Provider, nil},
				{extensionsv1alpha1.BackupEntryResource, seed.Spec.Backup.Provider, nil},
				{extensionsv1alpha1.DNSRecordResource, seed.Spec.DNS.Provider.Type, nil},
				{extensionsv1alpha1.ExtensionResource, seed.Spec.Extensions[0].Type, []gardencorev1beta1.ClusterType{"seed"}},
				{extensionsv1alpha1.ExtensionResource, "foo2", []gardencorev1beta1.ClusterType{"shoot"}},
			}
			registerAllExtensions = func() {
				for _, registration := range kindToTypes {
					controllerRegistration := createControllerRegistrationForKindType(registration.extensionKind, registration.extensionType, true, nil, registration.clusterCompatibility...)
					Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())
				}
			}
		)

		It("should allow to create the object", func() {
			registerAllExtensions()

			attrs := admission.NewAttributesRecord(seed, nil, core.Kind("Seed").WithVersion("version"), seed.Namespace, seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).NotTo(HaveOccurred())
		})

		It("should prevent the object from being created because some extension is not registered", func() {
			for _, registration := range kindToTypes {
				if !sets.New(registration.clusterCompatibility...).Has("seed") {
					continue
				}

				registerAllExtensions()

				controllerRegistration := createControllerRegistrationForKindType(registration.extensionKind, registration.extensionType, true, nil)
				Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Delete(controllerRegistration)).To(Succeed())

				attrs := admission.NewAttributesRecord(seed, nil, core.Kind("Seed").WithVersion("version"), seed.Namespace, seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)

				Expect(err).To(HaveOccurred(), fmt.Sprintf("expected that extension %s is not registered", controllerRegistration.Name))
				Expect(err.Error()).To(ContainSubstring(registration.extensionType))
			}
		})

		It("should prevent the object from being created because extension is not compatible with seed", func() {
			seed.Spec.Extensions = append(seed.Spec.Extensions, core.Extension{Type: "foo2"})
			registerAllExtensions()

			attrs := admission.NewAttributesRecord(seed, nil, core.Kind("Seed").WithVersion("version"), seed.Namespace, seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).To(MatchError(ContainSubstring(`Seed uses non-registered extension type: spec.extensions[1].type ("foo2")`)))
		})

		It("should prevent the object from being created because no primary extension is registered for some type", func() {
			for _, registration := range kindToTypes {
				registerAllExtensions()

				controllerRegistration := createControllerRegistrationForKindType(registration.extensionKind, registration.extensionType, false, nil)
				Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Update(controllerRegistration)).To(Succeed())

				attrs := admission.NewAttributesRecord(seed, nil, core.Kind("Seed").WithVersion("version"), seed.Namespace, seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)

				Expect(err).To(HaveOccurred(), fmt.Sprintf("expected that extension %s is not registered", controllerRegistration.Name))
				Expect(err.Error()).To(ContainSubstring(registration.extensionType))
			}
		})

		It("should prevent the object from being created because no extension type is registered", func() {
			attrs := admission.NewAttributesRecord(seed, nil, core.Kind("Seed").WithVersion("version"), seed.Namespace, seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).To(HaveOccurred())
		})

		It("should do nothing because the spec has not changed", func() {
			attrs := admission.NewAttributesRecord(seed, seed, core.Kind("Seed").WithVersion("version"), seed.Namespace, seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
			Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
		})
	})

	Context("ManagedSeed", func() {
		var (
			seedSpec = gardencorev1beta1.SeedSpec{
				Provider: gardencorev1beta1.SeedProvider{
					Type: "foo",
				},
				Backup: &gardencorev1beta1.Backup{
					Provider: "bar",
				},
			}

			newManagedSeed = func(seedSpec *gardencorev1beta1.SeedSpec) *seedmanagement.ManagedSeed {
				gardenletConfig := &gardenletconfigv1alpha1.GardenletConfiguration{}
				if seedSpec != nil {
					gardenletConfig.SeedConfig = &gardenletconfigv1alpha1.SeedConfig{
						SeedTemplate: gardencorev1beta1.SeedTemplate{Spec: *seedSpec},
					}
				}

				return &seedmanagement.ManagedSeed{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "managedseed",
						Namespace: "garden",
					},
					Spec: seedmanagement.ManagedSeedSpec{
						Gardenlet: seedmanagement.GardenletConfig{
							Config: gardenletConfig,
						},
					},
				}
			}

			newAttributes = func(managedSeed, oldManagedSeed *seedmanagement.ManagedSeed) admission.Attributes {
				var (
					oldObj    runtime.Object
					operation                = admission.Create
					options   runtime.Object = &metav1.CreateOptions{}
				)
				if oldManagedSeed != nil {
					oldObj, operation, options = oldManagedSeed, admission.Update, &metav1.UpdateOptions{}
				}

				return admission.NewAttributesRecord(managedSeed, oldObj, seedmanagement.Kind("ManagedSeed").WithVersion("version"), managedSeed.Namespace, managedSeed.Name, seedmanagement.Resource("managedseeds").WithVersion("version"), "", operation, options, false, nil)
			}

			registerExtension = func(extensionKind, extensionType string) {
				controllerRegistration := createControllerRegistrationForKindType(extensionKind, extensionType, true, nil)
				Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())
			}
		)

		BeforeEach(func() {
			registerExtension(extensionsv1alpha1.ControlPlaneResource, "foo")
		})

		It("should allow to create the object", func() {
			registerExtension(extensionsv1alpha1.BackupBucketResource, "bar")
			registerExtension(extensionsv1alpha1.BackupEntryResource, "bar")

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeed(&seedSpec), nil), nil)).To(Succeed())
		})

		It("should prevent the object from being created because the seed config uses a non-registered extension", func() {
			err := admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeed(&seedSpec), nil), nil)

			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeed uses non-registered backup provider type: spec.gardenlet.config.seedConfig.spec.backup.provider ("bar")`)))
		})

		It("should report each non-registered extension at its path in the seed config", func() {
			seedSpec := &gardencorev1beta1.SeedSpec{
				Provider:   gardencorev1beta1.SeedProvider{Type: "qux"},
				Backup:     &gardencorev1beta1.Backup{Provider: "bar"},
				Ingress:    &gardencorev1beta1.Ingress{},
				DNS:        gardencorev1beta1.SeedDNS{Provider: &gardencorev1beta1.SeedDNSProvider{Type: "baz"}},
				Extensions: []gardencorev1beta1.Extension{{Type: "foo1"}},
			}

			err := admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeed(seedSpec), nil), nil)

			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeed uses non-registered provider type: spec.gardenlet.config.seedConfig.spec.provider.type ("qux")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeed uses non-registered backup provider type: spec.gardenlet.config.seedConfig.spec.backup.provider ("bar")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeed uses non-registered extension type: spec.gardenlet.config.seedConfig.spec.dns.provider.type ("baz")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeed uses non-registered extension type: spec.gardenlet.config.seedConfig.spec.extensions[0].type ("foo1")`)))
		})

		It("should prevent adding a backup with a non-registered provider type", func() {
			oldSeedSpec := seedSpec.DeepCopy()
			oldSeedSpec.Backup = nil

			err := admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeed(&seedSpec), newManagedSeed(oldSeedSpec)), nil)

			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeed uses non-registered backup provider type: spec.gardenlet.config.seedConfig.spec.backup.provider ("bar")`)))
		})

		It("should do nothing because the seed spec has not changed", func() {
			managedSeed := newManagedSeed(&seedSpec)
			oldManagedSeed := managedSeed.DeepCopy()
			managedSeed.Labels = map[string]string{"foo": "bar"}

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(managedSeed, oldManagedSeed), nil)).To(Succeed())
		})

		It("should do nothing because only the gardenlet config outside of the seed config has changed", func() {
			managedSeed := newManagedSeed(&seedSpec)
			oldManagedSeed := managedSeed.DeepCopy()
			managedSeed.Spec.Gardenlet.Config.(*gardenletconfigv1alpha1.GardenletConfiguration).LogLevel = "debug"

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(managedSeed, oldManagedSeed), nil)).To(Succeed())
		})

		It("should do nothing because the gardenlet config has no seed config", func() {
			Expect(admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeed(nil), nil), nil)).To(Succeed())
		})

		It("should do nothing because the seed config is removed", func() {
			Expect(admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeed(nil), newManagedSeed(&seedSpec)), nil)).To(Succeed())
		})

		It("should do nothing because the gardenlet config is not set", func() {
			managedSeed := newManagedSeed(nil)
			managedSeed.Spec.Gardenlet.Config = nil

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(managedSeed, nil), nil)).To(Succeed())
		})

		It("should do nothing because the gardenlet config is a nil GardenletConfiguration", func() {
			managedSeed := newManagedSeed(nil)
			managedSeed.Spec.Gardenlet.Config = (*gardenletconfigv1alpha1.GardenletConfiguration)(nil)

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(managedSeed, nil), nil)).To(Succeed())
		})

		It("should return an error because the gardenlet config is not a GardenletConfiguration", func() {
			managedSeed := newManagedSeed(nil)
			managedSeed.Spec.Gardenlet.Config = &metav1.Status{}

			err := admissionHandler.Validate(context.TODO(), newAttributes(managedSeed, nil), nil)

			Expect(err).To(BeInternalServerError())
			Expect(err).To(MatchError(ContainSubstring("expected *gardenletconfigv1alpha1.GardenletConfiguration but got *v1.Status")))
		})

		It("should return an error because the old gardenlet config is not a GardenletConfiguration", func() {
			oldManagedSeed := newManagedSeed(nil)
			oldManagedSeed.Spec.Gardenlet.Config = &metav1.Status{}

			err := admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeed(&seedSpec), oldManagedSeed), nil)

			Expect(err).To(BeInternalServerError())
			Expect(err).To(MatchError(ContainSubstring("expected *gardenletconfigv1alpha1.GardenletConfiguration but got *v1.Status")))
		})
	})

	Context("Gardenlet", func() {
		var (
			seedSpec = gardencorev1beta1.SeedSpec{
				Provider: gardencorev1beta1.SeedProvider{
					Type: "foo",
				},
				Backup: &gardencorev1beta1.Backup{
					Provider: "bar",
				},
			}

			newGardenlet = func(seedSpec *gardencorev1beta1.SeedSpec) *seedmanagement.Gardenlet {
				gardenletConfig := &gardenletconfigv1alpha1.GardenletConfiguration{}
				if seedSpec != nil {
					gardenletConfig.SeedConfig = &gardenletconfigv1alpha1.SeedConfig{
						SeedTemplate: gardencorev1beta1.SeedTemplate{Spec: *seedSpec},
					}
				}

				return &seedmanagement.Gardenlet{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "gardenlet",
						Namespace: "garden",
					},
					Spec: seedmanagement.GardenletSpec{
						Config: gardenletConfig,
					},
				}
			}

			newAttributes = func(gardenlet, oldGardenlet *seedmanagement.Gardenlet) admission.Attributes {
				var (
					oldObj    runtime.Object
					operation                = admission.Create
					options   runtime.Object = &metav1.CreateOptions{}
				)
				if oldGardenlet != nil {
					oldObj, operation, options = oldGardenlet, admission.Update, &metav1.UpdateOptions{}
				}

				return admission.NewAttributesRecord(gardenlet, oldObj, seedmanagement.Kind("Gardenlet").WithVersion("version"), gardenlet.Namespace, gardenlet.Name, seedmanagement.Resource("gardenlets").WithVersion("version"), "", operation, options, false, nil)
			}

			registerExtension = func(extensionKind, extensionType string) {
				controllerRegistration := createControllerRegistrationForKindType(extensionKind, extensionType, true, nil)
				Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())
			}
		)

		BeforeEach(func() {
			registerExtension(extensionsv1alpha1.ControlPlaneResource, "foo")
		})

		It("should allow to create the object", func() {
			registerExtension(extensionsv1alpha1.BackupBucketResource, "bar")
			registerExtension(extensionsv1alpha1.BackupEntryResource, "bar")

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(newGardenlet(&seedSpec), nil), nil)).To(Succeed())
		})

		It("should prevent the object from being created because the seed config uses a non-registered extension", func() {
			err := admissionHandler.Validate(context.TODO(), newAttributes(newGardenlet(&seedSpec), nil), nil)

			Expect(err).To(MatchError(ContainSubstring(`given Gardenlet uses non-registered backup provider type: spec.config.seedConfig.spec.backup.provider ("bar")`)))
		})

		It("should report each non-registered extension at its path in the seed config", func() {
			seedSpec := &gardencorev1beta1.SeedSpec{
				Provider:   gardencorev1beta1.SeedProvider{Type: "qux"},
				Backup:     &gardencorev1beta1.Backup{Provider: "bar"},
				Ingress:    &gardencorev1beta1.Ingress{},
				DNS:        gardencorev1beta1.SeedDNS{Provider: &gardencorev1beta1.SeedDNSProvider{Type: "baz"}},
				Extensions: []gardencorev1beta1.Extension{{Type: "foo1"}},
			}

			err := admissionHandler.Validate(context.TODO(), newAttributes(newGardenlet(seedSpec), nil), nil)

			Expect(err).To(MatchError(ContainSubstring(`given Gardenlet uses non-registered provider type: spec.config.seedConfig.spec.provider.type ("qux")`)))
			Expect(err).To(MatchError(ContainSubstring(`given Gardenlet uses non-registered backup provider type: spec.config.seedConfig.spec.backup.provider ("bar")`)))
			Expect(err).To(MatchError(ContainSubstring(`given Gardenlet uses non-registered extension type: spec.config.seedConfig.spec.dns.provider.type ("baz")`)))
			Expect(err).To(MatchError(ContainSubstring(`given Gardenlet uses non-registered extension type: spec.config.seedConfig.spec.extensions[0].type ("foo1")`)))
		})

		It("should prevent adding a backup with a non-registered provider type", func() {
			oldSeedSpec := seedSpec.DeepCopy()
			oldSeedSpec.Backup = nil

			err := admissionHandler.Validate(context.TODO(), newAttributes(newGardenlet(&seedSpec), newGardenlet(oldSeedSpec)), nil)

			Expect(err).To(MatchError(ContainSubstring(`given Gardenlet uses non-registered backup provider type: spec.config.seedConfig.spec.backup.provider ("bar")`)))
		})

		It("should do nothing because the seed spec has not changed", func() {
			gardenlet := newGardenlet(&seedSpec)
			oldGardenlet := gardenlet.DeepCopy()
			gardenlet.Labels = map[string]string{"foo": "bar"}

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(gardenlet, oldGardenlet), nil)).To(Succeed())
		})

		It("should do nothing because only the gardenlet config outside of the seed config has changed", func() {
			gardenlet := newGardenlet(&seedSpec)
			oldGardenlet := gardenlet.DeepCopy()
			gardenlet.Spec.Config.(*gardenletconfigv1alpha1.GardenletConfiguration).LogLevel = "debug"

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(gardenlet, oldGardenlet), nil)).To(Succeed())
		})

		It("should do nothing because the gardenlet config has no seed config", func() {
			Expect(admissionHandler.Validate(context.TODO(), newAttributes(newGardenlet(nil), nil), nil)).To(Succeed())
		})

		It("should do nothing because the seed config is removed", func() {
			Expect(admissionHandler.Validate(context.TODO(), newAttributes(newGardenlet(nil), newGardenlet(&seedSpec)), nil)).To(Succeed())
		})

		It("should do nothing because the gardenlet config is not set", func() {
			gardenlet := newGardenlet(nil)
			gardenlet.Spec.Config = nil

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(gardenlet, nil), nil)).To(Succeed())
		})

		It("should do nothing because the gardenlet config is a nil GardenletConfiguration", func() {
			gardenlet := newGardenlet(nil)
			gardenlet.Spec.Config = (*gardenletconfigv1alpha1.GardenletConfiguration)(nil)

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(gardenlet, nil), nil)).To(Succeed())
		})

		It("should return an error because the gardenlet config is not a GardenletConfiguration", func() {
			gardenlet := newGardenlet(nil)
			gardenlet.Spec.Config = &metav1.Status{}

			err := admissionHandler.Validate(context.TODO(), newAttributes(gardenlet, nil), nil)

			Expect(err).To(BeInternalServerError())
			Expect(err).To(MatchError(ContainSubstring("expected *gardenletconfigv1alpha1.GardenletConfiguration but got *v1.Status")))
		})

		It("should return an error because the old gardenlet config is not a GardenletConfiguration", func() {
			oldGardenlet := newGardenlet(nil)
			oldGardenlet.Spec.Config = &metav1.Status{}

			err := admissionHandler.Validate(context.TODO(), newAttributes(newGardenlet(&seedSpec), oldGardenlet), nil)

			Expect(err).To(BeInternalServerError())
			Expect(err).To(MatchError(ContainSubstring("expected *gardenletconfigv1alpha1.GardenletConfiguration but got *v1.Status")))
		})
	})

	Context("ManagedSeedSet", func() {
		var (
			seedSpec = gardencorev1beta1.SeedSpec{
				Backup: &gardencorev1beta1.Backup{
					Provider: "bar",
				},
			}

			shootSpec = core.ShootSpec{
				Provider: core.Provider{
					Type: "foo",
					Workers: []core.Worker{
						{
							Machine: core.Machine{
								Image: &core.ShootMachineImage{Name: "foo-os"},
							},
						},
					},
				},
			}

			newManagedSeedSet = func(seedSpec *gardencorev1beta1.SeedSpec, shootSpec core.ShootSpec) *seedmanagement.ManagedSeedSet {
				gardenletConfig := &gardenletconfigv1alpha1.GardenletConfiguration{}
				if seedSpec != nil {
					gardenletConfig.SeedConfig = &gardenletconfigv1alpha1.SeedConfig{
						SeedTemplate: gardencorev1beta1.SeedTemplate{Spec: *seedSpec.DeepCopy()},
					}
				}

				return &seedmanagement.ManagedSeedSet{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "managedseedset",
						Namespace: "garden",
					},
					Spec: seedmanagement.ManagedSeedSetSpec{
						Template: seedmanagement.ManagedSeedTemplate{
							Spec: seedmanagement.ManagedSeedSpec{
								Gardenlet: seedmanagement.GardenletConfig{
									Config: gardenletConfig,
								},
							},
						},
						ShootTemplate: core.ShootTemplate{
							Spec: *shootSpec.DeepCopy(),
						},
					},
				}
			}

			newAttributes = func(managedSeedSet, oldManagedSeedSet *seedmanagement.ManagedSeedSet) admission.Attributes {
				var (
					oldObj    runtime.Object
					operation                = admission.Create
					options   runtime.Object = &metav1.CreateOptions{}
				)
				if oldManagedSeedSet != nil {
					oldObj, operation, options = oldManagedSeedSet, admission.Update, &metav1.UpdateOptions{}
				}

				return admission.NewAttributesRecord(managedSeedSet, oldObj, seedmanagement.Kind("ManagedSeedSet").WithVersion("version"), managedSeedSet.Namespace, managedSeedSet.Name, seedmanagement.Resource("managedseedsets").WithVersion("version"), "", operation, options, false, nil)
			}

			registerExtension = func(extensionKind, extensionType string, clusterCompatibility ...gardencorev1beta1.ClusterType) {
				controllerRegistration := createControllerRegistrationForKindType(extensionKind, extensionType, true, nil, clusterCompatibility...)
				Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())
			}
		)

		BeforeEach(func() {
			registerExtension(extensionsv1alpha1.ControlPlaneResource, "foo")
			registerExtension(extensionsv1alpha1.InfrastructureResource, "foo")
			registerExtension(extensionsv1alpha1.WorkerResource, "foo")
			registerExtension(extensionsv1alpha1.OperatingSystemConfigResource, "foo-os")
			registerExtension(extensionsv1alpha1.BackupBucketResource, "bar")
			registerExtension(extensionsv1alpha1.BackupEntryResource, "bar")
		})

		It("should allow to create the object without a provider type in the seed config", func() {
			Expect(admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeedSet(&seedSpec, shootSpec), nil), nil)).To(Succeed())
		})

		It("should use the provider type of the shoot template if the seed config has none", func() {
			// Replace the registration from BeforeEach so that the provider type is only registered for shoots.
			registerExtension(extensionsv1alpha1.ControlPlaneResource, "foo", "shoot")

			err := admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeedSet(&seedSpec, shootSpec), nil), nil)

			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered provider type: spec.template.spec.gardenlet.config.seedConfig.spec.provider.type ("foo")`)))
			Expect(err).NotTo(MatchError(ContainSubstring("spec.shootTemplate")))
		})

		It("should report each non-registered extension at its path in the seed config", func() {
			seedSpec := &gardencorev1beta1.SeedSpec{
				Provider:   gardencorev1beta1.SeedProvider{Type: "qux"},
				Backup:     &gardencorev1beta1.Backup{Provider: "lokal"},
				Ingress:    &gardencorev1beta1.Ingress{},
				DNS:        gardencorev1beta1.SeedDNS{Provider: &gardencorev1beta1.SeedDNSProvider{Type: "baz"}},
				Extensions: []gardencorev1beta1.Extension{{Type: "foo1"}},
			}

			err := admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeedSet(seedSpec, shootSpec), nil), nil)

			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered provider type: spec.template.spec.gardenlet.config.seedConfig.spec.provider.type ("qux")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered backup provider type: spec.template.spec.gardenlet.config.seedConfig.spec.backup.provider ("lokal")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered extension type: spec.template.spec.gardenlet.config.seedConfig.spec.dns.provider.type ("baz")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered extension type: spec.template.spec.gardenlet.config.seedConfig.spec.extensions[0].type ("foo1")`)))
		})

		It("should report each non-registered extension at its path in the shoot template", func() {
			shootSpec := core.ShootSpec{
				Extensions: []core.Extension{{Type: "foo1"}},
				Networking: &core.Networking{Type: new("foo2")},
				Provider: core.Provider{
					Type: "qux",
					Workers: []core.Worker{
						{
							CRI: &core.CRI{Name: "cri", ContainerRuntimes: []core.ContainerRuntime{{Type: "cr1"}}},
							Machine: core.Machine{
								Image: &core.ShootMachineImage{Name: "foo3"},
							},
						},
					},
				},
			}
			seedSpec := seedSpec.DeepCopy()
			seedSpec.Provider.Type = "foo"

			err := admissionHandler.Validate(context.TODO(), newAttributes(newManagedSeedSet(seedSpec, shootSpec), nil), nil)

			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered provider type: spec.shootTemplate.spec.provider.type ("qux")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered networking type: spec.shootTemplate.spec.networking.type ("foo2")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered extension type: spec.shootTemplate.spec.extensions[0].type ("foo1")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered container runtime type: spec.shootTemplate.spec.provider.workers[0].cri.containerRuntimes[0].type ("cr1")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered operating system type: spec.shootTemplate.spec.provider.workers[0].machine.image.name ("foo3")`)))
			Expect(err).NotTo(MatchError(ContainSubstring("spec.template")))
		})

		It("should report non-registered extensions in both templates", func() {
			managedSeedSet := newManagedSeedSet(&seedSpec, shootSpec)
			managedSeedSet.Spec.Template.Spec.Gardenlet.Config.(*gardenletconfigv1alpha1.GardenletConfiguration).SeedConfig.Spec.Extensions = []gardencorev1beta1.Extension{{Type: "foo1"}}
			managedSeedSet.Spec.ShootTemplate.Spec.Extensions = []core.Extension{{Type: "foo2"}}

			err := admissionHandler.Validate(context.TODO(), newAttributes(managedSeedSet, nil), nil)

			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered extension type: spec.template.spec.gardenlet.config.seedConfig.spec.extensions[0].type ("foo1")`)))
			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered extension type: spec.shootTemplate.spec.extensions[0].type ("foo2")`)))
		})

		It("should do nothing because the templates have not changed", func() {
			oldManagedSeedSet := newManagedSeedSet(&seedSpec, shootSpec)
			oldManagedSeedSet.Spec.Template.Spec.Gardenlet.Config.(*gardenletconfigv1alpha1.GardenletConfiguration).SeedConfig.Spec.Extensions = []gardencorev1beta1.Extension{{Type: "foo1"}}
			oldManagedSeedSet.Spec.ShootTemplate.Spec.Extensions = []core.Extension{{Type: "foo2"}}
			managedSeedSet := oldManagedSeedSet.DeepCopy()
			managedSeedSet.Spec.Replicas = new(int32(2))

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(managedSeedSet, oldManagedSeedSet), nil)).To(Succeed())
		})

		It("should only check the shoot template because the seed config has not changed", func() {
			oldManagedSeedSet := newManagedSeedSet(&seedSpec, shootSpec)
			oldManagedSeedSet.Spec.Template.Spec.Gardenlet.Config.(*gardenletconfigv1alpha1.GardenletConfiguration).SeedConfig.Spec.Extensions = []gardencorev1beta1.Extension{{Type: "foo1"}}
			managedSeedSet := oldManagedSeedSet.DeepCopy()
			managedSeedSet.Spec.ShootTemplate.Spec.Extensions = []core.Extension{{Type: "foo2"}}

			err := admissionHandler.Validate(context.TODO(), newAttributes(managedSeedSet, oldManagedSeedSet), nil)

			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered extension type: spec.shootTemplate.spec.extensions[0].type ("foo2")`)))
			Expect(err).NotTo(MatchError(ContainSubstring("spec.template")))
		})

		It("should only check the seed config because the shoot template has not changed", func() {
			oldManagedSeedSet := newManagedSeedSet(&seedSpec, shootSpec)
			oldManagedSeedSet.Spec.ShootTemplate.Spec.Extensions = []core.Extension{{Type: "foo2"}}
			managedSeedSet := oldManagedSeedSet.DeepCopy()
			managedSeedSet.Spec.Template.Spec.Gardenlet.Config.(*gardenletconfigv1alpha1.GardenletConfiguration).SeedConfig.Spec.Extensions = []gardencorev1beta1.Extension{{Type: "foo1"}}

			err := admissionHandler.Validate(context.TODO(), newAttributes(managedSeedSet, oldManagedSeedSet), nil)

			Expect(err).To(MatchError(ContainSubstring(`given ManagedSeedSet uses non-registered extension type: spec.template.spec.gardenlet.config.seedConfig.spec.extensions[0].type ("foo1")`)))
			Expect(err).NotTo(MatchError(ContainSubstring("spec.shootTemplate")))
		})

		It("should allow to create the object without a gardenlet config", func() {
			managedSeedSet := newManagedSeedSet(nil, shootSpec)
			managedSeedSet.Spec.Template.Spec.Gardenlet.Config = nil

			Expect(admissionHandler.Validate(context.TODO(), newAttributes(managedSeedSet, nil), nil)).To(Succeed())
		})
	})

	Context("Shoot", func() {
		var shoot = &core.Shoot{
			ObjectMeta: metav1.ObjectMeta{
				Name: "shoot",
			},
			Spec: core.ShootSpec{
				DNS: &core.DNS{
					Providers: []core.DNSProvider{
						{Type: new("foo-1")},
						{Type: new("foo0")},
						{Type: new("unmanaged")},
					},
				},
				Extensions: []core.Extension{
					{Type: "foo1"},
					{Type: "foo2"},
				},
				Networking: &core.Networking{
					Type: new("foo3"),
				},
				Provider: core.Provider{
					Type: "foo4",
					Workers: []core.Worker{
						{
							Machine: core.Machine{
								Image: &core.ShootMachineImage{
									Name: "foo5",
								},
							},
							ControlPlane: &core.WorkerControlPlane{
								Exposure: &core.Exposure{
									Extension: &core.ExtensionExposure{
										Type: new("foo-exposure"),
									},
								},
							},
						},
						{
							CRI: &core.CRI{Name: "cri",
								ContainerRuntimes: []core.ContainerRuntime{{Type: "cr1"}, {Type: "cr2"}}},
							Machine: core.Machine{
								Image: &core.ShootMachineImage{
									Name: "foo6",
								},
							},
						},
					},
				},
			},
		}

		var (
			kindToTypes = []struct {
				extensionKind, extensionType string
				clusterCompatibility         []gardencorev1beta1.ClusterType
			}{
				{extensionsv1alpha1.ControlPlaneResource, shoot.Spec.Provider.Type, nil},
				{extensionsv1alpha1.ExtensionResource, shoot.Spec.Extensions[0].Type, []gardencorev1beta1.ClusterType{"shoot"}},
				{extensionsv1alpha1.ExtensionResource, shoot.Spec.Extensions[1].Type, []gardencorev1beta1.ClusterType{"shoot", "seed"}},
				{extensionsv1alpha1.ExtensionResource, "foo3", []gardencorev1beta1.ClusterType{"seed"}},
				{extensionsv1alpha1.InfrastructureResource, shoot.Spec.Provider.Type, nil},
				{extensionsv1alpha1.NetworkResource, *shoot.Spec.Networking.Type, nil},
				{extensionsv1alpha1.OperatingSystemConfigResource, shoot.Spec.Provider.Workers[0].Machine.Image.Name, nil},
				{extensionsv1alpha1.OperatingSystemConfigResource, shoot.Spec.Provider.Workers[1].Machine.Image.Name, nil},
				{extensionsv1alpha1.WorkerResource, shoot.Spec.Provider.Type, nil},
				{extensionsv1alpha1.ContainerRuntimeResource, shoot.Spec.Provider.Workers[1].CRI.ContainerRuntimes[0].Type, nil},
				{extensionsv1alpha1.ContainerRuntimeResource, shoot.Spec.Provider.Workers[1].CRI.ContainerRuntimes[1].Type, nil},
				{extensionsv1alpha1.SelfHostedShootExposureResource, *shoot.Spec.Provider.Workers[0].ControlPlane.Exposure.Extension.Type, nil},
			}
			registerAllExtensions = func() {
				for _, registration := range kindToTypes {
					controllerRegistration := createControllerRegistrationForKindType(registration.extensionKind, registration.extensionType, true, nil, registration.clusterCompatibility...)
					Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(controllerRegistration)).To(Succeed())
				}
			}
		)

		It("should allow to create the object", func() {
			registerAllExtensions()

			attrs := admission.NewAttributesRecord(shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).NotTo(HaveOccurred())
		})

		It("should prevent the object from being created because some extension is not registered", func() {
			for _, registration := range kindToTypes {
				if !sets.New(registration.clusterCompatibility...).Has("shoot") {
					continue
				}

				registerAllExtensions()

				controllerRegistration := createControllerRegistrationForKindType(registration.extensionKind, registration.extensionType, true, nil)
				Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Delete(controllerRegistration)).To(Succeed())

				attrs := admission.NewAttributesRecord(shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)

				Expect(err).To(HaveOccurred(), fmt.Sprintf("expected that extension %s is not registered", controllerRegistration.Name))
				Expect(err.Error()).To(ContainSubstring(registration.extensionType))
			}
		})

		It("should prevent the object from being created because extension is not compatible with shoot", func() {
			shoot.Spec.Extensions = append(shoot.Spec.Extensions, core.Extension{Type: "foo3"})
			registerAllExtensions()

			attrs := admission.NewAttributesRecord(shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).To(MatchError(ContainSubstring(`Shoot uses non-registered extension type: spec.extensions[2].type ("foo3")`)))
		})

		It("should prevent the object from being created because no extension type is registered", func() {
			attrs := admission.NewAttributesRecord(shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

			err := admissionHandler.Validate(context.TODO(), attrs, nil)

			Expect(err).To(HaveOccurred())
		})

		It("should do nothing because the spec has not changed", func() {
			attrs := admission.NewAttributesRecord(shoot, shoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)
			Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
		})

		Context("Workerless Shoot", func() {
			It("should prevent the object from being created because the extension type doesn't support workerless Shoots", func() {
				var (
					nonSupportedType      = "non-supported"
					nonSupportedExtension = createControllerRegistrationForKindType(extensionsv1alpha1.ExtensionResource, nonSupportedType, true, new(false))

					shoot = &core.Shoot{
						Spec: core.ShootSpec{
							Extensions: []core.Extension{
								{
									Type: nonSupportedType,
								},
							},
						},
					}
				)

				Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(nonSupportedExtension)).To(Succeed())

				attrs := admission.NewAttributesRecord(shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)

				Expect(err).To(HaveOccurred())
				Expect(err).To(MatchError(ContainSubstring("given Shoot is workerless and uses non-supported extension type: spec.extensions[0].type (%q)", nonSupportedType)))
			})

			It("should prevent the object from being created because the extension type doesn't specify WorkerlessSupported field for workerless Shoots", func() {
				var (
					nonSupportedType      = "non-supported"
					nonSupportedExtension = createControllerRegistrationForKindType(extensionsv1alpha1.ExtensionResource, nonSupportedType, true, nil)
					shoot                 = &core.Shoot{
						Spec: core.ShootSpec{
							Extensions: []core.Extension{
								{
									Type: nonSupportedType,
								},
							},
						},
					}
				)

				Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(nonSupportedExtension)).To(Succeed())

				attrs := admission.NewAttributesRecord(shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)

				Expect(err).To(HaveOccurred())
				Expect(err).To(MatchError(ContainSubstring("given Shoot is workerless and uses non-supported extension type: spec.extensions[0].type (%q)", nonSupportedType)))
			})

			It("should allow object creation because the extension type supports workerless Shoots", func() {
				var (
					supportedType      = "supported"
					supportedExtension = createControllerRegistrationForKindType(extensionsv1alpha1.ExtensionResource, supportedType, true, new(true))
					shoot              = &core.Shoot{
						Spec: core.ShootSpec{
							Extensions: []core.Extension{
								{
									Type: supportedType,
								},
							},
						},
					}
				)

				Expect(coreInformerFactory.Core().V1beta1().ControllerRegistrations().Informer().GetStore().Add(supportedExtension)).To(Succeed())

				attrs := admission.NewAttributesRecord(shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)

				Expect(err).NotTo(HaveOccurred())
			})
		})
	})

	Describe("#Register", func() {
		It("should register the plugin", func() {
			plugins := admission.NewPlugins()
			Register(plugins)

			registered := plugins.Registered()
			Expect(registered).To(HaveLen(1))
			Expect(registered).To(ContainElement("ExtensionValidator"))
		})
	})

	Describe("#NewFactory", func() {
		It("should create a new PluginFactory", func() {
			f, err := NewFactory(nil)

			Expect(f).NotTo(BeNil())
			Expect(err).ToNot(HaveOccurred())
		})
	})

	Describe("#New", func() {
		It("should only handle CREATE + UPDATE operations", func() {
			dr := New()

			Expect(dr.Handles(admission.Create)).To(BeTrue())
			Expect(dr.Handles(admission.Update)).To(BeTrue())
			Expect(dr.Handles(admission.Connect)).NotTo(BeTrue())
			Expect(dr.Handles(admission.Delete)).NotTo(BeTrue())
		})
	})

	Describe("#ValidateInitialization", func() {
		It("should return error if no ControllerRegistrationLister and BackupBucketLister are set", func() {
			dr := New()
			err := dr.ValidateInitialization()
			Expect(err).To(HaveOccurred())
		})

		It("should not return error if ControllerRegistrationLister, BackupBucketLister and core client are set", func() {
			dr := New()
			dr.SetCoreInformerFactory(gardencoreinformers.NewSharedInformerFactory(nil, 0))
			err := dr.ValidateInitialization()
			Expect(err).ToNot(HaveOccurred())
		})
	})
})

func createControllerRegistrationForKindType(extensionKind, extensionType string, primary bool, workerlessSupported *bool, clusterCompatibility ...gardencorev1beta1.ClusterType) *gardencorev1beta1.ControllerRegistration {
	return &gardencorev1beta1.ControllerRegistration{
		ObjectMeta: metav1.ObjectMeta{
			Name: extensionKind + extensionType,
		},
		Spec: gardencorev1beta1.ControllerRegistrationSpec{
			Resources: []gardencorev1beta1.ControllerResource{
				{
					Kind:                 extensionKind,
					Type:                 extensionType,
					Primary:              &primary,
					WorkerlessSupported:  workerlessSupported,
					ClusterCompatibility: clusterCompatibility,
				},
			},
		},
	}
}
