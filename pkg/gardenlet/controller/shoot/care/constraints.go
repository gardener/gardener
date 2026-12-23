// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package care

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	"github.com/go-logr/logr"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/component/gardener/resourcemanager"
	"github.com/gardener/gardener/pkg/gardenlet/operation/botanist/matchers"
	"github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	"github.com/gardener/gardener/pkg/utils"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	kuberneteshealth "github.com/gardener/gardener/pkg/utils/kubernetes/health"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
	secretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager"
)

const (
	// WebhookMaximumTimeoutSecondsNotProblematic is the maximum timeout in seconds a webhooks on critical resources can
	// have in order to not be considered as a problematic webhook by the constraints checks. Any webhook on critical
	// resources with a larger timeout is considered to be problematic.
	WebhookMaximumTimeoutSecondsNotProblematic = 15
	// WebhookMaximumTimeoutSecondsNotProblematicForLeases is the maximum timeout in seconds a webhooks on lease resources in
	// kube-system namespace can have in order to not be considered as a problematic webhook by the constraints checks.
	// Any webhook on lease resources in kube-system namespace with a larger timeout can break leader election of essential
	// control plane controllers.
	WebhookMaximumTimeoutSecondsNotProblematicForLeases = 3

	stringControlPlaneKubernetesVersion = "ControlPlaneKubernetesVersion"
	stringMachineImageVersions          = "MachineImageVersions"
	stringKubeletVersion                = "KubeletVersion"
	stringNotApplicable                 = "NotApplicable"
)

func shootHibernatedConstraints(clock clock.Clock, conditions ...gardencorev1beta1.Condition) []gardencorev1beta1.Condition {
	hibernationConditions := make([]gardencorev1beta1.Condition, 0, len(conditions))
	for _, cond := range conditions {
		// Not applicable during hibernation — skip entirely.
		if cond.Type == gardencorev1beta1.ShootManualInPlaceWorkersUpdated || cond.Type == gardencorev1beta1.ShootPreservedFailedMachinesAbsent {
			continue
		}
		// Optional constraint computed before the hibernation guard.
		// Only preserve it if it's non-True (i.e. there are ignored MRs worth showing).
		// When True, drop it — consistent with filterOptionalConstraints behaviour.
		if cond.Type == gardencorev1beta1.ShootManagedResourcesHonored {
			if cond.Status != gardencorev1beta1.ConditionTrue {
				hibernationConditions = append(hibernationConditions, cond)
			}
			continue
		}
		// Optional constraint computed before the hibernation guard.
		// Only preserve it if it's non-True (i.e. the configuration is problematic).
		// When True, drop it — consistent with filterOptionalConstraints behaviour.
		if cond.Type == gardencorev1beta1.ShootAutomaticCredentialsRotationPossible {
			if cond.Status != gardencorev1beta1.ConditionTrue {
				hibernationConditions = append(hibernationConditions, cond)
			}
			continue
		}

		if cond.Type == gardencorev1beta1.ShootControlPlaneKubernetesVersionSupported {
			if cond.Status != gardencorev1beta1.ConditionTrue {
				hibernationConditions = append(hibernationConditions, cond)
			}
			continue
		}

		if cond.Type == gardencorev1beta1.ShootMachineImagesVersionSupported {
			if cond.Status != gardencorev1beta1.ConditionTrue {
				hibernationConditions = append(hibernationConditions, cond)
			}
			continue
		}

		if cond.Type == gardencorev1beta1.ShootWorkerPoolKubeletVersionSupported {
			if cond.Status != gardencorev1beta1.ConditionTrue {
				hibernationConditions = append(hibernationConditions, cond)
			}
			continue
		}

		hibernationConditions = append(hibernationConditions, v1beta1helper.UpdatedConditionWithClock(clock, cond, gardencorev1beta1.ConditionTrue, "ConstraintNotChecked", "Shoot cluster has been hibernated."))
	}
	return hibernationConditions
}

func shootControlPlaneNotRunningConstraints(clock clock.Clock, conditions ...gardencorev1beta1.Condition) []gardencorev1beta1.Condition {
	constraints := make([]gardencorev1beta1.Condition, 0, len(conditions))
	for _, cond := range conditions {
		constraints = append(constraints, v1beta1helper.UpdatedConditionWithClock(clock, cond, gardencorev1beta1.ConditionFalse, "ConstraintNotChecked", "Shoot control plane is not running at the moment."))
	}
	return constraints
}

// Constraint contains required information for shoot constraint checks.
type Constraint struct {
	shoot *shoot.Shoot

	gardenClient           client.Client
	seedClient             client.Client
	initializeShootClients ShootClientInit
	shootClient            client.Client

	log   logr.Logger
	clock clock.Clock
}

// NewConstraint returns a new constraint instance.
func NewConstraint(
	log logr.Logger,
	shoot *shoot.Shoot,
	gardenClient client.Client,
	seedClient client.Client,
	shootClientInit ShootClientInit,
	clock clock.Clock,
) *Constraint {
	return &Constraint{
		clock:                  clock,
		shoot:                  shoot,
		gardenClient:           gardenClient,
		seedClient:             seedClient,
		initializeShootClients: shootClientInit,
		log:                    log,
	}
}

// Check checks all given constraints.
func (c *Constraint) Check(
	ctx context.Context,
	constraints ShootConstraints,
) []gardencorev1beta1.Condition {
	updatedConstraints := c.constraintsChecks(ctx, constraints)
	lastOp := c.shoot.GetInfo().Status.LastOperation
	lastErrors := c.shoot.GetInfo().Status.LastErrors
	return PardonConditions(c.clock, updatedConstraints, lastOp, lastErrors)
}

