// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package certificates

import (
	"context"
	"crypto/x509"
	"sync/atomic"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/gardener/gardener/pkg/utils"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
)

var _ = Describe("ClientCAReloader", func() {
	var (
		ctx context.Context

		fakeClient client.Client
		r          *clientCAReloader

		fooCA, fooClientCert *secretsutils.Certificate
		barCA, barClientCert *secretsutils.Certificate
		otherCA, otherClient *secretsutils.Certificate
	)

	BeforeEach(func() {
		ctx = context.Background()

		scheme := runtime.NewScheme()
		Expect(corev1.AddToScheme(scheme)).To(Succeed())

		fakeClient = fakeclient.NewClientBuilder().WithScheme(scheme).Build()

		r = &clientCAReloader{
			SyncPeriod: DefaultSyncPeriod,
			reader:     fakeClient,
			clientCAs:  &atomic.Pointer[x509.CertPool]{},
		}

		fooCA, fooClientCert = generateCAAndClientCert("shoot--foo")
		barCA, barClientCert = generateCAAndClientCert("shoot--bar")
		otherCA, otherClient = generateCAAndClientCert("shoot--other")
	})

	Describe("#loadClientCAs", func() {
		It("should return an empty pool when no shoot namespaces exist", func() {
			pool, err := r.loadClientCAs(ctx, fakeClient)
			Expect(err).NotTo(HaveOccurred())
			Expect(verifyAgainst(pool, fooClientCert, fooCA)).To(HaveOccurred())
		})

		It("should union the CA bundles of all shoot namespaces into the pool", func() {
			Expect(fakeClient.Create(ctx, newShootNamespace("shoot--foo"))).To(Succeed())
			Expect(fakeClient.Create(ctx, newShootNamespace("shoot--bar"))).To(Succeed())
			Expect(fakeClient.Create(ctx, newCABundleSecret("foo-bundle", "shoot--foo", fooCA.CertificatePEM))).To(Succeed())
			Expect(fakeClient.Create(ctx, newCABundleSecret("bar-bundle", "shoot--bar", barCA.CertificatePEM))).To(Succeed())

			pool, err := r.loadClientCAs(ctx, fakeClient)
			Expect(err).NotTo(HaveOccurred())
			Expect(verifyAgainst(pool, fooClientCert, fooCA)).NotTo(HaveOccurred())
			Expect(verifyAgainst(pool, barClientCert, barCA)).NotTo(HaveOccurred())
			Expect(verifyAgainst(pool, otherClient, otherCA)).To(HaveOccurred())
		})

		It("should include both the old and the new CA from a rotation bundle", func() {
			Expect(fakeClient.Create(ctx, newShootNamespace("shoot--foo"))).To(Succeed())
			bundle := append(append([]byte{}, fooCA.CertificatePEM...), barCA.CertificatePEM...)
			Expect(fakeClient.Create(ctx, newCABundleSecret("foo-bundle", "shoot--foo", bundle))).To(Succeed())

			pool, err := r.loadClientCAs(ctx, fakeClient)
			Expect(err).NotTo(HaveOccurred())
			Expect(verifyAgainst(pool, fooClientCert, fooCA)).NotTo(HaveOccurred())
			Expect(verifyAgainst(pool, barClientCert, barCA)).NotTo(HaveOccurred())
		})

		It("should ignore secrets that are not client CA bundle secrets", func() {
			Expect(fakeClient.Create(ctx, newShootNamespace("shoot--foo"))).To(Succeed())
			secret := newCABundleSecret("some-other-bundle", "shoot--foo", fooCA.CertificatePEM)
			secret.Labels["bundle-for"] = "ca-cluster"
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			pool, err := r.loadClientCAs(ctx, fakeClient)
			Expect(err).NotTo(HaveOccurred())
			Expect(verifyAgainst(pool, fooClientCert, fooCA)).To(HaveOccurred())
		})

		It("should ignore bundle secrets in non-shoot namespaces", func() {
			Expect(fakeClient.Create(ctx, newCABundleSecret("foo-bundle", "garden", fooCA.CertificatePEM))).To(Succeed())

			pool, err := r.loadClientCAs(ctx, fakeClient)
			Expect(err).NotTo(HaveOccurred())
			Expect(verifyAgainst(pool, fooClientCert, fooCA)).To(HaveOccurred())
		})
	})

	Describe("#Reconcile", func() {
		It("should store the reassembled pool and requeue", func() {
			Expect(fakeClient.Create(ctx, newShootNamespace("shoot--foo"))).To(Succeed())
			Expect(fakeClient.Create(ctx, newCABundleSecret("foo-bundle", "shoot--foo", fooCA.CertificatePEM))).To(Succeed())

			result, err := r.Reconcile(ctx, reconcile.Request{})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(Equal(DefaultSyncPeriod))
			Expect(verifyAgainst(r.clientCAs.Load(), fooClientCert, fooCA)).NotTo(HaveOccurred())
		})
	})
})

func generateCAAndClientCert(commonName string) (*secretsutils.Certificate, *secretsutils.Certificate) {
	ca, err := (&secretsutils.CertificateSecretConfig{Name: "ca", CommonName: "ca-" + commonName, CertType: secretsutils.CACert}).GenerateCertificate()
	Expect(err).NotTo(HaveOccurred())

	clientCert, err := (&secretsutils.CertificateSecretConfig{
		Name:       "client",
		CommonName: commonName,
		CertType:   secretsutils.ClientCert,
		SigningCA:  ca,
	}).GenerateCertificate()
	Expect(err).NotTo(HaveOccurred())

	return ca, clientCert
}

func verifyAgainst(pool *x509.CertPool, clientCert, _ *secretsutils.Certificate) error {
	// Re-parse the leaf from PEM so that its raw ASN.1 contents are populated (the in-memory template from
	// GenerateCertificate is not parsed and thus cannot be verified directly).
	parsed, err := utils.DecodeCertificate(clientCert.CertificatePEM)
	Expect(err).NotTo(HaveOccurred())

	_, err = parsed.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	return err
}

func newShootNamespace(name string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   name,
		Labels: map[string]string{"gardener.cloud/role": "shoot"},
	}}
}

func newCABundleSecret(name, namespace string, bundle []byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    map[string]string{"bundle-for": "ca-apiserver-webhook"},
		},
		Data: map[string][]byte{"bundle.crt": bundle},
	}
}
