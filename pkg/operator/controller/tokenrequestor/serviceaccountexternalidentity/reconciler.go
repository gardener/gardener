// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package serviceaccountexternalidentity

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/go-logr/logr"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	operatorconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/operator/v1alpha1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	securityv1alpha1constants "github.com/gardener/gardener/pkg/apis/security/v1alpha1/constants"
	"github.com/gardener/gardener/pkg/controllerutils"
)

const maxRenewalDuration = 24 * time.Hour

// tokenSignatureAlgorithms are the algorithms the kube-apiserver uses for signing ServiceAccount tokens.
var tokenSignatureAlgorithms = []jose.SignatureAlgorithm{jose.RS256, jose.ES256, jose.ES384, jose.ES512}

// Reconciler maintains a ServiceAccount and a Secret with a token for each ServiceAccountExternalIdentity.
type Reconciler struct {
	Client     client.Client
	Config     operatorconfigv1alpha1.ServiceAccountExternalIdentityControllerConfiguration
	Clock      clock.Clock
	JitterFunc func(time.Duration, float64) time.Duration
}

// Reconcile reconciles ServiceAccountExternalIdentities.
func (r *Reconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	serviceAccountExternalIdentity := &operatorv1alpha1.ServiceAccountExternalIdentity{}
	if err := r.Client.Get(ctx, request.NamespacedName, serviceAccountExternalIdentity); err != nil {
		if apierrors.IsNotFound(err) {
			log.V(1).Info("Object is gone, stop reconciling")
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, fmt.Errorf("error retrieving object from store: %w", err)
	}

	// ServiceAccountExternalIdentities in deletion are still reconciled since they might still be in use (protected by
	// finalizers). The ServiceAccount and the Secret are garbage collected via their owner references once the
	// ServiceAccountExternalIdentity is gone.
	name := operatorv1alpha1.ServiceAccountExternalIdentityNamePrefix + serviceAccountExternalIdentity.Name

	serviceAccount := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: serviceAccountExternalIdentity.Namespace}}
	if err := r.reconcileControlledObject(ctx, serviceAccountExternalIdentity, serviceAccount, func() {
		serviceAccount.AutomountServiceAccountToken = new(false)
	}); err != nil {
		return reconcile.Result{}, err
	}

	if serviceAccountExternalIdentity.Status.ServiceAccountName != serviceAccount.Name {
		patch := client.MergeFrom(serviceAccountExternalIdentity.DeepCopy())
		serviceAccountExternalIdentity.Status.ServiceAccountName = serviceAccount.Name
		if err := r.Client.Status().Patch(ctx, serviceAccountExternalIdentity, patch); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed patching status: %w", err)
		}
	}

	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: serviceAccountExternalIdentity.Namespace}}
	if err := r.reconcileControlledObject(ctx, serviceAccountExternalIdentity, secret, func() {
		providerType := serviceAccountExternalIdentity.Spec.TargetSystem.Type
		metav1.SetMetaDataLabel(&secret.ObjectMeta, operatorv1alpha1.LabelKeyPurpose, operatorv1alpha1.LabelPurposeServiceAccountExternalIdentityTokenRequestor)
		metav1.SetMetaDataLabel(&secret.ObjectMeta, operatorv1alpha1.LabelKeyServiceAccountExternalIdentityProvider, providerType)
		// Provider extensions use these labels to detect Secrets containing workload identity tokens.
		metav1.SetMetaDataLabel(&secret.ObjectMeta, securityv1alpha1constants.LabelPurpose, securityv1alpha1constants.LabelPurposeWorkloadIdentityTokenRequestor)
		metav1.SetMetaDataLabel(&secret.ObjectMeta, securityv1alpha1constants.LabelWorkloadIdentityProvider, providerType)
		metav1.SetMetaDataAnnotation(&secret.ObjectMeta, operatorv1alpha1.AnnotationServiceAccountExternalIdentityName, serviceAccountExternalIdentity.Name)
		metav1.SetMetaDataAnnotation(&secret.ObjectMeta, operatorv1alpha1.AnnotationServiceAccountExternalIdentityNamespace, serviceAccountExternalIdentity.Namespace)

		secret.Type = corev1.SecretTypeOpaque
		if secret.Data == nil {
			secret.Data = make(map[string][]byte)
		}

		if providerConfig := serviceAccountExternalIdentity.Spec.TargetSystem.ProviderConfig; providerConfig != nil {
			secret.Data[securityv1alpha1constants.DataKeyConfig] = providerConfig.Raw
		} else {
			delete(secret.Data, securityv1alpha1constants.DataKeyConfig)
		}
	}); err != nil {
		return reconcile.Result{}, err
	}

	if requeueAfter := r.requeueAfter(log, secret, serviceAccountExternalIdentity.Spec.Audiences); requeueAfter > 0 {
		log.V(1).Info("No need to request new token, renewal is scheduled", "after", requeueAfter)
		return reconcile.Result{RequeueAfter: requeueAfter}, r.syncTokenToReferencingSecrets(ctx, log, serviceAccountExternalIdentity, secret)
	}

	log.Info("Requesting new token")

	tokenRequest := &authenticationv1.TokenRequest{
		Spec: authenticationv1.TokenRequestSpec{
			Audiences:         serviceAccountExternalIdentity.Spec.Audiences,
			ExpirationSeconds: new(int64(r.Config.TokenExpirationDuration.Seconds())),
		},
	}
	if err := r.Client.SubResource("token").Create(ctx, serviceAccount, tokenRequest); err != nil {
		return reconcile.Result{}, fmt.Errorf("failed requesting token for ServiceAccount %s: %w", client.ObjectKeyFromObject(serviceAccount), err)
	}

	// The tokens must not be usable for the kube-apiserver of the runtime cluster. Without audiences in the TokenReview,
	// the kube-apiserver checks the token against the audiences it accepts.
	tokenReview := &authenticationv1.TokenReview{Spec: authenticationv1.TokenReviewSpec{Token: tokenRequest.Status.Token}}
	if err := r.Client.Create(ctx, tokenReview); err != nil {
		return reconcile.Result{}, fmt.Errorf("failed reviewing token for ServiceAccount %s: %w", client.ObjectKeyFromObject(serviceAccount), err)
	}
	if tokenReview.Status.Authenticated {
		return reconcile.Result{}, fmt.Errorf("token is accepted by the kube-apiserver of the runtime cluster, audiences %v must be removed from .spec.audiences", tokenReview.Status.Audiences)
	}

	renewDuration := r.JitterFunc(min(tokenRequest.Status.ExpirationTimestamp.UTC().Sub(r.Clock.Now().UTC()), maxRenewalDuration)/2, 0.05)

	patch := client.MergeFrom(secret.DeepCopy())
	metav1.SetMetaDataAnnotation(&secret.ObjectMeta, operatorv1alpha1.AnnotationServiceAccountExternalIdentityTokenRenewTimestamp, r.Clock.Now().UTC().Add(renewDuration).Format(time.RFC3339))
	// The Secret has no data if there is no provider config since empty data is not returned by the API server.
	if secret.Data == nil {
		secret.Data = make(map[string][]byte, 1)
	}
	secret.Data[securityv1alpha1constants.DataKeyToken] = []byte(tokenRequest.Status.Token)
	if err := r.Client.Patch(ctx, secret, patch); err != nil {
		return reconcile.Result{}, fmt.Errorf("failed writing token to Secret %s: %w", client.ObjectKeyFromObject(secret), err)
	}

	log.Info("Successfully requested token and scheduled renewal", "after", renewDuration)
	return reconcile.Result{RequeueAfter: renewDuration}, r.syncTokenToReferencingSecrets(ctx, log, serviceAccountExternalIdentity, secret)
}

