// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardenlet_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1 "github.com/gardener/gardener/pkg/apis/core/v1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	seedmanagementv1alpha1 "github.com/gardener/gardener/pkg/apis/seedmanagement/v1alpha1"
	"github.com/gardener/gardener/pkg/utils"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Gardenlet controller test", func() {
	var (
		name      string
		gardenlet *seedmanagementv1alpha1.Gardenlet
	)

	BeforeEach(func() {
		name = testID + "-" + utils.ComputeSHA256Hex([]byte(testNamespace.Name + CurrentSpecReport().LeafNodeLocation.String()))[:8]
	})

	When("the Gardenlet is owned by a Seed", func() {
		var seed *gardencorev1beta1.Seed

		BeforeEach(func() {
			gardenlet = &seedmanagementv1alpha1.Gardenlet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      name,
					Namespace: gardenNamespace.Name,
					Labels:    map[string]string{testID: testRunID},
				},
				Spec: seedmanagementv1alpha1.GardenletSpec{
					Deployment: seedmanagementv1alpha1.GardenletSelfDeployment{
						Helm: seedmanagementv1alpha1.GardenletHelm{
							OCIRepository: gardencorev1.OCIRepository{
								Ref: new("europe-docker.pkg.dev/gardener-project/releases/charts/gardener/gardenlet:v0.0.1"),
							},
						},
					},
				},
			}

			seed = &gardencorev1beta1.Seed{
				ObjectMeta: metav1.ObjectMeta{
					Name:   name,
					Labels: map[string]string{testID: testRunID},
				},
				Spec: gardencorev1beta1.SeedSpec{
					Provider: gardencorev1beta1.SeedProvider{
						Region: "region",
						Type:   "providerType",
					},
					Ingress: &gardencorev1beta1.Ingress{
						Domain: "someingress.example.com",
						Controller: gardencorev1beta1.IngressController{
							Kind: "nginx",
						},
					},
					DNS: gardencorev1beta1.SeedDNS{
						Provider: &gardencorev1beta1.SeedDNSProvider{
							Type: "providerType",
							CredentialsRef: &corev1.ObjectReference{
								APIVersion: "v1",
								Kind:       "Secret",
								Name:       "some-secret",
								Namespace:  "some-namespace",
							},
						},
						Internal: &gardencorev1beta1.SeedDNSProviderConfig{
							Type:   "providerType",
							Domain: "internal.example.com",
							CredentialsRef: corev1.ObjectReference{
								APIVersion: "v1",
								Kind:       "Secret",
								Name:       "some-secret",
								Namespace:  "some-namespace",
							},
						},
					},
					Networks: gardencorev1beta1.SeedNetworks{
						Pods:     "10.0.0.0/16",
						Services: "10.1.0.0/16",
					},
				},
			}
		})

		JustBeforeEach(func() {
			By("Create Seed")
			Expect(testClient.Create(ctx, seed)).To(Succeed())
			log.Info("Created Seed for test", "seed", client.ObjectKeyFromObject(seed))

			By("Wait until manager has observed Seed")
			Eventually(func() error {
				return mgrClient.Get(ctx, client.ObjectKeyFromObject(seed), &gardencorev1beta1.Seed{})
			}).Should(Succeed())

			By("Create Gardenlet")
			Expect(testClient.Create(ctx, gardenlet)).To(Succeed())
			log.Info("Created Gardenlet for test", "gardenlet", client.ObjectKeyFromObject(gardenlet))

			DeferCleanup(func() {
				By("Delete Gardenlet")
				Expect(testClient.Delete(ctx, gardenlet)).To(Or(Succeed(), BeNotFoundError()))

				By("Delete Seed")
				Expect(testClient.Delete(ctx, seed)).To(Or(Succeed(), BeNotFoundError()))
			})
		})

		It("should set the controlling owner reference to the Seed", func() {
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(gardenlet), gardenlet)).To(Succeed())
				g.Expect(gardenlet.OwnerReferences).To(ConsistOf(metav1.OwnerReference{
					APIVersion:         "core.gardener.cloud/v1beta1",
					Kind:               "Seed",
					Name:               seed.Name,
					UID:                seed.UID,
					Controller:         new(true),
					BlockOwnerDeletion: new(true),
				}))
			}).Should(Succeed())
		})
	})

	When("the Gardenlet is owned by a self-hosted Shoot", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Name:      name,
					Namespace: gardenNamespace.Name,
					Labels:    map[string]string{testID: testRunID},
				},
				Spec: gardencorev1beta1.ShootSpec{
					CloudProfileName:  new("test-cloudprofile"),
					SecretBindingName: new("my-provider-account"),
					Region:            "foo-region",
					Provider: gardencorev1beta1.Provider{
						Type: "test-provider",
						Workers: []gardencorev1beta1.Worker{
							{
								Name:         "cp",
								Minimum:      1,
								Maximum:      1,
								ControlPlane: &gardencorev1beta1.WorkerControlPlane{},
								Machine: gardencorev1beta1.Machine{
									Type: "large",
									Image: &gardencorev1beta1.ShootMachineImage{
										Name:    "some-image",
										Version: new("1.0.0"),
									},
								},
							},
							{
								Name:    "worker",
								Minimum: 1,
								Maximum: 1,
								Machine: gardencorev1beta1.Machine{
									Type: "large",
									Image: &gardencorev1beta1.ShootMachineImage{
										Name:    "some-image",
										Version: new("1.0.0"),
									},
								},
							},
						},
					},
					Kubernetes: gardencorev1beta1.Kubernetes{Version: "1.31.1"},
					Networking: &gardencorev1beta1.Networking{Type: new("foo-networking")},
				},
			}

			gardenlet = &seedmanagementv1alpha1.Gardenlet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "self-hosted-shoot-" + name,
					Namespace: gardenNamespace.Name,
					Labels:    map[string]string{testID: testRunID},
				},
				Spec: seedmanagementv1alpha1.GardenletSpec{
					Deployment: seedmanagementv1alpha1.GardenletSelfDeployment{
						Helm: seedmanagementv1alpha1.GardenletHelm{
							OCIRepository: gardencorev1.OCIRepository{
								Ref: new("europe-docker.pkg.dev/gardener-project/releases/charts/gardener/gardenlet:v0.0.1"),
							},
						},
					},
				},
			}
		})

		JustBeforeEach(func() {
			By("Create Shoot")
			Expect(testClient.Create(ctx, shoot)).To(Succeed())
			log.Info("Created Shoot for test", "shoot", client.ObjectKeyFromObject(shoot))

			By("Wait until manager has observed Shoot")
			Eventually(func() error {
				return mgrClient.Get(ctx, client.ObjectKeyFromObject(shoot), &gardencorev1beta1.Shoot{})
			}).Should(Succeed())

			By("Create Gardenlet")
			Expect(testClient.Create(ctx, gardenlet)).To(Succeed())
			log.Info("Created Gardenlet for test", "gardenlet", client.ObjectKeyFromObject(gardenlet))

			DeferCleanup(func() {
				By("Delete Gardenlet")
				Expect(testClient.Delete(ctx, gardenlet)).To(Or(Succeed(), BeNotFoundError()))

				By("Delete Shoot")
				Expect(testClient.Delete(ctx, shoot)).To(Or(Succeed(), BeNotFoundError()))
			})
		})

		It("should set the controlling owner reference to the Shoot", func() {
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(gardenlet), gardenlet)).To(Succeed())
				g.Expect(gardenlet.OwnerReferences).To(ConsistOf(metav1.OwnerReference{
					APIVersion:         "core.gardener.cloud/v1beta1",
					Kind:               "Shoot",
					Name:               shoot.Name,
					UID:                shoot.UID,
					Controller:         new(true),
					BlockOwnerDeletion: new(true),
				}))
			}).Should(Succeed())
		})
	})

	When("the Gardenlet is created before its owning Seed", func() {
		var seed *gardencorev1beta1.Seed

		BeforeEach(func() {
			gardenlet = &seedmanagementv1alpha1.Gardenlet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      name,
					Namespace: gardenNamespace.Name,
					Labels:    map[string]string{testID: testRunID},
				},
				Spec: seedmanagementv1alpha1.GardenletSpec{
					Deployment: seedmanagementv1alpha1.GardenletSelfDeployment{
						Helm: seedmanagementv1alpha1.GardenletHelm{
							OCIRepository: gardencorev1.OCIRepository{
								Ref: new("europe-docker.pkg.dev/gardener-project/releases/charts/gardener/gardenlet:v0.0.1"),
							},
						},
					},
				},
			}

			seed = &gardencorev1beta1.Seed{
				ObjectMeta: metav1.ObjectMeta{
					Name:   name,
					Labels: map[string]string{testID: testRunID},
				},
				Spec: gardencorev1beta1.SeedSpec{
					Provider: gardencorev1beta1.SeedProvider{
						Region: "region",
						Type:   "providerType",
					},
					Ingress: &gardencorev1beta1.Ingress{
						Domain: "someingress.example.com",
						Controller: gardencorev1beta1.IngressController{
							Kind: "nginx",
						},
					},
					DNS: gardencorev1beta1.SeedDNS{
						Provider: &gardencorev1beta1.SeedDNSProvider{
							Type: "providerType",
							CredentialsRef: &corev1.ObjectReference{
								APIVersion: "v1",
								Kind:       "Secret",
								Name:       "some-secret",
								Namespace:  "some-namespace",
							},
						},
						Internal: &gardencorev1beta1.SeedDNSProviderConfig{
							Type:   "providerType",
							Domain: "internal.example.com",
							CredentialsRef: corev1.ObjectReference{
								APIVersion: "v1",
								Kind:       "Secret",
								Name:       "some-secret",
								Namespace:  "some-namespace",
							},
						},
					},
					Networks: gardencorev1beta1.SeedNetworks{
						Pods:     "10.0.0.0/16",
						Services: "10.1.0.0/16",
					},
				},
			}
		})

		JustBeforeEach(func() {
			By("Create Gardenlet")
			Expect(testClient.Create(ctx, gardenlet)).To(Succeed())
			log.Info("Created Gardenlet for test", "gardenlet", client.ObjectKeyFromObject(gardenlet))

			DeferCleanup(func() {
				By("Delete Gardenlet")
				Expect(testClient.Delete(ctx, gardenlet)).To(Or(Succeed(), BeNotFoundError()))

				By("Delete Seed")
				Expect(testClient.Delete(ctx, seed)).To(Or(Succeed(), BeNotFoundError()))
			})
		})

		It("should set the controlling owner reference once the Seed appears", func() {
			By("Ensure no owner reference is set while the Seed does not exist")
			Consistently(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(gardenlet), gardenlet)).To(Succeed())
				g.Expect(gardenlet.OwnerReferences).To(BeEmpty())
			}).Should(Succeed())

			By("Create Seed")
			Expect(testClient.Create(ctx, seed)).To(Succeed())
			log.Info("Created Seed for test", "seed", client.ObjectKeyFromObject(seed))

			By("Ensure the owner reference is set once the Seed exists")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(gardenlet), gardenlet)).To(Succeed())
				g.Expect(gardenlet.OwnerReferences).To(ConsistOf(metav1.OwnerReference{
					APIVersion:         "core.gardener.cloud/v1beta1",
					Kind:               "Seed",
					Name:               seed.Name,
					UID:                seed.UID,
					Controller:         new(true),
					BlockOwnerDeletion: new(true),
				}))
			}).Should(Succeed())
		})
	})
})
