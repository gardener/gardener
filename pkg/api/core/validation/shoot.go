// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"fmt"
	"math/big"
	"net"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	imageref "github.com/distribution/reference"
	"github.com/go-test/deep"
	"github.com/robfig/cron"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/resource"
	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metav1validation "k8s.io/apimachinery/pkg/apis/meta/v1/validation"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/utils/ptr"

	"github.com/gardener/gardener/pkg/api/core/helper"
	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	"github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	"github.com/gardener/gardener/pkg/apis/utils/timewindow"
	"github.com/gardener/gardener/pkg/features"
	"github.com/gardener/gardener/pkg/utils"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
	admissionpluginsvalidation "github.com/gardener/gardener/pkg/utils/validation/admissionplugins"
	apigroupsvalidation "github.com/gardener/gardener/pkg/utils/validation/apigroups"
	cidrvalidation "github.com/gardener/gardener/pkg/utils/validation/cidr"
	featuresvalidation "github.com/gardener/gardener/pkg/utils/validation/features"
	kubernetescorevalidation "github.com/gardener/gardener/pkg/utils/validation/kubernetes/core"
	versionutils "github.com/gardener/gardener/pkg/utils/version"
)

var (
	availableProxyModes = sets.New(
		string(core.ProxyModeIPTables),
		string(core.ProxyModeNFTables),
		string(core.ProxyModeIPVS),
	)
	availableKubernetesDashboardAuthenticationModes = sets.New(
		core.KubernetesDashboardAuthModeToken,
	)
	availableShootExternalTrafficPolicies = sets.New(
		string(corev1.ServiceExternalTrafficPolicyCluster),
		string(corev1.ServiceExternalTrafficPolicyLocal),
	)
	availableImagePullCredentialsVerificationPolicies = sets.New(
		core.NeverVerify,
		core.NeverVerifyPreloadedImages,
		core.NeverVerifyAllowlistedImages,
		core.AlwaysVerify,
	)
	availableShootOperations = sets.New(
		v1beta1constants.SeedOperationRenewGardenAccessSecrets,
		v1beta1constants.SeedOperationRenewWorkloadIdentityTokens,
		v1beta1constants.ShootOperationMaintain,
		v1beta1constants.ShootOperationRetry,
		v1beta1constants.ShootOperationForceInPlaceUpdate,
	).Union(availableShootMaintenanceOperations)
	availableShootMaintenanceOperations = sets.New(
		v1beta1constants.GardenerOperationReconcile,
		v1beta1constants.OperationRotateCAStart,
		v1beta1constants.OperationRotateCAStartWithoutWorkersRollout,
		v1beta1constants.OperationRotateCAComplete,
		v1beta1constants.OperationRotateObservabilityCredentials,
		v1beta1constants.ShootOperationRotateSSHKeypair,
		v1beta1constants.OperationRotateSSHKeypairStart,
		v1beta1constants.OperationRotateSSHKeypairComplete,
		v1beta1constants.OperationRotateRolloutWorkers,
		v1beta1constants.OperationRolloutWorkers,
	).Union(forbiddenShootOperationsWhenHibernated)
	forbiddenShootOperationsWhenHibernated = sets.New(
		v1beta1constants.OperationRotateCredentialsStart,
		v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout,
		v1beta1constants.OperationRotateCredentialsComplete,
		v1beta1constants.OperationRotateETCDEncryptionKey,
		v1beta1constants.OperationRotateETCDEncryptionKeyStart,
		v1beta1constants.OperationRotateETCDEncryptionKeyComplete,
		v1beta1constants.OperationRotateServiceAccountKeyStart,
		v1beta1constants.OperationRotateServiceAccountKeyStartWithoutWorkersRollout,
		v1beta1constants.OperationRotateServiceAccountKeyComplete,
	)
	// TODO(AleksandarSavchev): Remove this variable and the associated validation after support for Kubernetes v1.33 is dropped.
	forbiddenETCDEncryptionKeyShootOperationsWithK8s134 = sets.New(
		v1beta1constants.OperationRotateETCDEncryptionKeyStart,
		v1beta1constants.OperationRotateETCDEncryptionKeyComplete,
	)
	forbiddenShootOperationsWhenEncryptionChangeIsRollingOut = sets.New(
		v1beta1constants.OperationRotateCredentialsStart,
		v1beta1constants.OperationRotateETCDEncryptionKey,
		v1beta1constants.OperationRotateETCDEncryptionKeyStart,
	)
	availableShootOperationsToRunInParallel = availableShootMaintenanceOperations.Union(sets.New(
		v1beta1constants.SeedOperationRenewGardenAccessSecrets,
		v1beta1constants.SeedOperationRenewWorkloadIdentityTokens,
	))
	incompatibleShootOperations = map[string][]string{
		v1beta1constants.OperationRotateCredentialsStart: {
			v1beta1constants.OperationRotateCAStartWithoutWorkersRollout,
			v1beta1constants.OperationRotateServiceAccountKeyStartWithoutWorkersRollout,
			v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout,
		},
		v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout: {
			v1beta1constants.OperationRotateCAStart,
			v1beta1constants.OperationRotateServiceAccountKeyStart,
		},
		v1beta1constants.OperationRotateCAStart: {
			v1beta1constants.OperationRotateCAStartWithoutWorkersRollout,
		},
		v1beta1constants.OperationRotateServiceAccountKeyStart: {
			v1beta1constants.OperationRotateServiceAccountKeyStartWithoutWorkersRollout,
		},
		v1beta1constants.OperationRotateETCDEncryptionKey: {
			v1beta1constants.OperationRotateETCDEncryptionKeyStart,
		},
		// TODO(david-hass): Remove this check after Gardener v1.159 has been released.
		v1beta1constants.OperationRotateCredentialsComplete: {
			v1beta1constants.OperationRotateSSHKeypairStart,
		},
		v1beta1constants.OperationRotateSSHKeypairStart: {
			v1beta1constants.ShootOperationRotateSSHKeypair,
		},
		v1beta1constants.OperationRotateSSHKeypairComplete: {
			v1beta1constants.ShootOperationRotateSSHKeypair,
		},
	}
	availableShootPurposes = sets.New(
		string(core.ShootPurposeEvaluation),
		string(core.ShootPurposeTesting),
		string(core.ShootPurposeDevelopment),
		string(core.ShootPurposeProduction),
	)
	availableWorkerCRINames = sets.New(
		string(core.CRINameContainerD),
	)
	availableClusterAutoscalerExpanderModes = sets.New(
		string(core.ClusterAutoscalerExpanderLeastWaste),
		string(core.ClusterAutoscalerExpanderMostPods),
		string(core.ClusterAutoscalerExpanderPriority),
		string(core.ClusterAutoscalerExpanderRandom),
		string(core.ClusterAutoscalerExpanderLeastNodes),
	)
	availableCoreDNSAutoscalingModes = sets.New(
		string(core.CoreDNSAutoscalingModeClusterProportional),
		string(core.CoreDNSAutoscalingModeHorizontal),
	)
	availableSchedulingProfiles = sets.New(
		string(core.SchedulingProfileBalanced),
		string(core.SchedulingProfileBinPacking),
	)
	errorCodesAllowingForceDeletion = sets.New(
		core.ErrorInfraUnauthenticated,
		core.ErrorInfraUnauthorized,
		core.ErrorInfraDependencies,
		core.ErrorCleanupClusterResources,
		core.ErrorConfigurationProblem,
	)
	// ForbiddenShootFinalizersOnCreation is a list of finalizers which are forbidden to be specified on Shoot creation.
	ForbiddenShootFinalizersOnCreation = sets.New(
		gardencorev1beta1.GardenerName,
		v1beta1constants.ReferenceProtectionFinalizerName,
	)
	availableUpdateStrategies = sets.New(core.AutoRollingUpdate, core.AutoInPlaceUpdate, core.ManualInPlaceUpdate)

	availableEncryptionAtRestProviders = sets.New(
		core.EncryptionProviderTypeAESCBC,
		core.EncryptionProviderTypeAESGCM,
		core.EncryptionProviderTypeSecretbox,
	)

	workerlessErrorMsg = "this field should not be set for workerless Shoot clusters"
)

type shootValidationOptions struct {
	// KubeAPIServerValidationOptions are validation options for the KubeAPIServer fields.
	KubeAPIServerValidationOptions KubeAPIServerValidationOptions
	// ProviderValidationOptions are validation options for the Provider fields.
	ProviderValidationOptions ProviderValidationOptions
	// HibernationValidationOptions are validation options for the Hibernation fields.
	HibernationValidationOptions HibernationValidationOptions
}

// KubeAPIServerValidationOptions are validation options for the KubeAPIServer fields.
type KubeAPIServerValidationOptions struct {
	// AllowInvalidAcceptedIssuers specifies whether invalid accepted issuers are allowed.
	AllowInvalidAcceptedIssuers bool
	// ETCDEncryptionConfigValidationOptions are validation options for the encryption configuration fields.
	ETCDEncryptionConfigValidationOptions ETCDEncryptionConfigValidationOptions
}

// ETCDEncryptionConfigValidationOptions are validation options for the encryption configuration fields.
type ETCDEncryptionConfigValidationOptions struct {
	// AutoRotationEnabled is true when ETCD encryption key auto rotation is enabled.
	AutoRotationEnabled bool
	// SkipAESGCMAutoRotationValidation is true when the AES-GCM auto rotation validation should be skipped.
	SkipAESGCMAutoRotationValidation bool
}

// ProviderValidationOptions are validation options for the Provider fields.
type ProviderValidationOptions struct {
	// AllowInvalidWorkerPoolsCount specifies whether a worker pools count exceeding MaxWorkerPoolsCount is allowed.
	//
	// TODO(ialidzhikov): Remove this field once support for Kubernetes < 1.38 is dropped.
	AllowInvalidWorkerPoolsCount bool
}

// ShouldAllowInvalidWorkerPoolsCount returns true if a worker pools count exceeding MaxWorkerPoolsCount is allowed for an
// update of the given old to the given new provider and Kubernetes version (ratcheting validation). This is the case when the
// worker pools count is not changed and the Kubernetes version is < 1.38.
//
// TODO(ialidzhikov): Remove this function once support for Kubernetes < 1.38 is dropped.
func ShouldAllowInvalidWorkerPoolsCount(newProvider, oldProvider core.Provider, newKubernetesVersion string) bool {
	return len(newProvider.Workers) == len(oldProvider.Workers) && versionutils.ConstraintK8sLess138.CheckVersion(newKubernetesVersion)
}

// HibernationValidationOptions are validation options for the Hibernation fields.
type HibernationValidationOptions struct {
	// AllowNeverFiringSchedules specifies whether hibernation schedules with a cron spec that never fires are allowed.
	AllowNeverFiringSchedules bool
}

// ShouldAllowNeverFiringSchedules returns true if hibernation schedules with a cron spec that never fires are allowed
// for an update of the given old to the given new hibernation (ratcheting validation). This is the case when the
// schedules are not changed.
func ShouldAllowNeverFiringSchedules(newHibernation, oldHibernation *core.Hibernation) bool {
	return newHibernation != nil && oldHibernation != nil && apiequality.Semantic.DeepEqual(newHibernation.Schedules, oldHibernation.Schedules)
}

// ValidateShoot validates a Shoot object.
func ValidateShoot(shoot *core.Shoot) field.ErrorList {
	opts := shootValidationOptions{
		KubeAPIServerValidationOptions: KubeAPIServerValidationOptions{
			AllowInvalidAcceptedIssuers: false,
			ETCDEncryptionConfigValidationOptions: ETCDEncryptionConfigValidationOptions{
				AutoRotationEnabled: helper.IsETCDEncryptionKeyAutoRotationEnabled(shoot.Spec.Maintenance),
			},
		},
		ProviderValidationOptions: ProviderValidationOptions{
			AllowInvalidWorkerPoolsCount: false,
		},
		HibernationValidationOptions: HibernationValidationOptions{
			AllowNeverFiringSchedules: false,
		},
	}

	return ValidateShootWithOpts(shoot, opts)
}

// ValidateShootWithOpts validates a Shoot object with the given options.
func ValidateShootWithOpts(shoot *core.Shoot, opts shootValidationOptions) field.ErrorList {
	allErrs := field.ErrorList{}

	allErrs = append(allErrs, apivalidation.ValidateObjectMeta(&shoot.ObjectMeta, true, apivalidation.NameIsDNSLabel, field.NewPath("metadata"))...)
	allErrs = append(allErrs, validateNameConsecutiveHyphens(shoot.Name, field.NewPath("metadata", "name"))...)
	allErrs = append(allErrs, validateShootOperations(v1beta1helper.GetShootGardenerOperations(shoot.Annotations), v1beta1helper.GetShootMaintenanceOperations(shoot.Annotations), shoot, field.NewPath("metadata", "annotations"))...)
	allErrs = append(allErrs, ValidateShootSpec(shoot, opts, field.NewPath("spec"), false)...)
	allErrs = append(allErrs, ValidateShootHAConfig(shoot)...)

	return allErrs
}

// ValidateShootUpdate validates a Shoot object before an update.
func ValidateShootUpdate(newShoot, oldShoot *core.Shoot) field.ErrorList {
	allErrs := field.ErrorList{}
	opts := shootValidationOptions{
		KubeAPIServerValidationOptions: KubeAPIServerValidationOptions{
			AllowInvalidAcceptedIssuers: oldShoot.Spec.Kubernetes.KubeAPIServer != nil && newShoot.Spec.Kubernetes.KubeAPIServer != nil &&
				oldShoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig != nil && newShoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig != nil &&
				apiequality.Semantic.DeepEqual(oldShoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig.AcceptedIssuers, newShoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig.AcceptedIssuers),
			ETCDEncryptionConfigValidationOptions: ETCDEncryptionConfigValidationOptions{
				AutoRotationEnabled: helper.IsETCDEncryptionKeyAutoRotationEnabled(newShoot.Spec.Maintenance),
			},
		},
		ProviderValidationOptions: ProviderValidationOptions{
			AllowInvalidWorkerPoolsCount: ShouldAllowInvalidWorkerPoolsCount(newShoot.Spec.Provider, oldShoot.Spec.Provider, newShoot.Spec.Kubernetes.Version),
		},
		HibernationValidationOptions: HibernationValidationOptions{
			AllowNeverFiringSchedules: ShouldAllowNeverFiringSchedules(newShoot.Spec.Hibernation, oldShoot.Spec.Hibernation),
		},
	}

	allErrs = append(allErrs, apivalidation.ValidateObjectMetaUpdate(&newShoot.ObjectMeta, &oldShoot.ObjectMeta, field.NewPath("metadata"))...)
	allErrs = append(allErrs, ValidateShootObjectMetaUpdate(newShoot.ObjectMeta, oldShoot.ObjectMeta, field.NewPath("metadata"))...)
	allErrs = append(allErrs, ValidateShootSpecUpdate(&newShoot.Spec, &oldShoot.Spec, newShoot.ObjectMeta, field.NewPath("spec"))...)

	var (
		etcdEncryptionKeyRotation *core.ETCDEncryptionKeyRotation
		oldEncryptionConfig       *core.EncryptionConfig
		newEncryptionConfig       *core.EncryptionConfig
		encryptedResources        = sets.New[schema.GroupResource]()
		encryptionProviderType    = helper.GetEncryptionProviderTypeInStatus(newShoot.Status)
		hibernationEnabled        = false
	)

	if credentials := newShoot.Status.Credentials; credentials != nil && credentials.Rotation != nil {
		etcdEncryptionKeyRotation = credentials.Rotation.ETCDEncryptionKey
	}
	if oldShoot.Spec.Kubernetes.KubeAPIServer != nil {
		oldEncryptionConfig = oldShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig
	}
	if newShoot.Spec.Kubernetes.KubeAPIServer != nil {
		newEncryptionConfig = newShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig
	}
	if newShoot.Spec.Hibernation != nil {
		hibernationEnabled = ptr.Deref(newShoot.Spec.Hibernation.Enabled, false)
	}
	if newShoot.Status.Credentials != nil && newShoot.Status.Credentials.EncryptionAtRest != nil {
		for _, er := range newShoot.Status.Credentials.EncryptionAtRest.Resources {
			encryptedResources.Insert(schema.ParseGroupResource(er))
		}
	}

	allErrs = append(allErrs, ValidateEncryptionConfigUpdate(newEncryptionConfig, oldEncryptionConfig, encryptedResources, encryptionProviderType, etcdEncryptionKeyRotation, hibernationEnabled, newShoot.Status.LastOperation, field.NewPath("spec", "kubernetes", "kubeAPIServer", "encryptionConfig"))...)
	allErrs = append(allErrs, ValidateShootWithOpts(newShoot, opts)...)
	allErrs = append(allErrs, ValidateShootHAConfigUpdate(newShoot, oldShoot)...)
	allErrs = append(allErrs, validateHibernationUpdate(newShoot, oldShoot)...)
	allErrs = append(allErrs, ValidateForceDeletion(newShoot, oldShoot)...)
	allErrs = append(allErrs, validateNodeLocalDNSUpdate(&newShoot.Spec, &oldShoot.Spec, field.NewPath("spec"))...)
	allErrs = append(allErrs, ValidateInPlaceUpdates(newShoot, oldShoot)...)

	return allErrs
}

// ValidateShootTemplate validates a ShootTemplate.
func ValidateShootTemplate(shootTemplate *core.ShootTemplate, kubeAPIServerOpts KubeAPIServerValidationOptions, providerOpts ProviderValidationOptions, hibernationOpts HibernationValidationOptions, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	shootValidationOptions := shootValidationOptions{
		KubeAPIServerValidationOptions: kubeAPIServerOpts,
		ProviderValidationOptions:      providerOpts,
		HibernationValidationOptions:   hibernationOpts,
	}

	allErrs = append(allErrs, metav1validation.ValidateLabels(shootTemplate.Labels, fldPath.Child("metadata", "labels"))...)
	allErrs = append(allErrs, apivalidation.ValidateAnnotations(shootTemplate.Annotations, fldPath.Child("metadata", "annotations"))...)
	allErrs = append(allErrs, ValidateShootSpec(&core.Shoot{ObjectMeta: shootTemplate.ObjectMeta, Spec: shootTemplate.Spec}, shootValidationOptions, fldPath.Child("spec"), true)...)

	return allErrs
}

// ValidateShootTemplateUpdate validates a ShootTemplate before an update.
func ValidateShootTemplateUpdate(newShootTemplate, oldShootTemplate *core.ShootTemplate, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	allErrs = append(allErrs, ValidateShootSpecUpdate(&newShootTemplate.Spec, &oldShootTemplate.Spec, newShootTemplate.ObjectMeta, fldPath.Child("spec"))...)

	if oldShootTemplate.Spec.Networking != nil && oldShootTemplate.Spec.Networking.Nodes != nil {
		allErrs = append(allErrs, apivalidation.ValidateImmutableField(newShootTemplate.Spec.Networking.Nodes, oldShootTemplate.Spec.Networking.Nodes, fldPath.Child("spec", "networking", "nodes"))...)
	}

	return allErrs
}

// ValidateShootObjectMetaUpdate validates the object metadata of a Shoot object.
func ValidateShootObjectMetaUpdate(_, _ metav1.ObjectMeta, _ *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	return allErrs
}

// ValidateShootSpec validates the specification of a Shoot object.
func ValidateShootSpec(shoot *core.Shoot, opts shootValidationOptions, fldPath *field.Path, inTemplate bool) field.ErrorList {
	var (
		allErrs    = field.ErrorList{}
		workerless = len(shoot.Spec.Provider.Workers) == 0
	)

	allErrs = append(allErrs, ValidateCloudProfileReference(shoot.Spec.CloudProfile, shoot.Spec.CloudProfileName, shoot.Spec.Kubernetes.Version, fldPath)...)
	allErrs = append(allErrs, validateProvider(shoot.Namespace, shoot.Spec.Provider, shoot.Spec.Kubernetes, shoot.Spec.Networking, workerless, shoot.Spec.CredentialsBindingName != nil || shoot.Spec.SecretBindingName != nil, opts.ProviderValidationOptions, fldPath.Child("provider"), inTemplate)...)
	allErrs = append(allErrs, validateAddons(shoot.Spec.Addons, shoot.Spec.Purpose, workerless, shoot.Spec.Kubernetes.Version, fldPath.Child("addons"))...)
	allErrs = append(allErrs, validateDNS(shoot.Spec.DNS, shoot.Spec.Kubernetes.Version, fldPath.Child("dns"))...)
	allErrs = append(allErrs, validateExtensions(shoot.Spec.Extensions, fldPath.Child("extensions"))...)
	allErrs = append(allErrs, ValidateResources(shoot.Spec.Resources, fldPath.Child("resources"), true)...)
	allErrs = append(allErrs, validateKubernetes(shoot.Spec.Kubernetes, shoot.Spec.Networking, shoot.Spec.Provider.Workers, opts, workerless, fldPath.Child("kubernetes"))...)
	allErrs = append(allErrs, validateNetworking(shoot.Spec.Networking, workerless, fldPath.Child("networking"))...)
	allErrs = append(allErrs, validateMaintenance(shoot.Spec.Maintenance, fldPath.Child("maintenance"), workerless)...)
	allErrs = append(allErrs, validateMonitoring(shoot.Spec.Monitoring, fldPath.Child("monitoring"))...)
	allErrs = append(allErrs, ValidateHibernation(shoot.Annotations, shoot.Spec.Hibernation, helper.IsShootSelfHosted(shoot.Spec.Provider.Workers), opts.HibernationValidationOptions, fldPath.Child("hibernation"))...)

	if len(shoot.Spec.Region) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("region"), "must specify a region"))
	}

	if workerless {
		if shoot.Spec.SecretBindingName != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("secretBindingName"), workerlessErrorMsg))
		}
		if shoot.Spec.CredentialsBindingName != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("credentialsBindingName"), workerlessErrorMsg))
		}
	} else if !helper.IsShootSelfHosted(shoot.Spec.Provider.Workers) {
		if len(ptr.Deref(shoot.Spec.SecretBindingName, "")) == 0 && len(ptr.Deref(shoot.Spec.CredentialsBindingName, "")) == 0 {
			allErrs = append(allErrs, field.Required(fldPath.Child("secretBindingName"), "must be set when credentialsBindingName is not"))
		} else if len(ptr.Deref(shoot.Spec.SecretBindingName, "")) != 0 && len(ptr.Deref(shoot.Spec.CredentialsBindingName, "")) != 0 {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("secretBindingName"), "is incompatible with credentialsBindingName"))
		}

		// TODO(dimityrmirchev) Remove once we drop support for Kubernetes <= 1.33
		// Forbid secretBindingName for Kubernetes versions >= 1.34
		if shoot.Spec.SecretBindingName != nil && len(*shoot.Spec.SecretBindingName) > 0 &&
			shoot.Spec.Kubernetes.Version != "" && versionutils.ConstraintK8sGreaterEqual134.CheckVersion(shoot.Spec.Kubernetes.Version) {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("secretBindingName"), "for Kubernetes versions >= 1.34, secretBindingName field is no longer supported, use spec.credentialsBindingName instead"))
		}
	}

	if shoot.Spec.SeedName != nil && len(*shoot.Spec.SeedName) == 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("seedName"), shoot.Spec.SeedName, "seed name must not be empty when providing the key"))
	}
	if shoot.Spec.SeedSelector != nil {
		allErrs = append(allErrs, metav1validation.ValidateLabelSelector(&shoot.Spec.SeedSelector.LabelSelector, metav1validation.LabelSelectorValidationOptions{}, fldPath.Child("seedSelector"))...)
	}
	if purpose := shoot.Spec.Purpose; purpose != nil {
		allowedShootPurposes := availableShootPurposes
		if shoot.Namespace == v1beta1constants.GardenNamespace || inTemplate {
			allowedShootPurposes = sets.New(append(sets.List(availableShootPurposes), string(core.ShootPurposeInfrastructure))...)
		}

		if !allowedShootPurposes.Has(string(*purpose)) {
			allErrs = append(allErrs, field.NotSupported(fldPath.Child("purpose"), *purpose, sets.List(allowedShootPurposes)))
		}
	}
	allErrs = append(allErrs, ValidateTolerations(shoot.Spec.Tolerations, fldPath.Child("tolerations"))...)
	allErrs = append(allErrs, ValidateSystemComponents(shoot.Spec.SystemComponents, fldPath.Child("systemComponents"), workerless)...)

	if shoot.Spec.ExposureClassName != nil {
		for _, err := range validation.IsDNS1123Subdomain(*shoot.Spec.ExposureClassName) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("exposureClassName"), *shoot.Spec.ExposureClassName, fmt.Sprintf("exposureClassName is not a valid DNS subdomain: %q", err)))
		}
	}

	if helper.IsShootSelfHosted(shoot.Spec.Provider.Workers) {
		if shoot.Spec.SeedName != nil {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("seedName"), *shoot.Spec.SeedName, "cannot set seedName for self-hosted shoots"))
		}

		// Self-hosted shoots must reside in the garden namespace so that the corresponding Seed object (if the cluster
		// is also registered as a seed) can be unambiguously identified by name alone.
		if shoot.Namespace != v1beta1constants.GardenNamespace {
			allErrs = append(allErrs, field.Invalid(field.NewPath("metadata", "namespace"), shoot.Namespace, fmt.Sprintf("self-hosted shoots must be in the %q namespace", v1beta1constants.GardenNamespace)))
		}

		allErrs = append(allErrs, validateSelfHostedShootControlPlane(shoot, fldPath)...)
	}

	if shoot.Spec.SchedulerName != nil {
		allErrs = append(allErrs, validateDNS1123Label(*shoot.Spec.SchedulerName, fldPath.Child("schedulerName"))...)
	}

	allErrs = append(allErrs, validateControlPlaneZones(shoot.Spec.ControlPlane, fldPath.Child("controlPlane"))...)

	return allErrs
}

// ValidateAutoPreservationParameters validates the workers' autoPreserveFailedMachineMax values from machineControllerManager
// settings to ensure that the percentage of those machines doesn't breach the clusterAutoscaler maxTotalUnreadyPercentage.
func ValidateAutoPreservationParameters(workers []core.Worker, maxTotalUnreadyPercentage *float64, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	for _, worker := range workers {
		if worker.MachineControllerManagerSettings == nil {
			continue
		}
		autoPreserveMax := ptr.Deref(worker.MachineControllerManagerSettings.AutoPreserveFailedMachineMax, 0)
		autoPreserveMaxPercentage := 100 * float64(autoPreserveMax) / float64(worker.Maximum)

		if autoPreserveMax > 0 && (autoPreserveMaxPercentage > *maxTotalUnreadyPercentage) {
			allErrs = append(allErrs, field.Invalid(fldPath, *maxTotalUnreadyPercentage,
				fmt.Sprintf("cannot be less than autoPreserveFailedMachineMax/Maximum for worker %s", worker.Name),
			))
		}
	}

	return allErrs
}