// syncTokenToReferencingSecrets writes the token to the Secrets referencing the ServiceAccountExternalIdentity. These are
// only the `etcd-backup` Secrets which the generic `BackupEntry` actuator of provider extensions derives from the Secret
// of the ServiceAccountExternalIdentity, but it only copies the `config`.
func (r *Reconciler) syncTokenToReferencingSecrets(ctx context.Context, log logr.Logger, serviceAccountExternalIdentity *operatorv1alpha1.ServiceAccountExternalIdentity, secret *corev1.Secret) error {
	secretList := &corev1.SecretList{}
	if err := r.Client.List(ctx, secretList, client.InNamespace(serviceAccountExternalIdentity.Namespace), client.MatchingLabels{operatorv1alpha1.LabelKeyPurpose: operatorv1alpha1.LabelPurposeServiceAccountExternalIdentityTokenRequestor}); err != nil {
		return fmt.Errorf("failed listing Secrets referencing ServiceAccountExternalIdentity: %w", err)
	}

	for _, referencingSecret := range secretList.Items {
		if (referencingSecret.Name != v1beta1constants.BackupSecretName && referencingSecret.Name != v1beta1constants.BackupSourcePrefix+"-"+v1beta1constants.BackupSecretName) ||
			referencingSecret.Annotations[operatorv1alpha1.AnnotationServiceAccountExternalIdentityName] != serviceAccountExternalIdentity.Name ||
			bytes.Equal(referencingSecret.Data[securityv1alpha1constants.DataKeyToken], secret.Data[securityv1alpha1constants.DataKeyToken]) {
			continue
		}

		log.Info("Writing token to referencing Secret", "secret", client.ObjectKeyFromObject(&referencingSecret))
		patch := client.MergeFrom(referencingSecret.DeepCopy())
		metav1.SetMetaDataAnnotation(&referencingSecret.ObjectMeta, operatorv1alpha1.AnnotationServiceAccountExternalIdentityTokenRenewTimestamp, secret.Annotations[operatorv1alpha1.AnnotationServiceAccountExternalIdentityTokenRenewTimestamp])
		if referencingSecret.Data == nil {
			referencingSecret.Data = make(map[string][]byte)
		}
		referencingSecret.Data[securityv1alpha1constants.DataKeyToken] = secret.Data[securityv1alpha1constants.DataKeyToken]
		if err := r.Client.Patch(ctx, &referencingSecret, patch); err != nil {
			return fmt.Errorf("failed writing token to Secret %s: %w", client.ObjectKeyFromObject(&referencingSecret), err)
		}
	}

	return nil
}

