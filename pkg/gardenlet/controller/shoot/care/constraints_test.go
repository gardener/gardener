// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package care_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	appsv1beta1 "k8s.io/api/apps/v1beta1"
	appsv1beta2 "k8s.io/api/apps/v1beta2"
	certificatesv1 "k8s.io/api/certificates/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	coordinationv1beta1 "k8s.io/api/coordination/v1beta1"
	corev1 "k8s.io/api/core/v1"
	extensionsv1beta1 "k8s.io/api/extensions/v1beta1"
	networkingv1 "k8s.io/api/networking/v1"
	networkingv1beta1 "k8s.io/api/networking/v1beta1"
	rbacv1 "k8s.io/api/rbac/v1"
	rbacv1alpha1 "k8s.io/api/rbac/v1alpha1"
	rbacv1beta1 "k8s.io/api/rbac/v1beta1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	schedulingv1beta1 "k8s.io/api/scheduling/v1beta1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextensionsv1beta1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1beta1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	apiregistrationv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
	apiregistrationv1beta1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1beta1"
	"k8s.io/utils/clock"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	fakekubernetes "github.com/gardener/gardener/pkg/client/kubernetes/fake"
	. "github.com/gardener/gardener/pkg/gardenlet/controller/shoot/care"
	shootpkg "github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

type webhookTestCase struct {
	failurePolicy     *admissionregistrationv1.FailurePolicyType
	operationType     *admissionregistrationv1.OperationType
	gvr               schema.GroupVersionResource
	namespaceSelector *metav1.LabelSelector
	objectSelector    *metav1.LabelSelector
	timeoutSeconds    *int32
	matchConditions   []admissionregistrationv1.MatchCondition
}

func (w *webhookTestCase) build() (
	failurePolicy *admissionregistrationv1.FailurePolicyType,
	objSelector *metav1.LabelSelector,
	nsSelector *metav1.LabelSelector,
	rules []admissionregistrationv1.RuleWithOperations,
	timeoutSeconds *int32,
	matchConditions []admissionregistrationv1.MatchCondition,
) {
	failurePolicy = w.failurePolicy
	nsSelector = w.namespaceSelector
	objSelector = w.objectSelector
	timeoutSeconds = w.timeoutSeconds
	matchConditions = w.matchConditions
	rules = []admissionregistrationv1.RuleWithOperations{{
		Rule: admissionregistrationv1.Rule{
			APIGroups:   []string{w.gvr.Group},
			Resources:   []string{w.gvr.Resource},
			APIVersions: []string{w.gvr.Version},
		},
	}}

	opType := admissionregistrationv1.OperationAll
	if w.operationType != nil {
		opType = *w.operationType
	}

	rules[0].Operations = []admissionregistrationv1.OperationType{opType}
	return
}

