// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package controllerinstallation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/component-base/featuregate"
	podsecurityadmissionapi "k8s.io/pod-security-admission/api"
	"k8s.io/utils/clock"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1 "github.com/gardener/gardener/pkg/apis/core/v1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/controllerutils"
	"github.com/gardener/gardener/pkg/features"
	ctrlinstutils "github.com/gardener/gardener/pkg/gardenlet/controller/controllerinstallation/utils"
	"github.com/gardener/gardener/pkg/utils"
	chartutils "github.com/gardener/gardener/pkg/utils/chart"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	gardenletutils "github.com/gardener/gardener/pkg/utils/gardener/gardenlet"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
	"github.com/gardener/gardener/pkg/utils/managedresources"
	netutils "github.com/gardener/gardener/pkg/utils/net"
	"github.com/gardener/gardener/pkg/utils/oci"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
)

const finalizerName = "core.gardener.cloud/controllerinstallation"

const usablePortsRangeSize = 5

// RequeueDurationWhenResourceDeletionStillPresent is the duration used for requeuing when owned resources are still in
// the process of being deleted when deleting a ControllerInstallation.
var RequeueDurationWhenResourceDeletionStillPresent = 5 * time.Second

// Reconciler reconciles ControllerInstallations and deploys them into the seed cluster or the self-hosted shoot cluster.
type Reconciler struct {
	GardenClient          client.Client
	GardenConfig          *rest.Config
	SeedClientSet         kubernetes.Interface
	HelmRegistry          oci.Interface
	Config                gardenletconfigv1alpha1.GardenletConfiguration
	Clock                 clock.Clock
	Identity              *gardencorev1beta1.Gardener
	GardenClusterIdentity string
	GardenNamespace       string
	// BootstrapControlPlaneNode controls whether the pods are used to bootstrap a control plane node. If set to true,
	// they are deployed to the host network. In addition, all taints are tolerated to make sure they can get deployed
	// to nodes even when they are not ready yet. Furthermore, the replicas are set to 1 and a usable port range is
	// provided.
	BootstrapControlPlaneNode bool
	// SelfHostedShootMeta holds the namespace and name of the self-hosted shoot. When set, this reconciler runs in the
	// context of a self-hosted shoot (e.g., in gardenadm or in the shoot gardenlet).
	SelfHostedShootMeta *types.NamespacedName
}