// reconcileControlledObject creates or updates the given object and makes the ServiceAccountExternalIdentity its
// controller. Existing objects not controlled by the ServiceAccountExternalIdentity are not taken over since they
// would be garbage collected after its deletion.
func (r *Reconciler) reconcileControlledObject(ctx context.Context, serviceAccountExternalIdentity *operatorv1alpha1.ServiceAccountExternalIdentity, obj client.Object, mutate func()) error {
	if _, err := controllerutils.GetAndCreateOrMergePatch(ctx, r.Client, obj, func() error {
		if obj.GetResourceVersion() != "" && !metav1.IsControlledBy(obj, serviceAccountExternalIdentity) {
			return fmt.Errorf("%T %s already exists and is not controlled by ServiceAccountExternalIdentity %s", obj, client.ObjectKeyFromObject(obj), client.ObjectKeyFromObject(serviceAccountExternalIdentity))
		}

		mutate()
		return controllerutil.SetControllerReference(serviceAccountExternalIdentity, obj, r.Client.Scheme())
	}); err != nil {
		return fmt.Errorf("failed reconciling %T %s: %w", obj, client.ObjectKeyFromObject(obj), err)
	}

	return nil
}

// requeueAfter returns the duration after which the token in the given Secret must be renewed. It returns 0 if a new
// token must be requested immediately, e.g., because the audiences of the existing token do not match.
func (r *Reconciler) requeueAfter(log logr.Logger, secret *corev1.Secret, audiences []string) time.Duration {
	token, ok := secret.Data[securityv1alpha1constants.DataKeyToken]
	if !ok {
		return 0
	}

	renewTimestamp, err := time.Parse(time.RFC3339, secret.Annotations[operatorv1alpha1.AnnotationServiceAccountExternalIdentityTokenRenewTimestamp])
	if err != nil {
		return 0
	}

	// The signature does not need to be verified since the token was written by this controller. Only the audiences are
	// relevant to detect changes of `.spec.audiences`.
	parsedToken, err := jwt.ParseSigned(string(token), tokenSignatureAlgorithms)
	if err != nil {
		log.Info("Existing token cannot be parsed, requesting new token", "error", err.Error())
		return 0
	}
	claims := jwt.Claims{}
	if err := parsedToken.UnsafeClaimsWithoutVerification(&claims); err != nil {
		log.Info("Claims of existing token cannot be parsed, requesting new token", "error", err.Error())
		return 0
	}
	if !slices.Equal(slices.Sorted(slices.Values(claims.Audience)), slices.Sorted(slices.Values(audiences))) {
		log.Info("Audiences of existing token do not match, requesting new token")
		return 0
	}

	return max(renewTimestamp.UTC().Sub(r.Clock.Now().UTC()), 0)
}
