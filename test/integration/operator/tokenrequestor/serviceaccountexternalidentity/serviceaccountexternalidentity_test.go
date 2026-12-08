// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package serviceaccountexternalidentity_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("ServiceAccountExternalIdentity controller tests", func() {
	var (
		serviceAccountExternalIdentity *operatorv1alpha1.ServiceAccountExternalIdentity
		serviceAccount                 *corev1.ServiceAccount
		secret                         *corev1.Secret
	)

	BeforeEach(func() {
		serviceAccountExternalIdentity = &operatorv1alpha1.ServiceAccountExternalIdentity{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "test-",
				Namespace:    testNamespace.Name,
			},
			Spec: operatorv1alpha1.ServiceAccountExternalIdentitySpec{
				Audiences: []string{"audience-1"},
				TargetSystem: securityv1alpha1.TargetSystem{
					Type:           "provider",
					ProviderConfig: &runtime.RawExtension{Raw: []byte(`{"foo":"bar"}`)},
				},
			},
		}
	})

	JustBeforeEach(func() {
		Expect(testClient.Create(ctx, serviceAccountExternalIdentity)).To(Succeed())
		log.Info("Created ServiceAccountExternalIdentity", "serviceAccountExternalIdentity", client.ObjectKeyFromObject(serviceAccountExternalIdentity))

		DeferCleanup(func() {
			Expect(testClient.Delete(ctx, serviceAccountExternalIdentity)).To(Or(Succeed(), BeNotFoundError()))
		})

		serviceAccount = &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "service-account-external-identity-" + serviceAccountExternalIdentity.Name, Namespace: testNamespace.Name}}
		secret = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "service-account-external-identity-" + serviceAccountExternalIdentity.Name, Namespace: testNamespace.Name}}
	})

	// expectTokenValidFor verifies the token in the Secret via a `TokenReview` against the kube-apiserver, i.e., it is
	// authenticated for the given audience as the dedicated ServiceAccount.
	expectTokenValidFor := func(g Gomega, audience string) {
		g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
		g.Expect(secret.Data).To(HaveKey("token"))

		tokenReview := &authenticationv1.TokenReview{Spec: authenticationv1.TokenReviewSpec{Token: string(secret.Data["token"]), Audiences: []string{audience}}}
		g.Expect(testClient.Create(ctx, tokenReview)).To(Succeed())
		g.Expect(tokenReview.Status.Authenticated).To(BeTrue())
		g.Expect(tokenReview.Status.User.Username).To(Equal("system:serviceaccount:" + testNamespace.Name + ":" + serviceAccount.Name))
	}

	// stableToken waits until a valid token was written and did not change for a while. Concurrent initial
	// reconciliations might request more than one token before the renewal is scheduled.
	stableToken := func() string {
		Eventually(func(g Gomega) {
			expectTokenValidFor(g, "audience-1")
		}).Should(Succeed())

		var token string
		Eventually(func(g Gomega) {
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
			token = string(secret.Data["token"])
			g.Consistently(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
				g.Expect(string(secret.Data["token"])).To(Equal(token))
			}).WithTimeout(500 * time.Millisecond).Should(Succeed())
		}).Should(Succeed())

		return token
	}

	It("should create the ServiceAccount and the Secret with a valid token", func() {
		Eventually(func(g Gomega) {
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(serviceAccount), serviceAccount)).To(Succeed())
			g.Expect(metav1.IsControlledBy(serviceAccount, serviceAccountExternalIdentity)).To(BeTrue())
			g.Expect(serviceAccount.AutomountServiceAccountToken).To(PointTo(BeFalse()))
		}).Should(Succeed())

		Eventually(func(g Gomega) {
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(serviceAccountExternalIdentity), serviceAccountExternalIdentity)).To(Succeed())
			g.Expect(serviceAccountExternalIdentity.Status.ServiceAccountName).To(Equal(serviceAccount.Name))
		}).Should(Succeed())

		Eventually(func(g Gomega) {
			expectTokenValidFor(g, "audience-1")
			g.Expect(metav1.IsControlledBy(secret, serviceAccountExternalIdentity)).To(BeTrue())
			g.Expect(secret.Labels).To(Equal(map[string]string{
				"operator.gardener.cloud/purpose":                                 "service-account-external-identity-token-requestor",
				"serviceaccountexternalidentity.operator.gardener.cloud/provider": "provider",
				"security.gardener.cloud/purpose":                                 "workload-identity-token-requestor",
				"workloadidentity.security.gardener.cloud/provider":               "provider",
			}))
			g.Expect(secret.Annotations).To(HaveKey("serviceaccountexternalidentity.operator.gardener.cloud/token-renew-timestamp"))
			g.Expect(secret.Annotations).To(HaveKeyWithValue("serviceaccountexternalidentity.operator.gardener.cloud/name", serviceAccountExternalIdentity.Name))
			g.Expect(secret.Annotations).To(HaveKeyWithValue("serviceaccountexternalidentity.operator.gardener.cloud/namespace", testNamespace.Name))
			g.Expect(secret.Data).To(HaveKeyWithValue("config", []byte(`{"foo":"bar"}`)))
		}).Should(Succeed())
	})

	It("should request a new token when the audiences change", func() {
		Eventually(func(g Gomega) {
			expectTokenValidFor(g, "audience-1")
		}).Should(Succeed())

		patch := client.MergeFrom(serviceAccountExternalIdentity.DeepCopy())
		serviceAccountExternalIdentity.Spec.Audiences = []string{"audience-2"}
		Expect(testClient.Patch(ctx, serviceAccountExternalIdentity, patch)).To(Succeed())

		Eventually(func(g Gomega) {
			expectTokenValidFor(g, "audience-2")
		}).Should(Succeed())
	})

	It("should recreate the Secret when it is deleted", func() {
		Eventually(func(g Gomega) {
			expectTokenValidFor(g, "audience-1")
		}).Should(Succeed())

		Expect(testClient.Delete(ctx, secret)).To(Succeed())

		Eventually(func(g Gomega) {
			expectTokenValidFor(g, "audience-1")
		}).Should(Succeed())
	})

	It("should renew the token when the renewal is due", func() {
		token := stableToken()

		fakeClock.Step(2 * time.Second)

		Eventually(func(g Gomega) {
			expectTokenValidFor(g, "audience-1")
			g.Expect(string(secret.Data["token"])).NotTo(Equal(token))
		}).Should(Succeed())
	})

	It("should renew the token while the ServiceAccountExternalIdentity is in deletion but still protected by a finalizer", func() {
		stableToken()

		By("Add finalizer and delete ServiceAccountExternalIdentity")
		patch := client.MergeFrom(serviceAccountExternalIdentity.DeepCopy())
		serviceAccountExternalIdentity.Finalizers = append(serviceAccountExternalIdentity.Finalizers, "test.gardener.cloud/protection")
		Expect(testClient.Patch(ctx, serviceAccountExternalIdentity, patch)).To(Succeed())
		Expect(testClient.Delete(ctx, serviceAccountExternalIdentity)).To(Succeed())
		DeferCleanup(func() {
			patch := client.MergeFrom(serviceAccountExternalIdentity.DeepCopy())
			serviceAccountExternalIdentity.Finalizers = nil
			Expect(client.IgnoreNotFound(testClient.Patch(ctx, serviceAccountExternalIdentity, patch))).To(Succeed())
		})

		token := stableToken()
		fakeClock.Step(2 * time.Second)

		Eventually(func(g Gomega) {
			expectTokenValidFor(g, "audience-1")
			g.Expect(string(secret.Data["token"])).NotTo(Equal(token))
		}).Should(Succeed())
	})

	It("should remove the config when the provider config is removed", func() {
		Eventually(func(g Gomega) {
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
			g.Expect(secret.Data).To(HaveKey("config"))
		}).Should(Succeed())

		patch := client.MergeFrom(serviceAccountExternalIdentity.DeepCopy())
		serviceAccountExternalIdentity.Spec.TargetSystem.ProviderConfig = nil
		Expect(testClient.Patch(ctx, serviceAccountExternalIdentity, patch)).To(Succeed())

		Eventually(func(g Gomega) {
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
			g.Expect(secret.Data).NotTo(HaveKey("config"))
			g.Expect(secret.Data).To(HaveKey("token"))
		}).Should(Succeed())
	})

	It("should write the token to referencing Secrets", func() {
		referencingSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "etcd-backup",
				Namespace: testNamespace.Name,
				Labels:    map[string]string{"operator.gardener.cloud/purpose": "service-account-external-identity-token-requestor"},
				Annotations: map[string]string{
					"serviceaccountexternalidentity.operator.gardener.cloud/name":      serviceAccountExternalIdentity.Name,
					"serviceaccountexternalidentity.operator.gardener.cloud/namespace": testNamespace.Name,
				},
			},
			Data: map[string][]byte{"config": []byte("config")},
		}
		Expect(testClient.Create(ctx, referencingSecret)).To(Succeed())
		DeferCleanup(func() {
			Expect(testClient.Delete(ctx, referencingSecret)).To(Or(Succeed(), BeNotFoundError()))
		})

		By("Create Secret with another name which must not receive the token")
		otherSecret := referencingSecret.DeepCopy()
		otherSecret.Name = "other-secret"
		otherSecret.ResourceVersion = ""
		Expect(testClient.Create(ctx, otherSecret)).To(Succeed())
		DeferCleanup(func() {
			Expect(testClient.Delete(ctx, otherSecret)).To(Or(Succeed(), BeNotFoundError()))
		})

		Eventually(func(g Gomega) {
			expectTokenValidFor(g, "audience-1")
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(referencingSecret), referencingSecret)).To(Succeed())
			g.Expect(referencingSecret.Data).To(HaveKeyWithValue("token", secret.Data["token"]))
			g.Expect(referencingSecret.Data).To(HaveKeyWithValue("config", []byte("config")))
		}).Should(Succeed())

		By("Renew token")
		fakeClock.Step(2 * time.Second)

		Eventually(func(g Gomega) {
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(referencingSecret), referencingSecret)).To(Succeed())
			g.Expect(referencingSecret.Data).To(HaveKeyWithValue("token", secret.Data["token"]))
		}).Should(Succeed())

		Expect(testClient.Get(ctx, client.ObjectKeyFromObject(otherSecret), otherSecret)).To(Succeed())
		Expect(otherSecret.Data).NotTo(HaveKey("token"))

		By("Add audience accepted by the kube-apiserver")
		token := stableToken()
		patch := client.MergeFrom(serviceAccountExternalIdentity.DeepCopy())
		serviceAccountExternalIdentity.Spec.Audiences = append(serviceAccountExternalIdentity.Spec.Audiences, "runtime-cluster")
		Expect(testClient.Patch(ctx, serviceAccountExternalIdentity, patch)).To(Succeed())
		fakeClock.Step(2 * time.Second)

		// The already provided token is kept, but no new token is provided.
		Consistently(func(g Gomega) {
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
			g.Expect(string(secret.Data["token"])).To(Equal(token))
			g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(referencingSecret), referencingSecret)).To(Succeed())
			g.Expect(string(referencingSecret.Data["token"])).To(Equal(token))
		}).Should(Succeed())
	})

	When("no provider config is set", func() {
		BeforeEach(func() {
			serviceAccountExternalIdentity.Spec.TargetSystem.ProviderConfig = nil
		})

		It("should write the token", func() {
			Eventually(func(g Gomega) {
				expectTokenValidFor(g, "audience-1")
				g.Expect(secret.Data).NotTo(HaveKey("config"))
			}).Should(Succeed())
		})
	})

	When("an audience is accepted by the kube-apiserver", func() {
		BeforeEach(func() {
			serviceAccountExternalIdentity.Spec.Audiences = []string{"audience-1", "runtime-cluster"}
		})

		It("should not request a token", func() {
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
			}).Should(Succeed())

			Consistently(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
				g.Expect(secret.Data).NotTo(HaveKey("token"))
			}).Should(Succeed())
		})
	})

	When("the Secret already exists", func() {
		BeforeEach(func() {
			serviceAccountExternalIdentity.GenerateName = ""
			serviceAccountExternalIdentity.Name = "pre-existing-secret"

			existingSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "service-account-external-identity-pre-existing-secret", Namespace: testNamespace.Name},
				Data:       map[string][]byte{"foo": []byte("bar")},
			}
			Expect(testClient.Create(ctx, existingSecret)).To(Succeed())
			DeferCleanup(func() {
				Expect(testClient.Delete(ctx, existingSecret)).To(Or(Succeed(), BeNotFoundError()))
			})
		})

		It("should not take it over", func() {
			Consistently(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
				g.Expect(secret.OwnerReferences).To(BeEmpty())
				g.Expect(secret.Data).To(Equal(map[string][]byte{"foo": []byte("bar")}))
			}).Should(Succeed())
		})
	})

	When("the ServiceAccount already exists", func() {
		BeforeEach(func() {
			serviceAccountExternalIdentity.GenerateName = ""
			serviceAccountExternalIdentity.Name = "pre-existing"

			existingServiceAccount := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "service-account-external-identity-pre-existing", Namespace: testNamespace.Name}}
			Expect(testClient.Create(ctx, existingServiceAccount)).To(Succeed())
			DeferCleanup(func() {
				Expect(testClient.Delete(ctx, existingServiceAccount)).To(Or(Succeed(), BeNotFoundError()))
			})
		})

		It("should not take it over", func() {
			Consistently(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(serviceAccount), serviceAccount)).To(Succeed())
				g.Expect(serviceAccount.OwnerReferences).To(BeEmpty())
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(BeNotFoundError())
			}).Should(Succeed())
		})
	})
})
