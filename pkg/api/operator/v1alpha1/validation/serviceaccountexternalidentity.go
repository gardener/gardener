// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"fmt"

	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/sets"
	utilvalidation "k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
)

// ValidateServiceAccountExternalIdentity validates a ServiceAccountExternalIdentity object.
func ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity *operatorv1alpha1.ServiceAccountExternalIdentity) field.ErrorList {
	allErrs := field.ErrorList{}

	// The `ServiceAccount` and `Secret` for the tokens are maintained in the `garden` namespace, and only this namespace
	// is referenced by the `Garden`.
	if serviceAccountExternalIdentity.Namespace != v1beta1constants.GardenNamespace {
		allErrs = append(allErrs, field.Invalid(field.NewPath("metadata", "namespace"), serviceAccountExternalIdentity.Namespace, "must be "+v1beta1constants.GardenNamespace))
	}

	// The name of the ServiceAccountExternalIdentity is prefixed for the names of the ServiceAccount and the Secret.
	for _, msg := range utilvalidation.IsDNS1123Subdomain(operatorv1alpha1.ServiceAccountExternalIdentityNamePrefix + serviceAccountExternalIdentity.Name) {
		allErrs = append(allErrs, field.Invalid(field.NewPath("metadata", "name"), serviceAccountExternalIdentity.Name, msg))
	}

	// Some external systems reject `sub` claims longer than 255 characters.
	if subject := serviceaccount.MakeUsername(serviceAccountExternalIdentity.Namespace, operatorv1alpha1.ServiceAccountExternalIdentityNamePrefix+serviceAccountExternalIdentity.Name); len(subject) > 255 {
		allErrs = append(allErrs, field.Invalid(field.NewPath("metadata", "name"), serviceAccountExternalIdentity.Name, fmt.Sprintf("resulting sub claim %q is too long (%d), it is allowed to be no more than 255 characters", subject, len(subject))))
	}

	allErrs = append(allErrs, validateServiceAccountExternalIdentitySpec(serviceAccountExternalIdentity.Spec, field.NewPath("spec"))...)

	return allErrs
}

// ValidateServiceAccountExternalIdentityUpdate validates a ServiceAccountExternalIdentity object before an update.
func ValidateServiceAccountExternalIdentityUpdate(oldServiceAccountExternalIdentity, newServiceAccountExternalIdentity *operatorv1alpha1.ServiceAccountExternalIdentity) field.ErrorList {
	allErrs := field.ErrorList{}

	allErrs = append(allErrs, apivalidation.ValidateImmutableField(newServiceAccountExternalIdentity.Spec.TargetSystem.Type, oldServiceAccountExternalIdentity.Spec.TargetSystem.Type, field.NewPath("spec", "targetSystem", "type"))...)
	allErrs = append(allErrs, ValidateServiceAccountExternalIdentity(newServiceAccountExternalIdentity)...)

	return allErrs
}

func validateServiceAccountExternalIdentitySpec(spec operatorv1alpha1.ServiceAccountExternalIdentitySpec, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if len(spec.Audiences) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("audiences"), "must provide at least one audience"))
	}

	audiences := sets.New[string]()
	for i, audience := range spec.Audiences {
		idxPath := fldPath.Child("audiences").Index(i)

		if len(audience) == 0 {
			allErrs = append(allErrs, field.Required(idxPath, "must not be empty"))
		}
		if audiences.Has(audience) {
			allErrs = append(allErrs, field.Duplicate(idxPath, audience))
		}

		audiences.Insert(audience)
	}

	if len(spec.TargetSystem.Type) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("targetSystem", "type"), "must provide a target system type"))
	}
	// The type is used as label value on the Secret containing the token.
	for _, msg := range utilvalidation.IsValidLabelValue(spec.TargetSystem.Type) {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("targetSystem", "type"), spec.TargetSystem.Type, msg))
	}

	return allErrs
}