// ValidateShootSpecUpdate validates the specification of a Shoot object.
func ValidateShootSpecUpdate(newSpec, oldSpec *core.ShootSpec, newObjectMeta metav1.ObjectMeta, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if newObjectMeta.DeletionTimestamp != nil && !apiequality.Semantic.DeepEqual(newSpec, oldSpec) {
		diff := deep.Equal(newSpec, oldSpec)
		return field.ErrorList{field.Forbidden(fldPath, fmt.Sprintf("cannot update shoot spec if deletion timestamp is set. Requested changes: %s", strings.Join(diff, ",")))}
	}

	allErrs = append(allErrs, apivalidation.ValidateImmutableField(newSpec.Region, oldSpec.Region, fldPath.Child("region"))...)
	allErrs = append(allErrs, ValidateCloudProfileReference(newSpec.CloudProfile, newSpec.CloudProfileName, newSpec.Kubernetes.Version, fldPath)...)
	allErrs = append(allErrs, validateControlPlaneZonesUpdate(newSpec.ControlPlane, oldSpec.ControlPlane, fldPath.Child("controlPlane"))...)

	if oldSpec.CredentialsBindingName != nil && len(ptr.Deref(newSpec.CredentialsBindingName, "")) == 0 {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("credentialsBindingName"), "the field cannot be unset"))
	}

	// allow removing the value of SecretBindingName when
	// old secret binding existed, but new is set to nil
	// and new credentials binding also exists
	migrationFromSecBindingToCredBinding := oldSpec.SecretBindingName != nil && newSpec.SecretBindingName == nil && len(ptr.Deref(newSpec.CredentialsBindingName, "")) > 0
	if !migrationFromSecBindingToCredBinding {
		allErrs = append(allErrs, apivalidation.ValidateImmutableField(newSpec.SecretBindingName, oldSpec.SecretBindingName, fldPath.Child("secretBindingName"))...)
	}

	allErrs = append(allErrs, validateDNSUpdate(newSpec.DNS, oldSpec.DNS, newSpec.SeedName != nil, newObjectMeta.Annotations, helper.IsShootSelfHosted(newSpec.Provider.Workers), fldPath.Child("dns"))...)
	allErrs = append(allErrs, ValidateKubernetesVersionUpdate(newSpec.Kubernetes.Version, oldSpec.Kubernetes.Version, false, fldPath.Child("kubernetes", "version"))...)

	oldHasIPv6 := oldSpec.Networking != nil && (core.IsDualStack(oldSpec.Networking.IPFamilies) || core.IsIPv6SingleStack(oldSpec.Networking.IPFamilies))
	allErrs = append(allErrs, validateKubeControllerManagerUpdate(newSpec.Kubernetes.KubeControllerManager, oldSpec.Kubernetes.KubeControllerManager, oldHasIPv6, fldPath.Child("kubernetes", "kubeControllerManager"))...)

	if err := validateWorkerUpdate(len(newSpec.Provider.Workers) > 0, len(oldSpec.Provider.Workers) > 0, fldPath.Child("provider", "workers")); err != nil {
		allErrs = append(allErrs, err)
		return allErrs
	}

	allErrs = append(allErrs, ValidateProviderUpdate(&newSpec.Provider, &oldSpec.Provider, newObjectMeta.Annotations, fldPath.Child("provider"))...)

	for i, newWorker := range newSpec.Provider.Workers {
		oldWorker := newWorker
		oldWorkerIndex := slices.IndexFunc(oldSpec.Provider.Workers, func(worker core.Worker) bool {
			return worker.Name == newWorker.Name
		})
		if oldWorkerIndex != -1 {
			oldWorker = oldSpec.Provider.Workers[oldWorkerIndex]
		}
		idxPath := fldPath.Child("provider", "workers").Index(i)

		oldKubernetesVersion := oldSpec.Kubernetes.Version
		newKubernetesVersion := newSpec.Kubernetes.Version
		if oldWorker.Kubernetes != nil && oldWorker.Kubernetes.Version != nil {
			oldKubernetesVersion = *oldWorker.Kubernetes.Version
		}
		if newWorker.Kubernetes != nil && newWorker.Kubernetes.Version != nil {
			newKubernetesVersion = *newWorker.Kubernetes.Version
		}

		// worker Kubernetes versions must not be downgraded; minor version skips are allowed, except for AutoInPlaceUpdate and ManualInPlaceUpdate.
		allErrs = append(allErrs, ValidateKubernetesVersionUpdate(newKubernetesVersion, oldKubernetesVersion, !helper.IsUpdateStrategyInPlace(newWorker.UpdateStrategy), idxPath.Child("kubernetes", "version"))...)

		if helper.IsUpdateStrategyInPlace(newWorker.UpdateStrategy) && (newSpec.CredentialsBindingName != nil || newSpec.SecretBindingName != nil) {
			allErrs = append(allErrs, validateMachineImageVersionInPlaceUpdate(newWorker.Machine.Image, oldWorker.Machine.Image, idxPath.Child("machine", "image", "version"))...)
		}
	}

	allErrs = append(allErrs, validateNetworkingUpdate(newSpec.Networking, oldSpec.Networking, fldPath.Child("networking"))...)

	if !reflect.DeepEqual(oldSpec.SchedulerName, newSpec.SchedulerName) {
		// only allow to set an empty scheduler name to the default scheduler
		if oldSpec.SchedulerName != nil || ptr.Deref(newSpec.SchedulerName, "") != v1beta1constants.DefaultSchedulerName {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("schedulerName"), newSpec.SchedulerName, "field is immutable"))
		}
	}

	return allErrs
}

func validateWorkerUpdate(newHasWorkers, oldHasWorkers bool, fldPath *field.Path) *field.Error {
	if oldHasWorkers && !newHasWorkers {
		return field.Forbidden(fldPath, "cannot switch from a Shoot with workers to a workerless Shoot")
	}
	if !oldHasWorkers && newHasWorkers {
		return field.Forbidden(fldPath, "cannot switch from a workerless Shoot to a Shoot with workers")
	}

	return nil
}

// ValidateProviderUpdate validates the specification of a Provider object.
func ValidateProviderUpdate(newProvider, oldProvider *core.Provider, newShootAnnotations map[string]string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	allErrs = append(allErrs, apivalidation.ValidateImmutableField(newProvider.Type, oldProvider.Type, fldPath.Child("type"))...)

	for i, newWorker := range newProvider.Workers {
		var (
			idxPath              = fldPath.Child("workers").Index(i)
			newStrategyIsInPlace = helper.IsUpdateStrategyInPlace(newWorker.UpdateStrategy)
		)

		var oldWorker core.Worker

		oldWorkerIndex := slices.IndexFunc(oldProvider.Workers, func(worker core.Worker) bool {
			oldWorker = worker
			return worker.Name == newWorker.Name
		})

		if oldWorkerIndex == -1 {
			// Only validate the feature gate if the worker is new. We don't want to break existing workers.
			if !features.DefaultFeatureGate.Enabled(features.InPlaceNodeUpdates) && newStrategyIsInPlace {
				allErrs = append(allErrs, field.Invalid(idxPath.Child("updateStrategy"), *newWorker.UpdateStrategy, "can not configure `AutoInPlaceUpdate` or `ManualInPlaceUpdate` update strategies when the `InPlaceNodeUpdates` feature gate is disabled."))
			}

			continue
		}

		oldStrategyIsInPlace := helper.IsUpdateStrategyInPlace(oldWorker.UpdateStrategy)
		if oldStrategyIsInPlace && !newStrategyIsInPlace {
			allErrs = append(allErrs, field.Invalid(idxPath.Child("updateStrategy"), newWorker.UpdateStrategy, "update strategy cannot be changed from AutoInPlaceUpdate/ManualInPlaceUpdate to AutoRollingUpdate"))
		}

		if !oldStrategyIsInPlace && newStrategyIsInPlace {
			allErrs = append(allErrs, field.Invalid(idxPath.Child("updateStrategy"), newWorker.UpdateStrategy, "update strategy cannot be changed from AutoRollingUpdate to AutoInPlaceUpdate/ManualInPlaceUpdate"))
		}

		if ptr.Equal(oldWorker.UpdateStrategy, newWorker.UpdateStrategy) && helper.IsUpdateStrategyInPlace(newWorker.UpdateStrategy) {
			if oldWorker.Machine.Type != newWorker.Machine.Type {
				allErrs = append(allErrs, field.Invalid(idxPath.Child("machine", "type"), newWorker.Machine.Type, "machine type cannot be changed if update strategy is AutoInPlaceUpdate/ManualInPlaceUpdate"))
			}

			if oldWorker.Machine.Image != nil && newWorker.Machine.Image != nil && oldWorker.Machine.Image.Name != newWorker.Machine.Image.Name {
				allErrs = append(allErrs, field.Invalid(idxPath.Child("machine", "image", "name"), newWorker.Machine.Image.Name, "machine image name cannot be changed if update strategy is AutoInPlaceUpdate/ManualInPlaceUpdate"))
			}

			if oldWorker.CRI != nil && newWorker.CRI != nil && oldWorker.CRI.Name != newWorker.CRI.Name {
				allErrs = append(allErrs, field.Invalid(idxPath.Child("cri", "name"), newWorker.CRI.Name, "CRI name cannot be changed if update strategy is AutoInPlaceUpdate/ManualInPlaceUpdate"))
			}

			if !apiequality.Semantic.DeepEqual(oldWorker.Volume, newWorker.Volume) {
				allErrs = append(allErrs, field.Invalid(idxPath.Child("volume"), newWorker.Volume, "volume cannot be changed if update strategy is AutoInPlaceUpdate/ManualInPlaceUpdate"))
			}
		}

		if oldWorker.ControlPlane != nil && oldWorker.ControlPlane.Backup != nil {
			if newWorker.ControlPlane != nil {
				allErrs = append(allErrs, ValidateEmbeddedBackupBucketUpdate(newWorker.ControlPlane.Backup, oldWorker.ControlPlane.Backup, newShootAnnotations, idxPath.Child("controlPlane"))...)
			} else {
				allErrs = append(allErrs, apivalidation.ValidateImmutableField(newWorker.ControlPlane.Backup, oldWorker.ControlPlane.Backup, idxPath.Child("controlPlane", "backup"))...)
			}
		}
	}

	if helper.IsShootSelfHosted(oldProvider.Workers) != helper.IsShootSelfHosted(newProvider.Workers) {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("workers"), "cannot switch a Shoot between self-hosted and hosted mode"))
	} else if helper.IsShootSelfHosted(newProvider.Workers) {
		oldControlPlaneWorkerPool, newControlPlaneWorkerPool := helper.ControlPlaneWorkerPoolForShoot(oldProvider.Workers), helper.ControlPlaneWorkerPoolForShoot(newProvider.Workers)
		if oldControlPlaneWorkerPool.Name != newControlPlaneWorkerPool.Name {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("workers"), "cannot change control plane worker pool"))
		}
	}

	return allErrs
}

// ValidateShootStatusUpdate validates the status field of a Shoot object.
func ValidateShootStatusUpdate(newStatus, oldStatus core.ShootStatus) field.ErrorList {
	var (
		allErrs = field.ErrorList{}
		fldPath = field.NewPath("status")
	)

	if len(oldStatus.UID) > 0 {
		allErrs = append(allErrs, apivalidation.ValidateImmutableField(newStatus.UID, oldStatus.UID, fldPath.Child("uid"))...)
	}
	if len(oldStatus.TechnicalID) > 0 {
		allErrs = append(allErrs, apivalidation.ValidateImmutableField(newStatus.TechnicalID, oldStatus.TechnicalID, fldPath.Child("technicalID"))...)
	}

	if oldStatus.ClusterIdentity != nil && !apiequality.Semantic.DeepEqual(oldStatus.ClusterIdentity, newStatus.ClusterIdentity) {
		allErrs = append(allErrs, apivalidation.ValidateImmutableField(newStatus.ClusterIdentity, oldStatus.ClusterIdentity, fldPath.Child("clusterIdentity"))...)
	}
	if len(newStatus.AdvertisedAddresses) > 0 {
		allErrs = append(allErrs, validateAdvertiseAddresses(newStatus.AdvertisedAddresses, fldPath.Child("advertisedAddresses"))...)
	}

	allErrs = append(allErrs, validateNetworkingStatus(newStatus.Networking, fldPath.Child("networking"))...)

	return allErrs
}

// validateAdvertiseAddresses validates kube-apiserver addresses.
func validateAdvertiseAddresses(addresses []core.ShootAdvertisedAddress, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	names := sets.New[string]()
	for i, address := range addresses {
		if address.Name == "" {
			allErrs = append(allErrs, field.Required(fldPath.Index(i).Child("name"), "field must not be empty"))
		} else if names.Has(address.Name) {
			allErrs = append(allErrs, field.Duplicate(fldPath.Index(i).Child("name"), address.Name))
		} else {
			names.Insert(address.Name)
			allErrs = append(allErrs, validateAdvertisedURL(address.URL, fldPath.Index(i).Child("url"))...)
		}
	}
	return allErrs
}

// validateAdvertisedURL validates kube-apiserver's URL.
func validateAdvertisedURL(rawURL string, fldPath *field.Path) field.ErrorList {
	var allErrors field.ErrorList
	const form = "; desired format: https://host[:port]"
	if u, err := url.Parse(rawURL); err != nil {
		allErrors = append(allErrors, field.Required(fldPath, "url must be a valid URL: "+err.Error()+form))
	} else {
		if u.Scheme != "https" {
			allErrors = append(allErrors, field.Invalid(fldPath, u.Scheme, "'https' is the only allowed URL scheme"+form))
		}
		if len(u.Host) == 0 {
			allErrors = append(allErrors, field.Invalid(fldPath, u.Host, "host must be provided"+form))
		}
		if u.User != nil {
			allErrors = append(allErrors, field.Invalid(fldPath, u.User.String(), "user information is not permitted in the URL"+form))
		}
		if len(u.Fragment) != 0 {
			allErrors = append(allErrors, field.Invalid(fldPath, u.Fragment, "fragments are not permitted in the URL"+form))
		}
		if len(u.RawQuery) != 0 {
			allErrors = append(allErrors, field.Invalid(fldPath, u.RawQuery, "query parameters are not permitted in the URL"+form))
		}
	}
	return allErrors
}

func validateAddons(addons *core.Addons, purpose *core.ShootPurpose, workerless bool, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if addons == nil {
		return allErrs
	}

	if workerless {
		allErrs = append(allErrs, field.Forbidden(fldPath, "addons cannot be enabled for Workerless Shoot clusters"))
		return allErrs
	}

	if versionutils.ConstraintK8sGreaterEqual135.CheckVersion(kubernetesVersion) {
		allErrs = append(allErrs, field.Forbidden(fldPath, "for Kubernetes versions >= 1.35, addons field is no longer supported"))
		return allErrs
	}

	if helper.KubernetesDashboardEnabled(addons) && purpose != nil && *purpose != core.ShootPurposeEvaluation {
		allErrs = append(allErrs, field.Forbidden(fldPath, "addons can only be enabled on shoots with .spec.purpose=evaluation"))
	}

	if helper.KubernetesDashboardEnabled(addons) {
		if authMode := addons.KubernetesDashboard.AuthenticationMode; authMode != nil {
			if !availableKubernetesDashboardAuthenticationModes.Has(*authMode) {
				allErrs = append(allErrs, field.NotSupported(fldPath.Child("kubernetesDashboard", "authenticationMode"), *authMode, sets.List(availableKubernetesDashboardAuthenticationModes)))
			}
		}
	}

	return allErrs
}

const (
	// kube-controller-manager's default value for --node-cidr-mask-size for IPv4
	defaultNodeCIDRMaskSizeV4 = 24
	// kube-controller-manager's default value for --node-cidr-mask-size for IPv6
	defaultNodeCIDRMaskSizeV6 = 64
)

// ValidateNodeCIDRMaskWithMaxPod validates if the Pod Network has enough ip addresses (configured via the NodeCIDRMask on the kube controller manager) to support the highest max pod setting on the shoot
func ValidateNodeCIDRMaskWithMaxPod(maxPod int32, nodeCIDRMaskSize int32, networking core.Networking) field.ErrorList {
	allErrs := field.ErrorList{}

	totalBitLen := int32(net.IPv4len * 8) // entire IPv4 bit length
	defaultNodeCIDRMaskSize := defaultNodeCIDRMaskSizeV4

	if core.IsIPv6SingleStack(networking.IPFamilies) {
		totalBitLen = net.IPv6len * 8 // entire IPv6 bit length
		defaultNodeCIDRMaskSize = defaultNodeCIDRMaskSizeV6
	}

	// Each Node gets assigned a subnet of the entire pod network with a mask size of nodeCIDRMaskSize,
	// calculate bit length of a single podCIDR subnet (Node.status.podCIDR).
	subnetBitLen := totalBitLen - nodeCIDRMaskSize

	// Calculate how many addresses a single podCIDR subnet contains.
	// This will overflow uint64 if nodeCIDRMaskSize <= 64 (subnetBitLen >= 64, default in IPv6), so use big.Int
	ipAddressesAvailable := &big.Int{}
	ipAddressesAvailable.Exp(big.NewInt(2), big.NewInt(int64(subnetBitLen)), nil)
	// first and last ips are reserved, subtract 2
	ipAddressesAvailable.Sub(ipAddressesAvailable, big.NewInt(2))

	if ipAddressesAvailable.Cmp(big.NewInt(int64(maxPod))) < 0 {
		allErrs = append(allErrs, field.Invalid(field.NewPath("spec").Child("kubernetes").Child("kubeControllerManager").Child("nodeCIDRMaskSize"), nodeCIDRMaskSize, fmt.Sprintf("kubelet or kube-controller-manager configuration incorrect. Please adjust the nodeCIDRMaskSize to support the highest maxPod on any worker pool. The nodeCIDRMaskSize of %d (default: %d) only supports %d IP addresses. The highest maxPod setting is %d (default: 110). Please choose a nodeCIDRMaskSize that at least supports %d IP addresses", nodeCIDRMaskSize, defaultNodeCIDRMaskSize, ipAddressesAvailable, maxPod, maxPod)))
	}

	return allErrs
}

// ValidateEncryptionConfigUpdate validates the updates to the KubeAPIServer encryption configuration.
func ValidateEncryptionConfigUpdate(newConfig, oldConfig *core.EncryptionConfig, currentEncryptedResources sets.Set[schema.GroupResource], currentEncryptionProviderType core.EncryptionProviderType, etcdEncryptionKeyRotation *core.ETCDEncryptionKeyRotation, isClusterInHibernation bool, lastOperation *core.LastOperation, fldPath *field.Path) field.ErrorList {
	var (
		allErrs                   = field.ErrorList{}
		oldEncryptedResources     = sets.New[schema.GroupResource]()
		newEncryptedResources     = sets.New[schema.GroupResource]()
		oldEncryptionProviderType core.EncryptionProviderType
		newEncryptionProviderType core.EncryptionProviderType
	)

	if oldConfig != nil {
		for _, r := range oldConfig.Resources {
			oldEncryptedResources.Insert(schema.ParseGroupResource(r))
		}
		oldEncryptionProviderType = ptr.Deref(oldConfig.Provider.Type, "")
	}

	if newConfig != nil {
		for _, r := range newConfig.Resources {
			newEncryptedResources.Insert(schema.ParseGroupResource(r))
		}
		newEncryptionProviderType = ptr.Deref(newConfig.Provider.Type, "")
	}

	if !newEncryptedResources.Equal(oldEncryptedResources) {
		if etcdEncryptionKeyRotation != nil && etcdEncryptionKeyRotation.Phase != core.RotationCompleted && etcdEncryptionKeyRotation.Phase != "" {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("resources"), fmt.Sprintf("resources cannot be changed when .status.credentials.rotation.etcdEncryptionKey.phase is not %q", string(core.RotationCompleted))))
		}

		if !oldEncryptedResources.Equal(currentEncryptedResources) || oldEncryptionProviderType != currentEncryptionProviderType {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("resources"), "resources cannot be changed because a previous encryption configuration change is currently being rolled out"))
		}

		if isClusterInHibernation {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("resources"), "resources cannot be changed when shoot is in hibernation"))
		}
	}

	if newEncryptionProviderType != oldEncryptionProviderType {
		providerTypeFldPath := fldPath.Child("provider", "type")

		if !isShootReadyForRotationStart(lastOperation) {
			allErrs = append(allErrs, field.Forbidden(providerTypeFldPath, "provider type cannot be changed if resource was not yet created successfully or is not ready for reconciliation"))
		}

		if etcdEncryptionKeyRotation != nil && etcdEncryptionKeyRotation.Phase != core.RotationCompleted && etcdEncryptionKeyRotation.Phase != "" {
			allErrs = append(allErrs, field.Forbidden(providerTypeFldPath, fmt.Sprintf("provider type cannot be changed when .status.credentials.rotation.etcdEncryptionKey.phase is not %q", string(core.RotationCompleted))))
		}

		if !oldEncryptedResources.Equal(currentEncryptedResources) || oldEncryptionProviderType != currentEncryptionProviderType {
			allErrs = append(allErrs, field.Forbidden(providerTypeFldPath, "provider type cannot be changed because a previous encryption configuration change is currently being rolled out"))
		}

		if isClusterInHibernation {
			allErrs = append(allErrs, field.Forbidden(providerTypeFldPath, "provider type cannot be changed when shoot is in hibernation"))
		}

		if !newEncryptedResources.Equal(oldEncryptedResources) {
			allErrs = append(allErrs, field.Forbidden(providerTypeFldPath, "provider type and resources cannot be changed simultaneously"))
		}
	}

	return allErrs
}

func validateKubeControllerManagerUpdate(newConfig, oldConfig *core.KubeControllerManagerConfig, oldHasIPv6 bool, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	var (
		nodeCIDRMaskNew     *int32
		nodeCIDRMaskOld     *int32
		nodeCIDRMaskIPv6New *int32
		nodeCIDRMaskIPv6Old *int32
	)

	if newConfig != nil {
		nodeCIDRMaskNew = newConfig.NodeCIDRMaskSize
		nodeCIDRMaskIPv6New = newConfig.NodeCIDRMaskSizeIPv6
	}
	if oldConfig != nil {
		nodeCIDRMaskOld = oldConfig.NodeCIDRMaskSize
		nodeCIDRMaskIPv6Old = oldConfig.NodeCIDRMaskSizeIPv6
	}

	allErrs = append(allErrs, apivalidation.ValidateImmutableField(nodeCIDRMaskNew, nodeCIDRMaskOld, fldPath.Child("nodeCIDRMaskSize"))...)
	// nodeCIDRMaskSizeIPv6 may be set in the update that migrates an IPv4-only shoot to dual-stack
	// (oldHasIPv6 == false, nodeCIDRMaskIPv6Old == nil). Once the shoot has IPv6 (dual-stack or IPv6-only),
	// it is immutable because IPv6 pod CIDRs are already allocated to nodes.
	if oldHasIPv6 || nodeCIDRMaskIPv6Old != nil {
		allErrs = append(allErrs, apivalidation.ValidateImmutableField(nodeCIDRMaskIPv6New, nodeCIDRMaskIPv6Old, fldPath.Child("nodeCIDRMaskSizeIPv6"))...)
	}

	return allErrs
}

var domainChangeOperations = sets.New(
	v1beta1constants.OperationRotateCAStart,
	v1beta1constants.OperationRotateCAStartWithoutWorkersRollout,
	v1beta1constants.OperationRotateCredentialsStart,
	v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout,
)

func domainChangeAllowed(annotations map[string]string) bool {
	return slices.ContainsFunc(v1beta1helper.GetShootGardenerOperations(annotations), domainChangeOperations.Has)
}

func validateDNSUpdate(newDNS, oldDNS *core.DNS, seedGotAssigned bool, annotations map[string]string, isSelfHosted bool, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if oldDNS != nil && newDNS == nil {
		allErrs = append(allErrs, apivalidation.ValidateImmutableField(newDNS, oldDNS, fldPath)...)
	}

	if newDNS != nil && oldDNS != nil {
		if oldDNS.Domain != nil && *oldDNS.Domain != ptr.Deref(newDNS.Domain, "") {
			allErrs = append(allErrs, validateDomainChange(newDNS, oldDNS, annotations, isSelfHosted, fldPath)...)
		}

		if seedGotAssigned {
			var (
				primaryOld = helper.FindPrimaryDNSProvider(oldDNS.Providers)
				primaryNew = helper.FindPrimaryDNSProvider(newDNS.Providers)
			)

			if primaryOld != nil && primaryNew == nil {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("providers"), "removing a primary provider is not allowed"))
			}

			if primaryOld != nil && primaryOld.Type != nil && primaryNew != nil && primaryNew.Type == nil {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("providers"), "removing the primary provider type is not allowed"))
			}

			if primaryOld != nil && primaryOld.Type != nil && primaryNew != nil && primaryNew.Type != nil && *primaryOld.Type != *primaryNew.Type {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("providers"), "changing primary provider type is not allowed"))
			}
		}
	}

	return allErrs
}

func validateDomainChange(newDNS, oldDNS *core.DNS, annotations map[string]string, isSelfHosted bool, fldPath *field.Path) field.ErrorList {
	domainPath := fldPath.Child("domain")

	if !features.DefaultFeatureGate.Enabled(features.MutableShootDomains) {
		return apivalidation.ValidateImmutableField(newDNS.Domain, oldDNS.Domain, domainPath)
	}

	allErrs := field.ErrorList{}

	switch {
	case newDNS.Domain == nil:
		allErrs = append(allErrs, field.Forbidden(domainPath, "the domain cannot be unset"))
	// TODO(ftl): Remove this check once the selfhostedshootexposure controller patches all external DNSRecords.
	case isSelfHosted:
		allErrs = append(allErrs, field.Forbidden(domainPath, "changing the domain is not supported for self-hosted shoots"))
	case !domainChangeAllowed(annotations):
		allErrs = append(allErrs, field.Forbidden(domainPath, fmt.Sprintf("changing the domain is only allowed if the %s annotation requests one of the operations %v in the same request", v1beta1constants.GardenerOperation, sets.List(domainChangeOperations))))
	}

	if !apiequality.Semantic.DeepEqual(newDNS.Providers, oldDNS.Providers) {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("providers"), "the DNS providers cannot be changed while the domain is changed"))
	}

	return allErrs
}