func (c *Constraint) constraintsChecks(
	ctx context.Context,
	constraints ShootConstraints,
) []gardencorev1beta1.Condition {
	// Check whether any ManagedResources in the shoot's control plane namespace have been annotated with
	// resources.gardener.cloud/ignore=true, which disables their reconciliation.
	managedResourceList := &resourcesv1alpha1.ManagedResourceList{}
	if err := c.seedClient.List(ctx, managedResourceList, client.InNamespace(c.shoot.ControlPlaneNamespace)); err != nil {
		constraints.managedResourcesHonored = v1beta1helper.UpdatedConditionUnknownErrorWithClock(c.clock, constraints.managedResourcesHonored,
			fmt.Errorf("could not list ManagedResources in shoot namespace in seed to check for ignored resources: %w", err))
	} else {
		status, reason, message := kuberneteshealth.CheckManagedResourcesHonored(managedResourceList.Items)
		constraints.managedResourcesHonored = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.managedResourcesHonored, status, reason, message)
	}
	status, reason, message, err := c.checkPreservation(ctx)
	if err != nil {
		constraints.preservedFailedMachinesAbsent = v1beta1helper.UpdatedConditionUnknownErrorWithClock(c.clock, constraints.preservedFailedMachinesAbsent, err)
	} else {
		constraints.preservedFailedMachinesAbsent = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.preservedFailedMachinesAbsent, status, reason, message)
	}

	status, reason, message, err = c.CheckIfControlPlaneKubernetesVersionIsSupported(ctx, c.gardenClient)
	if err != nil {
		constraints.controlPlaneKubernetesVersionSupported = v1beta1helper.UpdatedConditionUnknownErrorWithClock(c.clock, constraints.controlPlaneKubernetesVersionSupported, err)
	} else {
		constraints.controlPlaneKubernetesVersionSupported = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.controlPlaneKubernetesVersionSupported, status, reason, message)
	}

	status, reason, message, err = c.CheckIfMachineImageVersionIsSupported(ctx, c.gardenClient)
	if err != nil {
		constraints.machineImagesVersionSupported = v1beta1helper.UpdatedConditionUnknownErrorWithClock(c.clock, constraints.machineImagesVersionSupported, err)
	} else {
		constraints.machineImagesVersionSupported = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.machineImagesVersionSupported, status, reason, message)
	}

	status, reason, message, err = c.CheckIfWorkerPoolKubeletVersionIsSupported(ctx, c.gardenClient)
	if err != nil {
		constraints.workerPoolKubeletVersionSupported = v1beta1helper.UpdatedConditionUnknownErrorWithClock(c.clock, constraints.workerPoolKubeletVersionSupported, err)
	} else {
		constraints.workerPoolKubeletVersionSupported = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.workerPoolKubeletVersionSupported, status, reason, message)
	}

	status, reason, message = c.checkIfAutomaticCredentialsRotationPossible()
	constraints.automaticCredentialsRotationPossible = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.automaticCredentialsRotationPossible, status, reason, message)

	if c.shoot.HibernationEnabled || c.shoot.GetInfo().Status.IsHibernated {
		return shootHibernatedConstraints(c.clock, constraints.ConvertToSlice()...)
	}

	// Check constraints not depending on the shoot's kube-apiserver to be up and running
	status, reason, message, errorCodes, err := c.CheckIfCACertificateValiditiesAcceptable(ctx)
	if err != nil {
		constraints.caCertificateValiditiesAcceptable = v1beta1helper.UpdatedConditionUnknownErrorWithClock(c.clock, constraints.caCertificateValiditiesAcceptable, err)
	} else {
		constraints.caCertificateValiditiesAcceptable = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.caCertificateValiditiesAcceptable, status, reason, message, errorCodes...)
	}

	status, reason, message = c.checkIfManualInPlaceWorkersUpdated()
	constraints.manualInPlaceWorkersUpdated = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.manualInPlaceWorkersUpdated, status, reason, message)

	// Now check constraints depending on the shoot's kube-apiserver to be up and running
	shootClient, apiServerRunning, err := c.initializeShootClients()
	if err != nil {
		c.log.Error(err, "Could not initialize Shoot client for constraints check")

		message := fmt.Sprintf("Could not initialize Shoot client for constraints check: %+v", err)
		constraints.hibernationPossible = v1beta1helper.UpdatedConditionUnknownErrorMessageWithClock(c.clock, constraints.hibernationPossible, message)
		constraints.maintenancePreconditionsSatisfied = v1beta1helper.UpdatedConditionUnknownErrorMessageWithClock(c.clock, constraints.maintenancePreconditionsSatisfied, message)

		return filterOptionalConstraints(
			[]gardencorev1beta1.Condition{constraints.hibernationPossible, constraints.maintenancePreconditionsSatisfied},
			[]gardencorev1beta1.Condition{constraints.caCertificateValiditiesAcceptable, constraints.manualInPlaceWorkersUpdated, constraints.managedResourcesHonored, constraints.preservedFailedMachinesAbsent, constraints.automaticCredentialsRotationPossible, constraints.controlPlaneKubernetesVersionSupported, constraints.machineImagesVersionSupported, constraints.workerPoolKubeletVersionSupported},
		)
	}
	if !apiServerRunning {
		// don't check constraints if API server has already been deleted or has not been created yet
		return filterOptionalConstraints(
			shootControlPlaneNotRunningConstraints(c.clock, constraints.hibernationPossible, constraints.maintenancePreconditionsSatisfied),
			[]gardencorev1beta1.Condition{constraints.caCertificateValiditiesAcceptable, constraints.manualInPlaceWorkersUpdated, constraints.managedResourcesHonored, constraints.preservedFailedMachinesAbsent, constraints.automaticCredentialsRotationPossible, constraints.controlPlaneKubernetesVersionSupported, constraints.machineImagesVersionSupported, constraints.workerPoolKubeletVersionSupported},
		)
	}
	c.shootClient = shootClient.Client()

	status, reason, message, errorCodes, err = c.CheckForProblematicWebhooks(ctx)
	if err != nil {
		constraints.hibernationPossible = v1beta1helper.UpdatedConditionUnknownErrorWithClock(c.clock, constraints.hibernationPossible, err)
		constraints.maintenancePreconditionsSatisfied = v1beta1helper.UpdatedConditionUnknownErrorWithClock(c.clock, constraints.maintenancePreconditionsSatisfied, err)
	} else {
		constraints.hibernationPossible = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.hibernationPossible, status, reason, message, errorCodes...)
		constraints.maintenancePreconditionsSatisfied = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.maintenancePreconditionsSatisfied, status, reason, message, errorCodes...)
	}

	status, reason, message, err = c.checkIfCRDsWithProblematicConversionWebhooksPresent(ctx)
	if err != nil {
		constraints.crdsWithProblematicConversionWebhooks = v1beta1helper.UpdatedConditionUnknownErrorWithClock(c.clock, constraints.crdsWithProblematicConversionWebhooks, err)
	} else {
		constraints.crdsWithProblematicConversionWebhooks = v1beta1helper.UpdatedConditionWithClock(c.clock, constraints.crdsWithProblematicConversionWebhooks, status, reason, message)
	}

	return filterOptionalConstraints(
		[]gardencorev1beta1.Condition{constraints.hibernationPossible, constraints.maintenancePreconditionsSatisfied},
		[]gardencorev1beta1.Condition{constraints.caCertificateValiditiesAcceptable, constraints.crdsWithProblematicConversionWebhooks, constraints.manualInPlaceWorkersUpdated, constraints.managedResourcesHonored, constraints.preservedFailedMachinesAbsent, constraints.automaticCredentialsRotationPossible, constraints.controlPlaneKubernetesVersionSupported, constraints.machineImagesVersionSupported, constraints.workerPoolKubeletVersionSupported},
	)
}

