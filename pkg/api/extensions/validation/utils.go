// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

func validateSecretRef(ref corev1.SecretReference, namespace string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if len(ref.Name) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("name"), "field is required"))
	}

	if len(ref.Namespace) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("namespace"), "field is required"))
	} else if ref.Namespace != namespace {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("namespace"), ref.Namespace, "must equal metadata.namespace"))
	}

	return allErrs
}
