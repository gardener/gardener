// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	druidcorev1alpha1 "github.com/gardener/etcd-druid/api/core/v1alpha1"
	"go.etcd.io/etcd/client/pkg/v3/transport"
	clientv3 "go.etcd.io/etcd/client/v3"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	bootstraptokenutil "k8s.io/cluster-bootstrap/token/util"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gardener/gardener/pkg/api/indexer"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/component/apiserver"
	"github.com/gardener/gardener/pkg/component/etcd/etcd"
	etcdconstants "github.com/gardener/gardener/pkg/component/etcd/etcd/constants"
	"github.com/gardener/gardener/pkg/component/gardener/resourcemanager"
	"github.com/gardener/gardener/pkg/gardenadm/staticpod"
	"github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	"github.com/gardener/gardener/pkg/utils"
	"github.com/gardener/gardener/pkg/utils/flow"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
)

// DeletePriorNode deletes the Node object of the prior control plane Node that was lost during the disaster.
func (b *GardenadmBotanist) DeletePriorNode(ctx context.Context, realClient client.Client, priorNodeName string) error {
	if priorNodeName == "" {
		return fmt.Errorf("priorNodeName must not be empty")
	}

	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: priorNodeName}}
	b.Logger.Info("Deleting prior Node", "node", client.ObjectKeyFromObject(node))

	return kubernetesutils.DeleteObject(ctx, realClient, node)
}

// ForceDeletePriorNodePods force-deletes all Pods that were running on the prior control plane Node
// that was lost during the disaster.
func (b *GardenadmBotanist) ForceDeletePriorNodePods(ctx context.Context, realClient client.Client, priorNodeName string) error {
	if priorNodeName == "" {
		return fmt.Errorf("priorNodeName must not be empty")
	}

	podList := &corev1.PodList{}
	if err := realClient.List(ctx, podList, client.MatchingFields{indexer.PodNodeName: priorNodeName}); err != nil {
		return fmt.Errorf("failed listing Pods: %w", err)
	}

	var (
		taskFns []flow.TaskFn

		forceDeleteOptions = &client.DeleteOptions{
			GracePeriodSeconds: new(int64(0)),
			PropagationPolicy:  new(metav1.DeletePropagationBackground),
		}
	)
	for _, pod := range podList.Items {
		taskFns = append(taskFns, func(ctx context.Context) error {
			b.Logger.Info("Force deleting Pod", "pod", client.ObjectKeyFromObject(&pod), "nodeName", pod.Spec.NodeName)
			if err := realClient.Delete(ctx, &pod, forceDeleteOptions); client.IgnoreNotFound(err) != nil {
				return fmt.Errorf("failed force deleting Pod %s: %w", client.ObjectKeyFromObject(&pod), err)
			}

			return nil
		})
	}

	return flow.ParallelN(5, taskFns...)(ctx)
}

// DeleteStaleOperatingSystemConfigSecret deletes the gardener-node-agent OperatingSystemConfig Secret restored from the
// ETCD snapshot. It carries the *managed* etcd static-pod manifests under the content-independent Secret name, so
// deleting it lets the subsequent MigrateSecrets task reinstall the *bootstrap*-content Secret under the same name -
// mirroring the healthy lineage of `gardenadm init`. The later etcd-druid transition then rewrites the Secret with
// managed content.
func (b *GardenadmBotanist) DeleteStaleOperatingSystemConfigSecret(ctx context.Context, realClient client.Client) error {
	if b.operatingSystemConfigSecret == nil {
		return fmt.Errorf("operating system config secret is nil, make sure to call createOperatingSystemConfigSecretForNodeAgent() first")
	}

	return client.IgnoreNotFound(realClient.Delete(ctx, b.operatingSystemConfigSecret))
}

