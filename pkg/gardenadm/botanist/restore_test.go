// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist

import (
	"context"
	"crypto/rand"
	"crypto/x509/pkix"
	"errors"

	druidcorev1alpha1 "github.com/gardener/etcd-druid/api/core/v1alpha1"
	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	clientv3 "go.etcd.io/etcd/client/v3"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	certutil "k8s.io/client-go/util/cert"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/gardener/gardener/pkg/api/indexer"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	botanistpkg "github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	shootpkg "github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	"github.com/gardener/gardener/pkg/utils/kubernetes/bootstraptoken"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

type fakeEtcdKVDeleter struct {
	deleteFn func(context.Context, string, ...clientv3.OpOption) (*clientv3.DeleteResponse, error)
}

func (f *fakeEtcdKVDeleter) Delete(ctx context.Context, key string, opts ...clientv3.OpOption) (*clientv3.DeleteResponse, error) {
	return f.deleteFn(ctx, key, opts...)
}

var _ = Describe("Restore", func() {
	const (
		priorNodeName      = "prior-node"
		oscSecretName      = "gardener-node-agent-control-plane-abc123"
		oscSecretNamespace = "kube-system"
	)

	var (
		b *GardenadmBotanist

		fakeClient client.Client
	)

	BeforeEach(func() {
		fakeClient = fakeclient.NewClientBuilder().
			WithScheme(kubernetes.SeedScheme).
			WithIndex(&corev1.Pod{}, indexer.PodNodeName, indexer.PodNodeNameIndexerFunc).
			Build()

		b = &GardenadmBotanist{
			Botanist: &botanistpkg.Botanist{
				Operation: &operation.Operation{
					Logger: logr.Discard(),
					Shoot:  &shootpkg.Shoot{ControlPlaneNamespace: oscSecretNamespace},
				},
			},
		}
	})

	Describe("#DeletePriorNode", func() {
		It("should error when priorNodeName is empty", func(ctx SpecContext) {
			Expect(b.DeletePriorNode(ctx, fakeClient, "")).To(MatchError(ContainSubstring("must not be empty")))
		})

		It("should not fail if the prior Node does not exist", func(ctx SpecContext) {
			Expect(b.DeletePriorNode(ctx, fakeClient, priorNodeName)).To(Succeed())
		})

		It("should delete the prior Node", func(ctx SpecContext) {
			node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: priorNodeName}}
			other := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "other-node"}}
			Expect(fakeClient.Create(ctx, node)).To(Succeed())
			Expect(fakeClient.Create(ctx, other)).To(Succeed())

			Expect(b.DeletePriorNode(ctx, fakeClient, priorNodeName)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(node), node)).To(BeNotFoundError())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(other), other)).To(Succeed())
		})
	})

	Describe("#ForceDeletePriorNodePods", func() {
		podOnNode := func(name, namespace, nodeName string) *corev1.Pod {
			return &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
				Spec:       corev1.PodSpec{NodeName: nodeName},
			}
		}

		It("should error when priorNodeName is empty", func(ctx SpecContext) {
			Expect(b.ForceDeletePriorNodePods(ctx, fakeClient, "")).To(MatchError(ContainSubstring("must not be empty")))
		})

		It("should not fail if there are no Pods running on the prior Node", func(ctx SpecContext) {
			Expect(b.ForceDeletePriorNodePods(ctx, fakeClient, priorNodeName)).To(Succeed())
		})

		It("should delete all Pods running on the prior Node", func(ctx SpecContext) {
			pod1 := podOnNode("pod-1", "kube-system", priorNodeName)
			pod2 := podOnNode("pod-2", "default", priorNodeName)
			pod3 := podOnNode("pod-3", "some-namespace", priorNodeName)
			pod4 := podOnNode("pod-4", "kube-system", "other-node")
			pod5 := podOnNode("pod-5", "kube-system", "")
			Expect(fakeClient.Create(ctx, pod1)).To(Succeed())
			Expect(fakeClient.Create(ctx, pod2)).To(Succeed())
			Expect(fakeClient.Create(ctx, pod3)).To(Succeed())
			Expect(fakeClient.Create(ctx, pod4)).To(Succeed())
			Expect(fakeClient.Create(ctx, pod5)).To(Succeed())

			Expect(b.ForceDeletePriorNodePods(ctx, fakeClient, priorNodeName)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(pod1), pod1)).To(BeNotFoundError())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(pod2), pod2)).To(BeNotFoundError())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(pod3), pod3)).To(BeNotFoundError())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(pod4), pod4)).To(Succeed())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(pod5), pod5)).To(Succeed())
		})
	})

	Describe("#DeleteStaleOperatingSystemConfigSecret", func() {
		BeforeEach(func() {
			b.operatingSystemConfigSecret = &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: oscSecretName, Namespace: oscSecretNamespace},
			}
		})

		It("should delete the stale OperatingSystemConfig Secret restored from the ETCD snapshot", func(ctx SpecContext) {
			restoredSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: oscSecretName, Namespace: oscSecretNamespace},
				Data:       map[string][]byte{"osc.yaml": []byte("managed-content")},
			}
			Expect(fakeClient.Create(ctx, restoredSecret)).To(Succeed())

			Expect(b.DeleteStaleOperatingSystemConfigSecret(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(restoredSecret), &corev1.Secret{})).To(BeNotFoundError())
		})

		It("should succeed when the Secret is absent (IgnoreNotFound)", func(ctx SpecContext) {
			Expect(b.DeleteStaleOperatingSystemConfigSecret(ctx, fakeClient)).To(Succeed())
		})

		It("should error when the OperatingSystemConfig Secret was not computed yet", func(ctx SpecContext) {
			b.operatingSystemConfigSecret = nil

			Expect(b.DeleteStaleOperatingSystemConfigSecret(ctx, fakeClient)).To(MatchError(ContainSubstring("operating system config secret is nil")))
		})
	})

	Describe("#FinalizeGardenerNodeAgentManagedResource", func() {
		managedResource := func(finalizers ...string) *resourcesv1alpha1.ManagedResource {
			return &resourcesv1alpha1.ManagedResource{
				ObjectMeta: metav1.ObjectMeta{
					Name:       botanistpkg.GardenerNodeAgentManagedResourceName,
					Namespace:  oscSecretNamespace,
					Finalizers: finalizers,
				},
			}
		}

		It("should succeed when the ManagedResource is absent", func(ctx SpecContext) {
			Expect(b.FinalizeGardenerNodeAgentManagedResource(ctx, fakeClient)).To(Succeed())
		})

		It("should delete the ManagedResource without finalizers", func(ctx SpecContext) {
			mr := managedResource()
			Expect(fakeClient.Create(ctx, mr)).To(Succeed())

			Expect(b.FinalizeGardenerNodeAgentManagedResource(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mr), &resourcesv1alpha1.ManagedResource{})).To(BeNotFoundError())
		})

		It("should remove the finalizer so the ManagedResource is deleted even without a running gardener-resource-manager", func(ctx SpecContext) {
			mr := managedResource("resources.gardener.cloud/gardener-resource-manager")
			Expect(fakeClient.Create(ctx, mr)).To(Succeed())

			Expect(b.FinalizeGardenerNodeAgentManagedResource(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(mr), &resourcesv1alpha1.ManagedResource{})).To(BeNotFoundError())
		})
	})

	Describe("#DeleteStaleEtcdMemberLeases", func() {
		var (
			etcdClient client.Client

			etcdMain   *druidcorev1alpha1.Etcd
			etcdEvents *druidcorev1alpha1.Etcd

			mainMemberLease   *coordinationv1.Lease
			eventsMemberLease *coordinationv1.Lease
			deltaSnapLease    *coordinationv1.Lease
			fullSnapLease     *coordinationv1.Lease

			webhookConfig *admissionregistrationv1.ValidatingWebhookConfiguration
		)

		etcd := func(name, memberAddress string, withMembers bool) *druidcorev1alpha1.Etcd {
			e := &druidcorev1alpha1.Etcd{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: oscSecretNamespace},
				Spec: druidcorev1alpha1.EtcdSpec{
					Replicas: 1,
					Etcd:     druidcorev1alpha1.EtcdConfig{ExternallyManagedMembers: &druidcorev1alpha1.ExternallyManagedMembersConfig{Addresses: []string{memberAddress}}},
				},
			}
			if withMembers {
				e.Status.Members = []druidcorev1alpha1.EtcdMemberStatus{{
					Name:   druidcorev1alpha1.GetMemberNameFromAddress(e, memberAddress),
					Role:   new(druidcorev1alpha1.EtcdRoleLeader),
					Status: druidcorev1alpha1.EtcdMemberStatusReady,
					Reason: "member is ready",
				}}
			}
			return e
		}

		lease := func(name string) *coordinationv1.Lease {
			return &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: oscSecretNamespace}}
		}

		BeforeEach(func() {
			// Status().Patch on the Etcd requires the status subresource to be registered on the fake client.
			etcdClient = fakeclient.NewClientBuilder().
				WithScheme(kubernetes.SeedScheme).
				WithStatusSubresource(&druidcorev1alpha1.Etcd{}).
				Build()

			etcdMain = etcd("etcd-main", "172.18.0.9", true)
			etcdEvents = etcd("etcd-events", "172.18.0.9", true)

			// Member leases: etcd-druid derives these from `.spec.etcd.externallyManagedMembers.addresses` (etcd-<name>-<address>).
			mainMemberLease = lease(druidcorev1alpha1.GetMemberLeaseNames(etcdMain)[0])
			eventsMemberLease = lease(druidcorev1alpha1.GetMemberLeaseNames(etcdEvents)[0])
			// Snapshot leases that etcd-backup-restore depends on - must be retained.
			deltaSnapLease = lease("etcd-main-delta-snap")
			fullSnapLease = lease("etcd-main-full-snap")

			webhookConfig = &admissionregistrationv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "etcd-druid"}}
		})

		It("should succeed and delete the webhook config when no Etcd resources exist", func(ctx SpecContext) {
			Expect(etcdClient.Create(ctx, webhookConfig)).To(Succeed())

			Expect(b.DeleteStaleEtcdMemberLeases(ctx, etcdClient)).To(Succeed())

			Expect(etcdClient.Get(ctx, client.ObjectKeyFromObject(webhookConfig), &admissionregistrationv1.ValidatingWebhookConfiguration{})).To(BeNotFoundError())
		})

		It("should succeed when nothing exists", func(ctx SpecContext) {
			Expect(b.DeleteStaleEtcdMemberLeases(ctx, etcdClient)).To(Succeed())
		})

		It("should delete the member Leases, retain the snapshot Leases, and clear the status members", func(ctx SpecContext) {
			Expect(etcdClient.Create(ctx, etcdMain)).To(Succeed())
			Expect(etcdClient.Create(ctx, etcdEvents)).To(Succeed())
			Expect(etcdClient.Status().Update(ctx, etcdMain)).To(Succeed())
			Expect(etcdClient.Status().Update(ctx, etcdEvents)).To(Succeed())
			Expect(etcdClient.Create(ctx, mainMemberLease)).To(Succeed())
			Expect(etcdClient.Create(ctx, eventsMemberLease)).To(Succeed())
			Expect(etcdClient.Create(ctx, deltaSnapLease)).To(Succeed())
			Expect(etcdClient.Create(ctx, fullSnapLease)).To(Succeed())
			Expect(etcdClient.Create(ctx, webhookConfig)).To(Succeed())

			Expect(b.DeleteStaleEtcdMemberLeases(ctx, etcdClient)).To(Succeed())

			By("The etcd-druid ValidatingWebhookConfiguration is deleted")
			Expect(etcdClient.Get(ctx, client.ObjectKeyFromObject(webhookConfig), &admissionregistrationv1.ValidatingWebhookConfiguration{})).To(BeNotFoundError())

			By("Member Leases are deleted")
			Expect(etcdClient.Get(ctx, client.ObjectKeyFromObject(mainMemberLease), &coordinationv1.Lease{})).To(BeNotFoundError())
			Expect(etcdClient.Get(ctx, client.ObjectKeyFromObject(eventsMemberLease), &coordinationv1.Lease{})).To(BeNotFoundError())

			By("Snapshot Leases are retained")
			Expect(etcdClient.Get(ctx, client.ObjectKeyFromObject(deltaSnapLease), &coordinationv1.Lease{})).To(Succeed())
			Expect(etcdClient.Get(ctx, client.ObjectKeyFromObject(fullSnapLease), &coordinationv1.Lease{})).To(Succeed())

			By("Status members are cleared")
			gotMain := &druidcorev1alpha1.Etcd{}
			Expect(etcdClient.Get(ctx, client.ObjectKeyFromObject(etcdMain), gotMain)).To(Succeed())
			Expect(gotMain.Status.Members).To(BeEmpty())
			gotEvents := &druidcorev1alpha1.Etcd{}
			Expect(etcdClient.Get(ctx, client.ObjectKeyFromObject(etcdEvents), gotEvents)).To(Succeed())
			Expect(gotEvents.Status.Members).To(BeEmpty())
		})

		It("should be a no-op for the member Leases that are already absent and still clear the status", func(ctx SpecContext) {
			Expect(etcdClient.Create(ctx, etcdMain)).To(Succeed())
			Expect(etcdClient.Status().Update(ctx, etcdMain)).To(Succeed())

			Expect(b.DeleteStaleEtcdMemberLeases(ctx, etcdClient)).To(Succeed())

			got := &druidcorev1alpha1.Etcd{}
			Expect(etcdClient.Get(ctx, client.ObjectKeyFromObject(etcdMain), got)).To(Succeed())
			Expect(got.Status.Members).To(BeEmpty())
		})

		It("should not delete member Leases of Etcds in a different namespace", func(ctx SpecContext) {
			otherEtcd := etcd("etcd-main", "172.18.0.9", true)
			otherEtcd.Namespace = "other-namespace"
			otherLease := &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: mainMemberLease.Name, Namespace: "other-namespace"}}
			Expect(etcdClient.Create(ctx, otherEtcd)).To(Succeed())
			Expect(etcdClient.Create(ctx, otherLease)).To(Succeed())

			Expect(b.DeleteStaleEtcdMemberLeases(ctx, etcdClient)).To(Succeed())

			Expect(etcdClient.Get(ctx, client.ObjectKeyFromObject(otherLease), &coordinationv1.Lease{})).To(Succeed())
		})
	})

	Describe("#deleteStaleAPIServerMasterLeasesFromEtcd", func() {
		It("should delete only the master leases prefix using the supplied context", func(ctx SpecContext) {
			called := false
			kvClient := &fakeEtcdKVDeleter{deleteFn: func(deleteCtx context.Context, key string, opts ...clientv3.OpOption) (*clientv3.DeleteResponse, error) {
				called = true
				Expect(deleteCtx).To(Equal(ctx))
				op := clientv3.OpDelete(key, opts...)
				Expect(op.KeyBytes()).To(Equal([]byte("/registry/masterleases/")))
				// WithPrefix computes the exclusive upper bound by incrementing the trailing '/' to '0'.
				Expect(op.RangeBytes()).To(Equal([]byte("/registry/masterleases0")))
				return &clientv3.DeleteResponse{}, nil
			}}

			Expect(b.deleteStaleAPIServerMasterLeasesFromEtcd(ctx, kvClient)).To(Succeed())
			Expect(called).To(BeTrue())
		})

		It("should wrap and preserve deletion errors", func(ctx SpecContext) {
			deleteErr := errors.New("etcd unavailable")
			kvClient := &fakeEtcdKVDeleter{deleteFn: func(context.Context, string, ...clientv3.OpOption) (*clientv3.DeleteResponse, error) {
				return nil, deleteErr
			}}

			err := b.deleteStaleAPIServerMasterLeasesFromEtcd(ctx, kvClient)
			Expect(err).To(MatchError(ContainSubstring("failed deleting stale apiserver master leases from etcd under \"/registry/masterleases/\"")))
			Expect(errors.Is(err, deleteErr)).To(BeTrue())
		})
	})

	Describe("#DeleteNodeAgentRestrictionWebhook", func() {
		It("should succeed when there is no ValidatingWebhookConfiguration", func(ctx SpecContext) {
			Expect(b.DeleteNodeAgentRestrictionWebhook(ctx, fakeClient)).To(Succeed())
		})

		It("should delete the restored NodeAgentRestriction ValidatingWebhookConfiguration", func(ctx SpecContext) {
			webhookConfig := &admissionregistrationv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "gardener-resource-manager-shoot"}}
			Expect(fakeClient.Create(ctx, webhookConfig)).To(Succeed())

			Expect(b.DeleteNodeAgentRestrictionWebhook(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(webhookConfig), &admissionregistrationv1.ValidatingWebhookConfiguration{})).To(BeNotFoundError())
		})
	})

	Describe("#DeleteStaleBootstrapTokenSecret", func() {
		BeforeEach(func() {
			b.Shoot.SetInfo(&gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Name: "root", Namespace: "garden"}})
		})

		bootstrapTokenSecret := func(tokenID string) *corev1.Secret {
			return &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "bootstrap-token-" + tokenID, Namespace: "kube-system"},
				Data:       map[string][]byte{"description": []byte("prior-machine")},
			}
		}

		It("should delete the stale bootstrap token Secret restored from the ETCD snapshot", func(ctx SpecContext) {
			restoredSecret := bootstrapTokenSecret(bootstraptoken.TokenID(metav1.ObjectMeta{Name: "root", Namespace: "garden"}))
			Expect(fakeClient.Create(ctx, restoredSecret)).To(Succeed())

			Expect(b.DeleteStaleBootstrapTokenSecret(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(restoredSecret), &corev1.Secret{})).To(BeNotFoundError())
		})

		It("should not delete other bootstrap token Secrets", func(ctx SpecContext) {
			otherSecret := bootstrapTokenSecret("abcdef")
			Expect(fakeClient.Create(ctx, otherSecret)).To(Succeed())

			Expect(b.DeleteStaleBootstrapTokenSecret(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherSecret), &corev1.Secret{})).To(Succeed())
		})
	})

	Describe("#DeleteNodeAgentCertificateSigningRequests", func() {
		csrWithCommonName := func(name, signerName, commonName string) *certificatesv1.CertificateSigningRequest {
			privateKey, err := secretsutils.FakeGenerateKey(rand.Reader, 4096)
			Expect(err).NotTo(HaveOccurred())

			csrData, err := certutil.MakeCSR(privateKey, &pkix.Name{CommonName: commonName}, nil, nil)
			Expect(err).NotTo(HaveOccurred())

			return &certificatesv1.CertificateSigningRequest{
				ObjectMeta: metav1.ObjectMeta{Name: name},
				Spec: certificatesv1.CertificateSigningRequestSpec{
					Request:    csrData,
					SignerName: signerName,
				},
			}
		}

		It("should succeed when there are no CertificateSigningRequests", func(ctx SpecContext) {
			Expect(b.DeleteNodeAgentCertificateSigningRequests(ctx, fakeClient)).To(Succeed())
		})

		It("should delete the gardener-node-agent CertificateSigningRequest", func(ctx SpecContext) {
			csr := csrWithCommonName("node-agent-csr", certificatesv1.KubeAPIServerClientSignerName, v1beta1constants.NodeAgentUserNamePrefix+"machine-1")
			Expect(fakeClient.Create(ctx, csr)).To(Succeed())

			Expect(b.DeleteNodeAgentCertificateSigningRequests(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(csr), &certificatesv1.CertificateSigningRequest{})).To(BeNotFoundError())
		})

		It("should delete all gardener-node-agent CertificateSigningRequests", func(ctx SpecContext) {
			csr1 := csrWithCommonName("node-agent-csr-1", certificatesv1.KubeAPIServerClientSignerName, v1beta1constants.NodeAgentUserNamePrefix+"machine-1")
			csr2 := csrWithCommonName("node-agent-csr-2", certificatesv1.KubeAPIServerClientSignerName, v1beta1constants.NodeAgentUserNamePrefix+"machine-2")
			Expect(fakeClient.Create(ctx, csr1)).To(Succeed())
			Expect(fakeClient.Create(ctx, csr2)).To(Succeed())

			Expect(b.DeleteNodeAgentCertificateSigningRequests(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(csr1), &certificatesv1.CertificateSigningRequest{})).To(BeNotFoundError())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(csr2), &certificatesv1.CertificateSigningRequest{})).To(BeNotFoundError())
		})

		It("should not delete a CertificateSigningRequest with a different signer", func(ctx SpecContext) {
			csr := csrWithCommonName("other-signer-csr", "example.com/other-signer", v1beta1constants.NodeAgentUserNamePrefix+"machine-1")
			Expect(fakeClient.Create(ctx, csr)).To(Succeed())

			Expect(b.DeleteNodeAgentCertificateSigningRequests(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(csr), &certificatesv1.CertificateSigningRequest{})).To(Succeed())
		})

		It("should not delete a CertificateSigningRequest whose CommonName lacks the gardener-node-agent prefix", func(ctx SpecContext) {
			csr := csrWithCommonName("foreign-csr", certificatesv1.KubeAPIServerClientSignerName, "gardener.cloud:system:some-other-user")
			Expect(fakeClient.Create(ctx, csr)).To(Succeed())

			Expect(b.DeleteNodeAgentCertificateSigningRequests(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(csr), &certificatesv1.CertificateSigningRequest{})).To(Succeed())
		})

		It("should delete only the matching CertificateSigningRequests and keep the others", func(ctx SpecContext) {
			nodeAgentCSR := csrWithCommonName("node-agent-csr", certificatesv1.KubeAPIServerClientSignerName, v1beta1constants.NodeAgentUserNamePrefix+"machine-1")
			otherSignerCSR := csrWithCommonName("other-signer-csr", "example.com/other-signer", v1beta1constants.NodeAgentUserNamePrefix+"machine-2")
			foreignCSR := csrWithCommonName("foreign-csr", certificatesv1.KubeAPIServerClientSignerName, "gardener.cloud:system:some-other-user")
			Expect(fakeClient.Create(ctx, nodeAgentCSR)).To(Succeed())
			Expect(fakeClient.Create(ctx, otherSignerCSR)).To(Succeed())
			Expect(fakeClient.Create(ctx, foreignCSR)).To(Succeed())

			Expect(b.DeleteNodeAgentCertificateSigningRequests(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(nodeAgentCSR), &certificatesv1.CertificateSigningRequest{})).To(BeNotFoundError())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherSignerCSR), &certificatesv1.CertificateSigningRequest{})).To(Succeed())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(foreignCSR), &certificatesv1.CertificateSigningRequest{})).To(Succeed())
		})
	})

	Describe("#ScaleDownGardenlet", func() {
		const gardenletName = "gardenlet"

		gardenletDeployment := func(replicas int32) *appsv1.Deployment {
			return &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      gardenletName,
					Namespace: oscSecretNamespace,
				},
				Spec: appsv1.DeploymentSpec{
					Replicas: &replicas,
					Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "gardener", "role": "gardenlet"}},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "gardener", "role": "gardenlet"}},
						Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "gardenlet", Image: "gardenlet:latest"}}},
					},
				},
			}
		}

		gardenletPod := func(name string) *corev1.Pod {
			return &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      name,
					Namespace: oscSecretNamespace,
					Labels:    map[string]string{"app": "gardener", "role": "gardenlet"},
				},
			}
		}

		It("should be a no-op when the gardenlet Deployment does not exist", func(ctx SpecContext) {
			Expect(b.ScaleDownGardenlet(ctx, fakeClient)).To(Succeed())
		})

		It("should scale down the gardenlet Deployment to zero replicas", func(ctx SpecContext) {
			Expect(fakeClient.Create(ctx, gardenletDeployment(2))).To(Succeed())

			Expect(b.ScaleDownGardenlet(ctx, fakeClient)).To(Succeed())

			dep := &appsv1.Deployment{}
			Expect(fakeClient.Get(ctx, client.ObjectKey{Namespace: oscSecretNamespace, Name: gardenletName}, dep)).To(Succeed())
			Expect(dep.Spec.Replicas).To(Equal(new(int32(0))))
		})

		It("should force-delete gardenlet Pods", func(ctx SpecContext) {
			Expect(fakeClient.Create(ctx, gardenletDeployment(2))).To(Succeed())
			pod1 := gardenletPod("gardenlet-abc")
			pod2 := gardenletPod("gardenlet-def")
			otherPod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "other-pod", Namespace: oscSecretNamespace, Labels: map[string]string{"app": "other"}},
			}
			Expect(fakeClient.Create(ctx, pod1)).To(Succeed())
			Expect(fakeClient.Create(ctx, pod2)).To(Succeed())
			Expect(fakeClient.Create(ctx, otherPod)).To(Succeed())

			Expect(b.ScaleDownGardenlet(ctx, fakeClient)).To(Succeed())

			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(pod1), &corev1.Pod{})).To(BeNotFoundError())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(pod2), &corev1.Pod{})).To(BeNotFoundError())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherPod), &corev1.Pod{})).To(Succeed())
		})
	})

	Describe("#ScaleUpGardenlet", func() {
		const gardenletName = "gardenlet"

		It("should be a no-op when the Deployment does not exist", func(ctx SpecContext) {
			Expect(b.ScaleUpGardenlet(ctx, fakeClient)).To(Succeed())
		})

		It("should scale up the gardenlet Deployment to 2 replicas", func(ctx SpecContext) {
			dep := &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:       gardenletName,
					Namespace:  oscSecretNamespace,
					Generation: 1,
				},
				Spec: appsv1.DeploymentSpec{
					Replicas: new(int32(0)),
					Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "gardener", "role": "gardenlet"}},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "gardener", "role": "gardenlet"}},
						Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "gardenlet", Image: "gardenlet:latest"}}},
					},
				},
				Status: appsv1.DeploymentStatus{
					ObservedGeneration: 1,
					Replicas:           2,
					AvailableReplicas:  2,
				},
			}
			Expect(fakeClient.Create(ctx, dep)).To(Succeed())

			Expect(b.ScaleUpGardenlet(ctx, fakeClient)).To(Succeed())

			got := &appsv1.Deployment{}
			Expect(fakeClient.Get(ctx, client.ObjectKey{Namespace: oscSecretNamespace, Name: gardenletName}, got)).To(Succeed())
			Expect(got.Spec.Replicas).To(Equal(new(int32(2))))
		})
	})
})
