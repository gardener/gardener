// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package maintenance

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/clock"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	controllermanagerconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/controllermanager/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	"github.com/gardener/gardener/pkg/controllermanager/controller/shoot/maintenance/helper"
	"github.com/gardener/gardener/pkg/controllerutils"
	celutils "github.com/gardener/gardener/pkg/utils/cel"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	admissionpluginsvalidation "github.com/gardener/gardener/pkg/utils/validation/admissionplugins"
	featuresvalidation "github.com/gardener/gardener/pkg/utils/validation/features"
	versionutils "github.com/gardener/gardener/pkg/utils/version"
)

// Reconciler reconciles Shoots and maintains them by updating versions or triggering operations.
type Reconciler struct {
	Client   client.Client
	Config   controllermanagerconfigv1alpha1.ShootMaintenanceControllerConfiguration
	Clock    clock.Clock
	Recorder events.EventRecorder
	// CELCompiler compiles the compatibility rules of ExtensionProfile versions.
	CELCompiler *celutils.Compiler
}

// Reconcile reconciles Shoots and maintains them by updating versions or triggering operations.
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

	if shoot.DeletionTimestamp != nil {
		log.V(1).Info("Skipping Shoot because it is marked for deletion")
		return reconcile.Result{}, nil
	}

	requeueAfter, nextMaintenance := requeueAfterDuration(shoot)

	if !mustMaintainNow(shoot, r.Clock) {
		log.V(1).Info("Skipping Shoot because it doesn't need to be maintained now")
		log.V(1).Info("Scheduled next maintenance for Shoot", "duration", requeueAfter.Round(time.Minute), "nextMaintenance", nextMaintenance.Round(time.Minute))
		return reconcile.Result{RequeueAfter: requeueAfter}, nil
	}

	if err := r.reconcile(ctx, log, shoot); err != nil {
		return reconcile.Result{}, err
	}

	log.V(1).Info("Scheduled next maintenance for Shoot", "duration", requeueAfter.Round(time.Minute), "nextMaintenance", nextMaintenance.Round(time.Minute))
	return reconcile.Result{RequeueAfter: requeueAfter}, nil
}

func requeueAfterDuration(shoot *gardencorev1beta1.Shoot) (time.Duration, time.Time) {
	var (
		now             = time.Now()
		window          = gardenerutils.EffectiveShootMaintenanceTimeWindow(shoot)
		duration        = window.RandomDurationUntilNext(now, false)
		nextMaintenance = time.Now().UTC().Add(duration)
	)

	return duration, nextMaintenance
}

// updateResult represents the result of a Kubernetes or Machine image maintenance operation
// Such maintenance operations can fail if a version must be updated, but the GCM cannot find a suitable version to update to.
// Note: the updates might still be rejected by APIServer validation.
type updateResult struct {
	// description states what the maintenance operation did, or why it failed if isSuccessful is false.
	description string
	// reason states why the maintenance operation was performed in the first place. It must not be used for stating
	// why the operation failed, see description.
	reason       string
	isSuccessful bool
}