// ValidateKubernetesVersionUpdate ensures that new version is newer than old version and does not skip minor versions when not allowed
func ValidateKubernetesVersionUpdate(newVersion, oldVersion string, skipMinorVersionAllowed bool, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if len(newVersion) == 0 {
		allErrs = append(allErrs, field.Invalid(fldPath, newVersion, "cannot validate kubernetes version upgrade because it is unset"))
		return allErrs
	}

	// Forbid Kubernetes version downgrade
	downgrade, err := versionutils.CompareVersions(newVersion, "<", oldVersion)
	if err != nil {
		allErrs = append(allErrs, field.Invalid(fldPath, newVersion, err.Error()))
	}
	if downgrade {
		allErrs = append(allErrs, field.Forbidden(fldPath, "kubernetes version downgrade is not supported"))
	}

	if !skipMinorVersionAllowed {
		// Forbid Kubernetes version upgrade which skips a minor version
		oldSemVer, err := semver.NewVersion(oldVersion)
		if err != nil {
			allErrs = append(allErrs, field.Invalid(fldPath, oldVersion, err.Error()))
		}
		nextMinorVersion := oldSemVer.IncMinor().IncMinor()

		skippingMinorVersion, err := versionutils.CompareVersions(newVersion, ">=", nextMinorVersion.String())
		if err != nil {
			allErrs = append(allErrs, field.Invalid(fldPath, newVersion, err.Error()))
		}
		if skippingMinorVersion {
			allErrs = append(allErrs, field.Forbidden(fldPath, "kubernetes version upgrade cannot skip a minor version"))
		}
	}

	return allErrs
}

// validateMachineImageVersionInPlaceUpdate ensures that the new machine image version is newer than old version in case the strategy is in-place update
func validateMachineImageVersionInPlaceUpdate(newMachineImage, oldMachineImage *core.ShootMachineImage, fldPath *field.Path) field.ErrorList {
	var (
		allErrs                = field.ErrorList{}
		newVersion, oldVersion string
	)

	if newMachineImage != nil {
		newVersion = newMachineImage.Version
	}
	if oldMachineImage != nil {
		oldVersion = oldMachineImage.Version
	}

	if len(newVersion) == 0 {
		allErrs = append(allErrs, field.Invalid(fldPath, newMachineImage, "cannot validate machine image version upgrade because it is unset"))
		return allErrs
	}

	// Forbid machine image version downgrade
	downgrade, err := versionutils.CompareVersions(newVersion, "<", oldVersion)
	if err != nil {
		allErrs = append(allErrs, field.Invalid(fldPath, newVersion, err.Error()))
	}
	if downgrade {
		allErrs = append(allErrs, field.Forbidden(fldPath, "machine image version downgrade is not supported when the update strategy is AutoInPlaceUpdate or ManualInPlaceUpdate"))
	}

	return allErrs
}

func validateNodeLocalDNSUpdate(newSpec, oldSpec *core.ShootSpec, fldPath *field.Path) field.ErrorList {
	var (
		allErrs                = field.ErrorList{}
		oldNodeLocalDNSEnabled = oldSpec.SystemComponents != nil && oldSpec.SystemComponents.NodeLocalDNS != nil && oldSpec.SystemComponents.NodeLocalDNS.Enabled
		newNodeLocalDNSEnabled = newSpec.SystemComponents != nil && newSpec.SystemComponents.NodeLocalDNS != nil && newSpec.SystemComponents.NodeLocalDNS.Enabled
	)

	if oldNodeLocalDNSEnabled != newNodeLocalDNSEnabled {
		defaultVersion, err := semver.NewVersion(oldSpec.Kubernetes.Version)
		if err != nil {
			return field.ErrorList{field.Invalid(fldPath.Child("kubernetes", "version"), oldSpec.Kubernetes.Version, fmt.Sprintf("failed to parse old Kubernetes version %q: %v", oldSpec.Kubernetes.Version, err))}
		}

		for i, worker := range oldSpec.Provider.Workers {
			idxPath := field.NewPath("spec", "provider", "workers").Index(i)
			workerK8sVersion, err := helper.CalculateEffectiveKubernetesVersion(defaultVersion, worker.Kubernetes)
			if err != nil {
				return field.ErrorList{field.Invalid(idxPath, "", fmt.Sprintf("failed to calculate effective Kubernetes version for worker %q: %v", worker.Name, err))}
			}

			if (helper.IsUpdateStrategyInPlace(worker.UpdateStrategy) && versionutils.ConstraintK8sLess134.Check(workerK8sVersion)) ||
				(helper.IsUpdateStrategyInPlace(worker.UpdateStrategy) && helper.IsKubeProxyIPVSMode(oldSpec.Kubernetes.KubeProxy)) {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("systemComponents", "nodeLocalDNS"), "the node-local-dns setting cannot be changed if the shoot has at least one worker pool with an update strategy of either AutoInPlaceUpdate or ManualInPlaceUpdate, and is running a Kubernetes version below 1.34.0 or if kube-proxy runs in IPVS mode."))
				break
			}
		}
	}

	return allErrs
}

func validateNetworkingUpdate(newNetworking, oldNetworking *core.Networking, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if oldNetworking == nil {
		// if the old networking is nil, we cannot validate immutability anyway, so exit early
		return allErrs
	}
	if newNetworking == nil {
		allErrs = append(allErrs, field.Forbidden(fldPath, "networking cannot be set to nil if it's already set"))
		return allErrs
	}

	allErrs = append(allErrs, apivalidation.ValidateImmutableField(newNetworking.Type, oldNetworking.Type, fldPath.Child("type"))...)
	if oldNetworking.Pods != nil {
		allErrs = append(allErrs, apivalidation.ValidateImmutableField(newNetworking.Pods, oldNetworking.Pods, fldPath.Child("pods"))...)
	}
	if oldNetworking.Services != nil {
		allErrs = append(allErrs, apivalidation.ValidateImmutableField(newNetworking.Services, oldNetworking.Services, fldPath.Child("services"))...)
	}

	allErrs = append(allErrs, validateIPFamiliesUpdate(newNetworking.IPFamilies, oldNetworking.IPFamilies, fldPath.Child("ipFamilies"))...)
	return allErrs
}

func validateIPFamiliesUpdate(newIPFamilies, oldIPFamilies []core.IPFamily, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	// Allow migration from IPv4 to dual-stack
	if len(oldIPFamilies) == 1 &&
		oldIPFamilies[0] == core.IPFamilyIPv4 &&
		len(newIPFamilies) == 2 &&
		newIPFamilies[0] == core.IPFamilyIPv4 &&
		newIPFamilies[1] == core.IPFamilyIPv6 {
		return allErrs
	}

	// Allow migration from dual-stack to IPv4
	if len(oldIPFamilies) == 2 &&
		oldIPFamilies[0] == core.IPFamilyIPv4 &&
		oldIPFamilies[1] == core.IPFamilyIPv6 &&
		len(newIPFamilies) == 1 && newIPFamilies[0] == core.IPFamilyIPv4 {
		return allErrs
	}

	if !apiequality.Semantic.DeepEqual(newIPFamilies, oldIPFamilies) {
		allErrs = append(allErrs, field.Forbidden(fldPath,
			fmt.Sprintf("unsupported IP family update: oldIPFamilies=%v, newIPFamilies=%v", oldIPFamilies, newIPFamilies)))
	}

	return allErrs
}

// validateWorkerGroupAndControlPlaneKubernetesVersion ensures that new version is newer than old version and does not skip two minor
func validateWorkerGroupAndControlPlaneKubernetesVersion(controlPlaneVersion, workerGroupVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	// worker group kubernetes version must not be higher than controlplane version
	uplift, err := versionutils.CompareVersions(workerGroupVersion, ">", controlPlaneVersion)
	if err != nil {
		allErrs = append(allErrs, field.Invalid(fldPath, controlPlaneVersion, err.Error()))
	}
	if uplift {
		allErrs = append(allErrs, field.Forbidden(fldPath, "worker group kubernetes version must not be higher than control plane version"))
	}

	// Forbid Kubernetes version upgrade which skips a minor version
	workerVersion, err := semver.NewVersion(workerGroupVersion)
	if err != nil {
		allErrs = append(allErrs, field.Invalid(fldPath, workerGroupVersion, err.Error()))
	}

	minorSkewVersion := workerVersion.IncMinor().IncMinor().IncMinor().IncMinor()
	versionSkewViolation, err := versionutils.CompareVersions(controlPlaneVersion, ">=", minorSkewVersion.String())
	if err != nil {
		allErrs = append(allErrs, field.Invalid(fldPath, controlPlaneVersion, err.Error()))
	} else if versionSkewViolation {
		allErrs = append(allErrs, field.Forbidden(fldPath, "worker group kubernetes version must be at most three minor versions behind control plane version"))
	}

	return allErrs
}

// validateDNSCredentialsRef validates the DNS provider credentials reference and secret name for backward compatibility.
func validateDNSCredentialsRef(provider core.DNSProvider, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	// How to achieve backward compatibility between secretName and credentialsRef?
	// For kubernetes version >= 1.35, secretName must not be set.
	// - if secretName is set, credentialsRef must be set and refer the same secret
	// - if secretName is not set, then credentialsRef could be either unset or set but refer to a non-secret resource
	//
	// After the sync in the strategy, we can have the following cases:
	// - both secretName and credentialsRef are unset, which we respect here
	// - both can be set but refer to different resources, which we forbid here
	// - secretName can be unset only when workloadIdentity is used, which we respect here

	if provider.CredentialsRef == nil {
		if provider.SecretName != nil && versionutils.ConstraintK8sLess135.CheckVersion(kubernetesVersion) {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("secretName"), "must not be set when `credentialsRef` is not set"))
		}
	} else {
		allErrs = append(allErrs, ValidateLocalCredentialsRef(*provider.CredentialsRef, SecretWorkloadIdentityGVKs, fldPath.Child("credentialsRef"))...)

		if provider.CredentialsRef.APIVersion == corev1.SchemeGroupVersion.String() && provider.CredentialsRef.Kind == "Secret" {
			if versionutils.ConstraintK8sLess135.CheckVersion(kubernetesVersion) &&
				(provider.SecretName == nil || *provider.SecretName != provider.CredentialsRef.Name) {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("secretName"), "must refer to the same secret as `credentialsRef`"))
			}
		} else {
			if provider.SecretName != nil && *provider.SecretName != "" {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("secretName"), "must not be set when `credentialsRef` does not refer to secret resource"))
			}
		}
	}

	return allErrs
}

func validateDNS(dns *core.DNS, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if dns == nil {
		return allErrs
	}

	if dns.Domain != nil {
		allErrs = append(allErrs, ValidateDNS1123Subdomain(*dns.Domain, fldPath.Child("domain"))...)
	}

	primaryDNSProvider := helper.FindPrimaryDNSProvider(dns.Providers)
	if primaryDNSProvider != nil && primaryDNSProvider.Type != nil {
		if *primaryDNSProvider.Type != core.DNSUnmanaged && dns.Domain == nil {
			allErrs = append(allErrs, field.Required(fldPath.Child("domain"), fmt.Sprintf("domain must be set when primary provider type is not set to %q", core.DNSUnmanaged)))
		}
	}

	type credentialConfig struct {
		ProviderType string `json:"providerType"`
		GVK          string `json:"gvk"`
		Name         string `json:"name"`
	}

	var (
		usedCredentials = sets.New[credentialConfig]()
		primaryFound    bool
	)
	for i, provider := range dns.Providers {
		idxPath := fldPath.Child("providers").Index(i)

		if provider.SecretName != nil && versionutils.ConstraintK8sGreaterEqual135.CheckVersion(kubernetesVersion) {
			allErrs = append(allErrs, field.Forbidden(idxPath.Child("secretName"), "for Kubernetes versions >= 1.35, secretName field is no longer supported; the 'secretName' field must be removed with the same request upgrading the kubernetes version"))
		}

		allErrs = append(allErrs, validateDNSCredentialsRef(provider, kubernetesVersion, idxPath)...)

		if provider.CredentialsRef != nil && provider.Type != nil {
			credential := credentialConfig{
				ProviderType: *provider.Type,
				GVK:          fmt.Sprintf("%s/%s", provider.CredentialsRef.APIVersion, provider.CredentialsRef.Kind),
				Name:         provider.CredentialsRef.Name,
			}
			if usedCredentials.Has(credential) {
				allErrs = append(allErrs, field.Invalid(idxPath, credential, "combination of .credentialsRef and .type must be unique across dns providers"))
				continue
			}
			usedCredentials.Insert(credential)
		}

		if provider.Primary != nil && *provider.Primary {
			if primaryFound {
				allErrs = append(allErrs, field.Forbidden(idxPath.Child("primary"), "multiple primary DNS providers are not supported"))
				continue
			}
			primaryFound = true
		}

		if providerType := provider.Type; providerType != nil {
			if *providerType == core.DNSUnmanaged && provider.CredentialsRef != nil {
				allErrs = append(allErrs, field.Invalid(idxPath.Child("credentialsRef"), provider.CredentialsRef, fmt.Sprintf("credentialsRef must not be set when type is %q", core.DNSUnmanaged)))
				continue
			}
		}

		if provider.CredentialsRef != nil && provider.Type == nil {
			allErrs = append(allErrs, field.Required(idxPath.Child("type"), "type must be set when credentialsRef is set"))
		}

		// Check for functionless DNS providers
		if !ptr.Deref(provider.Primary, false) {
			if provider.CredentialsRef == nil {
				allErrs = append(allErrs, field.Required(idxPath.Child("credentialsRef"), "non-primary DNS providers must specify `credentialsRef`"))
			}
		}
	}

	return allErrs
}

func validateKubernetes(kubernetes core.Kubernetes, networking *core.Networking, workers []core.Worker, opts shootValidationOptions, workerless bool, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if kubernetes.Version == "" {
		allErrs = append(allErrs, field.Required(fldPath.Child("version"), "kubernetes version must not be empty"))
		return allErrs
	}

	allErrs = append(allErrs, validateETCD(kubernetes.ETCD, fldPath.Child("etcd"))...)
	allErrs = append(allErrs, ValidateKubeAPIServer(kubernetes.KubeAPIServer, kubernetes.Version, opts.KubeAPIServerValidationOptions, workerless, gardenerutils.DefaultGroupResourcesForEncryption(), fldPath.Child("kubeAPIServer"))...)
	allErrs = append(allErrs, ValidateKubeControllerManager(kubernetes.KubeControllerManager, networking, kubernetes.Version, workerless, fldPath.Child("kubeControllerManager"))...)

	if workerless {
		allErrs = append(allErrs, validateKubernetesForWorkerlessShoot(kubernetes, fldPath)...)
	} else {
		allErrs = append(allErrs, validateKubeScheduler(kubernetes.KubeScheduler, kubernetes.Version, fldPath.Child("kubeScheduler"))...)
		allErrs = append(allErrs, validateKubeProxy(kubernetes.KubeProxy, kubernetes.Version, fldPath.Child("kubeProxy"))...)

		if kubernetes.Kubelet != nil {
			allErrs = append(allErrs, ValidateKubeletConfig(*kubernetes.Kubelet, kubernetes.Version, fldPath.Child("kubelet"))...)
		}

		if clusterAutoscaler := kubernetes.ClusterAutoscaler; clusterAutoscaler != nil {
			allErrs = append(allErrs, ValidateClusterAutoscaler(*clusterAutoscaler, workers, kubernetes.Version, fldPath.Child("clusterAutoscaler"))...)
		}

		if verticalPodAutoscaler := kubernetes.VerticalPodAutoscaler; verticalPodAutoscaler != nil {
			allErrs = append(allErrs, ValidateVerticalPodAutoscaler(*verticalPodAutoscaler, fldPath.Child("verticalPodAutoscaler"))...)
		}
	}

	return allErrs
}

func validateETCD(etcd *core.ETCD, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if etcd != nil {
		if etcd.Main != nil {
			allErrs = append(allErrs, ValidateControlPlaneAutoscaling(etcd.Main.Autoscaling, corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("300M")}, fldPath.Child("main", "autoscaling"))...)
		}

		if etcd.Events != nil {
			allErrs = append(allErrs, ValidateControlPlaneAutoscaling(etcd.Events.Autoscaling, corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("60M")}, fldPath.Child("events", "autoscaling"))...)
		}
	}

	return allErrs
}

func validateKubernetesForWorkerlessShoot(kubernetes core.Kubernetes, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if kubernetes.KubeScheduler != nil {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("kubeScheduler"), workerlessErrorMsg))
	}

	if kubernetes.KubeProxy != nil {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("kubeProxy"), workerlessErrorMsg))
	}

	if kubernetes.Kubelet != nil {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("kubelet"), workerlessErrorMsg))
	}

	if kubernetes.ClusterAutoscaler != nil {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("clusterAutoScaler"), workerlessErrorMsg))
	}

	if kubernetes.VerticalPodAutoscaler != nil {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("verticalPodAutoScaler"), workerlessErrorMsg))
	}

	return allErrs
}

func validateNetworking(networking *core.Networking, workerless bool, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if workerless {
		// Nothing to be validated here, exit
		if networking == nil {
			return allErrs
		}

		if networking.Type != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("type"), workerlessErrorMsg))
		}
		if networking.ProviderConfig != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("providerConfig"), workerlessErrorMsg))
		}
		if networking.Pods != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("pods"), workerlessErrorMsg))
		}
		if networking.Nodes != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("nodes"), workerlessErrorMsg))
		}
	} else {
		if networking == nil {
			allErrs = append(allErrs, field.Required(fldPath, "networking should not be nil for a Shoot with workers"))
			return allErrs
		}

		path := fldPath.Child("type")
		if len(ptr.Deref(networking.Type, "")) == 0 {
			allErrs = append(allErrs, field.Required(path, "networking type must be provided"))
		} else if len(metav1validation.ValidateLabelName(v1beta1constants.LabelExtensionNetworkingTypePrefix+ptr.Deref(networking.Type, ""), path)) > 0 {
			// The original errors returned by ValidateLabelName may be irritating due to the label prefix.
			allErrs = append(allErrs, field.Invalid(path, networking.Type, "type must be a valid label name"))
		}
	}

	if errs := ValidateIPFamilies(networking.IPFamilies, fldPath.Child("ipFamilies")); len(errs) > 0 {
		// further validation doesn't make any sense, because we don't know which IP family to check for in the CIDR fields
		return append(allErrs, errs...)
	}

	primaryIPFamily := helper.DeterminePrimaryIPFamily(networking.IPFamilies)

	if networking.Nodes != nil {
		path := fldPath.Child("nodes")
		cidr := cidrvalidation.NewCIDR(*networking.Nodes, path)

		allErrs = append(allErrs, cidr.ValidateParse()...)
		// For dualstack, primaryIPFamily might not match configured CIDRs
		if len(networking.IPFamilies) < 2 {
			allErrs = append(allErrs, cidr.ValidateIPFamily(string(primaryIPFamily))...)
		}
		allErrs = append(allErrs, cidrvalidation.ValidateCIDRIsCanonical(path, cidr.GetCIDR())...)
	}

	if networking.Pods != nil {
		path := fldPath.Child("pods")
		cidr := cidrvalidation.NewCIDR(*networking.Pods, path)

		allErrs = append(allErrs, cidr.ValidateParse()...)
		// For dualstack, primaryIPFamily might not match configured CIDRs
		if len(networking.IPFamilies) < 2 {
			allErrs = append(allErrs, cidr.ValidateIPFamily(string(primaryIPFamily))...)
		}
		allErrs = append(allErrs, cidrvalidation.ValidateCIDRIsCanonical(path, cidr.GetCIDR())...)
	}

	if networking.Services != nil {
		path := fldPath.Child("services")
		cidr := cidrvalidation.NewCIDR(*networking.Services, path)

		allErrs = append(allErrs, cidr.ValidateParse()...)
		// For dualstack, primaryIPFamily might not match configured CIDRs
		if len(networking.IPFamilies) < 2 {
			allErrs = append(allErrs, cidr.ValidateIPFamily(string(primaryIPFamily))...)
		}
		allErrs = append(allErrs, cidrvalidation.ValidateCIDRIsCanonical(path, cidr.GetCIDR())...)
	}

	return allErrs
}

func validateNetworkingStatus(networking *core.NetworkingStatus, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if networking == nil {
		return allErrs
	}

	for i, n := range networking.Nodes {
		path := fldPath.Child("nodes").Index(i)
		cidr := cidrvalidation.NewCIDR(n, path)

		allErrs = append(allErrs, cidr.ValidateParse()...)
		allErrs = append(allErrs, cidrvalidation.ValidateCIDRIsCanonical(path, cidr.GetCIDR())...)
	}

	for i, p := range networking.Pods {
		path := fldPath.Child("pods").Index(i)
		cidr := cidrvalidation.NewCIDR(p, path)

		allErrs = append(allErrs, cidr.ValidateParse()...)
		allErrs = append(allErrs, cidrvalidation.ValidateCIDRIsCanonical(path, cidr.GetCIDR())...)
	}

	for i, s := range networking.Services {
		path := fldPath.Child("services").Index(i)
		cidr := cidrvalidation.NewCIDR(s, path)

		allErrs = append(allErrs, cidr.ValidateParse()...)
		allErrs = append(allErrs, cidrvalidation.ValidateCIDRIsCanonical(path, cidr.GetCIDR())...)
	}

	for i, e := range networking.EgressCIDRs {
		path := fldPath.Child("egressCIDRs").Index(i)
		cidr := cidrvalidation.NewCIDR(e, path)

		allErrs = append(allErrs, cidr.ValidateParse()...)
		allErrs = append(allErrs, cidrvalidation.ValidateCIDRIsCanonical(path, cidr.GetCIDR())...)
	}

	return allErrs
}

// ValidateWatchCacheSizes validates the given WatchCacheSizes fields.
func ValidateWatchCacheSizes(sizes *core.WatchCacheSizes, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	resourceInvalidCharacters := ",. #"
	apiGroupInvalidCharacters := ", #"

	if sizes != nil {
		if defaultSize := sizes.Default; defaultSize != nil {
			if versionutils.ConstraintK8sGreaterEqual135.CheckVersion(kubernetesVersion) {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("default"), "for Kubernetes versions >= 1.35, configuring the default watch cache size is no longer supported"))
			} else {
				allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*defaultSize), fldPath.Child("default"))...)
			}
		}

		for idx, resourceWatchCacheSize := range sizes.Resources {
			idxPath := fldPath.Child("resources").Index(idx)
			cacheResource := resourceWatchCacheSize.Resource
			cacheAPIGroup := resourceWatchCacheSize.APIGroup

			if len(cacheResource) == 0 {
				allErrs = append(allErrs, field.Required(idxPath.Child("resource"), "must not be empty"))
			} else {
				if strings.ToLower(cacheResource) != cacheResource {
					allErrs = append(allErrs, field.Invalid(idxPath.Child("resource"), cacheResource, "must be lower case"))
				}
				if strings.ContainsAny(cacheResource, resourceInvalidCharacters) {
					allErrs = append(allErrs, field.Invalid(idxPath.Child("resource"), cacheResource, fmt.Sprintf("must not contain any of the following characters: %q", resourceInvalidCharacters)))
				}
			}

			if cacheAPIGroup != nil && len(*cacheAPIGroup) > 0 {
				if strings.ToLower(*cacheAPIGroup) != *cacheAPIGroup {
					allErrs = append(allErrs, field.Invalid(idxPath.Child("apiGroup"), *cacheAPIGroup, "must be lower case"))
				}
				if strings.ContainsAny(*cacheAPIGroup, apiGroupInvalidCharacters) {
					allErrs = append(allErrs, field.Invalid(idxPath.Child("apiGroup"), *cacheAPIGroup, fmt.Sprintf("must not contain any of the following characters: %q", apiGroupInvalidCharacters)))
				}
			}

			allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(resourceWatchCacheSize.CacheSize), idxPath.Child("size"))...)
		}
	}
	return allErrs
}

// ValidateAPIServerLogging validates the given KubeAPIServer Logging fields.
func ValidateAPIServerLogging(loggingConfig *core.APIServerLogging, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	if loggingConfig != nil {
		if verbosity := loggingConfig.Verbosity; verbosity != nil {
			allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*verbosity), fldPath.Child("verbosity"))...)
		}
		if httpAccessVerbosity := loggingConfig.HTTPAccessVerbosity; httpAccessVerbosity != nil {
			allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*httpAccessVerbosity), fldPath.Child("httpAccessVerbosity"))...)
		}
	}
	return allErrs
}

// ValidateAPIServerRequests validates the given KubeAPIServer request fields.
func ValidateAPIServerRequests(requests *core.APIServerRequests, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if requests != nil {
		const maxNonMutatingRequestsInflight = 5000
		if v := requests.MaxNonMutatingInflight; v != nil {
			path := fldPath.Child("maxNonMutatingInflight")

			allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*v), path)...)
			if *v > maxNonMutatingRequestsInflight {
				allErrs = append(allErrs, field.Invalid(path, *v, fmt.Sprintf("cannot set higher than %d", maxNonMutatingRequestsInflight)))
			}
		}

		const maxMutatingRequestsInflight = 2500
		if v := requests.MaxMutatingInflight; v != nil {
			path := fldPath.Child("maxMutatingInflight")

			allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*v), path)...)
			if *v > maxMutatingRequestsInflight {
				allErrs = append(allErrs, field.Invalid(path, *v, fmt.Sprintf("cannot set higher than %d", maxMutatingRequestsInflight)))
			}
		}
	}

	return allErrs
}

// validateEncryptionConfig was created by reusing validation from the kubernetes/kubernetes project
// https://github.com/kubernetes/kubernetes/blob/8adc0f041b8e7ad1d30e29cc59c6ae7a15e19828/staging/src/k8s.io/apiserver/pkg/apis/apiserver/validation/validation_encryption.go#L122-L284
func validateEncryptionConfig(encryptionConfig *core.EncryptionConfig, defaultEncryptedResources []schema.GroupResource, encryptionConfigOpts ETCDEncryptionConfigValidationOptions, fldPath *field.Path) field.ErrorList {
	var (
		allErrs       = field.ErrorList{}
		seenResources = sets.New[schema.GroupResource]()
	)

	if encryptionConfig == nil {
		return allErrs
	}

	for i, resource := range encryptionConfig.Resources {
		var (
			idxPath = fldPath.Child("encryptionConfig", "resources").Index(i)
			gr      = schema.ParseGroupResource(resource)
		)

		if strings.ToLower(resource) != resource {
			allErrs = append(allErrs, field.Invalid(idxPath, resource, "resource must be lower case"))
		}
		if resource == "apiserveripinfo" || resource == "serviceipallocations" || resource == "servicenodeportallocations" {
			allErrs = append(allErrs, field.Invalid(idxPath, resource, "resources which do not have REST API/s cannot be encrypted"))
		}
		if strings.HasSuffix(resource, ".") {
			allErrs = append(allErrs, field.Invalid(idxPath, resource, "resource should not end with '.'"))
		}
		if strings.Contains(resource, "*") {
			allErrs = append(allErrs, field.Invalid(idxPath, resource, "wildcards are not supported"))
		}

		if gr.Group == "events.k8s.io" {
			allErrs = append(allErrs, field.Invalid(idxPath, resource, "'*.events.k8s.io' objects are stored using the 'events' API group in etcd. Use 'events' instead"))
		}
		if gr.Group == "extensions" {
			allErrs = append(allErrs, field.Invalid(idxPath, resource, "'extensions' group has been removed and cannot be used for encryption"))
		}
		if seenResources.Has(gr) {
			allErrs = append(allErrs, field.Duplicate(idxPath, resource))
		}
		if slices.Contains(defaultEncryptedResources, gr) {
			allErrs = append(allErrs, field.Forbidden(idxPath, fmt.Sprintf("%q are always encrypted", resource)))
		}

		seenResources.Insert(gr)
	}

	if providerType := encryptionConfig.Provider.Type; providerType != nil {
		providerTypeFldPath := fldPath.Child("encryptionConfig", "provider", "type")

		if !availableEncryptionAtRestProviders.Has(*providerType) {
			allErrs = append(allErrs, field.NotSupported(providerTypeFldPath, *providerType, sets.List(availableEncryptionAtRestProviders)))
		}
		if *providerType == core.EncryptionProviderTypeAESGCM && !encryptionConfigOpts.SkipAESGCMAutoRotationValidation && !encryptionConfigOpts.AutoRotationEnabled {
			allErrs = append(allErrs, field.Forbidden(providerTypeFldPath, "etcdEncryptionKey auto rotation must be enabled when encryption at rest provider is AES-GCM"))
		}
	}

	return allErrs
}

