// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardener_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/gardener/gardener/pkg/utils/gardener"
)

var _ = Describe("ServiceAccount", func() {
	Describe("#ExtensionShootServiceAccountName", func() {
		It("should return the correct name", func() {
			Expect(ExtensionShootServiceAccountName("myshoot", "my-ci")).To(Equal("extension-shoot--myshoot--my-ci"))
		})
	})

	Describe("#ParseExtensionShootServiceAccountName", func() {
		It("should parse a valid name", func() {
			shootName, controllerInstallationName, ok := ParseExtensionShootServiceAccountName("extension-shoot--myshoot--my-ci")
			Expect(ok).To(BeTrue())
			Expect(shootName).To(Equal("myshoot"))
			Expect(controllerInstallationName).To(Equal("my-ci"))
		})

		It("should parse a controller installation name containing single hyphens", func() {
			shootName, controllerInstallationName, ok := ParseExtensionShootServiceAccountName("extension-shoot--myshoot--provider-aws-abc12")
			Expect(ok).To(BeTrue())
			Expect(shootName).To(Equal("myshoot"))
			Expect(controllerInstallationName).To(Equal("provider-aws-abc12"))
		})

		It("should return false for a name without the prefix", func() {
			_, _, ok := ParseExtensionShootServiceAccountName("some-other-sa")
			Expect(ok).To(BeFalse())
		})

		It("should return false for a name with the prefix but no second --", func() {
			_, _, ok := ParseExtensionShootServiceAccountName("extension-shoot--malformed")
			Expect(ok).To(BeFalse())
		})

		It("should return false for a name with empty shoot name", func() {
			_, _, ok := ParseExtensionShootServiceAccountName("extension-shoot----my-ci")
			Expect(ok).To(BeFalse())
		})

		It("should return false for a name with empty controller installation name", func() {
			_, _, ok := ParseExtensionShootServiceAccountName("extension-shoot--myshoot--")
			Expect(ok).To(BeFalse())
		})

		It("should return false for a default seed ServiceAccount whose controller installation name starts with extension-shoot-", func() {
			_, _, ok := ParseExtensionShootServiceAccountName("extension-extension-shoot-foo-abc12")
			Expect(ok).To(BeFalse())
		})
	})

	Describe("#ParseExtensionGardenServiceAccountName", func() {
		It("should parse a valid name", func() {
			controllerInstallationName, ok := ParseExtensionGardenServiceAccountName("extension-provider-aws-abc12")
			Expect(ok).To(BeTrue())
			Expect(controllerInstallationName).To(Equal("provider-aws-abc12"))
		})

		It("should return false for a name without the prefix", func() {
			_, ok := ParseExtensionGardenServiceAccountName("some-other-sa")
			Expect(ok).To(BeFalse())
		})

		It("should return false for an empty controller installation name", func() {
			_, ok := ParseExtensionGardenServiceAccountName("extension-")
			Expect(ok).To(BeFalse())
		})

		It("should return false for a self-hosted shoot extension ServiceAccount name", func() {
			_, ok := ParseExtensionGardenServiceAccountName("extension-shoot--myshoot--my-ci")
			Expect(ok).To(BeFalse())
		})

		It("should parse a name whose controller installation name starts with extension-shoot-", func() {
			controllerInstallationName, ok := ParseExtensionGardenServiceAccountName("extension-extension-shoot-foo-abc12")
			Expect(ok).To(BeTrue())
			Expect(controllerInstallationName).To(Equal("extension-shoot-foo-abc12"))
		})
	})

	Describe("#CustomPermissionGardenServiceAccountName", func() {
		It("should return the correct name", func() {
			Expect(CustomPermissionGardenServiceAccountName("my-custom-component", "provider-aws-abc12")).To(Equal("my-custom-component--extension-provider-aws-abc12"))
		})
	})

	Describe("#ParseCustomPermissionGardenServiceAccountName", func() {
		It("should parse a valid name", func() {
			name, controllerInstallationName, ok := ParseCustomPermissionGardenServiceAccountName("my-custom-component--extension-provider-aws-abc12")
			Expect(ok).To(BeTrue())
			Expect(name).To(Equal("my-custom-component"))
			Expect(controllerInstallationName).To(Equal("provider-aws-abc12"))
		})

		It("should split on the last separator when the operator-chosen name contains it", func() {
			name, controllerInstallationName, ok := ParseCustomPermissionGardenServiceAccountName("foo--extension-bar--extension-provider-aws-abc12")
			Expect(ok).To(BeTrue())
			Expect(name).To(Equal("foo--extension-bar"))
			Expect(controllerInstallationName).To(Equal("provider-aws-abc12"))
		})

		It("should return false for a name without the suffix", func() {
			_, _, ok := ParseCustomPermissionGardenServiceAccountName("my-custom-component")
			Expect(ok).To(BeFalse())
		})

		It("should return false for an empty controller installation name", func() {
			_, _, ok := ParseCustomPermissionGardenServiceAccountName("my-custom-component--extension-")
			Expect(ok).To(BeFalse())
		})

		It("should return false for an empty operator-chosen name", func() {
			_, _, ok := ParseCustomPermissionGardenServiceAccountName("--extension-provider-aws-abc12")
			Expect(ok).To(BeFalse())
		})
	})
})