// Reconcile reconciles ControllerInstallations and deploys them into the seed cluster or the self-hosted shoot cluster.
func (r *Reconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	gardenCtx := ctx

	seedCtx, cancel := controllerutils.GetChildReconciliationContext(ctx, controllerutils.DefaultReconciliationTimeout)
	defer cancel()

	controllerInstallation := &gardencorev1beta1.ControllerInstallation{}
	if err := r.GardenClient.Get(gardenCtx, request.NamespacedName, controllerInstallation); err != nil {
		if apierrors.IsNotFound(err) {
			log.V(1).Info("Object is gone, stop reconciling")
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, fmt.Errorf("error retrieving object from store: %w", err)
	}

	if controllerInstallation.Spec.SeedRef == nil && r.SelfHostedShootMeta == nil {
		return reconcile.Result{}, nil
	}

	if controllerInstallation.DeletionTimestamp != nil {
		return r.delete(gardenCtx, seedCtx, log, controllerInstallation)
	}
	return r.reconcile(gardenCtx, seedCtx, log, controllerInstallation)
}

func (r *Reconciler) reconcile(
	gardenCtx context.Context,
	seedCtx context.Context,
	log logr.Logger,
	controllerInstallation *gardencorev1beta1.ControllerInstallation,
) (
	reconcile.Result,
	error,
) {
	if !controllerutil.ContainsFinalizer(controllerInstallation, finalizerName) {
		log.Info("Adding finalizer")
		if err := controllerutils.AddFinalizersViaMetadataSubresource(gardenCtx, r.GardenClient, controllerInstallation, finalizerName); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed to add finalizer: %w", err)
		}
	}

	var (
		conditionValid     = v1beta1helper.GetOrInitConditionWithClock(r.Clock, controllerInstallation.Status.Conditions, gardencorev1beta1.ControllerInstallationValid)
		conditionInstalled = v1beta1helper.GetOrInitConditionWithClock(r.Clock, controllerInstallation.Status.Conditions, gardencorev1beta1.ControllerInstallationInstalled)
	)

	defer func() {
		if err := patchConditions(gardenCtx, r.GardenClient, controllerInstallation, conditionValid, conditionInstalled); err != nil {
			log.Error(err, "Failed to patch conditions")
		}
	}()

	controllerRegistration := &gardencorev1beta1.ControllerRegistration{}
	if err := r.GardenClient.Get(gardenCtx, client.ObjectKey{Name: controllerInstallation.Spec.RegistrationRef.Name}, controllerRegistration); err != nil {
		if apierrors.IsNotFound(err) {
			conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionFalse, "RegistrationNotFound", fmt.Sprintf("Referenced ControllerRegistration does not exist: %+v", err))
		} else {
			conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionUnknown, "RegistrationReadError", fmt.Sprintf("Referenced ControllerRegistration cannot be read: %+v", err))
		}
		return reconcile.Result{}, err
	}

	var seed *gardencorev1beta1.Seed
	if controllerInstallation.Spec.SeedRef != nil {
		seed = &gardencorev1beta1.Seed{ObjectMeta: metav1.ObjectMeta{Name: controllerInstallation.Spec.SeedRef.Name}}
		if err := r.GardenClient.Get(gardenCtx, client.ObjectKeyFromObject(seed), seed); err != nil {
			if apierrors.IsNotFound(err) {
				conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionFalse, "SeedNotFound", fmt.Sprintf("Referenced Seed does not exist: %+v", err))
			} else {
				conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionUnknown, "SeedReadError", fmt.Sprintf("Referenced Seed cannot be read: %+v", err))
			}
			return reconcile.Result{}, err
		}
	} else if r.SelfHostedShootMeta != nil {
		// The self-hosted shoot might be a Seed as well - we don't know and have to check.
		seed = &gardencorev1beta1.Seed{ObjectMeta: metav1.ObjectMeta{Name: r.SelfHostedShootMeta.Name}}
		if err := r.GardenClient.Get(gardenCtx, client.ObjectKeyFromObject(seed), seed); err != nil {
			if !apierrors.IsNotFound(err) {
				return reconcile.Result{}, fmt.Errorf("failed while checking if self-hosted shoot is a seed: %w", err)
			}
			seed = nil
		}
	}

	var shoot *gardencorev1beta1.Shoot
	if r.SelfHostedShootMeta != nil {
		shoot = &gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Name: r.SelfHostedShootMeta.Name, Namespace: r.SelfHostedShootMeta.Namespace}}
		if err := r.GardenClient.Get(gardenCtx, client.ObjectKeyFromObject(shoot), shoot); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed reading self-hosted Shoot: %w", err)
		}
	}

	controllerDeployment := &gardencorev1.ControllerDeployment{}
	if deploymentRef := controllerInstallation.Spec.DeploymentRef; deploymentRef != nil {
		if err := r.GardenClient.Get(gardenCtx, client.ObjectKey{Name: deploymentRef.Name}, controllerDeployment); err != nil {
			return reconcile.Result{}, err
		}
		if controllerDeployment.Helm == nil {
			return reconcile.Result{}, nil
		}
	}

	var helmValues map[string]any
	if controllerDeployment.Helm != nil && controllerDeployment.Helm.Values != nil {
		if err := json.Unmarshal(controllerDeployment.Helm.Values.Raw, &helmValues); err != nil {
			conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionFalse, "ChartInformationInvalid", fmt.Sprintf("chart values cannot be unmarshalled: %+v", err))
			return reconcile.Result{}, err
		}
	}

	helmValues, err := chartutils.RenderHelmValues(gardenCtx, r.GardenClient, helmValues, v1beta1constants.GardenNamespace, controllerDeployment.Resources)
	if err != nil {
		conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionFalse, "RenderingHelmValuesFailed", fmt.Sprintf("helm values cannot be rendered: %+v", err))
		return reconcile.Result{}, err
	}

	isGarden, err := gardenletutils.ClusterIsGarden(seedCtx, r.SeedClientSet.Client())
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("failed checking whether the cluster is a garden runtime cluster: %w", err)
	}

	isSeed, err := gardenletutils.ClusterIsSeed(seedCtx, r.SeedClientSet.Client())
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("failed checking whether the cluster is a seed cluster: %w", err)
	}

	isShoot, err := gardenletutils.ClusterIsShoot(seedCtx, r.SeedClientSet.Client())
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("failed checking whether the cluster is a shoot cluster: %w", err)
	}

	namespace := getNamespaceForControllerInstallation(controllerInstallation)
	if _, err := controllerutils.GetAndCreateOrMergePatch(seedCtx, r.SeedClientSet.Client(), namespace, func() error {
		metav1.SetMetaDataLabel(&namespace.ObjectMeta, v1beta1constants.GardenRole, v1beta1constants.GardenRoleExtension)
		metav1.SetMetaDataLabel(&namespace.ObjectMeta, v1beta1constants.LabelControllerRegistrationName, controllerRegistration.Name)
		metav1.SetMetaDataLabel(&namespace.ObjectMeta, resourcesv1alpha1.HighAvailabilityConfigConsider, "true")
		if seed != nil {
			metav1.SetMetaDataAnnotation(&namespace.ObjectMeta, resourcesv1alpha1.HighAvailabilityConfigZones, strings.Join(seed.Spec.Provider.Zones, ","))
		} else if shoot != nil {
			zones := sets.New[string]()
			for _, pool := range shoot.Spec.Provider.Workers {
				if pool.ControlPlane != nil || v1beta1helper.SystemComponentsAllowed(&pool) {
					zones.Insert(pool.Zones...)
				}
			}
			if len(zones) > 0 {
				metav1.SetMetaDataAnnotation(&namespace.ObjectMeta, resourcesv1alpha1.HighAvailabilityConfigZones, strings.Join(sets.List(zones), ","))
			}
		}

		if isGarden {
			metav1.SetMetaDataLabel(&namespace.ObjectMeta, v1beta1constants.LabelNetworkPolicyAccessTargetAPIServer, "allowed")
		}

		if r.SelfHostedShootMeta != nil {
			metav1.SetMetaDataLabel(&namespace.ObjectMeta, resourcesv1alpha1.SystemComponentsConfigConsider, "true")
		}

		if podSecurityEnforce, ok := controllerInstallation.Annotations[v1beta1constants.AnnotationPodSecurityEnforce]; ok {
			metav1.SetMetaDataLabel(&namespace.ObjectMeta, podsecurityadmissionapi.EnforceLevelLabel, podSecurityEnforce)
		} else {
			delete(namespace.Labels, podsecurityadmissionapi.EnforceLevelLabel)
		}

		return nil
	}); err != nil {
		return reconcile.Result{}, err
	}

	if seed != nil && seed.Status.ClusterIdentity == nil {
		return reconcile.Result{}, fmt.Errorf("cluster-identity of seed %q not set", seed.Name)
	}

	var (
		injectGardenKubeconfig            = ptr.Deref(controllerDeployment.InjectGardenKubeconfig, false)
		genericGardenKubeconfigSecretName string
	)

	if injectGardenKubeconfig {
		genericGardenKubeconfigSecretName, err = r.reconcileGenericGardenKubeconfig(seedCtx, namespace.Name)
		if err != nil {
			return reconcile.Result{}, fmt.Errorf("failed to reconcile generic garden kubeconfig: %w", err)
		}
	}

	var gardenAccessSecret *gardenerutils.AccessSecret
	if r.SelfHostedShootMeta != nil {
		gardenAccessSecret = gardenerutils.NewGardenAccessSecret("extension", namespace.Name).
			WithServiceAccountName(gardenerutils.ExtensionShootServiceAccountName(r.SelfHostedShootMeta.Name, controllerInstallation.Name)).
			WithServiceAccountNamespace(r.SelfHostedShootMeta.Namespace).
			WithServiceAccountLabels(map[string]string{v1beta1constants.LabelControllerRegistrationName: controllerRegistration.Name})
	} else {
		gardenAccessSecret = gardenerutils.NewGardenAccessSecret("extension", namespace.Name).
			WithServiceAccountName(v1beta1constants.ExtensionGardenServiceAccountPrefix + controllerInstallation.Name).
			WithServiceAccountLabels(map[string]string{v1beta1constants.LabelControllerRegistrationName: controllerRegistration.Name}).
			WithServiceAccountNamespace(gardenerutils.ComputeGardenNamespace(seed.Name))
	}

	featureToEnabled := make(map[featuregate.Feature]bool)
	for feature := range features.DefaultFeatureGate.GetAll() {
		featureToEnabled[feature] = features.DefaultFeatureGate.Enabled(feature)
	}

	clusterTypes := map[string]bool{
		v1beta1constants.ClusterTypeGardenRuntimeCluster:   isGarden,
		v1beta1constants.ClusterTypeSeedCluster:            isSeed,
		v1beta1constants.ClusterTypeSelfHostedShootCluster: r.SelfHostedShootMeta != nil,
		v1beta1constants.ClusterTypeShootCluster:           isShoot,
	}

	// Mix-in some standard values for garden and seed.
	gardenerMap := map[string]any{
		"version":      r.Identity.Version,
		"clusterTypes": clusterTypes,
		"garden": map[string]any{
			"clusterIdentity": r.GardenClusterIdentity,
		},
		"gardenlet": map[string]any{
			"featureGates": featureToEnabled,
		},
	}

	if seed != nil {
		var (
			volumeProvider  string
			volumeProviders []gardencorev1beta1.SeedVolumeProvider
		)

		if seed.Spec.Volume != nil {
			volumeProviders = seed.Spec.Volume.Providers
			if len(seed.Spec.Volume.Providers) > 0 {
				volumeProvider = seed.Spec.Volume.Providers[0].Name
			}
		}

		seedValues := map[string]any{
			"name":            seed.Name,
			"clusterIdentity": *seed.Status.ClusterIdentity,
			"annotations":     seed.Annotations,
			"labels":          seed.Labels,
			"provider":        seed.Spec.Provider.Type,
			"region":          seed.Spec.Provider.Region,
			"volumeProvider":  volumeProvider,
			"volumeProviders": volumeProviders,
			"protected":       v1beta1helper.TaintsHave(seed.Spec.Taints, gardencorev1beta1.SeedTaintProtected),
			"visible":         seed.Spec.Settings.Scheduling.Visible,
			"taints":          seed.Spec.Taints,
			"networks":        seed.Spec.Networks,
			"blockCIDRs":      seed.Spec.Networks.BlockCIDRs,
			"spec":            seed.Spec,
		}

		if seed.Spec.Ingress != nil {
			seedValues["ingressDomain"] = &seed.Spec.Ingress.Domain
		}

		gardenerMap["seed"] = seedValues
	}

	if r.SelfHostedShootMeta != nil {
		shootValues := map[string]any{
			"name":        shoot.Name,
			"namespace":   shoot.Namespace,
			"labels":      shoot.Labels,
			"annotations": shoot.Annotations,
			"spec":        shoot.Spec,
		}

		if shoot.Status.ClusterIdentity != nil {
			shootValues["clusterIdentity"] = *shoot.Status.ClusterIdentity
		}

		gardenerMap["shoot"] = shootValues
	}

	if genericGardenKubeconfigSecretName != "" {
		gardenerMap["garden"].(map[string]any)["genericKubeconfigSecretName"] = genericGardenKubeconfigSecretName
	}

	gardenerValues := map[string]any{"gardener": gardenerMap}

	if r.BootstrapControlPlaneNode {
		ports, err := r.CalculateUsablePorts()
		if err != nil {
			return reconcile.Result{}, fmt.Errorf("failed to calculate usable ports: %w", err)
		}
		gardenerValues["usablePorts"] = ports
	}

	archive := controllerDeployment.Helm.RawChart
	if len(archive) == 0 {
		var err error
		archive, err = r.HelmRegistry.Pull(seedCtx, controllerDeployment.Helm.OCIRepository)
		if err != nil {
			conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionFalse, "OCIChartCannotBePulled", fmt.Sprintf("chart pulling process failed: %+v", err))
			return reconcile.Result{}, err
		}
	}

	release, err := r.SeedClientSet.ChartRenderer().RenderArchive(archive, controllerRegistration.Name, namespace.Name, utils.MergeMaps(helmValues, gardenerValues))
	if err != nil {
		conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionFalse, "ChartCannotBeRendered", fmt.Sprintf("chart rendering process failed: %+v", err))
		return reconcile.Result{}, err
	}
	conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionTrue, "RegistrationValid", "chart could be rendered successfully.")
	secretData := release.AsSecretData()

	mustInjectGardenKubeconfig, err := gardenerutils.NeedsGardenKubeconfig(injectGardenKubeconfig, secretData)
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("failed to check whether garden kubeconfig injection is needed: %w", err)
	}

	if mustInjectGardenKubeconfig {
		log.Info("Reconciling garden access secret")
		if err := gardenAccessSecret.Reconcile(seedCtx, r.SeedClientSet.Client()); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed to reconcile garden access secret: %w", err)
		}

		if err := gardenerutils.MutateObjectsInSecretData(
			secretData,
			namespace.Name,
			[]string{appsv1.GroupName, batchv1.GroupName},
			// Inject generic kubeconfig
			func(obj runtime.Object) error {
				if !gardenerutils.ObjectEnablesGardenKubeconfig(obj) {
					return nil
				}
				return gardenerutils.InjectGenericGardenKubeconfig(obj, genericGardenKubeconfigSecretName, gardenAccessSecret.Secret.Name, gardenerutils.VolumeMountPathGenericGardenKubeconfig)
			},
		); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed to inject garden access secrets: %w", err)
		}
	} else {
		log.Info("Deleting garden access secret")
		if err := r.SeedClientSet.Client().Delete(seedCtx, gardenAccessSecret.Secret); client.IgnoreNotFound(err) != nil {
			return reconcile.Result{}, fmt.Errorf("failed to delete garden access secret: %w", err)
		}
	}

	mutators := []func(runtime.Object) error{r.MutateSpecForSelfHostedShootExtensions}
	if seed != nil {
		mutators = append([]func(runtime.Object) error{func(obj runtime.Object) error {
			return kubernetesutils.VisitPodSpec(obj, func(podSpec *corev1.PodSpec) {
				kubernetesutils.VisitContainers(podSpec, func(container *corev1.Container) {
					kubernetesutils.AddEnvVar(container, corev1.EnvVar{
						Name:  v1beta1constants.EnvSeedName,
						Value: seed.Name,
					}, true)
				})
			})
		}}, mutators...)
	}
	if shoot != nil {
		mutators = append([]func(runtime.Object) error{func(obj runtime.Object) error {
			return kubernetesutils.VisitPodSpec(obj, func(podSpec *corev1.PodSpec) {
				kubernetesutils.VisitContainers(podSpec, func(container *corev1.Container) {
					kubernetesutils.AddEnvVar(container, corev1.EnvVar{
						Name:  v1beta1constants.EnvShootName,
						Value: shoot.Name,
					}, true)
					kubernetesutils.AddEnvVar(container, corev1.EnvVar{
						Name:  v1beta1constants.EnvShootNamespace,
						Value: shoot.Namespace,
					}, true)
				})
			})
		}}, mutators...)
	}

	if err := gardenerutils.MutateObjectsInSecretData(
		secretData,
		namespace.Name,
		[]string{appsv1.GroupName, batchv1.GroupName},
		mutators...,
	); err != nil {
		return reconcile.Result{}, fmt.Errorf("failed to inject garden access secrets: %w", err)
	}

	// Custom permission garden ServiceAccounts are only supported for seeds since self-hosted shoot gardenlets may only
	// create `extension-shoot--` prefixed ServiceAccounts in the garden cluster.
	if r.SelfHostedShootMeta == nil {
		if err := gardenerutils.MutateObjectsInSecretData(
			secretData,
			namespace.Name,
			[]string{corev1.GroupName},
			r.MutateCustomPermissionGardenAccessSecret(controllerInstallation),
		); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed mutating custom permission garden access secrets: %w", err)
		}

		// TODO(rfranzke): Remove this migration code after v1.160 has been released.
		if err := r.DeleteStaleCustomPermissionGardenServiceAccounts(gardenCtx, log, controllerInstallation, seed, secretData); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed deleting stale custom permission garden ServiceAccounts: %w", err)
		}
	}

	managedResourceName := gardenerutils.ManagedResourceNameForControllerInstallation(controllerInstallation)

	if err := managedresources.Create(
		seedCtx,
		r.SeedClientSet.Client(),
		r.GardenNamespace,
		managedResourceName,
		map[string]string{
			ctrlinstutils.LabelKeyControllerInstallationName: controllerInstallation.Name,
			ctrlinstutils.LabelKeyControllerRegistrationName: controllerInstallation.Spec.RegistrationRef.Name,
		},
		false,
		v1beta1constants.SeedResourceManagerClass,
		secretData,
		nil,
		nil,
		nil,
	); err != nil {
		conditionInstalled = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionInstalled, gardencorev1beta1.ConditionFalse, "InstallationFailed", fmt.Sprintf("Creation of ManagedResource %q failed: %+v", managedResourceName, err))
		return reconcile.Result{}, err
	}

	if conditionInstalled.Status == gardencorev1beta1.ConditionUnknown {
		// initially set condition to Pending
		// care controller will update condition based on 'ResourcesApplied' condition of ManagedResource
		conditionInstalled = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionInstalled, gardencorev1beta1.ConditionFalse, "InstallationPending", fmt.Sprintf("Installation of ManagedResource %q is still pending.", managedResourceName))
	}

	return reconcile.Result{}, nil
}

