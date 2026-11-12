// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shoot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/events"
	"k8s.io/component-base/version"
	"k8s.io/utils/clock"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/apis/operations"
	operationsv1alpha1 "github.com/gardener/gardener/pkg/apis/operations/v1alpha1"
	apisutils "github.com/gardener/gardener/pkg/apis/utils"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/client/kubernetes/clientmap"
	"github.com/gardener/gardener/pkg/controllerutils"
	gardenerextensions "github.com/gardener/gardener/pkg/extensions"
	"github.com/gardener/gardener/pkg/features"
	"github.com/gardener/gardener/pkg/gardenlet/controller/shoot/shoot/helper"
	gardenletmetrics "github.com/gardener/gardener/pkg/gardenlet/metrics"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	botanistpkg "github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	"github.com/gardener/gardener/pkg/gardenlet/operation/garden"
	"github.com/gardener/gardener/pkg/utils"
	errorsutils "github.com/gardener/gardener/pkg/utils/errors"
	"github.com/gardener/gardener/pkg/utils/flow"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
	"github.com/gardener/gardener/pkg/utils/kubernetes/health"
	retryutils "github.com/gardener/gardener/pkg/utils/retry"
	versionutils "github.com/gardener/gardener/pkg/utils/version"
)

const taskID = "initializeOperation"

// Reconciler implements the main shoot reconciliation logic, i.e., creation, hibernation, migration and deletion.
type Reconciler struct {
	GardenClient                client.Client
	GardenAPIReader             client.Reader
	SeedClientSet               kubernetes.Interface
	ShootClientMap              clientmap.ClientMap
	Config                      gardenletconfigv1alpha1.GardenletConfiguration
	Recorder                    events.EventRecorder
	Identity                    *gardencorev1beta1.Gardener
	GardenClusterIdentity       string
	Clock                       clock.Clock
	ShootStateControllerEnabled bool
}

// Reconcile implements the main shoot reconciliation logic, i.e., creation, hibernation, migration and deletion.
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

	liveMigrationRole := v1beta1helper.LiveMigrationRoleNone
	if r.Config.SeedConfig != nil {
		liveMigrationRole = v1beta1helper.GetLiveMigrationRole(shoot, r.Config.SeedConfig.Name)
	}

	if responsibleSeedName := gardenerutils.GetResponsibleSeedName(shoot.Spec.SeedName, shoot.Status.SeedName); !v1beta1helper.IsShootSelfHosted(shoot.Spec.Provider.Workers) && responsibleSeedName != r.Config.SeedConfig.Name {
		if liveMigrationRole != v1beta1helper.LiveMigrationRoleDestination {
			log.Info("Skipping because Shoot is not managed by this gardenlet", "seedName", responsibleSeedName)
			return reconcile.Result{}, nil
		}
	}

	if shoot.DeletionTimestamp != nil {
		return r.deleteShoot(ctx, log, shoot)
	}

	if liveMigrationRole != v1beta1helper.LiveMigrationRoleNone || shoot.Status.LiveMigration != nil {
		return r.liveMigrateShoot(ctx, log, shoot, liveMigrationRole)
	}

	if v1beta1helper.ShouldPrepareShootForMigration(shoot) {
		return r.migrateShoot(ctx, log, shoot)
	}

	return r.reconcileShoot(ctx, log, shoot)
}

func (r *Reconciler) reconcileShoot(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot) (reconcile.Result, error) {
	var (
		operationType = helper.ComputeOperationType(shoot)
		isRestoring   = operationType == gardencorev1beta1.LastOperationTypeRestore
	)
	log = log.WithValues("operation", strings.ToLower(string(operationType)))

	if !controllerutil.ContainsFinalizer(shoot, gardencorev1beta1.GardenerName) {
		log.Info("Adding finalizer")
		if err := controllerutils.AddFinalizers(ctx, r.GardenClient, shoot, gardencorev1beta1.GardenerName); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed to add finalizer: %w", err)
		}
	}

	formerRetryCycleStartTime := new(metav1.NewTime(r.Clock.Now().UTC()))
	if shoot.Status.RetryCycleStartTime != nil {
		formerRetryCycleStartTime = shoot.Status.RetryCycleStartTime.DeepCopy()
	}

	o, result, err := r.prepareOperation(ctx, log, shoot)
	if err != nil || o == nil {
		return result, err
	}

	r.Recorder.Eventf(shoot, nil, corev1.EventTypeNormal, gardencorev1beta1.EventReconciling, gardencorev1beta1.EventActionReconcile, "%s Shoot cluster", utils.IifString(isRestoring, "Restoring", "Reconciling"))
	if flowErr := r.runReconcileShootFlow(ctx, o, operationType); flowErr != nil {
		r.Recorder.Eventf(shoot, nil, corev1.EventTypeWarning, gardencorev1beta1.EventReconcileError, gardencorev1beta1.EventActionReconcile, flowErr.Description)
		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, flowErr.Description, operationType, false, flowErr.LastErrors...)
		return reconcile.Result{}, errorsutils.WithSuppressed(errors.New(flowErr.Description), updateErr)
	}

	r.Recorder.Eventf(shoot, nil, corev1.EventTypeNormal, gardencorev1beta1.EventReconciled, gardencorev1beta1.EventActionReconcile, "%s Shoot cluster", utils.IifString(isRestoring, "Restored", "Reconciled"))
	if err := r.patchShootStatusOperationSuccess(ctx, shoot, operationType); err != nil {
		return reconcile.Result{}, err
	}

	if syncErr := r.syncClusterResourceToSeed(ctx, shoot, o.Garden.Project, o.Shoot.CloudProfile, o.GetSeed()); syncErr != nil {
		log.Error(syncErr, "Cluster resource sync to seed failed")

		// As the reconciliation flow has generally succeeded, the RetryCycleStartTime is already set to nil.
		// To retry the operation, including this Cluster resource sync, the former RetryCycleStartTime is re-applied.
		statusPatch := client.StrategicMergeFrom(shoot.DeepCopy())
		shoot.Status.RetryCycleStartTime = formerRetryCycleStartTime
		if statusUpdateErr := r.GardenClient.Status().Patch(ctx, shoot, statusPatch); statusUpdateErr != nil {
			return reconcile.Result{}, errorsutils.WithSuppressed(syncErr, statusUpdateErr)
		}

		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, syncErr.Error(), operationType, false, shoot.Status.LastErrors...)
		return reconcile.Result{}, errorsutils.WithSuppressed(syncErr, updateErr)
	}

	reportMetrics(shoot, operationType, r.Clock.Now().UTC().Sub(shoot.CreationTimestamp.UTC()))

	// determine when the next shoot reconciliation is supposed to happen
	result = helper.CalculateControllerInfos(o.GetSeed(), shoot, r.Clock, *r.Config.Controllers.Shoot).RequeueAfter
	nextReconciliation := r.Clock.Now().UTC().Add(result.RequeueAfter)

	log.Info("Shoot operation finished successfully, scheduling next reconciliation for Shoot", "requeueAfter", result.RequeueAfter, "nextReconciliation", nextReconciliation)
	return result, nil
}

func (r *Reconciler) migrateShoot(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot) (reconcile.Result, error) {
	log = log.WithValues("operation", "migrate")

	readyForMigrationConstraint := v1beta1helper.GetCondition(shoot.Status.Constraints, gardencorev1beta1.ShootReadyForMigration)
	if readyForMigrationConstraint == nil {
		return reconcile.Result{}, fmt.Errorf("waiting for confirmation that destination Seed is available to host the control plane of Shoot %s", shoot.GetName())
	}
	if readyForMigrationConstraint.Status != gardencorev1beta1.ConditionTrue {
		return reconcile.Result{}, fmt.Errorf("destination Seed is not available to host the control plane of Shoot %s: %s", shoot.GetName(), readyForMigrationConstraint.Message)
	}

	hasBastions, err := r.shootHasBastions(ctx, shoot)
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("failed to check for related Bastions: %w", err)
	}
	if hasBastions {
		hasBastionErr := errors.New("shoot has still Bastions")
		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, hasBastionErr.Error(), gardencorev1beta1.LastOperationTypeMigrate, false, shoot.Status.LastErrors...)
		return reconcile.Result{}, errorsutils.WithSuppressed(hasBastionErr, updateErr)
	}

	o, result, err := r.prepareOperation(ctx, log, shoot)
	if err != nil || o == nil {
		return result, err
	}

	r.Recorder.Eventf(shoot, nil, corev1.EventTypeNormal, gardencorev1beta1.EventPrepareMigration, gardencorev1beta1.EventActionMigrate, "Preparing Shoot cluster for migration")
	if flowErr := r.runMigrateShootFlow(ctx, o); flowErr != nil {
		r.Recorder.Eventf(shoot, nil, corev1.EventTypeWarning, gardencorev1beta1.EventMigrationPreparationFailed, gardencorev1beta1.EventActionMigrate, flowErr.Description)
		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, flowErr.Description, gardencorev1beta1.LastOperationTypeMigrate, false, flowErr.LastErrors...)
		return reconcile.Result{}, errorsutils.WithSuppressed(errors.New(flowErr.Description), updateErr)
	}

	return r.finalizeShootMigration(ctx, log, shoot, o)
}

