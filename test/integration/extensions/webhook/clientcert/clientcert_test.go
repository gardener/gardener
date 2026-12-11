// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package clientcert_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/uuid"
	"sigs.k8s.io/controller-runtime/pkg/client"
	controllerconfig "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	extensionswebhook "github.com/gardener/gardener/extensions/pkg/webhook"
	extensionscmdwebhook "github.com/gardener/gardener/extensions/pkg/webhook/cmd"
	extensionsshootwebhook "github.com/gardener/gardener/extensions/pkg/webhook/shoot"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/utils"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

const (
	servicePort     = 12345
	extensionType   = "test"
	managedResource = "extension-provider-test-shoot-webhooks"
)

var shootNamespaceSelector = map[string]string{"shoot.gardener.cloud/provider": extensionType}

var _ = Describe("Client certificate authentication", func() {
	var (
		err error

		mgr        manager.Manager
		serverHost string
		serverPort int

		extensionName      string
		extensionNamespace *corev1.Namespace

		// servedNamespace is the shoot namespace whose control plane the authenticated caller impersonates: it holds the
		// ca-apiserver-webhook bundle trusted by the server and the gardener kubeconfig secret the handler needs to build
		// a shoot client. A successfully authenticated request resolves to this namespace.
		servedNamespace *corev1.Namespace
		// fallbackNamespace is reachable only via the source-IP heuristic (its kube-apiserver pod carries the caller's
		// source IP) and deliberately lacks a gardener kubeconfig secret, so a request that falls back to it fails to
		// build a shoot client. This lets us distinguish certificate-based resolution from the source-IP fallback.
		fallbackNamespace *corev1.Namespace

		clientCA            *secretsutils.Certificate
		trustedClientCert   *secretsutils.Certificate
		untrustedClientCert *secretsutils.Certificate

		// createBundleBeforeStartup controls whether the served namespace's ca-apiserver-webhook bundle already exists when
		// the webhook server starts (the common case). Tests that exercise a late-appearing bundle set it to false.
		createBundleBeforeStartup bool
	)

	BeforeEach(func() {
		createBundleBeforeStartup = true

		By("Create extension namespace")
		extensionNamespace = &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "webhook-clientcert-test-"}}
		Expect(testClient.Create(ctx, extensionNamespace)).To(Succeed())
		log.Info("Created extension namespace for test", "namespaceName", extensionNamespace.Name)

		DeferCleanup(func() {
			Expect(testClient.Delete(ctx, extensionNamespace)).To(Or(Succeed(), BeNotFoundError()))
		})

		extensionName = "provider-test-" + utils.ComputeSHA256Hex([]byte(uuid.NewUUID()))[:8]

		By("Create shoot namespaces")
		servedNamespace = newShootNamespace()
		Expect(testClient.Create(ctx, servedNamespace)).To(Succeed())
		log.Info("Created served shoot namespace for test", "namespaceName", servedNamespace.Name)

		fallbackNamespace = newShootNamespace()
		Expect(testClient.Create(ctx, fallbackNamespace)).To(Succeed())
		log.Info("Created fallback shoot namespace for test", "namespaceName", fallbackNamespace.Name)

		DeferCleanup(func() {
			Expect(testClient.Delete(ctx, servedNamespace)).To(Or(Succeed(), BeNotFoundError()))
			Expect(testClient.Delete(ctx, fallbackNamespace)).To(Or(Succeed(), BeNotFoundError()))
		})

		By("Generate client CA and certificates")
		clientCA, trustedClientCert = generateCAAndClientCert("trusted-"+servedNamespace.Name, servedNamespace.Name)
		_, untrustedClientCert = generateCAAndClientCert("untrusted-"+servedNamespace.Name, servedNamespace.Name)

		By("Create gardener kubeconfig secret in served namespace")
		Expect(testClient.Create(ctx, newGardenerSecret(servedNamespace.Name))).To(Succeed())

		By("Create kube-apiserver pod carrying the caller's source IP in fallback namespace")
		kubeAPIServerPod := newKubeAPIServerPod(fallbackNamespace.Name)
		Expect(testClient.Create(ctx, kubeAPIServerPod)).To(Succeed())
		kubeAPIServerPod.Status.PodIP = "127.0.0.1"
		Expect(testClient.Status().Update(ctx, kubeAPIServerPod)).To(Succeed())
	})

	JustBeforeEach(func() {
		if createBundleBeforeStartup {
			By("Create ca-apiserver-webhook bundle in served namespace")
			Expect(testClient.Create(ctx, newCABundleSecret(servedNamespace.Name, clientCA.CertificatePEM))).To(Succeed())
		}

		serverHost = "127.0.0.1"
		serverPort = freePort()

		By("Setup manager")
		mgr, err = manager.New(restConfig, manager.Options{
			Scheme:  kubernetes.SeedScheme,
			Metrics: metricsserver.Options{BindAddress: "0"},
			Controller: controllerconfig.Controller{
				SkipNameValidation: new(true),
			},
			WebhookServer: webhook.NewServer(webhook.Options{
				Host: serverHost,
				Port: serverPort,
			}),
		})
		Expect(err).NotTo(HaveOccurred())

		By("Register webhooks")
		var (
			serverOptions = &extensionscmdwebhook.ServerOptions{
				Mode:        extensionswebhook.ModeService,
				ServicePort: servicePort,
				Namespace:   extensionNamespace.Name,
			}
			switchOptions = extensionscmdwebhook.NewSwitchOptions(
				extensionscmdwebhook.Switch(extensionsshootwebhook.WebhookName, newShootWebhook),
			)
			webhookOptions = extensionscmdwebhook.NewAddToManagerOptions(extensionName, managedResource, shootNamespaceSelector, nil, serverOptions, switchOptions)
		)

		Expect(webhookOptions.Complete()).To(Succeed())
		_, err = webhookOptions.Completed().AddToManager(ctx, mgr, nil)
		Expect(err).NotTo(HaveOccurred())

		By("Start manager")
		mgrContext, mgrCancel := context.WithCancel(ctx)

		go func() {
			defer GinkgoRecover()
			Expect(mgr.Start(mgrContext)).To(Succeed())
		}()

		DeferCleanup(func() {
			By("Stop manager")
			mgrCancel()
		})

		By("Wait for the webhook server to start and the client CA pool to be assembled")
		Eventually(func() error {
			return mgr.GetWebhookServer().StartedChecker()(&http.Request{})
		}).Should(Succeed())
	})

	It("should derive the served namespace from a client certificate signed by the trusted CA", func() {
		Eventually(func(g Gomega) {
			response, err := callWebhook(g, serverHost, serverPort, clientCertificate(g, trustedClientCert))
			g.Expect(err).NotTo(HaveOccurred())
			// The verified certificate's subject resolves to the served namespace, which carries the gardener kubeconfig
			// secret, so building the shoot client succeeds and the request is allowed.
			g.Expect(response.Allowed).To(BeTrue(), "response: %+v", response)
		}).Should(Succeed())
	})

	It("should fall back to the source IP when no client certificate is presented", func() {
		Eventually(func(g Gomega) {
			response, err := callWebhook(g, serverHost, serverPort, nil)
			g.Expect(err).NotTo(HaveOccurred())
			// No certificate is presented, so VerifiedChains stays empty and the handler falls back to the source IP. It
			// resolves to the fallback namespace, which has no gardener kubeconfig secret, so building the shoot client
			// fails and the request is rejected.
			g.Expect(response.Allowed).To(BeFalse(), "response: %+v", response)
			g.Expect(response.Result.Message).To(ContainSubstring(`Secret "gardener" not found`))
		}).Should(Succeed())
	})

	It("should fall back to the source IP when the presented client certificate is signed by an untrusted CA", func() {
		Eventually(func(g Gomega) {
			response, err := callWebhook(g, serverHost, serverPort, clientCertificate(g, untrustedClientCert))
			g.Expect(err).NotTo(HaveOccurred())
			// The server advertises only the trusted CA in its certificate request, so the client does not present the
			// untrusted certificate. VerifiedChains stays empty and the handler falls back to the source IP, resolving to
			// the fallback namespace without a gardener kubeconfig secret.
			g.Expect(response.Allowed).To(BeFalse(), "response: %+v", response)
			g.Expect(response.Result.Message).To(ContainSubstring(`Secret "gardener" not found`))
		}).Should(Succeed())
	})

	When("the client CA bundle appears only after the webhook server started", func() {
		BeforeEach(func() {
			createBundleBeforeStartup = false
		})

		It("should reload the pool via the watch and derive the served namespace", func() {
			By("Create ca-apiserver-webhook bundle after the server started")
			Expect(testClient.Create(ctx, newCABundleSecret(servedNamespace.Name, clientCA.CertificatePEM))).To(Succeed())

			Eventually(func(g Gomega) {
				response, err := callWebhook(g, serverHost, serverPort, clientCertificate(g, trustedClientCert))
				g.Expect(err).NotTo(HaveOccurred())
				// The pool was empty at startup, so this only succeeds once the secret watch has reloaded the pool with the
				// newly created bundle - the periodic reload would not fire within the test timeout.
				g.Expect(response.Allowed).To(BeTrue(), "response: %+v", response)
			}).Should(Succeed())
		})
	})
})

