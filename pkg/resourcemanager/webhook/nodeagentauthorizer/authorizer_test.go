// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package nodeagentauthorizer_test

import (
	"context"
	"fmt"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	jsonserializer "k8s.io/apimachinery/pkg/runtime/serializer/json"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apiserver/pkg/authentication/user"
	auth "k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	logzap "sigs.k8s.io/controller-runtime/pkg/log/zap"

	nodeagentconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/nodeagent/v1alpha1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/logger"
	. "github.com/gardener/gardener/pkg/resourcemanager/webhook/nodeagentauthorizer"
	"github.com/gardener/gardener/pkg/utils"
)

var _ = Describe("Authorizer", func() {
	var (
		ctx context.Context

		authorizer       auth.Authorizer
		log              logr.Logger
		sourceClient     client.Client
		targetClient     client.Client
		machineNamespace string

		machineName          string
		machineSecretName    string
		machine              *machinev1alpha1.Machine
		nodeName             string
		node                 *corev1.Node
		newMachineName       string
		newMachineSecretName string
		newMachine           *machinev1alpha1.Machine
		nodeAgentUser        user.Info
		newNodeAgentUser     user.Info
	)

	BeforeEach(func() {
		ctx = context.Background()

		log = logger.MustNewZapLogger(logger.DebugLevel, logger.FormatJSON, logzap.WriteTo(GinkgoWriter))
		// Starting with controller-runtime v0.22.0, the default object tracker does not work with resources which include
		// structs directly as pointer, e.g. *MachineConfiguration in Machine resource. Hence, use the old one instead.
		objectTracker := testing.NewObjectTracker(kubernetes.SeedScheme, scheme.Codecs.UniversalDecoder())
		sourceClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).WithObjectTracker(objectTracker).Build()
		targetClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.ShootScheme).Build()
		machineNamespace = "shoot--foo"
		authorizer = NewAuthorizer(log, sourceClient, targetClient, &machineNamespace, true)

		machineName = "foo-machine"
		machineSecretName = "foo-machine-secret"
		newMachineName = "bar-machine"
		newMachineSecretName = "bar-machine-secret"
		nodeName = "foo-node"
		nodeAgentUser = &user.DefaultInfo{
			Name:   fmt.Sprintf("%s%s", v1beta1constants.NodeAgentUserNamePrefix, machineName),
			Groups: []string{v1beta1constants.NodeAgentsGroup},
		}
		newNodeAgentUser = &user.DefaultInfo{
			Name:   fmt.Sprintf("%s%s", v1beta1constants.NodeAgentUserNamePrefix, newMachineName),
			Groups: []string{v1beta1constants.NodeAgentsGroup},
		}

		machine = &machinev1alpha1.Machine{
			ObjectMeta: metav1.ObjectMeta{
				Name:      machineName,
				Namespace: machineNamespace,
				Labels:    map[string]string{machinev1alpha1.NodeLabelKey: nodeName},
			},
			Spec: machinev1alpha1.MachineSpec{
				NodeTemplateSpec: machinev1alpha1.NodeTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{v1beta1constants.LabelWorkerPoolGardenerNodeAgentSecretName: machineSecretName},
					},
				},
			},
		}
		Expect(sourceClient.Create(ctx, machine)).To(Succeed())

		newMachine = &machinev1alpha1.Machine{
			ObjectMeta: metav1.ObjectMeta{
				Name:      newMachineName,
				Namespace: machineNamespace,
			},
			Spec: machinev1alpha1.MachineSpec{
				NodeTemplateSpec: machinev1alpha1.NodeTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{v1beta1constants.LabelWorkerPoolGardenerNodeAgentSecretName: newMachineSecretName},
					},
				},
			},
		}
		Expect(sourceClient.Create(ctx, newMachine)).To(Succeed())

		node = &corev1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name:   nodeName,
				Labels: map[string]string{"node.gardener.cloud/machine-name": machineName},
			},
		}
		Expect(targetClient.Create(ctx, node)).To(Succeed())

		DeferCleanup(func() {
			Expect(client.IgnoreNotFound(sourceClient.Delete(ctx, machine))).To(Succeed())
			Expect(client.IgnoreNotFound(sourceClient.Delete(ctx, newMachine))).To(Succeed())
			Expect(client.IgnoreNotFound(targetClient.Delete(ctx, node))).To(Succeed())
		})
	})

	Describe("#Authorize", func() {
		Context("users", func() {
			It("should have no opinion for a non gardener-node-agent user", func() {
				attrs := auth.AttributesRecord{
					User: &user.DefaultInfo{
						Name: "foo",
					},
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionNoOpinion))
				Expect(reason).To(BeEmpty())
			})

			It("should have no opinion for if the user is not member of the gardener-node-agent group", func() {
				attrs := auth.AttributesRecord{
					User: &user.DefaultInfo{
						Name: fmt.Sprintf("%s%s", v1beta1constants.NodeAgentUserNamePrefix, machineName),
					},
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionNoOpinion))
				Expect(reason).To(BeEmpty())
			})

			It("should deny for a gardener-node-agent with an empty machine name", func() {
				attrs := auth.AttributesRecord{
					User: &user.DefaultInfo{
						Name:   v1beta1constants.NodeAgentUserNamePrefix,
						Groups: []string{v1beta1constants.NodeAgentsGroup},
					},
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(BeEmpty())
			})
		})

		Context("#CertificateSigningRequests", func() {
			It("should allow to create a certificate signing request", func() {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "",
					APIGroup:        "certificates.k8s.io",
					Resource:        "certificatesigningrequests",
					ResourceRequest: true,
					Verb:            "create",
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			})

			It("should allow to get a certificate signing request created by the same user", func() {
				csr := &certificatesv1.CertificateSigningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "foo-csr",
					},
					Spec: certificatesv1.CertificateSigningRequestSpec{
						Username: nodeAgentUser.GetName(),
					},
				}
				Expect(targetClient.Create(ctx, csr)).To(Succeed())

				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "foo-csr",
					APIGroup:        "certificates.k8s.io",
					Resource:        "certificatesigningrequests",
					ResourceRequest: true,
					Verb:            "get",
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			})

			It("should deny to get a certificate signing request created by a different user", func() {
				csr := &certificatesv1.CertificateSigningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "foo-csr",
					},
					Spec: certificatesv1.CertificateSigningRequestSpec{
						Username: newNodeAgentUser.GetName(),
					},
				}
				Expect(targetClient.Create(ctx, csr)).To(Succeed())

				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "foo-csr",
					APIGroup:        "certificates.k8s.io",
					Resource:        "certificatesigningrequests",
					ResourceRequest: true,
					Verb:            "get",
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(Equal(fmt.Sprintf("gardener-node-agent is only allowed to read or request CSRs for its own user %q", nodeAgentUser.GetName())))
			})

			DescribeTable("should deny because no allowed verb", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "foo-csr",
					APIGroup:        "certificates.k8s.io",
					Resource:        "certificatesigningrequests",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(ContainSubstring("only the following verbs are allowed for this resource type: [get create]"))
			},
				Entry("update", "update"),
				Entry("patch", "patch"),
				Entry("delete", "delete"),
				Entry("deletecollection", "deletecollection"),
				Entry("list", "list"),
				Entry("watch", "watch"),
			)
		})

		Context("#Events", func() {
			DescribeTable("should allow some verbs", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "",
					APIGroup:        "",
					Resource:        "events",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("create", "create"),
				Entry("patch", "patch"),
			)

			DescribeTable("should deny because no allowed verb", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "foo-event",
					APIGroup:        "",
					Resource:        "events",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(ContainSubstring("only the following verbs are allowed for this resource type: [create patch]"))
			},
				Entry("get", "get"),
				Entry("update", "update"),
				Entry("delete", "delete"),
				Entry("deletecollection", "deletecollection"),
				Entry("list", "list"),
				Entry("watch", "watch"),
			)
		})

		Context("#Leases", func() {
			It("should allow creating an arbitrary lease because the name is not part of the SubjectAccessReview", func() {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "kube-controller-manager",
					Namespace:       "kube-system",
					APIGroup:        "coordination.k8s.io",
					Resource:        "leases",
					ResourceRequest: true,
					Verb:            "create",
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			})

			It("should deny creating a lease in a namespace other than kube-system", func() {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            fmt.Sprintf("gardener-node-agent-%s", nodeName),
					Namespace:       "default",
					APIGroup:        "coordination.k8s.io",
					Resource:        "leases",
					ResourceRequest: true,
					Verb:            "create",
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(Equal(fmt.Sprintf("gardener-node-agent can only access leases in the %q namespace", "kube-system")))
			})

			DescribeTable("should deny accessing a lease for a machine without a node label", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            newNodeAgentUser,
					Name:            "",
					Namespace:       "kube-system",
					APIGroup:        "coordination.k8s.io",
					Resource:        "leases",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(Equal(fmt.Sprintf("no node for %q found", newMachineName)))
			},
				Entry("create", "create"),
				Entry("get", "get"),
				Entry("update", "update"),
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should allow accessing the heartbeat lease which belongs to the gardener-node-agent instance", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            fmt.Sprintf("gardener-node-agent-%s", nodeName),
					Namespace:       "kube-system",
					APIGroup:        "coordination.k8s.io",
					Resource:        "leases",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("create", "create"),
				Entry("get", "get"),
				Entry("update", "update"),
				Entry("patch", "patch"),
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should allow reading the serial-reconciliation lease before the Node is labeled", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "gardener-node-agent-pool-1",
					Namespace:       "kube-system",
					APIGroup:        "coordination.k8s.io",
					Resource:        "leases",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("get", "get"),
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			When("serial operating system config reconciliation is enabled", func() {
				BeforeEach(func() {
					metav1.SetMetaDataLabel(&node.ObjectMeta, "worker.gardener.cloud/gardener-node-agent-secret-name", "gardener-node-agent-pool-1")
					Expect(targetClient.Update(ctx, node)).To(Succeed())

					oscSecret := &corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{
							Name:        "gardener-node-agent-pool-1",
							Namespace:   "kube-system",
							Annotations: map[string]string{"reconciliation.osc.node-agent.gardener.cloud/serial": "true"},
						},
					}
					Expect(targetClient.Create(ctx, oscSecret)).To(Succeed())

					DeferCleanup(func() {
						Expect(client.IgnoreNotFound(targetClient.Delete(ctx, oscSecret))).To(Succeed())
					})
				})

				DescribeTable("should allow accessing the serial-reconciliation lease", func(verb string) {
					attrs := &auth.AttributesRecord{
						User:            nodeAgentUser,
						Name:            "gardener-node-agent-pool-1",
						Namespace:       "kube-system",
						APIGroup:        "coordination.k8s.io",
						Resource:        "leases",
						ResourceRequest: true,
						Verb:            verb,
					}
					decision, reason, err := authorizer.Authorize(ctx, attrs)

					Expect(err).NotTo(HaveOccurred())
					Expect(decision).To(Equal(auth.DecisionAllow))
					Expect(reason).To(BeEmpty())
				},
					Entry("get", "get"),
					Entry("update", "update"),
					Entry("patch", "patch"),
					Entry("list", "list"),
					Entry("watch", "watch"),
				)
			})

			When("serial operating system config reconciliation is disabled", func() {
				BeforeEach(func() {
					metav1.SetMetaDataLabel(&node.ObjectMeta, "worker.gardener.cloud/gardener-node-agent-secret-name", "gardener-node-agent-pool-1")
					Expect(targetClient.Update(ctx, node)).To(Succeed())

					oscSecret := &corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "gardener-node-agent-pool-1",
							Namespace: "kube-system",
						},
					}
					Expect(targetClient.Create(ctx, oscSecret)).To(Succeed())

					DeferCleanup(func() {
						Expect(client.IgnoreNotFound(targetClient.Delete(ctx, oscSecret))).To(Succeed())
					})
				})

				DescribeTable("should allow reading the serial-reconciliation lease", func(verb string) {
					attrs := &auth.AttributesRecord{
						User:            nodeAgentUser,
						Name:            "gardener-node-agent-pool-1",
						Namespace:       "kube-system",
						APIGroup:        "coordination.k8s.io",
						Resource:        "leases",
						ResourceRequest: true,
						Verb:            verb,
					}
					decision, reason, err := authorizer.Authorize(ctx, attrs)

					Expect(err).NotTo(HaveOccurred())
					Expect(decision).To(Equal(auth.DecisionAllow))
					Expect(reason).To(BeEmpty())
				},
					Entry("get", "get"),
					Entry("list", "list"),
					Entry("watch", "watch"),
				)

				DescribeTable("should deny holding the serial-reconciliation lease", func(verb string) {
					attrs := &auth.AttributesRecord{
						User:            nodeAgentUser,
						Name:            "gardener-node-agent-pool-1",
						Namespace:       "kube-system",
						APIGroup:        "coordination.k8s.io",
						Resource:        "leases",
						ResourceRequest: true,
						Verb:            verb,
					}
					decision, reason, err := authorizer.Authorize(ctx, attrs)

					Expect(err).NotTo(HaveOccurred())
					Expect(decision).To(Equal(auth.DecisionDeny))
					Expect(reason).To(Equal(fmt.Sprintf("this gardener-node-agent can only write leases %v in %q namespace", []string{"gardener-node-agent-" + nodeName}, "kube-system")))
				},
					Entry("update", "update"),
					Entry("patch", "patch"),
				)
			})

			DescribeTable("should allow reading a lease which belongs to a different gardener-node-agent instance", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "gardener-node-agent-other-bar-node",
					Namespace:       "kube-system",
					APIGroup:        "coordination.k8s.io",
					Resource:        "leases",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("get", "get"),
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should deny writing a lease which belongs to a different gardener-node-agent instance", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "gardener-node-agent-other-bar-node",
					Namespace:       "kube-system",
					APIGroup:        "coordination.k8s.io",
					Resource:        "leases",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(Equal(fmt.Sprintf("this gardener-node-agent can only write leases %v in %q namespace", []string{"gardener-node-agent-" + nodeName}, "kube-system")))
			},
				Entry("update", "update"),
				Entry("patch", "patch"),
			)

			DescribeTable("should deny accessing a lease in a different namespace", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            fmt.Sprintf("gardener-node-agent-%s", nodeName),
					Namespace:       "default",
					APIGroup:        "coordination.k8s.io",
					Resource:        "leases",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(Equal(fmt.Sprintf("gardener-node-agent can only access leases in the %q namespace", "kube-system")))
			},
				Entry("get", "get"),
				Entry("update", "update"),
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should deny because no allowed verb", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "gardener-node-agent-other-bar-node",
					Namespace:       "kube-system",
					APIGroup:        "coordination.k8s.io",
					Resource:        "leases",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(ContainSubstring("only the following verbs are allowed for this resource type: [get list watch create update patch]"))
			},
				Entry("delete", "delete"),
				Entry("deletecollection", "deletecollection"),
			)
		})

		Context("#Nodes", func() {
			DescribeTable("should allow some verbs unconditionally", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "",
					APIGroup:        "",
					Resource:        "nodes",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should allow accessing the node which belongs to the gardener-node-agent instance", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            nodeName,
					APIGroup:        "",
					Resource:        "nodes",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("get", "get"),
				Entry("patch", "patch"),
				Entry("update", "update"),
			)

			DescribeTable("should deny accessing a node which belongs to a different gardener-node-agent instance", func(verb string) {
				anotherNodeName := "another-bar-node"
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            anotherNodeName,
					APIGroup:        "",
					Resource:        "nodes",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(Equal(fmt.Sprintf("this gardener-node-agent can only access node %q", nodeName)))
			},
				Entry("get", "get"),
				Entry("patch", "patch"),
				Entry("update", "update"),
			)

			DescribeTable("should allow accessing status subresource which the node which belongs to the gardener-node-agent instance", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            nodeName,
					APIGroup:        "",
					Resource:        "nodes",
					Subresource:     "status",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("get", "get"),
				Entry("patch", "patch"),
				Entry("update", "update"),
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should deny accessing a random subresource", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            nodeName,
					APIGroup:        "",
					Resource:        "nodes",
					Subresource:     "foo-subresource",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(Equal("only the following subresources are allowed for this resource type: [status]"))
			},
				Entry("get", "get"),
				Entry("patch", "patch"),
				Entry("update", "update"),
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should deny because no allowed verb", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "",
					APIGroup:        "",
					Resource:        "nodes",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(ContainSubstring("only the following verbs are allowed for this resource type: [get list watch patch update]"))
			},
				Entry("create", "create"),
				Entry("delete", "delete"),
				Entry("deletecollection", "deletecollection"),
			)
		})

		Context("#Secrets", func() {
			When("the operating system config secrets exist", func() {
				BeforeEach(func() {
					// foo-machine belongs to the control plane worker pool: its operating system config declares the control
					// plane component access tokens in the gardener-node-agent configuration, so its node-agent may read them.
					oscSecret := oscSecretWithTokenSyncConfigs(machineSecretName, "control-plane", "gardener-valitail", "shoot-access-kube-controller-manager", "shoot-access-kube-scheduler", "shoot-access-cluster-admin")
					Expect(targetClient.Create(ctx, oscSecret)).To(Succeed())
					DeferCleanup(func() { Expect(targetClient.Delete(ctx, oscSecret)).To(Succeed()) })

					// bar-machine belongs to a regular worker pool: its operating system config does not declare any control
					// plane access tokens.
					newOSCSecret := oscSecretWithTokenSyncConfigs(newMachineSecretName, "worker")
					Expect(targetClient.Create(ctx, newOSCSecret)).To(Succeed())
					DeferCleanup(func() { Expect(targetClient.Delete(ctx, newOSCSecret)).To(Succeed()) })
				})

				DescribeTable("should allow accessing the secrets which belong to the gardener-node-agent instance", func(verb string) {
					attrs := &auth.AttributesRecord{
						User:            nodeAgentUser,
						Name:            "",
						Namespace:       "kube-system",
						APIGroup:        "",
						Resource:        "secrets",
						ResourceRequest: true,
						Verb:            verb,
					}
					secretNames := []string{machineSecretName, "gardener-valitail", "shoot-access-kube-controller-manager", "shoot-access-kube-scheduler", "shoot-access-cluster-admin"}

					for _, secretName := range secretNames {
						attrs.Name = secretName
						decision, reason, err := authorizer.Authorize(ctx, attrs)

						Expect(err).NotTo(HaveOccurred())
						Expect(decision).To(Equal(auth.DecisionAllow))
						Expect(reason).To(BeEmpty())
					}
				},
					Entry("get", "get"),
					Entry("list", "list"),
					Entry("watch", "watch"),
				)

				DescribeTable("should deny accessing access tokens not declared in the operating system config of a regular worker pool", func(verb string) {
					attrs := &auth.AttributesRecord{
						User:            newNodeAgentUser,
						Namespace:       "kube-system",
						APIGroup:        "",
						Resource:        "secrets",
						ResourceRequest: true,
						Verb:            verb,
					}
					secretNames := []string{"gardener-valitail", "gardener-opentelemetry-collector", "shoot-access-kube-controller-manager", "shoot-access-kube-scheduler", "shoot-access-etcd-main", "shoot-access-etcd-events", "shoot-access-cluster-admin"}

					for _, secretName := range secretNames {
						attrs.Name = secretName
						decision, _, err := authorizer.Authorize(ctx, attrs)

						Expect(err).NotTo(HaveOccurred())
						Expect(decision).To(Equal(auth.DecisionDeny), "expected secret %q to be denied", secretName)
					}
				},
					Entry("get", "get"),
					Entry("list", "list"),
					Entry("watch", "watch"),
				)

				DescribeTable("should deny accessing the node agent config secret which belong to a different gardener-node-agent instance", func(verb string) {
					attrs := &auth.AttributesRecord{
						User:            nodeAgentUser,
						Name:            newMachineSecretName,
						Namespace:       "kube-system",
						APIGroup:        "",
						Resource:        "secrets",
						ResourceRequest: true,
						Verb:            verb,
					}

					decision, _, err := authorizer.Authorize(ctx, attrs)

					Expect(err).NotTo(HaveOccurred())
					Expect(decision).To(Equal(auth.DecisionDeny))
				},
					Entry("get", "get"),
					Entry("list", "list"),
					Entry("watch", "watch"),
				)

				DescribeTable("should deny accessing secrets in a different namespace", func(verb string) {
					attrs := &auth.AttributesRecord{
						User:            nodeAgentUser,
						Name:            "",
						Namespace:       "default",
						APIGroup:        "",
						Resource:        "secrets",
						ResourceRequest: true,
						Verb:            verb,
					}
					secretNames := []string{machineSecretName, "gardener-valitail", "shoot-access-kube-controller-manager", "shoot-access-kube-scheduler", "shoot-access-cluster-admin"}

					for _, secretName := range secretNames {
						attrs.Name = secretName
						decision, _, err := authorizer.Authorize(ctx, attrs)

						Expect(err).NotTo(HaveOccurred())
						Expect(decision).To(Equal(auth.DecisionDeny))
					}
				},
					Entry("get", "get"),
					Entry("list", "list"),
					Entry("watch", "watch"),
				)
			})

			DescribeTable("should deny because no allowed verb", func(verb string) {
				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            newMachineSecretName,
					Namespace:       "kube-system",
					APIGroup:        "",
					Resource:        "secrets",
					ResourceRequest: true,
					Verb:            verb,
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(ContainSubstring("only the following verbs are allowed for this resource type: [get list watch]"))
			},
				Entry("create", "create"),
				Entry("patch", "patch"),
				Entry("update", "update"),
				Entry("delete", "delete"),
				Entry("deletecollection", "deletecollection"),
			)

			It("should allow accessing secrets referenced via secretRef in the OSC", func() {
				oscScheme := runtime.NewScheme()
				Expect(extensionsv1alpha1.AddToScheme(oscScheme)).To(Succeed())
				ser := jsonserializer.NewSerializerWithOptions(jsonserializer.DefaultMetaFactory, oscScheme, oscScheme, jsonserializer.SerializerOptions{Yaml: true})
				versions := schema.GroupVersions([]schema.GroupVersion{extensionsv1alpha1.SchemeGroupVersion})
				codec := serializer.NewCodecFactory(oscScheme).CodecForVersions(ser, ser, versions, versions)

				osc := &extensionsv1alpha1.OperatingSystemConfig{
					Spec: extensionsv1alpha1.OperatingSystemConfigSpec{
						Files: []extensionsv1alpha1.File{{
							Path:    "/some/file",
							Content: extensionsv1alpha1.FileContent{SecretRef: &extensionsv1alpha1.FileContentSecretRef{Name: "my-referenced-secret", DataKey: "data"}},
						}},
					},
				}
				oscRaw, err := runtime.Encode(codec, osc)
				Expect(err).NotTo(HaveOccurred())

				oscSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      machineSecretName,
						Namespace: metav1.NamespaceSystem,
					},
					Data: map[string][]byte{"osc.yaml": oscRaw},
				}
				Expect(targetClient.Create(ctx, oscSecret)).To(Succeed())
				DeferCleanup(func() { Expect(targetClient.Delete(ctx, oscSecret)).To(Succeed()) })

				attrs := &auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            "my-referenced-secret",
					Namespace:       "kube-system",
					APIGroup:        "",
					Resource:        "secrets",
					ResourceRequest: true,
					Verb:            "get",
				}

				decision, reason, err := authorizer.Authorize(ctx, attrs)
				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			})

			It("should deny accessing host-specific secretRef files for a different hostname", func() {
				patch := client.MergeFrom(node.DeepCopy())
				metav1.SetMetaDataLabel(&node.ObjectMeta, corev1.LabelHostname, "my-hostname")
				Expect(targetClient.Patch(ctx, node, patch)).To(Succeed())
				DeferCleanup(func() {
					patch := client.MergeFrom(node.DeepCopy())
					delete(node.Labels, corev1.LabelHostname)
					Expect(targetClient.Patch(ctx, node, patch)).To(Succeed())
				})

				oscScheme := runtime.NewScheme()
				Expect(extensionsv1alpha1.AddToScheme(oscScheme)).To(Succeed())
				ser := jsonserializer.NewSerializerWithOptions(jsonserializer.DefaultMetaFactory, oscScheme, oscScheme, jsonserializer.SerializerOptions{Yaml: true})
				versions := schema.GroupVersions([]schema.GroupVersion{extensionsv1alpha1.SchemeGroupVersion})
				codec := serializer.NewCodecFactory(oscScheme).CodecForVersions(ser, ser, versions, versions)

				osc := &extensionsv1alpha1.OperatingSystemConfig{
					Spec: extensionsv1alpha1.OperatingSystemConfigSpec{
						Files: []extensionsv1alpha1.File{
							{
								Path:     "/host-specific/file",
								HostName: new("other-hostname"),
								Content:  extensionsv1alpha1.FileContent{SecretRef: &extensionsv1alpha1.FileContentSecretRef{Name: "other-host-secret", DataKey: "data"}},
							},
							{
								Path:     "/host-specific/file",
								HostName: new("my-hostname"),
								Content:  extensionsv1alpha1.FileContent{SecretRef: &extensionsv1alpha1.FileContentSecretRef{Name: "my-host-secret", DataKey: "data"}},
							},
						},
					},
				}
				oscRaw, err := runtime.Encode(codec, osc)
				Expect(err).NotTo(HaveOccurred())

				oscSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      machineSecretName,
						Namespace: metav1.NamespaceSystem,
					},
					Data: map[string][]byte{"osc.yaml": oscRaw},
				}
				Expect(targetClient.Create(ctx, oscSecret)).To(Succeed())
				DeferCleanup(func() { Expect(targetClient.Delete(ctx, oscSecret)).To(Succeed()) })

				By("Allowing the secret for the matching hostname")
				decision, reason, err := authorizer.Authorize(ctx, &auth.AttributesRecord{
					User: nodeAgentUser, Name: "my-host-secret", Namespace: "kube-system",
					APIGroup: "", Resource: "secrets", ResourceRequest: true, Verb: "get",
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())

				By("Denying the secret for a different hostname")
				decision, _, err = authorizer.Authorize(ctx, &auth.AttributesRecord{
					User: nodeAgentUser, Name: "other-host-secret", Namespace: "kube-system",
					APIGroup: "", Resource: "secrets", ResourceRequest: true, Verb: "get",
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
			})

			When("machineNamespace is nil (gardenadm mode)", func() {
				var gardenadmAuthorizer auth.Authorizer

				BeforeEach(func() {
					gardenadmAuthorizer = NewAuthorizer(log, sourceClient, targetClient, nil, false)
				})

				It("should allow accessing secrets referenced via secretRef in the OSC when node exists", func() {
					oscScheme := runtime.NewScheme()
					Expect(extensionsv1alpha1.AddToScheme(oscScheme)).To(Succeed())
					ser := jsonserializer.NewSerializerWithOptions(jsonserializer.DefaultMetaFactory, oscScheme, oscScheme, jsonserializer.SerializerOptions{Yaml: true})
					versions := schema.GroupVersions([]schema.GroupVersion{extensionsv1alpha1.SchemeGroupVersion})
					codec := serializer.NewCodecFactory(oscScheme).CodecForVersions(ser, ser, versions, versions)

					osc := &extensionsv1alpha1.OperatingSystemConfig{
						Spec: extensionsv1alpha1.OperatingSystemConfigSpec{
							Files: []extensionsv1alpha1.File{{
								Path:    "/some/file",
								Content: extensionsv1alpha1.FileContent{SecretRef: &extensionsv1alpha1.FileContentSecretRef{Name: "gardenadm-referenced-secret", DataKey: "data"}},
							}},
						},
					}
					oscRaw, err := runtime.Encode(codec, osc)
					Expect(err).NotTo(HaveOccurred())

					oscSecretName := "gardenadm-osc-secret"
					oscSecret := &corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{
							Name:      oscSecretName,
							Namespace: metav1.NamespaceSystem,
							Labels:    map[string]string{v1beta1constants.LabelWorkerPool: "pool"},
						},
						Data: map[string][]byte{"osc.yaml": oscRaw},
					}
					Expect(targetClient.Create(ctx, oscSecret)).To(Succeed())
					DeferCleanup(func() { Expect(targetClient.Delete(ctx, oscSecret)).To(Succeed()) })

					gardenadmNode := &corev1.Node{
						ObjectMeta: metav1.ObjectMeta{
							Name: "gardenadm-node",
							Labels: map[string]string{
								v1beta1constants.LabelWorkerPoolGardenerNodeAgentSecretName: oscSecretName,
							},
						},
					}
					Expect(targetClient.Create(ctx, gardenadmNode)).To(Succeed())
					DeferCleanup(func() { Expect(targetClient.Delete(ctx, gardenadmNode)).To(Succeed()) })

					gardenadmUser := &user.DefaultInfo{
						Name:   fmt.Sprintf("%s%s", v1beta1constants.NodeAgentUserNamePrefix, "gardenadm-node"),
						Groups: []string{v1beta1constants.NodeAgentsGroup},
					}

					attrs := &auth.AttributesRecord{
						User:            gardenadmUser,
						Name:            "gardenadm-referenced-secret",
						Namespace:       "kube-system",
						APIGroup:        "",
						Resource:        "secrets",
						ResourceRequest: true,
						Verb:            "get",
					}

					decision, reason, err := gardenadmAuthorizer.Authorize(ctx, attrs)
					Expect(err).NotTo(HaveOccurred())
					Expect(decision).To(Equal(auth.DecisionAllow))
					Expect(reason).To(BeEmpty())
				})

				It("should deny accessing host-specific secretRef files for a different hostname", func() {
					oscScheme := runtime.NewScheme()
					Expect(extensionsv1alpha1.AddToScheme(oscScheme)).To(Succeed())
					ser := jsonserializer.NewSerializerWithOptions(jsonserializer.DefaultMetaFactory, oscScheme, oscScheme, jsonserializer.SerializerOptions{Yaml: true})
					versions := schema.GroupVersions([]schema.GroupVersion{extensionsv1alpha1.SchemeGroupVersion})
					codec := serializer.NewCodecFactory(oscScheme).CodecForVersions(ser, ser, versions, versions)

					osc := &extensionsv1alpha1.OperatingSystemConfig{
						Spec: extensionsv1alpha1.OperatingSystemConfigSpec{
							Files: []extensionsv1alpha1.File{
								{
									Path:     "/host-specific/file",
									HostName: new("other-hostname"),
									Content:  extensionsv1alpha1.FileContent{SecretRef: &extensionsv1alpha1.FileContentSecretRef{Name: "other-host-secret", DataKey: "data"}},
								},
								{
									Path:     "/host-specific/file",
									HostName: new("gardenadm-hostname"),
									Content:  extensionsv1alpha1.FileContent{SecretRef: &extensionsv1alpha1.FileContentSecretRef{Name: "my-host-secret", DataKey: "data"}},
								},
							},
						},
					}
					oscRaw, err := runtime.Encode(codec, osc)
					Expect(err).NotTo(HaveOccurred())

					oscSecretName := "gardenadm-hostname-osc-secret"
					oscSecret := &corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{
							Name:      oscSecretName,
							Namespace: metav1.NamespaceSystem,
							Labels:    map[string]string{v1beta1constants.LabelWorkerPool: "pool"},
						},
						Data: map[string][]byte{"osc.yaml": oscRaw},
					}
					Expect(targetClient.Create(ctx, oscSecret)).To(Succeed())
					DeferCleanup(func() { Expect(targetClient.Delete(ctx, oscSecret)).To(Succeed()) })

					gardenadmNode := &corev1.Node{
						ObjectMeta: metav1.ObjectMeta{
							Name: "gardenadm-hostname-node",
							Labels: map[string]string{
								v1beta1constants.LabelWorkerPoolGardenerNodeAgentSecretName: oscSecretName,
								corev1.LabelHostname: "gardenadm-hostname",
							},
						},
					}
					Expect(targetClient.Create(ctx, gardenadmNode)).To(Succeed())
					DeferCleanup(func() { Expect(targetClient.Delete(ctx, gardenadmNode)).To(Succeed()) })

					gardenadmUser := &user.DefaultInfo{
						Name:   fmt.Sprintf("%s%s", v1beta1constants.NodeAgentUserNamePrefix, "gardenadm-hostname-node"),
						Groups: []string{v1beta1constants.NodeAgentsGroup},
					}

					By("Allowing the secret for the matching hostname")
					decision, reason, err := gardenadmAuthorizer.Authorize(ctx, &auth.AttributesRecord{
						User: gardenadmUser, Name: "my-host-secret", Namespace: "kube-system",
						APIGroup: "", Resource: "secrets", ResourceRequest: true, Verb: "get",
					})
					Expect(err).NotTo(HaveOccurred())
					Expect(decision).To(Equal(auth.DecisionAllow))
					Expect(reason).To(BeEmpty())

					By("Denying the secret for a different hostname")
					decision, _, err = gardenadmAuthorizer.Authorize(ctx, &auth.AttributesRecord{
						User: gardenadmUser, Name: "other-host-secret", Namespace: "kube-system",
						APIGroup: "", Resource: "secrets", ResourceRequest: true, Verb: "get",
					})
					Expect(err).NotTo(HaveOccurred())
					Expect(decision).To(Equal(auth.DecisionDeny))
				})

				It("should allow accessing secrets referenced via secretRef in the OSC during bootstrap", func() {
					oscScheme := runtime.NewScheme()
					Expect(extensionsv1alpha1.AddToScheme(oscScheme)).To(Succeed())
					ser := jsonserializer.NewSerializerWithOptions(jsonserializer.DefaultMetaFactory, oscScheme, oscScheme, jsonserializer.SerializerOptions{Yaml: true})
					versions := schema.GroupVersions([]schema.GroupVersion{extensionsv1alpha1.SchemeGroupVersion})
					codec := serializer.NewCodecFactory(oscScheme).CodecForVersions(ser, ser, versions, versions)

					osc := &extensionsv1alpha1.OperatingSystemConfig{
						Spec: extensionsv1alpha1.OperatingSystemConfigSpec{
							Files: []extensionsv1alpha1.File{{
								Path:    "/some/file",
								Content: extensionsv1alpha1.FileContent{SecretRef: &extensionsv1alpha1.FileContentSecretRef{Name: "bootstrap-referenced-secret", DataKey: "data"}},
							}},
						},
					}
					oscRaw, err := runtime.Encode(codec, osc)
					Expect(err).NotTo(HaveOccurred())

					oscSecret := &corev1.Secret{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "bootstrap-osc-secret",
							Namespace: metav1.NamespaceSystem,
							Labels:    map[string]string{v1beta1constants.LabelWorkerPool: "pool"},
						},
						Data: map[string][]byte{"osc.yaml": oscRaw},
					}
					Expect(targetClient.Create(ctx, oscSecret)).To(Succeed())
					DeferCleanup(func() { Expect(targetClient.Delete(ctx, oscSecret)).To(Succeed()) })

					gardenadmUser := &user.DefaultInfo{
						Name:   fmt.Sprintf("%s%s", v1beta1constants.NodeAgentUserNamePrefix, "non-existing-node"),
						Groups: []string{v1beta1constants.NodeAgentsGroup},
					}

					attrs := &auth.AttributesRecord{
						User:            gardenadmUser,
						Name:            "bootstrap-referenced-secret",
						Namespace:       "kube-system",
						APIGroup:        "",
						Resource:        "secrets",
						ResourceRequest: true,
						Verb:            "get",
					}

					decision, reason, err := gardenadmAuthorizer.Authorize(ctx, attrs)
					Expect(err).NotTo(HaveOccurred())
					Expect(decision).To(Equal(auth.DecisionAllow))
					Expect(reason).To(BeEmpty())
				})
			})
		})

		Context("#Pods", func() {
			var (
				nodeName     string
				podName      string
				podNamespace string
				pod          *corev1.Pod
				attrs        auth.AttributesRecord
			)

			BeforeEach(func() {
				nodeName = "foo-node"
				podName = "foo-pod"
				podNamespace = "default"

				pod = &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:      podName,
						Namespace: podNamespace,
					},
					Spec: corev1.PodSpec{
						NodeName: nodeName,
					},
				}
				Expect(targetClient.Create(ctx, pod)).To(Succeed())

				attrs = auth.AttributesRecord{
					User:            nodeAgentUser,
					Name:            podName,
					Namespace:       podNamespace,
					APIGroup:        "",
					Resource:        "pods",
					ResourceRequest: true,
					Verb:            "get",
				}
			})

			DescribeTable("should allow accessing the pods which belong to the same node", func(verb string) {
				attrs.Verb = verb
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("get", "get"),
				Entry("delete", "delete"),
			)

			DescribeTable("should allow accessing the pods because authorizeWithSelectors is false", func(verb string) {
				attrs.Name = ""
				attrs.Verb = verb
				authorizer = NewAuthorizer(log, sourceClient, targetClient, &machineNamespace, false)
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should allow accessing the pods because the request has a field selector for this node", func(verb string) {
				attrs.Name = ""
				attrs.Verb = verb
				attrs.FieldSelectorRequirements = fields.Requirements{
					{
						Field:    "spec.nodeName",
						Operator: selection.Equals,
						Value:    nodeName,
					},
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should allow accessing the pods because the request is a list for a particular pod, and the pod belongs to this node", func(verb string) {
				attrs.Name = podName
				attrs.Namespace = podNamespace
				attrs.Verb = verb
				attrs.FieldSelectorRequirements = fields.Requirements{
					{
						Field:    "metadata.name",
						Operator: selection.In,
						Value:    podName,
					},
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionAllow))
				Expect(reason).To(BeEmpty())
			},
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should allow accessing the pods because the request is a list for a particular pod, and the pod doesn't belong to this node", func(verb string) {
				attrs.Name = podName
				attrs.Namespace = podNamespace
				attrs.Verb = verb

				pod.Spec.NodeName = "different-node"
				Expect(targetClient.Update(ctx, pod)).To(Succeed())

				attrs.FieldSelectorRequirements = fields.Requirements{
					{
						Field:    "metadata.name",
						Operator: selection.In,
						Value:    podName,
					},
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(ContainSubstring(fmt.Sprintf("pod %q does not belong to node %q", client.ObjectKeyFromObject(pod), nodeName)))
			},
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should deny accessing the pods because the request doesn't have a field selector for this node", func(verb string) {
				attrs.Name = ""
				attrs.Verb = verb
				attrs.FieldSelectorRequirements = fields.Requirements{
					{
						Field:    "spec.nodeName",
						Operator: selection.Equals,
						Value:    "different-node",
					},
				}
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(ContainSubstring("can only list/watch pods with spec.nodeName=%s field selector", nodeName))
			},
				Entry("list", "list"),
				Entry("watch", "watch"),
			)

			DescribeTable("should deny because no allowed verb", func(verb string) {
				attrs.Verb = verb
				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(ContainSubstring("only the following verbs are allowed for this resource type: [get list watch delete]"))
			},
				Entry("create", "create"),
				Entry("patch", "patch"),
				Entry("update", "update"),
				Entry("deletecollection", "deletecollection"),
			)

			DescribeTable("should deny access if the machine does not exist", func(verb string) {
				attrs.Verb = verb
				Expect(sourceClient.Delete(ctx, machine)).To(Succeed())

				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).To(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(BeEmpty())
				Expect(err.Error()).To(ContainSubstring(fmt.Sprintf("error getting machine %q", machineName)))
			},
				Entry("get", "get"),
				Entry("list", "list"),
				Entry("watch", "watch"),
				Entry("delete", "delete"),
			)

			DescribeTable("should deny access if the machine does not have a 'node' label", func(verb string) {
				attrs.Verb = verb
				delete(machine.Labels, machinev1alpha1.NodeLabelKey)
				Expect(sourceClient.Update(ctx, machine)).To(Succeed())

				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(ContainSubstring(fmt.Sprintf("no node for %q found", machineName)))
			},
				Entry("get", "get"),
				Entry("list", "list"),
				Entry("watch", "watch"),
				Entry("delete", "delete"),
			)

			DescribeTable("should deny access if the pod does not exist", func(verb string) {
				attrs.Verb = verb
				Expect(targetClient.Delete(ctx, pod)).To(Succeed())

				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).To(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(BeEmpty())
				Expect(err.Error()).To(ContainSubstring(fmt.Sprintf("error getting pod %q", client.ObjectKey{Name: podName, Namespace: podNamespace})))
			},
				Entry("get", "get"),
				Entry("delete", "delete"),
			)

			DescribeTable("should deny access if the pod belongs to a different node", func(verb string) {
				attrs.Verb = verb
				pod.Spec.NodeName = "different-node"
				Expect(targetClient.Update(ctx, pod)).To(Succeed())

				decision, reason, err := authorizer.Authorize(ctx, attrs)

				Expect(err).NotTo(HaveOccurred())
				Expect(decision).To(Equal(auth.DecisionDeny))
				Expect(reason).To(ContainSubstring(fmt.Sprintf("pod %q does not belong to node %q", client.ObjectKeyFromObject(pod), nodeName)))
			},
				Entry("get", "get"),
				Entry("delete", "delete"),
			)
		})
	})
})

func oscSecretWithTokenSyncConfigs(name, workerPool string, tokenSecretNames ...string) *corev1.Secret {
	nodeAgentScheme := runtime.NewScheme()
	Expect(nodeagentconfigv1alpha1.AddToScheme(nodeAgentScheme)).To(Succeed())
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
	Expect(err).NotTo(HaveOccurred())

	oscScheme := runtime.NewScheme()
	Expect(extensionsv1alpha1.AddToScheme(oscScheme)).To(Succeed())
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
	Expect(err).NotTo(HaveOccurred())

	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: metav1.NamespaceSystem,
			Labels:    map[string]string{v1beta1constants.LabelWorkerPool: workerPool},
		},
		Data: map[string][]byte{"osc.yaml": oscRaw},
	}
}