var (
	notResourceManager   = utils.MustNewRequirement(v1beta1constants.LabelApp, selection.NotIn, resourcemanager.LabelValue)
	notManagedByGardener = utils.MustNewRequirement(resourcesv1alpha1.ManagedBy, selection.NotIn, resourcesv1alpha1.GardenerManager)
	labelSelector        = client.MatchingLabelsSelector{Selector: labels.NewSelector().Add(notResourceManager).Add(notManagedByGardener)}
)

func getValidatingWebhookConfigurations(ctx context.Context, client client.Client) ([]admissionregistrationv1.ValidatingWebhookConfiguration, error) {
	validatingWebhookConfigs := &admissionregistrationv1.ValidatingWebhookConfigurationList{}
	if err := client.List(ctx, validatingWebhookConfigs, labelSelector); err != nil {
		return nil, err
	}
	return validatingWebhookConfigs.Items, nil
}

func getMutatingWebhookConfigurations(ctx context.Context, c client.Client) ([]admissionregistrationv1.MutatingWebhookConfiguration, error) {
	mutatingWebhookConfigs := &admissionregistrationv1.MutatingWebhookConfigurationList{}
	if err := c.List(ctx, mutatingWebhookConfigs, labelSelector); err != nil {
		return nil, err
	}
	return mutatingWebhookConfigs.Items, nil
}

// CheckIfCACertificateValiditiesAcceptable checks whether there are CA certificates which are expiring in less than a
// year.
func (c *Constraint) CheckIfCACertificateValiditiesAcceptable(ctx context.Context) (gardencorev1beta1.ConditionStatus, string, string, []gardencorev1beta1.ErrorCode, error) {
	// CA certificates are valid for 10y, so let's only consider those certificates problematic which are valid for less
	// than 1y.
	const minimumValidity = 24 * time.Hour * 365

	secretList := &corev1.SecretList{}
	if err := c.seedClient.List(ctx, secretList, client.InNamespace(c.shoot.ControlPlaneNamespace), client.MatchingLabels{
		secretsmanager.LabelKeyManagedBy:       secretsmanager.LabelValueSecretsManager,
		secretsmanager.LabelKeyManagerIdentity: v1beta1constants.SecretManagerIdentityGardenlet,
		secretsmanager.LabelKeyPersist:         secretsmanager.LabelValueTrue,
	}); err != nil {
		return "", "", "", nil, fmt.Errorf("could not list secrets in shoot namespace in seed to check for expiring CA certificates: %w", err)
	}

	expiringCACertificates := make(map[string]time.Time, len(secretList.Items))
	for _, secret := range secretList.Items {
		if secret.Data[secretsutils.DataKeyCertificateCA] == nil || secret.Data[secretsutils.DataKeyPrivateKeyCA] == nil {
			continue
		}

		validUntilUnix, err := strconv.ParseInt(secret.Labels[secretsmanager.LabelKeyValidUntilTime], 10, 64)
		if err != nil {
			return "", "", "", nil, fmt.Errorf("could not parse %s label from secret %q: %w", secretsmanager.LabelKeyValidUntilTime, secret.Name, err)
		}
		validUntil := time.Unix(validUntilUnix, 0).UTC()

		if validUntil.Sub(c.clock.Now().UTC()) < minimumValidity {
			expiringCACertificates[secret.Labels[secretsmanager.LabelKeyName]] = validUntil
		}
	}

	if len(expiringCACertificates) > 0 {
		var msgs []string
		for name, validUntil := range expiringCACertificates {
			msgs = append(msgs, fmt.Sprintf("%q (expiring at %s)", name, validUntil))
		}

		return gardencorev1beta1.ConditionFalse,
			"ExpiringCACertificates",
			fmt.Sprintf("Some CA certificates are expiring in less than %s, you should rotate them: %s", minimumValidity, strings.Join(msgs, ", ")),
			nil,
			nil
	}

	return gardencorev1beta1.ConditionTrue,
		"NoExpiringCACertificates",
		fmt.Sprintf("All CA certificates are still valid for at least %s.", minimumValidity),
		nil,
		nil
}