func (r *Reconciler) reconcile(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot) error {
	log.Info("Maintaining Shoot")

	now := metav1.Time{Time: r.Clock.Now()}

	var (
		maintainedShoot = shoot.DeepCopy()
		// for maintenance operations unrelated to machine images and Kubernetes versions
		operations []string
		err        error
	)

	workerToKubernetesUpdate := make(map[string]updateResult)
	workerToMachineImageUpdate := make(map[string]updateResult)

	cloudProfile, err := gardenerutils.GetCloudProfile(ctx, r.Client, shoot)
	if err != nil {
		return err
	}

	if !v1beta1helper.IsWorkerless(shoot) && v1beta1helper.HasManagedInfrastructure(shoot) {
		workerToMachineImageUpdate, err = maintainMachineImages(log, maintainedShoot, cloudProfile)
		if err != nil {
			// continue execution to allow the kubernetes version update
			log.Error(err, "Failed to maintain Shoot machine images")
		}
	}

	kubernetesControlPlaneUpdate, err := maintainKubernetesVersion(log, maintainedShoot.Spec.Kubernetes.Version, maintainedShoot.Spec.Maintenance.AutoUpdate.KubernetesVersion, cloudProfile, func(v string) (string, error) {
		maintainedShoot.Spec.Kubernetes.Version = v
		return v, nil
	})
	if err != nil {
		// continue execution to allow the machine image version update and Kubernetes updates to worker pools
		log.Error(err, "Failed to maintain Shoot kubernetes version")
	}

	credentialsToRotationUpdate := computeCredentialsToRotationResults(log, maintainedShoot, metav1.Time{Time: r.Clock.Now()})

	oldShootKubernetesVersion, err := semver.NewVersion(shoot.Spec.Kubernetes.Version)
	if err != nil {
		return err
	}

	shootKubernetesVersion, err := semver.NewVersion(maintainedShoot.Spec.Kubernetes.Version)
	if err != nil {
		return err
	}

	// Set the .spec.kubernetes.kubeAPIServer.enableAnonymousAuthentication field to nil, when Shoot cluster is being forcefully updated to K8s >= 1.35.
	// Gardener forbids setting the field for Shoots with K8s 1.35+.
	{
		oldK8sLess135, _ := versionutils.CheckVersionMeetsConstraint(oldShootKubernetesVersion.String(), "< 1.35")
		newK8sGreaterEqual135, _ := versionutils.CheckVersionMeetsConstraint(shootKubernetesVersion.String(), ">= 1.35")
		if oldK8sLess135 && newK8sGreaterEqual135 {
			if maintainedShoot.Spec.Kubernetes.KubeAPIServer != nil && maintainedShoot.Spec.Kubernetes.KubeAPIServer.EnableAnonymousAuthentication != nil {
				maintainedShoot.Spec.Kubernetes.KubeAPIServer.EnableAnonymousAuthentication = nil

				reason := ".spec.kubernetes.kubeAPIServer.enableAnonymousAuthentication was removed. Reason: The field is no longer supported for Shoot clusters using Kubernetes version 1.35+"
				operations = append(operations, reason)
			}
		}
	}

	// Migrate from secretBindingName to credentialsBindingName when Shoot cluster is being forcefully updated to K8s >= 1.34.
	// Gardener forbids setting secretBindingName for Shoots with K8s 1.34+.
	{
		oldK8sLess134 := versionutils.ConstraintK8sLess134.Check(oldShootKubernetesVersion)
		newK8sGreaterEqual134 := versionutils.ConstraintK8sGreaterEqual134.Check(shootKubernetesVersion)
		if oldK8sLess134 && newK8sGreaterEqual134 && maintainedShoot.Spec.SecretBindingName != nil && maintainedShoot.Spec.CredentialsBindingName == nil {
			if err := r.migrateSecretBindingToCredentialsBinding(ctx, maintainedShoot); err != nil {
				log.Error(err, "Failed to migrate SecretBinding to CredentialsBinding")
				operations = append(operations, fmt.Sprintf("Failed to migrate from secretBindingName to credentialsBindingName: %v", err))
			} else {
				reason := ".spec.secretBindingName was migrated to .spec.credentialsBindingName. Reason: SecretBinding is deprecated and can no longer be used for Shoot clusters using Kubernetes version 1.34+"
				operations = append(operations, reason)
			}
		}
	}

	// Remove KubeMaxPDVols when Shoot cluster is being forcefully updated to K8s >= 1.35..
	{
		oldK8sLess135 := versionutils.ConstraintK8sLess135.Check(oldShootKubernetesVersion)
		newK8sGreaterEqual135 := versionutils.ConstraintK8sGreaterEqual135.Check(shootKubernetesVersion)
		if oldK8sLess135 && newK8sGreaterEqual135 && shoot.Spec.Kubernetes.KubeScheduler != nil && shoot.Spec.Kubernetes.KubeScheduler.KubeMaxPDVols != nil {
			maintainedShoot.Spec.Kubernetes.KubeScheduler.KubeMaxPDVols = nil
			reason := ".spec.kubernetes.kubeScheduler.kubeMaxPDVols was removed. Reason: kubeMaxPDVols is deprecated and not respected by the kube-scheduler"
			operations = append(operations, reason)
		}
	}

	// Remove default watch cache size when Shoot cluster is being forcefully updated to K8s >= 1.35..
	{
		oldK8sLess135 := versionutils.ConstraintK8sLess135.Check(oldShootKubernetesVersion)
		newK8sGreaterEqual135 := versionutils.ConstraintK8sGreaterEqual135.Check(shootKubernetesVersion)
		if oldK8sLess135 && newK8sGreaterEqual135 && shoot.Spec.Kubernetes.KubeAPIServer != nil &&
			shoot.Spec.Kubernetes.KubeAPIServer.WatchCacheSizes != nil && shoot.Spec.Kubernetes.KubeAPIServer.WatchCacheSizes.Default != nil {
			maintainedShoot.Spec.Kubernetes.KubeAPIServer.WatchCacheSizes.Default = nil
			reason := ".spec.kubernetes.kubeAPIServer.watchCacheSizes.default was removed. Reason: the default size configuration is deprecated and not respected by the kube-apiserver"
			operations = append(operations, reason)
		}
	}

	// Remove addons when Shoot cluster is being forcefully updated to K8s >= 1.35..
	{
		oldK8sLess135 := versionutils.ConstraintK8sLess135.Check(oldShootKubernetesVersion)
		newK8sGreaterEqual135 := versionutils.ConstraintK8sGreaterEqual135.Check(shootKubernetesVersion)
		if oldK8sLess135 && newK8sGreaterEqual135 && shoot.Spec.Addons != nil {
			maintainedShoot.Spec.Addons = nil
			reason := ".spec.addons was removed. Reason: addons are not supported anymore for Kubernetes versions 1.35+"
			operations = append(operations, reason)
		}
	}

	// Set the .spec.dns.providers[].secretName field to nil, when Shoot cluster is being forcefully updated to K8s >= 1.35.
	// Gardener forbids setting the field for Shoots with K8s 1.35+.
	{
		oldK8sLess135 := versionutils.ConstraintK8sLess135.Check(oldShootKubernetesVersion)
		newK8sGreaterEqual135 := versionutils.ConstraintK8sGreaterEqual135.Check(shootKubernetesVersion)
		if oldK8sLess135 && newK8sGreaterEqual135 && maintainedShoot.Spec.DNS != nil {
			for i := range maintainedShoot.Spec.DNS.Providers {
				if maintainedShoot.Spec.DNS.Providers[i].SecretName != nil {
					maintainedShoot.Spec.DNS.Providers[i].SecretName = nil
					reason := fmt.Sprintf(".spec.dns.providers[%d].secretName was removed. Reason: The field is no longer supported for Shoot clusters using Kubernetes version 1.35+", i)
					operations = append(operations, reason)
				}
			}
		}
	}

	// Now it's time to update worker pool kubernetes version if specified
	for i, pool := range maintainedShoot.Spec.Provider.Workers {
		if pool.Kubernetes == nil || pool.Kubernetes.Version == nil {
			continue
		}

		workerLog := log.WithValues("worker", pool.Name)
		workerKubernetesUpdate, err := maintainKubernetesVersion(workerLog, *pool.Kubernetes.Version, maintainedShoot.Spec.Maintenance.AutoUpdate.KubernetesVersion, cloudProfile, func(v string) (string, error) {
			workerPoolSemver, err := semver.NewVersion(v)
			if err != nil {
				return "", err
			}
			// If during autoupdate a worker pool kubernetes gets forcefully updated to the next minor which might be higher than the same minor of the shoot, take this
			if workerPoolSemver.GreaterThan(shootKubernetesVersion) {
				workerPoolSemver = shootKubernetesVersion
			}
			v = workerPoolSemver.String()
			maintainedShoot.Spec.Provider.Workers[i].Kubernetes.Version = &v
			return v, nil
		})
		if err != nil {
			// continue execution to allow other maintenance activities to continue
			workerLog.Error(err, "Could not maintain Kubernetes version for worker pool")
		}

		if workerKubernetesUpdate != nil {
			result := updateResult{
				reason: workerKubernetesUpdate.reason,
			}
			result.isSuccessful = workerKubernetesUpdate.isSuccessful
			result.description = workerKubernetesUpdate.description
			workerToKubernetesUpdate[pool.Name] = result
		}
	}

	// Extension component versions are maintained last since their compatibility rules may read the already maintained
	// machine image and Kubernetes versions.
	extensionComponentToUpdate := r.maintainExtensionComponentVersions(ctx, log, maintainedShoot)

	if reasons := maintainFeatureGatesForShoot(maintainedShoot); len(reasons) > 0 {
		operations = append(operations, reasons...)
	}

	if reasons := maintainAdmissionPluginsForShoot(maintainedShoot); len(reasons) > 0 {
		operations = append(operations, reasons...)
	}

	operation := maintainOperation(maintainedShoot, credentialsToRotationUpdate)
	if operation != "" {
		operations = append(operations, fmt.Sprintf("Added %q operation annotation", operation))
	}

	requirePatch := len(operations) > 0 || kubernetesControlPlaneUpdate != nil || len(workerToKubernetesUpdate) > 0 || len(workerToMachineImageUpdate) > 0 || len(credentialsToRotationUpdate) > 0 || len(extensionComponentToUpdate) > 0
	if requirePatch {
		patch := client.MergeFrom(shoot.DeepCopy())

		// make sure to include both successful and failed maintenance operations
		description, failureReason := buildMaintenanceMessages(
			kubernetesControlPlaneUpdate,
			workerToKubernetesUpdate,
			workerToMachineImageUpdate,
			credentialsToRotationUpdate,
			extensionComponentToUpdate,
			operations,
		)

		var previousLastUpdateTime *metav1.Time
		if shoot.Status.LastMaintenance != nil {
			previousLastUpdateTime = shoot.Status.LastMaintenance.LastUpdateTime
		}

		// LastUpdateTime is stamped already here, so that it is recorded even if the subsequent Shoot spec update fails.
		shoot.Status.LastMaintenance = &gardencorev1beta1.LastMaintenance{
			Description:    description,
			TriggeredTime:  now,
			LastUpdateTime: &now,
			State:          gardencorev1beta1.LastOperationStateProcessing,
		}

		// if any maintenance operation failed, set the status to 'Failed' and retry in the next maintenance cycle
		if failureReason != "" {
			shoot.Status.LastMaintenance.State = gardencorev1beta1.LastOperationStateFailed
			shoot.Status.LastMaintenance.FailureReason = &failureReason
		}

		// First dry run the update call to check if it can be executed successfully (maintenance might yield a Shoot configuration that is rejected by the ApiServer).
		// If the dry run fails, the shoot maintenance is marked as failed and is retried only in
		// next maintenance window.
		if err := r.Client.Update(ctx, maintainedShoot.DeepCopy(), &client.UpdateOptions{
			DryRun: []string{metav1.DryRunAll},
		}); err != nil {
			if apierrors.IsConflict(err) {
				return err
			}

			// If shoot maintenance is triggered by `gardener.cloud/operation=maintain` annotation and if it fails in dry run,
			// `maintain` operation annotation needs to be removed so that if reason for failure is fixed and maintenance is triggered
			// again via `maintain` operation annotation then it should not fail with the reason that annotation is already present.
			// Removal of annotation during shoot status patch is possible cause only spec is kept in original form during status update
			// https://github.com/gardener/gardener/blob/a2f7de0badaae6170d7b9b84c163b8cab43a84d2/pkg/apiserver/registry/core/shoot/strategy.go#L258-L267
			if hasMaintainNowAnnotation(shoot) {
				delete(shoot.Annotations, v1beta1constants.GardenerOperation)
			}
			// The dry run failed, so the Shoot spec is not updated.
			shoot.Status.LastMaintenance.LastUpdateTime = previousLastUpdateTime
			shoot.Status.LastMaintenance.Description = "Maintenance failed"
			shoot.Status.LastMaintenance.State = gardencorev1beta1.LastOperationStateFailed
			shoot.Status.LastMaintenance.FailureReason = new(fmt.Sprintf("Updates to the Shoot failed to be applied: %s", err.Error()))
			if err := r.Client.Status().Patch(ctx, shoot, patch); err != nil {
				return err
			}

			log.Info("Shoot maintenance failed", "reason", err)
			return nil
		}

		if err := r.Client.Status().Patch(ctx, shoot, patch); err != nil {
			return err
		}
	}

	// update shoot spec changes in maintenance call
	shoot.Spec = *maintainedShoot.Spec.DeepCopy()
	_ = maintainOperation(shoot, credentialsToRotationUpdate)
	maintainTasks(shoot, r.Config)

	// try to maintain shoot, but don't retry on conflict, because a conflict means that we potentially operated on stale
	// data (e.g. when calculating the updated k8s version), so rather return error and backoff
	if err := r.Client.Update(ctx, shoot); err != nil {
		r.Recorder.Eventf(shoot, nil, corev1.EventTypeWarning, gardencorev1beta1.ShootMaintenanceFailed, gardencorev1beta1.EventActionReconcile, err.Error())
		return err
	}

	// On an idle maintenance run (no patch required), no LastMaintenance struct was constructed above.
	// Still record that maintenance ran by stamping TriggeredTime, creating the struct if necessary, and
	// resolving any lingering Failed/Processing state from a previous run. LastUpdateTime is left untouched
	// because the Shoot spec was not updated.
	if !requirePatch {
		patch := client.MergeFrom(shoot.DeepCopy())

		if shoot.Status.LastMaintenance == nil {
			shoot.Status.LastMaintenance = &gardencorev1beta1.LastMaintenance{
				Description: "Maintenance succeeded, no changes required",
				State:       gardencorev1beta1.LastOperationStateSucceeded,
			}
		} else if shoot.Status.LastMaintenance.State == gardencorev1beta1.LastOperationStateFailed {
			// if the last maintenance operation state is failed, this means the maintenance was retried and
			// succeeded. Alternatively, changes could have been made outside of the maintenance window to fix
			// the maintenance error. In either case, remove the failed state.
			shoot.Status.LastMaintenance.State = gardencorev1beta1.LastOperationStateSucceeded
			shoot.Status.LastMaintenance.Description = "Maintenance succeeded"
			shoot.Status.LastMaintenance.FailureReason = nil
		}

		shoot.Status.LastMaintenance.TriggeredTime = now

		if err := r.Client.Status().Patch(ctx, shoot, patch); err != nil {
			return err
		}
	}

	if shoot.Status.LastMaintenance != nil && shoot.Status.LastMaintenance.State == gardencorev1beta1.LastOperationStateProcessing {
		patch := client.MergeFrom(shoot.DeepCopy())
		shoot.Status.LastMaintenance.State = gardencorev1beta1.LastOperationStateSucceeded

		if err := r.Client.Status().Patch(ctx, shoot, patch); err != nil {
			return err
		}
	}

	// make sure to report (partial) maintenance failures
	if kubernetesControlPlaneUpdate != nil {
		if kubernetesControlPlaneUpdate.isSuccessful {
			r.Recorder.Eventf(shoot, nil, corev1.EventTypeNormal, gardencorev1beta1.ShootEventK8sVersionMaintenance, gardencorev1beta1.EventActionReconcile, "Control Plane: %s. Reason: %s.", kubernetesControlPlaneUpdate.description, kubernetesControlPlaneUpdate.reason)
		} else {
			r.Recorder.Eventf(shoot, nil, corev1.EventTypeWarning, gardencorev1beta1.ShootEventK8sVersionMaintenance, gardencorev1beta1.EventActionReconcile, "Control Plane: Kubernetes version maintenance failed. Reason for update: %s. Error: %v", kubernetesControlPlaneUpdate.reason, kubernetesControlPlaneUpdate.description)
		}
	}

	r.recordMaintenanceEventsForPool(workerToKubernetesUpdate, shoot, gardencorev1beta1.ShootEventK8sVersionMaintenance, "Kubernetes")
	r.recordMaintenanceEventsForPool(workerToMachineImageUpdate, shoot, gardencorev1beta1.ShootEventImageVersionMaintenance, "Machine image")
	r.recordMaintenanceEventsForExtensionComponents(extensionComponentToUpdate, shoot)

	log.Info("Shoot maintenance completed")
	return nil
}

