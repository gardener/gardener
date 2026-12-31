// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package genericactuator

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	extensionscontroller "github.com/gardener/gardener/extensions/pkg/controller"
	extensionsworkercontroller "github.com/gardener/gardener/extensions/pkg/controller/worker"
	extensionsworkerhelper "github.com/gardener/gardener/extensions/pkg/controller/worker/helper"
	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	extensionsv1alpha1helper "github.com/gardener/gardener/pkg/api/extensions/v1alpha1/helper"
	nodeagentconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/nodeagent/v1alpha1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/controllerutils"
	"github.com/gardener/gardener/pkg/utils"
	"github.com/gardener/gardener/pkg/utils/flow"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	"github.com/gardener/gardener/pkg/utils/kubernetes/health"
	retryutils "github.com/gardener/gardener/pkg/utils/retry"
)

// defaultMachineControllerManagerNodeConditions mirrors the default value of machine-controller-manager's
// `--node-conditions` flag. We don't set this flag, so machine-controller-manager uses this default for machines
// without an explicit `.spec.machineConfiguration.nodeConditions`. A unit test guards against drift from the upstream
// default.
const defaultMachineControllerManagerNodeConditions = "KernelDeadlock,ReadonlyFilesystem,DiskPressure,NetworkUnavailable"

