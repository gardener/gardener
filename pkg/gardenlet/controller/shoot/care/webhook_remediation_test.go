// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package care_test

import (
	"context"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	fakekubernetes "github.com/gardener/gardener/pkg/client/kubernetes/fake"
	. "github.com/gardener/gardener/pkg/gardenlet/controller/shoot/care"
	"github.com/gardener/gardener/pkg/gardenlet/operation/botanist/matchers"
	"github.com/gardener/gardener/pkg/utils/test"
)

var _ = Describe("WebhookRemediation", func() {
	var (
		ctx = context.Background()

		fakeClient              client.Client
		fakeKubernetesInterface kubernetes.Interface
		shootClientInit         func() (kubernetes.Interface, bool, error)

		shoot *gardencorev1beta1.Shoot

		remediator *WebhookRemediation
	)

	BeforeEach(func() {
		fakeClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.ShootScheme).Build()
		fakeKubernetesInterface = fakekubernetes.NewClientSetBuilder().WithClient(fakeClient).Build()
		//nolint:unparam
		shootClientInit = func() (kubernetes.Interface, bool, error) {
			return fakeKubernetesInterface, true, nil
		}

		shoot = &gardencorev1beta1.Shoot{}

		remediator = NewWebhookRemediation(logr.Discard(), shoot, shootClientInit)
	})

	Describe("#Remediate", func() {
		var (
			ignore          = admissionregistrationv1.Ignore
			fail            = admissionregistrationv1.Fail
			namespacedScope = admissionregistrationv1.NamespacedScope

			expectedMatchCondition = admissionregistrationv1.MatchCondition{
				Name:       "gardener-exclude-kube-root-ca.crt",
				Expression: `!(request.resource.group == "" && request.resource.resource == "configmaps" && object != null && has(object.metadata.name) && object.metadata.name == "kube-root-ca.crt")`,
			}

			validatingWebhookConfiguration *admissionregistrationv1.ValidatingWebhookConfiguration
			mutatingWebhookConfiguration   *admissionregistrationv1.MutatingWebhookConfiguration
		)

		BeforeEach(func() {
			validatingWebhookConfiguration = &admissionregistrationv1.ValidatingWebhookConfiguration{
				ObjectMeta: metav1.ObjectMeta{
					Name: "validating",
				},
			}
			mutatingWebhookConfiguration = &admissionregistrationv1.MutatingWebhookConfiguration{
				ObjectMeta: metav1.ObjectMeta{
					Name: "mutating",
				},
			}
		})

		It("should succeed when there are no webhooks", func() {
			Expect(remediator.Remediate(ctx)).To(Succeed())
		})

		It("should succeed when there are only excluded webhooks", func() {
			validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
				Name:           "some-webhook.example.com",
				TimeoutSeconds: new(int32(30)),
			}}
			mutatingWebhookConfiguration.Webhooks = []admissionregistrationv1.MutatingWebhook{{
				Name:           "some-webhook.example.com",
				TimeoutSeconds: new(int32(30)),
			}}

			metav1.SetMetaDataLabel(&validatingWebhookConfiguration.ObjectMeta, "remediation.webhook.shoot.gardener.cloud/exclude", "true")
			metav1.SetMetaDataLabel(&mutatingWebhookConfiguration.ObjectMeta, "remediation.webhook.shoot.gardener.cloud/exclude", "true")

			Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())
			Expect(fakeClient.Create(ctx, mutatingWebhookConfiguration)).To(Succeed())

			Expect(remediator.Remediate(ctx)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mutatingWebhookConfiguration), mutatingWebhookConfiguration)).To(Succeed())

			Expect(validatingWebhookConfiguration.Annotations).NotTo(HaveKey("gardener.cloud/warning"))
			Expect(mutatingWebhookConfiguration.Annotations).NotTo(HaveKey("gardener.cloud/warning"))
		})

		It("should succeed when there are only Gardener-managed webhooks", func() {
			validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
				Name:           "some-webhook.example.com",
				TimeoutSeconds: new(int32(30)),
			}}
			mutatingWebhookConfiguration.Webhooks = []admissionregistrationv1.MutatingWebhook{{
				Name:           "some-webhook.example.com",
				TimeoutSeconds: new(int32(30)),
			}}

			metav1.SetMetaDataLabel(&validatingWebhookConfiguration.ObjectMeta, "resources.gardener.cloud/managed-by", "gardener")
			metav1.SetMetaDataLabel(&mutatingWebhookConfiguration.ObjectMeta, "resources.gardener.cloud/managed-by", "gardener")

			Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())
			Expect(fakeClient.Create(ctx, mutatingWebhookConfiguration)).To(Succeed())

			Expect(remediator.Remediate(ctx)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mutatingWebhookConfiguration), mutatingWebhookConfiguration)).To(Succeed())

			Expect(validatingWebhookConfiguration.Annotations).NotTo(HaveKey("gardener.cloud/warning"))
			Expect(mutatingWebhookConfiguration.Annotations).NotTo(HaveKey("gardener.cloud/warning"))
		})

		It("should remediate a configmaps-catching webhook via matchConditions (name-scoped CEL)", func() {
			// This webhook intercepts ALL resources (incl. configmaps) in all namespaces except
			// kube-system/default with failurePolicy=Fail. Because the configmaps matcher entry
			// {GVR: configmaps, ObjectNames: ["kube-root-ca.crt"]} matches configmaps in EVERY
			// namespace (nil NamespaceLabels), the webhook is remediated via a name-scoped CEL
			// matchCondition that skips exactly kube-root-ca.crt, leaving everything else intact.
			existingNamespaceSelector := &metav1.LabelSelector{
				MatchExpressions: []metav1.LabelSelectorRequirement{
					{
						Key:      "kubernetes.io/metadata.name",
						Values:   []string{"kube-system", "default"},
						Operator: metav1.LabelSelectorOpNotIn,
					},
				},
			}

			validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
				Name:           "some-webhook.example.com",
				FailurePolicy:  &fail,
				TimeoutSeconds: new(int32(10)),
				Rules: []admissionregistrationv1.RuleWithOperations{
					{
						Rule: admissionregistrationv1.Rule{
							APIGroups:   []string{""},
							APIVersions: []string{"*"},
							Resources:   []string{"*"},
							Scope:       &namespacedScope,
						},
						Operations: []admissionregistrationv1.OperationType{
							admissionregistrationv1.Create,
							admissionregistrationv1.Update,
						},
					},
				},
				NamespaceSelector: existingNamespaceSelector.DeepCopy(),
			}}

			Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())

			Expect(remediator.Remediate(ctx)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
			Expect(validatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
			Expect(validatingWebhookConfiguration.Webhooks[0].MatchConditions).To(ConsistOf(expectedMatchCondition))
			// failurePolicy and the existing namespaceSelector are left UNTOUCHED (name-scoped
			// remediation is strictly additive to the matchConditions field).
			Expect(validatingWebhookConfiguration.Webhooks[0].FailurePolicy).To(Equal(&fail))
			Expect(validatingWebhookConfiguration.Webhooks[0].NamespaceSelector).To(Equal(existingNamespaceSelector))
			Expect(validatingWebhookConfiguration.Webhooks[0].ObjectSelector).To(BeNil())
		})

		It("should not re-patch a webhook that already carries the matchCondition exclusion", func() {
			// Idempotency: once the CEL exclusion is present, the name-scoped matcher must not trigger
			// another patch on subsequent care cycles. The kube-root-ca.crt matcher is name-blind and
			// keeps matching every cycle, so without the already-present check this would re-patch
			// (and rebuild the annotation) forever.
			validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
				Name:           "some-webhook.example.com",
				FailurePolicy:  &fail,
				TimeoutSeconds: new(int32(10)),
				Rules: []admissionregistrationv1.RuleWithOperations{{
					Rule: admissionregistrationv1.Rule{
						APIGroups:   []string{""},
						APIVersions: []string{"*"},
						Resources:   []string{"configmaps"},
						Scope:       &namespacedScope,
					},
					Operations: []admissionregistrationv1.OperationType{
						admissionregistrationv1.Create,
						admissionregistrationv1.Update,
					},
				}},
				// Already carries the exact exclusion the remediator would add, plus a namespaceSelector
				// excluding kube-system so the kube-system configmaps matcher no longer matches.
				NamespaceSelector: &metav1.LabelSelector{
					MatchExpressions: []metav1.LabelSelectorRequirement{{
						Key:      "kubernetes.io/metadata.name",
						Values:   []string{"kube-system"},
						Operator: metav1.LabelSelectorOpNotIn,
					}},
				},
				MatchConditions: []admissionregistrationv1.MatchCondition{expectedMatchCondition},
			}}

			Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
			resourceVersionBefore := validatingWebhookConfiguration.ResourceVersion

			Expect(remediator.Remediate(ctx)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
			Expect(validatingWebhookConfiguration.ResourceVersion).To(Equal(resourceVersionBefore), "webhook should not be re-patched when already remediated")
			Expect(validatingWebhookConfiguration.Webhooks[0].MatchConditions).To(ConsistOf(expectedMatchCondition))
		})

		It("should add the matchCondition exclusion even when failurePolicy is Ignore", func() {
			// An Ignore webhook that is up and actively denies kube-root-ca.crt still blocks the write
			// (a deny is not a failure, so Ignore does not help). The name-scoped CEL exclusion must be
			// applied regardless of failurePolicy; it is independent of the Ignore fast-path that skips
			// failurePolicy/selector remediation.
			validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
				Name:           "some-webhook.example.com",
				FailurePolicy:  &ignore,
				TimeoutSeconds: new(int32(10)),
				Rules: []admissionregistrationv1.RuleWithOperations{{
					Rule: admissionregistrationv1.Rule{
						APIGroups:   []string{""},
						APIVersions: []string{"*"},
						Resources:   []string{"configmaps"},
						Scope:       &namespacedScope,
					},
					Operations: []admissionregistrationv1.OperationType{
						admissionregistrationv1.Create,
						admissionregistrationv1.Update,
					},
				}},
			}}

			Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())
			Expect(remediator.Remediate(ctx)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
			Expect(validatingWebhookConfiguration.Webhooks[0].MatchConditions).To(ConsistOf(expectedMatchCondition))
			// failurePolicy stays Ignore and selectors are untouched (the Ignore fast-path skips those).
			Expect(validatingWebhookConfiguration.Webhooks[0].FailurePolicy).To(Equal(&ignore))
			Expect(validatingWebhookConfiguration.Webhooks[0].NamespaceSelector).To(BeNil())
			Expect(validatingWebhookConfiguration.Webhooks[0].ObjectSelector).To(BeNil())
		})

		Context("remediate offensive webhooks", func() {
			Context("validating", func() {
				It("timeoutSeconds", func() {
					validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
						Name:           "some-webhook.example.com",
						TimeoutSeconds: new(int32(30)),
					}}
					Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
					Expect(validatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(validatingWebhookConfiguration.Webhooks[0].TimeoutSeconds).To(PointTo(Equal(int32(15))))
				})

				It("timeoutSeconds when failurePolicy=Ignore", func() {
					validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
						Name:           "some-webhook.example.com",
						TimeoutSeconds: new(int32(30)),
						FailurePolicy:  &ignore,
					}}
					Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
					Expect(validatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(validatingWebhookConfiguration.Webhooks[0].TimeoutSeconds).To(PointTo(Equal(int32(15))))
				})

				It("failurePolicy", func() {
					defer test.WithVar(&matchers.WebhookConstraintMatchers, []matchers.WebhookConstraintMatcher{
						{GVR: corev1.SchemeGroupVersion.WithResource("foobars")},
						{GVR: corev1.SchemeGroupVersion.WithResource("barfoos"), ObjectLabels: map[string]string{"foo": "bar"}},
					})()

					validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
						Name:          "some-webhook.example.com",
						FailurePolicy: &fail,
						Rules: []admissionregistrationv1.RuleWithOperations{{
							Rule: admissionregistrationv1.Rule{
								APIGroups:   []string{""},
								APIVersions: []string{"v1"},
								Resources:   []string{"foobars", "barfoos"},
							},
							Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
						}},
					}}
					Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
					Expect(validatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(validatingWebhookConfiguration.Webhooks[0].FailurePolicy).To(Equal(&ignore))
				})

				It("namespaceSelector", func() {
					validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
						Name:          "some-webhook.example.com",
						FailurePolicy: &fail,
						Rules: []admissionregistrationv1.RuleWithOperations{{
							Rule: admissionregistrationv1.Rule{
								APIGroups:   []string{""},
								APIVersions: []string{"v1"},
								Resources:   []string{"pods"},
							},
							Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
						}},
					}}
					Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
					Expect(validatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(validatingWebhookConfiguration.Webhooks[0].FailurePolicy).To(Equal(&fail))
					Expect(validatingWebhookConfiguration.Webhooks[0].NamespaceSelector).NotTo(BeNil())
					Expect(validatingWebhookConfiguration.Webhooks[0].NamespaceSelector.MatchExpressions).To(ConsistOf(
						metav1.LabelSelectorRequirement{Key: "shoot.gardener.cloud/no-cleanup", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"true"}},
						metav1.LabelSelectorRequirement{Key: "gardener.cloud/purpose", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"kube-system"}},
						metav1.LabelSelectorRequirement{Key: "kubernetes.io/metadata.name", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"kube-system"}},
					))
				})

				It("objectSelector", func() {
					defer test.WithVar(&matchers.WebhookConstraintMatchers, []matchers.WebhookConstraintMatcher{
						{GVR: corev1.SchemeGroupVersion.WithResource("foobars"), ObjectLabels: map[string]string{"foo": "bar"}},
					})()

					validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
						Name:          "some-webhook.example.com",
						FailurePolicy: &fail,
						Rules: []admissionregistrationv1.RuleWithOperations{{
							Rule: admissionregistrationv1.Rule{
								APIGroups:   []string{""},
								APIVersions: []string{"v1"},
								Resources:   []string{"foobars"},
							},
							Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
						}},
					}}
					Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
					Expect(validatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(validatingWebhookConfiguration.Webhooks[0].FailurePolicy).To(Equal(&fail))
					Expect(validatingWebhookConfiguration.Webhooks[0].ObjectSelector).To(Equal(&metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{Key: "foo", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"bar"}},
						},
					}))
				})

				It("both selectors (multiple matching rules)", func() {
					defer test.WithVar(&matchers.WebhookConstraintMatchers, []matchers.WebhookConstraintMatcher{
						{GVR: corev1.SchemeGroupVersion.WithResource("foobars"), ObjectLabels: map[string]string{"foo": "bar"}},
						{GVR: corev1.SchemeGroupVersion.WithResource("barfoos"), NamespaceLabels: map[string]string{"bar": "foo"}},
						{GVR: corev1.SchemeGroupVersion.WithResource("foobazs"), NamespaceLabels: map[string]string{"foo": "baz"}, ObjectLabels: map[string]string{"foo": "baz"}},
						{GVR: corev1.SchemeGroupVersion.WithResource("foobaz2s"), NamespaceLabels: map[string]string{"foo": "baz"}, ObjectLabels: map[string]string{"foo": "baz"}},
					})()

					validatingWebhookConfiguration.Webhooks = []admissionregistrationv1.ValidatingWebhook{{
						Name:          "some-webhook.example.com",
						FailurePolicy: &fail,
						Rules: []admissionregistrationv1.RuleWithOperations{
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{""},
									APIVersions: []string{"v1"},
									Resources:   []string{"foobars", "barfoos", "foobazs"},
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
							},
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{""},
									APIVersions: []string{"v1"},
									Resources:   []string{"foobaz2s"},
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
							},
						},
					}}
					Expect(fakeClient.Create(ctx, validatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(validatingWebhookConfiguration), validatingWebhookConfiguration)).To(Succeed())
					Expect(validatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(validatingWebhookConfiguration.Webhooks[0].FailurePolicy).To(Equal(&fail))
					Expect(validatingWebhookConfiguration.Webhooks[0].ObjectSelector).To(Equal(&metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{Key: "foo", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"bar"}},
							{Key: "foo", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"baz"}},
						},
					}))
					Expect(validatingWebhookConfiguration.Webhooks[0].NamespaceSelector).To(Equal(&metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{Key: "bar", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"foo"}},
							{Key: "foo", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"baz"}},
						},
					}))
				})
			})

			Context("mutating", func() {
				It("timeoutSeconds", func() {
					mutatingWebhookConfiguration.Webhooks = []admissionregistrationv1.MutatingWebhook{{
						Name:           "some-webhook.example.com",
						TimeoutSeconds: new(int32(30)),
					}}
					Expect(fakeClient.Create(ctx, mutatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mutatingWebhookConfiguration), mutatingWebhookConfiguration)).To(Succeed())
					Expect(mutatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(mutatingWebhookConfiguration.Webhooks[0].TimeoutSeconds).To(PointTo(Equal(int32(15))))
				})

				It("timeoutSeconds when failurePolicy=Ignore", func() {
					mutatingWebhookConfiguration.Webhooks = []admissionregistrationv1.MutatingWebhook{
						{
							Name:           "some-webhook1.example.com",
							TimeoutSeconds: new(int32(30)),
							FailurePolicy:  &ignore,
						},
					}
					Expect(fakeClient.Create(ctx, mutatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mutatingWebhookConfiguration), mutatingWebhookConfiguration)).To(Succeed())
					Expect(mutatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(mutatingWebhookConfiguration.Webhooks[0].TimeoutSeconds).To(PointTo(Equal(int32(15))))
				})

				It("timeoutSeconds when failurePolicy=Ignore for lease resource", func() {
					mutatingWebhookConfiguration.Webhooks = []admissionregistrationv1.MutatingWebhook{
						{
							Name:           "some-webhook1.example.com",
							TimeoutSeconds: new(int32(10)),
							FailurePolicy:  &ignore,
							ObjectSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{
									"app.kubernetes.io/name": "test",
								},
							},
							Rules: []admissionregistrationv1.RuleWithOperations{
								{
									Rule: admissionregistrationv1.Rule{
										APIGroups:   []string{"coordination.k8s.io"},
										APIVersions: []string{"v1", "v1beta1"},
										Resources:   []string{"leases"},
									},
									Operations: []admissionregistrationv1.OperationType{
										"UPDATE",
									},
								},
							},
						},
						{
							Name:           "some-webhook2.example.com",
							TimeoutSeconds: new(int32(10)),
							FailurePolicy:  &ignore,
							Rules: []admissionregistrationv1.RuleWithOperations{
								{
									Rule: admissionregistrationv1.Rule{
										APIGroups:   []string{"coordination.k8s.io"},
										APIVersions: []string{"v1", "v1beta1"},
										Resources:   []string{"leases"},
									},
									Operations: []admissionregistrationv1.OperationType{
										"UPDATE",
									},
								},
							},
						},
						{
							Name:           "some-webhook3.example.com",
							TimeoutSeconds: new(int32(1)),
							FailurePolicy:  &ignore,
							Rules: []admissionregistrationv1.RuleWithOperations{
								{
									Rule: admissionregistrationv1.Rule{
										APIGroups:   []string{"coordination.k8s.io"},
										APIVersions: []string{"v1", "v1beta1"},
										Resources:   []string{"leases"},
									},
									Operations: []admissionregistrationv1.OperationType{
										"UPDATE",
									},
								},
							},
						},
					}
					Expect(fakeClient.Create(ctx, mutatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mutatingWebhookConfiguration), mutatingWebhookConfiguration)).To(Succeed())
					Expect(mutatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(mutatingWebhookConfiguration.Webhooks[0].TimeoutSeconds).To(PointTo(Equal(int32(10))))
					Expect(mutatingWebhookConfiguration.Webhooks[1].TimeoutSeconds).To(PointTo(Equal(int32(3))))
					Expect(mutatingWebhookConfiguration.Webhooks[2].TimeoutSeconds).To(PointTo(Equal(int32(1))))
				})

				It("failurePolicy", func() {
					defer test.WithVar(&matchers.WebhookConstraintMatchers, []matchers.WebhookConstraintMatcher{
						{GVR: corev1.SchemeGroupVersion.WithResource("foobars")},
						{GVR: corev1.SchemeGroupVersion.WithResource("barfoos"), ObjectLabels: map[string]string{"foo": "bar"}},
					})()

					mutatingWebhookConfiguration.Webhooks = []admissionregistrationv1.MutatingWebhook{{
						Name:          "some-webhook.example.com",
						FailurePolicy: &fail,
						Rules: []admissionregistrationv1.RuleWithOperations{{
							Rule: admissionregistrationv1.Rule{
								APIGroups:   []string{""},
								APIVersions: []string{"v1"},
								Resources:   []string{"foobars", "barfoos"},
							},
							Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
						}},
					}}
					Expect(fakeClient.Create(ctx, mutatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mutatingWebhookConfiguration), mutatingWebhookConfiguration)).To(Succeed())
					Expect(mutatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(mutatingWebhookConfiguration.Webhooks[0].FailurePolicy).To(Equal(&ignore))
				})

				It("namespaceSelector", func() {
					mutatingWebhookConfiguration.Webhooks = []admissionregistrationv1.MutatingWebhook{{
						Name:          "some-webhook.example.com",
						FailurePolicy: &fail,
						Rules: []admissionregistrationv1.RuleWithOperations{{
							Rule: admissionregistrationv1.Rule{
								APIGroups:   []string{""},
								APIVersions: []string{"v1"},
								Resources:   []string{"pods"},
							},
							Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
						}},
					}}
					Expect(fakeClient.Create(ctx, mutatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mutatingWebhookConfiguration), mutatingWebhookConfiguration)).To(Succeed())
					Expect(mutatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(mutatingWebhookConfiguration.Webhooks[0].FailurePolicy).To(Equal(&fail))
					Expect(mutatingWebhookConfiguration.Webhooks[0].NamespaceSelector).NotTo(BeNil())
					Expect(mutatingWebhookConfiguration.Webhooks[0].NamespaceSelector.MatchExpressions).To(ConsistOf(
						metav1.LabelSelectorRequirement{Key: "shoot.gardener.cloud/no-cleanup", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"true"}},
						metav1.LabelSelectorRequirement{Key: "gardener.cloud/purpose", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"kube-system"}},
						metav1.LabelSelectorRequirement{Key: "kubernetes.io/metadata.name", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"kube-system"}},
					))
				})

				It("objectSelector", func() {
					defer test.WithVar(&matchers.WebhookConstraintMatchers, []matchers.WebhookConstraintMatcher{
						{GVR: corev1.SchemeGroupVersion.WithResource("foobars"), ObjectLabels: map[string]string{"foo": "bar"}},
					})()

					mutatingWebhookConfiguration.Webhooks = []admissionregistrationv1.MutatingWebhook{{
						Name:          "some-webhook.example.com",
						FailurePolicy: &fail,
						Rules: []admissionregistrationv1.RuleWithOperations{{
							Rule: admissionregistrationv1.Rule{
								APIGroups:   []string{""},
								APIVersions: []string{"v1"},
								Resources:   []string{"foobars"},
							},
							Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
						}},
					}}
					Expect(fakeClient.Create(ctx, mutatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mutatingWebhookConfiguration), mutatingWebhookConfiguration)).To(Succeed())
					Expect(mutatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(mutatingWebhookConfiguration.Webhooks[0].FailurePolicy).To(Equal(&fail))
					Expect(mutatingWebhookConfiguration.Webhooks[0].ObjectSelector).To(Equal(&metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{Key: "foo", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"bar"}},
						},
					}))
				})

				It("both selectors (multiple matching rules)", func() {
					defer test.WithVar(&matchers.WebhookConstraintMatchers, []matchers.WebhookConstraintMatcher{
						{GVR: corev1.SchemeGroupVersion.WithResource("foobars"), ObjectLabels: map[string]string{"foo": "bar"}},
						{GVR: corev1.SchemeGroupVersion.WithResource("barfoos"), NamespaceLabels: map[string]string{"bar": "foo"}},
						{GVR: corev1.SchemeGroupVersion.WithResource("foobazs"), NamespaceLabels: map[string]string{"foo": "baz"}, ObjectLabels: map[string]string{"foo": "baz"}},
						{GVR: corev1.SchemeGroupVersion.WithResource("foobaz2s"), NamespaceLabels: map[string]string{"foo": "baz"}, ObjectLabels: map[string]string{"foo": "baz"}},
					})()

					mutatingWebhookConfiguration.Webhooks = []admissionregistrationv1.MutatingWebhook{{
						Name:          "some-webhook.example.com",
						FailurePolicy: &fail,
						Rules: []admissionregistrationv1.RuleWithOperations{
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{""},
									APIVersions: []string{"v1"},
									Resources:   []string{"foobars", "barfoos", "foobazs"},
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
							},
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{""},
									APIVersions: []string{"v1"},
									Resources:   []string{"foobaz2s"},
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
							},
						},
					}}
					Expect(fakeClient.Create(ctx, mutatingWebhookConfiguration)).To(Succeed())

					Expect(remediator.Remediate(ctx)).To(Succeed())

					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mutatingWebhookConfiguration), mutatingWebhookConfiguration)).To(Succeed())
					Expect(mutatingWebhookConfiguration.Annotations).To(HaveKey("gardener.cloud/warning"))
					Expect(mutatingWebhookConfiguration.Webhooks[0].FailurePolicy).To(Equal(&fail))
					Expect(mutatingWebhookConfiguration.Webhooks[0].ObjectSelector).To(Equal(&metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{Key: "foo", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"bar"}},
							{Key: "foo", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"baz"}},
						},
					}))
					Expect(mutatingWebhookConfiguration.Webhooks[0].NamespaceSelector).To(Equal(&metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{Key: "bar", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"foo"}},
							{Key: "foo", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"baz"}},
						},
					}))
				})
			})
		})
	})
})