func (r *Reconciler) liveMigrateShoot(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot, role v1beta1helper.LiveMigrationRole) (reconcile.Result, error) {
	log = log.WithValues("operation", "live-migrate", "liveMigrationRole", role)

	if role == v1beta1helper.LiveMigrationRoleNone && shoot.Status.LiveMigration != nil {
		if v1beta1helper.HasLiveMigrationAnnotation(shoot.Annotations) {
			patch := client.MergeFrom(shoot.DeepCopy())
			controllerutils.RemoveAllTasks(shoot.Annotations)
			delete(shoot.Annotations, v1beta1constants.AnnotationMigrationLiveMigrate)
			if err := r.GardenClient.Patch(ctx, shoot, patch); err != nil {
				return reconcile.Result{}, fmt.Errorf("failed to remove stale live migration annotation: %w", err)
			}
		}
		log.Info("Live control plane migration completed")
		return reconcile.Result{}, r.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeLiveMigrate)
	}

	if err := r.checkGardenletVersionParity(ctx, shoot, role); err != nil {
		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, err.Error(), gardencorev1beta1.LastOperationTypeLiveMigrate, false)
		return reconcile.Result{}, errorsutils.WithSuppressed(err, updateErr)
	}

	o, result, err := r.prepareOperation(ctx, log, shoot)
	if err != nil || o == nil {
		return result, err
	}

	if flowErr := r.runLiveMigrateShootFlow(ctx, o, role); flowErr != nil {
		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, flowErr.Description, gardencorev1beta1.LastOperationTypeLiveMigrate, false, flowErr.LastErrors...)
		return reconcile.Result{}, errorsutils.WithSuppressed(errors.New(flowErr.Description), updateErr)
	}

	if role == v1beta1helper.LiveMigrationRoleSource {
		log.Info("Live migration successful from source seed's perspective, destination seed will finalize migration")
		return reconcile.Result{}, nil
	}

	if err := r.finalizeLiveMigration(ctx, shoot); err != nil {
		return reconcile.Result{}, fmt.Errorf("failed to finalize live migration: %w", err)
	}

	r.Recorder.Eventf(shoot, nil, corev1.EventTypeNormal, gardencorev1beta1.EventLiveMigrated, gardencorev1beta1.EventActionLiveMigrate, "Live migrated Shoot cluster")
	log.Info("Live control plane migration completed")
	return reconcile.Result{}, r.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeLiveMigrate)
}

func (r *Reconciler) deleteShoot(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot) (reconcile.Result, error) {
	if !controllerutil.ContainsFinalizer(shoot, gardencorev1beta1.GardenerName) {
		return reconcile.Result{}, nil
	}

	log = log.WithValues("operation", "delete")

	// If the .status.uid field is empty, then we assume that there has never been any operation running for this shoot.
	// Gardenlet can directly finalize the shoot deletion since no resources need to be cleaned up.
	// This shortcut also allows users to delete shoot clusters that were wrongly configured in the first place, e.g. see https://github.com/gardener/gardener/issues/1926.
	if len(shoot.Status.UID) == 0 {
		log.Info("The `.status.uid` is empty, assuming Shoot cluster did never exist, deletion accepted")
		return r.finalizeShootDeletion(ctx, log, shoot)
	}

	operationType := v1beta1helper.ComputeOperationType(shoot.ObjectMeta, shoot.Status.LastOperation)

	hasBastions, err := r.shootHasBastions(ctx, shoot)
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("failed to check for related Bastions: %w", err)
	}
	if hasBastions {
		if v1beta1helper.ShootNeedsForceDeletion(shoot) {
			bastionsPatched, err := r.patchBastions(ctx, shoot)
			if err != nil {
				return reconcile.Result{}, err
			}

			if bastionsPatched {
				return reconcile.Result{RequeueAfter: 15 * time.Second}, nil
			}
		}

		hasBastionErr := errors.New("shoot has still Bastions")
		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, hasBastionErr.Error(), operationType, false, shoot.Status.LastErrors...)
		return reconcile.Result{}, errorsutils.WithSuppressed(hasBastionErr, updateErr)
	}

	// If the .status.lastOperation already indicates that the deletion is successful then we finalize it immediately.
	if shoot.Status.LastOperation != nil && shoot.Status.LastOperation.Type == gardencorev1beta1.LastOperationTypeDelete && shoot.Status.LastOperation.State == gardencorev1beta1.LastOperationStateSucceeded {
		log.Info("The `.status.lastOperation` indicates a successful deletion, deletion accepted")
		return r.finalizeShootDeletion(ctx, log, shoot)
	}

	o, result, err := r.prepareOperation(ctx, log, shoot)
	if err != nil || o == nil {
		return result, err
	}

	r.Recorder.Eventf(shoot, nil, corev1.EventTypeNormal, gardencorev1beta1.EventDeleting, gardencorev1beta1.EventActionDelete, "Deleting Shoot cluster")
	var flowErr *v1beta1helper.WrappedLastErrors

	if v1beta1helper.ShootNeedsForceDeletion(shoot) {
		flowErr = r.runForceDeleteShootFlow(ctx, log, o)
	} else {
		flowErr = r.runDeleteShootFlow(ctx, o)
	}
	if flowErr != nil {
		r.Recorder.Eventf(shoot, nil, corev1.EventTypeWarning, gardencorev1beta1.EventDeleteError, gardencorev1beta1.EventActionDelete, flowErr.Description)
		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, flowErr.Description, operationType, false, flowErr.LastErrors...)
		return reconcile.Result{}, errorsutils.WithSuppressed(errors.New(flowErr.Description), updateErr)
	}

	r.Recorder.Eventf(shoot, nil, corev1.EventTypeNormal, gardencorev1beta1.EventDeleted, gardencorev1beta1.EventActionDelete, "Deleted Shoot cluster")
	return r.finalizeShootDeletion(ctx, log, shoot)
}

func (r *Reconciler) prepareOperation(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot) (*operation.Operation, reconcile.Result, error) {
	// fetch related objects required for shoot operation
	project, _, err := gardenerutils.ProjectAndNamespaceFromReader(ctx, r.GardenClient, shoot.Namespace)
	if err != nil {
		return nil, reconcile.Result{}, err
	}
	if project == nil {
		return nil, reconcile.Result{}, fmt.Errorf("cannot find Project for namespace '%s'", shoot.Namespace)
	}

	cloudProfile, err := gardenerutils.GetCloudProfile(ctx, r.GardenClient, shoot)
	if err != nil {
		return nil, reconcile.Result{}, err
	}

	var seed *gardencorev1beta1.Seed
	if !v1beta1helper.IsShootSelfHosted(shoot.Spec.Provider.Workers) {
		seed = &gardencorev1beta1.Seed{ObjectMeta: metav1.ObjectMeta{Name: r.Config.SeedConfig.Name}}
		// always fetch the seed that this gardenlet is responsible for (instead of using spec.seedName),
		// it is never acting on a foreign seed (e.g., during control plane migration)
		if err := r.GardenClient.Get(ctx, client.ObjectKeyFromObject(seed), seed); err != nil {
			return nil, reconcile.Result{}, err
		}
	}

	var exposureClass *gardencorev1beta1.ExposureClass
	if shoot.Spec.ExposureClassName != nil {
		exposureClass = &gardencorev1beta1.ExposureClass{ObjectMeta: metav1.ObjectMeta{Name: *shoot.Spec.ExposureClassName}}
		if err := r.GardenClient.Get(ctx, client.ObjectKeyFromObject(exposureClass), exposureClass); err != nil {
			return nil, reconcile.Result{}, err
		}
	}

	i := helper.CalculateControllerInfos(seed, shoot, r.Clock, *r.Config.Controllers.Shoot)
	log.V(1).Info("Calculated infos", "infos", i)

	if !i.ShouldReconcileNow.Result {
		log.Info("Skipping shoot because it should not be reconciled right now", "reason", i.ShouldReconcileNow.Reason)

		if shoot.Status.LastOperation == nil {
			// If the last operation is nil, we initialize it with an empty object so that annotating the shoot
			// leads to a generation increase and thus a reconciliation.
			// This is important for the case when the shoot was created but never reconciled
			// e.g., because of temporarily disabled shoot reconciliations.
			statusPatch := client.StrategicMergeFrom(shoot.DeepCopy())
			shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{
				State: gardencorev1beta1.LastOperationStatePending,
			}
			if err := r.GardenClient.Status().Patch(ctx, shoot, statusPatch); err != nil {
				return nil, reconcile.Result{}, err
			}
		}

		if i.ShouldOnlySyncClusterResource {
			if syncErr := r.syncClusterResourceToSeed(ctx, shoot, project, cloudProfile, seed); syncErr != nil {
				log.Error(syncErr, "Failed syncing Cluster resource to Seed while Shoot should not be reconciled")
				updateErr := r.patchShootStatusOperationError(ctx, log, shoot, syncErr.Error(), i.OperationType, false, shoot.Status.LastErrors...)
				return nil, reconcile.Result{}, errorsutils.WithSuppressed(syncErr, updateErr)
			}
			return nil, i.RequeueAfter, nil
		}

		return nil, i.RequeueAfter, nil
	}

	if err := r.checkSeed(ctx, log, seed, shoot, i.OperationType); err != nil {
		log.Error(err, "Seed is not ready for Shoot operation")
		return nil, reconcile.Result{RequeueAfter: 15 * time.Second}, nil
	}

	technicalID := gardenerutils.ComputeTechnicalID(project.Name, shoot)
	if err := r.updateShootStatusOperationStart(ctx, shoot, seed, project.Name, technicalID, i.OperationType); err != nil {
		return nil, reconcile.Result{}, err
	}

	o, operationErr := r.initializeOperation(ctx, log, shoot, project, cloudProfile, seed, exposureClass)
	if operationErr != nil {
		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, fmt.Sprintf("Could not initialize a new operation for Shoot cluster: %s", operationErr.Error()), i.OperationType, false, lastErrorsOperationInitializationFailure(shoot.Status.LastErrors, operationErr)...)
		return nil, reconcile.Result{}, errorsutils.WithSuppressed(operationErr, updateErr)
	}

	if err := r.syncClusterResourceToSeed(ctx, shoot, project, cloudProfile, seed); err != nil {
		log.Error(err, "Shoot cannot be synced with seed")

		patch := client.MergeFrom(shoot.DeepCopy())
		shoot.Status.LastOperation.Description = errorsutils.TruncateOperationDescription(fmt.Sprintf("Shoot cannot be synced with Seed: %v", err))
		shoot.Status.LastOperation.LastUpdateTime = metav1.NewTime(r.Clock.Now().UTC())
		if patchErr := r.GardenClient.Status().Patch(ctx, shoot, patch); patchErr != nil {
			return nil, reconcile.Result{}, errorsutils.WithSuppressed(err, patchErr)
		}

		return nil, reconcile.Result{RequeueAfter: 15 * time.Second}, nil
	}

	return o, reconcile.Result{}, nil
}