func (a *genericActuator) Reconcile(ctx context.Context, log logr.Logger, worker *extensionsv1alpha1.Worker, cluster *extensionscontroller.Cluster) error {
	log = log.WithValues("operation", "reconcile")

	workerDelegate, err := a.delegateFactory.WorkerDelegate(ctx, worker, cluster)
	if err != nil {
		return fmt.Errorf("could not instantiate actuator context: %w", err)
	}

	// Call pre reconciliation hook to prepare Worker reconciliation.
	if err := workerDelegate.PreReconcileHook(ctx); err != nil {
		return fmt.Errorf("pre worker reconciliation hook failed: %w", err)
	}

	// Generate the desired machine deployments.
	log.Info("Generating machine deployments")
	wantedMachineDeployments, err := workerDelegate.GenerateMachineDeployments(ctx)
	if err != nil {
		return fmt.Errorf("failed to generate the machine deployments: %w", err)
	}

	if err := validateMachineDeploymentPoolNames(worker, wantedMachineDeployments); err != nil {
		return err
	}

	var (
		clusterAutoscalerUsed = extensionsv1alpha1helper.ClusterAutoscalerRequired(worker.Spec.Pools)
		isHibernationEnabled  = extensionscontroller.IsHibernationEnabled(cluster)
	)

	// Get list of existing machine class names
	existingMachineClassNames, err := a.listMachineClassNames(ctx, worker.Namespace)
	if err != nil {
		return err
	}

	// Deploy generated machine classes.
	log.Info("Deploying machine classes")
	if err := workerDelegate.DeployMachineClasses(ctx); err != nil {
		return fmt.Errorf("failed to deploy the machine classes: %w", err)
	}

	// Update the machine images in the worker provider status.
	if err := workerDelegate.UpdateMachineImagesStatus(ctx); err != nil {
		return fmt.Errorf("failed to update the machine image status: %w", err)
	}

	// Get the list of all existing machine deployments.
	existingMachineDeployments := &machinev1alpha1.MachineDeploymentList{}
	if err := a.seedClient.List(ctx, existingMachineDeployments, client.InNamespace(worker.Namespace)); err != nil {
		return err
	}

	// Generate machine deployment configuration based on previously computed list of deployments and deploy them.
	if err := deployMachineDeployments(ctx, log, a.seedClient, cluster, worker, existingMachineDeployments, wantedMachineDeployments, clusterAutoscalerUsed); err != nil {
		return fmt.Errorf("failed to generate the machine deployment config: %w", err)
	}

	// update machineDeploymentsLastUpdateTime and the machine deployment slice in worker status
	if err := a.updateWorkerStatusMachineDeployments(ctx, worker, wantedMachineDeployments); err != nil {
		return fmt.Errorf("failed to update the machine deployments in worker status: %w", err)
	}

	// Wait until all generated machine deployments are healthy/available.
	waitErr := a.waitUntilWantedMachineDeploymentsAvailable(ctx, log, cluster, worker, existingMachineDeployments, existingMachineClassNames, wantedMachineDeployments)

	// Update the worker status with the worker pool hash for in-place update worker pools.
	// This runs regardless of the wait result above, so that in-place update worker pools which already completed
	// their update get their hash (and thus their pending status) cleared independently of unrelated pools which
	// might keep the wait from succeeding (e.g. a stuck rolling update). For each in-place update worker pool we
	// check that all its machine deployments are fully updated before writing the hash.
	// The worker controller is triggered when a machine is updated, so this can also happen in a later reconciliation.
	if err := a.updateWorkerStatusInPlaceUpdateWorkerPoolHash(ctx, worker, cluster); err != nil {
		return fmt.Errorf("failed to update the worker status with the worker pool hash for in-place update worker pools: %w", err)
	}

	if waitErr != nil {
		// check if the machine-controller-manager is stuck
		isStuck, msg, err2 := a.IsMachineControllerStuck(ctx, worker)
		if err2 != nil {
			log.Error(err2, "Failed to check if the machine-controller-manager pod is stuck after unsuccessfully waiting for all machine deployments to be ready")
			// continue in order to return `err` and determine error codes
		}

		if isStuck {
			podList := corev1.PodList{}
			if err2 := a.seedClient.List(ctx, &podList, client.InNamespace(worker.Namespace), client.MatchingLabels{"role": "machine-controller-manager"}); err2 != nil {
				return fmt.Errorf("failed to list machine-controller-manager pods for worker (%s/%s): %w", worker.Namespace, worker.Name, err2)
			}

			for _, pod := range podList.Items {
				if err2 := a.seedClient.Delete(ctx, &pod); err2 != nil {
					return fmt.Errorf("failed to delete stuck machine-controller-manager pod for worker (%s/%s): %w", worker.Namespace, worker.Name, err2)
				}
			}
			log.Info("Successfully deleted stuck machine-controller-manager pod", "reason", msg)
		}

		newError := fmt.Errorf("failed while waiting for all machine deployments to be ready: %w", waitErr)
		if a.errorCodeCheckFunc != nil {
			return v1beta1helper.NewErrorWithCodes(newError, a.errorCodeCheckFunc(waitErr)...)
		}
		return newError
	}

	// For Rolling → InPlace transitions that completed during the wait above, flip the MachineDeployment
	// strategy to InPlace now so the MachineDeployment reflects the correct strategy within this reconcile.
	if err := a.applyCompletedStrategyTransitions(ctx, worker, wantedMachineDeployments); err != nil {
		return fmt.Errorf("failed to apply completed strategy transitions: %w", err)
	}

	// Delete all old machine deployments (i.e. those which were not previously computed but exist in the cluster).
	if err := a.cleanupMachineDeployments(ctx, log, existingMachineDeployments, wantedMachineDeployments); err != nil {
		return fmt.Errorf("failed to cleanup the machine deployments: %w", err)
	}

	// Delete all old machine classes (i.e. those which were not previously computed but exist in the cluster).
	if err := a.cleanupMachineClasses(ctx, log, worker.Namespace, wantedMachineDeployments); err != nil {
		return fmt.Errorf("failed to cleanup the machine classes: %w", err)
	}

	// Delete all old machine class secrets (i.e. those which were not previously computed but exist in the cluster).
	if err := a.cleanupMachineClassSecrets(ctx, log, worker.Namespace, wantedMachineDeployments); err != nil {
		return fmt.Errorf("failed to cleanup the orphaned machine class secrets: %w", err)
	}

	deployment := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: v1beta1constants.DeploymentNameMachineControllerManager, Namespace: worker.Namespace}}
	if err := a.seedClient.Get(ctx, client.ObjectKeyFromObject(deployment), deployment); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed reading deployment %s: %w", client.ObjectKeyFromObject(deployment), err)
	}
	if ptr.Deref(deployment.Spec.Replicas, 0) > 0 {
		// Wait until all unwanted machine deployments are deleted from the system.
		if err := a.waitUntilUnwantedMachineDeploymentsDeleted(ctx, log, worker, wantedMachineDeployments); err != nil {
			return fmt.Errorf("error while waiting for all undesired machine deployments to be deleted: %w", err)
		}
	}

	// Scale down machine-controller-manager if shoot is hibernated.
	if isHibernationEnabled {
		if err := scaleMachineControllerManager(ctx, log, a.seedClient, worker, 0); err != nil {
			return err
		}
	}

	// Call post reconciliation hook after Worker reconciliation has happened.
	if err := workerDelegate.PostReconcileHook(ctx); err != nil {
		return fmt.Errorf("post worker reconciliation hook failed: %w", err)
	}

	return nil
}

func validateMachineDeploymentPoolNames(worker *extensionsv1alpha1.Worker, machineDeployments extensionsworkercontroller.MachineDeployments) error {
	workerPoolNames := sets.New[string]()
	for _, pool := range worker.Spec.Pools {
		workerPoolNames.Insert(pool.Name)
	}
	for _, deployment := range machineDeployments {
		if !workerPoolNames.Has(deployment.PoolName) {
			return fmt.Errorf("generated MachineDeployment %q references unknown worker pool %q", deployment.Name, deployment.PoolName)
		}
	}

	return nil
}

