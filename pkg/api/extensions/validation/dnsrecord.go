// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"fmt"
	"math"
	"net"
	"slices"
	"strings"

	"github.com/go-test/deep"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
)

// ValidateDNSRecord validates a DNSRecord object.
func ValidateDNSRecord(dns *extensionsv1alpha1.DNSRecord) field.ErrorList {
	allErrs := field.ErrorList{}
	allErrs = append(allErrs, apivalidation.ValidateObjectMeta(&dns.ObjectMeta, true, apivalidation.NameIsDNSSubdomain, field.NewPath("metadata"))...)
	allErrs = append(allErrs, ValidateDNSRecordSpec(&dns.Spec, dns.Namespace, field.NewPath("spec"))...)

	return allErrs
}

// ValidateDNSRecordUpdate validates a DNSRecord object before an update.
func ValidateDNSRecordUpdate(newDNSRecord, oldDNSRecord *extensionsv1alpha1.DNSRecord) field.ErrorList {
	allErrs := field.ErrorList{}

	allErrs = append(allErrs, apivalidation.ValidateObjectMetaUpdate(&newDNSRecord.ObjectMeta, &oldDNSRecord.ObjectMeta, field.NewPath("metadata"))...)
	allErrs = append(allErrs, ValidateDNSRecordSpecUpdate(&newDNSRecord.Spec, &oldDNSRecord.Spec, newDNSRecord.DeletionTimestamp != nil, field.NewPath("spec"))...)
	allErrs = append(allErrs, ValidateDNSRecord(newDNSRecord)...)

	return allErrs
}

// ValidateDNSRecordSpec validates the specification of a DNSRecord object.
func ValidateDNSRecordSpec(spec *extensionsv1alpha1.DNSRecordSpec, namespace string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if len(spec.Type) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("type"), "field is required"))
	}

	if spec.Region != nil && len(*spec.Region) == 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("region"), *spec.Region, "field cannot be empty if specified"))
	}

	if spec.Zone != nil && len(*spec.Zone) == 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("zone"), *spec.Zone, "field cannot be empty if specified"))
	}

	if len(spec.SecretRef.Name) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("secretRef", "name"), "field is required"))
	}

	if namespace != spec.SecretRef.Namespace {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("secretRef", "namespace"), spec.SecretRef.Namespace, "must match the namespace of the DNSRecord"))
	}

	// This will return FieldValueRequired for an empty spec.Name
	var nameToCheck string
	if spec.RecordType == extensionsv1alpha1.DNSRecordTypeTXT {
		// allow leading '_' as used for DNS challenges (e.g. Let's Encrypt)
		nameToCheck = strings.TrimPrefix(spec.Name, "_")
	} else {
		nameToCheck = strings.TrimPrefix(spec.Name, "*.")
	}
	allErrs = append(allErrs, validation.IsFullyQualifiedDomainName(fldPath.Child("name"), nameToCheck)...)

	validRecordTypes := []string{string(extensionsv1alpha1.DNSRecordTypeA), string(extensionsv1alpha1.DNSRecordTypeAAAA), string(extensionsv1alpha1.DNSRecordTypeCNAME), string(extensionsv1alpha1.DNSRecordTypeTXT)}
	if !slices.Contains(validRecordTypes, string(spec.RecordType)) {
		allErrs = append(allErrs, field.NotSupported(fldPath.Child("recordType"), spec.RecordType, validRecordTypes))
	}

	if len(spec.Values) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("values"), "field is required"))
	}
	if spec.RecordType == extensionsv1alpha1.DNSRecordTypeCNAME && len(spec.Values) > 1 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("values"), spec.Values, "CNAME records must have a single value"))
	}

	for i, value := range spec.Values {
		allErrs = append(allErrs, validateValue(spec.RecordType, value, fldPath.Child("values").Index(i))...)
	}

	if spec.TTL != nil {
		// see https://www.rfc-editor.org/rfc/rfc2181#section-8 or https://webmasters.stackexchange.com/questions/115390/what-is-the-maximum-practical-ttl
		for _, msg := range validation.IsInRange(int(*spec.TTL), 0, math.MaxInt32) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("ttl"), *spec.TTL, msg))
		}
	}

	return allErrs
}

// ValidateDNSRecordSpecUpdate validates the spec of a DNSRecord object before an update.
func ValidateDNSRecordSpecUpdate(newSpec, oldSpec *extensionsv1alpha1.DNSRecordSpec, deletionTimestampSet bool, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if deletionTimestampSet && !apiequality.Semantic.DeepEqual(newSpec, oldSpec) {
		diff := deep.Equal(newSpec, oldSpec)
		return field.ErrorList{field.Forbidden(fldPath, fmt.Sprintf("cannot update dns record spec if deletion timestamp is set. Requested changes: %s", strings.Join(diff, ",")))}
	}

	allErrs = append(allErrs, apivalidation.ValidateImmutableField(newSpec.Type, oldSpec.Type, fldPath.Child("type"))...)
	allErrs = append(allErrs, apivalidation.ValidateImmutableField(newSpec.Name, oldSpec.Name, fldPath.Child("name"))...)
	allErrs = append(allErrs, apivalidation.ValidateImmutableField(newSpec.RecordType, oldSpec.RecordType, fldPath.Child("recordType"))...)

	return allErrs
}

func validateValue(recordType extensionsv1alpha1.DNSRecordType, value string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	switch recordType {
	case extensionsv1alpha1.DNSRecordTypeA, extensionsv1alpha1.DNSRecordTypeAAAA:
		allErrs = append(allErrs, isValidIP(fldPath, value)...)
	case extensionsv1alpha1.DNSRecordTypeCNAME:
		allErrs = append(allErrs, validation.IsFullyQualifiedDomainName(fldPath, value)...)
	}
	return allErrs
}

func isValidIP(fldPath *field.Path, value string) field.ErrorList {
	allErrs := field.ErrorList{}

	ip := net.ParseIP(value)
	if ip == nil {
		allErrs = append(allErrs, field.Invalid(fldPath, value, "must be a valid IP address, (e.g. 10.9.8.7 or 2001:db8::ffff)"))
	}

	return allErrs
}