// ValidateClusterAutoscaler validates the given ClusterAutoscaler fields.
func ValidateClusterAutoscaler(autoScaler core.ClusterAutoscaler, workers []core.Worker, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.ScaleDownDelayAfterAdd, fldPath.Child("scaleDownDelayAfterAdd"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.ScaleDownDelayAfterDelete, fldPath.Child("scaleDownDelayAfterDelete"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.ScaleDownDelayAfterFailure, fldPath.Child("scaleDownDelayAfterFailure"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.ScaleDownUnneededTime, fldPath.Child("scaleDownUnneededTime"))...)

	if threshold := autoScaler.ScaleDownUtilizationThreshold; threshold != nil {
		if *threshold < 0.0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("scaleDownUtilizationThreshold"), *threshold, "can not be negative"))
		}
		if *threshold > 1.0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("scaleDownUtilizationThreshold"), *threshold, "can not be greater than 1.0"))
		}
	}

	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.ScanInterval, fldPath.Child("scanInterval"))...)

	if expander := autoScaler.Expander; expander != nil {
		expanderArray := strings.SplitSeq(string(*expander), ",")
		for exp := range expanderArray {
			if !availableClusterAutoscalerExpanderModes.Has(exp) {
				allErrs = append(allErrs, field.NotSupported(fldPath.Child("expander"), *expander, sets.List(availableClusterAutoscalerExpanderModes)))
			}
		}
	}

	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.MaxNodeProvisionTime, fldPath.Child("maxNodeProvisionTime"))...)

	if autoScaler.MaxGracefulTerminationSeconds != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*autoScaler.MaxGracefulTerminationSeconds), fldPath.Child("maxGracefulTerminationSeconds"))...)
	}

	if startupTaints := autoScaler.StartupTaints; startupTaints != nil {
		allErrs = append(allErrs, validateClusterAutoscalerTaints(startupTaints, "StartupTaints", kubernetesVersion, fldPath.Child("startupTaints"))...)
	}

	if statusTaints := autoScaler.StatusTaints; statusTaints != nil {
		allErrs = append(allErrs, validateClusterAutoscalerTaints(statusTaints, "StatusTaints", kubernetesVersion, fldPath.Child("statusTaints"))...)
	}

	if ignoreTaints := autoScaler.IgnoreTaints; ignoreTaints != nil {
		allErrs = append(allErrs, validateClusterAutoscalerTaints(ignoreTaints, "IgnoreTaints", kubernetesVersion, fldPath.Child("ignoreTaints"))...)
	}

	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.NewPodScaleUpDelay, fldPath.Child("newPodScaleUpDelay"))...)

	if autoScaler.MaxScaleDownParallelism != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*autoScaler.MaxScaleDownParallelism), fldPath.Child("maxScaleDownParallelism"))...)
	}

	if autoScaler.MaxDrainParallelism != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*autoScaler.MaxDrainParallelism), fldPath.Child("maxDrainParallelism"))...)
	}

	if autoScaler.OkTotalUnreadyCount != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*autoScaler.OkTotalUnreadyCount), fldPath.Child("okTotalUnreadyCount"))...)
	}

	if percentage := autoScaler.MaxTotalUnreadyPercentage; percentage != nil {
		if *percentage <= 0.0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("maxTotalUnreadyPercentage"), *percentage, "must be greater than zero"))
		}
		if *percentage > 100.0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("maxTotalUnreadyPercentage"), *percentage, "cannot be greater than 100.0"))
		}
		allErrs = append(allErrs, ValidateAutoPreservationParameters(workers, autoScaler.MaxTotalUnreadyPercentage, fldPath.Child("maxTotalUnreadyPercentage"))...)
	}

	if autoScaler.Verbosity != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*autoScaler.Verbosity), fldPath.Child("verbosity"))...)
	}

	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.InitialNodeGroupBackoffDuration, fldPath.Child("initialNodeGroupBackoffDuration"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.MaxNodeGroupBackoffDuration, fldPath.Child("maxNodeGroupBackoffDuration"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.NodeGroupBackoffResetTimeout, fldPath.Child("nodeGroupBackoffResetTimeout"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.MaxBinpackingTime, fldPath.Child("maxBinpackingTime"))...)
	allErrs = append(allErrs, ValidateControlPlaneAutoscaling(autoScaler.Autoscaling, corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("10m"), corev1.ResourceMemory: resource.MustParse("30M")}, fldPath.Child("autoscaling"))...)

	return allErrs
}

// ValidateCloudProfileReference validates the given CloudProfileReference fields.
func ValidateCloudProfileReference(cloudProfileReference *core.CloudProfileReference, cloudProfileName *string, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if kubernetesVersion != "" && versionutils.ConstraintK8sGreaterEqual134.CheckVersion(kubernetesVersion) && ptr.Deref(cloudProfileName, "") != "" {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("cloudProfileName"), "for Kubernetes version >= 1.34, cloudProfileName field is no longer supported, use spec.cloudProfile.name instead"))
	}

	fldPath = fldPath.Child("cloudProfile")

	// TODO(LucaBernstein): For backwards-compatibility, also to test shoots still specifying only cloudProfileName
	//  to be removed after cloudProfileName is deprecated
	if cloudProfileReference == nil && cloudProfileName != nil {
		cloudProfileReference = &core.CloudProfileReference{
			Kind: "CloudProfile",
			Name: *cloudProfileName,
		}
	}

	// Ensure that cloudProfileReference is provided and contains a cloud profile reference of a valid kind, else fail early.
	// Due to the field synchronization in the shoot strategy, it is safe to only check the cloudProfileReference.
	if cloudProfileReference == nil || len(cloudProfileReference.Name) == 0 {
		return append(allErrs, field.Required(fldPath.Child("name"), "must specify a cloud profile"))
	}
	cloudProfileReferenceKind := sets.New(v1beta1constants.CloudProfileReferenceKindCloudProfile, v1beta1constants.CloudProfileReferenceKindNamespacedCloudProfile)
	if !cloudProfileReferenceKind.Has(cloudProfileReference.Kind) {
		allErrs = append(allErrs, field.NotSupported(fldPath.Child("kind"), cloudProfileReference.Kind, sets.List(cloudProfileReferenceKind)))
	}
	return allErrs
}

// ValidateVerticalPodAutoscaler validates the given VerticalPodAutoscaler fields.
func ValidateVerticalPodAutoscaler(autoScaler core.VerticalPodAutoscaler, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if autoScaler.EvictAfterOOMThreshold != nil {
		allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.EvictAfterOOMThreshold, fldPath.Child("evictAfterOOMThreshold"))...)
	}
	if autoScaler.EvictionRateBurst != nil && *autoScaler.EvictionRateBurst < 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("evictionRateBurst"), *autoScaler.EvictionRateBurst, "must be non-negative"))
	}
	if fraction := autoScaler.EvictionTolerance; fraction != nil {
		allErrs = append(allErrs, validateFraction(*fraction, fldPath.Child("evictionTolerance"))...)
	}
	if fraction := autoScaler.RecommendationMarginFraction; fraction != nil {
		allErrs = append(allErrs, validateFraction(*fraction, fldPath.Child("recommendationMarginFraction"))...)
	}
	if autoScaler.UpdaterInterval != nil {
		allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.UpdaterInterval, fldPath.Child("updaterInterval"))...)
	}
	if autoScaler.RecommenderInterval != nil {
		allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.RecommenderInterval, fldPath.Child("recommenderInterval"))...)
	}
	if percentile := autoScaler.TargetCPUPercentile; percentile != nil {
		allErrs = append(allErrs, validatePercentile(*percentile, fldPath.Child("targetCPUPercentile"))...)
	}
	if percentile := autoScaler.RecommendationLowerBoundCPUPercentile; percentile != nil {
		allErrs = append(allErrs, validatePercentile(*percentile, fldPath.Child("recommendationLowerBoundCPUPercentile"))...)
	}
	if percentile := autoScaler.RecommendationUpperBoundCPUPercentile; percentile != nil {
		allErrs = append(allErrs, validatePercentile(*percentile, fldPath.Child("recommendationUpperBoundCPUPercentile"))...)
	}
	if percentile := autoScaler.TargetMemoryPercentile; percentile != nil {
		allErrs = append(allErrs, validatePercentile(*percentile, fldPath.Child("targetMemoryPercentile"))...)
	}
	if percentile := autoScaler.RecommendationLowerBoundMemoryPercentile; percentile != nil {
		allErrs = append(allErrs, validatePercentile(*percentile, fldPath.Child("recommendationLowerBoundMemoryPercentile"))...)
	}
	if percentile := autoScaler.RecommendationUpperBoundMemoryPercentile; percentile != nil {
		allErrs = append(allErrs, validatePercentile(*percentile, fldPath.Child("recommendationUpperBoundMemoryPercentile"))...)
	}
	if autoScaler.CPUHistogramDecayHalfLife != nil {
		allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.CPUHistogramDecayHalfLife, fldPath.Child("cpuHistogramDecayHalfLife"))...)
	}
	if autoScaler.MemoryHistogramDecayHalfLife != nil {
		allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.MemoryHistogramDecayHalfLife, fldPath.Child("memoryHistogramDecayHalfLife"))...)
	}
	if autoScaler.MemoryAggregationInterval != nil {
		allErrs = append(allErrs, ValidatePositiveDuration(autoScaler.MemoryAggregationInterval, fldPath.Child("memoryAggregationInterval"))...)
	}
	if count := autoScaler.MemoryAggregationIntervalCount; count != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(*count, fldPath.Child("memoryAggregationIntervalCount"))...)
	}
	allErrs = append(allErrs, featuresvalidation.ValidateVpaFeatureGates(autoScaler.FeatureGates, fldPath.Child("featureGates"))...)
	allErrs = append(allErrs, ValidateVerticalPodAutoscalerMaxAllowed(autoScaler.MaxAllowed, fldPath)...)

	if workerCount := autoScaler.RecommenderUpdateWorkerCount; workerCount != nil && *workerCount <= 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("recommenderUpdateWorkerCount"), *workerCount, "must be greater than 0"))
	}
	return allErrs
}

// ValidateVerticalPodAutoscalerMaxAllowed validates the given VerticalPodAutoscaler's MaxAllowed field.
func ValidateVerticalPodAutoscalerMaxAllowed(maxAllowed corev1.ResourceList, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	allowedResources := sets.New(corev1.ResourceCPU, corev1.ResourceMemory)
	for resource, quantity := range maxAllowed {
		resourcePath := fldPath.Child("maxAllowed", resource.String())
		if !allowedResources.Has(resource) {
			allErrs = append(allErrs, field.NotSupported(resourcePath, resource, sets.List(allowedResources)))
		}

		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue(resource.String(), quantity, resourcePath)...)
		allErrs = append(allErrs, validateResourceQuantityResolution(resource, quantity, resourcePath)...)
	}

	return allErrs
}

func validateFraction(fraction float64, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	if fraction < 0.0 || fraction >= 1.0 {
		allErrs = append(allErrs, field.Invalid(fldPath, fraction, "fraction value must be in the range [0, 1)"))
	}

	return allErrs
}

func validatePercentile(percentile float64, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	if percentile < 0.0 || percentile > 1.0 {
		allErrs = append(allErrs, field.Invalid(fldPath, percentile, "percentile value must be in the range [0, 1]"))
	}

	return allErrs
}

func validateHibernationUpdate(newShoot, oldShoot *core.Shoot) field.ErrorList {
	var (
		allErrs                     = field.ErrorList{}
		fldPath                     = field.NewPath("spec", "hibernation", "enabled")
		hibernationEnabledInOld     = oldShoot.Spec.Hibernation != nil && ptr.Deref(oldShoot.Spec.Hibernation.Enabled, false)
		hibernationEnabledInNew     = newShoot.Spec.Hibernation != nil && ptr.Deref(newShoot.Spec.Hibernation.Enabled, false)
		encryptedResourcesInOldSpec = sets.New[schema.GroupResource]()
		encryptedResourcesInStatus  = sets.New[schema.GroupResource]()
	)

	if oldShoot.Spec.Kubernetes.KubeAPIServer != nil && oldShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig != nil {
		for _, r := range oldShoot.Spec.Kubernetes.KubeAPIServer.EncryptionConfig.Resources {
			encryptedResourcesInOldSpec.Insert(schema.ParseGroupResource(r))
		}
	}

	if oldShoot.Status.Credentials != nil && oldShoot.Status.Credentials.EncryptionAtRest != nil {
		for _, er := range oldShoot.Status.Credentials.EncryptionAtRest.Resources {
			encryptedResourcesInStatus.Insert(schema.ParseGroupResource(er))
		}
	}

	if !hibernationEnabledInOld && hibernationEnabledInNew {
		if newShoot.Status.Credentials != nil && newShoot.Status.Credentials.Rotation != nil && newShoot.Status.Credentials.Rotation.ETCDEncryptionKey != nil {
			if etcdEncryptionKeyRotation := newShoot.Status.Credentials.Rotation.ETCDEncryptionKey; etcdEncryptionKeyRotation.Phase == core.RotationPreparing || etcdEncryptionKeyRotation.Phase == core.RotationCompleting {
				allErrs = append(allErrs, field.Forbidden(fldPath, fmt.Sprintf("shoot cannot be hibernated when .status.credentials.rotation.etcdEncryptionKey.phase is %q", string(etcdEncryptionKeyRotation.Phase))))
			}
		}
		if newShoot.Status.Credentials != nil && newShoot.Status.Credentials.Rotation != nil && newShoot.Status.Credentials.Rotation.ServiceAccountKey != nil {
			if serviceAccountKeyRotation := newShoot.Status.Credentials.Rotation.ServiceAccountKey; sets.New(core.RotationPreparing, core.RotationPreparingWithoutWorkersRollout, core.RotationCompleting).Has(serviceAccountKeyRotation.Phase) {
				allErrs = append(allErrs, field.Forbidden(fldPath, fmt.Sprintf("shoot cannot be hibernated when .status.credentials.rotation.serviceAccountKey.phase is %q", string(serviceAccountKeyRotation.Phase))))
			}
		}

		if !encryptedResourcesInOldSpec.Equal(encryptedResourcesInStatus) {
			allErrs = append(allErrs, field.Forbidden(fldPath, "shoot cannot be hibernated when spec.kubernetes.kubeAPIServer.encryptionConfig.resources and status.credentials.encryptionAtRest.resources are not equal"))
		}
	}

	return allErrs
}

// ValidateKubeAPIServer validates KubeAPIServerConfig.
func ValidateKubeAPIServer(kubeAPIServer *core.KubeAPIServerConfig, kubernetesVersion string, opts KubeAPIServerValidationOptions, workerless bool, defaultEncryptedResources []schema.GroupResource, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if kubeAPIServer == nil {
		return allErrs
	}

	if kubeAPIServer.EnableAnonymousAuthentication != nil && versionutils.ConstraintK8sGreaterEqual135.CheckVersion(kubernetesVersion) {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("enableAnonymousAuthentication"), "for Kubernetes versions >= 1.35, enableAnonymousAuthentication field is no longer supported"))
	}

	allErrs = append(allErrs, admissionpluginsvalidation.ValidateAdmissionPlugins(kubeAPIServer.AdmissionPlugins, kubernetesVersion, fldPath.Child("admissionPlugins"))...)
	allErrs = append(allErrs, apigroupsvalidation.ValidateAPIGroupVersions(kubeAPIServer.RuntimeConfig, kubernetesVersion, workerless, fldPath.Child("runtimeConfig"))...)

	if auditConfig := kubeAPIServer.AuditConfig; auditConfig != nil {
		auditPath := fldPath.Child("auditConfig")
		if auditPolicy := auditConfig.AuditPolicy; auditPolicy != nil && auditConfig.AuditPolicy.ConfigMapRef != nil {
			allErrs = append(allErrs, ValidateAuditPolicyConfigMapReference(auditPolicy.ConfigMapRef, auditPath.Child("auditPolicy", "configMapRef"))...)
		}
	}

	if structuredAuthentication := kubeAPIServer.StructuredAuthentication; structuredAuthentication != nil {
		structAuthPath := fldPath.Child("structuredAuthentication")
		if value, ok := kubeAPIServer.FeatureGates["StructuredAuthenticationConfiguration"]; ok && !value {
			allErrs = append(allErrs, field.Forbidden(structAuthPath, "requires feature gate StructuredAuthenticationConfiguration to be enabled"))
		}
		if len(structuredAuthentication.ConfigMapName) == 0 {
			allErrs = append(allErrs, field.Forbidden(structAuthPath.Child("configMapName"), "must provide a name"))
		}
	}

	if structuredAuthorization := kubeAPIServer.StructuredAuthorization; structuredAuthorization != nil {
		structAuthPath := fldPath.Child("structuredAuthorization")
		if len(structuredAuthorization.ConfigMapName) == 0 {
			allErrs = append(allErrs, field.Forbidden(structAuthPath.Child("configMapName"), "must provide a name"))
		}
		if structuredAuthorization.ConfigMapName != "" && len(structuredAuthorization.Kubeconfigs) == 0 {
			allErrs = append(allErrs, field.Required(structAuthPath.Child("kubeconfigs"), "must provide kubeconfig secret references if an authorization config is configured"))
		}
	}

	allErrs = append(allErrs, ValidateWatchCacheSizes(kubeAPIServer.WatchCacheSizes, kubernetesVersion, fldPath.Child("watchCacheSizes"))...)

	allErrs = append(allErrs, ValidateAPIServerLogging(kubeAPIServer.Logging, fldPath.Child("logging"))...)

	if defaultNotReadyTolerationSeconds := kubeAPIServer.DefaultNotReadyTolerationSeconds; defaultNotReadyTolerationSeconds != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(*defaultNotReadyTolerationSeconds, fldPath.Child("defaultNotReadyTolerationSeconds"))...)
	}
	if defaultUnreachableTolerationSeconds := kubeAPIServer.DefaultUnreachableTolerationSeconds; defaultUnreachableTolerationSeconds != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(*defaultUnreachableTolerationSeconds, fldPath.Child("defaultUnreachableTolerationSeconds"))...)
	}

	allErrs = append(allErrs, validateEncryptionConfig(kubeAPIServer.EncryptionConfig, defaultEncryptedResources, opts.ETCDEncryptionConfigValidationOptions, fldPath)...)

	allErrs = append(allErrs, ValidateAPIServerRequests(kubeAPIServer.Requests, fldPath.Child("requests"))...)

	if kubeAPIServer.ServiceAccountConfig != nil {
		if kubeAPIServer.ServiceAccountConfig.MaxTokenExpiration != nil {
			if kubeAPIServer.ServiceAccountConfig.MaxTokenExpiration.Duration < 0 {
				allErrs = append(allErrs, field.Invalid(fldPath.Child("serviceAccountConfig", "maxTokenExpiration"), *kubeAPIServer.ServiceAccountConfig.MaxTokenExpiration, "can not be negative"))
			}

			if duration := kubeAPIServer.ServiceAccountConfig.MaxTokenExpiration.Duration; duration > 0 && duration < 720*time.Hour {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("serviceAccountConfig", "maxTokenExpiration"), "must be at least 720h (30d)"))
			}

			if duration := kubeAPIServer.ServiceAccountConfig.MaxTokenExpiration.Duration; duration > 2160*time.Hour {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("serviceAccountConfig", "maxTokenExpiration"), "must be at most 2160h (90d)"))
			}
		}

		if kubeAPIServer.ServiceAccountConfig.Issuer != nil {
			allErrs = append(allErrs, ValidateOIDCIssuerURL(*kubeAPIServer.ServiceAccountConfig.Issuer, fldPath.Child("serviceAccountConfig", "issuer"))...)
		}
		if len(kubeAPIServer.ServiceAccountConfig.AcceptedIssuers) > 0 && !opts.AllowInvalidAcceptedIssuers {
			issuers := sets.New[string]()
			if kubeAPIServer.ServiceAccountConfig.Issuer != nil {
				issuers.Insert(*kubeAPIServer.ServiceAccountConfig.Issuer)
			}
			for i, acceptedIssuer := range kubeAPIServer.ServiceAccountConfig.AcceptedIssuers {
				path := fldPath.Child("serviceAccountConfig", "acceptedIssuers").Index(i)
				allErrs = append(allErrs, ValidateOIDCIssuerURL(acceptedIssuer, path)...)
				if issuers.Has(acceptedIssuer) {
					if issuer := kubeAPIServer.ServiceAccountConfig.Issuer; issuer != nil && *issuer == acceptedIssuer {
						allErrs = append(allErrs, field.Invalid(path, acceptedIssuer, fmt.Sprintf("acceptedIssuers cannot contains the issuer field value: %s", acceptedIssuer)))
					} else {
						allErrs = append(allErrs, field.Duplicate(path, acceptedIssuer))
					}
				} else {
					issuers.Insert(acceptedIssuer)
				}
			}
		}
	}

	if kubeAPIServer.EventTTL != nil {
		if kubeAPIServer.EventTTL.Duration < 0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("eventTTL"), *kubeAPIServer.EventTTL, "can not be negative"))
		}
		if kubeAPIServer.EventTTL.Duration > time.Hour*24 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("eventTTL"), *kubeAPIServer.EventTTL, "can not be longer than 24h"))
		}
	}

	if kubeAPIServer.TLSMinVersion != nil {
		validTLSVersions := sets.New("VersionTLS12", "VersionTLS13")
		if !validTLSVersions.Has(*kubeAPIServer.TLSMinVersion) {
			allErrs = append(allErrs, field.NotSupported(fldPath.Child("tlsMinVersion"), *kubeAPIServer.TLSMinVersion, sets.List(validTLSVersions)))
		}
	}

	allErrs = append(allErrs, ValidateControlPlaneAutoscaling(
		kubeAPIServer.Autoscaling,
		corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("20m"),
			corev1.ResourceMemory: resource.MustParse("200M"),
		},
		fldPath.Child("autoscaling"))...,
	)

	allErrs = append(allErrs, featuresvalidation.ValidateFeatureGates(kubeAPIServer.FeatureGates, kubernetesVersion, fldPath.Child("featureGates"))...)

	allErrs = append(allErrs, validateAPIAudiences(kubeAPIServer.APIAudiences, fldPath.Child("apiAudiences"))...)

	return allErrs
}

// ValidateOIDCIssuerURL validates if the given issuerURL follow the expected format.
func ValidateOIDCIssuerURL(issuerURL string, issuerFldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	issuer, err := url.Parse(issuerURL)
	if err != nil || (issuer != nil && len(issuer.Host) == 0) {
		allErrs = append(allErrs, field.Invalid(issuerFldPath, issuerURL, "must be a valid URL and have https scheme"))
	}
	if issuer != nil && issuer.Fragment != "" {
		allErrs = append(allErrs, field.Invalid(issuerFldPath, issuerURL, "must not contain a fragment"))
	}
	if issuer != nil && issuer.User != nil {
		allErrs = append(allErrs, field.Invalid(issuerFldPath, issuerURL, "must not contain a username or password"))
	}
	if issuer != nil && len(issuer.RawQuery) > 0 {
		allErrs = append(allErrs, field.Invalid(issuerFldPath, issuerURL, "must not contain a query"))
	}
	if issuer != nil && issuer.Scheme != "https" {
		allErrs = append(allErrs, field.Invalid(issuerFldPath, issuerURL, "must have https scheme"))
	}

	return allErrs
}