func (r *Reconciler) delete(
	gardenCtx context.Context,
	seedCtx context.Context,
	log logr.Logger,
	controllerInstallation *gardencorev1beta1.ControllerInstallation,
) (
	reconcile.Result,
	error,
) {
	var (
		newConditions      = v1beta1helper.MergeConditions(controllerInstallation.Status.Conditions, v1beta1helper.InitConditionWithClock(r.Clock, gardencorev1beta1.ControllerInstallationValid), v1beta1helper.InitConditionWithClock(r.Clock, gardencorev1beta1.ControllerInstallationInstalled))
		conditionValid     = newConditions[0]
		conditionInstalled = newConditions[1]
	)

	defer func() {
		if err := patchConditions(gardenCtx, r.GardenClient, controllerInstallation, conditionValid, conditionInstalled); client.IgnoreNotFound(err) != nil {
			log.Error(err, "Failed to patch conditions")
		}
	}()

	var seed *gardencorev1beta1.Seed
	if controllerInstallation.Spec.SeedRef != nil {
		seed = &gardencorev1beta1.Seed{ObjectMeta: metav1.ObjectMeta{Name: controllerInstallation.Spec.SeedRef.Name}}
		if err := r.GardenClient.Get(gardenCtx, client.ObjectKeyFromObject(seed), seed); err != nil {
			if apierrors.IsNotFound(err) {
				conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionFalse, "SeedNotFound", fmt.Sprintf("Referenced Seed does not exist: %+v", err))
			} else {
				conditionValid = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionValid, gardencorev1beta1.ConditionUnknown, "SeedReadError", fmt.Sprintf("Referenced Seed cannot be read: %+v", err))
			}
			return reconcile.Result{}, err
		}
	}

	managedResourceName := gardenerutils.ManagedResourceNameForControllerInstallation(controllerInstallation)

	mr := &resourcesv1alpha1.ManagedResource{
		ObjectMeta: metav1.ObjectMeta{
			Name:      managedResourceName,
			Namespace: r.GardenNamespace,
		},
	}

	if err := client.IgnoreNotFound(managedresources.Delete(seedCtx, r.SeedClientSet.Client(), mr.Namespace, mr.Name, false)); err != nil {
		log.Info("Deletion of ManagedResource and its secrets failed", "managedResource", client.ObjectKeyFromObject(mr))
		conditionInstalled = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionInstalled, gardencorev1beta1.ConditionFalse, "DeletionFailed", fmt.Sprintf("Deletion of ManagedResource %q and its secrets failed: %+v", managedResourceName, err))
		return reconcile.Result{}, err
	}

	if err := r.SeedClientSet.Client().Get(seedCtx, client.ObjectKeyFromObject(mr), mr); err == nil {
		log.Info("Deletion of ManagedResource is still pending", "managedResource", client.ObjectKeyFromObject(mr))
		msg := fmt.Sprintf("Deletion of ManagedResource %q is still pending.", managedResourceName)
		conditionInstalled = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionInstalled, gardencorev1beta1.ConditionFalse, "DeletionPending", msg)
		return reconcile.Result{RequeueAfter: RequeueDurationWhenResourceDeletionStillPresent}, nil
	} else if !apierrors.IsNotFound(err) {
		conditionInstalled = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionInstalled, gardencorev1beta1.ConditionFalse, "DeletionFailed", fmt.Sprintf("Deletion of ManagedResource %q failed: %+v", managedResourceName, err))
		return reconcile.Result{}, err
	}

	namespace := getNamespaceForControllerInstallation(controllerInstallation)
	if err := r.SeedClientSet.Client().Delete(seedCtx, namespace); err == nil || apierrors.IsConflict(err) {
		log.Info("Deletion of Namespace is still pending", "namespace", client.ObjectKeyFromObject(namespace))

		msg := fmt.Sprintf("Deletion of Namespace %q is still pending.", namespace.Name)
		conditionInstalled = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionInstalled, gardencorev1beta1.ConditionFalse, "DeletionPending", msg)
		return reconcile.Result{RequeueAfter: RequeueDurationWhenResourceDeletionStillPresent}, nil
	} else if !apierrors.IsNotFound(err) {
		conditionInstalled = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionInstalled, gardencorev1beta1.ConditionFalse, "DeletionFailed", fmt.Sprintf("Deletion of Namespace %q failed: %+v", namespace.Name, err))
		return reconcile.Result{}, err
	}

	conditionInstalled = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionInstalled, gardencorev1beta1.ConditionFalse, "DeletionSuccessful", "Deletion of old resources succeeded.")

	var gardenClusterServiceAccount *corev1.ServiceAccount
	if r.SelfHostedShootMeta != nil {
		gardenClusterServiceAccount = &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
			Name:      gardenerutils.ExtensionShootServiceAccountName(r.SelfHostedShootMeta.Name, controllerInstallation.Name),
			Namespace: r.SelfHostedShootMeta.Namespace,
		}}
	} else {
		gardenClusterServiceAccount = &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
			Name:      v1beta1constants.ExtensionGardenServiceAccountPrefix + controllerInstallation.Name,
			Namespace: gardenerutils.ComputeGardenNamespace(seed.Name),
		}}
	}
	if err := r.GardenClient.Delete(gardenCtx, gardenClusterServiceAccount); client.IgnoreNotFound(err) != nil {
		conditionInstalled = v1beta1helper.UpdatedConditionWithClock(r.Clock, conditionInstalled, gardencorev1beta1.ConditionFalse, "DeletionFailed", fmt.Sprintf("Deletion of ServiceAccount %q in garden cluster failed: %+v", client.ObjectKeyFromObject(gardenClusterServiceAccount), err))
		return reconcile.Result{}, err
	}

	if controllerutil.ContainsFinalizer(controllerInstallation, finalizerName) {
		log.Info("Removing finalizer")
		if err := controllerutils.RemoveFinalizersViaMetadataSubresource(gardenCtx, r.GardenClient, controllerInstallation, finalizerName); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed to remove finalizer: %w", err)
		}
	}

	return reconcile.Result{}, nil
}