func (r *Reconciler) initializeOperation(
	ctx context.Context,
	log logr.Logger,
	shoot *gardencorev1beta1.Shoot,
	project *gardencorev1beta1.Project,
	cloudProfile *gardencorev1beta1.CloudProfile,
	seed *gardencorev1beta1.Seed,
	exposureClass *gardencorev1beta1.ExposureClass,
) (
	*operation.Operation,
	error,
) {
	op, err := operation.Initialize(
		ctx,
		log,
		r.GardenAPIReader,
		r.GardenClient,
		r.SeedClientSet,
		r.ShootClientMap,
		&r.Config,
		r.Identity,
		r.GardenClusterIdentity,
		shoot,
		project,
		cloudProfile,
		seed,
		exposureClass,
	)
	if err != nil {
		return nil, err
	}

	// Only set UID once the operation was initialized successfully.
	// This serves as a marker in the lifecycle of a shoot that all necessary information is available to begin with the
	// cluster creation.
	// Likewise, if something was set up wrongly by users, they can proceed with the immediate deletion and Gardenlet
	// just removes the finalizer without creating the operation (which would anyway fail again).
	// See https://github.com/gardener/gardener/issues/1926 as an example.
	if len(shoot.Status.UID) == 0 {
		patch := client.MergeFrom(shoot.DeepCopy())
		shoot.Status.UID = shoot.UID
		return op, r.GardenClient.Status().Patch(ctx, shoot, patch)
	}
	return op, nil
}

func (r *Reconciler) syncClusterResourceToSeed(ctx context.Context, shoot *gardencorev1beta1.Shoot, project *gardencorev1beta1.Project, cloudProfile *gardencorev1beta1.CloudProfile, seed *gardencorev1beta1.Seed) error {
	clusterName := gardenerutils.ComputeTechnicalID(project.Name, shoot)
	if v1beta1helper.IsShootSelfHosted(shoot.Spec.Provider.Workers) {
		clusterName = metav1.NamespaceSystem
	}
	return gardenerextensions.SyncClusterResourceToSeed(ctx, r.SeedClientSet.Client(), clusterName, shoot, cloudProfile, seed)
}

func (r *Reconciler) checkSeed(ctx context.Context, log logr.Logger, seed *gardencorev1beta1.Seed, shoot *gardencorev1beta1.Shoot, operationType gardencorev1beta1.LastOperationType) error {
	log = log.WithValues("operation", "check-seed")
	if seed == nil {
		return nil
	}

	// Don't wait for the Seed to be ready if it is already marked for deletion. In this case
	// it will never get ready because the bootstrap loop is never executed again.
	// Don't block the Shoot deletion flow in this case to allow proper cleanup.
	if seed.DeletionTimestamp != nil {
		return nil
	}

	var seedError error

	// Check if the seed is up to date and has the expected gardener version.
	if err := health.CheckSeedIsUpToDate(seed, r.Identity); err != nil {
		seedError = fmt.Errorf("seed is not up to date: %w", err)
	}

	// Check if the seed is healthy and has all required conditions for hosting the shoot cluster.
	if falseConditions, err := health.CheckRequiredSeedConditions(seed); err != nil && seedError == nil {
		seedError = fmt.Errorf("error in seed conditions: %w", err)
	} else if len(falseConditions) > 0 {
		seedError = fmt.Errorf("seed has failing conditions: %v", slices.Collect(apisutils.TransformElements(
			falseConditions,
			func(condition gardencorev1beta1.Condition) string {
				return string(condition.Type)
			},
		)))
	}

	// Seed errors are usually intermediate but affect all shoots that are scheduled on the seed.
	// To prevent massive updates of all shoots on the seed in case of a seed failure, the shoot status is only patched if the error message differs from the last one that was set.
	if seedError != nil {
		errDescription := fmt.Sprintf("Shoot cannot be reconciled on seed: %v", seedError)
		if shoot.Status.LastOperation != nil && shoot.Status.LastOperation.Description == errDescription {
			// Do not patch the last operation again as a seed failure affects all shoots and this would potentially overload the etcd of the garden cluster.
			return seedError
		}

		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, errDescription, operationType, true, shoot.Status.LastErrors...)
		return errorsutils.WithSuppressed(seedError, updateErr)
	}

	return nil
}

func (r *Reconciler) finalizeShootMigration(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot, o *operation.Operation) (reconcile.Result, error) {
	log = log.WithValues("operation", "finalize-shoot-migration")
	if len(shoot.Status.UID) > 0 {
		if err := o.DeleteClusterResourceFromSeed(ctx); err != nil {
			lastErr := v1beta1helper.LastError(fmt.Sprintf("Could not delete Cluster resource in seed: %s", err))
			r.Recorder.Eventf(shoot, nil, corev1.EventTypeWarning, gardencorev1beta1.EventDeleteError, gardencorev1beta1.EventActionMigrate, lastErr.Description)
			updateErr := r.patchShootStatusOperationError(ctx, log, shoot, lastErr.Description, gardencorev1beta1.LastOperationTypeMigrate, false, *lastErr)
			return reconcile.Result{}, errorsutils.WithSuppressed(errors.New(lastErr.Description), updateErr)
		}
	}

	metaPatch := client.MergeFrom(shoot.DeepCopy())
	controllerutils.RemoveAllTasks(shoot.Annotations)
	if err := r.GardenClient.Patch(ctx, shoot, metaPatch); err != nil {
		return reconcile.Result{}, err
	}

	r.Recorder.Eventf(shoot, nil, corev1.EventTypeNormal, gardencorev1beta1.EventMigrationPrepared, gardencorev1beta1.EventActionMigrate, "Prepared Shoot cluster for migration")
	return reconcile.Result{}, r.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeMigrate)
}

func (r *Reconciler) finalizeShootDeletion(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot) (reconcile.Result, error) {
	log = log.WithValues("operation", "finalize-shoot-deletion")
	if cleanErr := r.deleteClusterResourceFromSeed(ctx, shoot); cleanErr != nil {
		lastErr := v1beta1helper.LastError(fmt.Sprintf("Could not delete Cluster resource in seed: %s", cleanErr))
		updateErr := r.patchShootStatusOperationError(ctx, log, shoot, lastErr.Description, gardencorev1beta1.LastOperationTypeDelete, false, *lastErr)
		r.Recorder.Eventf(shoot, nil, corev1.EventTypeWarning, gardencorev1beta1.EventDeleteError, gardencorev1beta1.EventActionDelete, lastErr.Description)
		return reconcile.Result{}, errorsutils.WithSuppressed(errors.New(lastErr.Description), updateErr)
	}

	return reconcile.Result{}, r.removeFinalizerFromShoot(ctx, log, shoot)
}

// deleteClusterResourceFromSeed deletes the `Cluster` extension resource for the shoot in the seed cluster.
func (r *Reconciler) deleteClusterResourceFromSeed(ctx context.Context, shoot *gardencorev1beta1.Shoot) error {
	if shoot.Status.TechnicalID == "" {
		return nil
	}
	cluster := &extensionsv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: shoot.Status.TechnicalID}}
	return client.IgnoreNotFound(r.SeedClientSet.Client().Delete(ctx, cluster))
}