// ValidateKubeControllerManager validates KubeControllerManagerConfig.
func ValidateKubeControllerManager(kcm *core.KubeControllerManagerConfig, networking *core.Networking, kubernetesVersion string, workerless bool, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if kcm == nil {
		return nil
	}

	if !workerless {
		// Check if both fields are set for single-stack clusters (forbidden to avoid confusion)
		if kcm.NodeCIDRMaskSize != nil && kcm.NodeCIDRMaskSizeIPv6 != nil && networking != nil {
			if core.IsIPv6SingleStack(networking.IPFamilies) {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("nodeCIDRMaskSize"), "only one of nodeCIDRMaskSize or nodeCIDRMaskSizeIPv6 can be set for single-stack clusters"))
			}
		}

		if maskSize := kcm.NodeCIDRMaskSize; maskSize != nil && networking != nil {
			if core.IsIPv6SingleStack(networking.IPFamilies) {
				if *maskSize < 64 || *maskSize > 124 {
					allErrs = append(allErrs, field.Invalid(fldPath.Child("nodeCIDRMaskSize"), *maskSize, "nodeCIDRMaskSize must be between 64 and 124 for IPv6 single-stack clusters"))
				}
			} else if core.IsIPv4SingleStack(networking.IPFamilies) {
				if *maskSize < 16 || *maskSize > 28 {
					allErrs = append(allErrs, field.Invalid(fldPath.Child("nodeCIDRMaskSize"), *maskSize, "nodeCIDRMaskSize must be between 16 and 28"))
				}
			}
		}

		if maskSize := kcm.NodeCIDRMaskSizeIPv6; maskSize != nil && networking != nil {
			if core.IsIPv4SingleStack(networking.IPFamilies) {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("nodeCIDRMaskSizeIPv6"), "nodeCIDRMaskSizeIPv6 cannot be set for IPv4 single-stack clusters"))
			} else if *maskSize < 64 || *maskSize > 124 {
				allErrs = append(allErrs, field.Invalid(fldPath.Child("nodeCIDRMaskSizeIPv6"), *maskSize, "nodeCIDRMaskSizeIPv6 must be between 64 and 124"))
			}
		}

		if nodeMonitorGracePeriod := kcm.NodeMonitorGracePeriod; nodeMonitorGracePeriod != nil && nodeMonitorGracePeriod.Duration <= 0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("nodeMonitorGracePeriod"), nodeMonitorGracePeriod.Duration, "nodeMonitorGracePeriod must be larger than 0"))
		}

		if hpa := kcm.HorizontalPodAutoscalerConfig; hpa != nil {
			hpaPath := fldPath.Child("horizontalPodAutoscaler")

			if hpa.SyncPeriod != nil && hpa.SyncPeriod.Duration < 1*time.Second {
				allErrs = append(allErrs, field.Invalid(hpaPath.Child("syncPeriod"), *hpa.SyncPeriod, "syncPeriod must not be less than a second"))
			}
			if hpa.Tolerance != nil && *hpa.Tolerance <= 0 {
				allErrs = append(allErrs, field.Invalid(hpaPath.Child("tolerance"), *hpa.Tolerance, "tolerance of must be greater than 0"))
			}
			if hpa.DownscaleStabilization != nil && hpa.DownscaleStabilization.Duration < 1*time.Second {
				allErrs = append(allErrs, field.Invalid(hpaPath.Child("downscaleStabilization"), *hpa.DownscaleStabilization, "downScale stabilization must not be less than a second"))
			}
			if hpa.InitialReadinessDelay != nil && hpa.InitialReadinessDelay.Duration <= 0 {
				allErrs = append(allErrs, field.Invalid(hpaPath.Child("initialReadinessDelay"), *hpa.InitialReadinessDelay, "initial readiness delay must be greater than 0"))
			}
			if hpa.CPUInitializationPeriod != nil && hpa.CPUInitializationPeriod.Duration < 1*time.Second {
				allErrs = append(allErrs, field.Invalid(hpaPath.Child("cpuInitializationPeriod"), *hpa.CPUInitializationPeriod, "cpu initialization period must not be less than a second"))
			}
		}
	} else {
		if kcm.NodeCIDRMaskSize != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("nodeCIDRMaskSize"), workerlessErrorMsg))
		}
		if kcm.NodeCIDRMaskSizeIPv6 != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("nodeCIDRMaskSizeIPv6"), workerlessErrorMsg))
		}
		if kcm.HorizontalPodAutoscalerConfig != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("horizontalPodAutoscaler"), workerlessErrorMsg))
		}
		if kcm.NodeMonitorGracePeriod != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("nodeMonitorGracePeriod"), workerlessErrorMsg))
		}
	}

	allErrs = append(allErrs, featuresvalidation.ValidateFeatureGates(kcm.FeatureGates, kubernetesVersion, fldPath.Child("featureGates"))...)

	return allErrs
}

func validateAPIAudiences(audiences []string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	audienceSet := sets.New[string]()

	for i, audience := range audiences {
		idxPath := fldPath.Index(i)

		if audienceSet.Has(audience) {
			allErrs = append(allErrs, field.Duplicate(idxPath, audience))
		}
		if strings.Contains(audience, ",") {
			allErrs = append(allErrs, field.Invalid(idxPath, audience, "audience must not contain commas"))
		}

		audienceSet.Insert(audience)
	}
	return allErrs
}

func validateKubeScheduler(ks *core.KubeSchedulerConfig, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	if ks != nil {
		profile := ks.Profile
		if profile != nil {
			if !availableSchedulingProfiles.Has(string(*profile)) {
				allErrs = append(allErrs, field.NotSupported(fldPath.Child("profile"), *profile, sets.List(availableSchedulingProfiles)))
			}
		}

		allErrs = append(allErrs, validateKubeMaxPDVols(ks.KubeMaxPDVols, kubernetesVersion, fldPath.Child("kubeMaxPDVols"))...)
		allErrs = append(allErrs, featuresvalidation.ValidateFeatureGates(ks.FeatureGates, kubernetesVersion, fldPath.Child("featureGates"))...)
	}

	return allErrs
}

func validateKubeMaxPDVols(kubeMaxPDVols *string, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if kubeMaxPDVols == nil {
		return allErrs
	}

	if versionutils.ConstraintK8sGreaterEqual135.CheckVersion(kubernetesVersion) {
		allErrs = append(allErrs, field.Forbidden(fldPath, "for Kubernetes version >= 1.35, kubeMaxPDVols field is no longer supported"))
	} else {
		num, err := strconv.Atoi(*kubeMaxPDVols)
		if err != nil {
			allErrs = append(allErrs, field.Invalid(fldPath, *kubeMaxPDVols, fmt.Sprintf("conversion error: %v", err)))
		} else if num < 1 {
			allErrs = append(allErrs, field.Invalid(fldPath, *kubeMaxPDVols, "must be positive"))
		}
	}

	return allErrs
}

func validateKubeProxy(kp *core.KubeProxyConfig, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	if kp != nil {
		if kp.Mode == nil {
			allErrs = append(allErrs, field.Required(fldPath.Child("mode"), "must be set when .spec.kubernetes.kubeProxy is set"))
		} else if mode := *kp.Mode; !availableProxyModes.Has(string(mode)) {
			allErrs = append(allErrs, field.NotSupported(fldPath.Child("mode"), mode, sets.List(availableProxyModes)))
		} else if *kp.Mode == core.ProxyModeNFTables {
			if value, ok := kp.FeatureGates["NFTablesProxyMode"]; ok && !value {
				allErrs = append(allErrs, field.Invalid(fldPath.Child("mode"), mode, "NFTables mode cannot be used when feature gate NFTablesProxyMode is explicitly set to false"))
			}
		}
		allErrs = append(allErrs, featuresvalidation.ValidateFeatureGates(kp.FeatureGates, kubernetesVersion, fldPath.Child("featureGates"))...)
	}
	return allErrs
}

func validateMonitoring(monitoring *core.Monitoring, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	if monitoring != nil && monitoring.Alerting != nil {
		allErrs = append(allErrs, validateAlerting(monitoring.Alerting, fldPath.Child("alerting"))...)
	}
	return allErrs
}

func validateAlerting(alerting *core.Alerting, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	emails := sets.New[string]()
	for i, email := range alerting.EmailReceivers {
		if !utils.TestEmail(email) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("emailReceivers").Index(i), email, "must provide a valid email"))
		}

		if emails.Has(email) {
			allErrs = append(allErrs, field.Duplicate(fldPath.Child("emailReceivers").Index(i), email))
		} else {
			emails.Insert(email)
		}
	}
	return allErrs
}

func validateMaintenance(maintenance *core.Maintenance, fldPath *field.Path, workerless bool) field.ErrorList {
	allErrs := field.ErrorList{}

	if maintenance == nil {
		return allErrs
	}

	if maintenance.AutoUpdate != nil {
		if workerless && maintenance.AutoUpdate.MachineImageVersion != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("autoUpdate", "machineImageVersion"), workerlessErrorMsg))
		}
	}

	if maintenance.AutoRotation != nil && maintenance.AutoRotation.Credentials != nil {
		credentials := maintenance.AutoRotation.Credentials
		credentialsPath := fldPath.Child("autoRotation", "credentials")

		if credentials.Observability != nil {
			allErrs = append(allErrs, validateCredentialAutoRotationPeriod(credentials.Observability.RotationPeriod, credentialsPath.Child("observability"))...)
		}
		if credentials.SSHKeypair != nil {
			sshKeypairPath := credentialsPath.Child("sshKeypair")
			if workerless {
				allErrs = append(allErrs, field.Forbidden(sshKeypairPath, workerlessErrorMsg))
			} else {
				allErrs = append(allErrs, validateCredentialAutoRotationPeriod(credentials.SSHKeypair.RotationPeriod, sshKeypairPath)...)
			}
		}
		if credentials.ETCDEncryptionKey != nil {
			allErrs = append(allErrs, validateCredentialAutoRotationPeriod(credentials.ETCDEncryptionKey.RotationPeriod, credentialsPath.Child("etcdEncryptionKey"))...)
		}
	}

	if maintenance.TimeWindow != nil {
		maintenanceTimeWindow, err := timewindow.ParseMaintenanceTimeWindow(maintenance.TimeWindow.Begin, maintenance.TimeWindow.End)
		if err != nil {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("timeWindow", "begin/end"), maintenance.TimeWindow, err.Error()))
		} else {
			duration := maintenanceTimeWindow.Duration()
			if duration > core.MaintenanceTimeWindowDurationMaximum {
				allErrs = append(allErrs, field.Invalid(fldPath.Child("timeWindow"), duration, fmt.Sprintf("time window must not be greater than %s", core.MaintenanceTimeWindowDurationMaximum)))
				return allErrs
			}
			if duration < core.MaintenanceTimeWindowDurationMinimum {
				allErrs = append(allErrs, field.Invalid(fldPath.Child("timeWindow"), duration, fmt.Sprintf("time window must not be smaller than %s", core.MaintenanceTimeWindowDurationMinimum)))
				return allErrs
			}
		}
	}

	return allErrs
}

func validateProvider(shootNamespace string, provider core.Provider, kubernetes core.Kubernetes, networking *core.Networking, workerless, hasManagedInfrastructure bool, opts ProviderValidationOptions, fldPath *field.Path, inTemplate bool) field.ErrorList {
	var (
		allErrs = field.ErrorList{}
		maxPod  int32
	)

	if len(provider.Type) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("type"), "must specify a provider type"))
	} else {
		allErrs = append(allErrs, validateDNS1123Label(provider.Type, fldPath.Child("type"))...)
	}

	if workerless {
		if provider.InfrastructureConfig != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("infrastructureConfig"), workerlessErrorMsg))
		}
		if provider.ControlPlaneConfig != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("controlPlaneConfig"), workerlessErrorMsg))
		}
		if provider.WorkersSettings != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("workersSettings"), workerlessErrorMsg))
		}
	} else {
		if kubernetes.Kubelet != nil && kubernetes.Kubelet.MaxPods != nil {
			maxPod = *kubernetes.Kubelet.MaxPods
		}

		if !opts.AllowInvalidWorkerPoolsCount && len(provider.Workers) > MaxWorkerPoolsCount {
			allErrs = append(allErrs, field.TooMany(fldPath.Child("workers"), len(provider.Workers), MaxWorkerPoolsCount))
		}

		for i, worker := range provider.Workers {
			allErrs = append(allErrs, ValidateWorker(worker, kubernetes, shootNamespace, provider.Type, fldPath.Child("workers").Index(i), inTemplate, hasManagedInfrastructure)...)

			if worker.Kubernetes != nil && worker.Kubernetes.Kubelet != nil && worker.Kubernetes.Kubelet.MaxPods != nil && *worker.Kubernetes.Kubelet.MaxPods > maxPod {
				maxPod = *worker.Kubernetes.Kubelet.MaxPods
			}
		}

		allErrs = append(allErrs, ValidateWorkers(provider.Workers, hasManagedInfrastructure, fldPath.Child("workers"))...)
		allErrs = append(allErrs, ValidateSystemComponentWorkers(provider.Workers, fldPath.Child("workers"))...)

		if provider.WorkersSettings != nil && provider.WorkersSettings.Sysctls != nil {
			allErrs = append(allErrs, ValidateSysctls(provider.WorkersSettings.Sysctls, fldPath.Child("workersSettings", "sysctls"))...)
		}
	}

	if kubernetes.KubeControllerManager != nil && kubernetes.KubeControllerManager.NodeCIDRMaskSize != nil && networking != nil {
		if maxPod == 0 {
			// default maxPod setting on kubelet
			maxPod = 110
		}
		allErrs = append(allErrs, ValidateNodeCIDRMaskWithMaxPod(maxPod, *kubernetes.KubeControllerManager.NodeCIDRMaskSize, *networking)...)
	}

	return allErrs
}

const (
	// MaxWorkerPoolsCount is a constant for the maximum number of worker pools of a Shoot.
	// See https://github.com/gardener/gardener/issues/16107 for the rationale behind this limit.
	MaxWorkerPoolsCount = 300

	// maxWorkerNameLength is a constant for the maximum length for worker name.
	maxWorkerNameLength = 15

	// maxVolumeNameLength is a constant for the maximum length for data volume name.
	maxVolumeNameLength = 15
)

// volumeSizeRegex is used for volume size validation.
var volumeSizeRegex = regexp.MustCompile(`^(\d)+Gi$`)

// ValidateWorker validates the worker object.
func ValidateWorker(worker core.Worker, kubernetes core.Kubernetes, shootNamespace, shootProviderType string, fldPath *field.Path, inTemplate, hasManagedInfrastructure bool) field.ErrorList {
	kubernetesVersion := kubernetes.Version
	allErrs := field.ErrorList{}

	allErrs = append(allErrs, validateDNS1123Label(worker.Name, fldPath.Child("name"))...)
	if len(worker.Name) > maxWorkerNameLength {
		allErrs = append(allErrs, field.TooLong(fldPath.Child("name"), worker.Name, maxWorkerNameLength))
	}
	if len(worker.Machine.Type) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("machine", "type"), "must specify a machine type"))
	}
	if inTemplate {
		if worker.Machine.Image != nil {
			if len(worker.Machine.Image.Name) == 0 {
				allErrs = append(allErrs, field.Required(fldPath.Child("machine", "image", "name"), "must specify a machine image name"))
			}
		}
	} else {
		if worker.Machine.Image == nil {
			allErrs = append(allErrs, field.Required(fldPath.Child("machine", "image"), "must specify a machine image"))
		} else {
			if len(worker.Machine.Image.Name) == 0 {
				allErrs = append(allErrs, field.Required(fldPath.Child("machine", "image", "name"), "must specify a machine image name"))
			}
			if hasManagedInfrastructure && len(worker.Machine.Image.Version) == 0 {
				allErrs = append(allErrs, field.Required(fldPath.Child("machine", "image", "version"), "must specify a machine image version"))
			}
		}
	}
	if worker.Minimum < 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("minimum"), worker.Minimum, "minimum value must not be negative"))
	}
	if worker.Maximum < 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("maximum"), worker.Maximum, "maximum value must not be negative"))
	}
	if worker.Maximum < worker.Minimum {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("maximum"), "maximum value must not be less than minimum value"))
	}

	allErrs = append(allErrs, ValidatePositiveIntOrPercent(worker.MaxSurge, fldPath.Child("maxSurge"))...)
	allErrs = append(allErrs, ValidatePositiveIntOrPercent(worker.MaxUnavailable, fldPath.Child("maxUnavailable"))...)
	allErrs = append(allErrs, IsNotMoreThan100Percent(worker.MaxUnavailable, fldPath.Child("maxUnavailable"))...)

	if ptr.Deref(worker.UpdateStrategy, "") == core.ManualInPlaceUpdate {
		if worker.MaxSurge != nil {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("maxSurge"), worker.MaxSurge, "should not be set when `updateStrategy` is `ManualInPlaceUpdate`"))
		}
		if worker.MaxUnavailable != nil {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("maxUnavailable"), worker.MaxUnavailable, "should not be set when `updateStrategy` is `ManualInPlaceUpdate`"))
		}
	}

	if (worker.MaxUnavailable == nil || getIntOrPercentValue(*worker.MaxUnavailable) == 0) && (worker.MaxSurge == nil || getIntOrPercentValue(*worker.MaxSurge) == 0) && ptr.Deref(worker.UpdateStrategy, "") != core.ManualInPlaceUpdate {
		// Both MaxSurge and MaxUnavailable cannot be zero.
		allErrs = append(allErrs, field.Invalid(fldPath.Child("maxUnavailable"), worker.MaxUnavailable, "may not be 0 when `maxSurge` is 0"))
	}

	allErrs = append(allErrs, metav1validation.ValidateLabels(worker.Labels, fldPath.Child("labels"))...)
	allErrs = append(allErrs, apivalidation.ValidateAnnotations(worker.Annotations, fldPath.Child("annotations"))...)
	if len(worker.Taints) > 0 {
		allErrs = append(allErrs, validateTaints(worker.Taints, fldPath.Child("taints"))...)
	}
	if worker.Kubernetes != nil {
		if worker.Kubernetes.Version != nil {
			workerGroupKubernetesVersion := *worker.Kubernetes.Version
			allErrs = append(allErrs, validateWorkerGroupAndControlPlaneKubernetesVersion(kubernetesVersion, workerGroupKubernetesVersion, fldPath.Child("kubernetes", "version"))...)
			kubernetesVersion = workerGroupKubernetesVersion
		}

		if worker.Kubernetes.Kubelet != nil {
			allErrs = append(allErrs, ValidateKubeletConfig(*worker.Kubernetes.Kubelet, kubernetesVersion, fldPath.Child("kubernetes", "kubelet"))...)
		} else if kubernetes.Kubelet != nil {
			allErrs = append(allErrs, ValidateKubeletConfig(*kubernetes.Kubelet, kubernetesVersion, fldPath.Child("kubernetes", "kubelet"))...)
		}
	}

	if worker.CABundle != nil {
		if _, err := utils.DecodeCertificate([]byte(*worker.CABundle)); err != nil {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("caBundle"), *worker.CABundle, "caBundle is not a valid PEM-encoded certificate"))
		}
	}

	if worker.Volume != nil {
		if worker.Volume.Name != nil {
			allErrs = append(allErrs, validateVolumeName(*worker.Volume.Name, fldPath.Child("volume", "name"))...)
		}
		if !volumeSizeRegex.MatchString(worker.Volume.VolumeSize) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("volume", "size"), worker.Volume.VolumeSize, fmt.Sprintf("volume size must match the regex %s", volumeSizeRegex)))
		}
	}

	if worker.DataVolumes != nil {
		volumeNames := make(map[string]int)
		if len(worker.DataVolumes) > 0 && worker.Volume == nil {
			allErrs = append(allErrs, field.Required(fldPath.Child("volume"), "a worker volume must be defined if data volumes are defined"))
		}
		for idx, volume := range worker.DataVolumes {
			idxPath := fldPath.Child("dataVolumes").Index(idx)
			allErrs = append(allErrs, validateVolumeName(volume.Name, idxPath.Child("name"))...)
			if _, keyExist := volumeNames[volume.Name]; keyExist {
				volumeNames[volume.Name]++
				allErrs = append(allErrs, field.Duplicate(idxPath.Child("name"), volume.Name))
			} else {
				volumeNames[volume.Name] = 1
			}
			if !volumeSizeRegex.MatchString(volume.VolumeSize) {
				allErrs = append(allErrs, field.Invalid(idxPath.Child("size"), volume.VolumeSize, fmt.Sprintf("data volume size must match the regex %s", volumeSizeRegex)))
			}
		}
	}

	if worker.KubeletDataVolumeName != nil {
		found := false
		for _, volume := range worker.DataVolumes {
			if volume.Name == *worker.KubeletDataVolumeName {
				found = true
			}
		}
		if !found {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("kubeletDataVolumeName"), worker.KubeletDataVolumeName, fmt.Sprintf("KubeletDataVolumeName refers to unrecognized data volume %s", *worker.KubeletDataVolumeName)))
		}
	}

	if worker.CRI != nil {
		allErrs = append(allErrs, ValidateCRI(worker.CRI, fldPath.Child("cri"))...)
	}

	if worker.Machine.Architecture != nil {
		allErrs = append(allErrs, ValidateArchitecture(worker.Machine.Architecture, fldPath.Child("machine", "architecture"))...)
	}

	if worker.ClusterAutoscaler != nil {
		allErrs = append(allErrs, ValidateClusterAutoscalerOptions(worker.ClusterAutoscaler, fldPath.Child("autoscaler"))...)
	}

	if worker.MachineControllerManagerSettings != nil {
		allErrs = append(allErrs, ValidateMachineControllerManagerSettingsOptions(worker.MachineControllerManagerSettings, worker.UpdateStrategy, worker.Maximum, helper.SystemComponentsAllowed(&worker), fldPath.Child("machineControllerManagerSettings"))...)
	}

	if worker.UpdateStrategy != nil {
		if !availableUpdateStrategies.Has(*worker.UpdateStrategy) {
			allErrs = append(allErrs, field.NotSupported(fldPath.Child("updateStrategy"), *worker.UpdateStrategy, sets.List(availableUpdateStrategies)))
		}
	}
	if worker.Priority != nil && *worker.Priority < -1 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("priority"), *worker.Priority, "can not be less than -1"))
	}

	if worker.ControlPlane != nil {
		allErrs = append(allErrs, ValidateWorkerControlPlane(worker.ControlPlane, shootNamespace, shootProviderType, fldPath.Child("controlPlane"))...)
	}

	if worker.Sysctls != nil {
		allErrs = append(allErrs, ValidateSysctls(worker.Sysctls, fldPath.Child("sysctls"))...)
	}

	return allErrs
}

func validateVolumeName(name string, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	if len(name) == 0 {
		allErrs = append(allErrs, field.Required(fldPath, "must specify a name"))
	} else {
		allErrs = append(allErrs, validateDNS1123Label(name, fldPath)...)
	}
	if len(name) > maxVolumeNameLength {
		allErrs = append(allErrs, field.TooLong(fldPath, name, maxVolumeNameLength))
	}
	return allErrs
}

// ValidateMachineControllerManagerSettingsOptions validates the machine controller manager setting options of worker pools
func ValidateMachineControllerManagerSettingsOptions(mcmOptions *core.MachineControllerManagerSettings, machineUpdateStrategy *core.MachineUpdateStrategy, maximum int32, systemComponentsAllowed bool, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	allErrs = append(allErrs, ValidatePositiveDuration(mcmOptions.MachineDrainTimeout, fldPath.Child("machineDrainTimeout"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(mcmOptions.MachineHealthTimeout, fldPath.Child("machineHealthTimeout"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(mcmOptions.MachineCreationTimeout, fldPath.Child("machineCreationTimeout"))...)

	if mcmOptions.MaxEvictRetries != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*mcmOptions.MaxEvictRetries), fldPath.Child("maxEvictRetries"))...)
	}

	if helper.IsUpdateStrategyInPlace(machineUpdateStrategy) {
		allErrs = append(allErrs, ValidatePositiveDuration(mcmOptions.MachineInPlaceUpdateTimeout, fldPath.Child("inPlaceUpdateTimeout"))...)
	} else {
		if mcmOptions.MachineInPlaceUpdateTimeout != nil {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("inPlaceUpdateTimeout"), "can only be set when the update strategy is `AutoInPlaceUpdate` or `ManualInPlaceUpdate`"))
		}
		if ptr.Deref(mcmOptions.DisableHealthTimeout, false) {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("disableHealthTimeout"), "can only be set to true when the update strategy is `AutoInPlaceUpdate` or `ManualInPlaceUpdate`"))
		}
	}

	allErrs = append(allErrs, ValidatePositiveDuration(mcmOptions.MachinePreserveTimeout, fldPath.Child("machinePreserveTimeout"))...)

	if mcmOptions.AutoPreserveFailedMachineMax != nil {
		autoPreserveFailedMachineMax := *mcmOptions.AutoPreserveFailedMachineMax
		if autoPreserveFailedMachineMax < 0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("autoPreserveFailedMachineMax"), autoPreserveFailedMachineMax, "must not be negative"))
		} else if systemComponentsAllowed && maximum > 0 && (autoPreserveFailedMachineMax > (maximum - 1)) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("autoPreserveFailedMachineMax"), autoPreserveFailedMachineMax, "must not be greater than maximum-1 value when system components are allowed, need at least one machine to run system components"))
		} else if autoPreserveFailedMachineMax > maximum {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("autoPreserveFailedMachineMax"), autoPreserveFailedMachineMax, "must not be greater than maximum value"))
		}
	}

	return allErrs
}

// ValidateClusterAutoscalerOptions validates the cluster autoscaler options of worker pools.
func ValidateClusterAutoscalerOptions(caOptions *core.ClusterAutoscalerOptions, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	if scaleDownUtilThreshold := caOptions.ScaleDownUtilizationThreshold; scaleDownUtilThreshold != nil {
		if *scaleDownUtilThreshold < 0.0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("scaleDownUtilizationThreshold"), *scaleDownUtilThreshold, "can not be negative"))
		}
		if *scaleDownUtilThreshold > 1.0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("scaleDownUtilizationThreshold"), *scaleDownUtilThreshold, "can not be greater than 1.0"))
		}
	}
	if scaleDownGpuUtilThreshold := caOptions.ScaleDownGpuUtilizationThreshold; scaleDownGpuUtilThreshold != nil {
		if *scaleDownGpuUtilThreshold < 0.0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("scaleDownGpuUtilizationThreshold"), *scaleDownGpuUtilThreshold, "can not be negative"))
		}
		if *scaleDownGpuUtilThreshold > 1.0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("scaleDownGpuUtilizationThreshold"), *scaleDownGpuUtilThreshold, "can not be greater than 1.0"))
		}
	}
	if scaleDownUnneededTime := caOptions.ScaleDownUnneededTime; scaleDownUnneededTime != nil && scaleDownUnneededTime.Duration < 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("scaleDownUnneededTime"), *scaleDownUnneededTime, "can not be negative"))
	}
	if scaleDownUnreadyTime := caOptions.ScaleDownUnreadyTime; scaleDownUnreadyTime != nil && scaleDownUnreadyTime.Duration < 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("scaleDownUnreadyTime"), *scaleDownUnreadyTime, "can not be negative"))
	}
	if maxNodeProvisionTime := caOptions.MaxNodeProvisionTime; maxNodeProvisionTime != nil && maxNodeProvisionTime.Duration < 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("maxNodeProvisionTime"), *maxNodeProvisionTime, "can not be negative"))
	}

	return allErrs
}

// PodPIDsLimitMinimum is a constant for the minimum value for the podPIDsLimit field.
const PodPIDsLimitMinimum int64 = 100