// FinalizeGardenerNodeAgentManagedResource removes the finalizers from the shoot-gardener-node-agent ManagedResource
// restored from the ETCD snapshot and deletes it. During the restore bootstrap no gardener-resource-manager is running
// to remove its finalizer, so a plain delete would leave the ManagedResource stuck in Terminating. It is a no-op if the
// ManagedResource is absent. The ManagedResource must be gone before DeleteStaleOperatingSystemConfigSecret deletes the
// Secret, otherwise a later gardener-resource-manager reconciliation would recreate the stale Secret.
func (b *GardenadmBotanist) FinalizeGardenerNodeAgentManagedResource(ctx context.Context, realClient client.Client) error {
	managedResource := &resourcesv1alpha1.ManagedResource{
		ObjectMeta: metav1.ObjectMeta{
			Name:      botanist.GardenerNodeAgentManagedResourceName,
			Namespace: b.Shoot.ControlPlaneNamespace,
		},
	}
	if err := realClient.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource); err != nil {
		return client.IgnoreNotFound(err)
	}

	if len(managedResource.Finalizers) > 0 {
		patch := client.MergeFrom(managedResource.DeepCopy())
		managedResource.SetFinalizers(nil)

		b.Logger.Info("Removing ManagedResource finalizers", "managedResource", client.ObjectKeyFromObject(managedResource))
		if err := realClient.Patch(ctx, managedResource, patch); err != nil {
			return fmt.Errorf("failed removing finalizers from ManagedResource %s: %w", client.ObjectKeyFromObject(managedResource), err)
		}
	}

	b.Logger.Info("Deleting ManagedResource", "managedResource", client.ObjectKeyFromObject(managedResource))
	if err := realClient.Delete(ctx, managedResource); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed deleting ManagedResource %s: %w", client.ObjectKeyFromObject(managedResource), err)
	}

	ctxWithTimeout, cancel := context.WithTimeout(ctx, 1*time.Minute)
	defer cancel()

	b.Logger.Info("Waiting for ManagedResource to be cleaned up", "managedResource", client.ObjectKeyFromObject(managedResource))
	if err := kubernetesutils.WaitUntilResourceDeleted(ctxWithTimeout, realClient, managedResource, 10*time.Second); err != nil {
		return fmt.Errorf("failed waiting until ManagedResource %s is cleaned up: %w", client.ObjectKeyFromObject(managedResource), err)
	}

	return nil
}

// DeleteStaleEtcdMemberLeases deletes the stale etcd member Leases restored from the ETCD snapshot and clears the
// derived Etcd.Status.Members, so etcd-druid sees an empty member set and proceeds. Otherwise its PreSync
// remove-etcd-member hook dials the recorded member endpoint, which is not up yet on a fresh restore (only the
// bootstrap etcd on 127.0.0.1 is), and the reconcile deadlocks before scaling up the managed etcd.
//
// The restored etcd-druid ValidatingWebhookConfiguration is deleted first: it guards these Lease deletions with
// FailurePolicy=Fail but is unreachable while druid is down. The init flow's druid bootstrap recreates it.
//
// Only member Leases are targeted (via druidcorev1alpha1.GetMemberLeaseNames), never the snapshot Leases that
// etcd-backup-restore depends on. No-op when nothing exists.
func (b *GardenadmBotanist) DeleteStaleEtcdMemberLeases(ctx context.Context, realClient client.Client) error {
	webhookConfig := &admissionregistrationv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: etcd.Druid}}
	b.Logger.Info("Deleting etcd-druid ValidatingWebhookConfiguration", "validatingWebhookConfiguration", client.ObjectKeyFromObject(webhookConfig))
	if err := realClient.Delete(ctx, webhookConfig); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed deleting etcd-druid ValidatingWebhookConfiguration %s: %w", client.ObjectKeyFromObject(webhookConfig), err)
	}

	etcdList := &druidcorev1alpha1.EtcdList{}
	if err := realClient.List(ctx, etcdList, client.InNamespace(b.Shoot.ControlPlaneNamespace)); err != nil {
		return fmt.Errorf("failed listing Etcds: %w", err)
	}

	for _, etcd := range etcdList.Items {
		for _, leaseName := range druidcorev1alpha1.GetMemberLeaseNames(&etcd) {
			lease := &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: leaseName, Namespace: etcd.Namespace}}
			b.Logger.Info("Deleting stale etcd member Lease", "lease", client.ObjectKeyFromObject(lease))
			if err := realClient.Delete(ctx, lease); client.IgnoreNotFound(err) != nil {
				return fmt.Errorf("failed deleting etcd member Lease %s: %w", client.ObjectKeyFromObject(lease), err)
			}
		}

		if len(etcd.Status.Members) > 0 {
			patch := client.MergeFrom(etcd.DeepCopy())
			etcd.Status.Members = nil
			b.Logger.Info("Clearing stale Etcd status members", "etcd", client.ObjectKeyFromObject(&etcd))
			if err := realClient.Status().Patch(ctx, &etcd, patch); err != nil {
				return fmt.Errorf("failed clearing status members of Etcd %s: %w", client.ObjectKeyFromObject(&etcd), err)
			}
		}
	}

	return nil
}