func patchConditions(ctx context.Context, c client.StatusClient, controllerInstallation *gardencorev1beta1.ControllerInstallation, conditions ...gardencorev1beta1.Condition) error {
	patch := client.StrategicMergeFrom(controllerInstallation.DeepCopy())
	controllerInstallation.Status.Conditions = v1beta1helper.MergeConditions(controllerInstallation.Status.Conditions, conditions...)
	return c.Status().Patch(ctx, controllerInstallation, patch)
}

func getNamespaceForControllerInstallation(controllerInstallation *gardencorev1beta1.ControllerInstallation) *corev1.Namespace {
	return &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: gardenerutils.NamespaceNameForControllerInstallation(controllerInstallation),
		},
	}
}

// MutateCustomPermissionGardenAccessSecret returns a mutator for custom permission garden access secrets (operator-authored
// ones whose ServiceAccount name is not prefixed with `extension-`). It suffixes the ServiceAccount name with the
// ControllerInstallation name and labels the ServiceAccount with the ControllerRegistration name. This anchors their
// provenance so that the gardener-controller-manager can verify them before binding them to extension ClusterRoles, while
// keeping them unprefixed so that they do not inherit the gardenlet permissions.
func (r *Reconciler) MutateCustomPermissionGardenAccessSecret(controllerInstallation *gardencorev1beta1.ControllerInstallation) func(runtime.Object) error {
	return func(obj runtime.Object) error {
		secret, ok := obj.(*corev1.Secret)
		if !ok {
			return nil
		}
		if secret.Labels[resourcesv1alpha1.ResourceManagerClass] != resourcesv1alpha1.ResourceManagerClassGarden ||
			secret.Labels[resourcesv1alpha1.ResourceManagerPurpose] != resourcesv1alpha1.LabelPurposeTokenRequest {
			return nil
		}

		serviceAccountName := secret.Annotations[resourcesv1alpha1.ServiceAccountName]
		if serviceAccountName == "" ||
			strings.HasPrefix(serviceAccountName, v1beta1constants.ExtensionGardenServiceAccountPrefix) {
			return nil
		}

		if _, controllerInstallationName, ok := gardenerutils.ParseCustomPermissionGardenServiceAccountName(serviceAccountName); !ok || controllerInstallationName != controllerInstallation.Name {
			metav1.SetMetaDataAnnotation(&secret.ObjectMeta, resourcesv1alpha1.ServiceAccountName, gardenerutils.CustomPermissionGardenServiceAccountName(serviceAccountName, controllerInstallation.Name))
		}

		var serviceAccountLabels map[string]string
		if labelsJSON := secret.Annotations[resourcesv1alpha1.ServiceAccountLabels]; labelsJSON != "" {
			if err := json.Unmarshal([]byte(labelsJSON), &serviceAccountLabels); err != nil {
				return fmt.Errorf("failed unmarshalling ServiceAccount labels of secret %s: %w", client.ObjectKeyFromObject(secret), err)
			}
		}

		labelsJSON, err := json.Marshal(utils.MergeStringMaps(serviceAccountLabels, map[string]string{v1beta1constants.LabelControllerRegistrationName: controllerInstallation.Spec.RegistrationRef.Name}))
		if err != nil {
			return fmt.Errorf("failed marshalling ServiceAccount labels of secret %s: %w", client.ObjectKeyFromObject(secret), err)
		}
		metav1.SetMetaDataAnnotation(&secret.ObjectMeta, resourcesv1alpha1.ServiceAccountLabels, string(labelsJSON))
		return nil
	}
}