func (c *Constraint) checkIfManualInPlaceWorkersUpdated() (gardencorev1beta1.ConditionStatus, string, string) {
	if v1beta1helper.IsWorkerless(c.shoot.GetInfo()) {
		return gardencorev1beta1.ConditionTrue,
			"NoWorkerPoolsWithManualInPlaceUpdateStrategyPending",
			"Shoot is workerless"
	}

	if c.shoot.GetInfo().Status.InPlaceUpdates == nil || c.shoot.GetInfo().Status.InPlaceUpdates.PendingWorkerUpdates == nil ||
		len(c.shoot.GetInfo().Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate) == 0 {
		return gardencorev1beta1.ConditionTrue,
			"NoWorkerPoolsWithManualInPlaceUpdateStrategyPending",
			"No worker pools with manual in-place update strategy are pending"
	}

	return gardencorev1beta1.ConditionFalse,
		"WorkerPoolsWithManualInPlaceUpdateStrategyPending",
		fmt.Sprintf("Some worker pools in your Shoot with update strategy ManualInPlaceUpdate are pending update: %s",
			strings.Join(c.shoot.GetInfo().Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate, ", "))
}

// checkIfCRDsWithProblematicConversionWebhooksPresent checks whether there are CRDs with multiple stored versions and
// conversion webhooks are present in the cluster.
func (c *Constraint) checkIfCRDsWithProblematicConversionWebhooksPresent(ctx context.Context) (gardencorev1beta1.ConditionStatus, string, string, error) {
	var (
		crdList                               = &apiextensionsv1.CustomResourceDefinitionList{}
		crdsWithProblematicConversionWebhooks = sets.New[string]()
	)

	if err := c.shootClient.List(ctx, crdList); err != nil {
		return "", "", "", fmt.Errorf("could not list CRDs in the shoot: %w", err)
	}

	for _, crd := range crdList.Items {
		if len(crd.Status.StoredVersions) > 1 && crd.Spec.Conversion != nil && crd.Spec.Conversion.Strategy == apiextensionsv1.WebhookConverter {
			crdsWithProblematicConversionWebhooks.Insert(crd.Name)
		}
	}

	if crdsWithProblematicConversionWebhooks.Len() > 0 {
		return gardencorev1beta1.ConditionFalse,
			"CRDsWithProblematicConversionWebhooks",
			fmt.Sprintf("Some CRDs in your cluster have multiple stored versions present and have a conversion webhook configured: %s. Please see https://github.com/gardener/gardener/blob/master/docs/usage/shoot/shoot_status.md#constraints for more details.",
				strings.Join(sets.List(crdsWithProblematicConversionWebhooks), ", ")),
			nil
	}

	return gardencorev1beta1.ConditionTrue,
		"NoCRDsWithProblematicConversionWebhooks",
		"No CRDs have multiple stored versions present and a conversion webhook configured",
		nil
}

func reasonForLifecycleClassification(name, classification string) string {
	return fmt.Sprintf("%sLifecycleClassification%s%s", name, strings.ToUpper(classification[:1]), classification[1:])
}

// CheckIfControlPlaneKubernetesVersionIsSupported checks if the Shoot's control plane Kubernetes version is classified as supported in the CloudProfile.
func (c *Constraint) CheckIfControlPlaneKubernetesVersionIsSupported(ctx context.Context, client client.Client) (gardencorev1beta1.ConditionStatus, string, string, error) {
	cloudProfile, err := gardenerutils.GetCloudProfile(ctx, client, c.shoot.GetInfo())
	if err != nil {
		return "", "", "", fmt.Errorf("could not get CloudProfile of shoot to check for supported control plane Kubernetes versions: %w", err)
	}

	versionFromShoot := c.shoot.GetInfo().Spec.Kubernetes.Version

	var classification gardencorev1beta1.VersionClassification

	for _, versionFromCloudProfile := range cloudProfile.Spec.Kubernetes.Versions {
		if versionFromCloudProfile.Version == versionFromShoot {
			classification = v1beta1helper.CurrentLifecycleClassification(versionFromCloudProfile)
			break
		}
	}

	switch classification {
	case gardencorev1beta1.ClassificationSupported:
		return gardencorev1beta1.ConditionTrue,
			reasonForLifecycleClassification(stringControlPlaneKubernetesVersion, string(classification)),
			fmt.Sprintf("The Shoot's control plane Kubernetes version is classified as %s in the CloudProfile.", classification),
			nil
	case gardencorev1beta1.ClassificationDeprecated, gardencorev1beta1.ClassificationExpired, gardencorev1beta1.ClassificationPreview, gardencorev1beta1.ClassificationUnavailable:
		return gardencorev1beta1.ConditionFalse,
			reasonForLifecycleClassification(stringControlPlaneKubernetesVersion, string(classification)),
			fmt.Sprintf("The Shoot's control plane Kubernetes version is classified as %s in the CloudProfile.", classification),
			nil
	default: // either someone added a classification to the VersionClassification constants or empty string
		return gardencorev1beta1.ConditionUnknown,
			reasonForLifecycleClassification(stringControlPlaneKubernetesVersion, string(gardencorev1beta1.ConditionUnknown)),
			fmt.Sprintf("Unknown lifecycle classification of the Shoot's control plane Kubernetes version: %s", versionFromShoot),
			fmt.Errorf("unknown lifecycle classification of the Shoot's control plane Kubernetes version: %s", versionFromShoot)
	}
}

func classificationToUrgencyScore(classification gardencorev1beta1.VersionClassification) int {
	switch classification {
	case gardencorev1beta1.ClassificationSupported:
		return 0
	case gardencorev1beta1.ClassificationPreview:
		return 1
	case gardencorev1beta1.ClassificationUnavailable:
		return 2
	case gardencorev1beta1.ClassificationDeprecated:
		return 3
	case gardencorev1beta1.ClassificationExpired:
		return 4
	default:
		return 99
	}
}