func (r *Reconciler) removeFinalizerFromShoot(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot) error {
	operationType := gardencorev1beta1.LastOperationTypeDelete

	// this is necessary because the finalizerremoval admission plugin checks the status
	if err := r.patchShootStatusOperationSuccess(ctx, shoot, operationType); err != nil {
		return err
	}

	if controllerutil.ContainsFinalizer(shoot, gardencorev1beta1.GardenerName) {
		log.Info("Removing finalizer")
		if err := controllerutils.RemoveFinalizers(ctx, r.GardenClient, shoot, gardencorev1beta1.GardenerName); err != nil {
			r.Recorder.Eventf(shoot, nil, corev1.EventTypeWarning, gardencorev1beta1.EventDeleteError, gardencorev1beta1.EventActionDelete, "failed to remove finalizer: %v", err)
			return fmt.Errorf("failed to remove finalizer: %w", err)
		}
	}

	reportMetrics(shoot, operationType, r.Clock.Now().UTC().Sub(shoot.DeletionTimestamp.Time))

	// Wait until the above modifications are reflected in the cache to prevent unwanted reconcile
	// operations (sometimes the cache is not synced fast enough).
	return retryutils.UntilTimeout(ctx, time.Second, 30*time.Second, func(context.Context) (bool, error) {
		err := r.GardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)
		if apierrors.IsNotFound(err) {
			return retryutils.Ok()
		}
		if err != nil {
			return retryutils.SevereError(err)
		}
		lastOperation := shoot.Status.LastOperation
		if !sets.New(shoot.Finalizers...).Has(gardencorev1beta1.GardenerName) && lastOperation != nil && lastOperation.Type == gardencorev1beta1.LastOperationTypeDelete && lastOperation.State == gardencorev1beta1.LastOperationStateSucceeded {
			return retryutils.Ok()
		}
		return retryutils.MinorError(fmt.Errorf("shoot still has finalizer %s", gardencorev1beta1.GardenerName))
	})
}

func (r *Reconciler) newProgressReporter(reporterFn flow.ProgressReporterFn) flow.ProgressReporter {
	if r.Config.Controllers.Shoot != nil && r.Config.Controllers.Shoot.ProgressReportPeriod != nil {
		return flow.NewDelayingProgressReporter(clock.RealClock{}, reporterFn, r.Config.Controllers.Shoot.ProgressReportPeriod.Duration)
	}
	return flow.NewImmediateProgressReporter(reporterFn)
}

func (r *Reconciler) updateShootStatusOperationStart(
	ctx context.Context,
	shoot *gardencorev1beta1.Shoot,
	seed *gardencorev1beta1.Seed,
	projectName string,
	technicalID string,
	operationType gardencorev1beta1.LastOperationType,
) error {
	var (
		now                   = metav1.NewTime(r.Clock.Now().UTC())
		operationTypeSwitched bool
		description           string
	)

	switch operationType {
	case gardencorev1beta1.LastOperationTypeCreate, gardencorev1beta1.LastOperationTypeReconcile:
		description = "Reconciliation of Shoot cluster initialized."
		operationTypeSwitched = false

	case gardencorev1beta1.LastOperationTypeRestore:
		description = "Restoration of Shoot cluster initialized."
		operationTypeSwitched = false

	case gardencorev1beta1.LastOperationTypeMigrate:
		description = "Preparation of Shoot cluster for migration initialized."
		operationTypeSwitched = false

	case gardencorev1beta1.LastOperationTypeLiveMigrate:
		description = "Live migration of Shoot control plane initialized."
		operationTypeSwitched = false

	case gardencorev1beta1.LastOperationTypeDelete:
		description = "Deletion of Shoot cluster in progress."
		operationTypeSwitched = shoot.Status.LastOperation != nil && shoot.Status.LastOperation.Type != gardencorev1beta1.LastOperationTypeDelete
	}

	if shoot.Status.RetryCycleStartTime == nil ||
		shoot.Generation != shoot.Status.ObservedGeneration ||
		shoot.Status.Gardener.Version != version.Get().GitVersion ||
		operationTypeSwitched {
		shoot.Status.RetryCycleStartTime = &now
	}

	if len(shoot.Status.TechnicalID) == 0 {
		shoot.Status.TechnicalID = technicalID
	}

	if !equality.Semantic.DeepEqual(shoot.Status.SeedName, shoot.Spec.SeedName) &&
		operationType != gardencorev1beta1.LastOperationTypeMigrate &&
		operationType != gardencorev1beta1.LastOperationTypeLiveMigrate &&
		operationType != gardencorev1beta1.LastOperationTypeDelete {
		shoot.Status.SeedName = shoot.Spec.SeedName
	}

	// Due to an issue, the `status.hibernated` of a hibernated Shoot was incorrectly reset to `false` when the
	// migrate phase of its control plane migration succeeded. On the destination Seed the restore flow then wedged
	// because it thinks that the hibernation is disabled and assumes the Shoot is woken up. At the start of a
	// Restore operation the Shoot spec is authoritative and immutable, so if the spec requests hibernation we can
	// safely restore `status.hibernated` to `true` to unblock such Shoots.
	//
	// TODO(plkokanov): Remove this if block after gardener v1.156 has been released.
	if operationType == gardencorev1beta1.LastOperationTypeRestore && v1beta1helper.HibernationIsEnabled(shoot) {
		shoot.Status.IsHibernated = v1beta1helper.HibernationIsEnabled(shoot)
	}

	shoot.Status.LastErrors = v1beta1helper.DeleteLastErrorByTaskID(shoot.Status.LastErrors, taskID)
	shoot.Status.Gardener = *r.Identity
	shoot.Status.ObservedGeneration = shoot.Generation
	shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{
		Type:           operationType,
		State:          gardencorev1beta1.LastOperationStateProcessing,
		Progress:       0,
		Description:    description,
		LastUpdateTime: now,
	}

	k8sLess134, err := versionutils.CompareVersions(shoot.Spec.Kubernetes.Version, "<", "1.34")
	if err != nil {
		return fmt.Errorf("failed checking if Shoot k8s version is less than 1.34: %w", err)
	}

	var (
		operations        = v1beta1helper.GetShootGardenerOperations(shoot.Annotations)
		updatedOperations = slices.Clone(operations)
		caRotationStarted bool
	)

	for _, operation := range operations {
		switch operation {
		case v1beta1constants.OperationRotateCredentialsStart:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			startRotationCA(shoot, &now)
			caRotationStarted = true
			startRotationServiceAccountKey(shoot, &now)
			if v1beta1helper.ShootEnablesSSHAccess(shoot) {
				startRotationSSHKeypair(shoot, &now)
			}
			startRotationObservability(shoot, &now)
			startRotationETCDEncryptionKey(shoot, !k8sLess134, &now)
		case v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			startRotationCAWithoutWorkersRollout(shoot, &now)
			caRotationStarted = true
			startRotationServiceAccountKeyWithoutWorkersRollout(shoot, &now)
			if v1beta1helper.ShootEnablesSSHAccess(shoot) {
				startRotationSSHKeypair(shoot, &now)
			}
			startRotationObservability(shoot, &now)
			startRotationETCDEncryptionKey(shoot, !k8sLess134, &now)
		case v1beta1constants.OperationRotateCredentialsComplete:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			completeRotationCA(shoot, &now)
			completeRotationServiceAccountKey(shoot, &now)
			if v1beta1helper.ShootEnablesSSHAccess(shoot) {
				completeRotationSSHKeypair(shoot, &now)
			}
			if k8sLess134 {
				completeRotationETCDEncryptionKey(shoot, &now)
			}
		case v1beta1constants.OperationRotateCAStart:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			startRotationCA(shoot, &now)
			caRotationStarted = true
		case v1beta1constants.OperationRotateCAStartWithoutWorkersRollout:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			startRotationCAWithoutWorkersRollout(shoot, &now)
			caRotationStarted = true
		case v1beta1constants.OperationRotateCAComplete:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			completeRotationCA(shoot, &now)

		case v1beta1constants.ShootOperationRotateSSHKeypair:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			if v1beta1helper.ShootEnablesSSHAccess(shoot) {
				if v1beta1helper.GetShootSSHKeypairRotationPhase(shoot.Status.Credentials) == gardencorev1beta1.RotationPrepared {
					completeRotationSSHKeypair(shoot, &now)
				} else {
					startRotationSSHKeypair(shoot, &now)
				}
			}
		case v1beta1constants.OperationRotateSSHKeypairStart:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			if v1beta1helper.ShootEnablesSSHAccess(shoot) {
				startRotationSSHKeypair(shoot, &now)
			}
		case v1beta1constants.OperationRotateSSHKeypairComplete:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			if v1beta1helper.ShootEnablesSSHAccess(shoot) {
				completeRotationSSHKeypair(shoot, &now)
			}

		case v1beta1constants.OperationRotateObservabilityCredentials:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			startRotationObservability(shoot, &now)

		case v1beta1constants.OperationRotateServiceAccountKeyStart:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			startRotationServiceAccountKey(shoot, &now)
		case v1beta1constants.OperationRotateServiceAccountKeyStartWithoutWorkersRollout:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			startRotationServiceAccountKeyWithoutWorkersRollout(shoot, &now)
		case v1beta1constants.OperationRotateServiceAccountKeyComplete:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			completeRotationServiceAccountKey(shoot, &now)

		case v1beta1constants.OperationRotateETCDEncryptionKey:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			startRotationETCDEncryptionKey(shoot, true, &now)
		case v1beta1constants.OperationRotateETCDEncryptionKeyStart:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			startRotationETCDEncryptionKey(shoot, false, &now)
		case v1beta1constants.OperationRotateETCDEncryptionKeyComplete:
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			completeRotationETCDEncryptionKey(shoot, &now)
		}

		if strings.HasPrefix(operation, v1beta1constants.OperationRotateRolloutWorkers) {
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			poolNames := sets.NewString(strings.Split(strings.TrimPrefix(operation, v1beta1constants.OperationRotateRolloutWorkers+"="), ",")...)

			if v1beta1helper.GetShootCARotationPhase(shoot.Status.Credentials) == gardencorev1beta1.RotationWaitingForWorkersRollout {
				v1beta1helper.MutateShootCARotation(shoot, func(rotation *gardencorev1beta1.CARotation) {
					rotation.PendingWorkersRollouts = slices.DeleteFunc(rotation.PendingWorkersRollouts, func(rollout gardencorev1beta1.PendingWorkersRollout) bool {
						return poolNames.Has(rollout.Name)
					})
				})
			}

			if v1beta1helper.GetShootServiceAccountKeyRotationPhase(shoot.Status.Credentials) == gardencorev1beta1.RotationWaitingForWorkersRollout {
				v1beta1helper.MutateShootServiceAccountKeyRotation(shoot, func(rotation *gardencorev1beta1.ServiceAccountKeyRotation) {
					rotation.PendingWorkersRollouts = slices.DeleteFunc(rotation.PendingWorkersRollouts, func(rollout gardencorev1beta1.PendingWorkersRollout) bool {
						return poolNames.Has(rollout.Name)
					})
				})
			}
		}
		if strings.HasPrefix(operation, v1beta1constants.OperationRolloutWorkers) {
			updatedOperations = v1beta1helper.RemoveOperation(updatedOperations, operation)
			poolNames := sets.NewString(strings.Split(strings.TrimPrefix(operation, v1beta1constants.OperationRolloutWorkers+"="), ",")...)

			if poolNames.Has("*") {
				poolNames = sets.NewString()
				for _, pool := range shoot.Spec.Provider.Workers {
					poolNames.Insert(pool.Name)
				}
			}

			for poolName := range poolNames {
				machineDeploymentList := &machinev1alpha1.MachineDeploymentList{}
				if err := r.SeedClientSet.Client().List(ctx, machineDeploymentList, client.InNamespace(shoot.Status.TechnicalID), client.MatchingLabels{v1beta1constants.LabelWorkerPool: poolName}); err != nil {
					return fmt.Errorf("failed to list MachineDeployments for pool %s in namespace %s: %w", poolName, shoot.Status.TechnicalID, err)
				}

				if len(machineDeploymentList.Items) == 0 {
					return fmt.Errorf("no MachineDeployment found for worker pool %s in namespace %s", poolName, shoot.Status.TechnicalID)
				}

				// Annotate all MachineDeployments for this worker pool (one per zone in multi-zone setup)
				for i := range machineDeploymentList.Items {
					machineDeployment := &machineDeploymentList.Items[i]

					patch := client.MergeFrom(machineDeployment.DeepCopy())
					metav1.SetMetaDataAnnotation(&machineDeployment.Spec.Template.ObjectMeta, v1beta1constants.OperationRolloutWorkers, now.String())
					if err := r.SeedClientSet.Client().Patch(ctx, machineDeployment, patch); err != nil {
						return fmt.Errorf("failed to annotate MachineDeployment %s: %w", client.ObjectKeyFromObject(machineDeployment), err)
					}
				}
			}

			v1beta1helper.MutateShootWorkerPoolRollout(shoot, func(rollout *gardencorev1beta1.ManualWorkerPoolRollout) {
				workerRolloutInitiationTime := &now

				var pendingWorkersRollouts []gardencorev1beta1.PendingWorkersRollout
				for worker := range poolNames {
					pendingWorkersRollouts = append(pendingWorkersRollouts, gardencorev1beta1.PendingWorkersRollout{
						Name:               worker,
						LastInitiationTime: workerRolloutInitiationTime,
					})
				}

				rollout.PendingWorkersRollouts = append(rollout.PendingWorkersRollouts, pendingWorkersRollouts...)
			})
		}
	}

	removeNonExistentPoolsFromPendingWorkersRollouts(shoot, v1beta1helper.HibernationIsEnabled(shoot))

	if caRotationStarted && shoot.Annotations[v1beta1constants.AnnotationConfirmationMigrateInternalDomain] == "true" && seed != nil && features.DefaultFeatureGate.Enabled(features.MutableShootDomains) {
		startInternalDomainMigration(shoot, desiredInternalClusterDomain(shoot, seed, projectName))
	}

	etcdEncryptionRotationPhase := v1beta1helper.GetShootETCDEncryptionKeyRotationPhase(shoot.Status.Credentials)

	// TODO(AleksandarSavchev): Remove the k8s version check in a future release after support for Kubernetes v1.33 is dropped.
	// It is added to forcefully complete the etcd encryption key rotation, since the annotation to complete the rotation
	// is forbidden for clusters with k8s >= v1.34.
	if etcdEncryptionRotationPhase == gardencorev1beta1.RotationPrepared &&
		(v1beta1helper.ShouldETCDEncryptionKeyRotationBeAutoCompleteAfterPrepared(shoot.Status.Credentials) || !k8sLess134) {
		completeRotationETCDEncryptionKey(shoot, &now)
	}

	// Start encryption rotation when encryption provider type is changed.
	currentEncryptionProviderType := v1beta1helper.GetEncryptionProviderTypeInStatus(shoot.Status)
	if len(currentEncryptionProviderType) > 0 &&
		v1beta1helper.GetEncryptionProviderType(shoot.Spec.Kubernetes.KubeAPIServer) != currentEncryptionProviderType &&
		(etcdEncryptionRotationPhase == gardencorev1beta1.RotationCompleted || len(etcdEncryptionRotationPhase) == 0) {
		startRotationETCDEncryptionKey(shoot, true, &now)
	}

	if err := r.GardenClient.Status().Update(ctx, shoot); err != nil {
		return err
	}

	if len(operations) != len(updatedOperations) {
		patch := client.MergeFrom(shoot.DeepCopy())
		if len(updatedOperations) == 0 {
			delete(shoot.Annotations, v1beta1constants.GardenerOperation)
		} else {
			shoot.Annotations[v1beta1constants.GardenerOperation] = strings.Join(updatedOperations, v1beta1constants.GardenerOperationsSeparator)
		}
		if caRotationStarted {
			delete(shoot.Annotations, v1beta1constants.AnnotationConfirmationMigrateInternalDomain)
		}
		return r.GardenClient.Patch(ctx, shoot, patch)
	}

	return nil
}

