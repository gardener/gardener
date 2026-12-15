// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardener_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	rbacv1 "k8s.io/api/rbac/v1"

	. "github.com/gardener/gardener/pkg/utils/gardener"
)

var _ = Describe("ServiceAccount", func() {
	DescribeTable("#IsServiceAccountSubject", func(subject rbacv1.Subject, expected bool) {
		Expect(IsServiceAccountSubject(subject)).To(Equal(expected))
	},
		Entry("ServiceAccount", rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "controller"}, true),
		Entry("ServiceAccount with wrong API group", rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, APIGroup: rbacv1.GroupName, Name: "controller"}, false),
		Entry("ServiceAccount username", rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "system:serviceaccount:garden-demo:controller"}, true),
		Entry("ServiceAccount username with wrong API group", rbacv1.Subject{Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-demo:controller"}, false),
		Entry("malformed ServiceAccount username", rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "system:serviceaccount:garden-demo"}, false),
		Entry("ServiceAccount username with extra segment", rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "system:serviceaccount:garden-demo:controller:extra"}, false),
		Entry("human", rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "alice"}, false),
		Entry("group", rbacv1.Subject{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: "developers"}, false),
		Entry("all ServiceAccounts group", rbacv1.Subject{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: "system:serviceaccounts"}, false),
		Entry("namespace ServiceAccounts group", rbacv1.Subject{Kind: rbacv1.GroupKind, APIGroup: rbacv1.GroupName, Name: "system:serviceaccounts:garden-demo"}, false),
		Entry("empty subject", rbacv1.Subject{}, false),
	)

	Describe("#ExtensionShootServiceAccountName", func() {
		It("should return the correct name", func() {
			Expect(ExtensionShootServiceAccountName("myshoot", "my-ci")).To(Equal("extension-shoot--myshoot--my-ci"))
		})
	})

	Describe("#ParseExtensionShootServiceAccountName", func() {
		It("should parse a valid name", func() {
			shootName, ok := ParseExtensionShootServiceAccountName("extension-shoot--myshoot--my-ci")
			Expect(ok).To(BeTrue())
			Expect(shootName).To(Equal("myshoot"))
		})

		It("should return false for a name without the prefix", func() {
			_, ok := ParseExtensionShootServiceAccountName("some-other-sa")
			Expect(ok).To(BeFalse())
		})

		It("should return false for a name with the prefix but no second --", func() {
			_, ok := ParseExtensionShootServiceAccountName("extension-shoot--malformed")
			Expect(ok).To(BeFalse())
		})

		It("should return false for a name with empty shoot name", func() {
			_, ok := ParseExtensionShootServiceAccountName("extension-shoot----my-ci")
			Expect(ok).To(BeFalse())
		})
	})
})