// DeleteStaleCustomPermissionGardenServiceAccounts deletes the formerly unsuffixed custom permission garden
// ServiceAccounts which gardenlet created before it started suffixing their names (see
// MutateCustomPermissionGardenAccessSecret).
// TODO(rfranzke): Remove this migration code after v1.160 has been released.
func (r *Reconciler) DeleteStaleCustomPermissionGardenServiceAccounts(
	gardenCtx context.Context,
	log logr.Logger,
	controllerInstallation *gardencorev1beta1.ControllerInstallation,
	seed *gardencorev1beta1.Seed,
	secretData map[string][]byte,
) error {
	return gardenerutils.MutateObjectsInSecretData(
		secretData,
		gardenerutils.NamespaceNameForControllerInstallation(controllerInstallation),
		[]string{corev1.GroupName},
		func(obj runtime.Object) error {
			secret, ok := obj.(*corev1.Secret)
			if !ok {
				return nil
			}
			if secret.Labels[resourcesv1alpha1.ResourceManagerClass] != resourcesv1alpha1.ResourceManagerClassGarden ||
				secret.Labels[resourcesv1alpha1.ResourceManagerPurpose] != resourcesv1alpha1.LabelPurposeTokenRequest {
				return nil
			}

			serviceAccountName := secret.Annotations[resourcesv1alpha1.ServiceAccountName]
			if strings.HasPrefix(serviceAccountName, v1beta1constants.ExtensionGardenServiceAccountPrefix) {
				return nil
			}

			unsuffixedName, _, ok := gardenerutils.ParseCustomPermissionGardenServiceAccountName(serviceAccountName)
			if !ok {
				return nil
			}

			namespace := secret.Annotations[resourcesv1alpha1.ServiceAccountNamespace]
			if namespace == "" {
				namespace = gardenerutils.ComputeGardenNamespace(seed.Name)
			}

			log.Info("Deleting stale custom permission garden ServiceAccount", "serviceAccountName", unsuffixedName, "serviceAccountNamespace", namespace)
			if err := r.GardenClient.Delete(gardenCtx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: unsuffixedName, Namespace: namespace}}); client.IgnoreNotFound(err) != nil {
				return fmt.Errorf("failed deleting stale custom permission garden ServiceAccount %s/%s: %w", namespace, unsuffixedName, err)
			}
			return nil
		},
	)
}

