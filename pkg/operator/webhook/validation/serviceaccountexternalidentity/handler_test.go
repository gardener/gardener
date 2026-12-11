// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package serviceaccountexternalidentity_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	operatorclient "github.com/gardener/gardener/pkg/operator/client"
	. "github.com/gardener/gardener/pkg/operator/webhook/validation/serviceaccountexternalidentity"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Handler", func() {
	var (
		ctx        context.Context
		fakeClient client.Client
		handler    *Handler

		serviceAccountExternalIdentity *operatorv1alpha1.ServiceAccountExternalIdentity
	)

	BeforeEach(func() {
		ctx = context.Background()
		fakeClient = fakeclient.NewClientBuilder().WithScheme(operatorclient.RuntimeScheme).Build()
		handler = &Handler{APIReader: fakeClient}

		serviceAccountExternalIdentity = &operatorv1alpha1.ServiceAccountExternalIdentity{
			ObjectMeta: metav1.ObjectMeta{Name: "foo", Namespace: "garden"},
			Spec: operatorv1alpha1.ServiceAccountExternalIdentitySpec{
				Audiences:    []string{"some-audience"},
				TargetSystem: securityv1alpha1.TargetSystem{Type: "provider"},
			},
		}
	})

	Describe("#ValidateCreate", func() {
		It("should allow a valid object", func() {
			Expect(handler.ValidateCreate(ctx, serviceAccountExternalIdentity)).Error().NotTo(HaveOccurred())
		})

		It("should forbid creation if the ServiceAccount already exists", func() {
			Expect(fakeClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "service-account-external-identity-foo", Namespace: "garden"}})).To(Succeed())

			_, err := handler.ValidateCreate(ctx, serviceAccountExternalIdentity)
			Expect(err).To(BeForbiddenError())
			Expect(err).To(MatchError(ContainSubstring("ServiceAccount garden/service-account-external-identity-foo already exists")))
		})

		It("should forbid creation if the Secret already exists", func() {
			Expect(fakeClient.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "service-account-external-identity-foo", Namespace: "garden"}})).To(Succeed())

			_, err := handler.ValidateCreate(ctx, serviceAccountExternalIdentity)
			Expect(err).To(BeForbiddenError())
			Expect(err).To(MatchError(ContainSubstring("Secret garden/service-account-external-identity-foo already exists")))
		})

		It("should allow creation if unrelated objects exist", func() {
			Expect(fakeClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "foo", Namespace: "garden"}})).To(Succeed())
			Expect(fakeClient.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "foo", Namespace: "garden"}})).To(Succeed())

			Expect(handler.ValidateCreate(ctx, serviceAccountExternalIdentity)).Error().NotTo(HaveOccurred())
		})
	})

	Describe("#ValidateUpdate", func() {
		It("should allow updating the audiences even if the ServiceAccount exists", func() {
			Expect(fakeClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "service-account-external-identity-foo", Namespace: "garden"}})).To(Succeed())

			newServiceAccountExternalIdentity := serviceAccountExternalIdentity.DeepCopy()
			newServiceAccountExternalIdentity.Spec.Audiences = []string{"other-audience"}

			Expect(handler.ValidateUpdate(ctx, serviceAccountExternalIdentity, newServiceAccountExternalIdentity)).Error().NotTo(HaveOccurred())
		})

		It("should forbid changing the target system type", func() {
			newServiceAccountExternalIdentity := serviceAccountExternalIdentity.DeepCopy()
			newServiceAccountExternalIdentity.Spec.TargetSystem.Type = "other-provider"

			_, err := handler.ValidateUpdate(ctx, serviceAccountExternalIdentity, newServiceAccountExternalIdentity)
			Expect(err).To(BeInvalidError())
			Expect(err).To(MatchError(ContainSubstring("spec.targetSystem.type")))
		})
	})

	Describe("#ValidateDelete", func() {
		It("should allow deletion", func() {
			Expect(handler.ValidateDelete(ctx, serviceAccountExternalIdentity)).Error().NotTo(HaveOccurred())
		})
	})
})
