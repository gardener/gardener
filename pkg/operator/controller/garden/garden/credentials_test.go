// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package garden

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	operatorclient "github.com/gardener/gardener/pkg/operator/client"
)

var _ = Describe("Credentials", func() {
	Describe("#credentialsSecretName", func() {
		var (
			ctx        = context.Background()
			fakeClient client.Client

			serviceAccountExternalIdentityRef *autoscalingv1.CrossVersionObjectReference
			serviceAccountExternalIdentity    *operatorv1alpha1.ServiceAccountExternalIdentity
			secret                            *corev1.Secret
		)

		BeforeEach(func() {
			fakeClient = fakeclient.NewClientBuilder().WithScheme(operatorclient.RuntimeScheme).Build()

			serviceAccountExternalIdentityRef = &autoscalingv1.CrossVersionObjectReference{APIVersion: "operator.gardener.cloud/v1alpha1", Kind: "ServiceAccountExternalIdentity", Name: "backup"}
			serviceAccountExternalIdentity = &operatorv1alpha1.ServiceAccountExternalIdentity{ObjectMeta: metav1.ObjectMeta{Name: "backup", Namespace: "garden", UID: "1234"}}
			secret = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "service-account-external-identity-backup", Namespace: "garden"}}
		})

		It("should return the name of a referenced Secret", func() {
			Expect(credentialsSecretName(ctx, fakeClient, "garden", nil, &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "foo"})).To(Equal("foo"))
		})

		It("should return the name of the Secret referenced via the deprecated secretRef", func() {
			Expect(credentialsSecretName(ctx, fakeClient, "garden", &corev1.LocalObjectReference{Name: "foo"}, nil)).To(Equal("foo"))
		})

		It("should return the name of the Secret controlled by the ServiceAccountExternalIdentity", func() {
			Expect(fakeClient.Create(ctx, serviceAccountExternalIdentity)).To(Succeed())
			secret.OwnerReferences = []metav1.OwnerReference{{APIVersion: "operator.gardener.cloud/v1alpha1", Kind: "ServiceAccountExternalIdentity", Name: "backup", UID: serviceAccountExternalIdentity.UID, Controller: new(true)}}
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			Expect(credentialsSecretName(ctx, fakeClient, "garden", nil, serviceAccountExternalIdentityRef)).To(Equal("service-account-external-identity-backup"))
		})

		It("should fail if the Secret is not controlled by the ServiceAccountExternalIdentity", func() {
			Expect(fakeClient.Create(ctx, serviceAccountExternalIdentity)).To(Succeed())
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			_, err := credentialsSecretName(ctx, fakeClient, "garden", nil, serviceAccountExternalIdentityRef)
			Expect(err).To(MatchError("secret garden/service-account-external-identity-backup is not controlled by ServiceAccountExternalIdentity garden/backup"))
		})

		It("should fail if the ServiceAccountExternalIdentity does not exist", func() {
			_, err := credentialsSecretName(ctx, fakeClient, "garden", nil, serviceAccountExternalIdentityRef)
			Expect(err).To(MatchError(ContainSubstring("failed reading ServiceAccountExternalIdentity garden/backup")))
		})

		It("should fail if the Secret does not exist", func() {
			Expect(fakeClient.Create(ctx, serviceAccountExternalIdentity)).To(Succeed())

			_, err := credentialsSecretName(ctx, fakeClient, "garden", nil, serviceAccountExternalIdentityRef)
			Expect(err).To(MatchError(ContainSubstring("failed reading Secret garden/service-account-external-identity-backup")))
		})
	})
})
