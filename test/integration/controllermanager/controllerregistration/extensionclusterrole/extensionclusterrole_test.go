// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package extensionclusterrole_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("ExtensionClusterRole controller tests", func() {
	var (
		seedNamespace1               *corev1.Namespace
		extensionSA1SeedNamespace1   *corev1.ServiceAccount
		extensionSA2SeedNamespace1   *corev1.ServiceAccount
		controllerInstallationSeed1a *gardencorev1beta1.ControllerInstallation
		controllerInstallationSeed1b *gardencorev1beta1.ControllerInstallation

		seedNamespace2                   *corev1.Namespace
		customPermissionSASeedNamespace2 *corev1.ServiceAccount
		defaultSASeedNamespace2          *corev1.ServiceAccount
		controllerInstallationSeed2      *gardencorev1beta1.ControllerInstallation

		nonSeedNamespace                *corev1.Namespace
		serviceAccount1NonSeedNamespace *corev1.ServiceAccount

		extensionSAGardenNamespace         *corev1.ServiceAccount
		controllerInstallationGardenShoot  *gardencorev1beta1.ControllerInstallation
		controllerInstallationProjectShoot *gardencorev1beta1.ControllerInstallation

		projectNamespace               *corev1.Namespace
		extensionSAProjectNamespace    *corev1.ServiceAccount
		forgedSAProjectNamespace       *corev1.ServiceAccount
		nonExtensionSAProjectNamespace *corev1.ServiceAccount

		clusterRole        *rbacv1.ClusterRole
		clusterRoleBinding *rbacv1.ClusterRoleBinding
	)

	BeforeEach(func() {
		seedNamespace1 = &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "seed-bar",
				Labels: map[string]string{testID: testRunID, "gardener.cloud/role": "seed"},
			},
		}
		// Default extension ServiceAccount: name-anchored to a ControllerInstallation whose SeedRef owns the namespace.
		extensionSA1SeedNamespace1 = &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "extension-provider-foo-bar1",
				Namespace: seedNamespace1.Name,
				Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-foo"},
			},
		}
		extensionSA2SeedNamespace1 = &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "extension-provider-foo-bar2",
				Namespace: seedNamespace1.Name,
				Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-foo"},
			},
		}
		controllerInstallationSeed1a = &gardencorev1beta1.ControllerInstallation{
			ObjectMeta: metav1.ObjectMeta{Name: "provider-foo-bar1", Labels: map[string]string{testID: testRunID}},
			Spec: gardencorev1beta1.ControllerInstallationSpec{
				RegistrationRef: corev1.ObjectReference{Name: "provider-foo"},
				SeedRef:         &corev1.ObjectReference{Name: "bar"},
			},
		}
		controllerInstallationSeed1b = &gardencorev1beta1.ControllerInstallation{
			ObjectMeta: metav1.ObjectMeta{Name: "provider-foo-bar2", Labels: map[string]string{testID: testRunID}},
			Spec: gardencorev1beta1.ControllerInstallationSpec{
				RegistrationRef: corev1.ObjectReference{Name: "provider-foo"},
				SeedRef:         &corev1.ObjectReference{Name: "bar"},
			},
		}

		By("Create Seed Namespace 1, ServiceAccounts, and backing ControllerInstallations")
		Expect(testClient.Create(ctx, seedNamespace1)).To(Succeed())
		log.Info("Created Namespace for test", "namespace", client.ObjectKeyFromObject(seedNamespace1))

		Expect(testClient.Create(ctx, extensionSA1SeedNamespace1)).To(Succeed())
		log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(extensionSA1SeedNamespace1))

		Expect(testClient.Create(ctx, extensionSA2SeedNamespace1)).To(Succeed())
		log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(extensionSA2SeedNamespace1))

		Expect(testClient.Create(ctx, controllerInstallationSeed1a)).To(Succeed())
		log.Info("Created ControllerInstallation for test", "controllerInstallation", client.ObjectKeyFromObject(controllerInstallationSeed1a))

		Expect(testClient.Create(ctx, controllerInstallationSeed1b)).To(Succeed())
		log.Info("Created ControllerInstallation for test", "controllerInstallation", client.ObjectKeyFromObject(controllerInstallationSeed1b))

		DeferCleanup(func() {
			By("Delete ServiceAccounts, ControllerInstallations, and Seed Namespace 1")
			Expect(testClient.Delete(ctx, extensionSA1SeedNamespace1)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, extensionSA2SeedNamespace1)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, controllerInstallationSeed1a)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, controllerInstallationSeed1b)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, seedNamespace1)).To(Or(Succeed(), BeNotFoundError()))

			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(seedNamespace1), &corev1.Namespace{})
			}).Should(BeNotFoundError())
		})

		seedNamespace2 = &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "seed-foo",
				Labels: map[string]string{testID: testRunID, "gardener.cloud/role": "seed"},
			},
		}
		// Custom permission extension ServiceAccount: name-anchored to a ControllerInstallation via the
		// `--extension-<controllerInstallationName>` suffix set by gardenlet. It must not be bound by ClusterRoles which
		// only select the ControllerRegistration.
		customPermissionSASeedNamespace2 = &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "my-custom-component--extension-provider-foo-foo1",
				Namespace: seedNamespace2.Name,
				Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-foo", "foo": "bar"},
			},
		}
		defaultSASeedNamespace2 = &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "default",
				Namespace: seedNamespace2.Name,
				Labels:    map[string]string{testID: testRunID},
			},
		}
		controllerInstallationSeed2 = &gardencorev1beta1.ControllerInstallation{
			ObjectMeta: metav1.ObjectMeta{Name: "provider-foo-foo1", Labels: map[string]string{testID: testRunID}},
			Spec: gardencorev1beta1.ControllerInstallationSpec{
				RegistrationRef: corev1.ObjectReference{Name: "provider-foo"},
				SeedRef:         &corev1.ObjectReference{Name: "foo"},
			},
		}

		By("Create Seed Namespace 2, ServiceAccounts, and backing ControllerInstallation")
		Expect(testClient.Create(ctx, seedNamespace2)).To(Succeed())
		log.Info("Created Namespace for test", "namespace", client.ObjectKeyFromObject(seedNamespace2))

		Expect(testClient.Create(ctx, customPermissionSASeedNamespace2)).To(Succeed())
		log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(customPermissionSASeedNamespace2))

		Expect(testClient.Create(ctx, defaultSASeedNamespace2)).To(Succeed())
		log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(defaultSASeedNamespace2))

		Expect(testClient.Create(ctx, controllerInstallationSeed2)).To(Succeed())
		log.Info("Created ControllerInstallation for test", "controllerInstallation", client.ObjectKeyFromObject(controllerInstallationSeed2))

		DeferCleanup(func() {
			By("Delete ServiceAccounts, ControllerInstallation, and Seed Namespace 2")
			Expect(testClient.Delete(ctx, customPermissionSASeedNamespace2)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, defaultSASeedNamespace2)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, controllerInstallationSeed2)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, seedNamespace2)).To(Or(Succeed(), BeNotFoundError()))

			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(seedNamespace2), &corev1.Namespace{})
			}).Should(BeNotFoundError())
		})

		nonSeedNamespace = &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "garden-foo",
				Labels: map[string]string{testID: testRunID},
			},
		}
		serviceAccount1NonSeedNamespace = &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "service-account1",
				Namespace: nonSeedNamespace.Name,
				Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-foo"},
			},
		}

		By("Create non-Seed Namespace and ServiceAccount")
		Expect(testClient.Create(ctx, nonSeedNamespace)).To(Succeed())
		log.Info("Created Namespace for test", "namespace", client.ObjectKeyFromObject(nonSeedNamespace))

		Expect(testClient.Create(ctx, serviceAccount1NonSeedNamespace)).To(Succeed())
		log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(serviceAccount1NonSeedNamespace))

		DeferCleanup(func() {
			By("Delete ServiceAccount and non-Seed Namespace")
			Expect(testClient.Delete(ctx, serviceAccount1NonSeedNamespace)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, nonSeedNamespace)).To(Or(Succeed(), BeNotFoundError()))

			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(nonSeedNamespace), &corev1.Namespace{})
			}).Should(BeNotFoundError())
		})

		// Extension SA in the garden namespace (not garden-* project namespace), backed by a ControllerInstallation.
		extensionSAGardenNamespace = &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "extension-shoot--my-shoot--provider-foo-garden",
				Namespace: "garden",
				Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-foo"},
			},
		}
		controllerInstallationGardenShoot = &gardencorev1beta1.ControllerInstallation{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "provider-foo-garden",
				Labels: map[string]string{testID: testRunID},
			},
			Spec: gardencorev1beta1.ControllerInstallationSpec{
				RegistrationRef: corev1.ObjectReference{Name: "provider-foo"},
				ShootRef:        &corev1.ObjectReference{Name: "my-shoot", Namespace: "garden"},
			},
		}

		By("Create extension ServiceAccount in garden namespace and backing ControllerInstallation")
		Expect(testClient.Create(ctx, extensionSAGardenNamespace)).To(Succeed())
		log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(extensionSAGardenNamespace))

		Expect(testClient.Create(ctx, controllerInstallationGardenShoot)).To(Succeed())
		log.Info("Created ControllerInstallation for test", "controllerInstallation", client.ObjectKeyFromObject(controllerInstallationGardenShoot))

		DeferCleanup(func() {
			By("Delete extension ServiceAccount from garden namespace and backing ControllerInstallation")
			Expect(testClient.Delete(ctx, extensionSAGardenNamespace)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, controllerInstallationGardenShoot)).To(Or(Succeed(), BeNotFoundError()))
		})

		projectNamespace = &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "garden-my-project",
				Labels: map[string]string{testID: testRunID},
			},
		}
		// Extension SA: prefixed with "extension-shoot--" and backed by a matching ControllerInstallation, should be
		// included in binding subjects.
		extensionSAProjectNamespace = &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "extension-shoot--my-shoot--provider-foo-project",
				Namespace: projectNamespace.Name,
				Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-foo"},
			},
		}
		controllerInstallationProjectShoot = &gardencorev1beta1.ControllerInstallation{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "provider-foo-project",
				Labels: map[string]string{testID: testRunID},
			},
			Spec: gardencorev1beta1.ControllerInstallationSpec{
				RegistrationRef: corev1.ObjectReference{Name: "provider-foo"},
				ShootRef:        &corev1.ObjectReference{Name: "my-shoot", Namespace: projectNamespace.Name},
			},
		}
		// Forged SA: prefixed with "extension-shoot--" and carrying the matching label, but not backed by any
		// ControllerInstallation. Must be excluded.
		forgedSAProjectNamespace = &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "extension-shoot--my-shoot--forged",
				Namespace: projectNamespace.Name,
				Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-foo"},
			},
		}
		// Non-extension SA: no "extension-shoot--" prefix, must be excluded even though labels match.
		nonExtensionSAProjectNamespace = &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "non-extension-sa",
				Namespace: projectNamespace.Name,
				Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-foo"},
			},
		}

		By("Create project Namespace, ServiceAccounts, and backing ControllerInstallation")
		Expect(testClient.Create(ctx, projectNamespace)).To(Succeed())
		log.Info("Created Namespace for test", "namespace", client.ObjectKeyFromObject(projectNamespace))

		Expect(testClient.Create(ctx, extensionSAProjectNamespace)).To(Succeed())
		log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(extensionSAProjectNamespace))

		Expect(testClient.Create(ctx, controllerInstallationProjectShoot)).To(Succeed())
		log.Info("Created ControllerInstallation for test", "controllerInstallation", client.ObjectKeyFromObject(controllerInstallationProjectShoot))

		Expect(testClient.Create(ctx, forgedSAProjectNamespace)).To(Succeed())
		log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(forgedSAProjectNamespace))

		Expect(testClient.Create(ctx, nonExtensionSAProjectNamespace)).To(Succeed())
		log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(nonExtensionSAProjectNamespace))

		DeferCleanup(func() {
			By("Delete ServiceAccounts, backing ControllerInstallation, and project Namespace")
			Expect(testClient.Delete(ctx, extensionSAProjectNamespace)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, controllerInstallationProjectShoot)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, forgedSAProjectNamespace)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, nonExtensionSAProjectNamespace)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, projectNamespace)).To(Or(Succeed(), BeNotFoundError()))

			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(projectNamespace), &corev1.Namespace{})
			}).Should(BeNotFoundError())
		})

		clusterRole = &rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{
				Name: testRunID,
				Annotations: map[string]string{
					"authorization.gardener.cloud/extensions-serviceaccount-selector": `{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-foo"}}`,
				},
				Labels: map[string]string{
					"authorization.gardener.cloud/custom-extensions-permissions": "true",
					testID: testRunID,
				},
			},
			Rules: []rbacv1.PolicyRule{{
				APIGroups: []string{""},
				Resources: []string{"pods"},
				Verbs:     []string{"list"},
			}},
		}

		By("Create ClusterRole")
		Expect(testClient.Create(ctx, clusterRole)).To(Succeed())
		log.Info("Created ClusterRole for test", "clusterRole", client.ObjectKeyFromObject(clusterRole))

		By("Wait until manager has observed clusterRole")
		Eventually(func() error {
			return mgrClient.Get(ctx, client.ObjectKeyFromObject(clusterRole), &rbacv1.ClusterRole{})
		}).Should(Succeed())

		clusterRoleBinding = &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: clusterRole.Name}}

		DeferCleanup(func() {
			By("Delete ClusterRole")
			Expect(testClient.Delete(ctx, clusterRole)).To(Or(Succeed(), BeNotFoundError()))

			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(clusterRole), &rbacv1.ClusterRole{})
			}).Should(BeNotFoundError())

			By("Delete ClusterRoleBinding")
			Expect(testClient.Delete(ctx, clusterRoleBinding)).To(Succeed())

			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), &rbacv1.ClusterRoleBinding{})
			}).Should(BeNotFoundError())
		})
	})

	It("should create the expected ClusterRoleBinding", func() {
		Eventually(func() error {
			return testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)
		}).Should(Succeed())

		Expect(clusterRoleBinding.OwnerReferences).To(ConsistOf(metav1.OwnerReference{
			APIVersion:         "rbac.authorization.k8s.io/v1",
			Kind:               "ClusterRole",
			Name:               clusterRole.Name,
			UID:                clusterRole.UID,
			Controller:         new(true),
			BlockOwnerDeletion: new(false),
		}))
		Expect(clusterRoleBinding.RoleRef).To(Equal(rbacv1.RoleRef{
			APIGroup: rbacv1.SchemeGroupVersion.Group,
			Kind:     "ClusterRole",
			Name:     clusterRole.Name,
		}))
		Expect(clusterRoleBinding.Subjects).To(HaveExactElements(
			rbacv1.Subject{
				Kind:      "ServiceAccount",
				Name:      extensionSAGardenNamespace.Name,
				Namespace: extensionSAGardenNamespace.Namespace,
			},
			rbacv1.Subject{
				Kind:      "ServiceAccount",
				Name:      extensionSAProjectNamespace.Name,
				Namespace: projectNamespace.Name,
			},
			rbacv1.Subject{
				Kind:      "ServiceAccount",
				Name:      extensionSA1SeedNamespace1.Name,
				Namespace: seedNamespace1.Name,
			},
			rbacv1.Subject{
				Kind:      "ServiceAccount",
				Name:      extensionSA2SeedNamespace1.Name,
				Namespace: seedNamespace1.Name,
			},
		))
	})

	When("an extension ServiceAccount is not backed by a matching ControllerInstallation", func() {
		It("should not add it to the subjects", func() {
			Eventually(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).ShouldNot(ContainElement(rbacv1.Subject{
				Kind:      "ServiceAccount",
				Name:      forgedSAProjectNamespace.Name,
				Namespace: forgedSAProjectNamespace.Namespace,
			}))
		})

		It("should add it once its ControllerInstallation is created (ControllerInstallation watch re-enqueues the ClusterRole)", func() {
			By("Wait until the ClusterRoleBinding has been reconciled")
			Eventually(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).Should(ContainElement(rbacv1.Subject{
				Kind:      "ServiceAccount",
				Name:      extensionSAProjectNamespace.Name,
				Namespace: projectNamespace.Name,
			}))

			By("Ensure the ServiceAccount is not bound while its ControllerInstallation is absent")
			Consistently(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).ShouldNot(ContainElement(rbacv1.Subject{
				Kind:      "ServiceAccount",
				Name:      forgedSAProjectNamespace.Name,
				Namespace: forgedSAProjectNamespace.Namespace,
			}))

			controllerInstallation := &gardencorev1beta1.ControllerInstallation{
				ObjectMeta: metav1.ObjectMeta{
					Name:   "forged",
					Labels: map[string]string{testID: testRunID},
				},
				Spec: gardencorev1beta1.ControllerInstallationSpec{
					RegistrationRef: corev1.ObjectReference{Name: "provider-foo"},
					ShootRef:        &corev1.ObjectReference{Name: "my-shoot", Namespace: projectNamespace.Name},
				},
			}

			By("Create ControllerInstallation")
			Expect(testClient.Create(ctx, controllerInstallation)).To(Succeed())
			log.Info("Created ControllerInstallation for test", "controllerInstallation", client.ObjectKeyFromObject(controllerInstallation))

			DeferCleanup(func() {
				By("Delete ControllerInstallation")
				Expect(testClient.Delete(ctx, controllerInstallation)).To(Succeed())
			})

			By("Ensure the ServiceAccount is bound after its ControllerInstallation appeared")
			Eventually(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).Should(ContainElement(rbacv1.Subject{
				Kind:      "ServiceAccount",
				Name:      forgedSAProjectNamespace.Name,
				Namespace: forgedSAProjectNamespace.Namespace,
			}))
		})
	})

	When("the label selector selects custom permission ServiceAccounts", func() {
		It("should only bind the custom permission ServiceAccounts", func() {
			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)
			}).Should(Succeed())

			By("Patch ClusterRole")
			patch := client.MergeFrom(clusterRole.DeepCopy())
			clusterRole.Annotations["authorization.gardener.cloud/extensions-serviceaccount-selector"] = `{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-foo","foo":"bar"}}`
			Expect(testClient.Patch(ctx, clusterRole, patch)).To(Succeed())

			Eventually(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).Should(HaveExactElements(rbacv1.Subject{
				Kind:      "ServiceAccount",
				Name:      customPermissionSASeedNamespace2.Name,
				Namespace: seedNamespace2.Name,
			}))
		})
	})

	When("the backing ControllerInstallation of a bound ServiceAccount changes", func() {
		var (
			serviceAccount         *corev1.ServiceAccount
			controllerInstallation *gardencorev1beta1.ControllerInstallation
		)

		BeforeEach(func() {
			serviceAccount = &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "extension-provider-foo-bar4",
					Namespace: seedNamespace1.Name,
					Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-foo"},
				},
			}
			controllerInstallation = &gardencorev1beta1.ControllerInstallation{
				ObjectMeta: metav1.ObjectMeta{Name: "provider-foo-bar4", Labels: map[string]string{testID: testRunID}},
				Spec: gardencorev1beta1.ControllerInstallationSpec{
					RegistrationRef: corev1.ObjectReference{Name: "provider-foo"},
					SeedRef:         &corev1.ObjectReference{Name: "bar"},
					ShootRef:        &corev1.ObjectReference{Name: "bar", Namespace: projectNamespace.Name},
				},
			}

			By("Create ServiceAccount and backing ControllerInstallation")
			Expect(testClient.Create(ctx, serviceAccount)).To(Succeed())
			log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(serviceAccount))

			Expect(testClient.Create(ctx, controllerInstallation)).To(Succeed())
			log.Info("Created ControllerInstallation for test", "controllerInstallation", client.ObjectKeyFromObject(controllerInstallation))

			DeferCleanup(func() {
				By("Delete ServiceAccount and backing ControllerInstallation")
				Expect(testClient.Delete(ctx, serviceAccount)).To(Or(Succeed(), BeNotFoundError()))
				Expect(testClient.Delete(ctx, controllerInstallation)).To(Or(Succeed(), BeNotFoundError()))
			})

			By("Ensure the ServiceAccount is bound")
			Eventually(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).Should(ContainElement(rbacv1.Subject{Kind: "ServiceAccount", Name: serviceAccount.Name, Namespace: serviceAccount.Namespace}))
		})

		It("should remove the ServiceAccount from the subjects when the ControllerInstallation is deleted", func() {
			Expect(testClient.Delete(ctx, controllerInstallation)).To(Succeed())

			Eventually(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).ShouldNot(ContainElement(rbacv1.Subject{Kind: "ServiceAccount", Name: serviceAccount.Name, Namespace: serviceAccount.Namespace}))
		})

		It("should remove the ServiceAccount from the subjects when the seed reference of the ControllerInstallation is removed", func() {
			patch := client.MergeFrom(controllerInstallation.DeepCopy())
			controllerInstallation.Spec.SeedRef = nil
			Expect(testClient.Patch(ctx, controllerInstallation, patch)).To(Succeed())

			Eventually(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).ShouldNot(ContainElement(rbacv1.Subject{Kind: "ServiceAccount", Name: serviceAccount.Name, Namespace: serviceAccount.Namespace}))
		})
	})

	When("a ServiceAccount is added or deleted", func() {
		It("should adjust the subjects", func() {
			serviceAccount3SeedNamespace1 := &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "extension-provider-foo-bar3",
					Namespace: seedNamespace1.Name,
					Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-foo"},
				},
			}
			controllerInstallationSeed1c := &gardencorev1beta1.ControllerInstallation{
				ObjectMeta: metav1.ObjectMeta{Name: "provider-foo-bar3", Labels: map[string]string{testID: testRunID}},
				Spec: gardencorev1beta1.ControllerInstallationSpec{
					RegistrationRef: corev1.ObjectReference{Name: "provider-foo"},
					SeedRef:         &corev1.ObjectReference{Name: "bar"},
				},
			}

			By("Create ServiceAccount and backing ControllerInstallation")
			Expect(testClient.Create(ctx, serviceAccount3SeedNamespace1)).To(Succeed())
			log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(serviceAccount3SeedNamespace1))

			Expect(testClient.Create(ctx, controllerInstallationSeed1c)).To(Succeed())
			log.Info("Created ControllerInstallation for test", "controllerInstallation", client.ObjectKeyFromObject(controllerInstallationSeed1c))

			By("Wait until manager has observed serviceAccount")
			Eventually(func() error {
				return mgrClient.Get(ctx, client.ObjectKeyFromObject(serviceAccount3SeedNamespace1), &corev1.ServiceAccount{})
			}).Should(Succeed())

			DeferCleanup(func() {
				By("Delete ServiceAccount and backing ControllerInstallation")
				Expect(testClient.Delete(ctx, serviceAccount3SeedNamespace1)).To(Succeed())
				Expect(testClient.Delete(ctx, controllerInstallationSeed1c)).To(Succeed())
			})

			Eventually(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).Should(HaveExactElements(
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSAGardenNamespace.Name,
					Namespace: extensionSAGardenNamespace.Namespace,
				},
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSAProjectNamespace.Name,
					Namespace: projectNamespace.Name,
				},
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSA1SeedNamespace1.Name,
					Namespace: seedNamespace1.Name,
				},
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSA2SeedNamespace1.Name,
					Namespace: seedNamespace1.Name,
				},
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      serviceAccount3SeedNamespace1.Name,
					Namespace: seedNamespace1.Name,
				},
			))

			By("Delete ServiceAccount")
			Expect(testClient.Delete(ctx, extensionSA1SeedNamespace1)).To(Succeed())

			Eventually(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).Should(HaveExactElements(
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSAGardenNamespace.Name,
					Namespace: extensionSAGardenNamespace.Namespace,
				},
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSAProjectNamespace.Name,
					Namespace: projectNamespace.Name,
				},
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSA2SeedNamespace1.Name,
					Namespace: seedNamespace1.Name,
				},
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      serviceAccount3SeedNamespace1.Name,
					Namespace: seedNamespace1.Name,
				},
			))
		})
	})

	When("the label selector is changed", func() {
		It("should adjust the subjects", func() {
			// Wait till the clusterRoleBinding is created for the first time since we are calling Get for this object in Consistently right after creating the ServiceAccount
			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)
			}).Should(Succeed())

			serviceAccount3SeedNamespace2 := &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "extension-provider-bar-foo2",
					Namespace: seedNamespace2.Name,
					Labels:    map[string]string{testID: testRunID, "controllerregistration.core.gardener.cloud/name": "provider-bar"},
				},
			}
			controllerInstallationSeed2b := &gardencorev1beta1.ControllerInstallation{
				ObjectMeta: metav1.ObjectMeta{Name: "provider-bar-foo2", Labels: map[string]string{testID: testRunID}},
				Spec: gardencorev1beta1.ControllerInstallationSpec{
					RegistrationRef: corev1.ObjectReference{Name: "provider-bar"},
					SeedRef:         &corev1.ObjectReference{Name: "foo"},
				},
			}

			By("Create ServiceAccount and backing ControllerInstallation")
			Expect(testClient.Create(ctx, serviceAccount3SeedNamespace2)).To(Succeed())
			log.Info("Created ServiceAccount for test", "serviceAccount", client.ObjectKeyFromObject(serviceAccount3SeedNamespace2))

			Expect(testClient.Create(ctx, controllerInstallationSeed2b)).To(Succeed())
			log.Info("Created ControllerInstallation for test", "controllerInstallation", client.ObjectKeyFromObject(controllerInstallationSeed2b))

			By("Wait until manager has observed serviceAccount")
			Eventually(func() error {
				return mgrClient.Get(ctx, client.ObjectKeyFromObject(serviceAccount3SeedNamespace2), &corev1.ServiceAccount{})
			}).Should(Succeed())

			DeferCleanup(func() {
				By("Delete ServiceAccount and backing ControllerInstallation")
				Expect(testClient.Delete(ctx, serviceAccount3SeedNamespace2)).To(Succeed())
				Expect(testClient.Delete(ctx, controllerInstallationSeed2b)).To(Succeed())
			})

			By("Subjects should not change yet")
			Consistently(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).Should(HaveExactElements(
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSAGardenNamespace.Name,
					Namespace: extensionSAGardenNamespace.Namespace,
				},
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSAProjectNamespace.Name,
					Namespace: projectNamespace.Name,
				},
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSA1SeedNamespace1.Name,
					Namespace: seedNamespace1.Name,
				},
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      extensionSA2SeedNamespace1.Name,
					Namespace: seedNamespace1.Name,
				},
			))

			By("Patch ClusterRole")
			patch := client.MergeFrom(clusterRole.DeepCopy())
			clusterRole.Annotations["authorization.gardener.cloud/extensions-serviceaccount-selector"] = `{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-bar"}}`
			Expect(testClient.Patch(ctx, clusterRole, patch)).To(Succeed())

			By("Subjects should include the service account of newly added extension")
			Eventually(func(g Gomega) []rbacv1.Subject {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
				return clusterRoleBinding.Subjects
			}).Should(HaveExactElements(
				rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      serviceAccount3SeedNamespace2.Name,
					Namespace: seedNamespace2.Name,
				},
			))
		})
	})
})