// ValidateKubeletConfig validates the KubeletConfig object.
func ValidateKubeletConfig(kubeletConfig core.KubeletConfig, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if kubeletConfig.CPUManagerPolicy != nil {
		// Ref: https://kubernetes.io/docs/tasks/administer-cluster/cpu-management-policies/#configuration
		supportedCPUManagerPolicies := sets.New("none", "static")
		if !supportedCPUManagerPolicies.Has(*kubeletConfig.CPUManagerPolicy) {
			allErrs = append(allErrs, field.NotSupported(fldPath.Child("cpuManagerPolicy"), *kubeletConfig.CPUManagerPolicy, sets.List(supportedCPUManagerPolicies)))
		}
	}

	if kubeletConfig.MaxPods != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*kubeletConfig.MaxPods), fldPath.Child("maxPods"))...)
	}
	if value := kubeletConfig.PodPIDsLimit; value != nil {
		if *value < PodPIDsLimitMinimum {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("podPIDsLimit"), *value, fmt.Sprintf("podPIDsLimit value must be at least %d", PodPIDsLimitMinimum)))
		}
	}
	if kubeletConfig.EvictionPressureTransitionPeriod != nil {
		allErrs = append(allErrs, ValidatePositiveDuration(kubeletConfig.EvictionPressureTransitionPeriod, fldPath.Child("evictionPressureTransitionPeriod"))...)
	}
	if kubeletConfig.EvictionMaxPodGracePeriod != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*kubeletConfig.EvictionMaxPodGracePeriod), fldPath.Child("evictionMaxPodGracePeriod"))...)
	}
	if kubeletConfig.EvictionHard != nil {
		allErrs = append(allErrs, validateKubeletConfigEviction(kubeletConfig.EvictionHard, fldPath.Child("evictionHard"))...)
	}
	if kubeletConfig.EvictionSoft != nil {
		allErrs = append(allErrs, validateKubeletConfigEviction(kubeletConfig.EvictionSoft, fldPath.Child("evictionSoft"))...)
	}
	if kubeletConfig.EvictionMinimumReclaim != nil {
		allErrs = append(allErrs, validateKubeletConfigEvictionMinimumReclaim(kubeletConfig.EvictionMinimumReclaim, fldPath.Child("evictionMinimumReclaim"))...)
	}
	if kubeletConfig.EvictionSoftGracePeriod != nil {
		allErrs = append(allErrs, validateKubeletConfigEvictionSoftGracePeriod(kubeletConfig.EvictionSoftGracePeriod, fldPath.Child("evictionSoftGracePeriod"))...)
	}
	if kubeletConfig.KubeReserved != nil {
		allErrs = append(allErrs, validateKubeletConfigReserved(kubeletConfig.KubeReserved, fldPath.Child("kubeReserved"))...)
	}
	if v := kubeletConfig.ImageMinimumGCAge; v != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(v.Seconds()), fldPath.Child("imageMinimumGCAge"))...)
	}
	if v := kubeletConfig.ImageMaximumGCAge; v != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(v.Seconds()), fldPath.Child("imageMaximumGCAge"))...)
	}
	if v := kubeletConfig.ImageGCHighThresholdPercent; v != nil && (*v < 0 || *v > 100) {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("imageGCHighThresholdPercent"), *v, "value must be in [0,100]"))
	}
	if v := kubeletConfig.ImageGCLowThresholdPercent; v != nil && (*v < 0 || *v > 100) {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("imageGCLowThresholdPercent"), *v, "value must be in [0,100]"))
	}
	if kubeletConfig.ImageGCHighThresholdPercent != nil && kubeletConfig.ImageGCLowThresholdPercent != nil && *kubeletConfig.ImageGCLowThresholdPercent >= *kubeletConfig.ImageGCHighThresholdPercent {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child("imageGCLowThresholdPercent"), "imageGCLowThresholdPercent must be less than imageGCHighThresholdPercent"))
	}
	allErrs = append(allErrs, featuresvalidation.ValidateFeatureGates(kubeletConfig.FeatureGates, kubernetesVersion, fldPath.Child("featureGates"))...)
	if v := kubeletConfig.RegistryPullQPS; v != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*v), fldPath.Child("registryPullQPS"))...)
	}
	if v := kubeletConfig.RegistryBurst; v != nil {
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(*v), fldPath.Child("registryBurst"))...)
	}
	if v := kubeletConfig.ContainerLogMaxFiles; v != nil {
		if *v < 2 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("containerLogMaxFiles"), *v, "value must be >= 2."))
		}
	}
	if v := kubeletConfig.ContainerLogMaxSize; v != nil {
		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue("containerLogMaxSize", *v, fldPath.Child("containerLogMaxSize"))...)
	}
	if v := kubeletConfig.StreamingConnectionIdleTimeout; v != nil {
		if v.Duration < time.Second*30 || time.Hour*4 < v.Duration {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("streamingConnectionIdleTimeout"), *v, "value must be between 30s and 4h"))
		}
	}

	if v := kubeletConfig.MemorySwap; v != nil {
		path := fldPath.Child("memorySwap")

		if ptr.Deref(kubeletConfig.FailSwapOn, false) {
			allErrs = append(allErrs, field.Forbidden(path, "configuring swap behaviour is not available when the kubelet is configured with 'FailSwapOn=true'"))
		}

		if v.SwapBehavior != nil {
			if featureGateEnabled, ok := kubeletConfig.FeatureGates["NodeSwap"]; !ok || (!featureGateEnabled) {
				allErrs = append(allErrs, field.Forbidden(path, "configuring swap behaviour is not available when kubelet's 'NodeSwap' feature gate is not set"))
			}

			supportedSwapBehaviors := []core.SwapBehavior{core.NoSwap, core.LimitedSwap}
			if !slices.Contains(supportedSwapBehaviors, *v.SwapBehavior) {
				allErrs = append(allErrs, field.NotSupported(path.Child("swapBehavior"), *v.SwapBehavior, supportedSwapBehaviors))
			}
		}
	}

	if v := kubeletConfig.MaxParallelImagePulls; v != nil {
		path := fldPath.Child("maxParallelImagePulls")

		if *v < 1 {
			allErrs = append(allErrs, field.Invalid(path, *v, "value must be >= 1"))
		}

		if ptr.Deref(kubeletConfig.SerializeImagePulls, false) && *v > 1 {
			allErrs = append(allErrs, field.Forbidden(path, "maxParallelImagePulls cannot be larger than 1 when serializeImagePulls is set to true"))
		}
	}

	if v := kubeletConfig.ImagePullCredentialsVerificationPolicy; v != nil {
		path := fldPath.Child("imagePullCredentialsVerificationPolicy")

		if versionutils.ConstraintK8sLess135.CheckVersion(kubernetesVersion) {
			allErrs = append(allErrs, field.Forbidden(path, "imagePullCredentialsVerificationPolicy is only available for Kubernetes versions >= 1.35"))
		}

		// imagePullCredentialsVerificationPolicy relies on the KubeletEnsureSecretPulledImages feature gate. The kubelet
		// fails to start if the policy is configured while the feature gate is explicitly disabled.
		if enabled, ok := kubeletConfig.FeatureGates["KubeletEnsureSecretPulledImages"]; ok && !enabled {
			allErrs = append(allErrs, field.Forbidden(path, "imagePullCredentialsVerificationPolicy may not be set when the KubeletEnsureSecretPulledImages feature gate is disabled"))
		}

		if !availableImagePullCredentialsVerificationPolicies.Has(*v) {
			allErrs = append(allErrs, field.NotSupported(path, *v, sets.List(availableImagePullCredentialsVerificationPolicies)))
		}
	}

	if allowlist := kubeletConfig.PreloadedImagesVerificationAllowlist; allowlist != nil {
		path := fldPath.Child("preloadedImagesVerificationAllowlist")

		if policy := kubeletConfig.ImagePullCredentialsVerificationPolicy; policy == nil || *policy != core.NeverVerifyAllowlistedImages {
			allErrs = append(allErrs, field.Forbidden(path, "preloadedImagesVerificationAllowlist may only be set when imagePullCredentialsVerificationPolicy is set to NeverVerifyAllowlistedImages"))
		} else {
			for i, pattern := range allowlist {
				if err := validatePreloadedImagesVerificationAllowlistPattern(pattern); err != nil {
					allErrs = append(allErrs, field.Invalid(path.Index(i), pattern, err.Error()))
				}
			}
		}
	}

	return allErrs
}

// validatePreloadedImagesVerificationAllowlistPattern validates a single entry of the
// preloadedImagesVerificationAllowlist field. It mirrors the kubelet's validation
// (https://github.com/kubernetes/kubernetes/blob/v1.35.0/pkg/kubelet/images/pullmanager/image_pull_policies.go):
// an entry must not have leading/trailing spaces, may only use a `/*` suffix as wildcard, must not be empty, and -
// unless it is a wildcard - must be an image reference without a tag or digest.
func validatePreloadedImagesVerificationAllowlistPattern(pattern string) error {
	if pattern != strings.TrimSpace(pattern) {
		return fmt.Errorf("leading/trailing spaces are not allowed")
	}

	trimmedPattern := pattern
	isWildcard := strings.HasSuffix(pattern, "/*")
	if isWildcard {
		trimmedPattern = strings.TrimSuffix(trimmedPattern, "*")
	}

	if len(trimmedPattern) == 0 {
		return fmt.Errorf("the supplied pattern is too short")
	}

	if strings.ContainsRune(trimmedPattern, '*') {
		return fmt.Errorf("not a valid wildcard pattern, only patterns ending with '/*' are allowed")
	}

	if isWildcard {
		if len(trimmedPattern) == 1 {
			return fmt.Errorf("at least registry hostname is required")
		}
		return nil
	}

	image, err := trimImageTagDigest(trimmedPattern)
	if err != nil {
		return fmt.Errorf("failed to parse as an image name: %w", err)
	}
	if trimmedPattern != image {
		return fmt.Errorf("neither tag nor digest is accepted in an image reference")
	}

	return nil
}

// trimImageTagDigest trims the digest and tag from an image name. It mirrors the kubelet's implementation.
func trimImageTagDigest(image string) (string, error) {
	imageParsed, err := imageref.Parse(image)
	if err != nil {
		return "", err
	}

	var tag, digest string
	if tagged, ok := imageParsed.(imageref.Tagged); ok {
		tag = tagged.Tag()
	}
	if digested, ok := imageParsed.(imageref.Digested); ok {
		digest = digested.Digest().String()
	}

	if len(digest) > 0 {
		var foundDigest bool
		image, foundDigest = strings.CutSuffix(image, "@"+digest)
		if !foundDigest {
			return "", fmt.Errorf("digest was not specified last, this does not appear to be a valid image spec: %q", image)
		}
	}

	if len(tag) > 0 {
		var tagFound bool
		image, tagFound = strings.CutSuffix(image, ":"+tag)
		if !tagFound {
			return "", fmt.Errorf("tag %q was not specified last (or before the digest), this does not appear to be a valid image spec: %q", tag, image)
		}
	}

	return image, nil
}

func validateKubeletConfigEviction(eviction *core.KubeletConfigEviction, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	allErrs = append(allErrs, ValidateResourceQuantityOrPercent(eviction.MemoryAvailable, fldPath, "memoryAvailable")...)
	allErrs = append(allErrs, ValidateResourceQuantityOrPercent(eviction.ImageFSAvailable, fldPath, "imagefsAvailable")...)
	allErrs = append(allErrs, ValidateResourceQuantityOrPercent(eviction.ImageFSInodesFree, fldPath, "imagefsInodesFree")...)
	allErrs = append(allErrs, ValidateResourceQuantityOrPercent(eviction.NodeFSAvailable, fldPath, "nodefsAvailable")...)
	allErrs = append(allErrs, ValidateResourceQuantityOrPercent(eviction.ImageFSInodesFree, fldPath, "imagefsInodesFree")...)
	return allErrs
}

func validateKubeletConfigEvictionMinimumReclaim(eviction *core.KubeletConfigEvictionMinimumReclaim, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	if eviction.MemoryAvailable != nil {
		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue("memoryAvailable", *eviction.MemoryAvailable, fldPath.Child("memoryAvailable"))...)
	}
	if eviction.ImageFSAvailable != nil {
		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue("imagefsAvailable", *eviction.ImageFSAvailable, fldPath.Child("imagefsAvailable"))...)
	}
	if eviction.ImageFSInodesFree != nil {
		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue("imagefsInodesFree", *eviction.ImageFSInodesFree, fldPath.Child("imagefsInodesFree"))...)
	}
	if eviction.NodeFSAvailable != nil {
		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue("nodefsAvailable", *eviction.NodeFSAvailable, fldPath.Child("nodefsAvailable"))...)
	}
	if eviction.ImageFSInodesFree != nil {
		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue("imagefsInodesFree", *eviction.ImageFSInodesFree, fldPath.Child("imagefsInodesFree"))...)
	}
	return allErrs
}

func validateKubeletConfigEvictionSoftGracePeriod(eviction *core.KubeletConfigEvictionSoftGracePeriod, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	allErrs = append(allErrs, ValidatePositiveDuration(eviction.MemoryAvailable, fldPath.Child("memoryAvailable"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(eviction.ImageFSAvailable, fldPath.Child("imagefsAvailable"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(eviction.ImageFSInodesFree, fldPath.Child("imagefsInodesFree"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(eviction.NodeFSAvailable, fldPath.Child("nodefsAvailable"))...)
	allErrs = append(allErrs, ValidatePositiveDuration(eviction.ImageFSInodesFree, fldPath.Child("imagefsInodesFree"))...)
	return allErrs
}

func validateKubeletConfigReserved(reserved *core.KubeletConfigReserved, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	if reserved.CPU != nil {
		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue("cpu", *reserved.CPU, fldPath.Child("cpu"))...)
	}
	if reserved.Memory != nil {
		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue("memory", *reserved.Memory, fldPath.Child("memory"))...)
	}
	if reserved.EphemeralStorage != nil {
		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue("ephemeralStorage", *reserved.EphemeralStorage, fldPath.Child("ephemeralStorage"))...)
	}
	if reserved.PID != nil {
		allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue("pid", *reserved.PID, fldPath.Child("pid"))...)
	}
	return allErrs
}

var (
	reservedTaintKeys   = sets.New(v1beta1constants.TaintNodeCriticalComponentsNotReady)
	optionVersionRanges = map[string]*featuresvalidation.FeatureGateVersionRange{
		"IgnoreTaints":  {VersionRange: versionutils.VersionRange{AddedInVersion: "1.14", RemovedInVersion: "1.32"}},
		"StartupTaints": {VersionRange: versionutils.VersionRange{AddedInVersion: "1.29"}},
		"StatusTaints":  {VersionRange: versionutils.VersionRange{AddedInVersion: "1.29"}},
	}
)

func validateClusterAutoscalerTaints(taints []string, option string, kubernetesVersion string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	supported, err := optionVersionRanges[option].Contains(kubernetesVersion)
	if err != nil {
		allErrs = append(allErrs, field.Invalid(fldPath.Child(option), option, err.Error()))
	} else if !supported {
		allErrs = append(allErrs, field.Forbidden(fldPath.Child(option), "not supported in Kubernetes version "+kubernetesVersion))
	}

	taintKeySet := sets.New[string]()

	for i, taint := range taints {
		idxPath := fldPath.Index(i)

		// validate the taint key
		allErrs = append(allErrs, metav1validation.ValidateLabelName(taint, idxPath)...)

		// deny reserved taint keys
		if reservedTaintKeys.Has(taint) {
			allErrs = append(allErrs, field.Forbidden(idxPath, "taint key is reserved by gardener"))
		}

		// validate if taint key is duplicate
		if taintKeySet.Has(taint) {
			allErrs = append(allErrs, field.Duplicate(idxPath, taint))
			continue
		}
		taintKeySet.Insert(taint)
	}
	return allErrs
}

// https://github.com/kubernetes/kubernetes/blob/ee9079f8ec39914ff8975b5390749771b9303ea4/pkg/apis/core/validation/validation.go#L4057-L4089
func validateTaints(taints []corev1.Taint, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	uniqueTaints := map[corev1.TaintEffect]sets.Set[string]{}

	for i, taint := range taints {
		idxPath := fldPath.Index(i)
		// validate the taint key
		allErrs = append(allErrs, metav1validation.ValidateLabelName(taint.Key, idxPath.Child("key"))...)

		// deny reserved taint keys
		if reservedTaintKeys.Has(taint.Key) {
			allErrs = append(allErrs, field.Forbidden(idxPath.Child("key"), "taint key is reserved by gardener"))
		}

		// validate the taint value
		if errs := validation.IsValidLabelValue(taint.Value); len(errs) != 0 {
			allErrs = append(allErrs, field.Invalid(idxPath.Child("value"), taint.Value, strings.Join(errs, ";")))
		}
		// validate the taint effect
		allErrs = append(allErrs, validateTaintEffect(&taint.Effect, false, idxPath.Child("effect"))...)

		// validate if taint is unique by <key, effect>
		if len(uniqueTaints[taint.Effect]) > 0 && uniqueTaints[taint.Effect].Has(taint.Key) {
			duplicatedError := field.Duplicate(idxPath, taint)
			duplicatedError.Detail = "taints must be unique by key and effect pair"
			allErrs = append(allErrs, duplicatedError)

			continue
		}

		// add taint to existingTaints for uniqueness check
		if len(uniqueTaints[taint.Effect]) == 0 {
			uniqueTaints[taint.Effect] = sets.Set[string]{}
		}
		uniqueTaints[taint.Effect].Insert(taint.Key)
	}
	return allErrs
}

// https://github.com/kubernetes/kubernetes/blob/ee9079f8ec39914ff8975b5390749771b9303ea4/pkg/apis/core/validation/validation.go#L2774-L2795
func validateTaintEffect(effect *corev1.TaintEffect, allowEmpty bool, fldPath *field.Path) field.ErrorList {
	if !allowEmpty && len(*effect) == 0 {
		return field.ErrorList{field.Required(fldPath, "")}
	}

	allErrors := field.ErrorList{}

	switch *effect {
	case corev1.TaintEffectNoSchedule, corev1.TaintEffectPreferNoSchedule, corev1.TaintEffectNoExecute:
	default:
		validValues := []string{
			string(corev1.TaintEffectNoSchedule),
			string(corev1.TaintEffectPreferNoSchedule),
			string(corev1.TaintEffectNoExecute),
		}
		allErrors = append(allErrors, field.NotSupported(fldPath, *effect, validValues))
	}
	return allErrors
}

// ValidateWorkers validates worker objects.
func ValidateWorkers(workers []core.Worker, hasManagedInfrastructure bool, fldPath *field.Path) field.ErrorList {
	var (
		allErrs               = field.ErrorList{}
		workerNames           = sets.New[string]()
		foundControlPlanePool bool
		isShootSelfHosted     = helper.IsShootSelfHosted(workers)
	)

	for i, worker := range workers {
		if workerNames.Has(worker.Name) {
			allErrs = append(allErrs, field.Duplicate(fldPath.Index(i).Child("name"), worker.Name))
		}
		workerNames.Insert(worker.Name)

		if worker.ControlPlane != nil {
			if foundControlPlanePool {
				allErrs = append(allErrs, field.Invalid(fldPath.Index(i).Child("controlPlane"), worker.ControlPlane, "cannot have more than one worker pool marked for control plane components"))
			}
			foundControlPlanePool = true
		}

		if isShootSelfHosted && !hasManagedInfrastructure && worker.UpdateStrategy != nil && *worker.UpdateStrategy != core.AutoInPlaceUpdate {
			allErrs = append(allErrs, field.Invalid(fldPath.Index(i).Child("updateStrategy"), worker.UpdateStrategy, "only AutoInPlaceUpdate update strategy is allowed for self-hosted shoots with unmanaged infrastructure"))
		}
	}

	if isShootSelfHosted {
		var totalMinimum int32
		for _, worker := range workers {
			totalMinimum += worker.Minimum
		}
		if totalMinimum < 2 {
			allErrs = append(allErrs, field.Invalid(fldPath, totalMinimum, "self-hosted shoots must have a total minimum of at least 2 worker nodes (increase the control plane pool's minimum to >1 or add a worker pool with minimum>0)"))
		}
	}

	return allErrs
}

// ValidateWorkerControlPlane validates worker control plane
func ValidateWorkerControlPlane(controlPlane *core.WorkerControlPlane, shootNamespace, shootProviderType string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if backup := controlPlane.Backup; backup != nil {
		if len(backup.Provider) == 0 {
			allErrs = append(allErrs, field.Required(fldPath.Child("backup", "provider"), "must provide a backup cloud provider name"))
		}

		if shootProviderType != backup.Provider && ptr.Deref(backup.Region, "") == "" {
			allErrs = append(allErrs, field.Required(fldPath.Child("backup", "region"), "region must be specified for if backup provider is different from shoot provider used in `spec.provider.type`"))
		}

		if backup.CredentialsRef == nil {
			allErrs = append(allErrs, field.Required(fldPath.Child("backup", "credentialsRef"), "must be set to refer a Secret or WorkloadIdentity"))
		} else {
			allErrs = append(allErrs, ValidateCredentialsRef(*backup.CredentialsRef, SecretWorkloadIdentityGVKs, fldPath.Child("backup", "credentialsRef"))...)
			if backup.CredentialsRef.Namespace != shootNamespace {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("backup", "credentialsRef", "namespace"), "must reference credentials in the same namespace as the Shoot"))
			}

			// TODO(vpnachev): Allow WorkloadIdentities once the support in the controllers and components is fully implemented.
			if backup.CredentialsRef.APIVersion == securityv1alpha1.SchemeGroupVersion.String() && backup.CredentialsRef.Kind == "WorkloadIdentity" {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("backup", "credentialsRef"), "support for WorkloadIdentity as backup credentials is not yet implemented"))
			}
		}

		if backup.BucketName != nil && *backup.BucketName == "" {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("bucketName"), backup.BucketName, "bucketName must not be an empty string"))
		}
	}

	if controlPlane.Exposure != nil {
		exposurePath := fldPath.Child("exposure")
		if controlPlane.Exposure.DNS != nil && controlPlane.Exposure.Extension != nil {
			allErrs = append(allErrs, field.Invalid(exposurePath, controlPlane.Exposure, "cannot have dns and extension set at the same time"))
		}
		if controlPlane.Exposure.Extension != nil {
			// Type is defaulted to spec.provider.type but defaulting runs before validation, so we require a provider type.
			if len(ptr.Deref(controlPlane.Exposure.Extension.Type, "")) == 0 {
				allErrs = append(allErrs, field.Required(exposurePath.Child("type"), "must specify a provider type"))
			} else {
				allErrs = append(allErrs, validateDNS1123Label(*controlPlane.Exposure.Extension.Type, exposurePath.Child("type"))...)
			}
		}
	}

	if lbServices := controlPlane.LoadBalancerServices; lbServices != nil {
		lbServicesPath := fldPath.Child("loadBalancerServices")
		allErrs = append(allErrs, apivalidation.ValidateAnnotations(lbServices.Annotations, lbServicesPath.Child("annotations"))...)

		if class := lbServices.Class; class != nil {
			allErrs = append(allErrs, kubernetescorevalidation.ValidateQualifiedName(*class, lbServicesPath.Child("class"))...)
		}

		if policy := lbServices.ExternalTrafficPolicy; policy != nil && !availableShootExternalTrafficPolicies.Has(string(*policy)) {
			allErrs = append(allErrs, field.NotSupported(lbServicesPath.Child("externalTrafficPolicy"), *policy, sets.List(availableShootExternalTrafficPolicies)))
		}
	}

	return allErrs
}

// ValidateSystemComponentWorkers validates workers specified to run system components.
func ValidateSystemComponentWorkers(workers []core.Worker, fldPath *field.Path) field.ErrorList {
	var (
		allErrs                                   = field.ErrorList{}
		atLeastOnePoolWithAllowedSystemComponents = false

		workerPoolsWithSufficientWorkers   = sets.New[string]()
		workerPoolsWithInsufficientWorkers = make(map[string]int)
	)

	for i, worker := range workers {
		// check if system component worker pool is configured
		if !helper.SystemComponentsAllowed(&worker) {
			continue
		}

		if worker.Maximum == 0 {
			continue
		}
		atLeastOnePoolWithAllowedSystemComponents = true

		// Check if the maximum worker count is greater than or equal to the number of specified zones.
		// It ensures that the cluster has at least one worker per zone in order to schedule required system components with TopologySpreadConstraints.
		// This check is done per distinct worker pool concerning their zone setup,
		// e.g. 'worker[x].zones: {1,2,3}' is the same as 'worker[y].zones: {3,2,1}', so the constraint is only considered once for both worker groups.
		zonesSet := sets.New(worker.Zones...)

		var (
			hasSufficientWorkers = false
			workerPoolKey        = strings.Join(sets.List(zonesSet), "--")
		)

		if int(worker.Maximum) >= len(worker.Zones) {
			hasSufficientWorkers = true
		}

		if hasSufficientWorkers {
			workerPoolsWithSufficientWorkers.Insert(workerPoolKey)

			delete(workerPoolsWithInsufficientWorkers, workerPoolKey)
		} else {
			if !workerPoolsWithSufficientWorkers.Has(workerPoolKey) {
				workerPoolsWithInsufficientWorkers[workerPoolKey] = i
			}
		}
	}

	for _, i := range workerPoolsWithInsufficientWorkers {
		allErrs = append(allErrs, field.Forbidden(fldPath.Index(i).Child("maximum"), "maximum node count should be greater than or equal to the number of zones specified for this pool"))
	}

	if !atLeastOnePoolWithAllowedSystemComponents {
		allErrs = append(allErrs, field.Forbidden(fldPath, "at least one active (workers[i].maximum > 0) worker pool with systemComponents.allow=true needed"))
	}

	if helper.IsShootSelfHosted(workers) {
		for i, worker := range workers {
			if worker.ControlPlane != nil && !helper.SystemComponentsAllowed(&worker) {
				allErrs = append(allErrs, field.Forbidden(fldPath.Index(i).Child("systemComponents", "allow"), "the control plane worker pool must allow system components"))
			}
		}

		controlPlaneWorkersZonesSet := sets.New[string]()
		for _, worker := range workers {
			if worker.ControlPlane != nil {
				controlPlaneWorkersZonesSet.Insert(worker.Zones...)
			}
		}

		for i, worker := range workers {
			if worker.ControlPlane == nil && helper.SystemComponentsAllowed(&worker) && !controlPlaneWorkersZonesSet.HasAll(worker.Zones...) {
				allErrs = append(allErrs, field.Invalid(fldPath.Index(i).Child("systemComponents"), *worker.SystemComponents, "workers that enable systemComponents must use a subset of the zones of control plane worker"))
			}
		}
	}

	return allErrs
}

// ValidateHibernation validates a Hibernation object.
func ValidateHibernation(annotations map[string]string, hibernation *core.Hibernation, isSelfHosted bool, opts HibernationValidationOptions, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if hibernation == nil {
		return allErrs
	}

	if isSelfHosted {
		return append(allErrs, field.Forbidden(fldPath, "hibernation is not supported for self-hosted shoots"))
	}

	for _, op := range v1beta1helper.GetShootMaintenanceOperations(annotations) {
		if forbiddenShootOperationsWhenHibernated.Has(op) && ptr.Deref(hibernation.Enabled, false) {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("enabled"), fmt.Sprintf("shoot cannot be hibernated when %s annotation contains %s operation", v1beta1constants.GardenerMaintenanceOperation, op)))
		}
	}

	allErrs = append(allErrs, ValidateHibernationSchedules(hibernation.Schedules, fldPath.Child("schedules"))...)
	if !opts.AllowNeverFiringSchedules {
		allErrs = append(allErrs, ValidateHibernationSchedulesFire(hibernation.Schedules, fldPath.Child("schedules"))...)
	}

	return allErrs
}