var _ = Describe("Constraints", func() {
	var (
		clock clock.Clock
		now   = time.Date(2022, 2, 22, 22, 22, 22, 0, time.UTC)
	)

	BeforeEach(func() {
		clock = testclock.NewFakeClock(now)
	})

	Describe("#IsProblematicWebhook", func() {
		var (
			failurePolicyIgnore = admissionregistrationv1.Ignore
			failurePolicyFail   = admissionregistrationv1.Fail

			timeoutSecondsNotProblematic int32 = 15
			timeoutSecondsProblematic    int32 = 16

			operationCreate = admissionregistrationv1.Create
			operationUpdate = admissionregistrationv1.Update
			operationAll    = admissionregistrationv1.OperationAll
			operationDelete = admissionregistrationv1.Delete

			kubeSystemNamespaceProblematic = []TableEntry{
				Entry("namespaceSelector matching no-cleanup", webhookTestCase{
					namespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"shoot.gardener.cloud/no-cleanup": "true"},
					},
				}),
				Entry("namespaceSelector matching purpose", webhookTestCase{
					namespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"gardener.cloud/purpose": "kube-system"},
					},
				}),
				Entry("namespaceSelector matching name label", webhookTestCase{
					namespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"},
					},
				}),
				Entry("namespaceSelector matching all gardener labels", webhookTestCase{
					namespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"shoot.gardener.cloud/no-cleanup": "true",
							"gardener.cloud/purpose":          "kube-system",
							"kubernetes.io/metadata.name":     "kube-system",
						},
					},
				}),
			}

			kubeSystemNamespaceNotProblematic = []TableEntry{
				Entry("not matching namespaceSelector", webhookTestCase{
					namespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"foo": "bar"},
					},
				}),
				Entry("namespaceSelector excluding name label", webhookTestCase{
					namespaceSelector: &metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{
								Key:      "kubernetes.io/metadata.name",
								Operator: metav1.LabelSelectorOpNotIn,
								Values:   []string{"kube-system"},
							},
						},
					},
				}),
			}

			commonTests = func(gvr schema.GroupVersionResource, problematic, notProblematic []TableEntry) {
				if gvr.Resource == "leases" || (gvr.Group == "*" && gvr.Resource == "*") {
					problematic = append(problematic,
						Entry("failurePolicy 'Ignore' and timeoutSeconds ok", webhookTestCase{failurePolicy: &failurePolicyIgnore, timeoutSeconds: &timeoutSecondsNotProblematic}))
				} else {
					notProblematic = append(notProblematic,
						Entry("failurePolicy 'Ignore' and timeoutSeconds ok", webhookTestCase{failurePolicy: &failurePolicyIgnore, timeoutSeconds: &timeoutSecondsNotProblematic, objectSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{
								"app.kubernetes.io/name": "test",
							},
						}}),
						Entry("failurePolicy 'Ignore' and timeoutSeconds ok", webhookTestCase{failurePolicy: &failurePolicyIgnore, timeoutSeconds: &timeoutSecondsNotProblematic}))
				}

				DescribeTable(fmt.Sprintf("problematic webhook for %s", gvr.String()),
					func(testCase webhookTestCase) {
						testCase.gvr = gvr
						Expect(IsProblematicWebhook(testCase.build())).To(BeTrue(), "expected webhook to be problematic")
					},
					Entry("CREATE", webhookTestCase{
						failurePolicy:  &failurePolicyFail,
						timeoutSeconds: &timeoutSecondsProblematic,
						operationType:  &operationCreate,
					}),
					Entry("CREATE with nil failurePolicy and nil timeoutSeconds", webhookTestCase{operationType: &operationCreate}),
					Entry("CREATE with nil failurePolicy and timeoutSeconds too high",
						webhookTestCase{operationType: &operationCreate, timeoutSeconds: &timeoutSecondsProblematic}),
					Entry("CREATE with failurePolicy 'Ignore' and nil timeoutSeconds",
						webhookTestCase{failurePolicy: &failurePolicyIgnore, operationType: &operationCreate}),
					Entry("CREATE with failurePolicy 'Ignore' and timeoutSeconds too high",
						webhookTestCase{failurePolicy: &failurePolicyIgnore, operationType: &operationCreate, timeoutSeconds: &timeoutSecondsProblematic}),
					Entry("CREATE with failurePolicy 'Fail' and nil timeoutSeconds",
						webhookTestCase{failurePolicy: &failurePolicyFail, operationType: &operationCreate}),
					Entry("CREATE with failurePolicy 'Fail' and timeoutSeconds ok",
						webhookTestCase{failurePolicy: &failurePolicyFail, operationType: &operationCreate, timeoutSeconds: &timeoutSecondsNotProblematic}),
					Entry("UPDATE", webhookTestCase{operationType: &operationUpdate}),
					Entry("*", webhookTestCase{operationType: &operationAll}),
					problematic,
				)

				DescribeTable(fmt.Sprintf("not problematic webhook for %s", gvr.String()),
					func(testCase webhookTestCase) {
						testCase.gvr = gvr
						Expect(IsProblematicWebhook(testCase.build())).To(BeFalse(), "expected webhook not to be problematic")
					},
					Entry("operationType 'DELETE'", webhookTestCase{operationType: &operationDelete}),
					notProblematic,
				)
			}

			podsTestTables = func(gvr schema.GroupVersionResource) {
				commonTests(gvr, append(kubeSystemNamespaceProblematic,
					Entry("objectSelector matching no-cleanup", webhookTestCase{
						objectSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{"shoot.gardener.cloud/no-cleanup": "true"},
						},
					}),
					Entry("objectSelector matching origin", webhookTestCase{
						objectSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{"origin": "gardener"},
						},
					}),
					Entry("objectSelector matching all gardener labels", webhookTestCase{
						objectSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{
								"shoot.gardener.cloud/no-cleanup": "true",
								"origin":                          "gardener",
							},
						},
					}),
					Entry("objectSelector and namespaceSelector matching all gardener labels", webhookTestCase{
						objectSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{
								"shoot.gardener.cloud/no-cleanup": "true",
								"origin":                          "gardener",
							},
						},
						namespaceSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{
								"shoot.gardener.cloud/no-cleanup": "true",
								"gardener.cloud/purpose":          "kube-system",
							},
						},
					}),
				), append(kubeSystemNamespaceNotProblematic,
					Entry("matching objectSelector, not matching namespaceSelector", webhookTestCase{
						objectSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{
								"origin":                          "gardener",
								"shoot.gardener.cloud/no-cleanup": "true",
							},
						},
						namespaceSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{"foo": "bar"},
						},
					}),
					Entry("not matching objectSelector", webhookTestCase{
						objectSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{"foo": "bar"},
						},
					}),
					Entry("matching namespaceSelector, not matching objectSelector", webhookTestCase{
						objectSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{"foo": "bar"},
						},
						namespaceSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{
								"shoot.gardener.cloud/no-cleanup": "true",
								"gardener.cloud/purpose":          "kube-system",
							},
						},
					}),
				))
			}

			namespacesTestTables = func(gvr schema.GroupVersionResource) {
				var (
					problematic = []TableEntry{
						Entry("namespaceSelector matching purpose", webhookTestCase{
							namespaceSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"gardener.cloud/purpose": "kube-system"},
							},
						}),
						Entry("objectSelector matching purpose", webhookTestCase{
							objectSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"gardener.cloud/purpose": "kube-system"},
							},
						}),
					}
					notProblematic = []TableEntry{
						Entry("namespaceSelector not matching purpose", webhookTestCase{
							namespaceSelector: &metav1.LabelSelector{
								MatchExpressions: []metav1.LabelSelectorRequirement{
									{Key: "gardener.cloud/purpose", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"kube-system"}},
								},
							},
						}),
						Entry("not matching namespaceSelector", webhookTestCase{
							namespaceSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"foo": "bar"},
							},
						}),
						Entry("objectSelector not matching purpose", webhookTestCase{
							objectSelector: &metav1.LabelSelector{
								MatchExpressions: []metav1.LabelSelectorRequirement{
									{Key: "gardener.cloud/purpose", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"kube-system"}},
								},
							},
						}),
						Entry("not matching objectSelector", webhookTestCase{
							objectSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"foo": "bar"},
							},
						}),
						Entry("matching objectSelector, not matching namespaceSelector", webhookTestCase{
							objectSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"gardener.cloud/purpose": "kube-system"},
							},
							namespaceSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"foo": "bar"},
							},
						}),
						Entry("matching namespaceSelector, not matching objectSelector", webhookTestCase{
							objectSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"foo": "bar"},
							},
							namespaceSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"gardener.cloud/purpose": "kube-system"},
							},
						}),
					}
				)

				commonTests(gvr, problematic, notProblematic)
			}

			kubeSystemNamespaceTables = func(gvr schema.GroupVersionResource) {
				commonTests(gvr, kubeSystemNamespaceProblematic, kubeSystemNamespaceNotProblematic)
			}

			// configMapsTestTables is a dedicated split of kubeSystemNamespaceTables for the configmaps
			// resource. The new matcher entry {GVR: configmaps, ObjectNames: ["kube-root-ca.crt"]} has nil
			// NamespaceLabels, so it matches configmaps webhooks in EVERY namespace regardless of the
			// namespaceSelector (name-blind detection; remediation is name-scoped via CEL matchConditions).
			// Therefore the two namespaceSelector-based entries that are NOT problematic for other
			// kube-system-scoped resources (secrets/serviceaccounts/controllerrevisions/...) ARE problematic
			// for configmaps. This split keeps the shared kubeSystemNamespaceNotProblematic list untouched
			// for all other resources while documenting the deliberately extended configmaps behavior
			// (orchestrator decision 1).
			configMapsNamespaceProblematic = append(append([]TableEntry{}, kubeSystemNamespaceProblematic...),
				Entry("not matching namespaceSelector", webhookTestCase{
					namespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"foo": "bar"},
					},
				}),
				Entry("namespaceSelector excluding name label", webhookTestCase{
					namespaceSelector: &metav1.LabelSelector{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{
								Key:      "kubernetes.io/metadata.name",
								Operator: metav1.LabelSelectorOpNotIn,
								Values:   []string{"kube-system"},
							},
						},
					},
				}),
				Entry("configmaps CREATE with failurePolicy 'Fail' is problematic across all namespaces", webhookTestCase{
					failurePolicy: &failurePolicyFail,
					operationType: &operationCreate,
				}),
			)

			configMapsTestTables = func(gvr schema.GroupVersionResource) {
				// configmaps has NO non-problematic namespaceSelector-based entries anymore: the
				// name-scoped matcher makes any configmaps CREATE/UPDATE webhook problematic.
				commonTests(gvr, configMapsNamespaceProblematic, nil)
			}

			withoutSelectorsTables = func(gvr schema.GroupVersionResource) {
				commonTests(gvr, []TableEntry{}, []TableEntry{})
			}
		)

		podsTestTables(corev1.SchemeGroupVersion.WithResource("pods"))
		podsTestTables(corev1.SchemeGroupVersion.WithResource("pods/status"))
		configMapsTestTables(corev1.SchemeGroupVersion.WithResource("configmaps"))
		withoutSelectorsTables(corev1.SchemeGroupVersion.WithResource("endpoints"))
		kubeSystemNamespaceTables(corev1.SchemeGroupVersion.WithResource("secrets"))
		kubeSystemNamespaceTables(corev1.SchemeGroupVersion.WithResource("serviceaccounts"))
		withoutSelectorsTables(corev1.SchemeGroupVersion.WithResource("services"))
		withoutSelectorsTables(corev1.SchemeGroupVersion.WithResource("services/status"))
		withoutSelectorsTables(corev1.SchemeGroupVersion.WithResource("nodes"))
		withoutSelectorsTables(corev1.SchemeGroupVersion.WithResource("nodes/status"))
		namespacesTestTables(corev1.SchemeGroupVersion.WithResource("namespaces"))
		namespacesTestTables(corev1.SchemeGroupVersion.WithResource("namespaces/status"))

		kubeSystemNamespaceTables(appsv1.SchemeGroupVersion.WithResource("controllerrevisions"))
		kubeSystemNamespaceTables(appsv1.SchemeGroupVersion.WithResource("daemonsets"))
		kubeSystemNamespaceTables(appsv1.SchemeGroupVersion.WithResource("daemonsets/status"))
		kubeSystemNamespaceTables(appsv1.SchemeGroupVersion.WithResource("deployments"))
		kubeSystemNamespaceTables(appsv1.SchemeGroupVersion.WithResource("deployments/scale"))
		kubeSystemNamespaceTables(appsv1.SchemeGroupVersion.WithResource("replicasets"))
		kubeSystemNamespaceTables(appsv1.SchemeGroupVersion.WithResource("replicasets/status"))
		kubeSystemNamespaceTables(appsv1.SchemeGroupVersion.WithResource("replicasets/scale"))

		// don't remove this version if deprecated / removed
		kubeSystemNamespaceTables(appsv1beta1.SchemeGroupVersion.WithResource("controllerrevisions"))
		kubeSystemNamespaceTables(appsv1beta1.SchemeGroupVersion.WithResource("daemonsets"))
		kubeSystemNamespaceTables(appsv1beta1.SchemeGroupVersion.WithResource("daemonsets/status"))
		kubeSystemNamespaceTables(appsv1beta1.SchemeGroupVersion.WithResource("deployments"))
		kubeSystemNamespaceTables(appsv1beta1.SchemeGroupVersion.WithResource("deployments/scale"))
		kubeSystemNamespaceTables(appsv1beta1.SchemeGroupVersion.WithResource("replicasets"))
		kubeSystemNamespaceTables(appsv1beta1.SchemeGroupVersion.WithResource("replicasets/status"))
		kubeSystemNamespaceTables(appsv1beta1.SchemeGroupVersion.WithResource("replicasets/scale"))

		// don't remove this version if deprecated / removed
		kubeSystemNamespaceTables(appsv1beta2.SchemeGroupVersion.WithResource("controllerrevisions"))
		kubeSystemNamespaceTables(appsv1beta2.SchemeGroupVersion.WithResource("daemonsets"))
		kubeSystemNamespaceTables(appsv1beta2.SchemeGroupVersion.WithResource("daemonsets/status"))
		kubeSystemNamespaceTables(appsv1beta2.SchemeGroupVersion.WithResource("deployments"))
		kubeSystemNamespaceTables(appsv1beta2.SchemeGroupVersion.WithResource("deployments/scale"))
		kubeSystemNamespaceTables(appsv1beta2.SchemeGroupVersion.WithResource("replicasets"))
		kubeSystemNamespaceTables(appsv1beta2.SchemeGroupVersion.WithResource("replicasets/status"))
		kubeSystemNamespaceTables(appsv1beta2.SchemeGroupVersion.WithResource("replicasets/scale"))

		// don't remove this version if deprecated / removed
		kubeSystemNamespaceTables(extensionsv1beta1.SchemeGroupVersion.WithResource("controllerrevisions"))
		kubeSystemNamespaceTables(extensionsv1beta1.SchemeGroupVersion.WithResource("daemonsets"))
		kubeSystemNamespaceTables(extensionsv1beta1.SchemeGroupVersion.WithResource("daemonsets/status"))
		kubeSystemNamespaceTables(extensionsv1beta1.SchemeGroupVersion.WithResource("deployments"))
		kubeSystemNamespaceTables(extensionsv1beta1.SchemeGroupVersion.WithResource("deployments/scale"))
		kubeSystemNamespaceTables(extensionsv1beta1.SchemeGroupVersion.WithResource("replicasets"))
		kubeSystemNamespaceTables(extensionsv1beta1.SchemeGroupVersion.WithResource("replicasets/status"))
		kubeSystemNamespaceTables(extensionsv1beta1.SchemeGroupVersion.WithResource("replicasets/scale"))
		kubeSystemNamespaceTables(extensionsv1beta1.SchemeGroupVersion.WithResource("networkpolicies"))

		// there are no non-problematic webhooks expected for leases because
		// Gardener considers all leases in all namespaces
		commonTests(coordinationv1.SchemeGroupVersion.WithResource("leases"), kubeSystemNamespaceProblematic, nil)
		withoutSelectorsTables(coordinationv1.SchemeGroupVersion.WithResource("leases"))
		withoutSelectorsTables(coordinationv1beta1.SchemeGroupVersion.WithResource("leases"))

		kubeSystemNamespaceTables(networkingv1.SchemeGroupVersion.WithResource("networkpolicies"))
		kubeSystemNamespaceTables(networkingv1beta1.SchemeGroupVersion.WithResource("networkpolicies"))

		withoutSelectorsTables(rbacv1.SchemeGroupVersion.WithResource("clusterroles"))
		withoutSelectorsTables(rbacv1.SchemeGroupVersion.WithResource("clusterrolebindings"))
		kubeSystemNamespaceTables(rbacv1.SchemeGroupVersion.WithResource("roles"))
		kubeSystemNamespaceTables(rbacv1.SchemeGroupVersion.WithResource("rolebindings"))

		withoutSelectorsTables(rbacv1alpha1.SchemeGroupVersion.WithResource("clusterroles"))
		withoutSelectorsTables(rbacv1alpha1.SchemeGroupVersion.WithResource("clusterrolebindings"))
		kubeSystemNamespaceTables(rbacv1alpha1.SchemeGroupVersion.WithResource("roles"))
		kubeSystemNamespaceTables(rbacv1alpha1.SchemeGroupVersion.WithResource("rolebindings"))

		withoutSelectorsTables(rbacv1beta1.SchemeGroupVersion.WithResource("clusterroles"))
		withoutSelectorsTables(rbacv1beta1.SchemeGroupVersion.WithResource("clusterrolebindings"))
		kubeSystemNamespaceTables(rbacv1beta1.SchemeGroupVersion.WithResource("roles"))
		kubeSystemNamespaceTables(rbacv1beta1.SchemeGroupVersion.WithResource("rolebindings"))

		withoutSelectorsTables(apiextensionsv1.SchemeGroupVersion.WithResource("customresourcedefinitions"))
		withoutSelectorsTables(apiextensionsv1.SchemeGroupVersion.WithResource("customresourcedefinitions/status"))

		withoutSelectorsTables(apiextensionsv1beta1.SchemeGroupVersion.WithResource("customresourcedefinitions"))
		withoutSelectorsTables(apiextensionsv1beta1.SchemeGroupVersion.WithResource("customresourcedefinitions/status"))

		withoutSelectorsTables(apiregistrationv1.SchemeGroupVersion.WithResource("apiservices"))
		withoutSelectorsTables(apiregistrationv1.SchemeGroupVersion.WithResource("apiservices/status"))

		withoutSelectorsTables(apiregistrationv1beta1.SchemeGroupVersion.WithResource("apiservices"))
		withoutSelectorsTables(apiregistrationv1beta1.SchemeGroupVersion.WithResource("apiservices/status"))

		withoutSelectorsTables(certificatesv1.SchemeGroupVersion.WithResource("certificatesigningrequests"))
		withoutSelectorsTables(certificatesv1.SchemeGroupVersion.WithResource("certificatesigningrequests/status"))
		withoutSelectorsTables(certificatesv1.SchemeGroupVersion.WithResource("certificatesigningrequests/approval"))

		withoutSelectorsTables(schedulingv1.SchemeGroupVersion.WithResource("priorityclasses"))
		withoutSelectorsTables(schedulingv1beta1.SchemeGroupVersion.WithResource("priorityclasses"))

		withoutSelectorsTables(schema.GroupVersionResource{
			Group:    "*",
			Version:  "*",
			Resource: "*",
		})
		withoutSelectorsTables(schema.GroupVersionResource{
			Group:    "apps",
			Version:  "*",
			Resource: "*",
		})
		withoutSelectorsTables(schema.GroupVersionResource{
			Group:    "apps",
			Version:  "v1",
			Resource: "*",
		})

		It("should not block another resource", func() {
			wh := webhookTestCase{
				failurePolicy: &failurePolicyFail,
				gvr:           schema.GroupVersionResource{Group: "foo", Resource: "bar", Version: "baz"},
				operationType: &operationCreate,
			}

			Expect(IsProblematicWebhook(wh.build())).To(BeFalse())
		})

		Context("name-scoped CEL exclusion (kube-root-ca.crt)", func() {
			var (
				configMapsGVR     = corev1.SchemeGroupVersion.WithResource("configmaps")
				excludeKubeRootCA = []admissionregistrationv1.MatchCondition{{
					Name:       "gardener-exclude-kube-root-ca.crt",
					Expression: `!(request.resource.group == "" && request.resource.resource == "configmaps" && object != null && has(object.metadata.name) && object.metadata.name == "kube-root-ca.crt")`,
				}}
				// Excludes kube-system so the kube-system configmaps matcher does NOT match; only the
				// name-blind kube-root-ca.crt matcher remains.
				excludeKubeSystemNS = &metav1.LabelSelector{
					MatchExpressions: []metav1.LabelSelectorRequirement{{
						Key:      "kubernetes.io/metadata.name",
						Operator: metav1.LabelSelectorOpNotIn,
						Values:   []string{"kube-system"},
					}},
				}
			)

			It("(a) broad configmaps Fail without the matchCondition is problematic", func() {
				wh := webhookTestCase{
					failurePolicy: &failurePolicyFail,
					gvr:           configMapsGVR,
					operationType: &operationCreate,
				}
				Expect(IsProblematicWebhook(wh.build())).To(BeTrue())
			})

			It("(b) broad configmaps Fail WITH the matchCondition is STILL problematic (kube-system matcher)", func() {
				// The CEL exclusion discounts only the kube-root-ca.crt matcher; the kube-system
				// configmaps matcher still matches because no namespaceSelector excludes it. This is the
				// intermediate state where only the matchConditions have been remediated - it proves the
				// discount does not clear a webhook that is still a kube-system hazard. (In the full care
				// flow the remediator also extends the namespaceSelector in the same cycle, so a broad
				// webhook does not stay in this state - see the selector-remediation path.)
				wh := webhookTestCase{
					failurePolicy:   &failurePolicyFail,
					gvr:             configMapsGVR,
					operationType:   &operationCreate,
					matchConditions: excludeKubeRootCA,
				}
				Expect(IsProblematicWebhook(wh.build())).To(BeTrue())
			})

			It("(c) configmaps Fail excluding kube-system WITH the matchCondition is not problematic", func() {
				wh := webhookTestCase{
					failurePolicy:     &failurePolicyFail,
					gvr:               configMapsGVR,
					operationType:     &operationCreate,
					namespaceSelector: excludeKubeSystemNS,
					matchConditions:   excludeKubeRootCA,
				}
				Expect(IsProblematicWebhook(wh.build())).To(BeFalse())
			})

			It("(c-control) configmaps Fail excluding kube-system WITHOUT the matchCondition is problematic", func() {
				wh := webhookTestCase{
					failurePolicy:     &failurePolicyFail,
					gvr:               configMapsGVR,
					operationType:     &operationCreate,
					namespaceSelector: excludeKubeSystemNS,
				}
				Expect(IsProblematicWebhook(wh.build())).To(BeTrue())
			})

			It("(d) is problematic when a matchCondition reuses the gardener-exclude name but has a different expression", func() {
				// Provenance guard: trusting the name alone would let a hand-written condition masquerade
				// as Gardener's remediation. The check verifies the expression too, so a forged/broken
				// condition does not discount the matcher.
				wh := webhookTestCase{
					failurePolicy:     &failurePolicyFail,
					gvr:               configMapsGVR,
					operationType:     &operationCreate,
					namespaceSelector: excludeKubeSystemNS,
					matchConditions: []admissionregistrationv1.MatchCondition{{
						Name:       "gardener-exclude-kube-root-ca.crt",
						Expression: "true", // not the real exclusion expression
					}},
				}
				Expect(IsProblematicWebhook(wh.build())).To(BeTrue())
			})
		})
	})

	Describe("Constraint", func() {
		var (
			ctx                   = context.Background()
			controlPlaneNamespace = "shoot--foo--bar"
			gardenClient          client.Client
			seedClient            client.Client
			shootClient           client.Client

			constraint *Constraint

			newCASecret = func(validUntilTime time.Time) *corev1.Secret {
				return &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "some-secret-",
						Namespace:    controlPlaneNamespace,
						Labels: map[string]string{
							"managed-by":       "secrets-manager",
							"manager-identity": "gardenlet",
							"persist":          "true",
							"valid-until-time": strconv.FormatInt(validUntilTime.Unix(), 10),
						},
					},
					Data: map[string][]byte{"ca.crt": []byte(""), "ca.key": []byte("")},
				}
			}
		)

		BeforeEach(func() {
			gardenClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).Build()
			seedClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
			shootClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.ShootScheme).Build()

			shoot := &shootpkg.Shoot{
				ControlPlaneNamespace: controlPlaneNamespace,
			}
			shoot.SetInfo(&gardencorev1beta1.Shoot{})

			constraint = NewConstraint(
				GinkgoLogr,
				shoot,
				gardenClient,
				seedClient,
				func() (kubernetes.Interface, bool, error) {
					return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
				},
				clock,
			)
		})

		Describe("#Check", func() {
			var (
				shoot = &gardencorev1beta1.Shoot{
					Status: gardencorev1beta1.ShootStatus{
						Constraints: []gardencorev1beta1.Condition{
							{Type: gardencorev1beta1.ShootHibernationPossible},
							{Type: gardencorev1beta1.ShootMaintenancePreconditionsSatisfied},
							{Type: gardencorev1beta1.ShootCRDsWithProblematicConversionWebhooks},
							{Type: gardencorev1beta1.ShootManualInPlaceWorkersUpdated},
							{Type: gardencorev1beta1.ShootAutomaticCredentialsRotationPossible},
							{Type: gardencorev1beta1.ShootManagedResourcesHonored},
							{Type: gardencorev1beta1.ShootPreservedFailedMachinesAbsent},
							{Type: gardencorev1beta1.ShootControlPlaneKubernetesVersionSupported},
							{Type: gardencorev1beta1.ShootMachineImagesVersionSupported},
							{Type: gardencorev1beta1.ShootWorkerPoolKubeletVersionSupported},
						},
					},
				}

				constraints = NewShootConstraints(testclock.NewFakeClock(time.Time{}), shoot)
			)

			It("should remove the 'CACertificateValiditiesAcceptable' constraint because it's true", func() {
				Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
					OfType(gardencorev1beta1.ShootCACertificateValiditiesAcceptable),
				))
			})

			It("should keep the 'CACertificateValiditiesAcceptable' constraint because it's false (before pardoned)", func() {
				Expect(seedClient.Create(ctx, newCASecret(now))).To(Succeed())

				Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
					OfType(gardencorev1beta1.ShootCACertificateValiditiesAcceptable),
					WithStatus(gardencorev1beta1.ConditionProgressing),
					WithReason("ExpiringCACertificates"),
				))
			})

			It("should not keep the `CRDsWithProblematicConversionWebhooks` condition when it's true", func() {
				Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
					OfType(gardencorev1beta1.ShootCRDsWithProblematicConversionWebhooks),
				))
			})

			It("should keep the `CRDsWithProblematicConversionWebhooks` condition when it's false", func() {
				crd1 := &apiextensionsv1.CustomResourceDefinition{
					ObjectMeta: metav1.ObjectMeta{
						Name: "sample1.example.com",
					},
					Spec: apiextensionsv1.CustomResourceDefinitionSpec{
						Conversion: &apiextensionsv1.CustomResourceConversion{
							Strategy: "Webhook",
						},
					},
					Status: apiextensionsv1.CustomResourceDefinitionStatus{
						StoredVersions: []string{"v1", "v1beta1"},
					},
				}
				crd2 := &apiextensionsv1.CustomResourceDefinition{
					ObjectMeta: metav1.ObjectMeta{
						Name: "sample2.example.com",
					},
					Spec: apiextensionsv1.CustomResourceDefinitionSpec{
						Conversion: &apiextensionsv1.CustomResourceConversion{
							Strategy: "None",
						},
					},
					Status: apiextensionsv1.CustomResourceDefinitionStatus{
						StoredVersions: []string{"v1"},
					},
				}
				Expect(shootClient.Create(ctx, crd1)).To(Succeed())
				Expect(shootClient.Create(ctx, crd2)).To(Succeed())

				Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
					OfType(gardencorev1beta1.ShootCRDsWithProblematicConversionWebhooks),
					WithStatus(gardencorev1beta1.ConditionProgressing),
					WithReason("CRDsWithProblematicConversionWebhooks"),
					WithMessage(fmt.Sprintf("Some CRDs in your cluster have multiple stored versions present and have a conversion webhook configured: %s.", crd1.Name)),
				))
			})

			It("should surface a configmaps-catching webhook via the MaintenancePreconditionsSatisfied and HibernationPossible constraints", func() {
				// A failurePolicy=Fail webhook on configmaps blocks writes to kube-root-ca.crt during CA
				// rotation. The {GVR: configmaps, ObjectNames: ["kube-root-ca.crt"]} matcher makes such a
				// webhook problematic in every namespace, so the operator-facing signal is the existing
				// MaintenancePreconditionsSatisfied / HibernationPossible constraints naming the webhook -
				// no dedicated KubeRootCACertificatesUpToDate constraint is needed.
				failurePolicyFail := admissionregistrationv1.Fail
				webhookConfig := &admissionregistrationv1.ValidatingWebhookConfiguration{
					ObjectMeta: metav1.ObjectMeta{Name: "block-kube-root-ca"},
					Webhooks: []admissionregistrationv1.ValidatingWebhook{{
						Name:          "block-kube-root-ca.example.com",
						FailurePolicy: &failurePolicyFail,
						Rules: []admissionregistrationv1.RuleWithOperations{{
							Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create, admissionregistrationv1.Update},
							Rule: admissionregistrationv1.Rule{
								APIGroups:   []string{""},
								APIVersions: []string{"v1"},
								Resources:   []string{"configmaps"},
							},
						}},
					}},
				}
				Expect(shootClient.Create(ctx, webhookConfig)).To(Succeed())

				result := constraint.Check(ctx, constraints)
				Expect(result).To(ContainCondition(
					OfType(gardencorev1beta1.ShootMaintenancePreconditionsSatisfied),
					WithStatus(gardencorev1beta1.ConditionProgressing),
					WithReason("ProblematicWebhooks"),
					WithMessage(`ValidatingWebhookConfiguration "block-kube-root-ca" is problematic: webhook "block-kube-root-ca.example.com"`),
				))
				Expect(result).To(ContainCondition(
					OfType(gardencorev1beta1.ShootHibernationPossible),
					WithStatus(gardencorev1beta1.ConditionProgressing),
					WithReason("ProblematicWebhooks"),
				))
			})

			It("should report `RemediatedWebhooks` once the kube-root-ca.crt webhook is CEL-excluded and no longer otherwise problematic", func() {
				// The webhook excludes kube-system (so the kube-system configmaps matcher does not match),
				// carries the gardener-exclude-kube-root-ca.crt CEL exclusion (so the name-scoped matcher is
				// discounted) and the remediation annotation. It is therefore no longer problematic, and the
				// constraint falls through to the RemediatedWebhooks branch.
				failurePolicyFail := admissionregistrationv1.Fail
				webhookConfig := &admissionregistrationv1.ValidatingWebhookConfiguration{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "block-kube-root-ca",
						Annotations: map[string]string{"gardener.cloud/warning": "remediated by Gardener"},
					},
					Webhooks: []admissionregistrationv1.ValidatingWebhook{{
						Name:          "block-kube-root-ca.example.com",
						FailurePolicy: &failurePolicyFail,
						NamespaceSelector: &metav1.LabelSelector{
							MatchExpressions: []metav1.LabelSelectorRequirement{{
								Key:      "kubernetes.io/metadata.name",
								Operator: metav1.LabelSelectorOpNotIn,
								Values:   []string{"kube-system"},
							}},
						},
						MatchConditions: []admissionregistrationv1.MatchCondition{{
							Name:       "gardener-exclude-kube-root-ca.crt",
							Expression: `!(request.resource.group == "" && request.resource.resource == "configmaps" && object != null && has(object.metadata.name) && object.metadata.name == "kube-root-ca.crt")`,
						}},
						Rules: []admissionregistrationv1.RuleWithOperations{{
							Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create, admissionregistrationv1.Update},
							Rule: admissionregistrationv1.Rule{
								APIGroups:   []string{""},
								APIVersions: []string{"v1"},
								Resources:   []string{"configmaps"},
							},
						}},
					}},
				}
				Expect(shootClient.Create(ctx, webhookConfig)).To(Succeed())

				Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
					OfType(gardencorev1beta1.ShootMaintenancePreconditionsSatisfied),
					WithStatus(gardencorev1beta1.ConditionProgressing),
					WithReason("RemediatedWebhooks"),
				))
			})

			It("should stay `ProblematicWebhooks` when the webhook carries the CEL exclusion but still matches kube-system configmaps", func() {
				// Models the intermediate state where only the matchConditions have been remediated but the
				// namespaceSelector has not yet been extended to exclude kube-system (e.g. mid-remediation,
				// or if selector remediation is disabled). The CEL exclusion discounts only the
				// kube-root-ca.crt matcher; the kube-system configmaps matcher still matches, so the webhook
				// stays problematic even with the remediation annotation present. This proves the discount
				// does not mask the kube-system hazard. In the normal care flow the remediator also extends
				// the namespaceSelector in the same cycle (see the RemediatedWebhooks test below), so a broad
				// webhook does not remain in this state.
				failurePolicyFail := admissionregistrationv1.Fail
				webhookConfig := &admissionregistrationv1.ValidatingWebhookConfiguration{
					ObjectMeta: metav1.ObjectMeta{
						Name:        "block-kube-root-ca",
						Annotations: map[string]string{"gardener.cloud/warning": "remediated by Gardener"},
					},
					Webhooks: []admissionregistrationv1.ValidatingWebhook{{
						Name:          "block-kube-root-ca.example.com",
						FailurePolicy: &failurePolicyFail,
						MatchConditions: []admissionregistrationv1.MatchCondition{{
							Name:       "gardener-exclude-kube-root-ca.crt",
							Expression: `!(request.resource.group == "" && request.resource.resource == "configmaps" && object != null && has(object.metadata.name) && object.metadata.name == "kube-root-ca.crt")`,
						}},
						Rules: []admissionregistrationv1.RuleWithOperations{{
							Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create, admissionregistrationv1.Update},
							Rule: admissionregistrationv1.Rule{
								APIGroups:   []string{""},
								APIVersions: []string{"v1"},
								Resources:   []string{"configmaps"},
							},
						}},
					}},
				}
				Expect(shootClient.Create(ctx, webhookConfig)).To(Succeed())

				Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
					OfType(gardencorev1beta1.ShootMaintenancePreconditionsSatisfied),
					WithStatus(gardencorev1beta1.ConditionProgressing),
					WithReason("ProblematicWebhooks"),
				))
			})

			Context("#ManualInPlaceWorkersUpdated", func() {
				BeforeEach(func() {
					shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{
						{
							Name:           "worker1",
							UpdateStrategy: new(gardencorev1beta1.ManualInPlaceUpdate),
						},
					}
					shoot.Status.InPlaceUpdates = &gardencorev1beta1.InPlaceUpdatesStatus{
						PendingWorkerUpdates: &gardencorev1beta1.PendingWorkerUpdates{
							ManualInPlaceUpdate: []string{"worker1"},
						},
					}
					shootPkg := &shootpkg.Shoot{
						ControlPlaneNamespace: controlPlaneNamespace,
					}
					shootPkg.SetInfo(shoot)

					constraint = NewConstraint(
						GinkgoLogr,
						shootPkg,
						gardenClient,
						seedClient,
						func() (kubernetes.Interface, bool, error) {
							return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
						},
						clock,
					)
				})

				It("should remove the 'ManualInPlaceWorkersUpdated' constraint because it's true", func() {
					shoot.Status.InPlaceUpdates = nil

					shootPkg := &shootpkg.Shoot{
						ControlPlaneNamespace: controlPlaneNamespace,
					}
					shootPkg.SetInfo(shoot)

					constraint = NewConstraint(
						GinkgoLogr,
						shootPkg,
						gardenClient,
						seedClient,
						func() (kubernetes.Interface, bool, error) {
							return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
						},
						clock,
					)

					Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
						OfType(gardencorev1beta1.ShootManualInPlaceWorkersUpdated),
					))
				})

				It("should remove the 'ManualInPlaceWorkersUpdated' constraint because the Shoot is workerless", func() {
					shoot.Spec.Provider.Workers = nil

					shootPkg := &shootpkg.Shoot{
						ControlPlaneNamespace: controlPlaneNamespace,
					}
					shootPkg.SetInfo(shoot)

					constraint = NewConstraint(
						GinkgoLogr,
						shootPkg,
						gardenClient,
						seedClient,
						func() (kubernetes.Interface, bool, error) {
							return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
						},
						clock,
					)

					Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
						OfType(gardencorev1beta1.ShootManualInPlaceWorkersUpdated),
					))
				})

				It("should keep the 'ManualInPlaceWorkersUpdated' constraint because it's false during create", func() {
					Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
						OfType(gardencorev1beta1.ShootManualInPlaceWorkersUpdated),
						WithStatus(gardencorev1beta1.ConditionProgressing),
						WithReason("WorkerPoolsWithManualInPlaceUpdateStrategyPending"),
						WithMessage("Some worker pools in your Shoot with update strategy ManualInPlaceUpdate are pending update: worker1"),
					))
				})

				It("should keep the 'ManualInPlaceWorkersUpdated' constraint because it's false during reconcile", func() {
					shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{
						Type:  gardencorev1beta1.LastOperationTypeReconcile,
						State: gardencorev1beta1.LastOperationStateSucceeded,
					}

					shootPkg := &shootpkg.Shoot{
						ControlPlaneNamespace: controlPlaneNamespace,
					}
					shootPkg.SetInfo(shoot)

					constraint = NewConstraint(
						GinkgoLogr,
						shootPkg,
						gardenClient,
						seedClient,
						func() (kubernetes.Interface, bool, error) {
							return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
						},
						clock,
					)

					Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
						OfType(gardencorev1beta1.ShootManualInPlaceWorkersUpdated),
						WithStatus(gardencorev1beta1.ConditionFalse),
						WithReason("WorkerPoolsWithManualInPlaceUpdateStrategyPending"),
						WithMessage("Some worker pools in your Shoot with update strategy ManualInPlaceUpdate are pending update: worker1"),
					))
				})
			})

			Context("#AutomaticCredentialsRotationPossible", func() {
				BeforeEach(func() {
					shoot = &gardencorev1beta1.Shoot{
						ObjectMeta: metav1.ObjectMeta{
							CreationTimestamp: metav1.NewTime(clock.Now().Add(-48 * time.Hour)),
						},
						Spec: gardencorev1beta1.ShootSpec{
							Maintenance: &gardencorev1beta1.Maintenance{
								AutoRotation: &gardencorev1beta1.MaintenanceAutoRotation{
									Credentials: &gardencorev1beta1.MaintenanceCredentialsAutoRotation{
										ETCDEncryptionKey: &gardencorev1beta1.MaintenanceRotationConfig{
											RotationPeriod: &metav1.Duration{Duration: 24 * time.Hour},
										},
									},
								},
							},
						},
					}
				})

				JustBeforeEach(func() {
					shootPkg := &shootpkg.Shoot{ControlPlaneNamespace: controlPlaneNamespace}
					shootPkg.SetInfo(shoot)
					constraint = NewConstraint(GinkgoLogr, shootPkg, gardenClient, seedClient,
						func() (kubernetes.Interface, bool, error) {
							return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
						}, clock)
				})

				It("should remove the constraint when shoot has no hibernation schedule", func() {
					Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
						OfType(gardencorev1beta1.ShootAutomaticCredentialsRotationPossible),
					))
				})

				It("should keep the constraint when the maintenance window is within the hibernation window", func() {
					shoot.Spec.Maintenance.TimeWindow = &gardencorev1beta1.MaintenanceTimeWindow{
						Begin: "010000+0000",
						End:   "020000+0000",
					}
					shoot.Spec.Hibernation = &gardencorev1beta1.Hibernation{
						Schedules: []gardencorev1beta1.HibernationSchedule{
							{Start: new("0 0 * * *"), End: new("0 8 * * *")},
						},
					}

					Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
						OfType(gardencorev1beta1.ShootAutomaticCredentialsRotationPossible),
						WithStatus(gardencorev1beta1.ConditionProgressing),
						WithReason("MaintenanceWindowDuringHibernation"),
					))
				})

				It("should remove the constraint when the maintenance window is outside the hibernation window", func() {
					shoot.Spec.Maintenance = &gardencorev1beta1.Maintenance{
						TimeWindow: &gardencorev1beta1.MaintenanceTimeWindow{
							Begin: "100000+0000",
							End:   "110000+0000",
						},
					}
					shoot.Spec.Hibernation = &gardencorev1beta1.Hibernation{
						Schedules: []gardencorev1beta1.HibernationSchedule{
							{Start: new("0 0 * * *"), End: new("0 8 * * *")},
						},
					}

					Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
						OfType(gardencorev1beta1.ShootAutomaticCredentialsRotationPossible),
					))
				})

				Context("when shoot is hibernated", func() {
					JustBeforeEach(func() {
						shootPkg := &shootpkg.Shoot{
							ControlPlaneNamespace: controlPlaneNamespace,
							HibernationEnabled:    true,
						}
						shoot.Status.IsHibernated = true
						shootPkg.SetInfo(shoot)
						constraint = NewConstraint(GinkgoLogr, shootPkg, gardenClient, seedClient,
							func() (kubernetes.Interface, bool, error) {
								return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
							}, clock)
						constraints = NewShootConstraints(testclock.NewFakeClock(time.Time{}), shootPkg.GetInfo())
					})

					It("should remove the constraint when there is no problematic schedule", func() {
						shoot.Status.Constraints = []gardencorev1beta1.Condition{
							{Type: gardencorev1beta1.ShootAutomaticCredentialsRotationPossible, Status: gardencorev1beta1.ConditionTrue},
						}

						Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
							OfType(gardencorev1beta1.ShootAutomaticCredentialsRotationPossible),
						))
					})

					It("should preserve the constraint when the configuration is problematic", func() {
						shoot.Spec.Maintenance.TimeWindow = &gardencorev1beta1.MaintenanceTimeWindow{
							Begin: "010000+0000",
							End:   "020000+0000",
						}
						shoot.Spec.Hibernation = &gardencorev1beta1.Hibernation{
							Schedules: []gardencorev1beta1.HibernationSchedule{
								{Start: new("0 0 * * *"), End: new("0 8 * * *")},
							},
						}

						Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
							OfType(gardencorev1beta1.ShootAutomaticCredentialsRotationPossible),
							WithReason("MaintenanceWindowDuringHibernation"),
						))
					})

					It("should report WakeUpRequiredForRotation when hibernated without schedules", func() {
						shoot.Spec.Maintenance.TimeWindow = &gardencorev1beta1.MaintenanceTimeWindow{
							Begin: "010000+0000",
							End:   "020000+0000",
						}

						Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
							OfType(gardencorev1beta1.ShootAutomaticCredentialsRotationPossible),
							WithReason("WakeUpRequiredForRotation"),
						))
					})
				})
			})

			Context("#HasIgnoredManagedResources", func() {
				It("should remove the constraint when no ManagedResources exist", func() {
					Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
						OfType(gardencorev1beta1.ShootManagedResourcesHonored),
					))
				})

				It("should remove the constraint when a ManagedResource has ignore=false", func() {
					mr := &resourcesv1alpha1.ManagedResource{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "foo",
							Namespace: controlPlaneNamespace,
							Annotations: map[string]string{
								resourcesv1alpha1.Ignore: "false",
							},
						},
					}
					Expect(seedClient.Create(ctx, mr)).To(Succeed())

					Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
						OfType(gardencorev1beta1.ShootManagedResourcesHonored),
					))
				})

				It("should keep the constraint when ManagedResources are ignored during reconcile", func() {
					for _, name := range []string{"foo", "bar", "baz"} {
						mr := &resourcesv1alpha1.ManagedResource{
							ObjectMeta: metav1.ObjectMeta{
								Name:      name,
								Namespace: controlPlaneNamespace,
								Annotations: map[string]string{
									resourcesv1alpha1.Ignore: "true",
								},
							},
						}
						Expect(seedClient.Create(ctx, mr)).To(Succeed())
					}

					Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
						OfType(gardencorev1beta1.ShootManagedResourcesHonored),
						WithStatus(gardencorev1beta1.ConditionProgressing),
						WithReason("ManagedResourcesIgnored"),
						WithMessageSubstrings("bar, baz, foo"),
					))
				})

				Context("when shoot is hibernated", func() {
					var hibernatedConstraint *Constraint

					BeforeEach(func() {
						shootPkg := &shootpkg.Shoot{
							ControlPlaneNamespace: controlPlaneNamespace,
							HibernationEnabled:    true,
						}
						shootPkg.SetInfo(shoot)

						hibernatedConstraint = NewConstraint(
							GinkgoLogr,
							shootPkg,
							gardenClient,
							seedClient,
							func() (kubernetes.Interface, bool, error) {
								return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
							},
							clock,
						)
					})

					It("should remove the constraint when there are no ignored ManagedResources", func() {
						hibernatedShoot := &gardencorev1beta1.Shoot{
							Status: gardencorev1beta1.ShootStatus{
								Constraints: []gardencorev1beta1.Condition{
									{Type: gardencorev1beta1.ShootManagedResourcesHonored, Status: gardencorev1beta1.ConditionTrue},
								},
							},
						}
						hibernatedConstraints := NewShootConstraints(testclock.NewFakeClock(time.Time{}), hibernatedShoot)

						Expect(hibernatedConstraint.Check(ctx, hibernatedConstraints)).NotTo(ContainCondition(
							OfType(gardencorev1beta1.ShootManagedResourcesHonored),
						))
					})

					It("should preserve the constraint when ManagedResources are ignored", func() {
						mr := &resourcesv1alpha1.ManagedResource{
							ObjectMeta: metav1.ObjectMeta{
								Name:      "foo",
								Namespace: controlPlaneNamespace,
								Annotations: map[string]string{
									resourcesv1alpha1.Ignore: "true",
								},
							},
						}
						Expect(seedClient.Create(ctx, mr)).To(Succeed())

						Expect(hibernatedConstraint.Check(ctx, constraints)).To(ContainCondition(
							OfType(gardencorev1beta1.ShootManagedResourcesHonored),
							WithReason("ManagedResourcesIgnored"),
							WithMessageSubstrings("foo"),
						))
					})
				})

				Context("#PreservedFailedMachinesAbsent", func() {
					BeforeEach(func() {
						shootPkg := &shootpkg.Shoot{
							ControlPlaneNamespace: controlPlaneNamespace,
						}
						shootPkg.SetInfo(&gardencorev1beta1.Shoot{
							Spec: gardencorev1beta1.ShootSpec{
								Provider: gardencorev1beta1.Provider{
									Workers: []gardencorev1beta1.Worker{{Name: "worker"}},
								},
							},
						})
						constraint = NewConstraint(
							GinkgoLogr,
							shootPkg,
							gardenClient,
							seedClient,
							func() (kubernetes.Interface, bool, error) {
								return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
							},
							clock,
						)
					})

					It("should remove the constraint when no MachineDeployments exist", func() {
						Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
							OfType(gardencorev1beta1.ShootPreservedFailedMachinesAbsent),
						))
					})

					It("should remove the constraint when no MachineDeployments have preserved failed replicas", func() {
						Expect(seedClient.Create(ctx, &machinev1alpha1.MachineDeployment{
							ObjectMeta: metav1.ObjectMeta{Name: "deploy-1", Namespace: controlPlaneNamespace},
							Status:     machinev1alpha1.MachineDeploymentStatus{PreservedFailedReplicas: 0},
						})).To(Succeed())

						Expect(constraint.Check(ctx, constraints)).NotTo(ContainCondition(
							OfType(gardencorev1beta1.ShootPreservedFailedMachinesAbsent),
						))
					})

					It("should keep the constraint when MachineDeployments have preserved failed replicas", func() {
						Expect(seedClient.Create(ctx, &machinev1alpha1.MachineDeployment{
							ObjectMeta: metav1.ObjectMeta{Name: "deploy-1", Namespace: controlPlaneNamespace},
							Status:     machinev1alpha1.MachineDeploymentStatus{PreservedFailedReplicas: 2},
						})).To(Succeed())
						Expect(seedClient.Create(ctx, &machinev1alpha1.MachineDeployment{
							ObjectMeta: metav1.ObjectMeta{Name: "deploy-2", Namespace: controlPlaneNamespace},
							Status:     machinev1alpha1.MachineDeploymentStatus{PreservedFailedReplicas: 1},
						})).To(Succeed())

						Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
							OfType(gardencorev1beta1.ShootPreservedFailedMachinesAbsent),
							WithStatus(gardencorev1beta1.ConditionProgressing),
							WithReason("FailedMachinesPreserved"),
							WithMessageSubstrings("3 preserved failed machine(s)"),
						))
					})
				})
			})
		})

		Describe("#CheckIfCACertificateValiditiesAcceptable", func() {
			var (
				expectTrueCondition = func(status gardencorev1beta1.ConditionStatus, reason, message string, errorCodes []gardencorev1beta1.ErrorCode) {
					Expect(status).To(Equal(gardencorev1beta1.ConditionTrue))
					Expect(reason).To(Equal("NoExpiringCACertificates"))
					Expect(message).To(Equal("All CA certificates are still valid for at least 8760h0m0s."))
					Expect(errorCodes).To(BeNil())
				}
				expectFalseCondition = func(status gardencorev1beta1.ConditionStatus, reason, message string, errorCodes []gardencorev1beta1.ErrorCode, expectedMessage string) {
					Expect(status).To(Equal(gardencorev1beta1.ConditionFalse))
					Expect(reason).To(Equal("ExpiringCACertificates"))
					Expect(message).To(Equal("Some CA certificates are expiring in less than 8760h0m0s, you should rotate them: " + expectedMessage))
					Expect(errorCodes).To(BeNil())
				}
			)

			It("should return a 'true' condition when there are no secrets", func() {
				status, reason, message, errorCodes, err := constraint.CheckIfCACertificateValiditiesAcceptable(ctx)
				Expect(err).NotTo(HaveOccurred())
				expectTrueCondition(status, reason, message, errorCodes)
			})

			It("should return a 'true' condition when there are no CA secrets", func() {
				secret := newCASecret(now.Add(time.Second))
				secret.Data = nil
				Expect(seedClient.Create(ctx, secret)).To(Succeed())

				status, reason, message, errorCodes, err := constraint.CheckIfCACertificateValiditiesAcceptable(ctx)
				Expect(err).NotTo(HaveOccurred())
				expectTrueCondition(status, reason, message, errorCodes)
			})

			It("should return a 'true' condition when there are only CA secrets valid long enough", func() {
				Expect(seedClient.Create(ctx, newCASecret(now.Add(24*time.Hour*365*4)))).To(Succeed())
				Expect(seedClient.Create(ctx, newCASecret(now.Add(24*time.Hour*365*3)))).To(Succeed())
				Expect(seedClient.Create(ctx, newCASecret(now.Add(24*time.Hour*365*2)))).To(Succeed())

				status, reason, message, errorCodes, err := constraint.CheckIfCACertificateValiditiesAcceptable(ctx)
				Expect(err).NotTo(HaveOccurred())
				expectTrueCondition(status, reason, message, errorCodes)
			})

			It("should return a 'false' condition when there are CA secrets not valid long enough", func() {
				Expect(seedClient.Create(ctx, newCASecret(now.Add(24*time.Hour*365*4)))).To(Succeed())
				Expect(seedClient.Create(ctx, newCASecret(now.Add(24*time.Hour*365*3)))).To(Succeed())
				Expect(seedClient.Create(ctx, newCASecret(now.Add(24*time.Hour*365*2)))).To(Succeed())
				Expect(seedClient.Create(ctx, newCASecret(now.Add(24*time.Hour*365*1)))).To(Succeed())
				Expect(seedClient.Create(ctx, newCASecret(now))).To(Succeed())

				status, reason, message, errorCodes, err := constraint.CheckIfCACertificateValiditiesAcceptable(ctx)
				Expect(err).NotTo(HaveOccurred())
				expectFalseCondition(status, reason, message, errorCodes, fmt.Sprintf(`"" (expiring at %s)`, now.String()))
			})

			It("should return an error when the valid-until-time label cannot be parsed", func() {
				secret := newCASecret(now)
				secret.Labels["valid-until-time"] = "unparsable"
				Expect(seedClient.Create(ctx, secret)).To(Succeed())

				status, reason, message, errorCodes, err := constraint.CheckIfCACertificateValiditiesAcceptable(ctx)
				Expect(err).To(MatchError(ContainSubstring("could not parse valid-until-time label from secret")))
				Expect(status).To(BeEmpty())
				Expect(reason).To(BeEmpty())
				Expect(message).To(BeEmpty())
				Expect(errorCodes).To(BeNil())
			})
		})

		Describe("#CheckIfControlPlaneKubernetesVersionIsSupported", func() {
			var (
				expectTrueCondition = func(status gardencorev1beta1.ConditionStatus, reason, message string) {
					Expect(status).To(Equal(gardencorev1beta1.ConditionTrue))
					Expect(reason).To(Equal("ControlPlaneKubernetesVersionLifecycleClassificationSupported"))
					Expect(message).To(Equal("The Shoot's control plane Kubernetes version is classified as supported in the CloudProfile."))
				}

				expectFalseCondition = func(status gardencorev1beta1.ConditionStatus, reason, message string, expectedClassification gardencorev1beta1.VersionClassification, expectedReason string) {
					Expect(status).To(Equal(gardencorev1beta1.ConditionFalse))
					Expect(reason).To(Equal(expectedReason))
					Expect(message).To(Equal(fmt.Sprintf("The Shoot's control plane Kubernetes version is classified as %s in the CloudProfile.", expectedClassification)))
				}

				expectUnknownCondition = func(status gardencorev1beta1.ConditionStatus, reason, message string, err error, expectedVersion string) {
					Expect(status).To(Equal(gardencorev1beta1.ConditionUnknown))
					Expect(reason).To(Equal("ControlPlaneKubernetesVersionLifecycleClassificationUnknown"))
					Expect(message).To(Equal("Unknown lifecycle classification of the Shoot's control plane Kubernetes version: " + expectedVersion))
					Expect(err).To(MatchError("unknown lifecycle classification of the Shoot's control plane Kubernetes version: " + expectedVersion))
				}

				createConstraint = func(offsetSupported, offsetDeprecated, offsetExpired, offsetPreview time.Duration, kubernetesVersion string) *Constraint {
					seedClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
					shootClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.ShootScheme).Build()

					shoot := &shootpkg.Shoot{
						CloudProfile: &gardencorev1beta1.CloudProfile{
							Spec: gardencorev1beta1.CloudProfileSpec{
								Kubernetes: gardencorev1beta1.KubernetesSettings{
									Versions: []gardencorev1beta1.ExpirableVersion{
										{
											Version: "0.42", Lifecycle: []gardencorev1beta1.LifecycleStage{
												{
													Classification: gardencorev1beta1.ClassificationSupported,
													StartTime:      &metav1.Time{Time: time.Now().Add(offsetSupported * time.Hour)},
												},
												{
													Classification: gardencorev1beta1.ClassificationDeprecated,
													StartTime:      &metav1.Time{Time: time.Now().Add(offsetDeprecated * time.Hour)},
												},
												{
													Classification: gardencorev1beta1.ClassificationExpired,
													StartTime:      &metav1.Time{Time: time.Now().Add(offsetExpired * time.Hour)},
												},
												{
													Classification: gardencorev1beta1.ClassificationPreview,
													StartTime:      &metav1.Time{Time: time.Now().Add(offsetPreview * time.Hour)},
												},
											},
										},
									},
								},
							},
						},
					}
					shoot.SetInfo(&gardencorev1beta1.Shoot{
						Spec: gardencorev1beta1.ShootSpec{
							CloudProfile: &gardencorev1beta1.CloudProfileReference{Name: "test-profile", Kind: "CloudProfile"},
							Kubernetes: gardencorev1beta1.Kubernetes{
								Version: kubernetesVersion,
							},
						},
					})
					shoot.CloudProfile.Name = "test-profile"
					Expect(gardenClient.Create(ctx, shoot.CloudProfile)).To(Succeed())

					return NewConstraint(
						GinkgoLogr,
						shoot,
						gardenClient,
						seedClient,
						func() (kubernetes.Interface, bool, error) {
							return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
						},
						clock,
					)
				}
			)

			It("should return a 'true' condition when the Kubernetes version is supported", func() {
				constraint = createConstraint(-24, 24, 24, 24, "0.42")
				status, reason, message, err := constraint.CheckIfControlPlaneKubernetesVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				expectTrueCondition(status, reason, message)
			})

			It("should return a 'false' condition when the Kubernetes version is deprecated", func() {
				constraint = createConstraint(24, -24, 24, 24, "0.42")
				status, reason, message, err := constraint.CheckIfControlPlaneKubernetesVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				expectFalseCondition(status, reason, message, gardencorev1beta1.ClassificationDeprecated, "ControlPlaneKubernetesVersionLifecycleClassificationDeprecated")
			})

			It("should return a 'false' condition when the Kubernetes version is expired", func() {
				constraint = createConstraint(24, 24, -24, 24, "0.42")
				status, reason, message, err := constraint.CheckIfControlPlaneKubernetesVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				expectFalseCondition(status, reason, message, gardencorev1beta1.ClassificationExpired, "ControlPlaneKubernetesVersionLifecycleClassificationExpired")
			})

			It("should return a 'false' condition when the Kubernetes version is in preview", func() {
				constraint = createConstraint(24, 24, 24, -24, "0.42")
				status, reason, message, err := constraint.CheckIfControlPlaneKubernetesVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				expectFalseCondition(status, reason, message, gardencorev1beta1.ClassificationPreview, "ControlPlaneKubernetesVersionLifecycleClassificationPreview")
			})

			It("should return a 'false' condition when the Kubernetes version is unavailable", func() {
				constraint = createConstraint(24, 24, 24, 24, "0.42")
				status, reason, message, err := constraint.CheckIfControlPlaneKubernetesVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				expectFalseCondition(status, reason, message, gardencorev1beta1.ClassificationUnavailable, "ControlPlaneKubernetesVersionLifecycleClassificationUnavailable")
			})

			It("should return an error when the Kubernetes version is not found in the CloudProfile", func() {
				constraint = createConstraint(-24, 24, 24, 24, "0.43")
				status, reason, message, err := constraint.CheckIfControlPlaneKubernetesVersionIsSupported(ctx, gardenClient)
				expectUnknownCondition(status, reason, message, err, "0.43")
			})

			It("should return an error when the Kubernetes version has an unknown classification", func() {
				constraint = createConstraint(-24, 24, 24, 24, "0.42")
				cloudProfile := &gardencorev1beta1.CloudProfile{}
				Expect(gardenClient.Get(ctx, client.ObjectKey{Name: "test-profile"}, cloudProfile)).To(Succeed())
				cloudProfile.Spec.Kubernetes.Versions[0].Lifecycle = []gardencorev1beta1.LifecycleStage{{Classification: "new-classification"}}
				Expect(gardenClient.Update(ctx, cloudProfile)).To(Succeed())

				status, reason, message, err := constraint.CheckIfControlPlaneKubernetesVersionIsSupported(ctx, gardenClient)
				expectUnknownCondition(status, reason, message, err, "0.42")
			})

			It("should not panic when the CloudProfile* is nil", func() {
				_, _, _, err := constraint.CheckIfControlPlaneKubernetesVersionIsSupported(ctx, gardenClient)
				Expect(err).To(HaveOccurred())
			})

		})

		Describe("#CheckIfmachineImageVersionIsSupported", func() {
			var (
				expectTrueCondition = func(status gardencorev1beta1.ConditionStatus, reason, message string) {
					Expect(status).To(Equal(gardencorev1beta1.ConditionTrue))
					Expect(reason).To(Equal("MachineImageVersionsLifecycleClassificationSupported"))
					Expect(message).To(Equal("All of the Shoot's MachineImage versions are classified as supported."))
				}

				expectFalseCondition = func(status gardencorev1beta1.ConditionStatus, reason, message string, expectedClassification gardencorev1beta1.VersionClassification, expectedReason string) {
					Expect(status).To(Equal(gardencorev1beta1.ConditionFalse))
					Expect(reason).To(Equal(expectedReason))
					Expect(message).To(Equal(fmt.Sprintf("At least one MachineImage version of the Shoot is not classified as supported (found: MachineImage gardenlinux2 with version 0.43 classified as %s; there might be more, this list is not exhaustive).", expectedClassification)))
				}

				expectUnknownMachineImageCondition = func(status gardencorev1beta1.ConditionStatus, reason, message string, err error, expectedMachineImage string) {
					Expect(status).To(Equal(gardencorev1beta1.ConditionUnknown))
					Expect(reason).To(Equal("MachineImageVersionsLifecycleClassificationUnknown"))
					Expect(message).To(Equal(fmt.Sprintf("At least one MachineImage of the Shoot is not found in the CloudProfile (MachineImage %s not found; there might be more, this list is not exhaustive).", expectedMachineImage)))
					Expect(err).To(MatchError(fmt.Sprintf("at least one MachineImage of the Shoot is not found in the CloudProfile (MachineImage %s not found; there might be more, this list is not exhaustive)", expectedMachineImage)))
				}

				expectUnknownMachineImageVersionCondition = func(status gardencorev1beta1.ConditionStatus, reason, message string, err error, expectedMachineImage, expectedVersion string) {
					Expect(status).To(Equal(gardencorev1beta1.ConditionUnknown))
					Expect(reason).To(Equal("MachineImageVersionsLifecycleClassificationUnknown"))
					Expect(message).To(Equal(fmt.Sprintf("At least one MachineImage version of the Shoot is not found in the CloudProfile (MachineImage %s with version %s not found; there might be more, this list is not exhaustive).", expectedMachineImage, expectedVersion)))
					Expect(err).To(MatchError(fmt.Sprintf("at least one MachineImage version of the Shoot is not found in the CloudProfile (MachineImage %s with version %s not found; there might be more, this list is not exhaustive)", expectedMachineImage, expectedVersion)))
				}

				createConstraint = func(offsetSupported, offsetDeprecated, offsetExpired, offsetPreview time.Duration, machineImage2, machineImage2Version string) *Constraint {
					seedClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
					shootClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.ShootScheme).Build()

					shoot := &shootpkg.Shoot{
						CloudProfile: &gardencorev1beta1.CloudProfile{
							Spec: gardencorev1beta1.CloudProfileSpec{
								MachineImages: []gardencorev1beta1.MachineImage{
									{
										Name: "gardenlinux",
										Versions: []gardencorev1beta1.MachineImageVersion{
											{
												ExpirableVersion: gardencorev1beta1.ExpirableVersion{
													Version: "0.42", Lifecycle: []gardencorev1beta1.LifecycleStage{
														{
															Classification: gardencorev1beta1.ClassificationSupported,
															StartTime:      &metav1.Time{Time: time.Now().Add(-24 * time.Hour)},
														},
														{
															Classification: gardencorev1beta1.ClassificationDeprecated,
															StartTime:      &metav1.Time{Time: time.Now().Add(24 * time.Hour)},
														},
														{
															Classification: gardencorev1beta1.ClassificationExpired,
															StartTime:      &metav1.Time{Time: time.Now().Add(24 * time.Hour)},
														},
														{
															Classification: gardencorev1beta1.ClassificationPreview,
															StartTime:      &metav1.Time{Time: time.Now().Add(24 * time.Hour)},
														},
													},
												},
											},
										},
									},
									{
										Name: "gardenlinux2",
										Versions: []gardencorev1beta1.MachineImageVersion{
											{
												ExpirableVersion: gardencorev1beta1.ExpirableVersion{
													Version: "0.43", Lifecycle: []gardencorev1beta1.LifecycleStage{
														{
															Classification: gardencorev1beta1.ClassificationSupported,
															StartTime:      &metav1.Time{Time: time.Now().Add(offsetSupported * time.Hour)},
														},
														{
															Classification: gardencorev1beta1.ClassificationDeprecated,
															StartTime:      &metav1.Time{Time: time.Now().Add(offsetDeprecated * time.Hour)},
														},
														{
															Classification: gardencorev1beta1.ClassificationExpired,
															StartTime:      &metav1.Time{Time: time.Now().Add(offsetExpired * time.Hour)},
														},
														{
															Classification: gardencorev1beta1.ClassificationPreview,
															StartTime:      &metav1.Time{Time: time.Now().Add(offsetPreview * time.Hour)},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					}
					shoot.SetInfo(&gardencorev1beta1.Shoot{
						Spec: gardencorev1beta1.ShootSpec{
							CloudProfile: &gardencorev1beta1.CloudProfileReference{Name: "test-profile", Kind: "CloudProfile"},
							Provider: gardencorev1beta1.Provider{
								Workers: []gardencorev1beta1.Worker{
									{
										Machine: gardencorev1beta1.Machine{
											Image: &gardencorev1beta1.ShootMachineImage{
												Name:    "gardenlinux",
												Version: new(string("0.42")),
											},
										},
									},
									{
										Machine: gardencorev1beta1.Machine{
											Image: &gardencorev1beta1.ShootMachineImage{
												Name:    machineImage2,
												Version: new(machineImage2Version),
											},
										},
									},
								},
							},
						},
					})
					shoot.CloudProfile.Name = "test-profile"
					Expect(gardenClient.Create(ctx, shoot.CloudProfile)).To(Succeed())

					return NewConstraint(
						GinkgoLogr,
						shoot,
						gardenClient,
						seedClient,
						func() (kubernetes.Interface, bool, error) {
							return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
						},
						clock,
					)
				}
			)

			It("should return a 'true' condition when all MachineImage versions are supported", func() {
				constraint = createConstraint(-24, 24, 24, 24, "gardenlinux2", "0.43")
				status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				expectTrueCondition(status, reason, message)
			})

			It("should return a 'false' condition when one MachineImage version is deprecated", func() {
				constraint = createConstraint(24, -24, 24, 24, "gardenlinux2", "0.43")
				status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				expectFalseCondition(status, reason, message, gardencorev1beta1.ClassificationDeprecated, "MachineImageVersionsLifecycleClassificationDeprecated")
			})

			It("should return a 'false' condition when one MachineImage version is expired", func() {
				constraint = createConstraint(24, 24, -24, 24, "gardenlinux2", "0.43")
				status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				expectFalseCondition(status, reason, message, gardencorev1beta1.ClassificationExpired, "MachineImageVersionsLifecycleClassificationExpired")
			})

			It("should return a 'false' condition when one MachineImage version is in preview", func() {
				constraint = createConstraint(24, 24, 24, -24, "gardenlinux2", "0.43")
				status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				expectFalseCondition(status, reason, message, gardencorev1beta1.ClassificationPreview, "MachineImageVersionsLifecycleClassificationPreview")
			})

			It("should return a 'false' condition when one MachineImage version is unavailable", func() {
				constraint = createConstraint(24, 24, 24, 24, "gardenlinux2", "0.43")
				status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				expectFalseCondition(status, reason, message, gardencorev1beta1.ClassificationUnavailable, "MachineImageVersionsLifecycleClassificationUnavailable")
			})

			It("should return an error when one MachineImage is not found in the CloudProfile", func() {
				constraint = createConstraint(24, 24, 24, 24, "gardenlinux3", "0.43")
				status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
				expectUnknownMachineImageCondition(status, reason, message, err, "gardenlinux3")
			})

			It("should return an error when the MachineImage version is not found in the CloudProfile", func() {
				constraint = createConstraint(-24, 24, 24, 24, "gardenlinux2", "0.44")
				status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
				expectUnknownMachineImageVersionCondition(status, reason, message, err, "gardenlinux2", "0.44")
			})

			It("should not panic when the CloudProfile* is nil", func() {
				_, _, _, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
				Expect(err).To(HaveOccurred())
			})

			It("should omit the machine image constraint for unmanaged self-hosted Shoots without an image version", func() {
				shootInfo := &gardencorev1beta1.Shoot{
					Spec: gardencorev1beta1.ShootSpec{
						CloudProfile: &gardencorev1beta1.CloudProfileReference{Name: "missing-profile", Kind: "CloudProfile"},
						Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{{
							Name:         "control-plane",
							ControlPlane: &gardencorev1beta1.WorkerControlPlane{},
							Machine: gardencorev1beta1.Machine{Image: &gardencorev1beta1.ShootMachineImage{
								Name: "gardenlinux",
							}},
						}}},
					},
				}
				shoot := &shootpkg.Shoot{ControlPlaneNamespace: controlPlaneNamespace}
				shoot.SetInfo(shootInfo)
				constraint = NewConstraint(GinkgoLogr, shoot, gardenClient, seedClient,
					func() (kubernetes.Interface, bool, error) {
						return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
					}, clock)

				status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
				Expect(err).NotTo(HaveOccurred())
				Expect(status).To(Equal(gardencorev1beta1.ConditionTrue))
				Expect(reason).To(Equal("MachineImageVersionsLifecycleClassificationNotApplicable"))
				Expect(message).To(Equal("For unmanaged infrastructure shoots, the OS is not managed by the shoot."))
				Expect(constraint.Check(ctx, NewShootConstraints(clock, shootInfo))).NotTo(ContainCondition(
					OfType(gardencorev1beta1.ShootMachineImagesVersionSupported),
				))
			})

			Context("urgency ordering", func() {
				var hibernationEnabled bool

				BeforeEach(func() {
					hibernationEnabled = false
				})

				testCases := []struct {
					classification gardencorev1beta1.VersionClassification
					reasonSuffix   string
					isError        bool
				}{
					{gardencorev1beta1.ClassificationSupported, "Supported", false},
					{gardencorev1beta1.ClassificationPreview, "Preview", false},
					{gardencorev1beta1.ClassificationUnavailable, "Unavailable", false},
					{gardencorev1beta1.ClassificationDeprecated, "Deprecated", false},
					{gardencorev1beta1.ClassificationExpired, "Expired", false},
					{"missing-machine", "Unknown", true},
					{"missing-version", "Unknown", true},
					{"new-classification", "Unknown", true},
				}

				createConstraintForClassifications := func(classifications ...gardencorev1beta1.VersionClassification) *Constraint {
					machineImage := gardencorev1beta1.MachineImage{Name: "gardenlinux"}
					for _, testCase := range testCases {
						if testCase.classification == "missing-machine" || testCase.classification == "missing-version" {
							continue
						}
						machineImage.Versions = append(machineImage.Versions, gardencorev1beta1.MachineImageVersion{
							ExpirableVersion: gardencorev1beta1.ExpirableVersion{
								Version: string(testCase.classification),
								Lifecycle: []gardencorev1beta1.LifecycleStage{{
									Classification: testCase.classification,
								}},
							},
						})
					}

					shootInfo := &gardencorev1beta1.Shoot{
						Spec: gardencorev1beta1.ShootSpec{
							CloudProfile: &gardencorev1beta1.CloudProfileReference{Name: "test-profile", Kind: "CloudProfile"},
						},
					}
					for _, classification := range classifications {
						image := &gardencorev1beta1.ShootMachineImage{Name: machineImage.Name, Version: new(string(classification))}
						switch classification {
						case "missing-machine":
							image.Name = "missing-image"
						case "nil-version":
							image.Version = nil
						}
						shootInfo.Spec.Provider.Workers = append(shootInfo.Spec.Provider.Workers, gardencorev1beta1.Worker{
							Machine: gardencorev1beta1.Machine{Image: image},
						})
					}

					shoot := &shootpkg.Shoot{
						HibernationEnabled: hibernationEnabled,
						CloudProfile: &gardencorev1beta1.CloudProfile{
							Spec: gardencorev1beta1.CloudProfileSpec{MachineImages: []gardencorev1beta1.MachineImage{machineImage}},
						},
					}
					shoot.SetInfo(shootInfo)
					shoot.CloudProfile.Name = "test-profile"
					Expect(gardenClient.Create(ctx, shoot.CloudProfile)).To(Succeed())
					return NewConstraint(GinkgoLogr, shoot, gardenClient, seedClient,
						func() (kubernetes.Interface, bool, error) {
							return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), true, nil
						}, clock)
				}

				var entries []TableEntry
				for firstIndex, first := range testCases {
					for secondIndex, second := range testCases {
						expected := first
						// The first error takes precedence over all valid lifecycle classifications.
						if !first.isError && (second.isError || secondIndex > firstIndex) {
							expected = second
						}
						entries = append(entries, Entry(fmt.Sprintf("%s before %s", first.classification, second.classification),
							first.classification, second.classification, expected.classification, expected.reasonSuffix))
					}
				}

				DescribeTable("should return the first error or the most urgent valid classification",
					func(first, second, expectedClassification gardencorev1beta1.VersionClassification, expectedReasonSuffix string) {
						constraint = createConstraintForClassifications(first, second)
						status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
						switch expectedClassification {
						case gardencorev1beta1.ClassificationSupported:
							Expect(err).NotTo(HaveOccurred())
							expectTrueCondition(status, reason, message)
						case "missing-machine":
							expectUnknownMachineImageCondition(status, reason, message, err, "missing-image")
						case "missing-version":
							expectUnknownMachineImageVersionCondition(status, reason, message, err, "gardenlinux", "missing-version")
						case "new-classification":
							Expect(status).To(Equal(gardencorev1beta1.ConditionUnknown))
							Expect(reason).To(Equal("MachineImageVersionsLifecycleClassificationUnknown"))
							Expect(message).To(Equal("At least one MachineImage version of the Shoot has an unknown classification (MachineImage gardenlinux with version new-classification is classified as new-classification; there might be more, this list is not exhaustive)."))
							Expect(err).To(MatchError("at least one MachineImage version of the Shoot has an unknown classification (MachineImage gardenlinux with version new-classification is classified as new-classification; there might be more, this list is not exhaustive)"))
						default:
							Expect(err).NotTo(HaveOccurred())
							Expect(status).To(Equal(gardencorev1beta1.ConditionFalse))
							Expect(reason).To(Equal("MachineImageVersionsLifecycleClassification" + expectedReasonSuffix))
							Expect(message).To(Equal(fmt.Sprintf("At least one MachineImage version of the Shoot is not classified as supported (found: MachineImage gardenlinux with version %s classified as %s; there might be more, this list is not exhaustive).", expectedClassification, expectedClassification)))
						}
					},
					entries,
				)

				It("should return a 'true' condition when there are no workers", func() {
					constraint = createConstraintForClassifications()
					status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
					Expect(err).NotTo(HaveOccurred())
					expectTrueCondition(status, reason, message)
				})

				It("should return an error for a nil MachineImage version without panicking", func() {
					constraint = createConstraintForClassifications("nil-version")
					status, reason, message, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
					expectUnknownMachineImageCondition(status, reason, message, err, "gardenlinux")
				})

				DescribeTable("should expose errors as unknown constraints even after an expired version",
					func(classification gardencorev1beta1.VersionClassification, hibernated bool) {
						hibernationEnabled = hibernated
						constraint = createConstraintForClassifications(gardencorev1beta1.ClassificationExpired, classification)
						_, _, _, err := constraint.CheckIfMachineImageVersionIsSupported(ctx, gardenClient)
						Expect(err).To(HaveOccurred())

						constraints := NewShootConstraints(clock, &gardencorev1beta1.Shoot{})
						Expect(constraint.Check(ctx, constraints)).To(ContainCondition(
							OfType(gardencorev1beta1.ShootMachineImagesVersionSupported),
							WithStatus(gardencorev1beta1.ConditionUnknown),
							WithReason(gardencorev1beta1.ConditionCheckError),
							WithMessage(err.Error()),
						))
					},
					Entry("missing machine", gardencorev1beta1.VersionClassification("missing-machine"), false),
					Entry("missing version", gardencorev1beta1.VersionClassification("missing-version"), false),
					Entry("unknown classification", gardencorev1beta1.VersionClassification("new-classification"), false),
					Entry("nil version", gardencorev1beta1.VersionClassification("nil-version"), false),
					Entry("missing machine while hibernated", gardencorev1beta1.VersionClassification("missing-machine"), true),
					Entry("missing version while hibernated", gardencorev1beta1.VersionClassification("missing-version"), true),
					Entry("unknown classification while hibernated", gardencorev1beta1.VersionClassification("new-classification"), true),
					Entry("nil version while hibernated", gardencorev1beta1.VersionClassification("nil-version"), true),
				)
			})

		})

		Describe("#CheckIfWorkerPoolKubeletVersionIsSupported", func() {
			const (
				controlPlaneVersion        = "1.35.0"
				supportedVersion           = "1.34.5"
				previewVersion             = "1.34.4"
				unavailableVersion         = "1.34.3"
				deprecatedVersion          = "1.34.2"
				expiredVersion             = "1.34.1"
				unknownVersion             = "1.34.0"
				emptyClassificationVersion = "1.33.9"
				missingVersion             = "1.33.0"
			)

			type versionTestCase struct {
				version        string
				classification gardencorev1beta1.VersionClassification
				reasonSuffix   string
				errorMessage   string
			}

			testCases := []versionTestCase{
				{supportedVersion, gardencorev1beta1.ClassificationSupported, "Supported", ""},
				{previewVersion, gardencorev1beta1.ClassificationPreview, "Preview", ""},
				{unavailableVersion, gardencorev1beta1.ClassificationUnavailable, "Unavailable", ""},
				{deprecatedVersion, gardencorev1beta1.ClassificationDeprecated, "Deprecated", ""},
				{expiredVersion, gardencorev1beta1.ClassificationExpired, "Expired", ""},
				{missingVersion, "", "Unknown", "not found in the CloudProfile"},
				{unknownVersion, "new-classification", "Unknown", "has an unknown classification"},
				{emptyClassificationVersion, "", "Unknown", "has an unknown classification"},
			}

			var (
				shoot                       *shootpkg.Shoot
				shootInfo                   *gardencorev1beta1.Shoot
				cloudProfile                *gardencorev1beta1.CloudProfile
				apiServerRunning            bool
				initializeShootClientsError error
			)

			workerForVersion := func(name, version string) gardencorev1beta1.Worker {
				return gardencorev1beta1.Worker{
					Name:       name,
					Kubernetes: &gardencorev1beta1.WorkerKubernetes{Version: new(version)},
					Machine: gardencorev1beta1.Machine{Image: &gardencorev1beta1.ShootMachineImage{
						Name: "gardenlinux", Version: new("1.0.0"),
					}},
				}
			}

			expectResult := func(expected versionTestCase) {
				GinkgoHelper()
				status, reason, message, err := constraint.CheckIfWorkerPoolKubeletVersionIsSupported(ctx, gardenClient)
				Expect(reason).To(Equal("KubeletVersionLifecycleClassification" + expected.reasonSuffix))
				if expected.errorMessage != "" {
					Expect(status).To(Equal(gardencorev1beta1.ConditionUnknown))
					Expect(message).To(ContainSubstring(expected.errorMessage))
					Expect(message).To(ContainSubstring(expected.version))
					if expected.classification != "" {
						Expect(message).To(ContainSubstring(string(expected.classification)))
					}
					if expected.version == missingVersion {
						Expect(err).To(MatchError(fmt.Sprintf("at least one kubelet version of the Shoot's worker pool is not found in the CloudProfile (version %s not found; there might be more, this list is not exhaustive)", expected.version)))
					} else {
						Expect(err).To(MatchError(fmt.Sprintf("at least one workerpool kublet version of the Shoot has an unknown classification (kublet version %s is classified as %s; there might be more, this list is not exhaustive)", expected.version, expected.classification)))
					}
					return
				}

				Expect(err).NotTo(HaveOccurred())
				if expected.classification == gardencorev1beta1.ClassificationSupported {
					Expect(status).To(Equal(gardencorev1beta1.ConditionTrue))
					Expect(message).To(Equal("All of the Shoot's worker pool kubelet versions are classified as supported."))
					return
				}

				Expect(status).To(Equal(gardencorev1beta1.ConditionFalse))
				Expect(message).To(Equal(fmt.Sprintf("At least one kubelet version of the Shoot's worker pool is not classified as supported (found: version %s classified as %s; there might be more, this list is not exhaustive).", expected.version, expected.classification)))
			}

			BeforeEach(func() {
				cloudProfile = &gardencorev1beta1.CloudProfile{
					ObjectMeta: metav1.ObjectMeta{Name: "test-profile"},
					Spec: gardencorev1beta1.CloudProfileSpec{
						Kubernetes: gardencorev1beta1.KubernetesSettings{Versions: []gardencorev1beta1.ExpirableVersion{{Version: controlPlaneVersion}}},
						MachineImages: []gardencorev1beta1.MachineImage{{
							Name: "gardenlinux",
							Versions: []gardencorev1beta1.MachineImageVersion{{
								ExpirableVersion: gardencorev1beta1.ExpirableVersion{Version: "1.0.0"},
							}},
						}},
					},
				}
				for _, testCase := range testCases {
					if testCase.version == missingVersion {
						continue
					}
					stage := gardencorev1beta1.LifecycleStage{Classification: testCase.classification}
					if testCase.classification == gardencorev1beta1.ClassificationUnavailable {
						stage.Classification = gardencorev1beta1.ClassificationSupported
						stage.StartTime = &metav1.Time{Time: time.Now().Add(24 * time.Hour)}
					}
					cloudProfile.Spec.Kubernetes.Versions = append(cloudProfile.Spec.Kubernetes.Versions, gardencorev1beta1.ExpirableVersion{
						Version: testCase.version, Lifecycle: []gardencorev1beta1.LifecycleStage{stage},
					})
				}
				Expect(gardenClient.Create(ctx, cloudProfile)).To(Succeed())

				shootInfo = &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{Namespace: "garden-test"},
					Spec: gardencorev1beta1.ShootSpec{
						CloudProfile: &gardencorev1beta1.CloudProfileReference{Name: cloudProfile.Name, Kind: "CloudProfile"},
						Kubernetes:   gardencorev1beta1.Kubernetes{Version: controlPlaneVersion},
						Provider: gardencorev1beta1.Provider{Workers: []gardencorev1beta1.Worker{
							workerForVersion("worker1", supportedVersion),
						}},
					},
					Status: gardencorev1beta1.ShootStatus{LastOperation: &gardencorev1beta1.LastOperation{
						Type: gardencorev1beta1.LastOperationTypeReconcile, State: gardencorev1beta1.LastOperationStateSucceeded,
					}},
				}
				shoot = &shootpkg.Shoot{ControlPlaneNamespace: controlPlaneNamespace, CloudProfile: cloudProfile.DeepCopy()}
				shoot.SetInfo(shootInfo)
				apiServerRunning = true
				initializeShootClientsError = nil
				constraint = NewConstraint(GinkgoLogr, shoot, gardenClient, seedClient,
					func() (kubernetes.Interface, bool, error) {
						return fakekubernetes.NewClientSetBuilder().WithClient(shootClient).Build(), apiServerRunning, initializeShootClientsError
					}, clock)
			})

			It("should return a 'true' condition when there are no workers", func() {
				shootInfo.Spec.Provider.Workers = nil
				shootInfo.Spec.Kubernetes.Version = missingVersion
				expectResult(testCases[0])
			})

			DescribeTable("should use the control-plane version when no worker version is specified",
				func(workerKubernetes *gardencorev1beta1.WorkerKubernetes, expected versionTestCase) {
					shootInfo.Spec.Kubernetes.Version = expected.version
					shootInfo.Spec.Provider.Workers[0].Kubernetes = workerKubernetes
					expectResult(expected)
				},
				Entry("supported version with nil Kubernetes configuration", nil, testCases[0]),
				Entry("supported version with nil version", &gardencorev1beta1.WorkerKubernetes{}, testCases[0]),
				Entry("deprecated version with nil Kubernetes configuration", nil, testCases[3]),
				Entry("deprecated version with nil version", &gardencorev1beta1.WorkerKubernetes{}, testCases[3]),
				Entry("missing version with nil Kubernetes configuration", nil, testCases[5]),
				Entry("missing version with nil version", &gardencorev1beta1.WorkerKubernetes{}, testCases[5]),
				Entry("unknown classification with nil version", &gardencorev1beta1.WorkerKubernetes{}, testCases[6]),
			)

			DescribeTable("should prefer an explicit worker version over the control-plane version",
				func(version string) {
					shootInfo.Spec.Kubernetes.Version = version
					cloudProfile.Spec.Kubernetes.Versions[0].Lifecycle = []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationExpired}}
					Expect(gardenClient.Update(ctx, cloudProfile)).To(Succeed())
					expectResult(testCases[0])
				},
				Entry("expired control-plane version", controlPlaneVersion),
				Entry("control-plane version missing from the CloudProfile", "1.35.1"),
			)

			It("should include inherited versions when determining the most urgent classification", func() {
				cloudProfile.Spec.Kubernetes.Versions[0].Lifecycle = []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationExpired}}
				Expect(gardenClient.Update(ctx, cloudProfile)).To(Succeed())
				shootInfo.Spec.Provider.Workers = []gardencorev1beta1.Worker{
					workerForVersion("worker1", previewVersion),
					workerForVersion("worker2", supportedVersion),
				}
				shootInfo.Spec.Provider.Workers[1].Kubernetes = nil
				expectResult(versionTestCase{controlPlaneVersion, gardencorev1beta1.ClassificationExpired, "Expired", ""})
			})

			Context("urgency ordering", func() {
				var entries []TableEntry
				for firstIndex, first := range testCases {
					for secondIndex, second := range testCases {
						expected := first
						if first.errorMessage == "" && (second.errorMessage != "" || secondIndex > firstIndex) {
							expected = second
						}
						entries = append(entries, Entry(fmt.Sprintf("%s before %s", first.version, second.version), first, second, expected))
					}
				}

				DescribeTable("should return the first error or the most urgent valid classification",
					func(first, second, expected versionTestCase) {
						shootInfo.Spec.Provider.Workers = []gardencorev1beta1.Worker{
							workerForVersion("worker1", first.version),
							workerForVersion("worker2", second.version),
						}
						expectResult(expected)
					},
					entries,
				)
			})

			It("should return an error when the CloudProfile reference is missing", func() {
				shootInfo.Spec.CloudProfile = nil
				_, _, _, err := constraint.CheckIfWorkerPoolKubeletVersionIsSupported(ctx, gardenClient)
				Expect(err).To(MatchError("could not get CloudProfile of shoot to check for supported kubelet versions: could not determine cloudprofile from shoot"))
			})

			It("should wrap errors when fetching the CloudProfile", func() {
				Expect(gardenClient.Delete(ctx, cloudProfile)).To(Succeed())
				_, _, _, err := constraint.CheckIfWorkerPoolKubeletVersionIsSupported(ctx, gardenClient)
				Expect(err).To(MatchError(ContainSubstring("could not get CloudProfile of shoot to check for supported kubelet versions:")))
				Expect(apierrors.IsNotFound(err)).To(BeTrue())
			})

			It("should use the current CloudProfile rather than the cached operation profile", func() {
				cloudProfile.Spec.Kubernetes.Versions = []gardencorev1beta1.ExpirableVersion{{
					Version: supportedVersion, Classification: new(gardencorev1beta1.ClassificationDeprecated),
				}}
				Expect(gardenClient.Update(ctx, cloudProfile)).To(Succeed())
				expectResult(versionTestCase{supportedVersion, gardencorev1beta1.ClassificationDeprecated, "Deprecated", ""})
			})

			It("should use the effective Kubernetes versions from a NamespacedCloudProfile", func() {
				const version = "1.34.9"
				profile := &gardencorev1beta1.NamespacedCloudProfile{
					ObjectMeta: metav1.ObjectMeta{Name: "namespaced-profile", Namespace: shootInfo.Namespace},
					Status: gardencorev1beta1.NamespacedCloudProfileStatus{CloudProfileSpec: gardencorev1beta1.CloudProfileSpec{
						Kubernetes: gardencorev1beta1.KubernetesSettings{Versions: []gardencorev1beta1.ExpirableVersion{{
							Version: version, Classification: new(gardencorev1beta1.ClassificationDeprecated),
						}}},
					}},
				}
				Expect(gardenClient.Create(ctx, profile)).To(Succeed())
				shootInfo.Spec.CloudProfile = &gardencorev1beta1.CloudProfileReference{Name: profile.Name, Kind: "NamespacedCloudProfile"}
				shootInfo.Spec.Provider.Workers = []gardencorev1beta1.Worker{workerForVersion("worker1", version)}
				expectResult(versionTestCase{version, gardencorev1beta1.ClassificationDeprecated, "Deprecated", ""})
			})

			Context("Shoot status", func() {
				var entries []TableEntry
				for _, mode := range []string{"running", "control plane stopped", "client initialization failed", "hibernating", "hibernated"} {
					for _, testCase := range testCases {
						entries = append(entries, Entry(fmt.Sprintf("%s with version %s", mode, testCase.version), mode, testCase))
					}
				}

				DescribeTable("should omit supported versions and retain lifecycle warnings or errors",
					func(mode string, testCase versionTestCase) {
						shootInfo.Spec.Provider.Workers = []gardencorev1beta1.Worker{workerForVersion("worker1", testCase.version)}
						switch mode {
						case "control plane stopped":
							apiServerRunning = false
						case "client initialization failed":
							initializeShootClientsError = errors.New("shoot client initialization failed")
						case "hibernating":
							shoot.HibernationEnabled = true
						case "hibernated":
							shootInfo.Status.IsHibernated = true
						}

						constraints := constraint.Check(ctx, NewShootConstraints(clock, shootInfo))
						Expect(constraints).NotTo(ContainCondition(OfType(gardencorev1beta1.ShootMachineImagesVersionSupported)))
						if testCase.classification == gardencorev1beta1.ClassificationSupported {
							Expect(constraints).NotTo(ContainCondition(OfType(gardencorev1beta1.ShootWorkerPoolKubeletVersionSupported)))
							return
						}
						if testCase.errorMessage != "" {
							Expect(constraints).To(ContainCondition(
								OfType(gardencorev1beta1.ShootWorkerPoolKubeletVersionSupported),
								WithStatus(gardencorev1beta1.ConditionUnknown),
								WithReason(gardencorev1beta1.ConditionCheckError),
								WithMessageSubstrings(testCase.errorMessage, testCase.version),
							))
							return
						}
						Expect(constraints).To(ContainCondition(
							OfType(gardencorev1beta1.ShootWorkerPoolKubeletVersionSupported),
							WithStatus(gardencorev1beta1.ConditionFalse),
							WithReason("KubeletVersionLifecycleClassification"+testCase.reasonSuffix),
							WithMessage(fmt.Sprintf("At least one kubelet version of the Shoot's worker pool is not classified as supported (found: version %s classified as %s; there might be more, this list is not exhaustive).", testCase.version, testCase.classification)),
						))
					},
					entries,
				)
			})
		})
	})

	Describe("ShootConstraints", func() {
		Describe("#NewShootConstraints", func() {
			It("should initialize all constraints", func() {
				constraints := NewShootConstraints(clock, &gardencorev1beta1.Shoot{})

				Expect(constraints.ConvertToSlice()).To(ConsistOf(
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
				))
			})

			It("should only initialize missing constraints", func() {
				hibernationPossibleConstraint := gardencorev1beta1.Condition{Type: "HibernationPossible"}
				constraints := NewShootConstraints(clock, &gardencorev1beta1.Shoot{
					Status: gardencorev1beta1.ShootStatus{
						Constraints: []gardencorev1beta1.Condition{
							hibernationPossibleConstraint,
							{Type: "Foo"},
						},
					},
				})

				Expect(constraints.ConvertToSlice()).To(ConsistOf(
					hibernationPossibleConstraint,
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
					beConditionWithStatusAndMsg("Unknown", "ConditionInitialized", "The condition has been initialized but its semantic check has not been performed yet."),
				))
			})
		})

		Describe("#ConvertToSlice", func() {
			It("should return the expected conditions", func() {
				constraints := NewShootConstraints(clock, &gardencorev1beta1.Shoot{})

				Expect(constraints.ConvertToSlice()).To(HaveExactElements(
					OfType("HibernationPossible"),
					OfType("MaintenancePreconditionsSatisfied"),
					OfType("CACertificateValiditiesAcceptable"),
					OfType("CRDsWithProblematicConversionWebhooks"),
					OfType("ManualInPlaceWorkersUpdated"),
					OfType("AutomaticCredentialsRotationPossible"),
					OfType("ManagedResourcesHonored"),
					OfType("PreservedFailedMachinesAbsent"),
					OfType("ControlPlaneKubernetesVersionSupported"),
					OfType("MachineImagesVersionSupported"),
					OfType("WorkerPoolKubeletVersionSupported"),
				))
			})
		})

		Describe("#ConstraintTypes", func() {
			It("should return the expected condition types", func() {
				constraints := NewShootConstraints(clock, &gardencorev1beta1.Shoot{})

				Expect(constraints.ConstraintTypes()).To(HaveExactElements(
					gardencorev1beta1.ConditionType("HibernationPossible"),
					gardencorev1beta1.ConditionType("MaintenancePreconditionsSatisfied"),
					gardencorev1beta1.ConditionType("CACertificateValiditiesAcceptable"),
					gardencorev1beta1.ConditionType("CRDsWithProblematicConversionWebhooks"),
					gardencorev1beta1.ConditionType("ManualInPlaceWorkersUpdated"),
					gardencorev1beta1.ConditionType("AutomaticCredentialsRotationPossible"),
					gardencorev1beta1.ConditionType("ManagedResourcesHonored"),
					gardencorev1beta1.ConditionType("PreservedFailedMachinesAbsent"),
					gardencorev1beta1.ConditionType("ControlPlaneKubernetesVersionSupported"),
					gardencorev1beta1.ConditionType("MachineImagesVersionSupported"),
					gardencorev1beta1.ConditionType("WorkerPoolKubeletVersionSupported"),
				))
			})
		})
	})
})