func deployMachineDeployments(
	ctx context.Context,
	log logr.Logger,
	cl client.Client,
	cluster *extensionscontroller.Cluster,
	worker *extensionsv1alpha1.Worker,
	existingMachineDeployments *machinev1alpha1.MachineDeploymentList,
	wantedMachineDeployments extensionsworkercontroller.MachineDeployments,
	clusterAutoscalerUsed bool,
) error {
	log.Info("Deploying machine deployments")

	// If the Shoot is hibernated, then mark all machines for forceful deletion to avoid respecting of PDBs/SLAs.
	isHibernated := extensionscontroller.IsHibernationEnabled(cluster)
	if isHibernated {
		if err := markAllMachinesForcefulDeletion(ctx, log, cl, worker.Namespace); err != nil {
			return fmt.Errorf("marking all machines for forceful deletion failed: %w", err)
		}
	}

	var (
		taskFns          = make([]flow.TaskFn, 0, len(wantedMachineDeployments))
		controlPlanePool = v1beta1helper.ControlPlaneWorkerPoolForShoot(cluster.Shoot.Spec.Provider.Workers)
	)
	for _, deployment := range wantedMachineDeployments {
		var (
			existingMachineDeployment     = getExistingMachineDeployment(existingMachineDeployments, deployment.Name)
			shootIsAwake                  = shootIsAwake(extensionscontroller.IsHibernationEnabled(cluster), existingMachineDeployments)
			deploymentForControlPlanePool = controlPlanePool != nil && controlPlanePool.Name == deployment.PoolName
		)

		taskFns = append(taskFns, func(ctx context.Context) error {
			return deployMachineDeployment(ctx, log, cl, worker, deployment, existingMachineDeployment, clusterAutoscalerUsed, isHibernated, shootIsAwake, deploymentForControlPlanePool)
		})
	}

	return flow.ParallelN(MaxConcurrentMachineTasks, taskFns...)(ctx)
}