// buildMaintenanceMessages builds a combined message containing the performed maintenance operations over all worker pools. If the maintenance operation failed, the description
// contains an indication for the failure and the reason the update was triggered. Details for failed maintenance operations are returned in the second return string.
func buildMaintenanceMessages(kubernetesControlPlaneUpdate *updateResult, workerToKubernetesUpdate, workerToMachineImageUpdate, credentialsToRotationUpdate map[string]updateResult, extensionComponentToUpdate map[extensionComponentKey]updateResult, operations []string) (string, string) {
	countSuccessfulOperations := 0
	countFailedOperations := 0
	description := ""
	failureReason := ""

	if kubernetesControlPlaneUpdate != nil {
		if kubernetesControlPlaneUpdate.isSuccessful {
			countSuccessfulOperations++
			description = fmt.Sprintf("%s, %s", description, fmt.Sprintf("Control Plane: %s. Reason: %s", kubernetesControlPlaneUpdate.description, kubernetesControlPlaneUpdate.reason))
		} else {
			countFailedOperations++
			description = fmt.Sprintf("%s, %s", description, fmt.Sprintf("Control Plane: Kubernetes version update failed. Reason for update: %s", kubernetesControlPlaneUpdate.reason))
			failureReason = fmt.Sprintf("%s, Control Plane: Kubernetes maintenance failure due to: %s", failureReason, kubernetesControlPlaneUpdate.description)
		}
	}

	for worker, result := range workerToKubernetesUpdate {
		if result.isSuccessful {
			countSuccessfulOperations++
			description = fmt.Sprintf("%s, %s", description, fmt.Sprintf("Worker pool %q: %s. Reason: %s", worker, result.description, result.reason))
			continue
		}

		countFailedOperations++
		description = fmt.Sprintf("%s, %s", description, fmt.Sprintf("Worker pool %q: Kubernetes version maintenance failed. Reason for update: %s", worker, result.reason))
		failureReason = fmt.Sprintf("%s, Worker pool %q: Kubernetes maintenance failure due to: %s", failureReason, worker, result.description)
	}

	for worker, result := range workerToMachineImageUpdate {
		if result.isSuccessful {
			countSuccessfulOperations++
			description = fmt.Sprintf("%s, %s", description, fmt.Sprintf("Worker pool %q: %s. Reason: %s", worker, result.description, result.reason))
			continue
		}

		countFailedOperations++
		description = fmt.Sprintf("%s, %s", description, fmt.Sprintf("Worker pool %q: machine image version maintenance failed. Reason for update: %s", worker, result.reason))
		failureReason = fmt.Sprintf("%s, Worker pool %q: %s", failureReason, worker, result.description)
	}

	for credentials, result := range credentialsToRotationUpdate {
		if result.isSuccessful {
			countSuccessfulOperations++
			description = fmt.Sprintf("%s, %s", description, fmt.Sprintf("Credentials %q: %s. Reason: %s", credentials, result.description, result.reason))
			continue
		}

		countFailedOperations++
		description = fmt.Sprintf("%s, %s", description, fmt.Sprintf("Credentials %q: Automatic rotation failed. Reason for rotation: %s", credentials, result.reason))
		failureReason = fmt.Sprintf("%s, Credentials %q: Automatic rotation failure due to: %s", failureReason, credentials, result.description)
	}

	for key, result := range extensionComponentToUpdate {
		if result.isSuccessful {
			countSuccessfulOperations++
			description = fmt.Sprintf("%s, %s", description, fmt.Sprintf("Extension %q component %q: %s. Reason: %s", key.extensionType, key.componentName, result.description, result.reason))
			continue
		}

		countFailedOperations++
		description = fmt.Sprintf("%s, %s", description, fmt.Sprintf("Extension %q component %q: version maintenance failed. Reason for update: %s", key.extensionType, key.componentName, result.reason))
		failureReason = fmt.Sprintf("%s, Extension %q component %q: version maintenance failure due to: %s", failureReason, key.extensionType, key.componentName, result.description)
	}

	if len(operations) > 0 {
		description = fmt.Sprintf("%s, %s", description, strings.Join(operations, ", "))
	}

	description = strings.TrimPrefix(description, ", ")
	failureReason = strings.TrimPrefix(failureReason, ", ")

	if countFailedOperations == 0 {
		return strings.TrimRight(fmt.Sprintf("All maintenance operations successful. %s", description), " "), failureReason
	}

	return strings.TrimRight(fmt.Sprintf("(%d/%d) maintenance operations successful. %s", countSuccessfulOperations, countSuccessfulOperations+countFailedOperations, description), " "), failureReason
}

