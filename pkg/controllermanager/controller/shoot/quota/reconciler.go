// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package quota

import (
	"context"
	"fmt"
	"slices"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	controllermanagerconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/controllermanager/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
)

// Reconciler reconciles Shoots and auto-deletes them if they are bound to a Quota with a configured cluster lifetime.
type Reconciler struct {
	Client client.Client
	Config controllermanagerconfigv1alpha1.ShootQuotaControllerConfiguration
	Clock  clock.Clock
}

// Reconcile reconciles Shoots and auto-deletes them if they are bound to a Quota with a configured cluster lifetime.
func (r *Reconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	shoot := &gardencorev1beta1.Shoot{}
	if err := r.Client.Get(ctx, request.NamespacedName, shoot); err != nil {
		if apierrors.IsNotFound(err) {
			log.V(1).Info("Object is gone, stop reconciling")
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, fmt.Errorf("error retrieving object from store: %w", err)
	}

	var (
		secretBinding      = &gardencorev1beta1.SecretBinding{}
		credentialsBinding = &securityv1alpha1.CredentialsBinding{}
		clusterLifeTime    *int32
	)

	if shoot.Spec.SecretBindingName != nil {
		if err := r.Client.Get(ctx, client.ObjectKey{Namespace: shoot.Namespace, Name: *shoot.Spec.SecretBindingName}, secretBinding); err != nil {
			return reconcile.Result{}, err
		}
	} else if shoot.Spec.CredentialsBindingName != nil {
		// SecretBindingName and CredentialsBindingName are mutually exclusive
		if err := r.Client.Get(ctx, client.ObjectKey{Namespace: shoot.Namespace, Name: *shoot.Spec.CredentialsBindingName}, credentialsBinding); err != nil {
			return reconcile.Result{}, err
		}
	}

	quotas := append(secretBinding.Quotas, credentialsBinding.Quotas...)
	for _, quotaRef := range quotas {
		quota := &gardencorev1beta1.Quota{}
		if err := r.Client.Get(ctx, client.ObjectKey{Namespace: quotaRef.Namespace, Name: quotaRef.Name}, quota); err != nil {
			return reconcile.Result{}, err
		}

		if quota.Spec.ClusterLifetimeDays == nil {
			continue
		}
		if clusterLifeTime == nil || *quota.Spec.ClusterLifetimeDays < *clusterLifeTime {
			clusterLifeTime = quota.Spec.ClusterLifetimeDays
		}
	}

	var expirationTimes []time.Time

	// If the Shoot has no Quotas referenced (anymore) or if the referenced Quotas does not have a clusterLifetime,
	// then we will not check for quota-based lifetime expiration, even if the Shoot has a clusterLifetime timestamp
	// already annotated.
	if clusterLifeTime == nil {
		if metav1.HasAnnotation(shoot.ObjectMeta, v1beta1constants.ShootExpirationTimestamp) {
			log.Info("Removing expiration timestamp annotation")

			patch := client.MergeFrom(shoot.DeepCopy())
			delete(shoot.Annotations, v1beta1constants.ShootExpirationTimestamp)
			if err := r.Client.Patch(ctx, shoot, patch); err != nil {
				return reconcile.Result{}, err
			}
		}
	} else {
		expirationTime, exist := shoot.Annotations[v1beta1constants.ShootExpirationTimestamp]
		if !exist {
			expirationTime = shoot.CreationTimestamp.Add(time.Duration(*clusterLifeTime*24) * time.Hour).Format(time.RFC3339)
			log.Info("Setting expiration timestamp annotation", "expirationTime", expirationTime)

			patch := client.MergeFrom(shoot.DeepCopy())
			metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.ShootExpirationTimestamp, expirationTime)
			if err := r.Client.Patch(ctx, shoot, patch); err != nil {
				return reconcile.Result{}, err
			}
		}

		expirationTimeParsed, err := time.Parse(time.RFC3339, expirationTime)
		if err != nil {
			return reconcile.Result{}, err
		}
		expirationTimes = append(expirationTimes, expirationTimeParsed)
	}

	if deleteAfter, ok := shoot.Annotations[v1beta1constants.ShootDeleteAfter]; ok {
		deleteAfterParsed, err := time.Parse(time.RFC3339, deleteAfter)
		if err != nil {
			return reconcile.Result{}, fmt.Errorf("error parsing delete-after annotation: %w", err)
		}
		expirationTimes = append(expirationTimes, deleteAfterParsed)
	}

	if len(expirationTimes) == 0 {
		return reconcile.Result{RequeueAfter: r.Config.SyncPeriod.Duration}, nil
	}

	expirationTime := slices.MinFunc(expirationTimes, time.Time.Compare)
	now := r.Clock.Now()

	if !now.Before(expirationTime) {
		log.Info("Shoot cluster lifetime expired, deleting Shoot", "expirationTime", expirationTime)

		// We have to annotate the Shoot to confirm the deletion.
		if err := gardenerutils.ConfirmDeletion(ctx, r.Client, shoot); err != nil {
			if apierrors.IsNotFound(err) {
				return reconcile.Result{}, nil
			}
			return reconcile.Result{}, err
		}

		// Now we are allowed to delete the Shoot (to set the deletionTimestamp).
		return reconcile.Result{}, client.IgnoreNotFound(r.Client.Delete(ctx, shoot))
	}

	return reconcile.Result{RequeueAfter: min(expirationTime.Sub(now), r.Config.SyncPeriod.Duration)}, nil
}