func deployMachineDeployment(
	ctx context.Context,
	log logr.Logger,
	cl client.Client,
	worker *extensionsv1alpha1.Worker,
	deployment extensionsworkercontroller.MachineDeployment,
	existingMachineDeployment *machinev1alpha1.MachineDeployment,
	clusterAutoscalerUsed bool,
	isHibernationEnabled bool,
	shootIsAwake bool,
	deploymentForControlPlanePool bool,
) error {
	var labels = map[string]string{extensionsworkercontroller.LabelKeyMachineDeploymentName: deployment.Name}

	// For a Rolling → InPlace strategy transition, keep Rolling strategy until all nodes have been
	// replaced with the new InPlace MachineClass. This ensures the initial replacement happens via
	// rolling update (new machines created). Once the rollout is complete, flip to InPlace strategy.
	// getMachineLabels always receives the desired strategy so template labels are set to InPlace from
	// the start; the subsequent strategy flip therefore does not change the template and avoids a
	// second MCM rollout.
	effectiveStrategy := deployment.Strategy
	if existingMachineDeployment != nil &&
		existingMachineDeployment.Spec.Strategy.Type == machinev1alpha1.RollingUpdateMachineDeploymentStrategyType &&
		deployment.Strategy.Type == machinev1alpha1.InPlaceUpdateMachineDeploymentStrategyType {
		if existingMachineDeployment.Spec.Template.Spec.Class.Name != deployment.ClassName ||
			existingMachineDeployment.Status.UpdatedReplicas < existingMachineDeployment.Status.Replicas {
			effectiveStrategy = existingMachineDeployment.Spec.Strategy
		}
	}

	machineDeployment := &machinev1alpha1.MachineDeployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      deployment.Name,
			Namespace: worker.Namespace,
		},
	}

	if _, err := controllerutils.GetAndCreateOrMergePatch(ctx, cl, machineDeployment, func() error {
		metav1.SetMetaDataLabel(&machineDeployment.ObjectMeta, v1beta1constants.LabelWorkerPool, deployment.PoolName)
		for k, v := range deployment.ClusterAutoscalerAnnotations {
			if v == "" {
				delete(machineDeployment.GetAnnotations(), k)
			} else {
				metav1.SetMetaDataAnnotation(&machineDeployment.ObjectMeta, k, v)
			}
		}

		switch {
		// If the Shoot is hibernated then the machine deployment's replicas should be zero.
		case isHibernationEnabled:
			machineDeployment.Spec.Replicas = 0
		// If the cluster autoscaler is not enabled then min=max (as per API validation), hence
		// we can use either min or max.
		case !clusterAutoscalerUsed:
			machineDeployment.Spec.Replicas = deployment.Minimum
		// If the machine deployment does not yet exist we set replicas to min so that the cluster
		// autoscaler can scale them as required.
		case existingMachineDeployment == nil:
			if deployment.State != nil {
				// During restoration the actual replica count is in the State.Replicas
				// If wanted deployment has no corresponding existing deployment, but has State, then we are in restoration process
				machineDeployment.Spec.Replicas = deployment.State.Replicas
			} else {
				machineDeployment.Spec.Replicas = deployment.Minimum
			}
		// If the Shoot was hibernated and is now woken up we set replicas to min so that the cluster
		// autoscaler can scale them as required.
		case shootIsAwake:
			machineDeployment.Spec.Replicas = deployment.Minimum
		// If the shoot worker pool minimum was updated and if the current machine deployment replica
		// count is less than minimum, we update the machine deployment replica count to updated minimum.
		case machineDeployment.Spec.Replicas < deployment.Minimum:
			machineDeployment.Spec.Replicas = deployment.Minimum
		// If the shoot worker pool maximum was updated and if the current machine deployment replica
		// count is greater than maximum, we update the machine deployment replica count to updated maximum.
		case machineDeployment.Spec.Replicas > deployment.Maximum:
			machineDeployment.Spec.Replicas = deployment.Maximum
		}

		// machineDeployment.Spec.Replicas is not explicitly set for default switch case,
		// as it would have been already set by the client.Get() call in getAndCreateOrMergePatch().
		// This is done to avoid overwriting the machineDeployment.Spec.Replicas value
		// which is fetched from the client.Get() call in getAndCreateOrMergePatch()
		// and hence causing unnecessary updates to the machineDeployment.Spec.Replicas
		machineDeployment.Spec.RevisionHistoryLimit = new(int32(0))
		machineDeployment.Spec.MinReadySeconds = 500
		machineDeployment.Spec.Strategy = effectiveStrategy
		machineDeployment.Spec.Selector = &metav1.LabelSelector{
			MatchLabels: labels,
		}
		machineDeployment.Spec.AutoPreserveFailedMachineMax = deployment.AutoPreserveFailedMachineMax
		machineDeployment.Spec.Template = machinev1alpha1.MachineTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels: getMachineLabels(deployment.Strategy, labels, worker.Name),
			},
			Spec: machinev1alpha1.MachineSpec{
				Class: machinev1alpha1.ClassSpec{
					Kind: "MachineClass",
					Name: deployment.ClassName,
				},
				NodeTemplateSpec: machinev1alpha1.NodeTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Annotations: deployment.Annotations,
						Labels:      deployment.Labels,
					},
					Spec: corev1.NodeSpec{
						Taints: deployment.Taints,
					},
				},
				MachineConfiguration: deployment.MachineConfiguration,
			},
		}
		if existingMachineDeployment != nil && existingMachineDeployment.Spec.Template.Annotations != nil {
			for k, v := range existingMachineDeployment.Spec.Template.Annotations {
				metav1.SetMetaDataAnnotation(&machineDeployment.Spec.Template.ObjectMeta, k, v)
			}
		}

		if deploymentForControlPlanePool {
			metav1.SetMetaDataAnnotation(&machineDeployment.Spec.Template.ObjectMeta, gardenerutils.AnnotationKeySuspendInstanceDeletion, gardenerutils.AnnotationValueSuspendInstanceDeletion)

			// `MachineConfiguration` is a pointer in `Machine.Spec`, so it must be initialized before setting
			// `NodeConditions` below (do not remove this nil-guard).
			if machineDeployment.Spec.Template.Spec.MachineConfiguration == nil {
				machineDeployment.Spec.Template.Spec.MachineConfiguration = &machinev1alpha1.MachineConfiguration{}
			}
			// When no node conditions are configured for this pool, machine-controller-manager falls back to its own
			// default set. Appending to this default (instead of a nil value) prevents the control plane machines from
			// losing machine-controller-manager's default node conditions.
			nodeConditions := defaultMachineControllerManagerNodeConditions
			if machineDeployment.Spec.Template.Spec.NodeConditions != nil {
				nodeConditions = *machineDeployment.Spec.Template.Spec.NodeConditions
			}
			machineDeployment.Spec.Template.Spec.NodeConditions = new(strings.Join([]string{nodeConditions, string(nodeagentconfigv1alpha1.ConditionTypeCriticalControlPlanePodsUnhealthy)}, ","))
		}

		log.Info("Deploying machine deployment", "machineDeployment", client.ObjectKeyFromObject(machineDeployment), "replicas", machineDeployment.Spec.Replicas)
		return nil
	}); err != nil {
		return fmt.Errorf("could not deploy machine deployment '%s': %w", client.ObjectKeyFromObject(machineDeployment), err)
	}

	return nil
}

