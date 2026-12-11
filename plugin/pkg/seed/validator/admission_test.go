// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validator_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authentication/user"
	kubeinformers "k8s.io/client-go/informers"

	"github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	gardencoreinformers "github.com/gardener/gardener/pkg/client/core/informers/externalversions"
	gardensecurityinformers "github.com/gardener/gardener/pkg/client/security/informers/externalversions"
	"github.com/gardener/gardener/pkg/features"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
	. "github.com/gardener/gardener/plugin/pkg/seed/validator"
)

var _ = Describe("validator", func() {
	Describe("#Admit", func() {
		var (
			admissionHandler        *ValidateSeed
			coreInformerFactory     gardencoreinformers.SharedInformerFactory
			kubeInformerFactory     kubeinformers.SharedInformerFactory
			securityInformerFactory gardensecurityinformers.SharedInformerFactory
			backupBucket            gardencorev1beta1.BackupBucket
			seed                    core.Seed
			shoot                   gardencorev1beta1.Shoot

			backupBucketName     = "backupbucket"
			seedName             = "seed"
			namespaceName        = "garden-my-project"
			workloadIdentityName = "workload-identity"
			providerType         = "provider"

			seedBase = core.Seed{
				ObjectMeta: metav1.ObjectMeta{
					Name: seedName,
				},
				Spec: core.SeedSpec{
					DNS: core.SeedDNS{
						Internal: &core.SeedDNSProviderConfig{
							Domain: "internal.example.com",
						},
					},
				},
			}
			shootBase = gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "shoot",
					Namespace: namespaceName,
				},
				Spec: gardencorev1beta1.ShootSpec{
					CloudProfileName:  new("profile"),
					Region:            "europe",
					SecretBindingName: new("my-secret"),
					SeedName:          &seedName,
				},
			}

			backupBucketBase = gardencorev1beta1.BackupBucket{
				ObjectMeta: metav1.ObjectMeta{
					Name: backupBucketName,
				},
			}
		)

		BeforeEach(func() {
			backupBucket = backupBucketBase
			seed = seedBase
			shoot = *shootBase.DeepCopy()

			admissionHandler = New()
			admissionHandler.AssignReadyFunc(func() bool { return true })
			coreInformerFactory = gardencoreinformers.NewSharedInformerFactory(nil, 0)
			kubeInformerFactory = kubeinformers.NewSharedInformerFactory(nil, 0)
			securityInformerFactory = gardensecurityinformers.NewSharedInformerFactory(nil, 0)
			admissionHandler.SetCoreInformerFactory(coreInformerFactory)
			admissionHandler.SetKubeInformerFactory(kubeInformerFactory)
			admissionHandler.SetSecurityInformerFactory(securityInformerFactory)
		})

		Context("Seed Update", func() {
			var oldSeed, newSeed *core.Seed

			Context("Zones", func() {
				BeforeEach(func() {
					oldSeed = seedBase.DeepCopy()
					newSeed = seedBase.DeepCopy()

					oldSeed.Spec.Provider.Zones = []string{"1", "2"}
					newSeed.Spec.Provider.Zones = []string{"2"}
				})

				It("should allow zone removal when there are no shoots", func() {
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})

				It("should forbid zone removal when there are shoots", func() {
					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(&shoot)).To(Succeed())
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
				})
			})

			Context("Internal Domain", func() {
				BeforeEach(func() {
					oldSeed = seedBase.DeepCopy()
					newSeed = seedBase.DeepCopy()

					oldSeed.Spec.DNS.Internal = &core.SeedDNSProviderConfig{
						Domain: "foo.bar",
					}
					newSeed.Spec.DNS.Internal = &core.SeedDNSProviderConfig{
						Domain: "bar.foo",
					}
				})

				It("should allow internal domain change when there are no shoots", func() {
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})

				It("should forbid internal domain change when there are shoots", func() {
					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(&shoot)).To(Succeed())
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
				})

				Context("with the MutableShootDomains feature gate", func() {
					BeforeEach(func() {
						DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.MutableShootDomains, true))
					})

					It("should allow the removal of an internal domain that the shoots do not use", func() {
						oldSeed.Spec.DNS.InternalDomains = []core.SeedDNSProviderConfig{{Domain: "bar.foo"}, {Domain: "foo.bar"}}
						newSeed.Spec.DNS.InternalDomains = []core.SeedDNSProviderConfig{{Domain: "bar.foo"}}
						oldSeed.Spec.DNS.Internal.Domain = "bar.foo"
						Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(&shoot)).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})

					It("should forbid the removal of an internal domain before the gardenlet observed the current generation", func() {
						oldSeed.Spec.DNS.InternalDomains = []core.SeedDNSProviderConfig{{Domain: "bar.foo"}, {Domain: "foo.bar"}}
						newSeed.Spec.DNS.InternalDomains = []core.SeedDNSProviderConfig{{Domain: "bar.foo"}}
						oldSeed.Spec.DNS.Internal.Domain = "bar.foo"
						oldSeed.Generation = 2
						oldSeed.Status.ObservedGeneration = 1
						attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(MatchError(ContainSubstring("before the gardenlet has observed the current generation")))
					})

					It("should allow the seed's own gardenlet to remove an internal domain before it observed the current generation", func() {
						oldSeed.Spec.DNS.InternalDomains = []core.SeedDNSProviderConfig{{Domain: "bar.foo"}, {Domain: "foo.bar"}}
						newSeed.Spec.DNS.InternalDomains = []core.SeedDNSProviderConfig{{Domain: "bar.foo"}}
						oldSeed.Spec.DNS.Internal.Domain = "bar.foo"
						oldSeed.Generation = 2
						oldSeed.Status.ObservedGeneration = 1
						gardenlet := &user.DefaultInfo{Name: v1beta1constants.SeedUserNamePrefix + seed.Name, Groups: []string{v1beta1constants.SeedsGroup}}
						attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, gardenlet)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})

					It("should forbid the gardenlet of another seed to remove an internal domain before the gardenlet observed the current generation", func() {
						oldSeed.Spec.DNS.InternalDomains = []core.SeedDNSProviderConfig{{Domain: "bar.foo"}, {Domain: "foo.bar"}}
						newSeed.Spec.DNS.InternalDomains = []core.SeedDNSProviderConfig{{Domain: "bar.foo"}}
						oldSeed.Spec.DNS.Internal.Domain = "bar.foo"
						oldSeed.Generation = 2
						oldSeed.Status.ObservedGeneration = 1
						gardenlet := &user.DefaultInfo{Name: v1beta1constants.SeedUserNamePrefix + "other-seed", Groups: []string{v1beta1constants.SeedsGroup}}
						attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, gardenlet)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(MatchError(ContainSubstring("before the gardenlet has observed the current generation")))
					})

					It("should forbid internal domain change when a shoot uses the former internal domain", func() {
						shoot.Status.AdvertisedAddresses = []gardencorev1beta1.ShootAdvertisedAddress{
							{Name: v1beta1constants.AdvertisedAddressInternal, URL: "https://api.shoot.project.internal.foo.bar"},
						}
						Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(&shoot)).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
					})

					It("should forbid the disable of the internal domain when a shoot on the seed has no managed external domain", func() {
						newSeed.Spec.DNS.Internal.Domain = oldSeed.Spec.DNS.Internal.Domain
						newSeed.Spec.DNS.InternalDomainEnabled = new(false)
						Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(&shoot)).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(MatchError(ContainSubstring("cannot disable the internal domain")))
					})
				})
			})

			Context("Default Domains", func() {
				BeforeEach(func() {
					oldSeed = seedBase.DeepCopy()
					newSeed = seedBase.DeepCopy()

					oldSeed.Spec.DNS.Defaults = []core.SeedDNSProviderConfig{
						{
							Type:   "aws-route53",
							Domain: "example.com",
						},
						{
							Type:   "gcp-clouddns",
							Domain: "test.com",
						},
					}
					newSeed.Spec.DNS.Defaults = []core.SeedDNSProviderConfig{
						{
							Type:   "aws-route53",
							Domain: "example.com",
						},
					}
				})

				It("should allow default domains addition when there are no shoots", func() {
					newSeed.Spec.DNS.Defaults = append(newSeed.Spec.DNS.Defaults, core.SeedDNSProviderConfig{
						Type:   "azure-dns",
						Domain: "new.com",
					})
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})

				It("should allow default domains addition when there are shoots", func() {
					newSeed.Spec.DNS.Defaults = append(newSeed.Spec.DNS.Defaults, core.SeedDNSProviderConfig{
						Type:   "azure-dns",
						Domain: "new.com",
					})
					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(&shoot)).To(Succeed())
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})

				It("should allow default domains removal when there are no shoots", func() {
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})

				It("should allow default domains removal when there are shoots but the removed domain is not used", func() {
					shootWithDifferentDomain := shoot.DeepCopy()
					shootWithDifferentDomain.Spec.DNS = &gardencorev1beta1.DNS{
						Domain: new("my-shoot.unused.com"),
					}
					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shootWithDifferentDomain)).To(Succeed())
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})

				It("should forbid default domains removal when there are shoots using the removed domain", func() {
					shootUsingRemovedDomain := shoot.DeepCopy()
					shootUsingRemovedDomain.Spec.DNS = &gardencorev1beta1.DNS{
						Domain: new("my-shoot.test.com"),
					}
					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shootUsingRemovedDomain)).To(Succeed())
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
				})

				It("should allow default domains modification when domain change does not affect shoots", func() {
					newSeed.Spec.DNS.Defaults[0].Type = "cloudflare"
					shootWithDifferentDomain := shoot.DeepCopy()
					shootWithDifferentDomain.Spec.DNS = &gardencorev1beta1.DNS{
						Domain: new("my-shoot.other.com"),
					}
					Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(shootWithDifferentDomain)).To(Succeed())
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})
			})

			Context("Backup provider with WorkloadIdentity credentials", func() {
				BeforeEach(func() {
					oldSeed = seedBase.DeepCopy()
					oldSeed.Spec.Backup = &core.Backup{
						Provider: providerType,
						CredentialsRef: &corev1.ObjectReference{
							APIVersion: "security.gardener.cloud/v1alpha1",
							Kind:       "WorkloadIdentity",
							Namespace:  namespaceName,
							Name:       workloadIdentityName,
						},
					}
					newSeed = oldSeed.DeepCopy()

					workloadIdentity := &securityv1alpha1.WorkloadIdentity{
						ObjectMeta: metav1.ObjectMeta{
							Name:        workloadIdentityName,
							Namespace:   namespaceName,
							Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: seedName},
						},
						Spec: securityv1alpha1.WorkloadIdentitySpec{
							TargetSystem: securityv1alpha1.TargetSystem{
								Type: providerType,
							},
						},
					}
					Expect(securityInformerFactory.Security().V1alpha1().WorkloadIdentities().Informer().GetStore().Add(workloadIdentity)).To(Succeed())
				})

				It("should allow WorkloadIdentity with provider same as Seed backup provider to be used as backup credentials", func() {
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})

				It("should forbid WorkloadIdentity of provider other than Seed backup provider to be used as backup credentials", func() {
					newSeed.Spec.Backup.Provider = "anotherProvider"
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					err := admissionHandler.Validate(context.TODO(), attrs, nil)
					Expect(err).To(BeForbiddenError())
					Expect(err).To(MatchError(ContainSubstring("seed using backup of type \"anotherProvider\" cannot use WorkloadIdentity of type \"provider\"")))
				})
			})

			Context("LabelSelfHostedShootCluster label", func() {
				BeforeEach(func() {
					oldSeed = seedBase.DeepCopy()
					newSeed = seedBase.DeepCopy()
				})

				It("should allow adding the label", func() {
					metav1.SetMetaDataLabel(&newSeed.ObjectMeta, "seed.gardener.cloud/self-hosted-shoot-cluster", "true")
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})

				It("should forbid removing the label once set", func() {
					metav1.SetMetaDataLabel(&oldSeed.ObjectMeta, "seed.gardener.cloud/self-hosted-shoot-cluster", "true")
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
				})

				It("should allow keeping the label", func() {
					metav1.SetMetaDataLabel(&oldSeed.ObjectMeta, "seed.gardener.cloud/self-hosted-shoot-cluster", "true")
					metav1.SetMetaDataLabel(&newSeed.ObjectMeta, "seed.gardener.cloud/self-hosted-shoot-cluster", "true")
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})
			})

			When("AllowlistSeedReferences feature gate", func() {
				var newSeed *core.Seed

				BeforeEach(func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.AllowlistSeedReferences, true))
					newSeed = seedBase.DeepCopy()
				})

				It("should pass when feature gate is disabled", func() {
					DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.AllowlistSeedReferences, false))
					newSeed.Spec.Backup = &core.Backup{
						Provider: providerType,
						CredentialsRef: &corev1.ObjectReference{
							APIVersion: corev1.SchemeGroupVersion.String(),
							Kind:       "Secret",
							Namespace:  namespaceName,
							Name:       "backup-secret",
						},
					}
					attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})

				It("should pass when the seed is being deleted and the spec is unchanged (finalizer removal)", func() {
					now := metav1.Now()
					newSeed.DeletionTimestamp = &now
					newSeed.Spec.Backup = &core.Backup{
						Provider: providerType,
						CredentialsRef: &corev1.ObjectReference{
							APIVersion: corev1.SchemeGroupVersion.String(),
							Kind:       "Secret",
							Namespace:  namespaceName,
							Name:       "backup-secret",
						},
					}
					oldSeed := newSeed.DeepCopy()
					oldSeed.DeletionTimestamp = nil
					// No annotation — would be rejected for a live Seed; must not block finalizer removal.
					Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{Name: "backup-secret", Namespace: namespaceName},
					})).To(Succeed())
					attrs := admission.NewAttributesRecord(newSeed, oldSeed, core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
				})

				It("should forbid when the seed is being deleted but the spec changed to a non-allowlisted reference", func() {
					now := metav1.Now()
					newSeed.DeletionTimestamp = &now
					newSeed.Spec.Backup = &core.Backup{
						Provider: providerType,
						CredentialsRef: &corev1.ObjectReference{
							APIVersion: corev1.SchemeGroupVersion.String(),
							Kind:       "Secret",
							Namespace:  namespaceName,
							Name:       "backup-secret",
						},
					}
					// No annotation on the secret.
					Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{Name: "backup-secret", Namespace: namespaceName},
					})).To(Succeed())
					attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
				})

				When("spec.backup.credentialsRef is a Secret", func() {
					BeforeEach(func() {
						newSeed.Spec.Backup = &core.Backup{
							Provider: providerType,
							CredentialsRef: &corev1.ObjectReference{
								APIVersion: corev1.SchemeGroupVersion.String(),
								Kind:       "Secret",
								Namespace:  namespaceName,
								Name:       "backup-secret",
							},
						}
					})

					It("should allow when annotation lists the seed name", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{
								Name:        "backup-secret",
								Namespace:   namespaceName,
								Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: seedName},
							},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})

					It("should allow when annotation contains wildcard", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{
								Name:        "backup-secret",
								Namespace:   namespaceName,
								Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: "*"},
							},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})

					It("should allow when annotation is a comma-separated list containing the seed name", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{
								Name:        "backup-secret",
								Namespace:   namespaceName,
								Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: "other-seed, " + seedName + ", yet-another"},
							},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})

					It("should forbid when annotation is missing", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{Name: "backup-secret", Namespace: namespaceName},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
					})

					It("should forbid when annotation lists a different seed name", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{
								Name:        "backup-secret",
								Namespace:   namespaceName,
								Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: "other-seed"},
							},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
					})

					It("should forbid when Secret does not exist", func() {
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
					})
				})

				When("spec.dns.provider.credentialsRef is a Secret", func() {
					BeforeEach(func() {
						newSeed.Spec.DNS.Provider = &core.SeedDNSProvider{
							Type: "provider",
							CredentialsRef: &corev1.ObjectReference{
								APIVersion: corev1.SchemeGroupVersion.String(),
								Kind:       "Secret",
								Namespace:  namespaceName,
								Name:       "dns-provider-secret",
							},
						}
					})

					It("should forbid when annotation is missing", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{Name: "dns-provider-secret", Namespace: namespaceName},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
					})

					It("should allow when annotation lists the seed name", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{
								Name:        "dns-provider-secret",
								Namespace:   namespaceName,
								Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: seedName},
							},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})
				})

				When("spec.dns.internal.credentialsRef is a Secret", func() {
					BeforeEach(func() {
						newSeed.Spec.DNS.Internal = &core.SeedDNSProviderConfig{
							CredentialsRef: corev1.ObjectReference{
								APIVersion: corev1.SchemeGroupVersion.String(),
								Kind:       "Secret",
								Namespace:  namespaceName,
								Name:       "dns-internal-secret",
							},
						}
					})

					It("should forbid when annotation is missing", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{Name: "dns-internal-secret", Namespace: namespaceName},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
					})

					It("should allow when annotation lists the seed name", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{
								Name:        "dns-internal-secret",
								Namespace:   namespaceName,
								Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: seedName},
							},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})
				})

				When("spec.dns.internalDomains[].credentialsRef is a Secret", func() {
					BeforeEach(func() {
						newSeed.Spec.DNS.InternalDomains = []core.SeedDNSProviderConfig{
							*newSeed.Spec.DNS.Internal,
							{
								CredentialsRef: corev1.ObjectReference{
									APIVersion: corev1.SchemeGroupVersion.String(),
									Kind:       "Secret",
									Namespace:  namespaceName,
									Name:       "dns-former-internal-secret",
								},
							},
						}
					})

					It("should forbid when annotation is missing", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{Name: "dns-former-internal-secret", Namespace: namespaceName},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						err := admissionHandler.Validate(context.TODO(), attrs, nil)
						Expect(err).To(BeForbiddenError())
						Expect(err).To(MatchError(ContainSubstring("spec.dns.internalDomains[1].credentialsRef")))
					})

					It("should allow when annotation lists the seed name", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{
								Name:        "dns-former-internal-secret",
								Namespace:   namespaceName,
								Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: seedName},
							},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})
				})

				When("spec.dns.defaults[].credentialsRef is a Secret", func() {
					BeforeEach(func() {
						newSeed.Spec.DNS.Defaults = []core.SeedDNSProviderConfig{
							{
								CredentialsRef: corev1.ObjectReference{
									APIVersion: corev1.SchemeGroupVersion.String(),
									Kind:       "Secret",
									Namespace:  namespaceName,
									Name:       "dns-default-secret",
								},
							},
						}
					})

					It("should forbid when annotation is missing", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{Name: "dns-default-secret", Namespace: namespaceName},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
					})

					It("should allow when annotation lists the seed name", func() {
						Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
							ObjectMeta: metav1.ObjectMeta{
								Name:        "dns-default-secret",
								Namespace:   namespaceName,
								Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: seedName},
							},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})
				})

				When("spec.resources[].resourceRef is a ConfigMap", func() {
					BeforeEach(func() {
						newSeed.Spec.Resources = []core.NamedResourceReference{
							{
								Name: "my-config",
								ResourceRef: autoscalingv1.CrossVersionObjectReference{
									APIVersion: corev1.SchemeGroupVersion.String(),
									Kind:       "ConfigMap",
									Name:       "my-configmap",
								},
							},
						}
					})

					It("should forbid when annotation is missing", func() {
						Expect(kubeInformerFactory.Core().V1().ConfigMaps().Informer().GetStore().Add(&corev1.ConfigMap{
							ObjectMeta: metav1.ObjectMeta{Name: "my-configmap", Namespace: "garden"},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
					})

					It("should allow when annotation lists the seed name", func() {
						Expect(kubeInformerFactory.Core().V1().ConfigMaps().Informer().GetStore().Add(&corev1.ConfigMap{
							ObjectMeta: metav1.ObjectMeta{
								Name:        "my-configmap",
								Namespace:   "garden",
								Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: seedName},
							},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})
				})

				When("spec.resources[].resourceRef is a WorkloadIdentity", func() {
					BeforeEach(func() {
						newSeed.Spec.Resources = []core.NamedResourceReference{
							{
								Name: "my-wi",
								ResourceRef: autoscalingv1.CrossVersionObjectReference{
									APIVersion: securityv1alpha1.SchemeGroupVersion.String(),
									Kind:       "WorkloadIdentity",
									Name:       "my-workload-identity",
								},
							},
						}
					})

					It("should forbid when annotation is missing", func() {
						Expect(securityInformerFactory.Security().V1alpha1().WorkloadIdentities().Informer().GetStore().Add(&securityv1alpha1.WorkloadIdentity{
							ObjectMeta: metav1.ObjectMeta{Name: "my-workload-identity", Namespace: "garden"},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
					})

					It("should allow when annotation contains wildcard", func() {
						Expect(securityInformerFactory.Security().V1alpha1().WorkloadIdentities().Informer().GetStore().Add(&securityv1alpha1.WorkloadIdentity{
							ObjectMeta: metav1.ObjectMeta{
								Name:        "my-workload-identity",
								Namespace:   "garden",
								Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: "*"},
							},
						})).To(Succeed())
						attrs := admission.NewAttributesRecord(newSeed, seedBase.DeepCopy(), core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, nil)

						Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
					})
				})

				It("should enforce on Create as well", func() {
					createSeed := seedBase.DeepCopy()
					createSeed.Spec.Backup = &core.Backup{
						Provider: providerType,
						CredentialsRef: &corev1.ObjectReference{
							APIVersion: corev1.SchemeGroupVersion.String(),
							Kind:       "Secret",
							Namespace:  namespaceName,
							Name:       "backup-secret",
						},
					}
					Expect(kubeInformerFactory.Core().V1().Secrets().Informer().GetStore().Add(&corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{Name: "backup-secret", Namespace: namespaceName},
					})).To(Succeed())
					attrs := admission.NewAttributesRecord(createSeed, nil, core.Kind("Seed").WithVersion("version"), "", seedName, core.Resource("seeds").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

					Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(BeForbiddenError())
				})
			})
		})

		// The verification of protection is independent of the Cloud Provider (being checked before).
		Context("Seed deletion", func() {
			BeforeEach(func() {
				shoot.Spec.SeedName = &seedName
			})

			It("should disallow seed deletion because it still hosts shoot clusters", func() {
				Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(&shoot)).To(Succeed())
				attrs := admission.NewAttributesRecord(&seed, nil, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Delete, &metav1.DeleteOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)

				Expect(err).To(HaveOccurred())
				Expect(err).To(BeForbiddenError())
			})

			It("should allow seed deletion even though it is still referenced by a backupbucket (will be cleaned up during Seed reconciliation)", func() {
				backupBucket.Spec.SeedName = &seedName
				Expect(coreInformerFactory.Core().V1beta1().BackupBuckets().Informer().GetStore().Add(&backupBucket)).To(Succeed())
				attrs := admission.NewAttributesRecord(&seed, nil, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Delete, &metav1.DeleteOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)

				Expect(err).ToNot(HaveOccurred())
			})

			It("should disallow seed deletion because shoot migration is yet not finished", func() {
				shoot.Spec.SeedName = new(seedName + "-1")
				shoot.Status.SeedName = &seedName

				Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(&shoot)).To(Succeed())
				attrs := admission.NewAttributesRecord(&seed, nil, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Delete, &metav1.DeleteOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)

				Expect(err).To(HaveOccurred())
				Expect(err).To(BeForbiddenError())
			})

			It("should allow deletion of empty seed", func() {
				shoot.Spec.SeedName = new(seedName + "-1")
				Expect(coreInformerFactory.Core().V1beta1().Shoots().Informer().GetStore().Add(&shoot)).To(Succeed())
				attrs := admission.NewAttributesRecord(&seed, nil, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Delete, &metav1.DeleteOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)

				Expect(err).ToNot(HaveOccurred())
			})
		})

		Context("Seed Creation", func() {
			var seed *core.Seed

			BeforeEach(func() {
				seed = seedBase.DeepCopy()
				seed.Spec.Backup = &core.Backup{
					Provider: providerType,
					CredentialsRef: &corev1.ObjectReference{
						APIVersion: "security.gardener.cloud/v1alpha1",
						Kind:       "WorkloadIdentity",
						Namespace:  namespaceName,
						Name:       workloadIdentityName,
					},
				}

				workloadIdentity := &securityv1alpha1.WorkloadIdentity{
					ObjectMeta: metav1.ObjectMeta{
						Name:        workloadIdentityName,
						Namespace:   namespaceName,
						Annotations: map[string]string{v1beta1constants.AnnotationSeedNames: seedName},
					},
					Spec: securityv1alpha1.WorkloadIdentitySpec{
						TargetSystem: securityv1alpha1.TargetSystem{
							Type: providerType,
						},
					},
				}
				Expect(securityInformerFactory.Security().V1alpha1().WorkloadIdentities().Informer().GetStore().Add(workloadIdentity)).To(Succeed())
			})

			It("should allow WorkloadIdentity with provider same as Seed backup provider to be used as backup credentials", func() {
				attrs := admission.NewAttributesRecord(seed, nil, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				Expect(admissionHandler.Validate(context.TODO(), attrs, nil)).To(Succeed())
			})

			It("should forbid WorkloadIdentity of provider other than Seed backup provider to be used as backup credentials", func() {
				seed.Spec.Backup.Provider = "anotherProvider"
				attrs := admission.NewAttributesRecord(seed, nil, core.Kind("Seed").WithVersion("version"), "", seed.Name, core.Resource("seeds").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)

				err := admissionHandler.Validate(context.TODO(), attrs, nil)
				Expect(err).To(BeForbiddenError())
				Expect(err).To(MatchError(ContainSubstring("seed using backup of type \"anotherProvider\" cannot use WorkloadIdentity of type \"provider\"")))

			})
		})
	})

	Describe("#Register", func() {
		It("should register the plugin", func() {
			plugins := admission.NewPlugins()
			Register(plugins)

			registered := plugins.Registered()
			Expect(registered).To(HaveLen(1))
			Expect(registered).To(ContainElement("SeedValidator"))
		})
	})

	Describe("#New", func() {
		It("should handle only CREATE, UPDATE, and DELETE operations", func() {
			dr := New()
			Expect(dr.Handles(admission.Create)).To(BeTrue())
			Expect(dr.Handles(admission.Update)).To(BeTrue())
			Expect(dr.Handles(admission.Connect)).To(BeFalse())
			Expect(dr.Handles(admission.Delete)).To(BeTrue())
		})
	})

	Describe("#ValidateInitialization", func() {
		It("should return error if no ShootLister is set", func() {
			dr := New()
			dr.SetSecurityInformerFactory(gardensecurityinformers.NewSharedInformerFactory(nil, 0))

			err := dr.ValidateInitialization()

			Expect(err).To(HaveOccurred())
			Expect(err).To(MatchError("missing Shoot lister"))
		})

		It("should return error if no ConfigMapLister is set", func() {
			dr := New()
			dr.SetCoreInformerFactory(gardencoreinformers.NewSharedInformerFactory(nil, 0))
			dr.SetSecurityInformerFactory(gardensecurityinformers.NewSharedInformerFactory(nil, 0))

			err := dr.ValidateInitialization()

			Expect(err).To(HaveOccurred())
			Expect(err).To(MatchError("missing ConfigMap lister"))
		})

		It("should return error if no WorkloadIdentityLister is set", func() {
			dr := New()
			dr.SetCoreInformerFactory(gardencoreinformers.NewSharedInformerFactory(nil, 0))
			dr.SetKubeInformerFactory(kubeinformers.NewSharedInformerFactory(nil, 0))

			err := dr.ValidateInitialization()

			Expect(err).To(HaveOccurred())
			Expect(err).To(MatchError("missing WorkloadIdentity lister"))
		})

		It("should not return error if all listers are set", func() {
			dr := New()
			dr.SetCoreInformerFactory(gardencoreinformers.NewSharedInformerFactory(nil, 0))
			dr.SetKubeInformerFactory(kubeinformers.NewSharedInformerFactory(nil, 0))
			dr.SetSecurityInformerFactory(gardensecurityinformers.NewSharedInformerFactory(nil, 0))

			err := dr.ValidateInitialization()

			Expect(err).ToNot(HaveOccurred())
		})
	})
})