// recordMaintenanceEventsForPool records dedicated events for each failed/succeeded maintenance operation per pool
func (r *Reconciler) recordMaintenanceEventsForPool(workerToUpdateResult map[string]updateResult, shoot *gardencorev1beta1.Shoot, eventType string, maintenanceType string) {
	for worker, reason := range workerToUpdateResult {
		if reason.isSuccessful {
			r.Recorder.Eventf(shoot, nil, corev1.EventTypeNormal, eventType, gardencorev1beta1.EventActionReconcile, "Worker pool %q: %v. Reason: %s.",
				worker, reason.description, reason.reason)
			continue
		}

		r.Recorder.Eventf(shoot, nil, corev1.EventTypeWarning, eventType, gardencorev1beta1.EventActionReconcile, "Worker pool %q: %s version maintenance failed. Reason for update: %s. Error: %v",
			worker, maintenanceType, reason.reason, reason.description)
	}
}

// recordMaintenanceEventsForExtensionComponents records dedicated events for each failed/succeeded extension component
// version maintenance operation.
func (r *Reconciler) recordMaintenanceEventsForExtensionComponents(extensionComponentToUpdate map[extensionComponentKey]updateResult, shoot *gardencorev1beta1.Shoot) {
	for key, result := range extensionComponentToUpdate {
		if result.isSuccessful {
			r.Recorder.Eventf(shoot, nil, corev1.EventTypeNormal, gardencorev1beta1.ShootEventExtensionComponentVersionMaintenance, gardencorev1beta1.EventActionReconcile, "Extension %q component %q: %s. Reason: %s.",
				key.extensionType, key.componentName, result.description, result.reason)
			continue
		}

		r.Recorder.Eventf(shoot, nil, corev1.EventTypeWarning, gardencorev1beta1.ShootEventExtensionComponentVersionMaintenance, gardencorev1beta1.EventActionReconcile, "Extension %q component %q: version maintenance failed. Reason for update: %s. Error: %v",
			key.extensionType, key.componentName, result.reason, result.description)
	}
}

func maintainOperation(shoot *gardencorev1beta1.Shoot, credentialsToRotationUpdate map[string]updateResult) string {
	var operation string
	if hasMaintainNowAnnotation(shoot) {
		delete(shoot.Annotations, v1beta1constants.GardenerOperation)
	}

	if shoot.Status.LastOperation == nil {
		return ""
	}

	switch shoot.Status.LastOperation.State {
	case gardencorev1beta1.LastOperationStateFailed:
		if needsRetry(shoot) {
			metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.GardenerOperation, v1beta1constants.ShootOperationRetry)
			delete(shoot.Annotations, v1beta1constants.FailedShootNeedsRetryOperation)
		}
	default:
		operation = getOperation(shoot, credentialsToRotationUpdate)
		metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.GardenerOperation, operation)
		delete(shoot.Annotations, v1beta1constants.GardenerMaintenanceOperation)
	}

	if operation == v1beta1constants.GardenerOperationReconcile {
		return ""
	}

	return operation
}

func maintainTasks(shoot *gardencorev1beta1.Shoot, config controllermanagerconfigv1alpha1.ShootMaintenanceControllerConfiguration) {
	if !v1beta1helper.IsShootSelfHosted(shoot.Spec.Provider.Workers) {
		controllerutils.AddTasks(shoot.Annotations,
			v1beta1constants.ShootTaskDeployInfrastructure,
			v1beta1constants.ShootTaskDeployDNSRecordInternal,
			v1beta1constants.ShootTaskDeployDNSRecordExternal,
		)

		if ptr.Deref(config.EnableShootControlPlaneRestarter, false) {
			controllerutils.AddTasks(shoot.Annotations, v1beta1constants.ShootTaskRestartControlPlanePods)
		}
	} else if v1beta1helper.HasManagedInfrastructure(shoot) {
		controllerutils.AddTasks(shoot.Annotations, v1beta1constants.ShootTaskDeployInfrastructure)
	}

	if ptr.Deref(config.EnableShootCoreAddonRestarter, false) {
		controllerutils.AddTasks(shoot.Annotations, v1beta1constants.ShootTaskRestartCoreAddons)
	}
}