// applyCompletedStrategyTransitions flips MachineDeployment strategies to InPlace for any
// Rolling → InPlace transitions that completed during the current reconcile.
func (a *genericActuator) applyCompletedStrategyTransitions(ctx context.Context, worker *extensionsv1alpha1.Worker, wantedMachineDeployments extensionsworkercontroller.MachineDeployments) error {
	existingMDs := &machinev1alpha1.MachineDeploymentList{}
	if err := a.seedClient.List(ctx, existingMDs, client.InNamespace(worker.Namespace)); err != nil {
		return err
	}

	for _, deployment := range wantedMachineDeployments {
		if deployment.Strategy.Type != machinev1alpha1.InPlaceUpdateMachineDeploymentStrategyType {
			continue
		}
		existingMD := getExistingMachineDeployment(existingMDs, deployment.Name)
		if existingMD == nil ||
			existingMD.Spec.Strategy.Type != machinev1alpha1.RollingUpdateMachineDeploymentStrategyType ||
			existingMD.Spec.Template.Spec.Class.Name != deployment.ClassName ||
			existingMD.Status.UpdatedReplicas < existingMD.Status.Replicas {
			continue
		}
		patch := client.MergeFrom(existingMD.DeepCopy())
		existingMD.Spec.Strategy = deployment.Strategy
		if err := a.seedClient.Patch(ctx, existingMD, patch); err != nil {
			return fmt.Errorf("failed to flip strategy for machine deployment %q to InPlace: %w", existingMD.Name, err)
		}
	}
	return nil
}

func getMachineLabels(strategy machinev1alpha1.MachineDeploymentStrategy, labels map[string]string, workerName string) map[string]string {
	if strategy.Type != machinev1alpha1.InPlaceUpdateMachineDeploymentStrategyType {
		return labels
	}

	return utils.MergeStringMaps(labels, map[string]string{
		v1beta1constants.LabelWorkerName: workerName,
	})
}