// ValidateHibernationSchedulesFire rejects cron specs that parse but never fire, e.g. on February 30th. Like the
// hibernation controller, it relies on cron's Next, which only looks five years ahead.
// Specs that do not parse are already reported by ValidateHibernationCronSpec.
func ValidateHibernationSchedulesFire(schedules []core.HibernationSchedule, fldPath *field.Path) field.ErrorList {
	var (
		allErrs = field.ErrorList{}
		now     = time.Now().UTC()
	)

	validate := func(spec *string, path *field.Path) {
		if spec == nil {
			return
		}
		if schedule, err := cron.ParseStandard(*spec); err == nil && schedule.Next(now).IsZero() {
			allErrs = append(allErrs, field.Invalid(path, *spec, "cron spec does not fire within the next five years"))
		}
	}

	for i, schedule := range schedules {
		validate(schedule.Start, fldPath.Index(i).Child("start"))
		validate(schedule.End, fldPath.Index(i).Child("end"))
	}

	return allErrs
}

// ValidateHibernationSchedules validates a list of hibernation schedules.
func ValidateHibernationSchedules(schedules []core.HibernationSchedule, fldPath *field.Path) field.ErrorList {
	var (
		allErrs = field.ErrorList{}
		seen    = sets.New[string]()
	)

	for i, schedule := range schedules {
		allErrs = append(allErrs, ValidateHibernationSchedule(seen, &schedule, fldPath.Index(i))...)
	}

	return allErrs
}

// ValidateHibernationCronSpec validates a cron specification of a hibernation schedule.
func ValidateHibernationCronSpec(seenSpecs sets.Set[string], spec string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	_, err := cron.ParseStandard(spec)

	switch {
	case err != nil:
		allErrs = append(allErrs, field.Invalid(fldPath, spec, fmt.Sprintf("not a valid cron spec: %v", err)))
	case seenSpecs.Has(spec):
		allErrs = append(allErrs, field.Duplicate(fldPath, spec))
	default:
		seenSpecs.Insert(spec)
	}

	return allErrs
}

// ValidateHibernationScheduleLocation validates that the location of a HibernationSchedule is correct.
func ValidateHibernationScheduleLocation(location string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if _, err := time.LoadLocation(location); err != nil {
		allErrs = append(allErrs, field.Invalid(fldPath, location, fmt.Sprintf("not a valid location: %v", err)))
	}

	return allErrs
}

// ValidateHibernationSchedule validates the correctness of a HibernationSchedule.
// It checks whether the set start and end time are valid cron specs.
func ValidateHibernationSchedule(seenSpecs sets.Set[string], schedule *core.HibernationSchedule, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if schedule.Start == nil && schedule.End == nil {
		allErrs = append(allErrs, field.Required(fldPath.Child("start/end"), "either start or end has to be provided"))
	}
	if schedule.Start != nil {
		allErrs = append(allErrs, ValidateHibernationCronSpec(seenSpecs, *schedule.Start, fldPath.Child("start"))...)
	}
	if schedule.End != nil {
		allErrs = append(allErrs, ValidateHibernationCronSpec(seenSpecs, *schedule.End, fldPath.Child("end"))...)
	}
	if schedule.Location != nil {
		allErrs = append(allErrs, ValidateHibernationScheduleLocation(*schedule.Location, fldPath.Child("location"))...)
	}

	return allErrs
}

// ValidatePositiveDuration validates that a duration is positive.
func ValidatePositiveDuration(duration *metav1.Duration, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	if duration == nil {
		return allErrs
	}
	if duration.Seconds() < 0 {
		allErrs = append(allErrs, field.Invalid(fldPath, duration.Duration.String(), "must be non-negative"))
	}
	return allErrs
}

// ValidateResourceQuantityOrPercent checks if a value can be parsed to either a resource.quantity, a positive int or percent.
func ValidateResourceQuantityOrPercent(valuePtr *string, fldPath *field.Path, key string) field.ErrorList {
	allErrs := field.ErrorList{}

	if valuePtr == nil {
		return allErrs
	}
	value := *valuePtr
	// check for resource quantity
	if quantity, err := resource.ParseQuantity(value); err == nil {
		if len(kubernetescorevalidation.ValidateResourceQuantityValue(key, quantity, fldPath)) == 0 {
			return allErrs
		}
	}

	if validation.IsValidPercent(value) != nil {
		allErrs = append(allErrs, field.Invalid(fldPath.Child(key), value, "field must be either a valid resource quantity (e.g 200Mi) or a percentage (e.g '5%')"))
		return allErrs
	}

	percentValue, _ := strconv.Atoi(value[:len(value)-1])
	if percentValue > 100 || percentValue < 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child(key), value, "must not be greater than 100% and not smaller than 0%"))
	}
	return allErrs
}

// ValidatePositiveIntOrPercent validates a int or string object and ensures it is positive.
func ValidatePositiveIntOrPercent(intOrPercent *intstr.IntOrString, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if intOrPercent == nil {
		return allErrs
	}

	switch intOrPercent.Type {
	case intstr.String:
		if validation.IsValidPercent(intOrPercent.StrVal) != nil {
			allErrs = append(allErrs, field.Invalid(fldPath, intOrPercent, "must be an integer or percentage (e.g '5%')"))
		}
	case intstr.Int:
		allErrs = append(allErrs, apivalidation.ValidateNonnegativeField(int64(intOrPercent.IntValue()), fldPath)...)
	}

	return allErrs
}

// IsNotMoreThan100Percent validates an int or string object and ensures it is not more than 100%.
func IsNotMoreThan100Percent(intOrStringValue *intstr.IntOrString, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if intOrStringValue == nil {
		return allErrs
	}

	value, isPercent := getPercentValue(*intOrStringValue)
	if !isPercent || value <= 100 {
		return nil
	}
	allErrs = append(allErrs, field.Invalid(fldPath, intOrStringValue, "must not be greater than 100%"))

	return allErrs
}

// ValidateCRI validates container runtime interface name and its container runtimes
func ValidateCRI(cri *core.CRI, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if !availableWorkerCRINames.Has(string(cri.Name)) {
		allErrs = append(allErrs, field.NotSupported(fldPath.Child("name"), string(cri.Name), sets.List(availableWorkerCRINames)))
	}

	if cri.ContainerRuntimes != nil {
		allErrs = append(allErrs, ValidateContainerRuntimes(cri.ContainerRuntimes, fldPath.Child("containerruntimes"))...)
	}

	return allErrs
}

// ValidateContainerRuntimes validates the given container runtimes
func ValidateContainerRuntimes(containerRuntime []core.ContainerRuntime, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	crSet := make(map[string]bool)

	for i, cr := range containerRuntime {
		if len(cr.Type) == 0 {
			allErrs = append(allErrs, field.Required(fldPath.Index(i).Child("type"), "must specify a container runtime type"))
		}
		if crSet[cr.Type] {
			allErrs = append(allErrs, field.Duplicate(fldPath.Index(i).Child("type"), fmt.Sprintf("must specify different type, %s already exist", cr.Type)))
		}
		crSet[cr.Type] = true
	}

	return allErrs
}

// ValidateArchitecture validates the CPU architecture of the machines in this worker pool.
func ValidateArchitecture(arch *string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	if !slices.Contains(v1beta1constants.ValidArchitectures, *arch) {
		allErrs = append(allErrs, field.NotSupported(fldPath, *arch, v1beta1constants.ValidArchitectures))
	}

	return allErrs
}

// ValidateSystemComponents validates the given system components.
func ValidateSystemComponents(systemComponents *core.SystemComponents, fldPath *field.Path, workerless bool) field.ErrorList {
	allErrs := field.ErrorList{}

	if systemComponents == nil {
		return allErrs
	} else if workerless {
		allErrs = append(allErrs, field.Forbidden(fldPath, workerlessErrorMsg))
		return allErrs
	}

	allErrs = append(allErrs, validateCoreDNS(systemComponents.CoreDNS, fldPath.Child("coreDNS"))...)

	return allErrs
}

// validateCoreDNS validates the given Core DNS settings.
func validateCoreDNS(coreDNS *core.CoreDNS, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if coreDNS == nil {
		return allErrs
	}

	if coreDNS.Autoscaling != nil && !availableCoreDNSAutoscalingModes.Has(string(coreDNS.Autoscaling.Mode)) {
		allErrs = append(allErrs, field.NotSupported(fldPath.Child("autoscaling").Child("mode"), coreDNS.Autoscaling.Mode, sets.List(availableCoreDNSAutoscalingModes)))
	}
	if coreDNS.Rewriting != nil {
		allErrs = append(allErrs, ValidateCoreDNSRewritingCommonSuffixes(coreDNS.Rewriting.CommonSuffixes, fldPath.Child("rewriting"))...)
	}

	return allErrs
}

// ValidateFinalizersOnCreation validates the finalizers of a Shoot object.
func ValidateFinalizersOnCreation(finalizers []string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	for i, finalizer := range finalizers {
		if ForbiddenShootFinalizersOnCreation.Has(finalizer) {
			allErrs = append(allErrs, field.Forbidden(fldPath.Index(i), fmt.Sprintf("finalizer %q cannot be added on creation", finalizer)))
		}
	}

	return allErrs
}

// ValidateInPlaceUpdateStrategyOnCreation validates whether the Shoot is using any workers with in-place update strategy
// when the InPlaceNodeUpdates feature gate is disabled.
func ValidateInPlaceUpdateStrategyOnCreation(shoot *core.Shoot) field.ErrorList {
	allErrs := field.ErrorList{}

	if features.DefaultFeatureGate.Enabled(features.InPlaceNodeUpdates) {
		return allErrs
	}

	for i, worker := range shoot.Spec.Provider.Workers {
		if !helper.IsUpdateStrategyInPlace(worker.UpdateStrategy) {
			continue
		}

		allErrs = append(allErrs, field.Invalid(field.NewPath("spec", "provider", "workers").Index(i).Child("updateStrategy"), *worker.UpdateStrategy, "can not configure `AutoInPlaceUpdate` or `ManualInPlaceUpdate` update strategies when the `InPlaceNodeUpdates` feature gate is disabled."))
	}

	return allErrs
}

// ValidateCoreDNSRewritingCommonSuffixes validates the given common suffixes used for DNS rewriting.
func ValidateCoreDNSRewritingCommonSuffixes(commonSuffixes []string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if len(commonSuffixes) == 0 {
		return allErrs
	}

	suffixes := sets.New[string]()
	for i, s := range commonSuffixes {
		if strings.Count(s, ".") < 1 || (s[0] == '.' && strings.Count(s, ".") < 2) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("commonSuffixes").Index(i), s, "must contain at least one non-leading dot ('.')"))
		}
		s = strings.TrimPrefix(s, ".")
		if suffixes.Has(s) {
			allErrs = append(allErrs, field.Duplicate(fldPath.Child("commonSuffixes").Index(i), s))
		} else {
			suffixes.Insert(s)
		}

		if len(validation.IsDNS1123Subdomain(strings.TrimSuffix(s, "."))) != 0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("commonSuffixes").Index(i), s, "must be a valid DNS subdomain"))
		}
	}

	return allErrs
}

func validateShootOperations(operations, maintenanceOperations []string, shoot *core.Shoot, fldPath *field.Path) field.ErrorList {
	var (
		fldPathOp          = fldPath.Key(v1beta1constants.GardenerOperation)
		fldPathMaintOp     = fldPath.Key(v1beta1constants.GardenerMaintenanceOperation)
		allErrs            = field.ErrorList{}
		encryptedResources = sets.New[schema.GroupResource]()
		k8sLess134         = versionutils.ConstraintK8sLess134.CheckVersion(shoot.Spec.Kubernetes.Version)
		isSelfHosted       = helper.IsShootSelfHosted(shoot.Spec.Provider.Workers)
	)

	if len(operations) == 0 && len(maintenanceOperations) == 0 {
		return allErrs
	}

	for _, op := range operations {
		if !availableShootOperations.Has(op) && !strings.HasPrefix(op, v1beta1constants.OperationRotateRolloutWorkers) && !strings.HasPrefix(op, v1beta1constants.OperationRolloutWorkers) {
			return append(allErrs, field.NotSupported(fldPathOp, op, sets.List(availableShootOperations)))
		} else if len(operations) > 1 && !availableShootOperationsToRunInParallel.Has(op) && !strings.HasPrefix(op, v1beta1constants.OperationRotateRolloutWorkers) && !strings.HasPrefix(op, v1beta1constants.OperationRolloutWorkers) {
			return append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("operation '%s' is not permitted to be run in parallel with other operations", op)))
		} else if isSelfHosted && !helper.HasManagedInfrastructure(shoot) && (strings.HasPrefix(op, v1beta1constants.OperationRotateRolloutWorkers) || strings.HasPrefix(op, v1beta1constants.OperationRolloutWorkers)) {
			return append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("operation '%s' is not permitted for self-hosted shoot clusters with unmanaged infrastructure", op)))
		}
	}

	for _, op := range maintenanceOperations {
		if !availableShootOperations.Has(op) && !strings.HasPrefix(op, v1beta1constants.OperationRotateRolloutWorkers) && !strings.HasPrefix(op, v1beta1constants.OperationRolloutWorkers) {
			return append(allErrs, field.NotSupported(fldPathMaintOp, op, sets.List(availableShootOperations)))
		} else if len(maintenanceOperations) > 1 && !availableShootOperationsToRunInParallel.Has(op) && !strings.HasPrefix(op, v1beta1constants.OperationRotateRolloutWorkers) && !strings.HasPrefix(op, v1beta1constants.OperationRolloutWorkers) {
			return append(allErrs, field.Forbidden(fldPathMaintOp, fmt.Sprintf("operation '%s' is not permitted to be run in parallel with other operations", op)))
		} else if isSelfHosted && !helper.HasManagedInfrastructure(shoot) && (strings.HasPrefix(op, v1beta1constants.OperationRotateRolloutWorkers) || strings.HasPrefix(op, v1beta1constants.OperationRolloutWorkers)) {
			return append(allErrs, field.Forbidden(fldPathMaintOp, fmt.Sprintf("operation '%s' is not permitted for self-hosted shoot clusters with unmanaged infrastructure", op)))
		}
	}

	if shoot.Status.Credentials != nil && shoot.Status.Credentials.EncryptionAtRest != nil {
		for _, er := range shoot.Status.Credentials.EncryptionAtRest.Resources {
			encryptedResources.Insert(schema.ParseGroupResource(er))
		}
	}

	var (
		operationsSet            = sets.New(operations...)
		maintenanceOperationsSet = sets.New(maintenanceOperations...)
	)

	if operationsSet.HasAny(maintenanceOperations...) {
		allErrs = append(allErrs, field.Forbidden(fldPath, fmt.Sprintf("annotations %s and %s must not have any equal operations", fldPathOp, fldPathMaintOp)))
	}

	for _, op := range operations {
		if forbiddenETCDEncryptionKeyShootOperationsWithK8s134.Has(op) && !k8sLess134 {
			allErrs = append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("for Kubernetes versions >= 1.34, operation '%s' is no longer supported, please use 'rotate-etcd-encryption-key' instead, which performs a complete etcd encryption key rotation", op)))
		}
		if forbiddenOps, ok := incompatibleShootOperations[op]; ok && operationsSet.HasAny(forbiddenOps...) {
			allErrs = append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("operation '%s' is not permitted to be run together with %s operations", op, strings.Join(forbiddenOps, ", "))))
		}
		if helper.IsShootInHibernation(shoot) &&
			(forbiddenShootOperationsWhenHibernated.Has(op) || strings.HasPrefix(op, v1beta1constants.OperationRotateRolloutWorkers) || strings.HasPrefix(op, v1beta1constants.OperationRolloutWorkers)) {
			allErrs = append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("operation '%s' is not permitted when shoot is hibernated or is waking up", op)))
		}
		if !encryptedResources.Equal(sets.New(getResourcesForEncryption(shoot.Spec.Kubernetes.KubeAPIServer)...)) &&
			forbiddenShootOperationsWhenEncryptionChangeIsRollingOut.Has(op) {
			allErrs = append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("operation '%s' is not permitted because a previous encryption configuration change is currently being rolled out", op)))
		}
	}

	for _, op := range maintenanceOperations {
		if forbiddenETCDEncryptionKeyShootOperationsWithK8s134.Has(op) && !k8sLess134 {
			allErrs = append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("for Kubernetes versions >= 1.34, operation '%s' is no longer supported, please use 'rotate-etcd-encryption-key' instead, which performs a complete etcd encryption key rotation", op)))
		}
		if forbiddenOps, ok := incompatibleShootOperations[op]; ok && maintenanceOperationsSet.HasAny(forbiddenOps...) {
			allErrs = append(allErrs, field.Forbidden(fldPathMaintOp, fmt.Sprintf("operation '%s' is not permitted to be run together with %s maintenance operations", op, strings.Join(forbiddenOps, ", "))))
		}
		if helper.IsShootInHibernation(shoot) &&
			(forbiddenShootOperationsWhenHibernated.Has(op) || strings.HasPrefix(op, v1beta1constants.OperationRotateRolloutWorkers) || strings.HasPrefix(op, v1beta1constants.OperationRolloutWorkers)) {
			allErrs = append(allErrs, field.Forbidden(fldPathMaintOp, fmt.Sprintf("operation '%s' is not permitted when shoot is hibernated or is waking up", op)))
		}
		if !encryptedResources.Equal(sets.New(getResourcesForEncryption(shoot.Spec.Kubernetes.KubeAPIServer)...)) && forbiddenShootOperationsWhenEncryptionChangeIsRollingOut.Has(op) {
			allErrs = append(allErrs, field.Forbidden(fldPathMaintOp, fmt.Sprintf("operation '%s' is not permitted because a previous encryption configuration change is currently being rolled out", op)))
		}
	}

	// Validate operation conflicts with maintenance operations
	for _, op := range maintenanceOperations {
		switch op {
		case v1beta1constants.OperationRotateCredentialsStart, v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout:
			if intersection := operationsSet.Intersection(sets.New(v1beta1constants.OperationRotateCAStart, v1beta1constants.OperationRotateCAStartWithoutWorkersRollout, v1beta1constants.OperationRotateServiceAccountKeyStart, v1beta1constants.OperationRotateServiceAccountKeyStartWithoutWorkersRollout, v1beta1constants.OperationRotateETCDEncryptionKey, v1beta1constants.OperationRotateETCDEncryptionKeyStart)); intersection.Len() > 0 {
				allErrs = append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("operation '%s' is not permitted when maintenance operation is '%s'", strings.Join(sets.List(intersection), ", "), op)))
			}
		case v1beta1constants.OperationRotateCredentialsComplete:
			if intersection := operationsSet.Intersection(sets.New(v1beta1constants.OperationRotateCAComplete, v1beta1constants.OperationRotateServiceAccountKeyComplete, v1beta1constants.OperationRotateETCDEncryptionKeyComplete)); intersection.Len() > 0 {
				allErrs = append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("operation '%s' is not permitted when maintenance operation is '%s'", strings.Join(sets.List(intersection), ", "), op)))
			}
		}
	}

	for _, op := range operations {
		switch op {
		case v1beta1constants.OperationRotateCredentialsStart, v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout:
			if intersection := maintenanceOperationsSet.Intersection(sets.New(v1beta1constants.OperationRotateCAStart, v1beta1constants.OperationRotateCAStartWithoutWorkersRollout, v1beta1constants.OperationRotateServiceAccountKeyStart, v1beta1constants.OperationRotateServiceAccountKeyStartWithoutWorkersRollout, v1beta1constants.OperationRotateETCDEncryptionKey, v1beta1constants.OperationRotateETCDEncryptionKeyStart)); intersection.Len() > 0 {
				allErrs = append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("operation '%s' is not permitted when maintenance operation is '%s'", op, strings.Join(sets.List(intersection), ", "))))
			}
		case v1beta1constants.OperationRotateCredentialsComplete:
			if intersection := maintenanceOperationsSet.Intersection(sets.New(v1beta1constants.OperationRotateCAComplete, v1beta1constants.OperationRotateServiceAccountKeyComplete, v1beta1constants.OperationRotateETCDEncryptionKeyComplete)); intersection.Len() > 0 {
				allErrs = append(allErrs, field.Forbidden(fldPathOp, fmt.Sprintf("operation '%s' is not permitted when maintenance operation is '%s'", op, strings.Join(sets.List(intersection), ", "))))
			}
		}
	}

	// Validate operation contexts for each operation
	for _, op := range operations {
		allErrs = append(allErrs, validateShootOperationContext(op, shoot, fldPathOp)...)
	}

	if shoot.DeletionTimestamp == nil {
		// Only validate maintenance operation context when shoot has no deletion timestamp. If it has such a timestamp,
		// any validation is pointless since there are no maintenance operations for shoots in deletion, so we basically
		// don't care. Without this, we could wrongly prevent metadata changes in case the annotation is still present
		// but the shoot is in deletion.
		for _, op := range maintenanceOperations {
			allErrs = append(allErrs, validateShootOperationContext(op, shoot, fldPathMaintOp)...)
		}
	}

	return allErrs
}

func validateShootOperationContext(operation string, shoot *core.Shoot, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}
	k8sLess134 := versionutils.ConstraintK8sLess134.CheckVersion(shoot.Spec.Kubernetes.Version)

	switch operation {
	case v1beta1constants.OperationRotateCredentialsStart, v1beta1constants.OperationRotateCredentialsStartWithoutWorkersRollout:
		if !isShootReadyForRotationStart(shoot.Status.LastOperation) {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start rotation of all credentials if shoot was not yet created successfully or is not ready for reconciliation"))
		}
		if phase := helper.GetShootCARotationPhase(shoot.Status.Credentials); len(phase) > 0 && phase != core.RotationCompleted {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start rotation of all credentials if .status.credentials.rotation.certificateAuthorities.phase is not 'Completed'"))
		}
		if phase := helper.GetShootServiceAccountKeyRotationPhase(shoot.Status.Credentials); len(phase) > 0 && phase != core.RotationCompleted {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start rotation of all credentials if .status.credentials.rotation.serviceAccountKey.phase is not 'Completed'"))
		}
		if phase := helper.GetShootETCDEncryptionKeyRotationPhase(shoot.Status.Credentials); len(phase) > 0 && phase != core.RotationCompleted {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start rotation of all credentials if .status.credentials.rotation.etcdEncryptionKey.phase is not 'Completed'"))
		}
		if phase := helper.GetShootSSHKeypairRotationPhase(shoot.Status.Credentials); helper.ShootEnablesSSHAccess(shoot) && len(phase) > 0 && phase != core.RotationCompleted {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start rotation of all credentials if .status.credentials.rotation.sshKeypair.phase is not 'Completed'"))
		}
		allErrs = append(allErrs, validatePendingWorkerUpdates(shoot, fldPath, "rotation of all credentials")...)

	case v1beta1constants.OperationRotateCredentialsComplete:
		if helper.GetShootCARotationPhase(shoot.Status.Credentials) != core.RotationPrepared {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot complete rotation of all credentials if .status.credentials.rotation.certificateAuthorities.phase is not 'Prepared'"))
		}
		if helper.GetShootServiceAccountKeyRotationPhase(shoot.Status.Credentials) != core.RotationPrepared {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot complete rotation of all credentials if .status.credentials.rotation.serviceAccountKey.phase is not 'Prepared'"))
		}
		if k8sLess134 && helper.GetShootETCDEncryptionKeyRotationPhase(shoot.Status.Credentials) != core.RotationPrepared {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot complete rotation of all credentials if .status.credentials.rotation.etcdEncryptionKey.phase is not 'Prepared'"))
		}
		// TODO(david-hass): Drop allowing an empty phase after Gardener v1.159 has been released.
		if phase := helper.GetShootSSHKeypairRotationPhase(shoot.Status.Credentials); helper.ShootEnablesSSHAccess(shoot) && len(phase) > 0 && phase != core.RotationPrepared {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot complete rotation of all credentials if .status.credentials.rotation.sshKeypair.phase is not 'Prepared'"))
		}

	case v1beta1constants.ShootOperationRotateSSHKeypair:
		effectiveOperation := v1beta1constants.OperationRotateSSHKeypairStart
		if helper.GetShootSSHKeypairRotationPhase(shoot.Status.Credentials) == core.RotationPrepared {
			effectiveOperation = v1beta1constants.OperationRotateSSHKeypairComplete
		}
		allErrs = append(allErrs, validateShootOperationContext(effectiveOperation, shoot, fldPath)...)

	case v1beta1constants.OperationRotateSSHKeypairStart:
		if phase := helper.GetShootSSHKeypairRotationPhase(shoot.Status.Credentials); helper.ShootEnablesSSHAccess(shoot) && len(phase) > 0 && phase != core.RotationCompleted {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start SSH keypair rotation if .status.credentials.rotation.sshKeypair.phase is not 'Completed'"))
		}

	case v1beta1constants.OperationRotateSSHKeypairComplete:
		if helper.ShootEnablesSSHAccess(shoot) && helper.GetShootSSHKeypairRotationPhase(shoot.Status.Credentials) != core.RotationPrepared {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot complete SSH keypair rotation if .status.credentials.rotation.sshKeypair.phase is not 'Prepared'"))
		}

	case v1beta1constants.OperationRotateCAStart, v1beta1constants.OperationRotateCAStartWithoutWorkersRollout:
		if !isShootReadyForRotationStart(shoot.Status.LastOperation) {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start CA rotation if shoot was not yet created successfully or is not ready for reconciliation"))
		}
		if phase := helper.GetShootCARotationPhase(shoot.Status.Credentials); len(phase) > 0 && phase != core.RotationCompleted {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start CA rotation if .status.credentials.rotation.certificateAuthorities.phase is not 'Completed'"))
		}
		allErrs = append(allErrs, validatePendingWorkerUpdates(shoot, fldPath, "CA rotation")...)

	case v1beta1constants.OperationRotateCAComplete:
		if helper.GetShootCARotationPhase(shoot.Status.Credentials) != core.RotationPrepared {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot complete CA rotation if .status.credentials.rotation.certificateAuthorities.phase is not 'Prepared'"))
		}

	case v1beta1constants.OperationRotateServiceAccountKeyStart, v1beta1constants.OperationRotateServiceAccountKeyStartWithoutWorkersRollout:
		if !isShootReadyForRotationStart(shoot.Status.LastOperation) {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start service account key rotation if shoot was not yet created successfully or is not ready for reconciliation"))
		}
		if phase := helper.GetShootServiceAccountKeyRotationPhase(shoot.Status.Credentials); len(phase) > 0 && phase != core.RotationCompleted {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start service account key rotation if .status.credentials.rotation.serviceAccountKey.phase is not 'Completed'"))
		}
		allErrs = append(allErrs, validatePendingWorkerUpdates(shoot, fldPath, "service account key rotation")...)

	case v1beta1constants.OperationRotateServiceAccountKeyComplete:
		if helper.GetShootServiceAccountKeyRotationPhase(shoot.Status.Credentials) != core.RotationPrepared {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot complete service account key rotation if .status.credentials.rotation.serviceAccountKey.phase is not 'Prepared'"))
		}

	case v1beta1constants.OperationRotateETCDEncryptionKey, v1beta1constants.OperationRotateETCDEncryptionKeyStart:
		if !isShootReadyForRotationStart(shoot.Status.LastOperation) {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start ETCD encryption key rotation if shoot was not yet created successfully or is not ready for reconciliation"))
		}
		if phase := helper.GetShootETCDEncryptionKeyRotationPhase(shoot.Status.Credentials); len(phase) > 0 && phase != core.RotationCompleted {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot start ETCD encryption key rotation if .status.credentials.rotation.etcdEncryptionKey.phase is not 'Completed'"))
		}
	case v1beta1constants.OperationRotateETCDEncryptionKeyComplete:
		if helper.GetShootETCDEncryptionKeyRotationPhase(shoot.Status.Credentials) != core.RotationPrepared {
			allErrs = append(allErrs, field.Forbidden(fldPath, "cannot complete ETCD encryption key rotation if .status.credentials.rotation.etcdEncryptionKey.phase is not 'Prepared'"))
		}
	}

	if strings.HasPrefix(operation, v1beta1constants.OperationRotateRolloutWorkers) {
		if caPhase, serviceAccountKeyPhase := helper.GetShootCARotationPhase(shoot.Status.Credentials), helper.GetShootServiceAccountKeyRotationPhase(shoot.Status.Credentials); caPhase != core.RotationWaitingForWorkersRollout && serviceAccountKeyPhase != core.RotationWaitingForWorkersRollout {
			allErrs = append(allErrs, field.Forbidden(fldPath, "either .status.credentials.rotation.certificateAuthorities.phase or .status.credentials.rotation.serviceAccountKey.phase must be in 'WaitingForWorkersRollout' in order to trigger workers rollout"))
		}

		poolNames := strings.Split(strings.TrimPrefix(operation, v1beta1constants.OperationRotateRolloutWorkers+"="), ",")
		if len(poolNames) == 0 || sets.New(poolNames...).Has("") {
			allErrs = append(allErrs, field.Required(fldPath, "must provide at least one pool name via "+v1beta1constants.OperationRotateRolloutWorkers+"=<poolName1>[,<poolName2>,...]"))
		}

		names := sets.New[string]()
		for _, poolName := range poolNames {
			if names.Has(poolName) {
				allErrs = append(allErrs, field.Duplicate(fldPath, "pool name "+poolName+" was specified multiple times"))
			}
			names.Insert(poolName)

			if !slices.ContainsFunc(shoot.Spec.Provider.Workers, func(worker core.Worker) bool {
				return worker.Name == poolName
			}) {
				allErrs = append(allErrs, field.Invalid(fldPath, poolName, "worker pool name "+poolName+" does not exist in .spec.provider.workers[]"))
			}
		}
	}
	if strings.HasPrefix(operation, v1beta1constants.OperationRolloutWorkers) {
		allErrs = append(allErrs, validateOperationRolloutWorkers(operation, shoot, fldPath)...)
	}

	return allErrs
}