// DeleteStaleAPIServerMasterLeasesFromEtcd deletes the /registry/masterleases/ entries that the restored etcd snapshot
// carries for the prior control plane Node(s). Each masterlease key backs an endpoint of the kube-apiserver
// Service/EndpointSlice in the default namespace that in-cluster clients use to reach the kube-apiserver. On a normal
// running cluster each key is bound to an etcd lease with a short TTL that the owning kube-apiserver renews, so a lost
// member's key expires within seconds. A restore reconstructs a fresh etcd from a point-in-time snapshot without the
// live TTL countdown, and the replacement kube-apiserver writes its own key under its new IP rather than renewing the
// old one. The prior node's key is therefore orphaned with no TTL to expire it, and the kubernetes Service keeps
// advertising the dead apiserver IP, so clients that hit it fail with "no route to host" (e.g. gardenlet crash-looping).
//
// These keys are an internal implementation detail of the kube-apiserver's endpoint reconciler and are not exposed as
// Kubernetes API objects, so they cannot be reached through a Kubernetes client - the cleanup talks directly to the
// bootstrap etcd on localhost (the apiserver's own backing store during the restore bootstrap) using the
// kube-apiserver's etcd client certificate.
//
// Deleting the whole prefix is safe: the live kube-apiserver re-creates its own masterlease on the next renewal
// (~seconds), so its endpoint reappears while only the orphaned prior-node entries stay gone; the running apiserver
// re-reconciles the kubernetes Endpoints on its own cycle afterwards.
func (b *GardenadmBotanist) DeleteStaleAPIServerMasterLeasesFromEtcd(ctx context.Context) error {
	var (
		caFile   = filepath.Join(staticpod.HostPath(v1beta1constants.DeploymentNameKubeAPIServer, apiserver.VolumeNameCAEtcd), secretsutils.DataKeyCertificateBundle)
		certFile = filepath.Join(staticpod.HostPath(v1beta1constants.DeploymentNameKubeAPIServer, apiserver.VolumeNameEtcdClient), secretsutils.DataKeyCertificate)
		keyFile  = filepath.Join(staticpod.HostPath(v1beta1constants.DeploymentNameKubeAPIServer, apiserver.VolumeNameEtcdClient), secretsutils.DataKeyPrivateKey)
	)

	tlsConfig, err := (transport.TLSInfo{CertFile: certFile, KeyFile: keyFile, TrustedCAFile: caFile}).ClientConfig()
	if err != nil {
		return fmt.Errorf("failed building etcd client TLS config: %w", err)
	}

	etcdClient, err := clientv3.New(clientv3.Config{
		Endpoints:   []string{fmt.Sprintf("https://localhost:%d", etcdconstants.PortEtcdClient)},
		DialTimeout: 15 * time.Second,
		TLS:         tlsConfig,
	})
	if err != nil {
		return fmt.Errorf("failed creating etcd client: %w", err)
	}
	defer func() { _ = etcdClient.Close() }()

	ctxWithTimeout, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	return b.deleteStaleAPIServerMasterLeasesFromEtcd(ctxWithTimeout, etcdClient)
}

type etcdKVDeleter interface {
	Delete(ctx context.Context, key string, opts ...clientv3.OpOption) (*clientv3.DeleteResponse, error)
}

