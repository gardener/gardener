// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package workloadidentity_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	. "github.com/gardener/gardener/pkg/utils/workloadidentity"
)

var _ = Describe("Detect", func() {
	DescribeTable("#IsWorkloadIdentitySecret",
		func(labels map[string]string, expected bool) {
			Expect(IsWorkloadIdentitySecret(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Labels: labels}})).To(Equal(expected))
		},

		Entry("no labels", nil, false),
		Entry("unrelated labels", map[string]string{"foo": "bar"}, false),
		Entry("WorkloadIdentity Secret", map[string]string{"security.gardener.cloud/purpose": "workload-identity-token-requestor"}, true),
		Entry("ServiceAccountExternalIdentity Secret", map[string]string{"operator.gardener.cloud/purpose": "service-account-external-identity-token-requestor"}, true),
		Entry("other purpose", map[string]string{"security.gardener.cloud/purpose": "foo", "operator.gardener.cloud/purpose": "bar"}, false),
	)

	DescribeTable("#ProviderType",
		func(labels map[string]string, expected string) {
			Expect(ProviderType(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Labels: labels}})).To(Equal(expected))
		},

		Entry("no labels", nil, ""),
		Entry("WorkloadIdentity Secret", map[string]string{"workloadidentity.security.gardener.cloud/provider": "aws"}, "aws"),
		Entry("ServiceAccountExternalIdentity Secret", map[string]string{"serviceaccountexternalidentity.operator.gardener.cloud/provider": "gcp"}, "gcp"),
		Entry("both labels", map[string]string{"workloadidentity.security.gardener.cloud/provider": "aws", "serviceaccountexternalidentity.operator.gardener.cloud/provider": "aws"}, "aws"),
	)
})
