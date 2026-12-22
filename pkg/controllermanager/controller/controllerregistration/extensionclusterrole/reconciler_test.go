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

		createControllerInstallation := func(name string, seedRef, shootRef *corev1.ObjectReference) {
			GinkgoHelper()

			Expect(fakeClient.Create(ctx, &gardencorev1beta1.ControllerInstallation{
				ObjectMeta: metav1.ObjectMeta{Name: name},
				Spec: gardencorev1beta1.ControllerInstallationSpec{
					RegistrationRef: corev1.ObjectReference{Name: "provider-aws"},
					SeedRef:         seedRef,
					ShootRef:        shootRef,
				},
			})).To(Succeed())
		}

		var (
			seedInstallation = func(seedName string) *gardencorev1beta1.ControllerInstallationSpec {
				return &gardencorev1beta1.ControllerInstallationSpec{
					RegistrationRef: corev1.ObjectReference{Name: "provider-aws"},
					SeedRef:         &corev1.ObjectReference{Name: seedName},
				}
			}
			shootInstallation = func(shootName, shootNamespace string) *gardencorev1beta1.ControllerInstallationSpec {
				return &gardencorev1beta1.ControllerInstallationSpec{
					RegistrationRef: corev1.ObjectReference{Name: "provider-aws"},
					ShootRef:        &corev1.ObjectReference{Name: shootName, Namespace: shootNamespace},
				}
			}
			shootAndSeedInstallation = func(shootName, shootNamespace, seedName string) *gardencorev1beta1.ControllerInstallationSpec {
				spec := shootInstallation(shootName, shootNamespace)
				spec.SeedRef = &corev1.ObjectReference{Name: seedName}
				return spec
			}
		)

		// Every entry is one cell of the binding decision matrix: ServiceAccount (kind, namespace, labels) x ClusterRole
		// selector x backing ControllerInstallation. The ControllerInstallation (if any) is always named
		// `provider-aws-abc12` (i.e., the one encoded in the ServiceAccount names) and refers to the `provider-aws`
		// ControllerRegistration.
		DescribeTable("binding decision",
			func(namespace, name string, serviceAccountLabels map[string]string, selector string, controllerInstallationSpec *gardencorev1beta1.ControllerInstallationSpec, expectBound bool) {
				clusterRole.Annotations["authorization.gardener.cloud/extensions-serviceaccount-selector"] = selector
				Expect(fakeClient.Update(ctx, clusterRole)).To(Succeed())

				Expect(fakeClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: serviceAccountLabels}})).To(Succeed())

				if controllerInstallationSpec != nil {
					Expect(fakeClient.Create(ctx, &gardencorev1beta1.ControllerInstallation{
						ObjectMeta: metav1.ObjectMeta{Name: "provider-aws-abc12"},
						Spec:       *controllerInstallationSpec,
					})).To(Succeed())
				}

				if !expectBound {
					Expect(reconcile()).To(BeEmpty())
					return
				}
				Expect(reconcile()).To(ConsistOf(rbacv1.Subject{Kind: "ServiceAccount", Name: name, Namespace: namespace}))
			},

			// Default extension ServiceAccounts in seed namespaces.
			Entry("default seed SA, selector selects its registration",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, seedInstallation("my-seed"), true),
			Entry("default seed SA, selector selects its registration via matchExpressions",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchExpressions":[{"key":"controllerregistration.core.gardener.cloud/name","operator":"In","values":["provider-aws","provider-azure"]}]}`, seedInstallation("my-seed"), true),
			Entry("default seed SA, empty selector",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{}`, seedInstallation("my-seed"), true),
			Entry("default seed SA, selector additionally requires custom labels",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}}`, seedInstallation("my-seed"), false),
			Entry("default seed SA, selector only selects custom labels",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"foo":"bar"}}`, seedInstallation("my-seed"), false),
			Entry("default seed SA, forged custom labels",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}}`, seedInstallation("my-seed"), false),
			Entry("default seed SA, forged label of another registration",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-azure"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-azure"}}`, seedInstallation("my-seed"), false),
			Entry("default seed SA, ControllerInstallation does not exist",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, nil, false),
			Entry("default seed SA, ControllerInstallation of another seed",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, seedInstallation("other-seed"), false),
			Entry("default seed SA, ControllerInstallation of a self-hosted shoot",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, shootInstallation("my-seed", "garden-my-project"), false),
			Entry("default seed SA, ControllerInstallation of a self-hosted shoot which is also the seed",
				"seed-my-seed", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, shootAndSeedInstallation("my-seed", "garden-my-project", "my-seed"), true),

			// Default extension ServiceAccounts of self-hosted shoots in the garden and project namespaces.
			Entry("default shoot SA in project namespace, selector selects its registration",
				"garden-my-project", "extension-shoot--my-shoot--provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, shootInstallation("my-shoot", "garden-my-project"), true),
			Entry("default shoot SA in garden namespace, selector selects its registration",
				"garden", "extension-shoot--my-shoot--provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, shootInstallation("my-shoot", "garden"), true),
			Entry("default shoot SA, ControllerInstallation of a self-hosted shoot which is also a seed",
				"garden-my-project", "extension-shoot--my-shoot--provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, shootAndSeedInstallation("my-shoot", "garden-my-project", "my-shoot"), true),
			Entry("default shoot SA, forged label of another registration",
				"garden-my-project", "extension-shoot--my-shoot--provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-azure"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-azure"}}`, shootInstallation("my-shoot", "garden-my-project"), false),
			Entry("default shoot SA, ControllerInstallation does not exist",
				"garden-my-project", "extension-shoot--my-shoot--provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, nil, false),
			Entry("default shoot SA, ControllerInstallation of another shoot",
				"garden-my-project", "extension-shoot--my-shoot--provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, shootInstallation("other-shoot", "garden-my-project"), false),
			Entry("default shoot SA, ControllerInstallation of a shoot in another project",
				"garden-my-project", "extension-shoot--my-shoot--provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, shootInstallation("my-shoot", "garden-other-project"), false),
			Entry("default shoot SA, ControllerInstallation of a seed",
				"garden-my-project", "extension-shoot--my-shoot--provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, seedInstallation("my-shoot"), false),
			Entry("default shoot SA in a seed namespace",
				"seed-my-seed", "extension-shoot--my-shoot--provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, shootAndSeedInstallation("my-shoot", "garden-my-project", "my-seed"), false),

			// Custom permission ServiceAccounts in seed namespaces (labelled with their registration by gardenlet).
			Entry("custom SA, selector requires its registration and custom labels",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}}`, seedInstallation("my-seed"), true),
			Entry("custom SA, selector requires its registration and custom labels via matchExpressions",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"},"matchExpressions":[{"key":"foo","operator":"Exists"}]}`, seedInstallation("my-seed"), true),
			Entry("custom SA, selector only selects its registration (meant for the default SA)",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, seedInstallation("my-seed"), false),
			Entry("custom SA, selector only selects custom labels (no longer supported)",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"foo":"bar"}}`, seedInstallation("my-seed"), false),
			Entry("custom SA, empty selector",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{}`, seedInstallation("my-seed"), false),
			Entry("custom SA, selector requires one of multiple registrations",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"foo":"bar"},"matchExpressions":[{"key":"controllerregistration.core.gardener.cloud/name","operator":"In","values":["provider-aws","provider-azure"]}]}`, seedInstallation("my-seed"), false),
			Entry("custom SA, own labels do not match the custom labels",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "baz"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}}`, seedInstallation("my-seed"), false),
			Entry("custom SA, forged label of another registration",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-azure", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-azure","foo":"bar"}}`, seedInstallation("my-seed"), false),
			Entry("custom SA, ControllerInstallation does not exist",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}}`, nil, false),
			Entry("custom SA, ControllerInstallation of another seed",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}}`, seedInstallation("other-seed"), false),
			Entry("custom SA, ControllerInstallation of a self-hosted shoot",
				"seed-my-seed", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}}`, shootInstallation("my-shoot", "garden-my-project"), false),
			Entry("custom SA in a project namespace",
				"garden-my-project", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}}`, shootInstallation("my-shoot", "garden-my-project"), false),
			Entry("custom SA in the garden namespace",
				"garden", "my-component--extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}}`, shootInstallation("my-shoot", "garden"), false),

			// Other ServiceAccounts.
			Entry("custom SA prefixed with extension- (inherits gardenlet permissions, not supported)",
				"seed-my-seed", "extension-my-component", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws", "foo": "bar"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}}`, seedInstallation("my-seed"), false),
			Entry("unsuffixed custom SA in a seed namespace (not yet migrated by gardenlet)",
				"seed-my-seed", "my-component", map[string]string{"foo": "bar"},
				`{"matchLabels":{"foo":"bar"}}`, seedInstallation("my-seed"), false),
			Entry("arbitrary SA in a seed namespace",
				"seed-my-seed", "default", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, seedInstallation("my-seed"), false),
			Entry("arbitrary SA in a project namespace",
				"garden-my-project", "default", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, shootInstallation("my-shoot", "garden-my-project"), false),
			Entry("default seed SA in a non-Gardener namespace",
				"kube-system", "extension-provider-aws-abc12", map[string]string{"controllerregistration.core.gardener.cloud/name": "provider-aws"},
				`{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"provider-aws"}}`, seedInstallation("my-seed"), false),
		)

		It("should return the subjects in a stable order", func() {
			createServiceAccount("seed-my-seed", "extension-provider-aws-abc12")
			createServiceAccount("garden-my-project", "extension-shoot--my-shoot--provider-aws-def34")
			createControllerInstallation("provider-aws-abc12", &corev1.ObjectReference{Name: "my-seed"}, nil)
			createControllerInstallation("provider-aws-def34", nil, &corev1.ObjectReference{Name: "my-shoot", Namespace: "garden-my-project"})

			Expect(reconcile()).To(HaveExactElements(
				rbacv1.Subject{Kind: "ServiceAccount", Name: "extension-shoot--my-shoot--provider-aws-def34", Namespace: "garden-my-project"},
				rbacv1.Subject{Kind: "ServiceAccount", Name: "extension-provider-aws-abc12", Namespace: "seed-my-seed"},
			))
		})
	})
})
