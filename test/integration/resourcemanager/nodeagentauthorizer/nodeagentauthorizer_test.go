// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package nodeagentauthorizer_test

import (
	"crypto/rand"
	"crypto/x509/pkix"
	"fmt"
	"time"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	certificatesv1 "k8s.io/api/certificates/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	jsonserializer "k8s.io/apimachinery/pkg/runtime/serializer/json"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/client-go/tools/events"
	certutil "k8s.io/client-go/util/cert"
	"sigs.k8s.io/controller-runtime/pkg/client"

	nodeagentconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/nodeagent/v1alpha1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/utils"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("NodeAgentAuthorizer tests", func() {
	const (
		machineSecretName      = "foo-machine-secret"
		otherMachineName       = "bar-machine"
		otherMachineSecretName = "bar-machine-secret"
		valitailSecretName     = "gardener-valitail"
	)

	var (
		testClientNodeAgent client.Client

		machineNamespace *string
		machine          *machinev1alpha1.Machine
		otherMachine     *machinev1alpha1.Machine
		node             *corev1.Node
	)

	runTests := func() {
		Describe("#CertificateSigningRequests", func() {
			var (
				csr *certificatesv1.CertificateSigningRequest
			)

			BeforeEach(func() {
				certificateSubject := &pkix.Name{
					CommonName: "nodeagent-authorizer-test",
				}
				privateKey, err := secretsutils.FakeGenerateKey(rand.Reader, 4096)
				ExpectWithOffset(1, err).ToNot(HaveOccurred())
				csrData, err := certutil.MakeCSR(privateKey, certificateSubject, nil, nil)
				ExpectWithOffset(1, err).ToNot(HaveOccurred())

				csr = &certificatesv1.CertificateSigningRequest{
					ObjectMeta: metav1.ObjectMeta{Name: "foo-request"},
					Spec: certificatesv1.CertificateSigningRequestSpec{
						Usages: []certificatesv1.KeyUsage{
							certificatesv1.UsageDigitalSignature,
							certificatesv1.UsageKeyEncipherment,
							certificatesv1.UsageClientAuth,
						},
						Request:    csrData,
						SignerName: certificatesv1.KubeAPIServerClientSignerName,
					},
				}

				DeferCleanup(func() {
					By("Delete CertificateSigningRequest")
					ExpectWithOffset(1, testClient.Delete(ctx, csr)).To(Or(Succeed(), BeNotFoundError()))
				})
			})

			It("should be able to create a CertificateSigningRequest, get it but not change or delete it", func() {
				ExpectWithOffset(1, testClientNodeAgent.Create(ctx, csr)).To(Succeed())

				ExpectWithOffset(1, testClientNodeAgent.Get(ctx, client.ObjectKeyFromObject(csr), csr)).To(Succeed())

				csrUpdate := csr.DeepCopy()
				csrUpdate.SetLabels(map[string]string{"foo": "bar"})
				ExpectWithOffset(1, testClientNodeAgent.Update(ctx, csrUpdate)).To(BeForbiddenError())

				patch := client.MergeFrom(csr)
				csrPatch := csr.DeepCopy()
				csrPatch.SetLabels(map[string]string{"foo": "bar"})
				ExpectWithOffset(1, testClientNodeAgent.Patch(ctx, csrPatch, patch)).To(BeForbiddenError())

				ExpectWithOffset(1, testClientNodeAgent.Delete(ctx, csr)).To(BeForbiddenError())
			})

			It("should forbid to access a CertificateSigningRequest created by a different user", func() {
				ExpectWithOffset(1, testClient.Create(ctx, csr)).To(Succeed())

				ExpectWithOffset(1, testClientNodeAgent.Get(ctx, client.ObjectKeyFromObject(csr), csr)).To(BeForbiddenError())

				csrUpdate := csr.DeepCopy()
				csrUpdate.SetLabels(map[string]string{"foo": "bar"})
				ExpectWithOffset(1, testClientNodeAgent.Update(ctx, csrUpdate)).To(BeForbiddenError())

				patch := client.MergeFrom(csr)
				csrPatch := csr.DeepCopy()
				csrPatch.SetLabels(map[string]string{"foo": "bar"})
				ExpectWithOffset(1, testClientNodeAgent.Patch(ctx, csrPatch, patch)).To(BeForbiddenError())

				ExpectWithOffset(1, testClientNodeAgent.Delete(ctx, csr)).To(BeForbiddenError())
			})

			It("should forbid to list CertificateSigningRequests", func() {
				ExpectWithOffset(1, testClientNodeAgent.List(ctx, &certificatesv1.CertificateSigningRequestList{})).To(BeForbiddenError())
			})
		})

		Describe("#Events", func() {
			var (
				recorder events.EventRecorder
			)

			BeforeEach(func() {
				recorder = mgrNode.GetEventRecorder("nodeagentauthorizer-test")
				node.Name = fmt.Sprintf("event-node-%s", utils.ComputeSHA256Hex([]byte(uuid.NewUUID()))[:16])
				createNode(node, machine)
			})

			It("should be able to create an event", func() {
				recorder.Eventf(node, nil, "Normal", "test-reason", "test-action", "test-message")

				Eventually(func(g Gomega) {
					eventList := &eventsv1.EventList{}
					g.ExpectWithOffset(1, testClient.List(ctx, eventList, client.MatchingFields{"regarding.name": node.Name})).To(Succeed())
					g.ExpectWithOffset(1, eventList.Items).To(HaveLen(1))
					g.ExpectWithOffset(1, eventList.Items[0].Type).To(Equal("Normal"))
					g.ExpectWithOffset(1, eventList.Items[0].Reason).To(Equal("test-reason"))
					g.ExpectWithOffset(1, eventList.Items[0].Action).To(Equal("test-action"))
					g.ExpectWithOffset(1, eventList.Items[0].Note).To(Equal("test-message"))
					g.ExpectWithOffset(1, eventList.Items[0].Series).To(BeNil())
				}).Should(Succeed())
			})

			It("should be able to create and patch an event", func() {
				event := &eventsv1.Event{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "event-",
						Namespace:    testNamespace.Name,
					},
					Regarding: corev1.ObjectReference{
						Kind:      "Namespace",
						Name:      testNamespace.Name,
						Namespace: testNamespace.Name,
					},
					EventTime:           metav1.MicroTime{Time: time.Now()},
					Reason:              "test-reason",
					Action:              "test-action",
					Note:                "test-message",
					ReportingController: "test-controller",
					ReportingInstance:   "test-instance",
					Type:                "Normal",
				}

				Expect(testClient.Create(ctx, event)).To(Succeed())

				patch := client.MergeFrom(event.DeepCopy())
				event.Series = &eventsv1.EventSeries{
					Count:            2,
					LastObservedTime: metav1.MicroTime{Time: time.Now()},
				}

				Expect(testClient.Patch(ctx, event, patch)).To(Succeed())
			})

			It("should forbid to list events", func() {
				ExpectWithOffset(1, testClientNodeAgent.List(ctx, &corev1.EventList{})).To(BeForbiddenError())
			})

			It("should forbid to update an event", func() {
				ExpectWithOffset(1, testClientNodeAgent.Update(ctx, &corev1.Event{ObjectMeta: metav1.ObjectMeta{Name: "foo-event", Namespace: "default"}})).To(BeForbiddenError())
			})

			It("should forbid to delete an event", func() {
				ExpectWithOffset(1, testClientNodeAgent.Delete(ctx, &corev1.Event{ObjectMeta: metav1.ObjectMeta{Name: "foo-event", Namespace: "default"}})).To(BeForbiddenError())
			})
		})

		Describe("#Leases", func() {
			const (
				otherNodeName           = "bar-node"
				nodeAgentLeaseName      = "gardener-node-agent-" + nodeName
				otherNodeAgentLeaseName = "gardener-node-agent-" + otherNodeName
			)

			var otherNode *corev1.Node

			BeforeEach(func() {
				otherNode = &corev1.Node{
					ObjectMeta: metav1.ObjectMeta{
						Name: otherNodeName,
					},
				}
				if machineNamespace != nil {
					otherNode.Labels = map[string]string{"node.gardener.cloud/machine-name": otherMachineName}
				}
				DeferCleanup(func() {
					By("Delete other Node")
					ExpectWithOffset(1, testClient.Delete(ctx, otherNode)).To(Or(Succeed(), BeNotFoundError()))
				})
				createNode(otherNode, otherMachine)
			})

			DescribeTable("#get",
				func(name, namespace string, withNode, allow bool) {
					matcher := BeForbiddenError()
					if allow {
						matcher = Succeed()
					}
					if withNode {
						createNode(node, machine)
					}
					lease := &coordinationv1.Lease{
						ObjectMeta: metav1.ObjectMeta{
							Name:      name,
							Namespace: namespace,
						},
					}
					ExpectWithOffset(1, testClient.Create(ctx, lease)).To(Succeed())
					DeferCleanup(func() {
						ExpectWithOffset(1, testClient.Delete(ctx, lease)).To(Or(Succeed(), BeNotFoundError()))
					})
					ExpectWithOffset(1, testClientNodeAgent.Get(ctx, client.ObjectKeyFromObject(lease), &coordinationv1.Lease{})).To(matcher)
				},
				Entry("allow own gardener-node-agent", nodeAgentLeaseName, "kube-system", true, true),
				Entry("forbid if no own node", nodeAgentLeaseName, "kube-system", false, false),
				Entry("forbid other gardener-node-agent", otherNodeAgentLeaseName, "kube-system", true, false),
				Entry("forbid other gardener-node-agent if no own node", otherNodeAgentLeaseName, "kube-system", false, false),
				Entry("forbid in default namespace", "foo-bar", "default", true, false),
				Entry("forbid in default namespace without node", "foo-bar", "default", false, false),
			)

			DescribeTable("#update",
				func(name, namespace string, withNode, allow bool) {
					matcher := BeForbiddenError()
					if allow {
						matcher = Succeed()
					}
					if withNode {
						createNode(node, machine)
					}
					lease := &coordinationv1.Lease{
						ObjectMeta: metav1.ObjectMeta{
							Name:      name,
							Namespace: namespace,
						},
					}
					ExpectWithOffset(1, testClient.Create(ctx, lease)).To(Succeed())
					DeferCleanup(func() {
						ExpectWithOffset(1, testClient.Delete(ctx, lease)).To(Or(Succeed(), BeNotFoundError()))
					})
					lease.SetLabels(map[string]string{"foo": "bar"})
					ExpectWithOffset(1, testClientNodeAgent.Update(ctx, lease.DeepCopy())).To(matcher)
				},
				Entry("allow own gardener-node-agent", nodeAgentLeaseName, "kube-system", true, true),
				Entry("forbid if no own node", nodeAgentLeaseName, "kube-system", false, false),
				Entry("forbid other gardener-node-agent", otherNodeAgentLeaseName, "kube-system", true, false),
				Entry("forbid other gardener-node-agent if no own node", otherNodeAgentLeaseName, "kube-system", false, false),
				Entry("forbid in default namespace", "foo-bar", "default", true, false),
				Entry("forbid in default namespace without node", "foo-bar", "default", false, false),
			)

			DescribeTable("#patch",
				func(name, namespace string, withNode bool) {
					if withNode {
						createNode(node, machine)
					}
					lease := &coordinationv1.Lease{
						ObjectMeta: metav1.ObjectMeta{
							Name:      name,
							Namespace: namespace,
						},
					}
					ExpectWithOffset(1, testClient.Create(ctx, lease)).To(Succeed())
					DeferCleanup(func() {
						ExpectWithOffset(1, testClient.Delete(ctx, lease)).To(Or(Succeed(), BeNotFoundError()))
					})
					patch := client.MergeFrom(lease)
					lease.SetLabels(map[string]string{"foo": "bar"})
					ExpectWithOffset(1, testClientNodeAgent.Patch(ctx, lease.DeepCopy(), patch)).To(BeForbiddenError())
				},
				Entry("forbid if no own node", nodeAgentLeaseName, "kube-system", false),
				Entry("forbid other gardener-node-agent", otherNodeAgentLeaseName, "kube-system", true),
				Entry("forbid other gardener-node-agent if no own node", otherNodeAgentLeaseName, "kube-system", false),
				Entry("forbid in default namespace", "foo-bar", "default", true),
				Entry("forbid in default namespace without node", "foo-bar", "default", false),
			)

			It("should allow patching own gardener-node-agent lease", func() {
				createNode(node, machine)
				lease := &coordinationv1.Lease{
					ObjectMeta: metav1.ObjectMeta{
						Name:      nodeAgentLeaseName,
						Namespace: "kube-system",
					},
				}
				Expect(testClient.Create(ctx, lease)).To(Succeed())
				DeferCleanup(func() {
					Expect(testClient.Delete(ctx, lease)).To(Or(Succeed(), BeNotFoundError()))
				})
				patch := client.MergeFrom(lease)
				lease.SetLabels(map[string]string{"foo": "bar"})
				Expect(testClientNodeAgent.Patch(ctx, lease.DeepCopy(), patch)).To(Succeed())
			})

			DescribeTable("#delete",
				func(name, namespace string, withNode bool) {
					if withNode {
						createNode(node, machine)
					}
					lease := &coordinationv1.Lease{
						ObjectMeta: metav1.ObjectMeta{
							Name:      name,
							Namespace: namespace,
						},
					}
					ExpectWithOffset(1, testClient.Create(ctx, lease)).To(Succeed())
					DeferCleanup(func() {
						ExpectWithOffset(1, testClient.Delete(ctx, lease)).To(Or(Succeed(), BeNotFoundError()))
					})
					ExpectWithOffset(1, testClientNodeAgent.Delete(ctx, lease.DeepCopy())).To(BeForbiddenError())
				},
				Entry("forbid own gardener-node-agent", nodeAgentLeaseName, "kube-system", true),
				Entry("forbid if no own node", nodeAgentLeaseName, "kube-system", false),
				Entry("forbid other gardener-node-agent", otherNodeAgentLeaseName, "kube-system", true),
				Entry("forbid other gardener-node-agent if no own node", otherNodeAgentLeaseName, "kube-system", false),
				Entry("forbid in default namespace", "foo-bar", "default", true),
				Entry("forbid in default namespace without node", "foo-bar", "default", false),
			)

			DescribeTable("#list",
				func(name, namespace string, withNode, allow bool) {
					matcher := BeForbiddenError()
					if allow {
						matcher = Succeed()
					}
					if withNode {
						createNode(node, machine)
					}
					var listOptions []client.ListOption
					if name != "" {
						listOptions = append(listOptions, client.MatchingFields{"metadata.name": name})
					}
					if namespace != "" {
						listOptions = append(listOptions, client.InNamespace(namespace))
					}
					ExpectWithOffset(1, testClientNodeAgent.List(ctx, &coordinationv1.LeaseList{}, listOptions...)).To(matcher)
				},
				Entry("allow own gardener-node-agent", nodeAgentLeaseName, "kube-system", true, true),
				Entry("forbid if no own node", nodeAgentLeaseName, "kube-system", false, false),
				Entry("forbid other gardener-node-agent", otherNodeAgentLeaseName, "kube-system", true, false),
				Entry("forbid other gardener-node-agent if no own node", otherNodeAgentLeaseName, "kube-system", false, false),
				Entry("forbid in default namespace", "foo-bar", "default", true, false),
				Entry("forbid in default namespace without node", "foo-bar", "default", false, false),
				Entry("forbid whole kube-system namespace", "", "kube-system", true, false),
				Entry("forbid whole kube-system namespace if no own node", "", "kube-system", false, false),
				Entry("forbid cluster wide", "", "", true, false),
				Entry("forbid cluster wide if no own node", "", "", false, false),
			)

			DescribeTable("#create",
				func(name, namespace string, withNode, allow bool) {
					matcher := BeForbiddenError()
					if allow {
						matcher = Succeed()
					}
					if withNode {
						createNode(node, machine)
					}
					lease := &coordinationv1.Lease{
						ObjectMeta: metav1.ObjectMeta{
							Name:      name,
							Namespace: namespace,
						},
					}
					ExpectWithOffset(1, testClientNodeAgent.Create(ctx, lease)).To(matcher)
					DeferCleanup(func() {
						ExpectWithOffset(1, testClient.Delete(ctx, lease)).To(Or(Succeed(), BeNotFoundError()))
					})
				},
				Entry("allow own gardener-node-agent", nodeAgentLeaseName, "kube-system", true, true),
				Entry("forbid if no own node", nodeAgentLeaseName, "kube-system", false, false),
				Entry("allow other gardener-node-agent - we cannot avoid this", otherNodeAgentLeaseName, "kube-system", true, true),
				Entry("forbid other gardener-node-agent if no own node", otherNodeAgentLeaseName, "kube-system", false, false),
				Entry("forbid in default namespace", "foo-bar", "default", true, false),
				Entry("forbid in default namespace without node", "foo-bar", "default", false, false),
			)
		})

		Describe("#Nodes", func() {
			const otherNodeName = "bar-node"

			var otherNode *corev1.Node

			BeforeEach(func() {
				otherNode = &corev1.Node{
					ObjectMeta: metav1.ObjectMeta{
						Name:   otherNodeName,
						Labels: map[string]string{},
					},
				}
				if machineNamespace != nil {
					otherNode.Labels = map[string]string{"node.gardener.cloud/machine-name": otherMachineName}
				}
				DeferCleanup(func() {
					By("Delete other Node")
					ExpectWithOffset(1, testClient.Delete(ctx, otherNode)).To(Or(Succeed(), BeNotFoundError()))
				})
				createNode(otherNode, otherMachine)
			})

			DescribeTable("#get",
				func(name string, withNode, allow bool) {
					matcher := BeForbiddenError()
					if allow {
						matcher = Succeed()
					}
					if withNode {
						createNode(node, machine)
					}
					ExpectWithOffset(1, testClientNodeAgent.Get(ctx, client.ObjectKey{Name: name}, &corev1.Node{})).To(matcher)
				},
				Entry("allow own node", nodeName, true, true),
				Entry("forbid if no own node", nodeName, false, false),
				Entry("forbid other node", otherNodeName, true, false),
				Entry("forbid other node if no own node", otherNodeName, false, false),
			)

			DescribeTable("#update",
				func(name string, allow bool) {
					matcher := BeForbiddenError()
					if allow {
						matcher = Succeed()
					}

					createNode(node, machine)

					testNode := &corev1.Node{}
					ExpectWithOffset(1, testClient.Get(ctx, client.ObjectKey{Name: name}, testNode)).To(Succeed())
					if testNode.Labels == nil {
						testNode.Labels = map[string]string{}
					}
					testNode.Labels["foo"] = "bar"
					ExpectWithOffset(1, testClientNodeAgent.Update(ctx, testNode)).To(matcher)
				},
				Entry("allow own node", nodeName, true),
				Entry("forbid other node", otherNodeName, false),
			)

			DescribeTable("#patch",
				func(name string, allow bool) {
					matcher := BeForbiddenError()
					if allow {
						matcher = Succeed()
					}

					createNode(node, machine)

					testNode := &corev1.Node{}
					ExpectWithOffset(1, testClient.Get(ctx, client.ObjectKey{Name: name}, testNode)).To(Succeed())
					patch := client.MergeFrom(testNode)
					if testNode.Labels == nil {
						testNode.Labels = map[string]string{}
					}
					testNode.Labels["foo"] = "bar"
					ExpectWithOffset(1, testClientNodeAgent.Patch(ctx, testNode, patch)).To(matcher)
				},
				Entry("allow own node", nodeName, true),
				Entry("forbid other node", otherNodeName, false),
			)

			DescribeTable("#delete",
				func(name string) {
					createNode(node, machine)

					testNode := &corev1.Node{}
					ExpectWithOffset(1, testClient.Get(ctx, client.ObjectKey{Name: name}, testNode)).To(Succeed())
					ExpectWithOffset(1, testClientNodeAgent.Delete(ctx, testNode)).To(BeForbiddenError())
				},
				Entry("forbid own node", nodeName),
				Entry("forbid other node", otherNodeName),
			)

			It("should allow listing nodes unconditionally", func() {
				ExpectWithOffset(1, testClientNodeAgent.List(ctx, &corev1.NodeList{})).To(Succeed())
			})
		})

		Describe("#Secrets", func() {
			BeforeEach(func() {
				createNode(node, machine)

				machineSecret := oscSecretWithTokenSyncConfig(machineSecretName, valitailSecretName)
				ExpectWithOffset(1, testClient.Create(ctx, machineSecret)).To(Succeed())
				DeferCleanup(func() {
					By("Delete machine Secret")
					ExpectWithOffset(1, testClient.Delete(ctx, machineSecret)).To(Or(Succeed(), BeNotFoundError()))
				})

				otherMachineSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      otherMachineSecretName,
						Namespace: "kube-system",
						Labels:    map[string]string{"worker.gardener.cloud/pool": "foo"},
					},
				}
				ExpectWithOffset(1, testClient.Create(ctx, otherMachineSecret)).To(Succeed())
				DeferCleanup(func() {
					By("Delete other machine Secret")
					ExpectWithOffset(1, testClient.Delete(ctx, otherMachineSecret)).To(Or(Succeed(), BeNotFoundError()))
				})

				valitailSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      valitailSecretName,
						Namespace: "kube-system",
					},
				}
				ExpectWithOffset(1, testClient.Create(ctx, valitailSecret)).To(Succeed())
				DeferCleanup(func() {
					By("Delete valitail Secret")
					ExpectWithOffset(1, testClient.Delete(ctx, valitailSecret)).To(Or(Succeed(), BeNotFoundError()))
				})

				fooSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "foo",
						Namespace: "default",
					},
				}
				ExpectWithOffset(1, testClient.Create(ctx, fooSecret)).To(Succeed())
				DeferCleanup(func() {
					By("Delete foo Secret")
					ExpectWithOffset(1, testClient.Delete(ctx, fooSecret)).To(Or(Succeed(), BeNotFoundError()))
				})

				barSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "bar",
						Namespace: "kube-system",
					},
				}
				ExpectWithOffset(1, testClient.Create(ctx, barSecret)).To(Succeed())
				DeferCleanup(func() {
					By("Delete bar Secret")
					ExpectWithOffset(1, testClient.Delete(ctx, barSecret)).To(Or(Succeed(), BeNotFoundError()))
				})
			})

			DescribeTable("#get",
				func(name, namespace string, allow bool) {
					matcher := BeForbiddenError()
					if allow {
						matcher = Succeed()
					}
					ExpectWithOffset(1, testClientNodeAgent.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &corev1.Secret{})).To(matcher)
				},
				Entry("allow valitail secret", valitailSecretName, "kube-system", true),
				Entry("allow machine secret", machineSecretName, "kube-system", true),
				Entry("forbid foo secret", "foo", "default", false),
				Entry("forbid bar secret", "bar", "kube-system", false),
				Entry("forbid other machine secret", otherMachineSecretName, "kube-system", false),
			)

			DescribeTable("#update",
				func(name, namespace string) {
					secret := &corev1.Secret{}
					ExpectWithOffset(1, testClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, secret)).To(Succeed())
					secret.SetLabels(map[string]string{"foo": "bar"})
					ExpectWithOffset(1, testClientNodeAgent.Update(ctx, secret)).To(BeForbiddenError())
				},
				Entry("forbid valitail secret", valitailSecretName, "kube-system"),
				Entry("forbid machine secret", machineSecretName, "kube-system"),
				Entry("forbid foo secret", "foo", "default"),
				Entry("forbid bar secret", "bar", "kube-system"),
				Entry("forbid other machine secret", otherMachineSecretName, "kube-system"),
			)

			DescribeTable("#patch",
				func(name, namespace string) {
					secret := &corev1.Secret{}
					ExpectWithOffset(1, testClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, secret)).To(Succeed())
					patch := client.MergeFrom(secret.DeepCopy())
					secret.SetLabels(map[string]string{"foo": "bar"})
					ExpectWithOffset(1, testClientNodeAgent.Patch(ctx, secret, patch)).To(BeForbiddenError())
				},
				Entry("forbid valitail secret", valitailSecretName, "kube-system"),
				Entry("forbid machine secret", machineSecretName, "kube-system"),
				Entry("forbid foo secret", "foo", "default"),
				Entry("forbid bar secret", "bar", "kube-system"),
				Entry("forbid other machine secret", otherMachineSecretName, "kube-system"),
			)

			DescribeTable("#delete",
				func(name, namespace string) {
					secret := &corev1.Secret{}
					ExpectWithOffset(1, testClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, secret)).To(Succeed())
					ExpectWithOffset(1, testClientNodeAgent.Delete(ctx, secret)).To(BeForbiddenError())
				},
				Entry("forbid valitail secret", valitailSecretName, "kube-system"),
				Entry("forbid machine secret", machineSecretName, "kube-system"),
				Entry("forbid foo secret", "foo", "default"),
				Entry("forbid bar secret", "bar", "kube-system"),
				Entry("forbid other machine secret", otherMachineSecretName, "kube-system"),
			)

			DescribeTable("#list",
				func(name, namespace string, allow bool) {
					matcher := BeForbiddenError()
					if allow {
						matcher = Succeed()
					}
					var listOptions []client.ListOption
					if name != "" {
						listOptions = append(listOptions, client.MatchingFields{"metadata.name": name})
					}
					if namespace != "" {
						listOptions = append(listOptions, client.InNamespace(namespace))
					}
					ExpectWithOffset(1, testClientNodeAgent.List(ctx, &corev1.SecretList{}, listOptions...)).To(matcher)
				},
				Entry("allow valitail secret", valitailSecretName, "kube-system", true),
				Entry("allow machine secret", machineSecretName, "kube-system", true),
				Entry("forbid default namespace", "", "default", false),
				Entry("forbid kube-system namespace", "", "kube-system", false),
				Entry("forbid cluster wide", "", "", false),
			)

			It("should not be able to escalate privileges to a non operating system config secret by updating the node", func() {
				node.Labels[v1beta1constants.LabelWorkerPoolGardenerNodeAgentSecretName] = "bar"
				ExpectWithOffset(1, testClient.Update(ctx, node)).To(Succeed())

				ExpectWithOffset(1, testClientNodeAgent.Get(ctx, client.ObjectKey{Namespace: "kube-system", Name: "bar"}, &corev1.Secret{})).To(BeForbiddenError())
			})
		})
	}

	When("machine namespace is set", func() {
		BeforeEach(func() {
			testClientNodeAgent = testClientNodeAgentMachine
			machineNamespace = &testNamespace.Name

			machine = &machinev1alpha1.Machine{
				ObjectMeta: metav1.ObjectMeta{
					Name:      machineName,
					Namespace: testNamespace.Name,
				},
				Spec: machinev1alpha1.MachineSpec{
					NodeTemplateSpec: machinev1alpha1.NodeTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{
							Labels: map[string]string{v1beta1constants.LabelWorkerPoolGardenerNodeAgentSecretName: machineSecretName},
						},
					},
				},
			}
			Expect(testClient.Create(ctx, machine)).To(Succeed())
			DeferCleanup(func() {
				By("Delete Machine")
				Expect(testClient.Delete(ctx, machine)).To(Or(Succeed(), BeNotFoundError()))
			})

			otherMachine = &machinev1alpha1.Machine{
				ObjectMeta: metav1.ObjectMeta{
					Name:      otherMachineName,
					Namespace: testNamespace.Name,
				},
				Spec: machinev1alpha1.MachineSpec{
					NodeTemplateSpec: machinev1alpha1.NodeTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{
							Labels: map[string]string{v1beta1constants.LabelWorkerPoolGardenerNodeAgentSecretName: otherMachineSecretName},
						},
					},
				},
			}
			Expect(testClient.Create(ctx, otherMachine)).To(Succeed())
			DeferCleanup(func() {
				By("Delete other Machine")
				Expect(testClient.Delete(ctx, otherMachine)).To(Or(Succeed(), BeNotFoundError()))
			})

			node = &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name:   nodeName,
					Labels: map[string]string{"node.gardener.cloud/machine-name": machine.Name},
				},
			}
			DeferCleanup(func() {
				By("Delete Node")
				Expect(testClient.Delete(ctx, node)).To(Or(Succeed(), BeNotFoundError()))
			})
		})

		runTests()
	})

	When("machine namespace is unset", func() {
		BeforeEach(func() {
			testClientNodeAgent = testClientNodeAgentNode
			machineNamespace = nil
			machine = nil
			otherMachine = nil

			node = &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name:   nodeName,
					Labels: map[string]string{v1beta1constants.LabelWorkerPoolGardenerNodeAgentSecretName: machineSecretName},
				},
			}
			DeferCleanup(func() {
				By("Delete Node")
				Expect(testClient.Delete(ctx, node)).To(Or(Succeed(), BeNotFoundError()))
			})
		})

		runTests()
	})
})

