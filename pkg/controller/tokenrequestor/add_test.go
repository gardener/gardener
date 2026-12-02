// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package tokenrequestor_test

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	runtimeconfig "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	. "github.com/gardener/gardener/pkg/controller/tokenrequestor"
)

var _ = Describe("Add", func() {
	Describe("#AddToManager", func() {
		var (
			mgr           manager.Manager
			targetCluster cluster.Cluster
			r             *Reconciler
		)

		BeforeEach(func() {
			var err error
			mgr, err = manager.New(&rest.Config{Host: "https://example.com"}, manager.Options{
				Controller: runtimeconfig.Controller{
					SkipNameValidation: ptr.To(true),
				},
			})
			Expect(err).NotTo(HaveOccurred())
			caFile := filepath.Join(GinkgoT().TempDir(), "ca-bundle.crt")
			Expect(os.WriteFile(caFile, []byte(testCA), 0o600)).To(Succeed())
			targetCluster, err = cluster.New(&rest.Config{Host: "https://example.com", CAFile: caFile})
			Expect(err).NotTo(HaveOccurred())
			r = &Reconciler{
				SourceClient: fakeclient.NewClientBuilder().WithScheme(scheme.Scheme).Build(),
				TargetClient: fakeclient.NewClientBuilder().WithScheme(scheme.Scheme).Build(),
			}
		})

		It("should use the CA file of the target cluster if no CA data is set", func() {
			Expect(r.AddToManager(mgr, targetCluster, targetCluster)).To(Succeed())
			Expect(r.CAFile).To(MatchRegexp("ca-bundle\\.crt$"))
		})

		It("should prefer the explicitly set CA data over the CA file", func() {
			r.CAData = []byte("ca")
			Expect(r.AddToManager(mgr, targetCluster, targetCluster)).To(Succeed())
			Expect(r.CAFile).To(BeEmpty())
			Expect(r.CAData).To(Equal([]byte("ca")))
		})
	})

	Describe("#SecretPredicate", func() {
		var (
			p      predicate.Predicate
			secret *corev1.Secret
		)

		BeforeEach(func() {
			p = (&Reconciler{}).SecretPredicate()
			secret = &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{"resources.gardener.cloud/purpose": "token-requestor"},
				},
			}
		})

		Describe("#Create", func() {
			It("should return false when object is not Secret", func() {
				Expect(p.Create(event.CreateEvent{Object: &corev1.ConfigMap{}})).To(BeFalse())
			})

			It("should return false when secret is not labeled as expected", func() {
				secret.Labels["resources.gardener.cloud/purpose"] = "foo"
				Expect(p.Create(event.CreateEvent{Object: secret})).To(BeFalse())
			})

			It("should return true when secret is labeled as expected", func() {
				Expect(p.Create(event.CreateEvent{Object: secret})).To(BeTrue())
			})

			It("should return true when secret is labeled with class but reconciler is responsible for all classes", func() {
				metav1.SetMetaDataLabel(&secret.ObjectMeta, "resources.gardener.cloud/class", "foo")
				Expect(p.Create(event.CreateEvent{Object: secret})).To(BeTrue())
			})

			It("should return true when secret is labeled with class that reconciler is responsible for", func() {
				p = (&Reconciler{Classes: []string{"foo"}}).SecretPredicate()
				metav1.SetMetaDataLabel(&secret.ObjectMeta, "resources.gardener.cloud/class", "foo")
				Expect(p.Create(event.CreateEvent{Object: secret})).To(BeTrue())
			})

			It("should return false when secret is labeled with class but reconciler is responsible for another one", func() {
				p = (&Reconciler{Classes: []string{"foo"}}).SecretPredicate()
				metav1.SetMetaDataLabel(&secret.ObjectMeta, "resources.gardener.cloud/class", "bar")
				Expect(p.Create(event.CreateEvent{Object: secret})).To(BeFalse())
			})
		})

		Describe("#Update", func() {
			It("should return false when object is not Secret", func() {
				Expect(p.Update(event.UpdateEvent{ObjectNew: &corev1.ConfigMap{}})).To(BeFalse())
			})

			It("should return false when secret is not labeled as expected", func() {
				secret.Labels["resources.gardener.cloud/purpose"] = "foo"
				Expect(p.Update(event.UpdateEvent{ObjectNew: secret})).To(BeFalse())
			})

			It("should return true when secret is no longer relevant because class changed", func() {
				p = (&Reconciler{Classes: []string{"foo"}}).SecretPredicate()
				oldSecret := secret.DeepCopy()
				metav1.SetMetaDataLabel(&oldSecret.ObjectMeta, "resources.gardener.cloud/class", "foo")
				metav1.SetMetaDataLabel(&secret.ObjectMeta, "resources.gardener.cloud/class", "bar")
				Expect(p.Update(event.UpdateEvent{ObjectNew: secret, ObjectOld: oldSecret})).To(BeTrue())
			})

			It("should return true when secret is labeled as expected", func() {
				Expect(p.Update(event.UpdateEvent{ObjectNew: secret})).To(BeTrue())
			})

			It("should return true when secret is labeled with class but reconciler is responsible for all classes", func() {
				metav1.SetMetaDataLabel(&secret.ObjectMeta, "resources.gardener.cloud/class", "foo")
				Expect(p.Update(event.UpdateEvent{ObjectNew: secret})).To(BeTrue())
			})

			It("should return true when secret was not relevant but purpose changed", func() {
				oldSecret := secret.DeepCopy()
				secret.Labels["resources.gardener.cloud/purpose"] = "foo"
				Expect(p.Update(event.UpdateEvent{ObjectNew: secret, ObjectOld: oldSecret})).To(BeTrue())
			})

			It("should return true when secret was not relevant but class changed", func() {
				p = (&Reconciler{Classes: []string{"foo"}}).SecretPredicate()
				oldSecret := secret.DeepCopy()
				metav1.SetMetaDataLabel(&oldSecret.ObjectMeta, "resources.gardener.cloud/class", "bar")
				metav1.SetMetaDataLabel(&secret.ObjectMeta, "resources.gardener.cloud/class", "foo")
				Expect(p.Update(event.UpdateEvent{ObjectNew: secret, ObjectOld: oldSecret})).To(BeTrue())
			})
		})

		Describe("#Delete", func() {
			It("should return false when object is not Secret", func() {
				Expect(p.Delete(event.DeleteEvent{Object: &corev1.ConfigMap{}})).To(BeFalse())
			})

			It("should return false when secret is not labeled as expected", func() {
				secret.Labels["resources.gardener.cloud/purpose"] = "foo"
				Expect(p.Delete(event.DeleteEvent{Object: secret})).To(BeFalse())
			})

			It("should return true when secret is labeled as expected", func() {
				Expect(p.Delete(event.DeleteEvent{Object: secret})).To(BeTrue())
			})

			It("should return true when secret is labeled with class but reconciler is responsible for all classes", func() {
				metav1.SetMetaDataLabel(&secret.ObjectMeta, "resources.gardener.cloud/class", "foo")
				Expect(p.Delete(event.DeleteEvent{Object: secret})).To(BeTrue())
			})

			It("should return true when secret is labeled with class that reconciler is responsible for", func() {
				p = (&Reconciler{Classes: []string{"foo"}}).SecretPredicate()
				metav1.SetMetaDataLabel(&secret.ObjectMeta, "resources.gardener.cloud/class", "foo")
				Expect(p.Delete(event.DeleteEvent{Object: secret})).To(BeTrue())
			})

			It("should return false when secret is labeled with class but reconciler is responsible for another one", func() {
				p = (&Reconciler{Classes: []string{"foo"}}).SecretPredicate()
				metav1.SetMetaDataLabel(&secret.ObjectMeta, "resources.gardener.cloud/class", "bar")
				Expect(p.Create(event.CreateEvent{Object: secret})).To(BeFalse())
			})
		})

		Describe("#Generic", func() {
			It("should return false", func() {
				Expect(p.Generic(event.GenericEvent{})).To(BeFalse())
			})
		})
	})
})