// deleteStaleAPIServerMasterLeasesFromEtcd performs the etcd prefix deletion against the given KV client.
func (b *GardenadmBotanist) deleteStaleAPIServerMasterLeasesFromEtcd(ctx context.Context, kv etcdKVDeleter) error {
	const masterLeasesPrefix = "/registry/masterleases/"
	b.Logger.Info("Deleting stale apiserver master leases from etcd", "prefix", masterLeasesPrefix)
	if _, err := kv.Delete(ctx, masterLeasesPrefix, clientv3.WithPrefix()); err != nil {
		return fmt.Errorf("failed deleting stale apiserver master leases from etcd under %q: %w", masterLeasesPrefix, err)
	}

	return nil
}

// DeleteNodeAgentRestrictionWebhook deletes the gardener-resource-manager NodeAgentRestriction
// ValidatingWebhookConfiguration restored from the etcd snapshot. It intercepts certificatesigningrequests/CREATE with
// FailurePolicy=Fail but is unreachable while the gardener-resource-manager is down, so the fresh gardener-node-agent
// could not create its bootstrap CSR. The init flow's gardener-resource-manager deployment recreates it.
func (b *GardenadmBotanist) DeleteNodeAgentRestrictionWebhook(ctx context.Context, realClient client.Client) error {
	webhookConfig := &admissionregistrationv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: v1beta1constants.DeploymentNameGardenerResourceManager + "-shoot"}}
	b.Logger.Info("Deleting gardener-resource-manager NodeAgentRestriction ValidatingWebhookConfiguration", "validatingWebhookConfiguration", client.ObjectKeyFromObject(webhookConfig))
	if err := realClient.Delete(ctx, webhookConfig); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed deleting gardener-resource-manager NodeAgentRestriction ValidatingWebhookConfiguration %s: %w", client.ObjectKeyFromObject(webhookConfig), err)
	}

	return nil
}

// DeleteStaleBootstrapTokenSecret deletes the bootstrap token Secret for gardener-node-agent and kubelet restored from
// the ETCD snapshot. Its id is derived from the shoot identity, but its description is the hostname of the machine that
// created it. When restoring onto a machine with a different hostname, WriteBootstrapToken would refuse to reuse the
// restored Secret since it belongs to a different identity. As any restored token predates the restore, it is deleted
// so that ActivateGardenerNodeAgent creates a fresh one.
func (b *GardenadmBotanist) DeleteStaleBootstrapTokenSecret(ctx context.Context, realClient client.Client) error {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name:      bootstraptokenutil.BootstrapTokenSecretName(b.bootstrapTokenID()),
		Namespace: metav1.NamespaceSystem,
	}}
	b.Logger.Info("Deleting stale bootstrap token Secret", "secret", client.ObjectKeyFromObject(secret))

	return kubernetesutils.DeleteObject(ctx, realClient, secret)
}

// DeleteNodeAgentCertificateSigningRequests deletes the gardener-node-agent client CSRs restored from the etcd
// snapshot. A CSR is considered a gardener-node-agent CSR if it targets the kube-apiserver-client signer and its
// embedded x509 CommonName carries the gardener-node-agent user-name prefix (the same predicate the init flow's
// approval step uses). Removing them ensures the approval step only ever sees the CSR created during the current run.
func (b *GardenadmBotanist) DeleteNodeAgentCertificateSigningRequests(ctx context.Context, realClient client.Client) error {
	csrList := &certificatesv1.CertificateSigningRequestList{}
	if err := realClient.List(ctx, csrList); err != nil {
		return fmt.Errorf("failed listing CertificateSigningRequests: %w", err)
	}

	for _, csr := range csrList.Items {
		if csr.Spec.SignerName != certificatesv1.KubeAPIServerClientSignerName {
			continue
		}

		x509cr, err := utils.DecodeCertificateRequest(csr.Spec.Request)
		if err != nil {
			return fmt.Errorf("failed decoding CertificateSigningRequest %s: %w", client.ObjectKeyFromObject(&csr), err)
		}
		if !strings.HasPrefix(x509cr.Subject.CommonName, v1beta1constants.NodeAgentUserNamePrefix) {
			continue
		}

		b.Logger.Info("Deleting gardener-node-agent CertificateSigningRequest", "certificateSigningRequest", client.ObjectKeyFromObject(&csr))
		if err := realClient.Delete(ctx, &csr); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("failed deleting CertificateSigningRequest %s: %w", client.ObjectKeyFromObject(&csr), err)
		}
	}

	return nil
}