func (r *Reconciler) patchShootStatusOperationSuccess(
	ctx context.Context,
	shoot *gardencorev1beta1.Shoot,
	operationType gardencorev1beta1.LastOperationType,
) error {
	var (
		now                        = metav1.NewTime(r.Clock.Now().UTC())
		description                string
		setConditionsToProgressing bool
	)

	switch operationType {
	case gardencorev1beta1.LastOperationTypeCreate, gardencorev1beta1.LastOperationTypeReconcile:
		description = "Shoot cluster has been successfully reconciled."
		setConditionsToProgressing = true

	case gardencorev1beta1.LastOperationTypeMigrate:
		description = "Shoot cluster has been successfully prepared for migration."
		setConditionsToProgressing = false

	case gardencorev1beta1.LastOperationTypeLiveMigrate:
		description = "Shoot control plane has been successfully live-migrated."
		setConditionsToProgressing = false

	case gardencorev1beta1.LastOperationTypeRestore:
		description = "Shoot cluster has been successfully restored."
		setConditionsToProgressing = true

	case gardencorev1beta1.LastOperationTypeDelete:
		description = "Shoot cluster has been successfully deleted."
		setConditionsToProgressing = false
	}

	patch := client.StrategicMergeFrom(shoot.DeepCopy())

	// During the migrate phase of control plane migration or during live control plane migration, the Cluster in the source Seed is deleted
	// before the operation succeeds. The Shoot spec is immutable and the `spec.hibernation.enabled` field cannot be changed during the operation.
	// Hence we do not need to check the Cluster resource whether hibernation is enabled or not.
	if operationType != gardencorev1beta1.LastOperationTypeMigrate && operationType != gardencorev1beta1.LastOperationTypeLiveMigrate {
		isHibernated, err := r.isHibernationActiveForShootInClusterResource(ctx, v1beta1helper.ControlPlaneNamespaceForShoot(shoot))
		if err != nil {
			return fmt.Errorf("error updating Shoot (%s/%s) after successful reconciliation when checking for active hibernation: %w", shoot.Namespace, shoot.Name, err)
		}
		shoot.Status.IsHibernated = isHibernated
	}

	if setConditionsToProgressing {
		for i, cond := range shoot.Status.Conditions {
			switch cond.Type {
			case gardencorev1beta1.ShootAPIServerAvailable,
				gardencorev1beta1.ShootControlPlaneHealthy,
				gardencorev1beta1.ShootObservabilityComponentsHealthy,
				gardencorev1beta1.ShootEveryNodeReady,
				gardencorev1beta1.ShootSystemComponentsHealthy:
				if cond.Status != gardencorev1beta1.ConditionFalse {
					shoot.Status.Conditions[i].Status = gardencorev1beta1.ConditionProgressing
					shoot.Status.Conditions[i].LastUpdateTime = metav1.Now()
				}
			}
		}
		for i, constr := range shoot.Status.Constraints {
			switch constr.Type {
			case gardencorev1beta1.ShootHibernationPossible,
				gardencorev1beta1.ShootMaintenancePreconditionsSatisfied:
				if constr.Status != gardencorev1beta1.ConditionFalse {
					shoot.Status.Constraints[i].Status = gardencorev1beta1.ConditionProgressing
					shoot.Status.Constraints[i].LastUpdateTime = metav1.Now()
				}
			}
		}
	}

	if operationType != gardencorev1beta1.LastOperationTypeDelete {
		shoot.Status.SeedName = shoot.Spec.SeedName
	}

	if operationType == gardencorev1beta1.LastOperationTypeLiveMigrate {
		shoot.Status.LiveMigration = nil
	}

	shoot.Status.RetryCycleStartTime = nil
	shoot.Status.LastErrors = nil
	shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{
		Type:           operationType,
		State:          gardencorev1beta1.LastOperationStateSucceeded,
		Progress:       100,
		Description:    description,
		LastUpdateTime: now,
	}

	switch v1beta1helper.GetShootCARotationPhase(shoot.Status.Credentials) {
	case gardencorev1beta1.RotationPreparing:
		if !manualInPlacePendingWorkersPresent(shoot.Status.InPlaceUpdates) {
			v1beta1helper.MutateShootCARotation(shoot, func(rotation *gardencorev1beta1.CARotation) {
				rotation.Phase = gardencorev1beta1.RotationPrepared
				rotation.LastInitiationFinishedTime = &now
			})
		}

	case gardencorev1beta1.RotationPreparingWithoutWorkersRollout:
		v1beta1helper.MutateShootCARotation(shoot, func(rotation *gardencorev1beta1.CARotation) {
			rotation.Phase = gardencorev1beta1.RotationWaitingForWorkersRollout
		})

	case gardencorev1beta1.RotationWaitingForWorkersRollout:
		if len(shoot.Status.Credentials.Rotation.CertificateAuthorities.PendingWorkersRollouts) == 0 && !manualInPlacePendingWorkersPresent(shoot.Status.InPlaceUpdates) {
			v1beta1helper.MutateShootCARotation(shoot, func(rotation *gardencorev1beta1.CARotation) {
				rotation.Phase = gardencorev1beta1.RotationPrepared
				rotation.LastInitiationFinishedTime = &now
			})
		}

	case gardencorev1beta1.RotationCompleting:
		v1beta1helper.MutateShootCARotation(shoot, func(rotation *gardencorev1beta1.CARotation) {
			rotation.Phase = gardencorev1beta1.RotationCompleted
			rotation.LastCompletionTime = &now
			rotation.LastInitiationFinishedTime = nil
			rotation.LastCompletionTriggeredTime = nil
		})
	}

	if shoot.Status.ManualWorkerPoolRollout != nil {
		v1beta1helper.MutateShootWorkerPoolRollout(shoot, func(rollout *gardencorev1beta1.ManualWorkerPoolRollout) {
			rollout.PendingWorkersRollouts = nil
		})
	}

	switch v1beta1helper.GetShootServiceAccountKeyRotationPhase(shoot.Status.Credentials) {
	case gardencorev1beta1.RotationPreparing:
		if !manualInPlacePendingWorkersPresent(shoot.Status.InPlaceUpdates) {
			v1beta1helper.MutateShootServiceAccountKeyRotation(shoot, func(rotation *gardencorev1beta1.ServiceAccountKeyRotation) {
				rotation.Phase = gardencorev1beta1.RotationPrepared
				rotation.LastInitiationFinishedTime = &now
			})
		}

	case gardencorev1beta1.RotationPreparingWithoutWorkersRollout:
		v1beta1helper.MutateShootServiceAccountKeyRotation(shoot, func(rotation *gardencorev1beta1.ServiceAccountKeyRotation) {
			rotation.Phase = gardencorev1beta1.RotationWaitingForWorkersRollout
		})

	case gardencorev1beta1.RotationWaitingForWorkersRollout:
		if len(shoot.Status.Credentials.Rotation.ServiceAccountKey.PendingWorkersRollouts) == 0 && !manualInPlacePendingWorkersPresent(shoot.Status.InPlaceUpdates) {
			v1beta1helper.MutateShootServiceAccountKeyRotation(shoot, func(rotation *gardencorev1beta1.ServiceAccountKeyRotation) {
				rotation.Phase = gardencorev1beta1.RotationPrepared
				rotation.LastInitiationFinishedTime = &now
			})
		}

	case gardencorev1beta1.RotationCompleting:
		v1beta1helper.MutateShootServiceAccountKeyRotation(shoot, func(rotation *gardencorev1beta1.ServiceAccountKeyRotation) {
			rotation.Phase = gardencorev1beta1.RotationCompleted
			rotation.LastCompletionTime = &now
			rotation.LastInitiationFinishedTime = nil
			rotation.LastCompletionTriggeredTime = nil
		})
	}

	switch v1beta1helper.GetShootETCDEncryptionKeyRotationPhase(shoot.Status.Credentials) {
	case gardencorev1beta1.RotationPreparing:
		v1beta1helper.MutateShootETCDEncryptionKeyRotation(shoot, func(rotation *gardencorev1beta1.ETCDEncryptionKeyRotation) {
			rotation.Phase = gardencorev1beta1.RotationPrepared
			rotation.LastInitiationFinishedTime = &now
		})

	case gardencorev1beta1.RotationCompleting:
		v1beta1helper.MutateShootETCDEncryptionKeyRotation(shoot, func(rotation *gardencorev1beta1.ETCDEncryptionKeyRotation) {
			rotation.Phase = gardencorev1beta1.RotationCompleted
			rotation.LastCompletionTime = &now
			rotation.LastInitiationFinishedTime = nil
			rotation.LastCompletionTriggeredTime = nil
			rotation.AutoCompleteAfterPrepared = nil
		})
	}

	switch v1beta1helper.GetShootSSHKeypairRotationPhase(shoot.Status.Credentials) {
	case gardencorev1beta1.RotationPreparing:
		v1beta1helper.MutateShootSSHKeypairRotation(shoot, func(rotation *gardencorev1beta1.ShootSSHKeypairRotation) {
			rotation.Phase = new(gardencorev1beta1.RotationPrepared)
			rotation.LastInitiationFinishedTime = &now
		})
	case gardencorev1beta1.RotationCompleting:
		v1beta1helper.MutateShootSSHKeypairRotation(shoot, func(rotation *gardencorev1beta1.ShootSSHKeypairRotation) {
			rotation.Phase = new(gardencorev1beta1.RotationCompleted)
			rotation.LastCompletionTime = &now
			rotation.LastInitiationFinishedTime = nil
			rotation.LastCompletionTriggeredTime = nil
		})
	case "":
		// Finish rotations initiated before the two-phase lifecycle was introduced.
		if v1beta1helper.IsShootSSHKeypairRotationInitiationTimeAfterLastCompletionTime(shoot.Status.Credentials) {
			v1beta1helper.MutateShootSSHKeypairRotation(shoot, func(rotation *gardencorev1beta1.ShootSSHKeypairRotation) {
				rotation.Phase = new(gardencorev1beta1.RotationPrepared)
				rotation.LastInitiationFinishedTime = &now
			})
		}
	}

	if v1beta1helper.IsShootObservabilityRotationInitiationTimeAfterLastCompletionTime(shoot.Status.Credentials) {
		v1beta1helper.MutateObservabilityRotation(shoot, func(rotation *gardencorev1beta1.ObservabilityRotation) {
			rotation.LastCompletionTime = &now
		})
	}

	if shoot.Status.Credentials != nil && shoot.Status.Credentials.Rotation != nil {
		if !v1beta1helper.ShootEnablesSSHAccess(shoot) {
			shoot.Status.Credentials.Rotation.SSHKeypair = nil
		}
	}

	return r.GardenClient.Status().Patch(ctx, shoot, patch)
}