// maintainMachineImages updates the machine images of a Shoot's worker pools if necessary
func maintainMachineImages(log logr.Logger, shoot *gardencorev1beta1.Shoot, cloudProfile *gardencorev1beta1.CloudProfile) (map[string]updateResult, error) {
	maintenanceResults := make(map[string]updateResult)

	controlPlaneVersion, err := semver.NewVersion(shoot.Spec.Kubernetes.Version)
	if err != nil {
		return nil, err
	}

	for i, worker := range shoot.Spec.Provider.Workers {
		workerImage := worker.Machine.Image
		workerLog := log.WithValues("worker", worker.Name, "image", workerImage.Name, "version", workerImage.Version)

		machineTypeFromCloudProfile := v1beta1helper.FindMachineTypeByName(cloudProfile.Spec.MachineTypes, worker.Machine.Type)
		if machineTypeFromCloudProfile == nil {
			return nil, fmt.Errorf("machine type %q of worker %q does not exist in cloudprofile", worker.Machine.Type, worker.Name)
		}

		machineImageFromCloudProfile, err := helper.DetermineMachineImage(cloudProfile, workerImage)
		if err != nil {
			return nil, err
		}

		kubeletVersion, err := v1beta1helper.CalculateEffectiveKubernetesVersion(controlPlaneVersion, worker.Kubernetes)
		if err != nil {
			return nil, err
		}

		filteredMachineImageVersionsFromCloudProfile := helper.FilterMachineImageVersions(&machineImageFromCloudProfile, worker, kubeletVersion, machineTypeFromCloudProfile, cloudProfile.Spec.MachineCapabilities)

		// first check if the machine image version should be updated
		shouldBeUpdated, reason, isExpired := shouldMachineImageVersionBeUpdated(workerImage, filteredMachineImageVersionsFromCloudProfile, *shoot.Spec.Maintenance.AutoUpdate.MachineImageVersion)
		if !shouldBeUpdated {
			continue
		}

		updatedMachineImageVersion, err := helper.DetermineMachineImageVersion(workerImage, filteredMachineImageVersionsFromCloudProfile, isExpired)
		if err != nil {
			log.Error(err, "Maintenance of machine image failed", "workerPool", worker.Name, "machineImage", workerImage.Name)
			maintenanceResults[worker.Name] = updateResult{
				description:  fmt.Sprintf("failed to update machine image %q: %s", workerImage.Name, err.Error()),
				reason:       reason,
				isSuccessful: false,
			}
			continue
		}
		// current version is already the latest
		if updatedMachineImageVersion == "" {
			continue
		}

		workerLog.Info("MachineImage will be updated", "newVersion", updatedMachineImageVersion, "reason", reason)
		maintenanceResults[worker.Name] = updateResult{
			description:  fmt.Sprintf("Updated machine image %q from %q to %q", workerImage.Name, *workerImage.Version, updatedMachineImageVersion),
			reason:       reason,
			isSuccessful: true,
		}

		// update the machine image version
		shoot.Spec.Provider.Workers[i].Machine.Image.Version = &updatedMachineImageVersion
	}

	return maintenanceResults, nil
}

// maintainKubernetesVersion updates the Kubernetes version if necessary and returns the reason why an update was done
func maintainKubernetesVersion(log logr.Logger, kubernetesVersion string, autoUpdate bool, profile *gardencorev1beta1.CloudProfile, updateFunc func(string) (string, error)) (*updateResult, error) {
	shouldBeUpdated, reason, isExpired, err := shouldKubernetesVersionBeUpdated(kubernetesVersion, autoUpdate, profile)
	if err != nil {
		return nil, err
	}
	if !shouldBeUpdated {
		return nil, nil
	}

	updatedKubernetesVersion, err := determineKubernetesVersion(kubernetesVersion, profile, isExpired)
	if err != nil {
		return &updateResult{
			description:  fmt.Sprintf("could not determine higher suitable version than %q: %v", kubernetesVersion, err),
			reason:       reason,
			isSuccessful: false,
		}, err
	}
	// current version is already the latest
	if updatedKubernetesVersion == "" {
		return nil, nil
	}

	// In case the updatedKubernetesVersion for workerpool is higher than the controlplane version, actualUpdatedKubernetesVersion is set to controlplane version
	actualUpdatedKubernetesVersion, err := updateFunc(updatedKubernetesVersion)
	if err != nil {
		return &updateResult{
			description:  err.Error(),
			reason:       reason,
			isSuccessful: false,
		}, err
	}

	log.Info("Kubernetes version will be updated", "version", kubernetesVersion, "newVersion", actualUpdatedKubernetesVersion, "reason", reason)
	return &updateResult{
		description:  fmt.Sprintf("Updated Kubernetes version from %q to %q", kubernetesVersion, actualUpdatedKubernetesVersion),
		reason:       reason,
		isSuccessful: true,
	}, nil
}