func (r *Reconciler) reconcileGenericGardenKubeconfig(ctx context.Context, namespace string) (string, error) {
	var address *string

	if gcc := r.Config.GardenClientConnection; gcc != nil {
		address = gcc.GardenClusterAddress
	}

	restConfig := gardenerutils.PrepareGardenClientRestConfig(r.GardenConfig, address)

	kubeconfig, err := clientcmd.Write(clientcmdapi.Config{
		Clusters: map[string]*clientcmdapi.Cluster{"garden": {
			Server:                   restConfig.Host,
			InsecureSkipTLSVerify:    restConfig.Insecure,
			CertificateAuthorityData: restConfig.CAData,
		}},
		AuthInfos: map[string]*clientcmdapi.AuthInfo{"extension": {
			TokenFile: gardenerutils.PathGardenToken,
		}},
		Contexts: map[string]*clientcmdapi.Context{"garden": {
			Cluster:  "garden",
			AuthInfo: "extension",
		}},
		CurrentContext: "garden",
	})
	if err != nil {
		return "", fmt.Errorf("failed to serialize generic garden kubeconfig: %w", err)
	}

	kubeconfigSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      v1beta1constants.SecretNameGenericGardenKubeconfig,
			Namespace: namespace,
		},
		Data: map[string][]byte{
			secretsutils.DataKeyKubeconfig: kubeconfig,
		},
	}

	utilruntime.Must(kubernetesutils.MakeUnique(kubeconfigSecret))

	return kubeconfigSecret.Name, client.IgnoreAlreadyExists(r.SeedClientSet.Client().Create(ctx, kubeconfigSecret))
}

