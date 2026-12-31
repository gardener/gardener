// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package state

import (
	"context"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/utils"
	"github.com/gardener/gardener/pkg/utils/gardener/shootstate"
)

// Reconciler performs periodic backups of Shoot states.
type Reconciler struct {
	GardenClient client.Client
	SeedClient   client.Client
	Config       gardenletconfigv1alpha1.ShootStateControllerConfiguration
	Clock        clock.Clock
	SeedName     string
}

var (
	// RequeueWhenShootIsNotReadyForBackup is the duration for the requeuing when a shoot is not yet ready for a backup
	// of its state.
	RequeueWhenShootIsNotReadyForBackup = 10 * time.Minute
	// JitterDuration is the duration for jittering when scheduling the next periodic backup.
	JitterDuration = 30 * time.Minute
)

// Reconcile performs periodic backups of Shoot states and persists them into ShootState resources in the garden
// cluster.
func (r *Reconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	shoot := &gardencorev1beta1.Shoot{}
	if err := r.GardenClient.Get(ctx, request.NamespacedName, shoot); err != nil {
		if apierrors.IsNotFound(err) {
			log.V(1).Info("Object is gone, stop reconciling")
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, fmt.Errorf("error retrieving object from store: %w", err)
	}

	// if shoot got deleted or is no longer managed by this gardenlet (e.g., due to migration to another seed) then don't requeue
	if shoot.DeletionTimestamp != nil || ptr.Deref(shoot.Spec.SeedName, "") != r.SeedName {
		return reconcile.Result{}, nil
	}

	if !shootCreatedSuccessfully(shoot.Status) {
		log.Info("Requeuing because shoot was not yet successfully created", "requeueAfter", RequeueWhenShootIsNotReadyForBackup)
		return reconcile.Result{RequeueAfter: RequeueWhenShootIsNotReadyForBackup}, nil
	}

	if shootInMigration(shoot.Status) {
		log.Info("Requeuing because shoot is currently in migration", "requeueAfter", RequeueWhenShootIsNotReadyForBackup)
		return reconcile.Result{RequeueAfter: RequeueWhenShootIsNotReadyForBackup}, nil
	}
	if slices.Contains(v1beta1helper.GetShootGardenerOperations(shoot.Annotations), v1beta1constants.GardenerOperationForceRestore) {
		log.Info("Requeuing because Shoot restoration was requested", "requeueAfter", RequeueWhenShootIsNotReadyForBackup)
		return reconcile.Result{RequeueAfter: RequeueWhenShootIsNotReadyForBackup}, nil
	}

	shootState := &gardencorev1beta1.ShootState{}
	if err := r.GardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), shootState); client.IgnoreNotFound(err) != nil {
		return reconcile.Result{}, fmt.Errorf("failed fetching ShootState %s: %w", client.ObjectKeyFromObject(shoot), err)
	}

	var lastBackup time.Time
	if v, ok := shootState.Annotations[v1beta1constants.GardenerTimestamp]; ok {
		var err error
		lastBackup, err = time.Parse(time.RFC3339, v)
		if err != nil {
			return reconcile.Result{}, fmt.Errorf("failed parsing timestamp %q on ShootState object: %w", v, err)
		}
		lastBackup = lastBackup.UTC()
	}

	if nextBackupDue := lastBackup.Add(r.Config.SyncPeriod.Duration); nextBackupDue.Before(r.Clock.Now().UTC()) {
		// Self-hosted Shoots have no hosting Seed resource or Seed emergency stop.
		if !v1beta1helper.IsShootSelfHosted(shoot.Spec.Provider.Workers) {
			seed := &gardencorev1beta1.Seed{ObjectMeta: metav1.ObjectMeta{Name: r.SeedName}}
			if err := r.GardenClient.Get(ctx, client.ObjectKeyFromObject(seed), seed); err != nil {
				return reconcile.Result{}, fmt.Errorf("failed fetching Seed before ShootState backup: %w", err)
			}
			if v1beta1helper.HasShootReconciliationsDisabledAnnotation(seed) {
				log.Info("Requeuing because Shoot reconciliations on the Seed are stopped", "requeueAfter", RequeueWhenShootIsNotReadyForBackup)
				return reconcile.Result{RequeueAfter: RequeueWhenShootIsNotReadyForBackup}, nil
			}
		}

		// Listing resources in a missing namespace returns empty lists, not NotFound. Never
		// overwrite the pre-disaster state with such an empty snapshot after Seed recovery.
		namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: v1beta1helper.ControlPlaneNamespaceForShoot(shoot)}}
		if err := r.SeedClient.Get(ctx, client.ObjectKeyFromObject(namespace), namespace); err != nil {
			if apierrors.IsNotFound(err) {
				log.Info("Requeuing because control plane namespace does not exist on the Seed", "namespace", namespace.Name, "requeueAfter", RequeueWhenShootIsNotReadyForBackup)
				return reconcile.Result{RequeueAfter: RequeueWhenShootIsNotReadyForBackup}, nil
			}
			return reconcile.Result{}, fmt.Errorf("failed fetching control plane namespace before ShootState backup: %w", err)
		}
		if namespace.DeletionTimestamp != nil {
			log.Info("Requeuing because control plane namespace is terminating", "namespace", namespace.Name, "requeueAfter", RequeueWhenShootIsNotReadyForBackup)
			return reconcile.Result{RequeueAfter: RequeueWhenShootIsNotReadyForBackup}, nil
		}

		log.Info("Performing periodic ShootState backup", "lastBackup", lastBackup.Round(time.Minute), "nextBackupDue", nextBackupDue.Round(time.Minute))
		if err := shootstate.Deploy(ctx, r.Clock, r.GardenClient, r.SeedClient, shoot, v1beta1helper.ControlPlaneNamespaceForShoot(shoot), true); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed performing periodic ShootState backup: %w", err)
		}
		lastBackup = r.Clock.Now()
	} else {
		log.Info("No need to perform periodic ShootState backup yet", "lastBackup", lastBackup.Round(time.Minute), "syncPeriod", r.Config.SyncPeriod.Duration)
	}

	requeueAfter, nextBackup := r.requeueAfter(lastBackup)
	log.Info("Scheduled next periodic ShootState backup for Shoot", "duration", requeueAfter.Round(time.Minute), "nextBackup", nextBackup.Round(time.Minute))
	return reconcile.Result{RequeueAfter: requeueAfter}, nil
}