// waitUntilWantedMachineDeploymentsAvailable waits until all the desired <machineDeployments> were marked as healthy /
// available by the machine-controller-manager. It polls the status every 5 seconds.
func (a *genericActuator) waitUntilWantedMachineDeploymentsAvailable(ctx context.Context, log logr.Logger, cluster *extensionscontroller.Cluster, worker *extensionsv1alpha1.Worker, existingMachineDeployments *machinev1alpha1.MachineDeploymentList, alreadyExistingMachineClassNames sets.Set[string], wantedMachineDeployments extensionsworkercontroller.MachineDeployments) error {
	alreadyExistingMachineDeploymentNames := sets.Set[string]{}
	for _, deployment := range existingMachineDeployments.Items {
		alreadyExistingMachineDeploymentNames.Insert(deployment.Name)
	}

	log.Info("Waiting until wanted machine deployments are available")

	return retryutils.UntilTimeout(ctx, 5*time.Second, 5*time.Minute, func(ctx context.Context) (bool, error) {
		var numHealthyDeployments, numUpdated, numAvailable, numUnavailable, numDesired, numberOfAwakeMachines,
			numNeedUpdateManualInPlace, numOldMachinesNotUpdateCandidateManualInPlace, numPreservedFailed int32

		// Get the list of all machine deployments
		machineDeployments := &machinev1alpha1.MachineDeploymentList{}
		if err := a.seedClient.List(ctx, machineDeployments, client.InNamespace(worker.Namespace)); err != nil {
			return retryutils.SevereError(err)
		}

		// Get the list of all machine sets
		machineSets := &machinev1alpha1.MachineSetList{}
		if err := a.seedClient.List(ctx, machineSets, client.InNamespace(worker.Namespace)); err != nil {
			return retryutils.SevereError(err)
		}

		// map the owner reference to the machine sets
		ownerReferenceToMachineSet := gardenerutils.BuildOwnerToMachineSetsMap(machineSets.Items)

		// Get the list of all machines
		machines := &machinev1alpha1.MachineList{}
		if err := a.seedClient.List(ctx, machines, client.InNamespace(worker.Namespace)); err != nil {
			return retryutils.SevereError(err)
		}

		machineSetToMachinesMap := gardenerutils.BuildMachineSetToMachinesMap(machines.Items)

		// Collect the numbers of available and desired replicas.
		for _, deployment := range machineDeployments.Items {
			wantedDeployment := wantedMachineDeployments.FindByName(deployment.Name)

			// Filter out all machine deployments that are not desired (any more).
			if wantedDeployment == nil {
				continue
			}

			// We want to wait until all wanted machine deployments have as many
			// available replicas as desired (specified in the .spec.replicas).
			// However, if we see any error in the status of the deployment then we return it.
			if machineErrs := extensionsworkerhelper.ReportFailedMachines(deployment.Status); machineErrs != nil {
				return retryutils.SevereError(machineErrs)
			}

			numberOfAwakeMachines += deployment.Status.Replicas

			// Skip further checks if cluster is hibernated because machine-controller-manager is usually scaled down during hibernation.
			if extensionscontroller.IsHibernationEnabled(cluster) {
				continue
			}

			// we only care about rolling updates when the cluster is not hibernated
			// when hibernated, just wait until the sum of `.Status.Replicas` over all machine deployments equals 0.
			machineSets := ownerReferenceToMachineSet[deployment.Name]
			// use `wanted deployment` for these checks, as the existing deployments can be based on an outdated cache
			alreadyExistingMachineDeployment := alreadyExistingMachineDeploymentNames.Has(wantedDeployment.Name)
			newMachineClass := !alreadyExistingMachineClassNames.Has(wantedDeployment.ClassName)

			if alreadyExistingMachineDeployment && newMachineClass {
				log.Info("Machine deployment is performing a rolling update", "machineDeployment", &deployment)
				// Already existing machine deployments with a rolling update should have > 1 machine sets
				if len(machineSets) <= 1 {
					err := fmt.Errorf("waiting for the machine-controller-manager to create the machine sets for the machine deployment (%s/%s)", deployment.Namespace, deployment.Name)
					log.Error(err, "Minor error while waiting for wanted MachineDeployments to become available")
					return retryutils.MinorError(err)
				}
			}

			// If the Shoot is not hibernated we want to make sure that the machine set with the right
			// machine class for the machine deployment is deployed by the machine-controller-manager
			latestMachineSet := extensionsworkerhelper.GetMachineSetWithMachineClass(wantedDeployment.Name, wantedDeployment.ClassName, ownerReferenceToMachineSet)
			if latestMachineSet == nil {
				return retryutils.MinorError(fmt.Errorf("waiting for the machine-controller-manager to create the updated machine set for the machine deployment (%s/%s)", deployment.Namespace, deployment.Name))
			}

			// If the Shoot is not hibernated we want to wait until all wanted machine deployments have as many
			// available replicas as desired (specified in the .spec.replicas).
			if health.CheckMachineDeployment(&deployment) == nil {
				numHealthyDeployments++
			}

			if gardenerutils.IsMachineDeploymentStrategyManualInPlace(deployment.Spec.Strategy) {
				oldMachineSetsTotalReplicas := int32(0)
				oldMachineSets := extensionsworkerhelper.GetOldMachineSets(machineSets, *latestMachineSet)
				for _, oldMachineSet := range oldMachineSets {
					// We're not relying on MachineDeployment's status.replicas and status.updatedReplicas,
					// because while the underlying MachineSet's replica count is updated immediately after a machine update,
					// the MachineDeployment status may take additional time to reflect the changes.
					oldMachineSetsTotalReplicas += oldMachineSet.Status.Replicas
					machines := machineSetToMachinesMap[oldMachineSet.Name]
					for _, machine := range machines {
						cond := extensionsworkercontroller.GetMachineCondition(&machine, machinev1alpha1.NodeInPlaceUpdate)
						if cond != nil && cond.Reason != machinev1alpha1.CandidateForUpdate {
							numOldMachinesNotUpdateCandidateManualInPlace++
						}
					}
				}

				numNeedUpdateManualInPlace += oldMachineSetsTotalReplicas
			}

			numDesired += deployment.Spec.Replicas
			numUpdated += deployment.Status.UpdatedReplicas
			numAvailable += deployment.Status.AvailableReplicas
			numUnavailable += deployment.Status.UnavailableReplicas
			numPreservedFailed += deployment.Status.PreservedFailedReplicas
		}

		var msg string
		switch {
		case !extensionscontroller.IsHibernationEnabled(cluster):
			// numUpdated == numberOfAwakeMachines waits until the old machine is deleted in the case of a rolling update with maxUnavailability = 0
			// numUnavailable == 0 makes sure that every machine joined the cluster (during creation & in the case of a rolling update with maxUnavailability > 0)
			// When there are preserved failed machines in the cluster, if numUnavailable <= numPreservedFailed,
			// it would mean all unavailable machines are preserved failed machines.
			// In such cases, shoot reconciliation must be allowed to progress.
			if (numUpdated+numNeedUpdateManualInPlace) == numberOfAwakeMachines && int(numHealthyDeployments) == len(wantedMachineDeployments) &&
				numOldMachinesNotUpdateCandidateManualInPlace == 0 {
				if numUnavailable == 0 || (numPreservedFailed > 0 && numUnavailable <= numPreservedFailed) {
					return retryutils.Ok()
				}
			}

			if numUnavailable == 0 && numAvailable == numDesired && (numUpdated+numNeedUpdateManualInPlace) < numberOfAwakeMachines {
				msg = fmt.Sprintf("Waiting until all old machines are drained and terminated. Waiting for %d machine(s)...", numberOfAwakeMachines-numUpdated)
			}

			if numOldMachinesNotUpdateCandidateManualInPlace > 0 {
				if msg != "" {
					msg += "\n"
				}

				msg += fmt.Sprintf("Waiting until %d old machines are updated...", numOldMachinesNotUpdateCandidateManualInPlace)
				break
			}

			msg = fmt.Sprintf("Waiting until machines are available (%d/%d desired machine(s) available, %d/%d machine(s) updated, %d machine(s) pending, %d preserved failed machine(s), %d/%d machinedeployments available)...",
				numAvailable, numDesired, numUpdated+numNeedUpdateManualInPlace, numDesired, numUnavailable, numPreservedFailed, numHealthyDeployments, len(wantedMachineDeployments))

		default:
			if numberOfAwakeMachines == 0 {
				return retryutils.Ok()
			}
			msg = fmt.Sprintf("Waiting until all machines have been hibernated (%d still awake)...", numberOfAwakeMachines)
		}

		// TODO: Rework logging in this method. There should be one proper log message per MachineDeployment and on aggregated error to return.
		// Currently, later MachineDeployments override earlier messages, logs are not structured, etc.
		log.Info(msg) //nolint:logcheck
		return retryutils.MinorError(errors.New(msg))
	})
}

