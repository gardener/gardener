// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package garden

import (
	"context"
	"fmt"

	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gardener/gardener/pkg/api/operator/v1alpha1/helper"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
)

// credentialsSecretName returns the name of the Secret containing the referenced credentials. For
// ServiceAccountExternalIdentities, it ensures that the Secret is controlled by them, i.e., that it was not created by
// somebody else before.
func credentialsSecretName(ctx context.Context, c client.Reader, namespace string, secretRef *corev1.LocalObjectReference, credentialsRef *autoscalingv1.CrossVersionObjectReference) (string, error) {
	secretName := helper.CredentialsSecretName(secretRef, credentialsRef)
	if credentialsRef == nil || credentialsRef.APIVersion != operatorv1alpha1.SchemeGroupVersion.String() || credentialsRef.Kind != "ServiceAccountExternalIdentity" {
		return secretName, nil
	}

	serviceAccountExternalIdentity := &operatorv1alpha1.ServiceAccountExternalIdentity{ObjectMeta: metav1.ObjectMeta{Name: credentialsRef.Name, Namespace: namespace}}
	if err := c.Get(ctx, client.ObjectKeyFromObject(serviceAccountExternalIdentity), serviceAccountExternalIdentity); err != nil {
		return "", fmt.Errorf("failed reading ServiceAccountExternalIdentity %s: %w", client.ObjectKeyFromObject(serviceAccountExternalIdentity), err)
	}

	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: namespace}}
	if err := c.Get(ctx, client.ObjectKeyFromObject(secret), secret); err != nil {
		return "", fmt.Errorf("failed reading Secret %s of ServiceAccountExternalIdentity: %w", client.ObjectKeyFromObject(secret), err)
	}

	if !metav1.IsControlledBy(secret, serviceAccountExternalIdentity) {
		return "", fmt.Errorf("secret %s is not controlled by ServiceAccountExternalIdentity %s", client.ObjectKeyFromObject(secret), client.ObjectKeyFromObject(serviceAccountExternalIdentity))
	}

	return secretName, nil
}