func (r *Reconciler) requeueAfter(lastBackup time.Time) (time.Duration, time.Time) {
	var (
		nextRegularBackup = lastBackup.Add(r.Config.SyncPeriod.Duration)
		randomDuration    = utils.RandomDuration(JitterDuration)

		nextBackup              = nextRegularBackup.Add(-JitterDuration / 2).Add(randomDuration)
		durationUntilNextBackup = nextBackup.UTC().Sub(r.Clock.Now().UTC())
	)

	return durationUntilNextBackup, nextBackup
}

func shootCreatedSuccessfully(status gardencorev1beta1.ShootStatus) bool {
	return status.LastOperation != nil &&
		((status.LastOperation.Type == gardencorev1beta1.LastOperationTypeCreate && status.LastOperation.State == gardencorev1beta1.LastOperationStateSucceeded) ||
			status.LastOperation.Type != gardencorev1beta1.LastOperationTypeCreate)
}

func shootInMigration(status gardencorev1beta1.ShootStatus) bool {
	return status.LastOperation != nil &&
		((status.LastOperation.Type == gardencorev1beta1.LastOperationTypeMigrate) ||
			(status.LastOperation.Type == gardencorev1beta1.LastOperationTypeRestore && status.LastOperation.State != gardencorev1beta1.LastOperationStateSucceeded))
}