func newShootNamespace() *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		GenerateName: "shoot--foo--",
		Labels: utils.MergeStringMaps(shootNamespaceSelector, map[string]string{
			"gardener.cloud/role": "shoot",
		}),
	}}
}

func newCABundleSecret(namespace string, bundle []byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ca-apiserver-webhook-bundle",
			Namespace: namespace,
			Labels:    map[string]string{"bundle-for": "ca-apiserver-webhook"},
		},
		Data: map[string][]byte{"bundle.crt": bundle},
	}
}

func newGardenerSecret(namespace string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gardener",
			Namespace: namespace,
		},
		Data: map[string][]byte{"kubeconfig": []byte(`apiVersion: v1
clusters:
- cluster:
    server: https://localhost
  name: test
contexts:
- context:
    cluster: test
    user: test
  name: test
current-context: test
kind: Config
preferences: {}
users:
- name: test
  user: {}
`)},
	}
}

func newKubeAPIServerPod(namespace string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "kube-apiserver",
			Namespace: namespace,
			Labels:    map[string]string{"app": "kubernetes", "role": "apiserver"},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "kube-apiserver", Image: "kube-apiserver"}},
		},
	}
}

func newShootWebhook(mgr manager.Manager) (*extensionswebhook.Webhook, error) {
	return extensionsshootwebhook.New(mgr, extensionsshootwebhook.Args{
		Types:   []extensionswebhook.Type{{Obj: &corev1.ConfigMap{}}},
		Mutator: shootClientMutator{},
	})
}

