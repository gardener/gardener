// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package extensionclusterrole_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	. "github.com/gardener/gardener/pkg/controllermanager/controller/controllerregistration/extensionclusterrole"
)

var _ = Describe("Reconciler", func() {
	Describe("#Reconcile", func() {
		var (
			ctx        = context.Background()
			fakeClient client.Client
			reconciler *Reconciler

			clusterRole *rbacv1.ClusterRole
		)

		BeforeEach(func() {
			fakeClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).Build()
			reconciler = &Reconciler{Client: fakeClient}

			clusterRole = &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{
				Name:        "extension-clusterrole",
				Labels:      map[string]string{"authorization.gardener.cloud/custom-extensions-permissions": "true"},
				Annotations: map[string]string{"authorization.gardener.cloud/extensions-serviceaccount-selector": `{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`},
			}}
			Expect(fakeClient.Create(ctx, clusterRole)).To(Succeed())
		})

		reconcile := func() []rbacv1.Subject {
			GinkgoHelper()

			_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: clusterRole.Name}})
			Expect(err).NotTo(HaveOccurred())

			clusterRoleBinding := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: clusterRole.Name}}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(clusterRoleBinding), clusterRoleBinding)).To(Succeed())
			return clusterRoleBinding.Subjects
		}

		createServiceAccount := func(namespace, name string) {
			GinkgoHelper()

			Expect(fakeClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      name,
				Labels:    map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
			}})).To(Succeed())
		}

		createControllerInstallation := func(name, registrationName string, seedRef, shootRef *corev1.ObjectReference) {
			GinkgoHelper()

			spec := gardencorev1beta1.ControllerInstallationSpec{
				RegistrationRef: corev1.ObjectReference{Name: registrationName},
				ShootRef:        shootRef,
			}
			if seedRef != nil {
				spec.SeedRef = seedRef
			}

			Expect(fakeClient.Create(ctx, &gardencorev1beta1.ControllerInstallation{
				ObjectMeta: metav1.ObjectMeta{Name: name},
				Spec:       spec,
			})).To(Succeed())
		}

		Context("self-hosted shoot extension ServiceAccounts in project namespaces", func() {
			BeforeEach(func() {
				createServiceAccount("garden-my-project", "extension-shoot--my-shoot--provider-aws-abc12")
			})

			It("should bind the ServiceAccount when it is backed by a matching ControllerInstallation", func() {
				createControllerInstallation("provider-aws-abc12", "provider-aws", nil, &corev1.ObjectReference{Name: "my-shoot", Namespace: "garden-my-project"})

				Expect(reconcile()).To(ConsistOf(rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      "extension-shoot--my-shoot--provider-aws-abc12",
					Namespace: "garden-my-project",
				}))
			})

			It("should not bind the ServiceAccount when the ControllerInstallation does not exist", func() {
				Expect(reconcile()).To(BeEmpty())
			})

			It("should not bind the ServiceAccount when the ControllerInstallation references a different shoot", func() {
				createControllerInstallation("provider-aws-abc12", "provider-aws", nil, &corev1.ObjectReference{Name: "other-shoot", Namespace: "garden-my-project"})

				Expect(reconcile()).To(BeEmpty())
			})

			It("should not bind the ServiceAccount when the ControllerInstallation references a shoot in a different namespace", func() {
				createControllerInstallation("provider-aws-abc12", "provider-aws", nil, &corev1.ObjectReference{Name: "my-shoot", Namespace: "garden-other-project"})

				Expect(reconcile()).To(BeEmpty())
			})

			It("should not bind the ServiceAccount when the ControllerInstallation references a registration the selector does not target", func() {
				createControllerInstallation("provider-aws-abc12", "provider-azure", nil, &corev1.ObjectReference{Name: "my-shoot", Namespace: "garden-my-project"})

				Expect(reconcile()).To(BeEmpty())
			})

			It("should not bind a custom permission ServiceAccount", func() {
				createServiceAccount("garden-my-project", "custom-permissions--extension-provider-aws-def34")
				createControllerInstallation("provider-aws-def34", "provider-aws", nil, &corev1.ObjectReference{Name: "my-shoot", Namespace: "garden-my-project"})

				Expect(reconcile()).To(BeEmpty())
			})
		})

		Context("default extension ServiceAccounts in seed namespaces", func() {
			BeforeEach(func() {
				createServiceAccount("seed-my-seed", "extension-provider-aws-abc12")
			})

			It("should bind the ServiceAccount when it is backed by a matching ControllerInstallation", func() {
				createControllerInstallation("provider-aws-abc12", "provider-aws", &corev1.ObjectReference{Name: "my-seed"}, nil)

				Expect(reconcile()).To(ConsistOf(rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      "extension-provider-aws-abc12",
					Namespace: "seed-my-seed",
				}))
			})

			It("should not bind the ServiceAccount when the ControllerInstallation does not exist", func() {
				Expect(reconcile()).To(BeEmpty())
			})

			It("should not bind the ServiceAccount when the ControllerInstallation references a different seed", func() {
				createControllerInstallation("provider-aws-abc12", "provider-aws", &corev1.ObjectReference{Name: "other-seed"}, nil)

				Expect(reconcile()).To(BeEmpty())
			})

			It("should not bind the ServiceAccount when the ControllerInstallation references a registration the selector does not target", func() {
				createControllerInstallation("provider-aws-abc12", "provider-azure", &corev1.ObjectReference{Name: "my-seed"}, nil)

				Expect(reconcile()).To(BeEmpty())
			})
		})

		Context("custom permission ServiceAccounts in seed namespaces", func() {
			It("should bind a suffixed ServiceAccount based on its own labels when backed by a matching ControllerInstallation", func() {
				Expect(fakeClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
					Namespace: "seed-my-seed",
					Name:      "custom-permissions--extension-provider-aws-abc12",
					Labels:    map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				}})).To(Succeed())
				createControllerInstallation("provider-aws-abc12", "provider-aws", &corev1.ObjectReference{Name: "my-seed"}, nil)

				Expect(reconcile()).To(ConsistOf(rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      "custom-permissions--extension-provider-aws-abc12",
					Namespace: "seed-my-seed",
				}))
			})

			It("should bind a suffixed ServiceAccount even when the selector does not target the ControllerInstallation's registration", func() {
				Expect(fakeClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
					Namespace: "seed-my-seed",
					Name:      "custom-permissions--extension-provider-aws-abc12",
					Labels:    map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				}})).To(Succeed())
				createControllerInstallation("provider-aws-abc12", "provider-azure", &corev1.ObjectReference{Name: "my-seed"}, nil)

				Expect(reconcile()).To(ConsistOf(rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      "custom-permissions--extension-provider-aws-abc12",
					Namespace: "seed-my-seed",
				}))
			})

			It("should not bind a suffixed ServiceAccount when its ControllerInstallation does not exist", func() {
				Expect(fakeClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
					Namespace: "seed-my-seed",
					Name:      "custom-permissions--extension-provider-aws-abc12",
					Labels:    map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				}})).To(Succeed())

				Expect(reconcile()).To(BeEmpty())
			})

			It("should not bind a suffixed ServiceAccount when its ControllerInstallation references a different seed", func() {
				Expect(fakeClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
					Namespace: "seed-my-seed",
					Name:      "custom-permissions--extension-provider-aws-abc12",
					Labels:    map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				}})).To(Succeed())
				createControllerInstallation("provider-aws-abc12", "provider-aws", &corev1.ObjectReference{Name: "other-seed"}, nil)

				Expect(reconcile()).To(BeEmpty())
			})

			It("should not bind an unsuffixed ServiceAccount", func() {
				Expect(fakeClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
					Namespace: "seed-my-seed",
					Name:      "custom-permissions",
					Labels:    map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				}})).To(Succeed())
				createControllerInstallation("provider-aws-abc12", "provider-aws", &corev1.ObjectReference{Name: "my-seed"}, nil)

				Expect(reconcile()).To(BeEmpty())
			})
		})

		Context("extension ServiceAccounts in the garden namespace", func() {
			It("should bind the ServiceAccount when it is backed by a matching ControllerInstallation", func() {
				createServiceAccount("garden", "extension-shoot--my-shoot--provider-aws-abc12")
				createControllerInstallation("provider-aws-abc12", "provider-aws", nil, &corev1.ObjectReference{Name: "my-shoot", Namespace: "garden"})

				Expect(reconcile()).To(ConsistOf(rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      "extension-shoot--my-shoot--provider-aws-abc12",
					Namespace: "garden",
				}))
			})
		})

		It("should return the subjects in a stable order", func() {
			createServiceAccount("seed-my-seed", "extension-provider-aws-abc12")
			createServiceAccount("garden-my-project", "extension-shoot--my-shoot--provider-aws-def34")
			createControllerInstallation("provider-aws-abc12", "provider-aws", &corev1.ObjectReference{Name: "my-seed"}, nil)
			createControllerInstallation("provider-aws-def34", "provider-aws", nil, &corev1.ObjectReference{Name: "my-shoot", Namespace: "garden-my-project"})

			Expect(reconcile()).To(HaveExactElements(
				rbacv1.Subject{Kind: "ServiceAccount", Name: "extension-shoot--my-shoot--provider-aws-def34", Namespace: "garden-my-project"},
				rbacv1.Subject{Kind: "ServiceAccount", Name: "extension-provider-aws-abc12", Namespace: "seed-my-seed"},
			))
		})
	})
})