func (r *Reconciler) patchShootStatusOperationError(
	ctx context.Context,
	log logr.Logger,
	shoot *gardencorev1beta1.Shoot,
	description string,
	operationType gardencorev1beta1.LastOperationType,
	forceRetry bool,
	lastErrors ...gardencorev1beta1.LastError,
) error {
	var (
		now          = metav1.NewTime(r.Clock.Now().UTC())
		state        = gardencorev1beta1.LastOperationStateError
		willNotRetry = v1beta1helper.HasNonRetryableErrorCode(lastErrors...) || utils.HasTimeElapsed(shoot.Status.RetryCycleStartTime, r.Config.Controllers.Shoot.RetryDuration.Duration)
	)

	statusPatch := client.StrategicMergeFrom(shoot.DeepCopy())

	if willNotRetry && !forceRetry {
		state = gardencorev1beta1.LastOperationStateFailed
		shoot.Status.RetryCycleStartTime = nil
	} else {
		description += errorsutils.OperationWillBeRetried
	}

	shoot.Status.Gardener = *r.Identity
	shoot.Status.LastErrors = errorsutils.TruncateLastErrors(lastErrors, log)

	if shoot.Status.LastOperation == nil {
		shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{}
	}
	shoot.Status.LastOperation.Type = operationType
	shoot.Status.LastOperation.State = state
	shoot.Status.LastOperation.Description = errorsutils.TruncateOperationDescription(description)
	shoot.Status.LastOperation.LastUpdateTime = now

	return r.GardenClient.Status().Patch(ctx, shoot, statusPatch)
}