// CheckIfMachineImageVersionIsSupported checks if all machine image versions in the worker pool of the shoot are classified as supported in the CloudProfile.
func (c *Constraint) CheckIfMachineImageVersionIsSupported(ctx context.Context, client client.Client) (gardencorev1beta1.ConditionStatus, string, string, error) {
	workers := c.shoot.GetInfo().Spec.Provider.Workers
	if v1beta1helper.IsShootSelfHosted(workers) && !v1beta1helper.HasManagedInfrastructure(c.shoot.GetInfo()) {
		return gardencorev1beta1.ConditionTrue,
			reasonForLifecycleClassification(stringMachineImageVersions, stringNotApplicable),
			"For unmanaged infrastructure shoots, the OS is not managed by the shoot.",
			nil
	}
	cloudProfile, err := gardenerutils.GetCloudProfile(ctx, client, c.shoot.GetInfo())
	if err != nil {
		return "", "", "", fmt.Errorf("could not get CloudProfile of shoot to check for supported machine image versions: %w", err)
	}

	// Convert CloudProfile MachineImageVersions to a map so we don't have to iterate the whole structure for every worker.
	machineImages := make(map[string]map[string]*gardencorev1beta1.MachineImageVersion, len(cloudProfile.Spec.MachineImages))
	for _, machineImage := range cloudProfile.Spec.MachineImages {
		machineImageVersions := make(map[string]*gardencorev1beta1.MachineImageVersion, len(machineImage.Versions))
		for _, machineImageVersion := range machineImage.Versions {
			machineImageVersions[machineImageVersion.Version] = &machineImageVersion
		}
		// Our validation guarantees that the names are unique, see pkg/api/core/validation/utils.go:344
		machineImages[machineImage.Name] = machineImageVersions
	}

	mostUrgentClassificationScore := 0
	status := gardencorev1beta1.ConditionTrue
	reason := reasonForLifecycleClassification(stringMachineImageVersions, string(gardencorev1beta1.ClassificationSupported))
	message := "All of the Shoot's MachineImage versions are classified as supported."
	for _, worker := range workers {
		versions, foundMachine := machineImages[worker.Machine.Image.Name]
		if !foundMachine || worker.Machine.Image.Version == nil {
			return gardencorev1beta1.ConditionUnknown,
				reasonForLifecycleClassification(stringMachineImageVersions, string(gardencorev1beta1.ConditionUnknown)),
				fmt.Sprintf("At least one MachineImage of the Shoot is not found in the CloudProfile (MachineImage %s not found; there might be more, this list is not exhaustive).", worker.Machine.Image.Name),
				fmt.Errorf("at least one MachineImage of the Shoot is not found in the CloudProfile (MachineImage %s not found; there might be more, this list is not exhaustive)", worker.Machine.Image.Name)
		}
		version, foundVersion := versions[*worker.Machine.Image.Version]
		if !foundVersion {
			return gardencorev1beta1.ConditionUnknown,
				reasonForLifecycleClassification(stringMachineImageVersions, string(gardencorev1beta1.ConditionUnknown)),
				fmt.Sprintf("At least one MachineImage version of the Shoot is not found in the CloudProfile (MachineImage %s with version %s not found; there might be more, this list is not exhaustive).", worker.Machine.Image.Name, *worker.Machine.Image.Version),
				fmt.Errorf("at least one MachineImage version of the Shoot is not found in the CloudProfile (MachineImage %s with version %s not found; there might be more, this list is not exhaustive)", worker.Machine.Image.Name, *worker.Machine.Image.Version)
		}
		classification := v1beta1helper.CurrentLifecycleClassification(version.ExpirableVersion)
		switch classification {
		case gardencorev1beta1.ClassificationSupported, gardencorev1beta1.ClassificationDeprecated, gardencorev1beta1.ClassificationExpired, gardencorev1beta1.ClassificationPreview, gardencorev1beta1.ClassificationUnavailable:
		default:
			return gardencorev1beta1.ConditionUnknown,
				reasonForLifecycleClassification(stringMachineImageVersions, string(gardencorev1beta1.ConditionUnknown)),
				fmt.Sprintf("At least one MachineImage version of the Shoot has an unknown classification (MachineImage %s with version %s is classified as %s; there might be more, this list is not exhaustive).", worker.Machine.Image.Name, *worker.Machine.Image.Version, classification),
				fmt.Errorf("at least one MachineImage version of the Shoot has an unknown classification (MachineImage %s with version %s is classified as %s; there might be more, this list is not exhaustive)", worker.Machine.Image.Name, *worker.Machine.Image.Version, classification)
		}

		if classificationToUrgencyScore(classification) > mostUrgentClassificationScore {
			mostUrgentClassificationScore = classificationToUrgencyScore(classification)
			status = gardencorev1beta1.ConditionFalse
			reason = reasonForLifecycleClassification(stringMachineImageVersions, string(classification))
			message = fmt.Sprintf("At least one MachineImage version of the Shoot is not classified as supported (found: MachineImage %s with version %s classified as %s; there might be more, this list is not exhaustive).", worker.Machine.Image.Name, *worker.Machine.Image.Version, classification)
		}
	}
	return status, reason, message, nil
}

