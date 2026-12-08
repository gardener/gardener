// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package workloadidentity

import (
	corev1 "k8s.io/api/core/v1"

	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	securityv1alpha1constants "github.com/gardener/gardener/pkg/apis/security/v1alpha1/constants"
)

// IsWorkloadIdentitySecret returns true if the given Secret contains workload identity credentials, i.e., a token
// for a security.gardener.cloud/v1alpha1.WorkloadIdentity or for an
// operator.gardener.cloud/v1alpha1.ServiceAccountExternalIdentity. Extensions should use this function instead of
// checking the labels themselves.
func IsWorkloadIdentitySecret(secret *corev1.Secret) bool {
	return secret.Labels[securityv1alpha1constants.LabelPurpose] == securityv1alpha1constants.LabelPurposeWorkloadIdentityTokenRequestor ||
		secret.Labels[operatorv1alpha1.LabelKeyPurpose] == operatorv1alpha1.LabelPurposeServiceAccountExternalIdentityTokenRequestor
}

// ProviderType returns the type of the target system of the workload identity credentials in the given Secret, or an
// empty string if it is not set. Extensions should use this function instead of checking the labels themselves.
func ProviderType(secret *corev1.Secret) string {
	if providerType, ok := secret.Labels[securityv1alpha1constants.LabelWorkloadIdentityProvider]; ok {
		return providerType
	}
	return secret.Labels[operatorv1alpha1.LabelKeyServiceAccountExternalIdentityProvider]
}