func removeNonExistentPoolsFromPendingWorkersRollouts(shoot *gardencorev1beta1.Shoot, hibernationEnabled bool) {
	if (shoot.Status.Credentials == nil || shoot.Status.Credentials.Rotation == nil) && (shoot.Status.InPlaceUpdates == nil || shoot.Status.InPlaceUpdates.PendingWorkerUpdates == nil) {
		return
	}

	poolNames := sets.New[string]()
	if !hibernationEnabled {
		for _, pool := range shoot.Spec.Provider.Workers {
			poolNames.Insert(pool.Name)
		}
	}

	if shoot.Status.Credentials != nil && shoot.Status.Credentials.Rotation != nil {
		if shoot.Status.Credentials.Rotation.CertificateAuthorities != nil {
			shoot.Status.Credentials.Rotation.CertificateAuthorities.PendingWorkersRollouts = slices.DeleteFunc(shoot.Status.Credentials.Rotation.CertificateAuthorities.PendingWorkersRollouts, func(rollout gardencorev1beta1.PendingWorkersRollout) bool {
				return !poolNames.Has(rollout.Name)
			})
		}

		if shoot.Status.Credentials.Rotation.ServiceAccountKey != nil {
			shoot.Status.Credentials.Rotation.ServiceAccountKey.PendingWorkersRollouts = slices.DeleteFunc(shoot.Status.Credentials.Rotation.ServiceAccountKey.PendingWorkersRollouts, func(rollout gardencorev1beta1.PendingWorkersRollout) bool {
				return !poolNames.Has(rollout.Name)
			})
		}
	}

	if shoot.Status.InPlaceUpdates != nil {
		if shoot.Status.InPlaceUpdates.PendingWorkerUpdates != nil {
			shoot.Status.InPlaceUpdates.PendingWorkerUpdates.AutoInPlaceUpdate = slices.DeleteFunc(shoot.Status.InPlaceUpdates.PendingWorkerUpdates.AutoInPlaceUpdate, func(workerName string) bool {
				return !poolNames.Has(workerName)
			})

			shoot.Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate = slices.DeleteFunc(shoot.Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate, func(workerName string) bool {
				return !poolNames.Has(workerName)
			})

			if len(shoot.Status.InPlaceUpdates.PendingWorkerUpdates.AutoInPlaceUpdate) == 0 && len(shoot.Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate) == 0 {
				shoot.Status.InPlaceUpdates.PendingWorkerUpdates = nil
				if len(shoot.Status.InPlaceUpdates.WorkerPoolToHashMap) == 0 {
					shoot.Status.InPlaceUpdates = nil
				}
			}
		} else if len(shoot.Status.InPlaceUpdates.WorkerPoolToHashMap) == 0 {
			shoot.Status.InPlaceUpdates = nil
		}
	}

	if shoot.Status.ManualWorkerPoolRollout != nil && shoot.Status.ManualWorkerPoolRollout.PendingWorkersRollouts != nil {
		shoot.Status.ManualWorkerPoolRollout.PendingWorkersRollouts = slices.DeleteFunc(shoot.Status.ManualWorkerPoolRollout.PendingWorkersRollouts, func(rollout gardencorev1beta1.PendingWorkersRollout) bool {
			return !poolNames.Has(rollout.Name)
		})
	}
}

func (r *Reconciler) shootHasBastions(ctx context.Context, shoot *gardencorev1beta1.Shoot) (bool, error) {
	return kubernetesutils.ResourcesExist(ctx, r.GardenClient, &operationsv1alpha1.BastionList{}, r.GardenClient.Scheme(), client.MatchingFields{operations.BastionShootName: shoot.Name})
}

// isHibernationActiveForShootInClusterResource uses the Cluster resource in the Seed to determine whether the Shoot is hibernated
// The Cluster contains the actual or "active" spec of the Shoot resource for this reconciliation
// as the Shoot resources field `spec.hibernation.enabled` might have changed during the reconciliation.
func (r *Reconciler) isHibernationActiveForShootInClusterResource(ctx context.Context, clusterName string) (bool, error) {
	cluster, err := gardenerextensions.GetCluster(ctx, r.SeedClientSet.Client(), clusterName)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	shoot := cluster.Shoot
	if shoot == nil {
		return false, fmt.Errorf("shoot is missing in cluster resource %q", clusterName)
	}

	return v1beta1helper.HibernationIsEnabled(shoot), nil
}

func lastErrorsOperationInitializationFailure(lastErrors []gardencorev1beta1.LastError, err error) []gardencorev1beta1.LastError {
	var incompleteDNSConfigError *gardenerutils.IncompleteDNSConfigError

	if errors.As(err, &incompleteDNSConfigError) {
		return v1beta1helper.UpsertLastError(lastErrors, gardencorev1beta1.LastError{
			TaskID:      new(taskID),
			Description: err.Error(),
			Codes:       []gardencorev1beta1.ErrorCode{gardencorev1beta1.ErrorConfigurationProblem},
		})
	}

	return lastErrors
}

func needsControlPlaneDeployment(ctx context.Context, o *operation.Operation, infrastructure *extensionsv1alpha1.Infrastructure) (bool, error) {
	var (
		namespace = o.Shoot.ControlPlaneNamespace
		name      = o.Shoot.GetInfo().Name
	)

	// If the `ControlPlane` resource no longer exist then we don't want to re-deploy it.
	exists, markedForDeletion, err := extensionResourceStillExists(ctx, o.SeedClientSet.APIReader(), &extensionsv1alpha1.ControlPlane{}, namespace, name)
	if err != nil {
		return false, err
	}

	switch {
	// treat `ControlPlane` in deletion as if it is already gone. If it is marked for deletion, we also shouldn't wait
	// for it to be reconciled, as it can potentially block the whole deletion flow (deletion depends on other control
	// plane components like kcm and grm) which are scaled up later in the flow
	case !exists || markedForDeletion:
		return false, nil
	// The infrastructure resource has not been found, no need to redeploy the control plane
	case infrastructure == nil:
		return false, nil
	// The infrastructure resource has been found with a non-nil provider status, so redeploy the control plane
	case infrastructure.Status.ProviderStatus != nil:
		return true, nil
	default:
		return false, nil
	}
}

func (r *Reconciler) patchBastions(ctx context.Context, shoot *gardencorev1beta1.Shoot) (bool, error) {
	var (
		fns             []flow.TaskFn
		bastions        = &operationsv1alpha1.BastionList{}
		bastionsPatched bool
	)

	if err := r.GardenClient.List(ctx, bastions, client.MatchingFields{operations.BastionShootName: shoot.Name}); err != nil {
		return false, fmt.Errorf("failed to list related Bastions: %w", err)
	}

	for _, b := range bastions.Items {
		bastion := b

		if !kubernetesutils.HasMetaDataAnnotation(&bastion, v1beta1constants.AnnotationConfirmationForceDeletion, "true") {
			fns = append(fns, func(ctx context.Context) error {
				patch := client.MergeFrom(bastion.DeepCopy())
				metav1.SetMetaDataAnnotation(&bastion.ObjectMeta, v1beta1constants.AnnotationConfirmationForceDeletion, "true")
				if err := r.GardenClient.Patch(ctx, &bastion, patch); err != nil {
					return fmt.Errorf("failed to patch bastion %s: %w", client.ObjectKeyFromObject(&bastion), err)
				}
				bastionsPatched = true
				return nil
			})
		}
	}

	if err := flow.Parallel(fns...)(ctx); err != nil {
		return false, fmt.Errorf("failed to patch Bastions: %w", err)
	}

	return bastionsPatched, nil
}

func extensionResourceStillExists(ctx context.Context, reader client.Reader, obj client.Object, namespace, name string) (bool, bool, error) {
	if err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj); err != nil {
		if apierrors.IsNotFound(err) {
			return false, false, nil
		}
		return false, false, err
	}
	return true, obj.GetDeletionTimestamp() != nil, nil
}

func checkIfSeedNamespaceExists(ctx context.Context, o *operation.Operation, botanist *botanistpkg.Botanist) error {
	botanist.SeedNamespaceObject = &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: o.Shoot.ControlPlaneNamespace}}
	if err := botanist.SeedClientSet.APIReader().Get(ctx, client.ObjectKeyFromObject(botanist.SeedNamespaceObject), botanist.SeedNamespaceObject); err != nil {
		if apierrors.IsNotFound(err) {
			o.Logger.Info("Did not find namespace in the Seed cluster", "namespace", client.ObjectKeyFromObject(o.SeedNamespaceObject))
			return nil
		}
		return err
	}
	return nil
}

func desiredInternalClusterDomain(shoot *gardencorev1beta1.Shoot, seed *gardencorev1beta1.Seed, projectName string) *string {
	seedDomains := garden.SeedInternalDomains(seed)
	if len(seedDomains) == 0 || !v1beta1helper.SeedInternalDomainEnabled(seed.Spec.DNS) {
		return nil
	}

	return gardenerutils.ConstructInternalClusterDomain(shoot.Name, projectName, &gardenerutils.Domain{Domain: seedDomains[0].Domain})
}