// shootClientMutator wants a shoot client, forcing the handler to resolve the shoot namespace and build the client. It
// does not mutate the object - the response's Allowed flag reflects whether namespace resolution succeeded.
type shootClientMutator struct{}

func (shootClientMutator) Mutate(_ context.Context, _, _ client.Object) error { return nil }

func (shootClientMutator) WantsShootClient() bool { return true }

func generateCAAndClientCert(caCommonName, commonName string) (*secretsutils.Certificate, *secretsutils.Certificate) {
	ca, err := (&secretsutils.CertificateSecretConfig{Name: "ca", CommonName: caCommonName, CertType: secretsutils.CACert}).GenerateCertificate()
	Expect(err).NotTo(HaveOccurred())

	clientCert, err := (&secretsutils.CertificateSecretConfig{
		Name:         "client",
		CommonName:   commonName,
		Organization: []string{"gardener.cloud:extensions:apiserver-webhook"},
		CertType:     secretsutils.ClientCert,
		SigningCA:    ca,
	}).GenerateCertificate()
	Expect(err).NotTo(HaveOccurred())

	return ca, clientCert
}

func clientCertificate(g Gomega, cert *secretsutils.Certificate) *tls.Certificate {
	tlsCert, err := tls.X509KeyPair(cert.CertificatePEM, cert.PrivateKeyPEM)
	g.Expect(err).NotTo(HaveOccurred())
	return &tlsCert
}

func callWebhook(g Gomega, host string, port int, clientCert *tls.Certificate) (*admissionv1.AdmissionResponse, error) {
	tlsConfig := &tls.Config{InsecureSkipVerify: true} // #nosec G402 -- We only test client auth, not server identity.
	if clientCert != nil {
		tlsConfig.Certificates = []tls.Certificate{*clientCert}
	}

	httpClient := &http.Client{
		Transport: &http.Transport{TLSClientConfig: tlsConfig},
		Timeout:   10 * time.Second,
	}

	body, err := json.Marshal(&admissionv1.AdmissionReview{
		TypeMeta: metav1.TypeMeta{APIVersion: "admission.k8s.io/v1", Kind: "AdmissionReview"},
		Request: &admissionv1.AdmissionRequest{
			UID:       "test",
			Kind:      metav1.GroupVersionKind{Group: "", Version: "v1", Kind: "ConfigMap"},
			Resource:  metav1.GroupVersionResource{Group: "", Version: "v1", Resource: "configmaps"},
			Name:      "test",
			Namespace: metav1.NamespaceSystem,
			Operation: admissionv1.Create,
			Object:    runtime.RawExtension{Raw: []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"test","namespace":"kube-system"}}`)},
		},
	})
	g.Expect(err).NotTo(HaveOccurred())

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("https://%s/shoot", net.JoinHostPort(host, fmt.Sprintf("%d", port))), bytes.NewReader(body))
	g.Expect(err).NotTo(HaveOccurred())
	request.Header.Set("Content-Type", "application/json")

	response, err := httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { g.Expect(response.Body.Close()).To(Succeed()) }()

	reviewResponse := &admissionv1.AdmissionReview{}
	g.Expect(json.NewDecoder(response.Body).Decode(reviewResponse)).To(Succeed())
	g.Expect(reviewResponse.Response).NotTo(BeNil())

	return reviewResponse.Response, nil
}

func freePort() int {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	Expect(err).NotTo(HaveOccurred())
	defer func() { Expect(listener.Close()).To(Succeed()) }()
	return listener.Addr().(*net.TCPAddr).Port
}