// computeCredentialsToRotationResults starts the credentials rotation if necessary and returns the reason why an update was done
func computeCredentialsToRotationResults(log logr.Logger, shoot *gardencorev1beta1.Shoot, now metav1.Time) map[string]updateResult {
	var (
		maintenanceResults                                = make(map[string]updateResult)
		sshKeypairRotationEnabled                         = v1beta1helper.IsSSHKeypairAutoRotationEnabled(shoot)
		sshKeypairRotationPhase                           = v1beta1helper.GetShootSSHKeypairRotationPhase(shoot.Status.Credentials)
		maintenanceCredentialsRotationCompletionRequested = slices.Contains(v1beta1helper.GetShootMaintenanceOperations(shoot.Annotations), v1beta1constants.OperationRotateCredentialsComplete)
		observabilityPasswordsRotationEnabled             = v1beta1helper.IsObservabilityAutoRotationEnabled(shoot)
		etcdEncryptionKeyRotationEnabled                  = v1beta1helper.IsETCDEncryptionKeyAutoRotationEnabled(shoot)
		etcdEncryptionKeyRotationPhase                    = v1beta1helper.GetShootETCDEncryptionKeyRotationPhase(shoot.Status.Credentials)
	)

	// Credentials completion may accept an empty SSH phase, but must not start a new SSH rotation.
	// TODO(david-hass): Remove the credentials-completion guard after Gardener v1.159 has been released.
	if sshKeypairRotationEnabled && v1beta1helper.ShootEnablesSSHAccess(shoot) &&
		(sshKeypairRotationPhase == "" || sshKeypairRotationPhase == gardencorev1beta1.RotationCompleted || sshKeypairRotationPhase == gardencorev1beta1.RotationPrepared) &&
		(sshKeypairRotationPhase == gardencorev1beta1.RotationPrepared || !maintenanceCredentialsRotationCompletionRequested) &&
		v1beta1helper.SSHKeypairRotationPassedRotationPeriod(shoot, now.Time, *shoot.Spec.Maintenance.AutoRotation.Credentials.SSHKeypair.RotationPeriod) {
		reason := "Automatic rotation of SSH keypair configured"
		description := "SSH keypair rotation started"
		operation := v1beta1constants.OperationRotateSSHKeypairStart
		if sshKeypairRotationPhase == gardencorev1beta1.RotationPrepared {
			description = "SSH keypair rotation completion triggered"
			operation = v1beta1constants.OperationRotateSSHKeypairComplete
		}
		log.Info("SSH keypair for workers will be rotated", "reason", reason)
		maintenanceResults[operation] = updateResult{
			description:  description,
			reason:       reason,
			isSuccessful: true,
		}
	}

	if observabilityPasswordsRotationEnabled &&
		v1beta1helper.ObservabilityRotationPassedRotationPeriod(shoot, now.Time, *shoot.Spec.Maintenance.AutoRotation.Credentials.Observability.RotationPeriod) {
		reason := "Automatic rotation of observability passwords configured"
		log.Info("Observability passwords will be rotated", "reason", reason)
		maintenanceResults[v1beta1constants.OperationRotateObservabilityCredentials] = updateResult{
			description:  "Observability passwords rotation started",
			reason:       reason,
			isSuccessful: true,
		}
	}

	if etcdEncryptionKeyRotationEnabled &&
		!v1beta1helper.IsShootInHibernation(shoot) && // etcd encryption key rotation is not possible for hibernated or waking up shoots
		v1beta1helper.ETCDEncryptionKeyRotationPassedRotationPeriod(shoot, now.Time, *shoot.Spec.Maintenance.AutoRotation.Credentials.ETCDEncryptionKey.RotationPeriod) {
		// Neither skip case is a maintenance failure; the rotation is reevaluated in the next window.
		switch {
		case encryptedResourcesChangeIsRollingOut(shoot):
			// Validation forbids 'rotate-etcd-encryption-key' while an encrypted-resources change is rolling out.
			log.Info("Skipping automatic rotation of ETCD encryption key because a change to the encrypted resources is pending or still being rolled out")
		case len(etcdEncryptionKeyRotationPhase) != 0 && etcdEncryptionKeyRotationPhase != gardencorev1beta1.RotationCompleted:
			// A new rotation cannot be started while another one is still in progress.
			log.Info("Skipping automatic rotation of ETCD encryption key because a rotation is already in progress", "phase", etcdEncryptionKeyRotationPhase)
		default:
			reason := "Automatic rotation of etcd encryption key configured"
			log.Info("ETCD Encryption key will be rotated", "reason", reason)
			maintenanceResults[v1beta1constants.OperationRotateETCDEncryptionKey] = updateResult{
				description:  "ETCD Encryption key rotation started",
				reason:       reason,
				isSuccessful: true,
			}
		}
	}

	return maintenanceResults
}

// encryptedResourcesChangeIsRollingOut reports whether the encrypted resources in the Shoot spec differ from the ones in the status,
// i.e. a change to spec.kubernetes.kubeAPIServer.encryptionConfig.resources is pending or still being rolled out by gardenlet.
func encryptedResourcesChangeIsRollingOut(shoot *gardencorev1beta1.Shoot) bool {
	parse := func(resources []string) sets.Set[schema.GroupResource] {
		out := sets.New[schema.GroupResource]()
		for _, r := range resources {
			out.Insert(schema.ParseGroupResource(r))
		}
		return out
	}

	return !parse(v1beta1helper.GetShootEncryptedResourcesInSpec(shoot.Spec)).Equal(parse(v1beta1helper.GetShootEncryptedResourcesInStatus(shoot.Status)))
}

func determineKubernetesVersion(kubernetesVersion string, profile *gardencorev1beta1.CloudProfile, isExpired bool) (string, error) {
	getHigherVersionAutoUpdate := v1beta1helper.GetLatestVersionForPatchAutoUpdate
	getHigherVersionForceUpdate := v1beta1helper.GetVersionForForcefulUpdateToConsecutiveMinor

	version, err := helper.DetermineVersionForStrategy(profile.Spec.Kubernetes.Versions, kubernetesVersion, getHigherVersionAutoUpdate, getHigherVersionForceUpdate, isExpired)
	if err != nil {
		return "", err
	}
	return version, nil
}

func shouldKubernetesVersionBeUpdated(kubernetesVersion string, autoUpdate bool, profile *gardencorev1beta1.CloudProfile) (shouldBeUpdated bool, reason string, isExpired bool, err error) {
	versionExistsInCloudProfile, version, err := v1beta1helper.KubernetesVersionExistsInCloudProfile(profile, kubernetesVersion)
	if err != nil {
		return false, "", false, err
	}

	var updateReason string
	if !versionExistsInCloudProfile {
		updateReason = "Version does not exist in CloudProfile"
		return true, updateReason, true, nil
	}

	if v1beta1helper.VersionIsExpired(version) {
		updateReason = "Kubernetes version expired - force update required"
		return true, updateReason, true, nil
	}

	if autoUpdate {
		updateReason = "Automatic update of Kubernetes version configured"
		return true, updateReason, false, nil
	}

	return false, "", false, nil
}

func mustMaintainNow(shoot *gardencorev1beta1.Shoot, clock clock.Clock) bool {
	return hasMaintainNowAnnotation(shoot) || gardenerutils.IsNowInEffectiveShootMaintenanceTimeWindow(shoot, clock)
}

func hasMaintainNowAnnotation(shoot *gardencorev1beta1.Shoot) bool {
	operations := v1beta1helper.GetShootGardenerOperations(shoot.Annotations)
	return slices.Contains(operations, v1beta1constants.ShootOperationMaintain)
}

func needsRetry(shoot *gardencorev1beta1.Shoot) bool {
	needsRetryOperation := false

	if val, ok := shoot.Annotations[v1beta1constants.FailedShootNeedsRetryOperation]; ok {
		needsRetryOperation, _ = strconv.ParseBool(val)
	}

	return needsRetryOperation || (allShootConditionsTrue(shoot) && !v1beta1helper.HasNonRetryableErrorCode(shoot.Status.LastErrors...))
}

func allShootConditionsTrue(shoot *gardencorev1beta1.Shoot) bool {
	if len(shoot.Status.Conditions) == 0 {
		return false
	}

	return !slices.ContainsFunc(shoot.Status.Conditions, func(c gardencorev1beta1.Condition) bool {
		return c.Status != gardencorev1beta1.ConditionTrue
	})
}

