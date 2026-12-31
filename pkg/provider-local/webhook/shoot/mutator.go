// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shoot

import (
	"context"
	"crypto/x509"
	"fmt"
	"slices"
	"strings"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	extensionscontroller "github.com/gardener/gardener/extensions/pkg/controller"
	extensionswebhook "github.com/gardener/gardener/extensions/pkg/webhook"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	kubeproxy "github.com/gardener/gardener/pkg/component/kubernetes/proxy"
)

type mutator struct {
	logger               logr.Logger
	kubeProxyConfigCodec kubeproxy.ConfigCodec
}

// NewMutator creates a new Mutator that mutates resources in the shoot cluster.
func NewMutator() extensionswebhook.Mutator {
	return &mutator{
		logger:               log.Log.WithName("shoot-mutator"),
		kubeProxyConfigCodec: kubeproxy.NewConfigCodec(),
	}
}

func (m *mutator) Mutate(ctx context.Context, newObj, _ client.Object) error {
	acc, err := meta.Accessor(newObj)
	if err != nil {
		return fmt.Errorf("could not create accessor during webhook: %w", err)
	}

	// If the object does have a deletion timestamp then we don't want to mutate anything.
	if acc.GetDeletionTimestamp() != nil {
		return nil
	}

	// Assert that the request was authenticated via the client certificate the shoot kube-apiserver presents, rather
	// than via the transitional source-IP fallback. The verified certificate is only in the context after a successful
	// TLS client-cert verification, so this proves the e2e path we actually want to test (gardener/gardener#12283). A
	// silent regression to the source-IP fallback would leave the key unset and fail the webhook (FailurePolicy: Fail).
	// TODO(rfranzke): Remove this assertion once the source-IP fallback is dropped after Q2/2027, as it is only there to
	//  detect a regression to that fallback.
	verifiedCert, ok := ctx.Value(extensionswebhook.VerifiedClientCertContextKey{}).(*x509.Certificate)
	if !ok {
		return fmt.Errorf("request was not authenticated via a verified client certificate")
	}
	if !slices.Contains(verifiedCert.Subject.Organization, v1beta1constants.APIServerWebhookClientOrganization) {
		return fmt.Errorf("verified client certificate lacks the %q organization marker", v1beta1constants.APIServerWebhookClientOrganization)
	}

	// Assert that the Cluster object derived from the resolved shoot namespace was injected, and that its name (the
	// shoot's control plane namespace) matches the verified certificate's common name. This proves the certificate
	// resolved the namespace end-to-end. We cannot assert more: the certificate is the only caller identity available,
	// so there is no independent anchor to cross-check the loaded Cluster against. Unlike reading the shoot cluster
	// itself, this works for self-hosted shoots too, where no shoot access secret exists.
	cluster, ok := ctx.Value(extensionswebhook.ClusterObjectContextKey{}).(*extensionscontroller.Cluster)
	if !ok {
		return fmt.Errorf("cluster object not found in context")
	}
	if cluster.ObjectMeta.Name != verifiedCert.Subject.CommonName {
		return fmt.Errorf("resolved cluster %q does not match the verified certificate's common name %q", cluster.ObjectMeta.Name, verifiedCert.Subject.CommonName)
	}

	switch x := newObj.(type) {
	case *corev1.ConfigMap:
		switch {
		case strings.HasPrefix(x.Name, kubeproxy.ConfigNamePrefix):
			extensionswebhook.LogMutation(logger, x.Kind, x.Namespace, x.Name)
			return m.mutateKubeProxyConfigMap(ctx, x)
		}
	}

	return nil
}

// WantsClusterObject returns true so the handler resolves the shoot namespace from the verified client certificate and
// injects the corresponding Cluster object into the context. This makes every webhook call exercise the
// certificate-based namespace resolution end-to-end, and works for self-hosted shoots as it needs no shoot access
// secret.
func (m *mutator) WantsClusterObject() bool {
	return true
}
