// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package local_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	. "github.com/gardener/gardener/pkg/provider-local/local"
	"github.com/gardener/gardener/pkg/utils/workloadidentity"
)

var _ = Describe("Credentials", func() {
	Describe("#ValidateCredentials", func() {
		var (
			ctx         context.Context
			fakeClient  client.Client
			tokenIssuer workloadidentity.TokenIssuer

			secretRef corev1.SecretReference
			secret    *corev1.Secret
		)

		BeforeEach(func() {
			ctx = context.Background()
			fakeClient = fakeclient.NewClientBuilder().Build()

			rsaPrivateKey, err := rsa.GenerateKey(rand.Reader, 2048)
			Expect(err).NotTo(HaveOccurred())
			tokenIssuer, err = workloadidentity.NewTokenIssuer(rsaPrivateKey, "https://issuer.local.gardener.cloud", 600, 86400)
			Expect(err).NotTo(HaveOccurred())

			secretRef = corev1.SecretReference{Name: "credentials", Namespace: "garden"}
			secret = &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "credentials",
					Namespace: "garden",
					Labels:    map[string]string{"security.gardener.cloud/purpose": "workload-identity-token-requestor"},
				},
				Data: map[string][]byte{},
			}
		})

		issueToken := func(audiences []string) []byte {
			token, _, err := tokenIssuer.IssueToken("system:serviceaccount:garden:foo", audiences, 3600)
			Expect(err).NotTo(HaveOccurred())
			return []byte(token)
		}

		It("should fail if the secret does not exist", func() {
			Expect(ValidateCredentials(ctx, fakeClient, secretRef, time.Now())).To(MatchError(ContainSubstring("failed reading credentials secret garden/credentials")))
		})

		It("should succeed for static credentials", func() {
			secret.Labels = nil
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			Expect(ValidateCredentials(ctx, fakeClient, secretRef, time.Now())).To(Succeed())
		})

		It("should succeed for a valid token in a ServiceAccountExternalIdentity Secret", func() {
			secret.Labels = map[string]string{"operator.gardener.cloud/purpose": "service-account-external-identity-token-requestor"}
			secret.Data["token"] = issueToken([]string{"provider-local"})
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			Expect(ValidateCredentials(ctx, fakeClient, secretRef, time.Now())).To(Succeed())
		})

		It("should fail if the token is missing in a ServiceAccountExternalIdentity Secret", func() {
			secret.Labels = map[string]string{"operator.gardener.cloud/purpose": "service-account-external-identity-token-requestor"}
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			Expect(ValidateCredentials(ctx, fakeClient, secretRef, time.Now())).To(MatchError(ContainSubstring("does not contain a token yet")))
		})

		It("should succeed for a valid token", func() {
			secret.Data["token"] = issueToken([]string{"other", "provider-local"})
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			Expect(ValidateCredentials(ctx, fakeClient, secretRef, time.Now())).To(Succeed())
		})

		It("should fail if the token is missing", func() {
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			Expect(ValidateCredentials(ctx, fakeClient, secretRef, time.Now())).To(MatchError(ContainSubstring("does not contain a token yet")))
		})

		It("should fail if the token cannot be parsed", func() {
			secret.Data["token"] = []byte("not-a-jwt")
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			Expect(ValidateCredentials(ctx, fakeClient, secretRef, time.Now())).To(MatchError(ContainSubstring("failed parsing token")))
		})

		It("should fail if the token is not intended for provider-local", func() {
			secret.Data["token"] = issueToken([]string{"other"})
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			Expect(ValidateCredentials(ctx, fakeClient, secretRef, time.Now())).To(MatchError(ContainSubstring(`is not intended for audience "provider-local"`)))
		})

		It("should fail if the token is expired", func() {
			secret.Data["token"] = issueToken([]string{"provider-local"})
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			Expect(ValidateCredentials(ctx, fakeClient, secretRef, time.Now().Add(2*time.Hour))).To(MatchError(ContainSubstring("is expired")))
		})
	})
})