// CheckIfWorkerPoolKubeletVersionIsSupported checks if the kubelet versions in the worker pools are classified as supported in the CloudProfile.
func (c *Constraint) CheckIfWorkerPoolKubeletVersionIsSupported(ctx context.Context, client client.Client) (gardencorev1beta1.ConditionStatus, string, string, error) {
	cloudProfile, err := gardenerutils.GetCloudProfile(ctx, client, c.shoot.GetInfo())
	if err != nil {
		return "", "", "", fmt.Errorf("could not get CloudProfile of shoot to check for supported kubelet versions: %w", err)
	}

	kubernetesVersions := make(map[string]*gardencorev1beta1.ExpirableVersion, len(cloudProfile.Spec.Kubernetes.Versions))
	for _, expirableVersion := range cloudProfile.Spec.Kubernetes.Versions {
		kubernetesVersions[expirableVersion.Version] = &expirableVersion
	}

	workers := c.shoot.GetInfo().Spec.Provider.Workers
	mostUrgentClassificationScore := 0
	status := gardencorev1beta1.ConditionTrue
	reason := reasonForLifecycleClassification(stringKubeletVersion, string(gardencorev1beta1.ClassificationSupported))
	message := "All of the Shoot's worker pool kubelet versions are classified as supported."
	for _, worker := range workers {
		version := c.shoot.GetInfo().Spec.Kubernetes.Version
		if worker.Kubernetes != nil && worker.Kubernetes.Version != nil {
			version = *worker.Kubernetes.Version
		}
		expirableVersion, found := kubernetesVersions[version]
		if !found {
			return gardencorev1beta1.ConditionUnknown,
				reasonForLifecycleClassification(stringKubeletVersion, string(gardencorev1beta1.ConditionUnknown)),
				fmt.Sprintf("At least one kubelet version of the Shoot's worker pool is not found in the CloudProfile (version %s not found; there might be more, this list is not exhaustive).", version),
				fmt.Errorf("at least one kubelet version of the Shoot's worker pool is not found in the CloudProfile (version %s not found; there might be more, this list is not exhaustive)", version)
		}
		classification := v1beta1helper.CurrentLifecycleClassification(*expirableVersion)
		switch classification {
		case gardencorev1beta1.ClassificationSupported, gardencorev1beta1.ClassificationDeprecated, gardencorev1beta1.ClassificationExpired, gardencorev1beta1.ClassificationPreview, gardencorev1beta1.ClassificationUnavailable:
		default:
			return gardencorev1beta1.ConditionUnknown,
				reasonForLifecycleClassification(stringKubeletVersion, string(gardencorev1beta1.ConditionUnknown)),
				fmt.Sprintf("At least one workerpool kublet version of the Shoot has an unknown classification (kublet version %s is classified as %s; there might be more, this list is not exhaustive).", version, classification),
				fmt.Errorf("at least one workerpool kublet version of the Shoot has an unknown classification (kublet version %s is classified as %s; there might be more, this list is not exhaustive)", version, classification)
		}

		if classificationToUrgencyScore(classification) > mostUrgentClassificationScore {
			mostUrgentClassificationScore = classificationToUrgencyScore(classification)
			status = gardencorev1beta1.ConditionFalse
			reason = reasonForLifecycleClassification(stringKubeletVersion, string(classification))
			message = fmt.Sprintf("At least one kubelet version of the Shoot's worker pool is not classified as supported (found: version %s classified as %s; there might be more, this list is not exhaustive).", version, classification)
		}
	}
	return status, reason, message, nil
}

// checkPreservation checks whether the shoot has preserved failed machines and returns the corresponding condition.
func (c *Constraint) checkPreservation(ctx context.Context) (gardencorev1beta1.ConditionStatus, string, string, error) {
	if c.shoot.IsWorkerless || (c.shoot.IsSelfHosted() && !c.shoot.HasManagedInfrastructure()) {
		return gardencorev1beta1.ConditionTrue, "NoPreservationApplicable", "No machine preservation applies to this shoot.", nil
	}
	machineDeploymentList := &machinev1alpha1.MachineDeploymentList{}
	if err := c.seedClient.List(ctx, machineDeploymentList, client.InNamespace(c.shoot.ControlPlaneNamespace)); err != nil {
		return "", "", "", err
	}
	var totalPreserved int32
	for _, mcd := range machineDeploymentList.Items {
		totalPreserved += mcd.Status.PreservedFailedReplicas
	}
	if totalPreserved > 0 {
		return gardencorev1beta1.ConditionFalse, "FailedMachinesPreserved",
			fmt.Sprintf("Cluster has %d preserved failed machine(s).", totalPreserved), nil
	}
	return gardencorev1beta1.ConditionTrue, "NoFailedMachinesPreserved", "No failed machines are being preserved.", nil
}

// CheckForProblematicWebhooks checks the Shoot for problematic webhooks which could prevent shoot worker nodes from
// joining the cluster.
func (c *Constraint) CheckForProblematicWebhooks(ctx context.Context) (gardencorev1beta1.ConditionStatus, string, string, []gardencorev1beta1.ErrorCode, error) {
	validatingWebhookConfigs, err := getValidatingWebhookConfigurations(ctx, c.shootClient)
	if err != nil {
		return "", "", "", nil, fmt.Errorf("could not get ValidatingWebhookConfigurations of Shoot cluster to check for problematic webhooks: %w", err)
	}

	for _, webhookConfig := range validatingWebhookConfigs {
		for _, w := range webhookConfig.Webhooks {
			if IsProblematicWebhook(w.FailurePolicy, w.ObjectSelector, w.NamespaceSelector, w.Rules, w.TimeoutSeconds, w.MatchConditions) {
				msg := buildProblematicWebhookMessage("ValidatingWebhookConfiguration", webhookConfig.Name, w.Name, w.FailurePolicy, w.TimeoutSeconds)
				return gardencorev1beta1.ConditionFalse,
					"ProblematicWebhooks",
					msg,
					[]gardencorev1beta1.ErrorCode{gardencorev1beta1.ErrorProblematicWebhook},
					nil
			}
		}

		if wasRemediatedByGardener(webhookConfig.Annotations) {
			return gardencorev1beta1.ConditionFalse,
				"RemediatedWebhooks",
				fmt.Sprintf("ValidatingWebhookConfiguration %q is problematic and was remediated by Gardener (please check its annotations for details).", webhookConfig.Name),
				[]gardencorev1beta1.ErrorCode{gardencorev1beta1.ErrorProblematicWebhook},
				nil
		}
	}

	mutatingWebhookConfigs, err := getMutatingWebhookConfigurations(ctx, c.shootClient)
	if err != nil {
		return "", "", "", nil, fmt.Errorf("could not get MutatingWebhookConfigurations of Shoot cluster to check for problematic webhooks: %w", err)
	}

	for _, webhookConfig := range mutatingWebhookConfigs {
		for _, w := range webhookConfig.Webhooks {
			if IsProblematicWebhook(w.FailurePolicy, w.ObjectSelector, w.NamespaceSelector, w.Rules, w.TimeoutSeconds, w.MatchConditions) {
				msg := buildProblematicWebhookMessage("MutatingWebhookConfiguration", webhookConfig.Name, w.Name, w.FailurePolicy, w.TimeoutSeconds)
				return gardencorev1beta1.ConditionFalse,
					"ProblematicWebhooks",
					msg,
					[]gardencorev1beta1.ErrorCode{gardencorev1beta1.ErrorProblematicWebhook},
					nil
			}
		}

		if wasRemediatedByGardener(webhookConfig.Annotations) {
			return gardencorev1beta1.ConditionFalse,
				"RemediatedWebhooks",
				fmt.Sprintf("MutatingWebhookConfiguration %q is problematic and was remediated by Gardener (please check its annotations for details).", webhookConfig.Name),
				[]gardencorev1beta1.ErrorCode{gardencorev1beta1.ErrorProblematicWebhook},
				nil
		}
	}

	return gardencorev1beta1.ConditionTrue,
		"NoProblematicWebhooks",
		"All webhooks are properly configured.",
		nil,
		nil
}