func getOperation(shoot *gardencorev1beta1.Shoot, credentialsToRotationUpdate map[string]updateResult) string {
	maintenanceOperations := v1beta1helper.GetShootMaintenanceOperations(shoot.Annotations)

	// Always reconcile the Shoot in maintenance cycle.
	if !slices.Contains(maintenanceOperations, v1beta1constants.GardenerOperationReconcile) {
		maintenanceOperations = append(maintenanceOperations, v1beta1constants.GardenerOperationReconcile)
	}

	// Add pending automatic credentials rotations in the current maintenance cycle.
	for credentials, updateResult := range credentialsToRotationUpdate {
		if !updateResult.isSuccessful {
			continue
		}

		switch credentials {
		case v1beta1constants.OperationRotateSSHKeypairStart, v1beta1constants.OperationRotateSSHKeypairComplete:
			// A legacy maintenance operation already covers the automatic SSH operation.
			if slices.Contains(maintenanceOperations, v1beta1constants.ShootOperationRotateSSHKeypair) {
				continue
			}
			maintenanceOperations = append(maintenanceOperations, credentials)
		case v1beta1constants.OperationRotateObservabilityCredentials:
			maintenanceOperations = append(maintenanceOperations, v1beta1constants.OperationRotateObservabilityCredentials)
		case v1beta1constants.OperationRotateETCDEncryptionKey:
			if slices.Contains(maintenanceOperations, v1beta1constants.OperationRotateETCDEncryptionKeyStart) {
				continue
			}
			maintenanceOperations = append(maintenanceOperations, v1beta1constants.OperationRotateETCDEncryptionKey)
		}
	}

	return strings.Join(maintenanceOperations, v1beta1constants.GardenerOperationsSeparator)
}

func shouldMachineImageVersionBeUpdated(shootMachineImage *gardencorev1beta1.ShootMachineImage, machineImage *gardencorev1beta1.MachineImage, autoUpdate bool) (shouldBeUpdated bool, reason string, isExpired bool) {
	versionExistsInCloudProfile, versionIndex := v1beta1helper.ShootMachineImageVersionExists(*machineImage, *shootMachineImage)

	var updateReason string
	if !versionExistsInCloudProfile {
		updateReason = "Version does not exist in CloudProfile"
		return true, updateReason, true
	}

	if v1beta1helper.VersionIsExpired(machineImage.Versions[versionIndex].ExpirableVersion) {
		updateReason = fmt.Sprintf("Machine image version expired - force update required (image update strategy: %s)", *machineImage.UpdateStrategy)
		return true, updateReason, true
	}

	if autoUpdate {
		updateReason = fmt.Sprintf("Automatic update of the machine image version is configured (image update strategy: %s)", *machineImage.UpdateStrategy)
		return true, updateReason, false
	}

	return false, "", false
}

func maintainFeatureGatesForShoot(shoot *gardencorev1beta1.Shoot) []string {
	var reasons []string

	if shoot.Spec.Kubernetes.KubeAPIServer != nil && shoot.Spec.Kubernetes.KubeAPIServer.FeatureGates != nil {
		if reason := maintainFeatureGates(&shoot.Spec.Kubernetes.KubeAPIServer.KubernetesConfig, shoot.Spec.Kubernetes.Version, "spec.kubernetes.kubeAPIServer.featureGates"); len(reason) > 0 {
			reasons = append(reasons, reason...)
		}
	}

	if shoot.Spec.Kubernetes.KubeControllerManager != nil && shoot.Spec.Kubernetes.KubeControllerManager.FeatureGates != nil {
		if reason := maintainFeatureGates(&shoot.Spec.Kubernetes.KubeControllerManager.KubernetesConfig, shoot.Spec.Kubernetes.Version, "spec.kubernetes.kubeControllerManager.featureGates"); len(reason) > 0 {
			reasons = append(reasons, reason...)
		}
	}

	if shoot.Spec.Kubernetes.KubeScheduler != nil && shoot.Spec.Kubernetes.KubeScheduler.FeatureGates != nil {
		if reason := maintainFeatureGates(&shoot.Spec.Kubernetes.KubeScheduler.KubernetesConfig, shoot.Spec.Kubernetes.Version, "spec.kubernetes.kubeScheduler.featureGates"); len(reason) > 0 {
			reasons = append(reasons, reason...)
		}
	}

	if shoot.Spec.Kubernetes.KubeProxy != nil && shoot.Spec.Kubernetes.KubeProxy.FeatureGates != nil {
		if reason := maintainFeatureGates(&shoot.Spec.Kubernetes.KubeProxy.KubernetesConfig, shoot.Spec.Kubernetes.Version, "spec.kubernetes.kubeProxy.featureGates"); len(reason) > 0 {
			reasons = append(reasons, reason...)
		}
	}

	if shoot.Spec.Kubernetes.Kubelet != nil && shoot.Spec.Kubernetes.Kubelet.FeatureGates != nil {
		if reason := maintainFeatureGates(&shoot.Spec.Kubernetes.Kubelet.KubernetesConfig, shoot.Spec.Kubernetes.Version, "spec.kubernetes.kubelet.featureGates"); len(reason) > 0 {
			reasons = append(reasons, reason...)
		}
	}

	for i := range shoot.Spec.Provider.Workers {
		if shoot.Spec.Provider.Workers[i].Kubernetes != nil && shoot.Spec.Provider.Workers[i].Kubernetes.Kubelet != nil {
			kubeletVersion := ptr.Deref(shoot.Spec.Provider.Workers[i].Kubernetes.Version, shoot.Spec.Kubernetes.Version)

			if reason := maintainFeatureGates(&shoot.Spec.Provider.Workers[i].Kubernetes.Kubelet.KubernetesConfig, kubeletVersion, fmt.Sprintf("spec.provider.workers[%d].kubernetes.kubelet.featureGates", i)); len(reason) > 0 {
				reasons = append(reasons, reason...)
			}
		}
	}

	return reasons
}

// IsFeatureGateSupported is an alias for featuresvalidation.IsFeatureGateSupported. Exposed for testing purposes.
var IsFeatureGateSupported = featuresvalidation.IsFeatureGateSupported

func maintainFeatureGates(kubernetes *gardencorev1beta1.KubernetesConfig, version, fieldPath string) []string {
	var (
		reasons             []string
		validFeatureGates   = make(map[string]bool, len(kubernetes.FeatureGates))
		removedFeatureGates []string
	)

	for fg, enabled := range kubernetes.FeatureGates {
		// err should never be non-nil, because the feature gates are part of the existing spec and are already validated by the GAPI server
		if supported, err := IsFeatureGateSupported(fg, version); err == nil && supported {
			validFeatureGates[fg] = enabled
		} else {
			removedFeatureGates = append(removedFeatureGates, fg)
		}
	}

	kubernetes.FeatureGates = validFeatureGates

	if len(removedFeatureGates) > 0 {
		slices.Sort(removedFeatureGates)
		reasons = append(reasons, fmt.Sprintf("Removed feature gates from %q because they are not supported in Kubernetes version %q: %s", fieldPath, version, strings.Join(removedFeatureGates, ", ")))
	}

	return reasons
}

// IsAdmissionPluginSupported is an alias for admissionpluginsvalidation.IsAdmissionPluginSupported. Exposed for testing purposes.
var IsAdmissionPluginSupported = admissionpluginsvalidation.IsAdmissionPluginSupported