// DeleteGardenerResourceManagers deletes the gardener-resource-manager owner chain (Deployment, ReplicaSets and Pods)
// in both the kube-system (ForShootOrVirtualGarden) and garden (ForRuntime) namespaces. These are restored from the
// etcd snapshot and must be removed so that they neither approve the gardener-node-agent CSR nor reconcile resources
// out-of-band before the init flow has re-established its bringup invariants. See deleteWorkloadOwnerChain for the
// teardown mechanics.
func (b *GardenadmBotanist) DeleteGardenerResourceManagers(ctx context.Context, realClient client.Client) error {
	matchingLabels := client.MatchingLabels{v1beta1constants.LabelApp: resourcemanager.LabelValue}

	for _, namespace := range []string{metav1.NamespaceSystem, v1beta1constants.GardenNamespace} {
		if err := b.deleteWorkloadOwnerChain(ctx, realClient, "gardener-resource-manager", namespace, matchingLabels); err != nil {
			return err
		}
	}

	return nil
}

// DeleteExtensions deletes the extension controller workloads (Deployments, ReplicaSets and Pods) restored from
// the etcd snapshot in every extension namespace (identified by the gardener.cloud/role=extension label). These are
// orphaned mid-restore: finalizeManagedResources removes the extension ManagedResources, but with the
// gardener-resource-manager (ManagedResource controller) torn down nothing cascades that deletion to the underlying
// Deployments. Their Pods were bound to surviving worker Nodes in the prior cluster, where the restored apiserver's Node
// authorizer graph has no edge for them, so the worker kubelets can never finish terminating them. See
// deleteWorkloadOwnerChain for the teardown mechanics.
//
// The deletion is intentionally unscoped (no label selector): an extension namespace hosts only its own extension
// controller's workloads, so clearing all of them targets exactly the right set without enumerating per-extension
// labels. This relies on extension namespaces not colocating unrelated workloads.
func (b *GardenadmBotanist) DeleteExtensions(ctx context.Context, realClient client.Client) error {
	namespaceList := &corev1.NamespaceList{}
	if err := realClient.List(ctx, namespaceList, client.MatchingLabels{v1beta1constants.GardenRole: v1beta1constants.GardenRoleExtension}); err != nil {
		return fmt.Errorf("failed listing extension namespaces: %w", err)
	}

	for _, namespace := range namespaceList.Items {
		if err := b.deleteWorkloadOwnerChain(ctx, realClient, "extension", namespace.Name, nil); err != nil {
			return err
		}
	}

	return nil
}

// deleteWorkloadOwnerChain tears down a Deployment→ReplicaSet→Pod owner chain in the given namespace, optionally
// filtered by matchingLabels. The Deployments and ReplicaSets are deleted with Orphan propagation, and the Pods are
// then force-deleted directly. This tears the chain down without relying on the kube-controller-manager garbage
// collector (which may not be running mid-restore) and, by removing the ReplicaSets explicitly, prevents them from
// respawning Pods in between. It does not wait for the Pods to be gone: dropping the Pod API objects immediately is
// what unblocks a fresh Deployment's Recreate strategy, which otherwise refuses to create the new Pod while an old
// Pod still exists. The workloadKind argument is only used for log messages and error context.
func (b *GardenadmBotanist) deleteWorkloadOwnerChain(ctx context.Context, realClient client.Client, workloadKind, namespace string, matchingLabels client.MatchingLabels) error {
	orphan := client.PropagationPolicy(metav1.DeletePropagationOrphan)
	forceDelete := &client.DeleteAllOfOptions{DeleteOptions: client.DeleteOptions{GracePeriodSeconds: new(int64(0)), PropagationPolicy: new(metav1.DeletePropagationBackground)}}

	deleteOpts := func(extra client.DeleteAllOfOption) []client.DeleteAllOfOption {
		opts := []client.DeleteAllOfOption{client.InNamespace(namespace)}
		if matchingLabels != nil {
			opts = append(opts, matchingLabels)
		}
		return append(opts, extra)
	}

	b.Logger.Info("Deleting Deployments", "workloadKind", workloadKind, "namespace", namespace)
	if err := realClient.DeleteAllOf(ctx, &appsv1.Deployment{}, deleteOpts(orphan)...); err != nil {
		return fmt.Errorf("failed deleting %s Deployments in namespace %s: %w", workloadKind, namespace, err)
	}

	b.Logger.Info("Deleting ReplicaSets", "workloadKind", workloadKind, "namespace", namespace)
	if err := realClient.DeleteAllOf(ctx, &appsv1.ReplicaSet{}, deleteOpts(orphan)...); err != nil {
		return fmt.Errorf("failed deleting %s ReplicaSets in namespace %s: %w", workloadKind, namespace, err)
	}

	b.Logger.Info("Force deleting Pods", "workloadKind", workloadKind, "namespace", namespace)
	if err := realClient.DeleteAllOf(ctx, &corev1.Pod{}, deleteOpts(forceDelete)...); err != nil {
		return fmt.Errorf("failed force deleting %s Pods in namespace %s: %w", workloadKind, namespace, err)
	}

	return nil
}

