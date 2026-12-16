// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package workloadidentity

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/utils/clock"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	securityv1alpha1constants "github.com/gardener/gardener/pkg/apis/security/v1alpha1/constants"
	securityclientset "github.com/gardener/gardener/pkg/client/security/clientset/versioned"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
)

const (
	maxExpirationDuration = 24 * time.Hour
)

// Reconciler requests and refreshes tokens via the TokenRequest API.
type Reconciler struct {
	SeedClient           client.Client
	GardenClient         client.Client
	GardenSecurityClient securityclientset.Interface
	Config               *gardenletconfigv1alpha1.TokenRequestorWorkloadIdentityControllerConfiguration
	Clock                clock.Clock
	JitterFunc           func(time.Duration, float64) time.Duration
	// GardenNamespace is the namespace in the seed cluster in which gardenlet manages seed-level resources.
	GardenNamespace string
	// IsResponsibleForNamespace reports whether the reconciler is responsible for secrets in the given namespace. This is
	// used to split the responsibilities in case multiple gardenlets run in the same cluster, e.g., when a self-hosted
	// shoot is a seed at the same time. If nil, secrets in all namespaces are reconciled.
	IsResponsibleForNamespace func(namespace string) bool
}

// Reconcile requests and populates tokens.
func (r *Reconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	secret := &corev1.Secret{}
	if err := r.SeedClient.Get(ctx, req.NamespacedName, secret); err != nil {
		if apierrors.IsNotFound(err) {
			log.V(1).Info("Object is gone, stop reconciling")
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, fmt.Errorf("error retrieving object from store: %w", err)
	}

	if !r.isRelevantSecret(secret) {
		return reconcile.Result{}, nil
	}

	requeueAfter, err := r.computeRequeueAfterDuration(secret)
	if err != nil {
		return reconcile.Result{}, err
	}
	if requeueAfter > 0 {
		log.Info("No need to generate new token, renewal is scheduled", "after", requeueAfter)
		return reconcile.Result{RequeueAfter: requeueAfter}, nil
	}

	log.Info("Requesting new token")

	var contextObject *securityv1alpha1.ContextObject
	if v, ok := secret.Annotations[securityv1alpha1constants.AnnotationWorkloadIdentityContextObject]; ok {
		contextObject = &securityv1alpha1.ContextObject{}
		if err := json.Unmarshal([]byte(v), contextObject); err != nil {
			return reconcile.Result{}, fmt.Errorf("cannot parse context object: %w", err)
		}

		if err := r.validateContextObject(ctx, secret.Namespace, contextObject); err != nil {
			return reconcile.Result{}, err
		}
	}

	// TODO(dimityrmirchev): Use controller-runtime SubResourceClient once fakeSubResourceClient supports CreateToken
	workloadIdentityName := secret.Annotations[securityv1alpha1constants.AnnotationWorkloadIdentityName]
	workloadIdentityNamespace := secret.Annotations[securityv1alpha1constants.AnnotationWorkloadIdentityNamespace]
	tokenRequest, err := r.GardenSecurityClient.SecurityV1alpha1().WorkloadIdentities(workloadIdentityNamespace).CreateToken(ctx, workloadIdentityName, &securityv1alpha1.TokenRequest{
		Spec: securityv1alpha1.TokenRequestSpec{
			ContextObject:     contextObject,
			ExpirationSeconds: new((int64(r.Config.TokenExpirationDuration.Seconds()))),
		},
	}, metav1.CreateOptions{})
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("could not request token for WorkloadIdentity: %w", err)
	}

	renewDuration := r.renewDuration(tokenRequest.Status.ExpirationTimestamp.Time)

	if err := r.reconcileSecret(ctx, log, secret, tokenRequest.Status.Token, renewDuration); err != nil {
		return reconcile.Result{}, fmt.Errorf("could not update Secret with token: %w", err)
	}

	log.Info("Successfully requested token and scheduled renewal", "after", renewDuration)
	return reconcile.Result{RequeueAfter: renewDuration}, nil
}