// waitUntilUnwantedMachineDeploymentsDeleted waits until all the undesired <machineDeployments> are deleted from the
// system. It polls the status every 5 seconds.
func (a *genericActuator) waitUntilUnwantedMachineDeploymentsDeleted(ctx context.Context, log logr.Logger, worker *extensionsv1alpha1.Worker, wantedMachineDeployments extensionsworkercontroller.MachineDeployments) error {
	log.Info("Waiting until unwanted machine deployments are deleted")
	return retryutils.UntilTimeout(ctx, 5*time.Second, 5*time.Minute, func(ctx context.Context) (bool, error) {
		existingMachineDeployments := &machinev1alpha1.MachineDeploymentList{}
		if err := a.seedClient.List(ctx, existingMachineDeployments, client.InNamespace(worker.Namespace)); err != nil {
			return retryutils.SevereError(err)
		}

		for _, existingMachineDeployment := range existingMachineDeployments.Items {
			if !wantedMachineDeployments.HasDeployment(existingMachineDeployment.Name) {
				for _, failedMachine := range existingMachineDeployment.Status.FailedMachines {
					return retryutils.SevereError(fmt.Errorf("machine %s failed: %s", failedMachine.Name, failedMachine.LastOperation.Description))
				}

				log.Info("Waiting until unwanted machine deployment is deleted", "machineDeployment", &existingMachineDeployment)
				return retryutils.MinorError(fmt.Errorf("at least one unwanted machine deployment (%s) still exists", existingMachineDeployment.Name))
			}
		}

		return retryutils.Ok()
	})
}

func (a *genericActuator) updateWorkerStatusMachineDeployments(ctx context.Context, worker *extensionsv1alpha1.Worker, machineDeployments extensionsworkercontroller.MachineDeployments) error {
	if len(machineDeployments) == 0 {
		return nil
	}

	var statusMachineDeployments []extensionsv1alpha1.MachineDeployment
	for _, machineDeployment := range machineDeployments {
		statusMachineDeployments = append(statusMachineDeployments, extensionsv1alpha1.MachineDeployment{
			Name:     machineDeployment.Name,
			Minimum:  machineDeployment.Minimum,
			Maximum:  machineDeployment.Maximum,
			Priority: machineDeployment.Priority,
		})
	}
	updateTime := metav1.Now()

	patch := client.MergeFrom(worker.DeepCopy())
	worker.Status.MachineDeployments = statusMachineDeployments
	worker.Status.MachineDeploymentsLastUpdateTime = &updateTime
	return a.seedClient.Status().Patch(ctx, worker, patch)
}

