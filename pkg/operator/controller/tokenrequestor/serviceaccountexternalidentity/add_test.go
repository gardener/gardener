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
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	. "github.com/gardener/gardener/pkg/operator/controller/tokenrequestor/serviceaccountexternalidentity"
)

var _ = Describe("Add", func() {
	Describe("#MapSecretToServiceAccountExternalIdentity", func() {
		var secret *corev1.Secret

		BeforeEach(func() {
			secret = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "etcd-backup", Namespace: "garden"}}
		})

		It("should map to the referenced ServiceAccountExternalIdentity", func() {
			secret.Annotations = map[string]string{
				"serviceaccountexternalidentity.operator.gardener.cloud/name":      "backup",
				"serviceaccountexternalidentity.operator.gardener.cloud/namespace": "garden",
			}

			Expect(MapSecretToServiceAccountExternalIdentity(context.Background(), secret)).To(ConsistOf(reconcile.Request{NamespacedName: types.NamespacedName{Name: "backup", Namespace: "garden"}}))
		})

		It("should not map if the name annotation is missing", func() {
			Expect(MapSecretToServiceAccountExternalIdentity(context.Background(), secret)).To(BeEmpty())
		})

		It("should not map to ServiceAccountExternalIdentities in other namespaces", func() {
			secret.Annotations = map[string]string{
				"serviceaccountexternalidentity.operator.gardener.cloud/name":      "backup",
				"serviceaccountexternalidentity.operator.gardener.cloud/namespace": "other",
			}

			Expect(MapSecretToServiceAccountExternalIdentity(context.Background(), secret)).To(BeEmpty())
		})
	})
})