// MutateSpecForSelfHostedShootExtensions adapts host network, replicas, tolerations and usable ports range for
// self-hosted shoot clusters if necessary.
func (r *Reconciler) MutateSpecForSelfHostedShootExtensions(obj runtime.Object) error {
	if r.SelfHostedShootMeta == nil {
		return nil
	}

	if r.BootstrapControlPlaneNode {
		if deployment, ok := obj.(*appsv1.Deployment); ok {
			deployment.Spec.Replicas = new(int32(1))
			deployment.Spec.Strategy.Type = appsv1.RecreateDeploymentStrategyType
			deployment.Spec.Strategy.RollingUpdate = nil
		}
	}

	return kubernetesutils.VisitPodSpec(obj, func(podSpec *corev1.PodSpec) {
		if r.BootstrapControlPlaneNode {
			podSpec.HostNetwork = r.BootstrapControlPlaneNode
			kubernetesutils.InjectKubernetesServiceHostEnv(podSpec.InitContainers, "localhost")
			kubernetesutils.InjectKubernetesServiceHostEnv(podSpec.Containers, "localhost")

			// Pin to the control plane node: in bootstrap mode the pods talk to the API server via 'localhost', which only works there.
			if podSpec.NodeSelector == nil {
				podSpec.NodeSelector = map[string]string{}
			}
			podSpec.NodeSelector[v1beta1constants.LabelNodeRoleControlPlane] = ""

			// extensions must even start on unready nodes in order to deploy the CNI plugin (nodes only become ready
			// when networking is available)
			podSpec.Tolerations = append(podSpec.Tolerations, corev1.Toleration{Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule})
		}

		podSpec.Tolerations = append(podSpec.Tolerations, corev1.Toleration{Key: "node-role.kubernetes.io/control-plane", Operator: corev1.TolerationOpExists})
	})
}

// CalculateUsablePorts returns the next usable port range for the next controller installation.
func (r *Reconciler) CalculateUsablePorts() ([]int, error) {
	var ports []int
	for range usablePortsRangeSize {
		p, _, err := netutils.SuggestPort("")
		if err != nil {
			return nil, fmt.Errorf("failed to find a usable port: %w", err)
		}
		ports = append(ports, p)
	}
	return ports, nil
}