func maintainAdmissionPluginsForShoot(shoot *gardencorev1beta1.Shoot) []string {
	var (
		reasons                 []string
		removedAdmissionPlugins []string
	)

	if shoot.Spec.Kubernetes.KubeAPIServer != nil && shoot.Spec.Kubernetes.KubeAPIServer.AdmissionPlugins != nil {
		validAdmissionPlugins := []gardencorev1beta1.AdmissionPlugin{}
		for _, plugin := range shoot.Spec.Kubernetes.KubeAPIServer.AdmissionPlugins {
			// err should never be non-nil, because the admission plugins are part of the existing spec and are already validated by the GAPI server
			if supported, err := IsAdmissionPluginSupported(plugin.Name, shoot.Spec.Kubernetes.Version); err == nil && supported {
				validAdmissionPlugins = append(validAdmissionPlugins, plugin)
			} else {
				removedAdmissionPlugins = append(removedAdmissionPlugins, plugin.Name)
			}
		}

		shoot.Spec.Kubernetes.KubeAPIServer.AdmissionPlugins = validAdmissionPlugins

		if len(removedAdmissionPlugins) > 0 {
			slices.Sort(removedAdmissionPlugins)
			reasons = append(reasons, fmt.Sprintf("Removed admission plugins from %q because they are not supported in Kubernetes version %q: %s", "spec.kubernetes.kubeAPIServer.admissionPlugins", shoot.Spec.Kubernetes.Version, strings.Join(removedAdmissionPlugins, ", ")))
		}
	}

	return reasons
}

// migrateSecretBindingToCredentialsBinding migrates a shoot from using SecretBinding to CredentialsBinding
func (r *Reconciler) migrateSecretBindingToCredentialsBinding(ctx context.Context, shoot *gardencorev1beta1.Shoot) error {
	secretBindingName := *shoot.Spec.SecretBindingName

	secretBinding := &gardencorev1beta1.SecretBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secretBindingName,
			Namespace: shoot.Namespace,
		},
	}
	if err := r.Client.Get(ctx, client.ObjectKeyFromObject(secretBinding), secretBinding); err != nil {
		return fmt.Errorf("failed to get SecretBinding %s: %w", client.ObjectKeyFromObject(secretBinding), err)
	}

	// First, check if the migration-created CredentialsBinding exists
	migratedCredentialsBindingName := "force-migrated-" + secretBindingName
	migratedCredentialsBinding := &securityv1alpha1.CredentialsBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      migratedCredentialsBindingName,
			Namespace: shoot.Namespace,
		},
	}

	if err := r.Client.Get(ctx, client.ObjectKeyFromObject(migratedCredentialsBinding), migratedCredentialsBinding); err == nil {
		// Migration-created CredentialsBinding exists, validate it
		if migratedCredentialsBinding.CredentialsRef.Kind != "Secret" ||
			migratedCredentialsBinding.CredentialsRef.APIVersion != "v1" ||
			migratedCredentialsBinding.CredentialsRef.Name != secretBinding.SecretRef.Name ||
			migratedCredentialsBinding.CredentialsRef.Namespace != secretBinding.SecretRef.Namespace {
			return fmt.Errorf("existing CredentialsBinding %s/%s does not reference the same Secret as SecretBinding %s/%s",
				shoot.Namespace, migratedCredentialsBindingName, shoot.Namespace, secretBindingName)
		}

		if !quotasEqual(migratedCredentialsBinding.Quotas, secretBinding.Quotas) {
			return fmt.Errorf("existing CredentialsBinding %s/%s does not have the same Quotas as SecretBinding %s/%s",
				shoot.Namespace, migratedCredentialsBindingName, shoot.Namespace, secretBindingName)
		}

		shoot.Spec.CredentialsBindingName = &migratedCredentialsBindingName
		shoot.Spec.SecretBindingName = nil
		return nil
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("failed to check for existing CredentialsBinding %s: %w", client.ObjectKeyFromObject(migratedCredentialsBinding), err)
	}

	// Migration-created CredentialsBinding doesn't exist, search for user-created ones
	credentialsBindingList := &securityv1alpha1.CredentialsBindingList{}
	if err := r.Client.List(ctx, credentialsBindingList, client.InNamespace(shoot.Namespace)); err != nil {
		return fmt.Errorf("failed to list CredentialsBindings in namespace %s: %w", shoot.Namespace, err)
	}

	// Find matching CredentialsBindings that reference the same Secret and have the same Quotas
	var matchingCredentialsBindings []securityv1alpha1.CredentialsBinding
	for _, cb := range credentialsBindingList.Items {
		if cb.CredentialsRef.Kind == "Secret" &&
			cb.CredentialsRef.APIVersion == "v1" &&
			cb.CredentialsRef.Name == secretBinding.SecretRef.Name &&
			cb.CredentialsRef.Namespace == secretBinding.SecretRef.Namespace &&
			quotasEqual(cb.Quotas, secretBinding.Quotas) {
			matchingCredentialsBindings = append(matchingCredentialsBindings, cb)
		}
	}

	if len(matchingCredentialsBindings) > 0 {
		// Sort by name for stable selection (use the first one alphabetically)
		slices.SortFunc(matchingCredentialsBindings, func(a, b securityv1alpha1.CredentialsBinding) int {
			return strings.Compare(a.Name, b.Name)
		})

		selectedCredentialsBinding := matchingCredentialsBindings[0]
		shoot.Spec.CredentialsBindingName = &selectedCredentialsBinding.Name
		shoot.Spec.SecretBindingName = nil
		return nil
	}

	// No existing CredentialsBinding found, create a new migration-created one
	credentialsBinding := &securityv1alpha1.CredentialsBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      migratedCredentialsBindingName,
			Namespace: shoot.Namespace,
			Labels: map[string]string{
				"credentialsbinding.gardener.cloud/status": "force-migrated",
			},
		},
		Provider: securityv1alpha1.CredentialsBindingProvider{
			Type: secretBinding.Provider.Type,
		},
		CredentialsRef: corev1.ObjectReference{
			APIVersion: "v1",
			Kind:       "Secret",
			Name:       secretBinding.SecretRef.Name,
			Namespace:  secretBinding.SecretRef.Namespace,
		},
		Quotas: secretBinding.Quotas,
	}

	if err := r.Client.Create(ctx, credentialsBinding); err != nil {
		return fmt.Errorf("failed to create CredentialsBinding %s: %w", client.ObjectKeyFromObject(credentialsBinding), err)
	}

	shoot.Spec.CredentialsBindingName = &migratedCredentialsBindingName
	shoot.Spec.SecretBindingName = nil

	return nil
}

// quotasEqual compares two quota slices as sets, ignoring order
func quotasEqual(a, b []corev1.ObjectReference) bool {
	if len(a) != len(b) {
		return false
	}

	aMap := make(map[string]corev1.ObjectReference, len(a))
	for _, quota := range a {
		name := quota.Name
		if quota.Namespace != "" {
			name = quota.Namespace + "/" + name
		}
		aMap[name] = quota
	}

	for _, quota := range b {
		name := quota.Name
		if quota.Namespace != "" {
			name = quota.Namespace + "/" + name
		}

		aQuota, exists := aMap[name]
		if !exists {
			return false
		}

		if aQuota.APIVersion != quota.APIVersion ||
			aQuota.Kind != quota.Kind ||
			aQuota.Name != quota.Name ||
			aQuota.Namespace != quota.Namespace {
			return false
		}
	}

	return true
}