func validateOperationRolloutWorkers(operation string, shoot *core.Shoot, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	// Normalise representation of pool names
	poolNames := strings.Split(strings.TrimPrefix(operation, v1beta1constants.OperationRolloutWorkers+"="), ",")
	if len(poolNames) == 0 || sets.New(poolNames...).Has("") {
		allErrs = append(allErrs, field.Required(fldPath, "must provide either '*' or at least one pool name via "+v1beta1constants.OperationRolloutWorkers+"=<poolName1>[,<poolName2>,...]"))
	}
	if len(poolNames) == 1 && poolNames[0] == "*" {
		poolNames = make([]string, 0, len(shoot.Spec.Provider.Workers))
		for _, worker := range shoot.Spec.Provider.Workers {
			poolNames = append(poolNames, worker.Name)
		}
	}
	if sets.New(poolNames...).Has("*") {
		allErrs = append(allErrs, field.Forbidden(fldPath, "if '*' is provided, no other pool names are allowed"))
	}

	// Validate list of pool names. When a '*' was provided, there won't be any duplicates
	// but we still want to check if any of them are using in-place update strategy.
	names := sets.New[string]()
	for _, poolName := range poolNames {
		if names.Has(poolName) {
			allErrs = append(allErrs, field.Duplicate(fldPath, "pool name "+poolName+" was specified multiple times"))
		}
		names.Insert(poolName)

		workerIndex := slices.IndexFunc(shoot.Spec.Provider.Workers, func(worker core.Worker) bool {
			return worker.Name == poolName
		})
		if workerIndex == -1 {
			allErrs = append(allErrs, field.Invalid(fldPath, poolName, "worker pool name "+poolName+" does not exist in .spec.provider.workers[]"))
		} else if worker := shoot.Spec.Provider.Workers[workerIndex]; helper.IsUpdateStrategyInPlace(worker.UpdateStrategy) {
			allErrs = append(allErrs, field.Invalid(fldPath, poolName, "worker pool "+poolName+" is using in-place update strategy; manual worker pool rollout is not supported for such pools"))
		}
	}

	return allErrs
}

// validatePendingWorkerUpdates checks if there are pending workers rollouts in the Shoot's status and returns an error if any are found.
func validatePendingWorkerUpdates(shoot *core.Shoot, fldPath *field.Path, operation string) field.ErrorList {
	allErrs := field.ErrorList{}

	forbiddenPendingWorkerUpdatesMessageTemplate := "cannot start %s if status.inPlaceUpdates.pendingWorkerUpdates.%s is not empty"
	if shoot.Status.InPlaceUpdates != nil && shoot.Status.InPlaceUpdates.PendingWorkerUpdates != nil {
		if len(shoot.Status.InPlaceUpdates.PendingWorkerUpdates.AutoInPlaceUpdate) > 0 {
			allErrs = append(allErrs, field.Forbidden(fldPath, fmt.Sprintf(forbiddenPendingWorkerUpdatesMessageTemplate, operation, "autoInPlaceUpdate")))
		}
		if len(shoot.Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate) > 0 {
			allErrs = append(allErrs, field.Forbidden(fldPath, fmt.Sprintf(forbiddenPendingWorkerUpdatesMessageTemplate, operation, "manualInPlaceUpdate")))
		}
	}

	return allErrs
}

// ValidateForceDeletion validates the addition of force-deletion annotation on the Shoot.
func ValidateForceDeletion(newShoot, oldShoot *core.Shoot) field.ErrorList {
	var (
		fldPath               = field.NewPath("metadata", "annotations").Key(v1beta1constants.AnnotationConfirmationForceDeletion)
		allErrs               = field.ErrorList{}
		oldNeedsForceDeletion = helper.ShootNeedsForceDeletion(oldShoot)
		newNeedsForceDeletion = helper.ShootNeedsForceDeletion(newShoot)
	)

	if !newNeedsForceDeletion && oldNeedsForceDeletion {
		allErrs = append(allErrs, field.Forbidden(fldPath, "force-deletion annotation cannot be removed once set"))
		return allErrs
	}

	if newNeedsForceDeletion && !oldNeedsForceDeletion {
		if newShoot.DeletionTimestamp == nil {
			allErrs = append(allErrs, field.Forbidden(fldPath, "force-deletion annotation cannot be set when Shoot deletionTimestamp is nil"))
		}

		errorCodePresent := false
		for _, lastError := range newShoot.Status.LastErrors {
			if errorCodesAllowingForceDeletion.HasAny(lastError.Codes...) {
				errorCodePresent = true
				break
			}
		}
		if !errorCodePresent {
			allErrs = append(allErrs, field.Forbidden(fldPath, fmt.Sprintf("force-deletion annotation cannot be set when Shoot status does not contain one of these error codes: %v", sets.List(errorCodesAllowingForceDeletion))))
		}
	}

	return allErrs
}

// ValidateInPlaceUpdates validates the updates of the worker pools with in-place update strategy of a Shoot.
func ValidateInPlaceUpdates(newShoot, oldShoot *core.Shoot) field.ErrorList {
	allErrs := field.ErrorList{}

	// Allow the update without validation if the force-update annotation is present.
	if kubernetesutils.HasMetaDataAnnotation(newShoot, v1beta1constants.GardenerOperation, v1beta1constants.ShootOperationForceInPlaceUpdate) {
		return allErrs
	}

	if newShoot.Status.InPlaceUpdates == nil || newShoot.Status.InPlaceUpdates.PendingWorkerUpdates == nil {
		return allErrs
	}

	pendingWorkerNames := sets.New[string]()
	pendingWorkerNames.Insert(newShoot.Status.InPlaceUpdates.PendingWorkerUpdates.AutoInPlaceUpdate...)
	pendingWorkerNames.Insert(newShoot.Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate...)

	oldControlPlaneKubernetesVersion, err := semver.NewVersion(oldShoot.Spec.Kubernetes.Version)
	if err != nil {
		allErrs = append(allErrs, field.Forbidden(field.NewPath("spec", "kubernetes", "version"), fmt.Sprintf("failed to parse old control plane kubernetes version: %v", err)))
	}

	newControlPlaneKubernetesVersion, err := semver.NewVersion(newShoot.Spec.Kubernetes.Version)
	if err != nil {
		allErrs = append(allErrs, field.Forbidden(field.NewPath("spec", "kubernetes", "version"), fmt.Sprintf("failed to parse new control plane kubernetes version: %v", err)))
	}

	if len(allErrs) > 0 {
		return allErrs
	}

	for i, worker := range newShoot.Spec.Provider.Workers {
		if !helper.IsUpdateStrategyInPlace(worker.UpdateStrategy) {
			continue
		}

		if !pendingWorkerNames.Has(worker.Name) {
			continue
		}

		var (
			oldWorker core.Worker
			idxPath   = field.NewPath("spec", "provider", "workers").Index(i)
		)

		oldWorkerIndex := slices.IndexFunc(oldShoot.Spec.Provider.Workers, func(ow core.Worker) bool {
			oldWorker = ow
			return ow.Name == worker.Name
		})

		if oldWorkerIndex == -1 {
			continue
		}

		oldWorkerIndexPath := field.NewPath("spec", "provider", "workers").Index(oldWorkerIndex)

		oldKubernetesVersion, err := helper.CalculateEffectiveKubernetesVersion(oldControlPlaneKubernetesVersion, oldWorker.Kubernetes)
		if err != nil {
			allErrs = append(allErrs, field.Forbidden(oldWorkerIndexPath, fmt.Sprintf("failed to calculate effective kubernetes version for old worker: %v", err)))
			continue
		}
		newKubernetesVersion, err := helper.CalculateEffectiveKubernetesVersion(newControlPlaneKubernetesVersion, worker.Kubernetes)
		if err != nil {
			allErrs = append(allErrs, field.Forbidden(idxPath, fmt.Sprintf("failed to calculate effective kubernetes version for new worker: %v", err)))
			continue
		}

		oldKubeletConfig := helper.CalculateEffectiveKubeletConfiguration(oldShoot.Spec.Kubernetes.Kubelet, oldWorker.Kubernetes)
		newKubeletConfig := helper.CalculateEffectiveKubeletConfiguration(newShoot.Spec.Kubernetes.Kubelet, worker.Kubernetes)

		if !apiequality.Semantic.DeepEqual(oldWorker, worker) || !oldKubernetesVersion.Equal(newKubernetesVersion) || !apiequality.Semantic.DeepEqual(oldKubeletConfig, newKubeletConfig) {
			allErrs = append(allErrs, field.Forbidden(idxPath, fmt.Sprintf("the worker pool %q is currently undergoing an in-place update. No changes are allowed to the worker pool, the Shoot Kubernetes version, or the Shoot kubelet configuration. You can force an update with annotating the Shoot with '%s=%s'", worker.Name, v1beta1constants.GardenerOperation, v1beta1constants.ShootOperationForceInPlaceUpdate)))
		}
	}

	return allErrs
}

// ValidateShootHAConfig enforces that both annotation and HA spec are not set together.
func ValidateShootHAConfig(shoot *core.Shoot) field.ErrorList {
	allErrs := field.ErrorList{}
	allErrs = append(allErrs, validateHAShootControlPlaneConfigurationValue(shoot)...)
	return allErrs
}

// ValidateShootHAConfigUpdate validates the HA shoot control plane configuration.
func ValidateShootHAConfigUpdate(newShoot, oldShoot *core.Shoot) field.ErrorList {
	allErrs := field.ErrorList{}
	allErrs = append(allErrs, validateShootHAControlPlaneSpecUpdate(newShoot, oldShoot, field.NewPath("spec.controlPlane"))...)
	return allErrs
}

func validateControlPlaneZones(controlPlane *core.ControlPlane, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if controlPlane == nil || len(controlPlane.Zones) == 0 {
		return allErrs
	}

	usedZones := sets.New[string]()
	for i, zone := range controlPlane.Zones {
		if usedZones.Has(zone) {
			allErrs = append(allErrs, field.Duplicate(fldPath.Child("zones").Index(i), zone))
		}
		usedZones.Insert(zone)
	}

	if controlPlane.HighAvailability != nil &&
		controlPlane.HighAvailability.FailureTolerance.Type == core.FailureToleranceTypeZone {
		if len(usedZones) != 3 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("zones"), controlPlane.Zones, "exactly 3 unique zones must be specified when failure tolerance type is 'zone'"))
		}
	} else {
		if len(usedZones) != 1 {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("zones"), controlPlane.Zones, "exactly 1 zone must be specified when failure tolerance type is not 'zone'"))
		}
	}

	return allErrs
}

func validateControlPlaneZonesUpdate(newControlPlane, oldControlPlane *core.ControlPlane, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	oldZones := controlPlaneZones(oldControlPlane)
	newZones := controlPlaneZones(newControlPlane)

	if slices.Equal(oldZones, newZones) {
		return allErrs
	}

	// Allow clearing zones (e.g., to remove a pin before upgrading to zone HA when allowZonePinning was revoked).
	if len(newZones) == 0 {
		return allErrs
	}

	// Allow expanding zones from 1 to 3 when upgrading from non-'zone' to 'zone' failure tolerance.
	oldIsZoneHA := oldControlPlane != nil && oldControlPlane.HighAvailability != nil &&
		oldControlPlane.HighAvailability.FailureTolerance.Type == core.FailureToleranceTypeZone
	newIsZoneHA := newControlPlane != nil && newControlPlane.HighAvailability != nil &&
		newControlPlane.HighAvailability.FailureTolerance.Type == core.FailureToleranceTypeZone
	if !oldIsZoneHA && newIsZoneHA && len(oldZones) > 0 {
		newZonesSet := sets.New(newZones...)
		for _, zone := range oldZones {
			if !newZonesSet.Has(zone) {
				allErrs = append(allErrs, field.Forbidden(fldPath.Child("zones"), "existing zones cannot be removed when expanding for zone failure tolerance upgrade"))
				return allErrs
			}
		}
		return allErrs
	}

	allErrs = append(allErrs, field.Forbidden(fldPath.Child("zones"), "field is immutable"))
	return allErrs
}

func controlPlaneZones(controlPlane *core.ControlPlane) []string {
	if controlPlane == nil {
		return nil
	}
	return controlPlane.Zones
}

func validateSelfHostedShootControlPlane(shoot *core.Shoot, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	controlPlaneWorker := helper.ControlPlaneWorkerPoolForShoot(shoot.Spec.Provider.Workers)
	if controlPlaneWorker == nil {
		return allErrs
	}

	var (
		controlPlaneWorkerIdx = slices.IndexFunc(shoot.Spec.Provider.Workers, func(w core.Worker) bool { return w.ControlPlane != nil })
		workerPath            = fldPath.Child("provider", "workers").Index(controlPlaneWorkerIdx)
	)

	if controlPlaneWorker.Minimum != controlPlaneWorker.Maximum {
		allErrs = append(allErrs, field.Invalid(workerPath.Child("minimum"), controlPlaneWorker.Minimum, "control plane worker pool must have minimum=maximum"))
	}

	// For AutoInPlaceUpdate, nodes are updated in place, so no surge is possible (maxSurge=0) and exactly one node
	// may be unavailable at a time (maxUnavailable=1) to keep etcd quorum. This is independent of high availability.
	// ManualInPlaceUpdate forbids both fields (enforced by the general worker validation).
	if ptr.Deref(controlPlaneWorker.UpdateStrategy, "") == core.AutoInPlaceUpdate {
		if controlPlaneWorker.MaxSurge == nil || controlPlaneWorker.MaxSurge.IntValue() != 0 {
			allErrs = append(allErrs, field.Invalid(workerPath.Child("maxSurge"), controlPlaneWorker.MaxSurge, "control plane worker pool must have maxSurge=0 when update strategy is AutoInPlaceUpdate"))
		}
		if controlPlaneWorker.MaxUnavailable == nil || controlPlaneWorker.MaxUnavailable.IntValue() != 1 {
			allErrs = append(allErrs, field.Invalid(workerPath.Child("maxUnavailable"), controlPlaneWorker.MaxUnavailable, "control plane worker pool must have maxUnavailable=1 when update strategy is AutoInPlaceUpdate"))
		}
	}

	if shoot.Spec.ControlPlane == nil || shoot.Spec.ControlPlane.HighAvailability == nil {
		if controlPlaneWorker.Maximum != 1 {
			allErrs = append(allErrs, field.Invalid(workerPath.Child("maximum"), controlPlaneWorker.Maximum, "control plane worker pool must have maximum=1 when high availability is not configured"))
		}
		return allErrs
	}

	if controlPlaneWorker.Maximum != 3 {
		allErrs = append(allErrs, field.Invalid(workerPath.Child("maximum"), controlPlaneWorker.Maximum, "control plane worker pool must have maximum=3 when high availability is configured"))
	}

	// For rolling updates, MCM must bring up a healthy new node before terminating an old one to protect etcd
	// quorum, hence maxUnavailable=0. maxSurge equals the number of zones (one MachineDeployment per zone, surge
	// split equally) to allow one surging node per zone.
	if !helper.IsUpdateStrategyInPlace(controlPlaneWorker.UpdateStrategy) {
		neededMaxSurge := max(1, len(controlPlaneWorker.Zones))
		if controlPlaneWorker.MaxSurge == nil || controlPlaneWorker.MaxSurge.IntValue() != neededMaxSurge {
			allErrs = append(allErrs, field.Invalid(workerPath.Child("maxSurge"), controlPlaneWorker.MaxSurge, fmt.Sprintf("control plane worker pool must have maxSurge=%d when high availability is configured", neededMaxSurge)))
		}
		if controlPlaneWorker.MaxUnavailable == nil || controlPlaneWorker.MaxUnavailable.IntValue() != 0 {
			allErrs = append(allErrs, field.Invalid(workerPath.Child("maxUnavailable"), controlPlaneWorker.MaxUnavailable, "control plane worker pool must have maxUnavailable=0 when high availability is configured"))
		}
	}

	if shoot.Spec.ControlPlane.HighAvailability.FailureTolerance.Type == core.FailureToleranceTypeZone && len(controlPlaneWorker.Zones) != 3 {
		allErrs = append(allErrs, field.Invalid(workerPath.Child("zones"), controlPlaneWorker.Zones, "control plane worker pool must have exactly 3 zones when failure tolerance type is zone"))
	}

	return allErrs
}

func validateHAShootControlPlaneConfigurationValue(shoot *core.Shoot) field.ErrorList {
	allErrs := field.ErrorList{}
	if shoot.Spec.ControlPlane != nil && shoot.Spec.ControlPlane.HighAvailability != nil {
		allErrs = append(allErrs, ValidateFailureToleranceTypeValue(shoot.Spec.ControlPlane.HighAvailability.FailureTolerance.Type, field.NewPath("spec", "controlPlane", "highAvailability", "failureTolerance", "type"))...)
	}
	return allErrs
}

func validateShootHAControlPlaneSpecUpdate(newShoot, oldShoot *core.Shoot, fldPath *field.Path) field.ErrorList {
	var (
		allErrs          = field.ErrorList{}
		shootIsScheduled = newShoot.Spec.SeedName != nil

		oldVal, newVal core.FailureToleranceType
		oldValExists   bool
	)

	if oldShoot.Spec.ControlPlane != nil && oldShoot.Spec.ControlPlane.HighAvailability != nil {
		oldVal = oldShoot.Spec.ControlPlane.HighAvailability.FailureTolerance.Type
		oldValExists = true
	}

	if newShoot.Spec.ControlPlane != nil && newShoot.Spec.ControlPlane.HighAvailability != nil {
		newVal = newShoot.Spec.ControlPlane.HighAvailability.FailureTolerance.Type
		// TODO(@aaronfern): remove this validation of not allowing scale-up to HA while hibernated when https://github.com/gardener/etcd-druid/issues/589 is resolved
		if !oldValExists && helper.IsShootInHibernation(newShoot) {
			allErrs = append(allErrs, field.Forbidden(fldPath.Child("highAvailability", "failureTolerance", "type"), "Shoot is currently hibernated and cannot be scaled up to HA. Please make sure your cluster has woken up before scaling it up to HA"))
		}
	}

	if oldValExists && shootIsScheduled {
		// If the HighAvailability field is already set for the shoot then enforce that it cannot be changed.
		allErrs = append(allErrs, apivalidation.ValidateImmutableField(newVal, oldVal, fldPath.Child("highAvailability", "failureTolerance", "type"))...)
	}

	return allErrs
}

func isShootReadyForRotationStart(lastOperation *core.LastOperation) bool {
	if lastOperation == nil {
		return false
	}
	if lastOperation.Type == core.LastOperationTypeCreate && lastOperation.State == core.LastOperationStateSucceeded {
		return true
	}
	if lastOperation.Type == core.LastOperationTypeRestore && lastOperation.State == core.LastOperationStateSucceeded {
		return true
	}
	return lastOperation.Type == core.LastOperationTypeReconcile
}

func getResourcesForEncryption(apiServerConfig *core.KubeAPIServerConfig) []schema.GroupResource {
	var resources []schema.GroupResource

	if apiServerConfig != nil && apiServerConfig.EncryptionConfig != nil {
		for _, res := range apiServerConfig.EncryptionConfig.Resources {
			resources = append(resources, schema.ParseGroupResource(res))
		}
	}

	return resources
}

// ValidateControlPlaneAutoscaling validates the given auto-scaling configuration.
func ValidateControlPlaneAutoscaling(autoscaling *core.ControlPlaneAutoscaling, minRequired corev1.ResourceList, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if autoscaling != nil {
		if len(autoscaling.MinAllowed) == 0 {
			allErrs = append(allErrs, field.Required(fldPath.Child("minAllowed"), "must provide minAllowed"))
			return allErrs
		}

		allowedResources := sets.New(corev1.ResourceCPU, corev1.ResourceMemory)
		for resource, quantity := range autoscaling.MinAllowed {
			resourcePath := fldPath.Child("minAllowed", resource.String())
			if !allowedResources.Has(resource) {
				allErrs = append(allErrs, field.NotSupported(resourcePath, resource, allowedResources.UnsortedList()))
			}

			if minValue, ok := minRequired[resource]; ok && quantity.Cmp(minValue) < 0 {
				allErrs = append(allErrs, field.Invalid(resourcePath, quantity, fmt.Sprintf("value must be bigger than >= %s", minValue.String())))
			}

			allErrs = append(allErrs, kubernetescorevalidation.ValidateResourceQuantityValue(resource.String(), quantity, resourcePath)...)
			allErrs = append(allErrs, validateResourceQuantityResolution(resource, quantity, resourcePath)...)
		}
	}

	return allErrs
}

// validateResourceQuantityResolution validates that the given quantity does not exceed the resolution supported by
// the `vpa.k8s.io` admission webhook, i.e., that CPU quantities are a whole number of milli CPUs and memory
// quantities are a whole number of bytes. Otherwise, the VerticalPodAutoscaler resource created from this value
// would be rejected by the webhook, causing the reconciliation to fail.
// See https://github.com/kubernetes/autoscaler/blob/9344916ae8eb013904419cbb4844f468e8b7cd73/vertical-pod-autoscaler/pkg/admission-controller/resource/vpa/validation.go#L343-L367
// (validateResourceResolution, unexported).
func validateResourceQuantityResolution(resourceName corev1.ResourceName, quantity resource.Quantity, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	switch resourceName {
	case corev1.ResourceCPU:
		if _, precisionPreserved := quantity.AsScale(resource.Milli); !precisionPreserved {
			allErrs = append(allErrs, field.Invalid(fldPath, quantity.String(), "must be a whole number of milli CPUs"))
		}
	case corev1.ResourceMemory:
		if _, precisionPreserved := quantity.AsScale(resource.Scale(0)); !precisionPreserved {
			allErrs = append(allErrs, field.Invalid(fldPath, quantity.String(), "must be a whole number of bytes"))
		}
	}

	return allErrs
}

// sysctlKeyRegex is used to validate the key of a sysctl
var sysctlKeyRegex = regexp.MustCompile(`^(?:(?:[a-zA-Z0-9-][a-zA-Z0-9_/-]*|\*)\.)*[a-zA-Z0-9_/-]*[a-zA-Z0-9]$`)

// ValidateSysctls validates sysctls for valid keys and non-empty values
func ValidateSysctls(sysctls map[string]string, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	for sysctlKey, sysctlValue := range sysctls {
		if !sysctlKeyRegex.MatchString(sysctlKey) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child(sysctlKey), sysctlKey, fmt.Sprintf("sysctl key must must match regex %q", sysctlKeyRegex)))
		}

		// sysctl keys translate to files in /proc/sys and hence, the limits in
		// include/linux/limits.h (NAME_MAX = 255 and PATH_MAX = 4096) apply
		maxPathLen := 4096 - len("/proc/sys/")

		if len(sysctlKey) > maxPathLen {
			allErrs = append(allErrs, field.TooLong(fldPath.Child(sysctlKey), sysctlKey, maxPathLen))
		}

		for subkey := range strings.SplitSeq(sysctlKey, ".") {
			if len(subkey) > 255 {
				allErrs = append(allErrs, field.Invalid(fldPath.Child(sysctlKey), subkey, "sub key of sysctl must not exceed 255 bytes"))
			}
		}

		if len(sysctlValue) == 0 {
			allErrs = append(allErrs, field.Required(fldPath.Child(sysctlKey), "sysctl requires a non-empty value"))
		}
	}

	return allErrs
}

func validateCredentialAutoRotationPeriod(rotationPeriod *metav1.Duration, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if rotationPeriod != nil && rotationPeriod.Duration != 0 && (rotationPeriod.Duration < 30*time.Minute || rotationPeriod.Duration > 90*24*time.Hour) {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("rotationPeriod"), rotationPeriod.Duration.String(), "value must be either 0 to disable rotation or between 30m and 90d"))
	}

	return allErrs
}