// testCA is a self-signed CA certificate for testing the CA file handling.
const testCA = `-----BEGIN CERTIFICATE-----
MIIBdDCCARmgAwIBAgIBATAKBggqhkjOPQQDAjAhMR8wHQYDVQQDExZ0b2tlbnJl
cXVlc3Rvci10ZXN0LWNhMB4XDTI2MTIwMjA3MjIxMloXDTM2MTEyOTA4MjIxMlow
ITEfMB0GA1UEAxMWdG9rZW5yZXF1ZXN0b3ItdGVzdC1jYTBZMBMGByqGSM49AgEG
CCqGSM49AwEHA0IABKJ301nHB4WjJDIdWRY3vpeqnLe5PL8AdjsyaOXSREOuuNDa
2BEwYfnkoOKu0JQJbNEXeqz17X9MahKqICZkae2jQjBAMA4GA1UdDwEB/wQEAwIC
BDAPBgNVHRMBAf8EBTADAQH/MB0GA1UdDgQWBBQxyEXx55SigVDRIgp5fgKvbRJE
nDAKBggqhkjOPQQDAgNJADBGAiEAzXUSiXMkXsCmsve9kU7Mmkrsrmphr/24Mxj2
G+d8aE8CIQC2X/T3urOmDZF0A1d9dTSK5G4dYvPtpenuy9zmlr5peQ==
-----END CERTIFICATE-----
`