// ScaleDownGardenlet scales the gardenlet Deployment restored from the ETCD snapshot to zero replicas and force-deletes
// its Pods so that gardenlet cannot interfere with the restore flow. If the gardenlet Deployment does not exist (e.g.
// the snapshot predates `gardenadm connect`), the function is a no-op.
func (b *GardenadmBotanist) ScaleDownGardenlet(ctx context.Context, realClient client.Client) error {
	gardenletKey := client.ObjectKey{Namespace: b.Shoot.ControlPlaneNamespace, Name: v1beta1constants.DeploymentNameGardenlet}

	deployment := &appsv1.Deployment{}
	if err := realClient.Get(ctx, gardenletKey, deployment); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("failed getting gardenlet Deployment: %w", err)
	}

	b.Logger.Info("Scaling down gardenlet Deployment to prevent interference with restore", "deployment", gardenletKey, "previousReplicas", ptr.Deref(deployment.Spec.Replicas, 1))
	if err := kubernetesutils.ScaleDeployment(ctx, realClient, gardenletKey, 0); err != nil {
		return fmt.Errorf("failed scaling down gardenlet Deployment: %w", err)
	}

	b.Logger.Info("Force deleting gardenlet Pods", "deployment", gardenletKey)
	if err := realClient.DeleteAllOf(ctx, &corev1.Pod{},
		client.InNamespace(b.Shoot.ControlPlaneNamespace),
		client.MatchingLabels(deployment.Spec.Selector.MatchLabels),
		&client.DeleteAllOfOptions{DeleteOptions: client.DeleteOptions{
			GracePeriodSeconds: new(int64(0)),
			PropagationPolicy:  new(metav1.DeletePropagationBackground),
		}},
	); err != nil {
		return fmt.Errorf("failed force deleting gardenlet Pods: %w", err)
	}

	return nil
}

// ScaleUpGardenlet scales the gardenlet Deployment back to 2 replicas after the restore completes and waits until the
// Deployment is available. It is a no-op when the Deployment does not exist (e.g. the snapshot predates `gardenadm
// connect`).
func (b *GardenadmBotanist) ScaleUpGardenlet(ctx context.Context, realClient client.Client) error {
	gardenletKey := client.ObjectKey{Namespace: b.Shoot.ControlPlaneNamespace, Name: v1beta1constants.DeploymentNameGardenlet}

	if err := realClient.Get(ctx, gardenletKey, &appsv1.Deployment{}); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("failed getting gardenlet Deployment: %w", err)
	}

	var replicas int32 = 2

	b.Logger.Info("Scaling up gardenlet Deployment after restore", "deployment", gardenletKey, "replicas", replicas)
	if err := kubernetesutils.ScaleDeployment(ctx, realClient, gardenletKey, replicas); err != nil {
		return fmt.Errorf("failed scaling up gardenlet Deployment: %w", err)
	}

	b.Logger.Info("Waiting until gardenlet Deployment is available", "deployment", gardenletKey)
	if err := kubernetesutils.WaitUntilDeploymentScaledToDesiredReplicas(ctx, realClient, gardenletKey, replicas); err != nil {
		return fmt.Errorf("failed waiting for gardenlet Deployment to become available: %w", err)
	}

	return nil
}