func (r *Reconciler) reconcileSecret(ctx context.Context, log logr.Logger, secret *corev1.Secret, token string, renewDuration time.Duration) error {
	patch := client.MergeFrom(secret.DeepCopy())
	metav1.SetMetaDataAnnotation(&secret.ObjectMeta, securityv1alpha1constants.AnnotationWorkloadIdentityTokenRenewTimestamp, r.Clock.Now().UTC().Add(renewDuration).Format(time.RFC3339))

	log.Info("Writing token to secret")
	if secret.Data == nil {
		secret.Data = make(map[string][]byte, 1)
	}
	secret.Data[securityv1alpha1constants.DataKeyToken] = []byte(token)

	return r.SeedClient.Patch(ctx, secret, patch)
}

func (r *Reconciler) computeRequeueAfterDuration(secret *corev1.Secret) (time.Duration, error) {
	renewTimestamp := secret.Annotations[securityv1alpha1constants.AnnotationWorkloadIdentityTokenRenewTimestamp]
	if len(renewTimestamp) == 0 {
		return 0, nil
	}

	if _, ok := secret.Data[securityv1alpha1constants.DataKeyToken]; !ok {
		return 0, nil
	}

	renewTime, err := time.Parse(time.RFC3339, renewTimestamp)
	if err != nil {
		return 0, fmt.Errorf("could not parse renew timestamp: %w", err)
	}

	now := r.Clock.Now().UTC()
	if now.Before(renewTime.UTC()) {
		return renewTime.UTC().Sub(now), nil
	}

	return 0, nil
}

func (r *Reconciler) renewDuration(expirationTimestamp time.Time) time.Duration {
	expirationDuration := min(
		expirationTimestamp.UTC().Sub(r.Clock.Now().UTC()),
		maxExpirationDuration,
	)

	return r.JitterFunc(expirationDuration*50/100, 0.05)
}

// validateContextObject ensures that secrets can only request tokens for context objects which belong to the namespace
// they reside in. Otherwise, any component able to create secrets in the seed cluster could make gardenlet request
// tokens with arbitrary context claims.
func (r *Reconciler) validateContextObject(ctx context.Context, secretNamespace string, contextObject *securityv1alpha1.ContextObject) error {
	gvk := schema.FromAPIVersionAndKind(contextObject.APIVersion, contextObject.Kind)

	if gvk.Group == gardencorev1beta1.SchemeGroupVersion.Group {
		switch gvk.Kind {
		case "Seed", "BackupBucket":
			if secretNamespace == r.GardenNamespace {
				return nil
			}

		case "BackupEntry":
			// The BackupEntry extension secret is managed in the garden namespace, while the etcd backup secret derived
			// from it is managed in the shoot's control plane namespace.
			if controlPlaneNamespace, _ := gardenerutils.ExtractShootDetailsFromBackupEntryName(contextObject.Name); secretNamespace == r.GardenNamespace || secretNamespace == controlPlaneNamespace {
				return nil
			}

		case "Shoot":
			if contextObject.Namespace == nil {
				break
			}

			shoot := &gardencorev1beta1.Shoot{}
			if err := r.GardenClient.Get(ctx, client.ObjectKey{Namespace: *contextObject.Namespace, Name: contextObject.Name}, shoot); err != nil {
				if !apierrors.IsNotFound(err) {
					return fmt.Errorf("failed reading shoot of context object: %w", err)
				}
				break
			}

			if shoot.UID == contextObject.UID && v1beta1helper.ControlPlaneNamespaceForShoot(shoot) == secretNamespace {
				return nil
			}
		}
	}

	return fmt.Errorf("context object %s %s is not allowed for secrets in namespace %q", gvk.Kind, client.ObjectKey{Namespace: ptr.Deref(contextObject.Namespace, ""), Name: contextObject.Name}, secretNamespace)
}