func (a *genericActuator) updateWorkerStatusInPlaceUpdateWorkerPoolHash(ctx context.Context, worker *extensionsv1alpha1.Worker, cluster *extensionscontroller.Cluster) error {
	// Calculate worker pool hash for worker pools which are in-place updated.
	// This hash doesn't include the hash of provider config from the pool.
	var (
		inPlaceUpdateWorkerPoolToHashMap = make(map[string]string, len(worker.Spec.Pools))
		currentWorkerPools               = sets.New[string]()
	)

	for _, pool := range worker.Spec.Pools {
		// Skip the worker pool if it's strategy is not in-place update.
		if !v1beta1helper.IsUpdateStrategyInPlace(pool.UpdateStrategy) {
			continue
		}

		currentWorkerPools.Insert(pool.Name)

		// Only write the hash once all machine deployments of the worker pool are fully updated.
		// For ManualInPlaceUpdate pools the machines are updated by the user over time; for AutoInPlaceUpdate pools
		// this guards against writing the hash prematurely when an unrelated pool kept the availability wait from
		// succeeding (see updateWorkerStatusInPlaceUpdateWorkerPoolHash caller).
		machineDeploymentList := &machinev1alpha1.MachineDeploymentList{}
		if err := a.seedClient.List(ctx,
			machineDeploymentList,
			client.InNamespace(worker.Namespace),
			client.MatchingLabels{
				v1beta1constants.LabelWorkerPool: pool.Name,
			},
		); err != nil {
			return fmt.Errorf("failed to list machine deployments for worker pool %q: %w", pool.Name, err)
		}

		// Skip the worker pool if there are machine deployments which are not updated.
		if slices.ContainsFunc(machineDeploymentList.Items, func(mcd machinev1alpha1.MachineDeployment) bool {
			return mcd.Status.UpdatedReplicas < mcd.Status.Replicas
		}) {
			continue
		}

		workerPoolHash, err := gardenerutils.CalculateWorkerPoolHashForInPlaceUpdate(
			pool.Name,
			pool.KubernetesVersion,
			pool.KubeletConfig,
			pool.MachineImage.Version,
			cluster.Shoot.Status.Credentials,
		)
		if err != nil {
			return fmt.Errorf("failed to calculate worker pool hash for in-place update: %w", err)
		}

		inPlaceUpdateWorkerPoolToHashMap[pool.Name] = workerPoolHash
	}

	var currentMap map[string]string
	if worker.Status.InPlaceUpdates != nil {
		currentMap = worker.Status.InPlaceUpdates.WorkerPoolToHashMap
	}

	// No need to patch if the status hash map is already up-to-date.
	if maps.Equal(inPlaceUpdateWorkerPoolToHashMap, currentMap) {
		return nil
	}

	patch := client.MergeFrom(worker.DeepCopy())
	// Remove the worker pools that are not present in the current worker spec.
	for workerPool := range currentMap {
		if !currentWorkerPools.Has(workerPool) {
			delete(currentMap, workerPool)
		}
	}

	if worker.Status.InPlaceUpdates == nil {
		worker.Status.InPlaceUpdates = &extensionsv1alpha1.InPlaceUpdatesWorkerStatus{}
	}
	worker.Status.InPlaceUpdates.WorkerPoolToHashMap = utils.MergeStringMaps(currentMap, inPlaceUpdateWorkerPoolToHashMap)
	return a.seedClient.Status().Patch(ctx, worker, patch)
}

// Helper functions

func shootIsAwake(isHibernated bool, existingMachineDeployments *machinev1alpha1.MachineDeploymentList) bool {
	if isHibernated {
		return false
	}

	for _, existingMachineDeployment := range existingMachineDeployments.Items {
		if existingMachineDeployment.Spec.Replicas != 0 {
			return false
		}
	}
	return true
}

func getExistingMachineDeployment(existingMachineDeployments *machinev1alpha1.MachineDeploymentList, name string) *machinev1alpha1.MachineDeployment {
	if idx := slices.IndexFunc(existingMachineDeployments.Items, func(machineDeployment machinev1alpha1.MachineDeployment) bool {
		return machineDeployment.Name == name
	}); idx != -1 {
		return &existingMachineDeployments.Items[idx]
	}
	return nil
}

// ReadMachineConfiguration reads the configuration from worker-pool and returns the corresponding configuration of machine-deployment.
func ReadMachineConfiguration(pool extensionsv1alpha1.WorkerPool) *machinev1alpha1.MachineConfiguration {
	machineConfiguration := &machinev1alpha1.MachineConfiguration{}
	poolSettings := pool.MachineControllerManagerSettings
	if poolSettings != nil {
		if poolSettings.MachineDrainTimeout != nil {
			machineConfiguration.MachineDrainTimeout = poolSettings.MachineDrainTimeout
		}
		if poolSettings.MachineHealthTimeout != nil {
			machineConfiguration.MachineHealthTimeout = poolSettings.MachineHealthTimeout
		}
		if poolSettings.MachineCreationTimeout != nil {
			machineConfiguration.MachineCreationTimeout = poolSettings.MachineCreationTimeout
		}
		if poolSettings.MaxEvictRetries != nil {
			machineConfiguration.MaxEvictRetries = poolSettings.MaxEvictRetries
		}
		if len(poolSettings.NodeConditions) > 0 {
			nodeConditions := strings.Join(poolSettings.NodeConditions, ",")
			machineConfiguration.NodeConditions = &nodeConditions
		}
		if poolSettings.MachineInPlaceUpdateTimeout != nil {
			machineConfiguration.MachineInPlaceUpdateTimeout = poolSettings.MachineInPlaceUpdateTimeout
		}
		if poolSettings.DisableHealthTimeout != nil {
			machineConfiguration.DisableHealthTimeout = poolSettings.DisableHealthTimeout
		}
		if poolSettings.MachinePreserveTimeout != nil {
			machineConfiguration.MachinePreserveTimeout = poolSettings.MachinePreserveTimeout
		}
	}
	return machineConfiguration
}
