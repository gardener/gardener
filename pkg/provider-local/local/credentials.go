// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package local

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	securityv1alpha1constants "github.com/gardener/gardener/pkg/apis/security/v1alpha1/constants"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
	"github.com/gardener/gardener/pkg/utils/workloadidentity"
)

// WorkloadIdentityAudience is the audience which workload identity tokens presented to provider-local must contain.
const WorkloadIdentityAudience = "provider-local"

// ValidateCredentials ensures that the referenced credentials Secret exists. If it contains workload identity
// credentials (of a WorkloadIdentity or a ServiceAccountExternalIdentity), it ensures that the token is intended for provider-local and not expired.
// The signature of the token is not verified since there is no external system trusting the token issuers in the local
// setup. Still, this covers that the tokens are requested and passed to provider-local properly.
func ValidateCredentials(ctx context.Context, c client.Reader, secretRef corev1.SecretReference, now time.Time) error {
	secret, err := kubernetesutils.GetSecretByReference(ctx, c, &secretRef)
	if err != nil {
		return fmt.Errorf("failed reading credentials secret %s/%s: %w", secretRef.Namespace, secretRef.Name, err)
	}

	if !workloadidentity.IsWorkloadIdentitySecret(secret) {
		return nil
	}

	token, ok := secret.Data[securityv1alpha1constants.DataKeyToken]
	if !ok {
		return fmt.Errorf("workload identity credentials secret %s/%s does not contain a token yet", secretRef.Namespace, secretRef.Name)
	}

	parsedToken, err := jwt.ParseSigned(string(token), []jose.SignatureAlgorithm{jose.RS256, jose.ES256, jose.ES384, jose.ES512})
	if err != nil {
		return fmt.Errorf("failed parsing token in workload identity credentials secret %s/%s: %w", secretRef.Namespace, secretRef.Name, err)
	}

	claims := jwt.Claims{}
	if err := parsedToken.UnsafeClaimsWithoutVerification(&claims); err != nil {
		return fmt.Errorf("failed parsing claims of token in workload identity credentials secret %s/%s: %w", secretRef.Namespace, secretRef.Name, err)
	}

	if !slices.Contains(claims.Audience, WorkloadIdentityAudience) {
		return fmt.Errorf("token in workload identity credentials secret %s/%s is not intended for audience %q", secretRef.Namespace, secretRef.Name, WorkloadIdentityAudience)
	}

	if claims.Expiry == nil || !now.Before(claims.Expiry.Time()) {
		return fmt.Errorf("token in workload identity credentials secret %s/%s is expired", secretRef.Namespace, secretRef.Name)
	}

	return nil
}