func buildProblematicWebhookMessage(
	kind string,
	configName string,
	webhookName string,
	failurePolicy *admissionregistrationv1.FailurePolicyType,
	timeoutSeconds *int32,
) string {
	failurePolicyString := "nil"
	if failurePolicy != nil {
		failurePolicyString = string(*failurePolicy)
	}
	timeoutString := "and unset timeoutSeconds"
	if timeoutSeconds != nil {
		timeoutString = fmt.Sprintf("and %ds timeout", *timeoutSeconds)
	}
	return fmt.Sprintf("%s %q is problematic: webhook %q with failurePolicy %q %s might prevent worker nodes from properly joining the shoot cluster",
		kind, configName, webhookName, failurePolicyString, timeoutString)
}

// IsProblematicWebhook checks if a single webhook of the Shoot Cluster is problematic. Problematic webhooks are
// webhooks with rules for CREATE/UPDATE/* pods or nodes and failurePolicy=Fail/nil. If the Shoot contains such a
// webhook, we can never wake up this shoot cluster again as new nodes cannot get created/ready, or our system
// component pods cannot get created/ready (because the webhook's backing pod is not yet running).
func IsProblematicWebhook(
	failurePolicy *admissionregistrationv1.FailurePolicyType,
	objSelector *metav1.LabelSelector,
	nsSelector *metav1.LabelSelector,
	rules []admissionregistrationv1.RuleWithOperations,
	timeoutSeconds *int32,
	matchConditions []admissionregistrationv1.MatchCondition,
) bool {
	// this is a special case, webhook affecting lease in kube-system namespace can block hibernation
	// even if FailurePolicy is set to `Ignore` and timeoutSeconds is 10 seconds.
	if timeoutSeconds == nil || *timeoutSeconds > WebhookMaximumTimeoutSecondsNotProblematicForLeases {
		for _, rule := range rules {
			for _, matcher := range matchers.WebhookConstraintMatchersForLeases {
				if matcher.Match(rule, objSelector, nsSelector) {
					return true
				}
			}
		}
	}

	if failurePolicy != nil && *failurePolicy != admissionregistrationv1.Fail {
		// in admissionregistration.k8s.io/v1 FailurePolicy is defaulted to `Fail`
		// see https://github.com/kubernetes/api/blob/release-1.16/admissionregistration/v1/types.go#L195
		// and https://github.com/kubernetes/api/blob/release-1.16/admissionregistration/v1/types.go#L324
		// therefore, webhook with FailurePolicy==nil is also considered problematic
		if timeoutSeconds != nil && *timeoutSeconds <= WebhookMaximumTimeoutSecondsNotProblematic {
			// most control-plane API calls are made with a client-side timeout of 30s, so if a webhook has
			// timeoutSeconds==30 the overall request might still fail although failurePolicy==Ignore, as there
			// is overhead in communication with the API server and possible other webhooks.
			// in admissionregistration/v1 timeoutSeconds is defaulted to 10 while in v1beta1 it's defaulted to 30.
			// be restrictive here and mark all webhooks without a timeout set or timeouts > 15s as problematic to
			// avoid ops effort. It's clearly documented that users should specify low timeouts, see
			// https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/#timeouts
			return false
		}
	}

	present := make(map[string]string, len(matchConditions))
	for _, mc := range matchConditions {
		present[mc.Name] = mc.Expression
	}

	for _, rule := range rules {
		for _, matcher := range matchers.WebhookConstraintMatchers {
			// A name-scoped matcher (e.g. kube-root-ca.crt) is remediated via a CEL matchCondition
			// that excludes exactly that object. If the webhook already carries that exclusion, this
			// matcher no longer contributes to "problematic". Non-name-scoped matchers (e.g. kube-system
			// configmaps) are never discounted, so a webhook dangerous for other reasons stays flagged.
			if matcher.Match(rule, objSelector, nsSelector) && !isNameScopedMatcherFullyExcluded(matcher, present) {
				return true
			}
		}
	}

	return false
}

// isNameScopedMatcherFullyExcluded reports whether matcher is name-scoped and the webhook already
// carries, for every one of its object names, the exact CEL matchCondition the remediator would have
// written. It verifies both the condition name and its expression (via newExcludeObjectNameMatchCondition)
// so a hand-written condition that merely reuses the gardener-exclude-* name but not the real exclusion
// expression is not trusted - the check fails toward "still problematic".
func isNameScopedMatcherFullyExcluded(matcher matchers.WebhookConstraintMatcher, present map[string]string) bool {
	if len(matcher.ObjectNames) == 0 {
		return false
	}
	for _, name := range matcher.ObjectNames {
		expected := newExcludeObjectNameMatchCondition(matcher.GVR, name)
		if present[expected.Name] != expected.Expression {
			return false
		}
	}
	return true
}

func wasRemediatedByGardener(annotations map[string]string) bool {
	return annotations[v1beta1constants.GardenerWarning] != ""
}

