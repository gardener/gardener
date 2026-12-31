// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package certificates

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/controllerutils"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
	secretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager"
)

const clientCAReloaderName = "webhook-client-ca-reloader"

// clientCAReloader periodically assembles the pool of client CAs trusted for authenticating shoot kube-apiserver calls
// to extension shoot webhooks. It unions the ca-apiserver-webhook bundles of all shoot namespaces into a single
// x509.CertPool and stores it in clientCAs, from where the webhook server's TLS config reads it per connection.
type clientCAReloader struct {
	// SyncPeriod is the frequency with which to reload the client CA pool. Defaults to 5m.
	SyncPeriod time.Duration

	reader    client.Reader
	clientCAs *atomic.Pointer[x509.CertPool]
}

// AddToManager does an initial assembly of the client CA pool, configures the webhook server to verify client
// certificates against it, and then adds the reloader to the given manager in order to periodically reload the pool
// from the cluster.
func (r *clientCAReloader) AddToManager(ctx context.Context, mgr manager.Manager, sourceCluster cluster.Cluster) error {
	r.reader = mgr.GetClient()
	if sourceCluster != nil {
		r.reader = sourceCluster.GetClient()
	}

	apiReader := mgr.GetAPIReader()
	if sourceCluster != nil {
		apiReader = sourceCluster.GetAPIReader()
	}

	// Initial assembly of the pool, so that client certificates are already verifiable when the webhook server starts.
	pool, err := r.loadClientCAs(ctx, apiReader)
	if err != nil {
		return err
	}
	r.clientCAs.Store(pool)

	webhookServer := mgr.GetWebhookServer()
	defaultServer, ok := webhookServer.(*webhook.DefaultServer)
	if !ok {
		return fmt.Errorf("expected *webhook.DefaultServer, got %T", webhookServer)
	}

	// Verify presented client certificates against the current pool, but don't require one - shoot kube-apiservers that
	// don't present the certificate yet (during rollout) or whose certificate can't be verified fall back to the
	// source-IP heuristic in the handler. GetConfigForClient is evaluated per connection, so pool reloads take effect
	// without restarting the server, and GetCertificate (set by controller-runtime after TLSOpts run) is inherited by
	// cloning the base config at handshake time.
	// TODO(rfranzke): Switch ClientAuth to tls.RequireAndVerifyClientCert after Q2/2027 once all shoot kube-apiservers
	//  present the client certificate.
	clientCAs := r.clientCAs
	defaultServer.Options.TLSOpts = append(defaultServer.Options.TLSOpts, func(baseConfig *tls.Config) {
		baseConfig.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
			config := baseConfig.Clone()
			config.ClientAuth = tls.VerifyClientCertIfGiven
			config.ClientCAs = clientCAs.Load()
			return config, nil
		}
	})

	opts := controller.Options{
		Reconciler:   r,
		RecoverPanic: new(true),
		// if going into exponential backoff, wait at most the configured sync period
		RateLimiter: workqueue.NewTypedWithMaxWaitRateLimiter(workqueue.DefaultTypedControllerRateLimiter[reconcile.Request](), r.SyncPeriod),
	}
	opts.DefaultFromConfig(mgr.GetControllerOptions())

	ctrl, err := controller.NewUnmanaged(clientCAReloaderName, opts)
	if err != nil {
		return err
	}

	// Trigger an initial reconciliation so the pool is reassembled once right after startup.
	if err := ctrl.Watch(controllerutils.EnqueueOnce); err != nil {
		return err
	}

	// Watch the ca-apiserver-webhook bundle secrets and reload the pool whenever one appears or changes. The initial
	// EnqueueOnce can race with the bundle's creation (e.g. in self-hosted shoots, where the webhook server starts while
	// the shoot namespace and its CA are still being provisioned), so without this watch a missed bundle would only be
	// picked up on the next periodic reload.
	bundlePredicate, err := predicate.LabelSelectorPredicate(metav1.LabelSelector{MatchLabels: map[string]string{
		secretsmanager.LabelKeyBundleFor: v1beta1constants.SecretNameCAAPIServerWebhook,
	}})
	if err != nil {
		return err
	}

	cache := mgr.GetCache()
	if sourceCluster != nil {
		cache = sourceCluster.GetCache()
	}

	if err := ctrl.Watch(source.Kind[client.Object](cache, &corev1.Secret{}, controllerutils.EnqueueAnonymously, bundlePredicate)); err != nil {
		return err
	}

	// We need to run this controller in all replicas even if they aren't leader right now, so that webhook servers in
	// stand-by replicas also reload the client CA pool.
	return mgr.Add(nonLeaderElectionRunnable{ctrl})
}

// Reconcile reassembles the client CA pool from the cluster and stores it.
func (r *clientCAReloader) Reconcile(ctx context.Context, _ reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	log.V(1).Info("Reloading client CA pool for authenticating shoot kube-apiserver webhook calls")

	pool, err := r.loadClientCAs(ctx, r.reader)
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("error assembling client CA pool: %w", err)
	}

	r.clientCAs.Store(pool)
	return reconcile.Result{RequeueAfter: r.SyncPeriod}, nil
}

// loadClientCAs lists the ca-apiserver-webhook CA bundle secrets across all shoot namespaces and unions their
// certificates into a single pool. Including both the current and the preceding CA (the bundle carries old and new)
// keeps verification intact across CA rotation.
func (r *clientCAReloader) loadClientCAs(ctx context.Context, reader client.Reader) (*x509.CertPool, error) {
	namespaceList := &corev1.NamespaceList{}
	if err := reader.List(ctx, namespaceList, client.MatchingLabels{
		v1beta1constants.GardenRole: v1beta1constants.GardenRoleShoot,
	}); err != nil {
		return nil, fmt.Errorf("failed listing shoot namespaces: %w", err)
	}

	pool := x509.NewCertPool()
	for _, namespace := range namespaceList.Items {
		secretList := &corev1.SecretList{}
		if err := reader.List(ctx, secretList, client.InNamespace(namespace.Name), client.MatchingLabels{
			secretsmanager.LabelKeyBundleFor: v1beta1constants.SecretNameCAAPIServerWebhook,
		}); err != nil {
			return nil, fmt.Errorf("failed listing client CA bundle secrets in namespace %q: %w", namespace.Name, err)
		}

		for _, secret := range secretList.Items {
			if bundle := secret.Data[secretsutils.DataKeyCertificateBundle]; len(bundle) > 0 {
				pool.AppendCertsFromPEM(bundle)
			}
		}
	}

	return pool, nil
}