func startInternalDomainMigration(shoot *gardencorev1beta1.Shoot, desiredDomain *string) {
	var appliedAddress *gardencorev1beta1.ShootAdvertisedAddress
	if i := slices.IndexFunc(shoot.Status.AdvertisedAddresses, isInternalAddress); i >= 0 {
		appliedAddress = &shoot.Status.AdvertisedAddresses[i]
	}

	var appliedDomain *string
	if appliedAddress != nil {
		appliedDomain = new(v1beta1helper.GetDomainFromAPIServerURL(appliedAddress.URL))
	}
	if len(shoot.Status.AdvertisedAddresses) == 0 || ptr.Equal(appliedDomain, desiredDomain) {
		return
	}

	var (
		addresses       []gardencorev1beta1.ShootAdvertisedAddress
		externalAddress *gardencorev1beta1.ShootAdvertisedAddress
	)
	for _, address := range shoot.Status.AdvertisedAddresses {
		switch address.Name {
		case v1beta1constants.AdvertisedAddressInternal, v1beta1constants.AdvertisedAddressPriorInternal, v1beta1constants.AdvertisedAddressPriorServiceAccountIssuer:
		case v1beta1constants.AdvertisedAddressExternal:
			externalAddress = &address
			addresses = append(addresses, address)
		default:
			addresses = append(addresses, address)
		}
	}
	if desiredDomain != nil {
		addresses = append(addresses, gardencorev1beta1.ShootAdvertisedAddress{
			Name: v1beta1constants.AdvertisedAddressInternal,
			URL:  "https://" + v1beta1helper.GetAPIServerDomain(*desiredDomain),
		})
	}
	if appliedAddress != nil {
		addresses = append(addresses, gardencorev1beta1.ShootAdvertisedAddress{Name: v1beta1constants.AdvertisedAddressPriorInternal, URL: appliedAddress.URL})
	} else if externalAddress != nil {
		// Without a prior internal domain, the domains do not contain the default issuer that the new internal domain
		// replaces. It is derived from the external domain, also if the shoot uses a custom or managed issuer.
		addresses = append(addresses, gardencorev1beta1.ShootAdvertisedAddress{Name: v1beta1constants.AdvertisedAddressPriorServiceAccountIssuer, URL: externalAddress.URL})
	}
	shoot.Status.AdvertisedAddresses = addresses
}

func isInternalAddress(address gardencorev1beta1.ShootAdvertisedAddress) bool {
	return address.Name == v1beta1constants.AdvertisedAddressInternal
}

func startRotationCA(shoot *gardencorev1beta1.Shoot, now *metav1.Time) {
	v1beta1helper.MutateShootCARotation(shoot, func(rotation *gardencorev1beta1.CARotation) {
		rotation.Phase = gardencorev1beta1.RotationPreparing
		rotation.LastInitiationTime = now
		rotation.LastInitiationFinishedTime = nil
		rotation.LastCompletionTriggeredTime = nil
	})
}

func startRotationCAWithoutWorkersRollout(shoot *gardencorev1beta1.Shoot, now *metav1.Time) {
	v1beta1helper.MutateShootCARotation(shoot, func(rotation *gardencorev1beta1.CARotation) {
		var pendingWorkersRollouts []gardencorev1beta1.PendingWorkersRollout
		for _, worker := range shoot.Spec.Provider.Workers {
			pendingWorkersRollouts = append(pendingWorkersRollouts, gardencorev1beta1.PendingWorkersRollout{
				Name:               worker.Name,
				LastInitiationTime: rotation.LastInitiationTime,
			})
		}
		rotation.PendingWorkersRollouts = pendingWorkersRollouts

		rotation.Phase = gardencorev1beta1.RotationPreparingWithoutWorkersRollout
		rotation.LastInitiationTime = now
		rotation.LastInitiationFinishedTime = nil
		rotation.LastCompletionTriggeredTime = nil
	})
}

func completeRotationCA(shoot *gardencorev1beta1.Shoot, now *metav1.Time) {
	v1beta1helper.MutateShootCARotation(shoot, func(rotation *gardencorev1beta1.CARotation) {
		rotation.Phase = gardencorev1beta1.RotationCompleting
		rotation.LastCompletionTriggeredTime = now
	})
}

func startRotationServiceAccountKey(shoot *gardencorev1beta1.Shoot, now *metav1.Time) {
	v1beta1helper.MutateShootServiceAccountKeyRotation(shoot, func(rotation *gardencorev1beta1.ServiceAccountKeyRotation) {
		rotation.Phase = gardencorev1beta1.RotationPreparing
		rotation.LastInitiationTime = now
		rotation.LastInitiationFinishedTime = nil
		rotation.LastCompletionTriggeredTime = nil
	})
}

func startRotationServiceAccountKeyWithoutWorkersRollout(shoot *gardencorev1beta1.Shoot, now *metav1.Time) {
	v1beta1helper.MutateShootServiceAccountKeyRotation(shoot, func(rotation *gardencorev1beta1.ServiceAccountKeyRotation) {
		var pendingWorkersRollouts []gardencorev1beta1.PendingWorkersRollout
		for _, worker := range shoot.Spec.Provider.Workers {
			pendingWorkersRollouts = append(pendingWorkersRollouts, gardencorev1beta1.PendingWorkersRollout{
				Name:               worker.Name,
				LastInitiationTime: rotation.LastInitiationTime,
			})
		}
		rotation.PendingWorkersRollouts = pendingWorkersRollouts

		rotation.Phase = gardencorev1beta1.RotationPreparingWithoutWorkersRollout
		rotation.LastInitiationTime = now
		rotation.LastInitiationFinishedTime = nil
		rotation.LastCompletionTriggeredTime = nil
	})
}

func completeRotationServiceAccountKey(shoot *gardencorev1beta1.Shoot, now *metav1.Time) {
	v1beta1helper.MutateShootServiceAccountKeyRotation(shoot, func(rotation *gardencorev1beta1.ServiceAccountKeyRotation) {
		rotation.Phase = gardencorev1beta1.RotationCompleting
		rotation.LastCompletionTriggeredTime = now
	})
}

func startRotationETCDEncryptionKey(shoot *gardencorev1beta1.Shoot, autoCompleteAfterPrepared bool, now *metav1.Time) {
	v1beta1helper.MutateShootETCDEncryptionKeyRotation(shoot, func(rotation *gardencorev1beta1.ETCDEncryptionKeyRotation) {
		rotation.Phase = gardencorev1beta1.RotationPreparing
		rotation.LastInitiationTime = now
		rotation.LastInitiationFinishedTime = nil
		rotation.LastCompletionTriggeredTime = nil
		rotation.AutoCompleteAfterPrepared = new(autoCompleteAfterPrepared)
	})
}

func completeRotationETCDEncryptionKey(shoot *gardencorev1beta1.Shoot, now *metav1.Time) {
	v1beta1helper.MutateShootETCDEncryptionKeyRotation(shoot, func(rotation *gardencorev1beta1.ETCDEncryptionKeyRotation) {
		rotation.Phase = gardencorev1beta1.RotationCompleting
		rotation.LastCompletionTriggeredTime = now
	})
}

func startRotationSSHKeypair(shoot *gardencorev1beta1.Shoot, now *metav1.Time) {
	v1beta1helper.MutateShootSSHKeypairRotation(shoot, func(rotation *gardencorev1beta1.ShootSSHKeypairRotation) {
		rotation.Phase = new(gardencorev1beta1.RotationPreparing)
		rotation.LastInitiationTime = now
		rotation.LastInitiationFinishedTime = nil
		rotation.LastCompletionTriggeredTime = nil
	})
}

func completeRotationSSHKeypair(shoot *gardencorev1beta1.Shoot, now *metav1.Time) {
	v1beta1helper.MutateShootSSHKeypairRotation(shoot, func(rotation *gardencorev1beta1.ShootSSHKeypairRotation) {
		rotation.Phase = new(gardencorev1beta1.RotationCompleting)
		rotation.LastCompletionTriggeredTime = now
	})
}

func startRotationObservability(shoot *gardencorev1beta1.Shoot, now *metav1.Time) {
	v1beta1helper.MutateObservabilityRotation(shoot, func(rotation *gardencorev1beta1.ObservabilityRotation) {
		rotation.LastInitiationTime = now
	})
}

func reportMetrics(shoot *gardencorev1beta1.Shoot, operationType gardencorev1beta1.LastOperationType, duration time.Duration) {
	if operationType != gardencorev1beta1.LastOperationTypeCreate && operationType != gardencorev1beta1.LastOperationTypeDelete {
		return
	}

	var (
		workerless = utils.IifString(v1beta1helper.IsWorkerless(shoot), "true", "false")
		hibernated = utils.IifString(v1beta1helper.HibernationIsEnabled(shoot), "true", "false")
	)

	gardenletmetrics.ShootOperationDurationSeconds.
		WithLabelValues(string(operationType), workerless, hibernated).
		Observe(duration.Seconds())
}

func manualInPlacePendingWorkersPresent(inPlaceUpdates *gardencorev1beta1.InPlaceUpdatesStatus) bool {
	return inPlaceUpdates != nil && inPlaceUpdates.PendingWorkerUpdates != nil && len(inPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate) > 0
}