func (c *Constraint) checkIfAutomaticCredentialsRotationPossible() (gardencorev1beta1.ConditionStatus, string, string) {
	shoot := c.shoot.GetInfo()

	if !v1beta1helper.IsETCDEncryptionKeyAutoRotationEnabled(shoot) {
		return gardencorev1beta1.ConditionTrue,
			"AutomaticCredentialsRotationNotRequired",
			"Automatic ETCD encryption key rotation is not enabled."
	}

	rotationPeriod := *shoot.Spec.Maintenance.AutoRotation.Credentials.ETCDEncryptionKey.RotationPeriod
	if !v1beta1helper.ETCDEncryptionKeyRotationPassedRotationPeriod(shoot, c.clock.Now(), rotationPeriod) {
		return gardencorev1beta1.ConditionTrue,
			"AutomaticCredentialsRotationNotRequired",
			"The ETCD encryption key rotation period has not yet passed."
	}

	switch ShootHibernationStateDuringNextMaintenanceWindow(shoot, c.clock.Now()) {
	case MaintenanceWindowHibernatedNoWakeUp:
		return gardencorev1beta1.ConditionFalse,
			"WakeUpRequiredForRotation",
			"The ETCD encryption key rotation is overdue, but the Shoot is hibernated and no wake-up is scheduled " +
				"before the next maintenance window. The rotation waits until the Shoot is awake. " +
				"Changing the maintenance window does not help. " +
				"Wake the Shoot up, or add a hibernation schedule that wakes it before a maintenance window " +
				"and does not hibernate it again within that window."
	case MaintenanceWindowHibernatedBySchedule:
		return gardencorev1beta1.ConditionFalse,
			"MaintenanceWindowDuringHibernation",
			"The ETCD encryption key rotation is overdue, " +
				"but the next maintenance window falls within a hibernation interval. " +
				"The ETCD encryption key auto-rotation cannot be triggered automatically. " +
				"Please adjust the maintenance window or the hibernation schedule so that maintenance can run " +
				"while the cluster is awake."
	}
	return gardencorev1beta1.ConditionTrue,
		"AutomaticCredentialsRotationPossible",
		"The ETCD encryption key rotation is overdue but the next maintenance window is not within a hibernation interval."
}

func filterOptionalConstraints(required, optional []gardencorev1beta1.Condition) []gardencorev1beta1.Condition {
	var out []gardencorev1beta1.Condition
	out = append(out, required...)

	for _, constraint := range optional {
		if constraint.Status != gardencorev1beta1.ConditionTrue {
			out = append(out, constraint)
		}
	}

	return out
}

// ShootConstraints contains all constraints of the shoot status subresource.
type ShootConstraints struct {
	hibernationPossible                    gardencorev1beta1.Condition
	maintenancePreconditionsSatisfied      gardencorev1beta1.Condition
	caCertificateValiditiesAcceptable      gardencorev1beta1.Condition
	crdsWithProblematicConversionWebhooks  gardencorev1beta1.Condition
	manualInPlaceWorkersUpdated            gardencorev1beta1.Condition
	automaticCredentialsRotationPossible   gardencorev1beta1.Condition
	managedResourcesHonored                gardencorev1beta1.Condition
	preservedFailedMachinesAbsent          gardencorev1beta1.Condition
	controlPlaneKubernetesVersionSupported gardencorev1beta1.Condition
	machineImagesVersionSupported          gardencorev1beta1.Condition
	workerPoolKubeletVersionSupported      gardencorev1beta1.Condition
}

// ConvertToSlice returns the shoot constraints as a slice.
func (g ShootConstraints) ConvertToSlice() []gardencorev1beta1.Condition {
	return []gardencorev1beta1.Condition{
		g.hibernationPossible,
		g.maintenancePreconditionsSatisfied,
		g.caCertificateValiditiesAcceptable,
		g.crdsWithProblematicConversionWebhooks,
		g.manualInPlaceWorkersUpdated,
		g.automaticCredentialsRotationPossible,
		g.managedResourcesHonored,
		g.preservedFailedMachinesAbsent,
		g.controlPlaneKubernetesVersionSupported,
		g.machineImagesVersionSupported,
		g.workerPoolKubeletVersionSupported,
	}
}

// ConstraintTypes returns all shoot constraint types.
func (g ShootConstraints) ConstraintTypes() []gardencorev1beta1.ConditionType {
	return []gardencorev1beta1.ConditionType{
		g.hibernationPossible.Type,
		g.maintenancePreconditionsSatisfied.Type,
		g.caCertificateValiditiesAcceptable.Type,
		g.crdsWithProblematicConversionWebhooks.Type,
		g.manualInPlaceWorkersUpdated.Type,
		g.automaticCredentialsRotationPossible.Type,
		g.managedResourcesHonored.Type,
		g.preservedFailedMachinesAbsent.Type,
		g.controlPlaneKubernetesVersionSupported.Type,
		g.machineImagesVersionSupported.Type,
		g.workerPoolKubeletVersionSupported.Type,
	}
}

// NewShootConstraints returns a new instance of ShootConstraints.
// All constraints are retrieved from the given 'shoot' or newly initialized.
func NewShootConstraints(clock clock.Clock, shoot *gardencorev1beta1.Shoot) ShootConstraints {
	return ShootConstraints{
		hibernationPossible:                    v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootHibernationPossible),
		maintenancePreconditionsSatisfied:      v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootMaintenancePreconditionsSatisfied),
		caCertificateValiditiesAcceptable:      v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootCACertificateValiditiesAcceptable),
		crdsWithProblematicConversionWebhooks:  v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootCRDsWithProblematicConversionWebhooks),
		manualInPlaceWorkersUpdated:            v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootManualInPlaceWorkersUpdated),
		automaticCredentialsRotationPossible:   v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootAutomaticCredentialsRotationPossible),
		managedResourcesHonored:                v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootManagedResourcesHonored),
		preservedFailedMachinesAbsent:          v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootPreservedFailedMachinesAbsent),
		controlPlaneKubernetesVersionSupported: v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootControlPlaneKubernetesVersionSupported),
		machineImagesVersionSupported:          v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootMachineImagesVersionSupported),
		workerPoolKubeletVersionSupported:      v1beta1helper.GetOrInitConditionWithClock(clock, shoot.Status.Constraints, gardencorev1beta1.ShootWorkerPoolKubeletVersionSupported),
	}
}