func createNode(node *corev1.Node, machine *machinev1alpha1.Machine) {
	ExpectWithOffset(2, testClient.Create(ctx, node)).To(Succeed())
	if machine != nil {
		machine.SetLabels(map[string]string{machinev1alpha1.NodeLabelKey: node.Name})
		ExpectWithOffset(2, testClient.Update(ctx, machine)).To(Succeed())
	}
}

// oscSecretWithTokenSyncConfig returns an operating system config secret whose embedded gardener-node-agent
// configuration declares the given token sync configs. The node-agent authorizer derives the access tokens a
// node-agent may read from these sync configs.
func oscSecretWithTokenSyncConfig(name string, tokenSecretNames ...string) *corev1.Secret {
	nodeAgentScheme := runtime.NewScheme()
	ExpectWithOffset(1, nodeagentconfigv1alpha1.AddToScheme(nodeAgentScheme)).To(Succeed())
	nodeAgentSerializer := jsonserializer.NewSerializerWithOptions(jsonserializer.DefaultMetaFactory, nodeAgentScheme, nodeAgentScheme, jsonserializer.SerializerOptions{Yaml: true})
	nodeAgentCodec := serializer.NewCodecFactory(nodeAgentScheme).CodecForVersions(nodeAgentSerializer, nodeAgentSerializer, schema.GroupVersions([]schema.GroupVersion{nodeagentconfigv1alpha1.SchemeGroupVersion}), schema.GroupVersions([]schema.GroupVersion{nodeagentconfigv1alpha1.SchemeGroupVersion}))

	var syncConfigs []nodeagentconfigv1alpha1.TokenSecretSyncConfig
	for _, tokenSecretName := range tokenSecretNames {
		syncConfigs = append(syncConfigs, nodeagentconfigv1alpha1.TokenSecretSyncConfig{SecretName: tokenSecretName, Path: "/some/path"})
	}

	nodeAgentConfigRaw, err := runtime.Encode(nodeAgentCodec, &nodeagentconfigv1alpha1.NodeAgentConfiguration{
		Controllers: nodeagentconfigv1alpha1.ControllerConfiguration{
			Token: nodeagentconfigv1alpha1.TokenControllerConfig{SyncConfigs: syncConfigs},
		},
	})
	ExpectWithOffset(1, err).NotTo(HaveOccurred())

	oscScheme := runtime.NewScheme()
	ExpectWithOffset(1, extensionsv1alpha1.AddToScheme(oscScheme)).To(Succeed())
	oscSerializer := jsonserializer.NewSerializerWithOptions(jsonserializer.DefaultMetaFactory, oscScheme, oscScheme, jsonserializer.SerializerOptions{Yaml: true})
	oscCodec := serializer.NewCodecFactory(oscScheme).CodecForVersions(oscSerializer, oscSerializer, schema.GroupVersions([]schema.GroupVersion{extensionsv1alpha1.SchemeGroupVersion}), schema.GroupVersions([]schema.GroupVersion{extensionsv1alpha1.SchemeGroupVersion}))

	oscRaw, err := runtime.Encode(oscCodec, &extensionsv1alpha1.OperatingSystemConfig{
		Spec: extensionsv1alpha1.OperatingSystemConfigSpec{
			Files: []extensionsv1alpha1.File{{
				Path:    "/var/lib/gardener-node-agent/config-v0.0.0-master+$Format:%H$.yaml",
				Content: extensionsv1alpha1.FileContent{Inline: &extensionsv1alpha1.FileContentInline{Encoding: "b64", Data: utils.EncodeBase64(nodeAgentConfigRaw)}},
			}},
		},
	})
	ExpectWithOffset(1, err).NotTo(HaveOccurred())

	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "kube-system",
			Labels:    map[string]string{"worker.gardener.cloud/pool": "foo"},
		},
		Data: map[string][]byte{"osc.yaml": oscRaw},
	}
}
