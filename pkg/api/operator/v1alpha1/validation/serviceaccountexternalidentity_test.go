// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation_test

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"

	. "github.com/gardener/gardener/pkg/api/operator/v1alpha1/validation"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
)

var _ = Describe("ServiceAccountExternalIdentity Validation Tests", func() {
	var serviceAccountExternalIdentity *operatorv1alpha1.ServiceAccountExternalIdentity

	BeforeEach(func() {
		serviceAccountExternalIdentity = &operatorv1alpha1.ServiceAccountExternalIdentity{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "foo",
				Namespace: "garden",
			},
			Spec: operatorv1alpha1.ServiceAccountExternalIdentitySpec{
				Audiences:    []string{"audience-1", "audience-2"},
				TargetSystem: securityv1alpha1.TargetSystem{Type: "provider"},
			},
		}
	})

	Describe("#ValidateServiceAccountExternalIdentity", func() {
		It("should allow a valid object", func() {
			Expect(ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity)).To(BeEmpty())
		})

		It("should forbid namespaces other than garden", func() {
			serviceAccountExternalIdentity.Namespace = "default"

			Expect(ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("metadata.namespace"),
				})),
			))
		})

		It("should require at least one audience", func() {
			serviceAccountExternalIdentity.Spec.Audiences = nil

			Expect(ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.audiences"),
				})),
			))
		})

		It("should forbid empty and duplicate audiences", func() {
			serviceAccountExternalIdentity.Spec.Audiences = []string{"audience-1", "", "audience-1"}

			Expect(ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.audiences[1]"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.audiences[2]"),
				})),
			))
		})

		It("should forbid names which are too long for the derived ServiceAccount and Secret names", func() {
			serviceAccountExternalIdentity.Name = strings.Repeat("a", 220)

			Expect(ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity)).To(ContainElement(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("metadata.name"),
					"Detail": ContainSubstring("must be no more than 253 characters"),
				})),
			))
		})

		It("should forbid names which result in too long sub claims", func() {
			serviceAccountExternalIdentity.Name = strings.Repeat("a", 193)

			Expect(ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("metadata.name"),
					"Detail": ContainSubstring("is too long (256), it is allowed to be no more than 255 characters"),
				})),
			))
		})

		It("should allow names of maximum length", func() {
			// 255 - len("system:serviceaccount:garden:service-account-external-identity-") = 192
			serviceAccountExternalIdentity.Name = strings.Repeat("a", 192)

			Expect(ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity)).To(BeEmpty())
		})

		It("should forbid target system types which are no valid label values", func() {
			serviceAccountExternalIdentity.Spec.TargetSystem.Type = "foo/bar"

			Expect(ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.targetSystem.type"),
				})),
			))
		})

		It("should require the target system type", func() {
			serviceAccountExternalIdentity.Spec.TargetSystem.Type = ""

			Expect(ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.targetSystem.type"),
				})),
			))
		})
	})

	Describe("#ValidateServiceAccountExternalIdentityUpdate", func() {
		var newServiceAccountExternalIdentity *operatorv1alpha1.ServiceAccountExternalIdentity

		BeforeEach(func() {
			newServiceAccountExternalIdentity = serviceAccountExternalIdentity.DeepCopy()
		})

		It("should allow changing the audiences", func() {
			newServiceAccountExternalIdentity.Spec.Audiences = []string{"audience-3"}

			Expect(ValidateServiceAccountExternalIdentityUpdate(serviceAccountExternalIdentity, newServiceAccountExternalIdentity)).To(BeEmpty())
		})

		It("should forbid changing the target system type", func() {
			newServiceAccountExternalIdentity.Spec.TargetSystem.Type = "other-provider"

			Expect(ValidateServiceAccountExternalIdentityUpdate(serviceAccountExternalIdentity, newServiceAccountExternalIdentity)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.targetSystem.type"),
				})),
			))
		})

		It("should validate the new object", func() {
			newServiceAccountExternalIdentity.Spec.Audiences = []string{""}

			Expect(ValidateServiceAccountExternalIdentityUpdate(serviceAccountExternalIdentity, newServiceAccountExternalIdentity)).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.audiences[0]"),
				})),
			))
		})
	})
})
