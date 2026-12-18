// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package helper

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/utils"
	versionutils "github.com/gardener/gardener/pkg/utils/version"
)

// HibernationIsEnabled checks if the given shoot's desired state is hibernated.
func HibernationIsEnabled(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.Spec.Hibernation != nil && shoot.Spec.Hibernation.Enabled != nil && *shoot.Spec.Hibernation.Enabled
}

// IsShootInHibernation checks if the given shoot is in hibernation or is waking up.
func IsShootInHibernation(shoot *gardencorev1beta1.Shoot) bool {
	if shoot.Spec.Hibernation != nil && shoot.Spec.Hibernation.Enabled != nil {
		return *shoot.Spec.Hibernation.Enabled || shoot.Status.IsHibernated
	}

	return shoot.Status.IsHibernated
}

// ShootWantsClusterAutoscaler checks if the given Shoot needs a cluster autoscaler.
// This is determined by checking whether one of the Shoot workers has a different
// Maximum than Minimum.
func ShootWantsClusterAutoscaler(shoot *gardencorev1beta1.Shoot) bool {
	return slices.ContainsFunc(shoot.Spec.Provider.Workers, func(worker gardencorev1beta1.Worker) bool {
		return worker.Maximum > worker.Minimum
	})
}

// ShootWantsVerticalPodAutoscaler checks if the given Shoot needs a VPA.
func ShootWantsVerticalPodAutoscaler(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.Spec.Kubernetes.VerticalPodAutoscaler != nil && shoot.Spec.Kubernetes.VerticalPodAutoscaler.Enabled
}

// ShootIgnoresAlerts checks if the alerts for the annotated shoot cluster should be ignored.
func ShootIgnoresAlerts(shoot *gardencorev1beta1.Shoot) bool {
	ignore := false
	if value, ok := shoot.Annotations[v1beta1constants.AnnotationShootIgnoreAlerts]; ok {
		ignore, _ = strconv.ParseBool(value)
	}
	return ignore
}

// ShootWantsAlertManager checks if the given shoot specification requires an alert manager.
func ShootWantsAlertManager(shoot *gardencorev1beta1.Shoot) bool {
	return !ShootIgnoresAlerts(shoot) && shoot.Spec.Monitoring != nil && shoot.Spec.Monitoring.Alerting != nil && len(shoot.Spec.Monitoring.Alerting.EmailReceivers) > 0
}

// ShootUsesUnmanagedDNS returns true if the shoot's DNS section is marked as 'unmanaged'.
func ShootUsesUnmanagedDNS(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.Spec.DNS != nil && len(shoot.Spec.DNS.Providers) > 0 && shoot.Spec.DNS.Providers[0].Type != nil && *shoot.Spec.DNS.Providers[0].Type == "unmanaged"
}

// ShootNeedsForceDeletion determines whether a Shoot should be force deleted or not.
func ShootNeedsForceDeletion(shoot *gardencorev1beta1.Shoot) bool {
	if shoot == nil {
		return false
	}

	value, ok := shoot.Annotations[v1beta1constants.AnnotationConfirmationForceDeletion]
	if !ok {
		return false
	}

	forceDelete, _ := strconv.ParseBool(value)
	return forceDelete
}

// ShootSchedulingProfile returns the scheduling profile of the given Shoot.
func ShootSchedulingProfile(shoot *gardencorev1beta1.Shoot) *gardencorev1beta1.SchedulingProfile {
	if shoot.Spec.Kubernetes.KubeScheduler != nil {
		return shoot.Spec.Kubernetes.KubeScheduler.Profile
	}
	return nil
}

// IsHAControlPlaneConfigured returns true if HA configuration for the shoot control plane has been set.
func IsHAControlPlaneConfigured(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.Spec.ControlPlane != nil && shoot.Spec.ControlPlane.HighAvailability != nil
}

// IsHAVPNEnabled checks if the shoot has HA VPN enabled.
func IsHAVPNEnabled(shoot *gardencorev1beta1.Shoot) bool {
	if shoot == nil {
		return false
	}

	haVPN := IsHAControlPlaneConfigured(shoot)
	if haVPNEnabled, err := strconv.ParseBool(shoot.GetAnnotations()[v1beta1constants.ShootAlphaControlPlaneHAVPN]); err == nil {
		haVPN = haVPNEnabled
	}

	return haVPN
}

// IsMultiZonalShootControlPlane checks if the shoot should have a multi-zonal control plane.
func IsMultiZonalShootControlPlane(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.Spec.ControlPlane != nil && shoot.Spec.ControlPlane.HighAvailability != nil && shoot.Spec.ControlPlane.HighAvailability.FailureTolerance.Type == gardencorev1beta1.FailureToleranceTypeZone
}

// IsWorkerless checks if the shoot has zero workers.
func IsWorkerless(shoot *gardencorev1beta1.Shoot) bool {
	return len(shoot.Spec.Provider.Workers) == 0
}

// ShootEnablesSSHAccess returns true if ssh access to worker nodes should be allowed for the given shoot.
func ShootEnablesSSHAccess(shoot *gardencorev1beta1.Shoot) bool {
	return !IsWorkerless(shoot) &&
		(shoot.Spec.Provider.WorkersSettings == nil || shoot.Spec.Provider.WorkersSettings.SSHAccess == nil || shoot.Spec.Provider.WorkersSettings.SSHAccess.Enabled)
}

// GetFailureToleranceType determines the failure tolerance type of the given shoot.
func GetFailureToleranceType(shoot *gardencorev1beta1.Shoot) *gardencorev1beta1.FailureToleranceType {
	if shoot.Spec.ControlPlane != nil && shoot.Spec.ControlPlane.HighAvailability != nil {
		return &shoot.Spec.ControlPlane.HighAvailability.FailureTolerance.Type
	}
	return nil
}

// GetShootCARotationPhase returns the specified shoot CA rotation phase or an empty string
func GetShootCARotationPhase(credentials *gardencorev1beta1.ShootCredentials) gardencorev1beta1.CredentialsRotationPhase {
	if credentials != nil && credentials.Rotation != nil && credentials.Rotation.CertificateAuthorities != nil {
		return credentials.Rotation.CertificateAuthorities.Phase
	}
	return ""
}

// MutateShootCARotation mutates the .status.credentials.rotation.certificateAuthorities field based on the provided
// mutation function. If the field is nil then it is initialized.
func MutateShootCARotation(shoot *gardencorev1beta1.Shoot, f func(*gardencorev1beta1.CARotation)) {
	if f == nil {
		return
	}

	if shoot.Status.Credentials == nil {
		shoot.Status.Credentials = &gardencorev1beta1.ShootCredentials{}
	}
	if shoot.Status.Credentials.Rotation == nil {
		shoot.Status.Credentials.Rotation = &gardencorev1beta1.ShootCredentialsRotation{}
	}
	if shoot.Status.Credentials.Rotation.CertificateAuthorities == nil {
		shoot.Status.Credentials.Rotation.CertificateAuthorities = &gardencorev1beta1.CARotation{}
	}

	f(shoot.Status.Credentials.Rotation.CertificateAuthorities)
}

// GetShootSSHKeypairRotationPhase returns the specified shoot SSH keypair rotation phase or an empty string.
func GetShootSSHKeypairRotationPhase(credentials *gardencorev1beta1.ShootCredentials) gardencorev1beta1.CredentialsRotationPhase {
	if credentials != nil && credentials.Rotation != nil && credentials.Rotation.SSHKeypair != nil && credentials.Rotation.SSHKeypair.Phase != nil {
		return *credentials.Rotation.SSHKeypair.Phase
	}
	return ""
}

// MutateShootSSHKeypairRotation mutates the .status.credentials.rotation.sshKeypair field based on the provided
// mutation function. If the field is nil then it is initialized.
func MutateShootSSHKeypairRotation(shoot *gardencorev1beta1.Shoot, f func(*gardencorev1beta1.ShootSSHKeypairRotation)) {
	if f == nil {
		return
	}

	if shoot.Status.Credentials == nil {
		shoot.Status.Credentials = &gardencorev1beta1.ShootCredentials{}
	}
	if shoot.Status.Credentials.Rotation == nil {
		shoot.Status.Credentials.Rotation = &gardencorev1beta1.ShootCredentialsRotation{}
	}
	if shoot.Status.Credentials.Rotation.SSHKeypair == nil {
		shoot.Status.Credentials.Rotation.SSHKeypair = &gardencorev1beta1.ShootSSHKeypairRotation{}
	}

	f(shoot.Status.Credentials.Rotation.SSHKeypair)
}

// IsShootSSHKeypairRotationInitiationTimeAfterLastCompletionTime returns true when the lastInitiationTime in the
// .status.credentials.rotation.sshKeypair field is newer than the lastCompletionTime. This is also true if the
// lastCompletionTime is unset.
func IsShootSSHKeypairRotationInitiationTimeAfterLastCompletionTime(credentials *gardencorev1beta1.ShootCredentials) bool {
	if credentials == nil ||
		credentials.Rotation == nil ||
		credentials.Rotation.SSHKeypair == nil ||
		credentials.Rotation.SSHKeypair.LastInitiationTime == nil {
		return false
	}

	return credentials.Rotation.SSHKeypair.LastCompletionTime == nil ||
		credentials.Rotation.SSHKeypair.LastCompletionTime.Before(credentials.Rotation.SSHKeypair.LastInitiationTime)
}

// MutateObservabilityRotation mutates the .status.credentials.rotation.observability field based on the provided
// mutation function. If the field is nil then it is initialized.
func MutateObservabilityRotation(shoot *gardencorev1beta1.Shoot, f func(*gardencorev1beta1.ObservabilityRotation)) {
	if f == nil {
		return
	}

	if shoot.Status.Credentials == nil {
		shoot.Status.Credentials = &gardencorev1beta1.ShootCredentials{}
	}
	if shoot.Status.Credentials.Rotation == nil {
		shoot.Status.Credentials.Rotation = &gardencorev1beta1.ShootCredentialsRotation{}
	}
	if shoot.Status.Credentials.Rotation.Observability == nil {
		shoot.Status.Credentials.Rotation.Observability = &gardencorev1beta1.ObservabilityRotation{}
	}

	f(shoot.Status.Credentials.Rotation.Observability)
}

// IsShootObservabilityRotationInitiationTimeAfterLastCompletionTime returns true when the lastInitiationTime in the
// .status.credentials.rotation.observability field is newer than the lastCompletionTime. This is also true if the
// lastCompletionTime is unset.
func IsShootObservabilityRotationInitiationTimeAfterLastCompletionTime(credentials *gardencorev1beta1.ShootCredentials) bool {
	if credentials == nil ||
		credentials.Rotation == nil ||
		credentials.Rotation.Observability == nil ||
		credentials.Rotation.Observability.LastInitiationTime == nil {
		return false
	}

	return credentials.Rotation.Observability.LastCompletionTime == nil ||
		credentials.Rotation.Observability.LastCompletionTime.Before(credentials.Rotation.Observability.LastInitiationTime)
}

// GetShootServiceAccountKeyRotationPhase returns the specified shoot service account key rotation phase or an empty
// string.
func GetShootServiceAccountKeyRotationPhase(credentials *gardencorev1beta1.ShootCredentials) gardencorev1beta1.CredentialsRotationPhase {
	if credentials != nil && credentials.Rotation != nil && credentials.Rotation.ServiceAccountKey != nil {
		return credentials.Rotation.ServiceAccountKey.Phase
	}
	return ""
}

// MutateShootServiceAccountKeyRotation mutates the .status.credentials.rotation.serviceAccountKey field based on the
// provided mutation function. If the field is nil then it is initialized.
func MutateShootServiceAccountKeyRotation(shoot *gardencorev1beta1.Shoot, f func(*gardencorev1beta1.ServiceAccountKeyRotation)) {
	if f == nil {
		return
	}

	if shoot.Status.Credentials == nil {
		shoot.Status.Credentials = &gardencorev1beta1.ShootCredentials{}
	}
	if shoot.Status.Credentials.Rotation == nil {
		shoot.Status.Credentials.Rotation = &gardencorev1beta1.ShootCredentialsRotation{}
	}
	if shoot.Status.Credentials.Rotation.ServiceAccountKey == nil {
		shoot.Status.Credentials.Rotation.ServiceAccountKey = &gardencorev1beta1.ServiceAccountKeyRotation{}
	}

	f(shoot.Status.Credentials.Rotation.ServiceAccountKey)
}

// GetShootETCDEncryptionKeyRotationPhase returns the specified shoot ETCD encryption key rotation phase or an empty
// string.
func GetShootETCDEncryptionKeyRotationPhase(credentials *gardencorev1beta1.ShootCredentials) gardencorev1beta1.CredentialsRotationPhase {
	if credentials != nil && credentials.Rotation != nil && credentials.Rotation.ETCDEncryptionKey != nil {
		return credentials.Rotation.ETCDEncryptionKey.Phase
	}
	return ""
}

// MutateShootWorkerPoolRollout mutates the .status.manualWorkerPoolRollout field based on the provided mutation function.
// If any field is nil, it gets initialized.
func MutateShootWorkerPoolRollout(shoot *gardencorev1beta1.Shoot, f func(*gardencorev1beta1.ManualWorkerPoolRollout)) {
	if f == nil {
		return
	}

	if shoot.Status.ManualWorkerPoolRollout == nil {
		shoot.Status.ManualWorkerPoolRollout = &gardencorev1beta1.ManualWorkerPoolRollout{}
	}

	f(shoot.Status.ManualWorkerPoolRollout)
}

// ShouldETCDEncryptionKeyRotationBeAutoCompleteAfterPrepared returns whether the current ETCD encryption key rotation should
// be auto completed after the preparation phase has finished.
//
// Deprecated: This function will be removed in a future release. The function will be no longer needed with
// the removal `rotate-etcd-encryption-key-start` & `rotate-etcd-encryption-key-complete` annotations.
// TODO(AleksandarSavchev): Remove this after support for Kubernetes v1.33 is dropped.
func ShouldETCDEncryptionKeyRotationBeAutoCompleteAfterPrepared(credentials *gardencorev1beta1.ShootCredentials) bool {
	return credentials != nil &&
		credentials.Rotation != nil &&
		credentials.Rotation.ETCDEncryptionKey != nil &&
		ptr.Deref(credentials.Rotation.ETCDEncryptionKey.AutoCompleteAfterPrepared, false)
}

// MutateShootETCDEncryptionKeyRotation mutates the .status.credentials.rotation.etcdEncryptionKey field based on the
// provided mutation function. If the field is nil then it is initialized.
func MutateShootETCDEncryptionKeyRotation(shoot *gardencorev1beta1.Shoot, f func(*gardencorev1beta1.ETCDEncryptionKeyRotation)) {
	if f == nil {
		return
	}

	if shoot.Status.Credentials == nil {
		shoot.Status.Credentials = &gardencorev1beta1.ShootCredentials{}
	}
	if shoot.Status.Credentials.Rotation == nil {
		shoot.Status.Credentials.Rotation = &gardencorev1beta1.ShootCredentialsRotation{}
	}
	if shoot.Status.Credentials.Rotation.ETCDEncryptionKey == nil {
		shoot.Status.Credentials.Rotation.ETCDEncryptionKey = &gardencorev1beta1.ETCDEncryptionKeyRotation{}
	}

	f(shoot.Status.Credentials.Rotation.ETCDEncryptionKey)
}

// GetAllZonesFromShoot returns the set of all availability zones defined in the worker pools of the Shoot specification.
func GetAllZonesFromShoot(shoot *gardencorev1beta1.Shoot) sets.Set[string] {
	out := sets.New[string]()
	for _, worker := range shoot.Spec.Provider.Workers {
		out.Insert(worker.Zones...)
	}
	return out
}

// ShootItems provides helper functions with ShootLists
type ShootItems gardencorev1beta1.ShootList

// Union returns a set of Shoots that presents either in s or shootList
func (s *ShootItems) Union(shootItems *ShootItems) []gardencorev1beta1.Shoot {
	unionedShoots := make(map[string]gardencorev1beta1.Shoot)
	for _, s := range s.Items {
		unionedShoots[objectKey(s.Namespace, s.Name)] = s
	}

	for _, s := range shootItems.Items {
		unionedShoots[objectKey(s.Namespace, s.Name)] = s
	}

	shoots := make([]gardencorev1beta1.Shoot, 0, len(unionedShoots))
	for _, v := range unionedShoots {
		shoots = append(shoots, v)
	}

	return shoots
}

func objectKey(namespace, name string) string {
	return fmt.Sprintf("%s/%s", namespace, name)
}

// GetShootAuditPolicyConfigMapName returns the Shoot's ConfigMap reference name for the audit policy.
func GetShootAuditPolicyConfigMapName(apiServerConfig *gardencorev1beta1.KubeAPIServerConfig) string {
	if ref := GetShootAuditPolicyConfigMapRef(apiServerConfig); ref != nil {
		return ref.Name
	}
	return ""
}

// GetShootAuditPolicyConfigMapRef returns the Shoot's ConfigMap reference for the audit policy.
func GetShootAuditPolicyConfigMapRef(apiServerConfig *gardencorev1beta1.KubeAPIServerConfig) *corev1.ObjectReference {
	if apiServerConfig != nil && apiServerConfig.AuditConfig != nil && apiServerConfig.AuditConfig.AuditPolicy != nil {
		return apiServerConfig.AuditConfig.AuditPolicy.ConfigMapRef
	}
	return nil
}

// GetShootAuthenticationConfigurationConfigMapName returns the Shoot's ConfigMap reference name for the authentication
// configuration.
func GetShootAuthenticationConfigurationConfigMapName(apiServerConfig *gardencorev1beta1.KubeAPIServerConfig) string {
	if apiServerConfig != nil && apiServerConfig.StructuredAuthentication != nil {
		return apiServerConfig.StructuredAuthentication.ConfigMapName
	}
	return ""
}

// GetShootAuthorizationConfigurationConfigMapName returns the Shoot's ConfigMap reference name for the authorization
// configuration.
func GetShootAuthorizationConfigurationConfigMapName(apiServerConfig *gardencorev1beta1.KubeAPIServerConfig) string {
	if apiServerConfig != nil && apiServerConfig.StructuredAuthorization != nil {
		return apiServerConfig.StructuredAuthorization.ConfigMapName
	}
	return ""
}

// GetShootAuthorizationConfiguration returns the Shoot's authorization configuration.
func GetShootAuthorizationConfiguration(apiServerConfig *gardencorev1beta1.KubeAPIServerConfig) *gardencorev1beta1.StructuredAuthorization {
	if apiServerConfig != nil {
		return apiServerConfig.StructuredAuthorization
	}
	return nil
}

// KubeAPIServerFeatureGateDisabled returns whether the given feature gate is explicitly disabled for the kube-apiserver for the given Shoot spec.
func KubeAPIServerFeatureGateDisabled(shoot *gardencorev1beta1.Shoot, featureGate string) bool {
	kubeAPIServer := shoot.Spec.Kubernetes.KubeAPIServer
	if kubeAPIServer == nil || kubeAPIServer.FeatureGates == nil {
		return false
	}

	value, ok := kubeAPIServer.FeatureGates[featureGate]
	if !ok {
		return false
	}
	return !value
}

// KubeControllerManagerFeatureGateDisabled returns whether the given feature gate is explicitly disabled for the kube-controller-manager for the given Shoot spec.
func KubeControllerManagerFeatureGateDisabled(shoot *gardencorev1beta1.Shoot, featureGate string) bool {
	kubeControllerManager := shoot.Spec.Kubernetes.KubeControllerManager
	if kubeControllerManager == nil || kubeControllerManager.FeatureGates == nil {
		return false
	}

	value, ok := kubeControllerManager.FeatureGates[featureGate]
	if !ok {
		return false
	}
	return !value
}

// KubeProxyFeatureGateDisabled returns whether the given feature gate is disabled for the kube-proxy for the given Shoot spec.
func KubeProxyFeatureGateDisabled(shoot *gardencorev1beta1.Shoot, featureGate string) bool {
	kubeProxy := shoot.Spec.Kubernetes.KubeProxy
	if kubeProxy == nil || kubeProxy.FeatureGates == nil {
		return false
	}

	value, ok := kubeProxy.FeatureGates[featureGate]
	if !ok {
		return false
	}
	return !value
}

// ConvertShootList converts a list of Shoots to a list of pointers to Shoots.
func ConvertShootList(list []gardencorev1beta1.Shoot) []*gardencorev1beta1.Shoot {
	var result []*gardencorev1beta1.Shoot
	for i := range list {
		result = append(result, &list[i])
	}
	return result
}

// HasManagedIssuer checks if the shoot has managed issuer enabled.
func HasManagedIssuer(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.GetAnnotations()[v1beta1constants.AnnotationAuthenticationIssuer] == v1beta1constants.AnnotationAuthenticationIssuerManaged
}

// GetPurpose returns the purpose of the shoot or 'evaluation' if it's nil.
func GetPurpose(s *gardencorev1beta1.Shoot) gardencorev1beta1.ShootPurpose {
	if v := s.Spec.Purpose; v != nil {
		return *v
	}
	return gardencorev1beta1.ShootPurposeEvaluation
}

// IsTopologyAwareRoutingForShootControlPlaneEnabled returns whether the topology aware routing is enabled for the given Shoot control plane.
// Topology-aware routing is enabled when the corresponding Seed setting is enabled and the Shoot has a multi-zonal control plane.
func IsTopologyAwareRoutingForShootControlPlaneEnabled(seed *gardencorev1beta1.Seed, shoot *gardencorev1beta1.Shoot) bool {
	return SeedSettingTopologyAwareRoutingEnabled(seed.Spec.Settings) && IsMultiZonalShootControlPlane(shoot)
}

// ShootConfinesSpecUpdateRollout returns a bool.
func ShootConfinesSpecUpdateRollout(maintenance *gardencorev1beta1.Maintenance) bool {
	return maintenance != nil && maintenance.ConfineSpecUpdateRollout != nil && *maintenance.ConfineSpecUpdateRollout
}

// KubernetesDashboardEnabled returns true if the kubernetes-dashboard addon is enabled in the Shoot manifest.
func KubernetesDashboardEnabled(addons *gardencorev1beta1.Addons) bool {
	return addons != nil && addons.KubernetesDashboard != nil && addons.KubernetesDashboard.Enabled
}

// KubeProxyEnabled returns true if the kube-proxy is enabled in the Shoot manifest.
func KubeProxyEnabled(config *gardencorev1beta1.KubeProxyConfig) bool {
	return config != nil && config.Enabled != nil && *config.Enabled
}

// FindPrimaryDNSProvider finds the primary provider among the given `providers`.
// It returns the first provider if multiple candidates are found.
func FindPrimaryDNSProvider(providers []gardencorev1beta1.DNSProvider) *gardencorev1beta1.DNSProvider {
	for _, provider := range providers {
		if provider.Primary != nil && *provider.Primary {
			primaryProvider := provider
			return &primaryProvider
		}
	}
	return nil
}

// ShootDNSProviderCredentialsRefsEqual returns true when all the credentialsRefs in the `.spec.dns.providers[]` list are the
// same.
func ShootDNSProviderCredentialsRefsEqual(oldDNS, newDNS *gardencorev1beta1.DNS) bool {
	var dnsToSet = func(dns *gardencorev1beta1.DNS) sets.Set[autoscalingv1.CrossVersionObjectReference] {
		refs := sets.New[autoscalingv1.CrossVersionObjectReference]()
		if dns != nil {
			for _, provider := range dns.Providers {
				if provider.CredentialsRef != nil {
					refs.Insert(*provider.CredentialsRef)
				}
			}
		}
		return refs
	}

	return dnsToSet(oldDNS).Equal(dnsToSet(newDNS))
}

// CalculateEffectiveKubernetesVersion if a shoot has kubernetes version specified by worker group, return this,
// otherwise the shoot kubernetes version
func CalculateEffectiveKubernetesVersion(controlPlaneVersion *semver.Version, workerKubernetes *gardencorev1beta1.WorkerKubernetes) (*semver.Version, error) {
	if workerKubernetes != nil && workerKubernetes.Version != nil {
		return semver.NewVersion(*workerKubernetes.Version)
	}
	return controlPlaneVersion, nil
}

// CalculateEffectiveKubeletConfiguration returns the worker group specific kubelet configuration if available.
// Otherwise the shoot kubelet configuration is returned
func CalculateEffectiveKubeletConfiguration(shootKubelet *gardencorev1beta1.KubeletConfig, workerKubernetes *gardencorev1beta1.WorkerKubernetes) *gardencorev1beta1.KubeletConfig {
	if workerKubernetes != nil && workerKubernetes.Kubelet != nil {
		return workerKubernetes.Kubelet
	}
	return shootKubelet
}

// CalculateEffectiveSysctls returns the worker-pool-specific sysctls if set, otherwise the global
// (`.spec.provider.workersSettings.sysctls`) sysctls. There is no merge between the two.
func CalculateEffectiveSysctls(globalSysctls, workerSysctls map[string]string) map[string]string {
	if workerSysctls != nil {
		return workerSysctls
	}
	return globalSysctls
}

// GetGlobalSysctls returns the global sysctls configured in `.spec.provider.workersSettings.sysctls`, or nil if unset.
func GetGlobalSysctls(shoot *gardencorev1beta1.Shoot) map[string]string {
	if shoot.Spec.Provider.WorkersSettings != nil {
		return shoot.Spec.Provider.WorkersSettings.Sysctls
	}
	return nil
}

// SystemComponentsAllowed checks if the given worker allows system components to be scheduled onto it
func SystemComponentsAllowed(worker *gardencorev1beta1.Worker) bool {
	return worker.SystemComponents == nil || worker.SystemComponents.Allow
}

// ZonesWithSystemComponents returns the sorted list of all zones of the given worker pools which allow system
// components to be scheduled onto them and can have at least one node.
func ZonesWithSystemComponents(workers []gardencorev1beta1.Worker) []string {
	zones := sets.New[string]()

	for _, pool := range workers {
		if SystemComponentsAllowed(&pool) && pool.Maximum > 0 {
			zones.Insert(pool.Zones...)
		}
	}

	return sets.List(zones)
}

// IsCoreDNSAutoscalingModeUsed indicates whether the specified autoscaling mode of CoreDNS is enabled or not.
func IsCoreDNSAutoscalingModeUsed(systemComponents *gardencorev1beta1.SystemComponents, autoscalingMode gardencorev1beta1.CoreDNSAutoscalingMode) bool {
	isDefaultMode := autoscalingMode == gardencorev1beta1.CoreDNSAutoscalingModeHorizontal
	if systemComponents == nil {
		return isDefaultMode
	}

	if systemComponents.CoreDNS == nil {
		return isDefaultMode
	}

	if systemComponents.CoreDNS.Autoscaling == nil {
		return isDefaultMode
	}

	return systemComponents.CoreDNS.Autoscaling.Mode == autoscalingMode
}

// IsNodeLocalDNSEnabled indicates whether the node local DNS cache is enabled or not.
func IsNodeLocalDNSEnabled(systemComponents *gardencorev1beta1.SystemComponents) bool {
	return systemComponents != nil && systemComponents.NodeLocalDNS != nil && systemComponents.NodeLocalDNS.Enabled
}

// GetNodeLocalDNS returns a pointer to the NodeLocalDNS spec.
func GetNodeLocalDNS(systemComponents *gardencorev1beta1.SystemComponents) *gardencorev1beta1.NodeLocalDNS {
	if systemComponents != nil {
		return systemComponents.NodeLocalDNS
	}
	return nil
}

// GetResourceByName returns the NamedResourceReference with the given name in the given slice, or nil if not found.
func GetResourceByName(resources []gardencorev1beta1.NamedResourceReference, name string) *gardencorev1beta1.NamedResourceReference {
	for _, resource := range resources {
		if resource.Name == name {
			return &resource
		}
	}
	return nil
}

// AccessRestrictionsAreSupported returns true when all the given access restrictions are supported.
func AccessRestrictionsAreSupported(seedAccessRestrictions []gardencorev1beta1.AccessRestriction, shootAccessRestrictions []gardencorev1beta1.AccessRestrictionWithOptions) bool {
	if len(shootAccessRestrictions) == 0 {
		return true
	}
	if len(shootAccessRestrictions) > len(seedAccessRestrictions) {
		return false
	}

	seedAccessRestrictionsNames := sets.New[string]()
	for _, seedAccessRestriction := range seedAccessRestrictions {
		seedAccessRestrictionsNames.Insert(seedAccessRestriction.Name)
	}

	for _, accessRestriction := range shootAccessRestrictions {
		if !seedAccessRestrictionsNames.Has(accessRestriction.Name) {
			return false
		}
	}

	return true
}

// ShouldPrepareShootForMigration determines whether the controller should prepare the shoot control plane for migration
// to another seed.
func ShouldPrepareShootForMigration(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.Status.SeedName != nil && shoot.Spec.SeedName != nil && *shoot.Spec.SeedName != *shoot.Status.SeedName
}

// HasLiveMigrationAnnotation returns true if the live control plane migration intent annotation is set to a truthy value.
func HasLiveMigrationAnnotation(annotations map[string]string) bool {
	liveMigrate, _ := strconv.ParseBool(annotations[v1beta1constants.AnnotationMigrationLiveMigrate])
	return liveMigrate
}

// HasAbortLiveMigrationAnnotation returns true if the abort live control plane migration annotation is set to a truthy
// value.
func HasAbortLiveMigrationAnnotation(annotations map[string]string) bool {
	abort, _ := strconv.ParseBool(annotations[v1beta1constants.AnnotationMigrationAbortLiveMigrate])
	return abort
}

// LiveMigrationRole describes the role a seed plays during a live control plane migration of a shoot.
type LiveMigrationRole string

const (
	// LiveMigrationRoleNone indicates that the seed is not involved in a live control plane migration of the shoot.
	LiveMigrationRoleNone LiveMigrationRole = "None"
	// LiveMigrationRoleSource indicates that the seed currently hosts the shoot control plane and is the source of a
	// live control plane migration.
	LiveMigrationRoleSource LiveMigrationRole = "Source"
	// LiveMigrationRoleDestination indicates that the seed is the target of a live control plane migration and will
	// host the shoot control plane once the migration completes.
	LiveMigrationRoleDestination LiveMigrationRole = "Destination"
)

// LiveMigrationConditionOrder is the canonical ordering of live migration conditions, matching the flow step sequence.
// Conditions are sorted by this order when written to status so they always appear in flow order regardless of which
// gardenlet set them first.
var LiveMigrationConditionOrder = []gardencorev1beta1.ConditionType{
	gardencorev1beta1.ShootLiveMigrationSourceEtcdPreparedForPeerJoin,
	gardencorev1beta1.ShootLiveMigrationDestinationEtcdPeersJoined,
	gardencorev1beta1.ShootLiveMigrationMigrateExtensionsNeededBeforeKubeAPIServer,
	gardencorev1beta1.ShootLiveMigrationDestinationKubeAPIServerReady,
	gardencorev1beta1.ShootLiveMigrationMigrateSourceSeedComponents,
	gardencorev1beta1.ShootLiveMigrationEtcdMigrationComplete,
	gardencorev1beta1.ShootLiveMigrationSourceKubeAPIServerDeleted,
	gardencorev1beta1.ShootLiveMigrationMigrationCompleted,
	gardencorev1beta1.ShootLiveMigrationSourceSeedFinalTeardown,
	// Abort flow steps
	gardencorev1beta1.ShootLiveMigrationAbortDestinationCleanup,
	gardencorev1beta1.ShootLiveMigrationAbortSourceRevert,
}

// IsInLiveMigration returns true if the shoot is undergoing a live control plane migration, i.e. the live-migration
// intent annotation is set and spec.seedName differs from status.seedName.
func IsInLiveMigration(shoot *gardencorev1beta1.Shoot) bool {
	return HasLiveMigrationAnnotation(shoot.Annotations) && ShouldPrepareShootForMigration(shoot)
}

// GetLiveMigrationRole returns the role the seed with the given name plays during a live control plane migration of the
// shoot. It returns LiveMigrationRoleNone if the shoot is not undergoing a live control plane migration or the seed is
// not involved.
func GetLiveMigrationRole(shoot *gardencorev1beta1.Shoot, seedName string) LiveMigrationRole {
	if !IsInLiveMigration(shoot) {
		return LiveMigrationRoleNone
	}

	switch seedName {
	case ptr.Deref(shoot.Status.SeedName, ""):
		return LiveMigrationRoleSource
	case ptr.Deref(shoot.Spec.SeedName, ""):
		return LiveMigrationRoleDestination
	default:
		return LiveMigrationRoleNone
	}
}

// GetLiveMigrationConditions returns the conditions tracking the progress of a live control plane migration, or nil if
// no live migration is in progress.
func GetLiveMigrationConditions(shoot *gardencorev1beta1.Shoot) []gardencorev1beta1.Condition {
	if shoot.Status.LiveMigration == nil {
		return nil
	}
	return shoot.Status.LiveMigration.Conditions
}

// GetLiveMigrationCondition returns the live migration condition of the given type, or nil if it is not present.
func GetLiveMigrationCondition(shoot *gardencorev1beta1.Shoot, conditionType gardencorev1beta1.ConditionType) *gardencorev1beta1.Condition {
	return GetCondition(GetLiveMigrationConditions(shoot), conditionType)
}

// IsLiveMigrationConditionTrue returns true if the live migration condition of the given type is present and its status
// is True.
func IsLiveMigrationConditionTrue(shoot *gardencorev1beta1.Shoot, conditionType gardencorev1beta1.ConditionType) bool {
	condition := GetLiveMigrationCondition(shoot, conditionType)
	return condition != nil && condition.Status == gardencorev1beta1.ConditionTrue
}

// LastInitiationTimeForWorkerPool returns the last initiation time for the worker pool when found in the given list of
// pending workers rollouts. If the worker pool is not found in the list, the global last initiation time is returned.
func LastInitiationTimeForWorkerPool(name string, pendingWorkersRollout []gardencorev1beta1.PendingWorkersRollout, globalLastInitiationTime *metav1.Time) *metav1.Time {
	if i := slices.IndexFunc(pendingWorkersRollout, func(rollout gardencorev1beta1.PendingWorkersRollout) bool {
		return rollout.Name == name
	}); i != -1 {
		return pendingWorkersRollout[i].LastInitiationTime
	}
	return globalLastInitiationTime
}

// IsShootSelfHosted returns true if the shoot has a worker pool dedicated for running the control plane components.
func IsShootSelfHosted(workers []gardencorev1beta1.Worker) bool {
	return slices.ContainsFunc(workers, func(worker gardencorev1beta1.Worker) bool {
		return worker.ControlPlane != nil
	})
}

// HasManagedInfrastructure returns true if the shoot's infrastructure (network, machines, etc.) is managed by Gardener.
func HasManagedInfrastructure(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.Spec.CredentialsBindingName != nil || shoot.Spec.SecretBindingName != nil
}

// ControlPlaneExposureForShoot returns the control plane exposure configuration for the shoot,
// or nil if the shoot is not self-hosted or the control plane worker pool is not configured with an exposure.
func ControlPlaneExposureForShoot(shoot *gardencorev1beta1.Shoot) *gardencorev1beta1.Exposure {
	pool := ControlPlaneWorkerPoolForShoot(shoot.Spec.Provider.Workers)
	if pool == nil || pool.ControlPlane == nil {
		return nil
	}
	return pool.ControlPlane.Exposure
}

// HasExtensionExposure returns true if the shoot's control plane is configured to use a
// SelfHostedShootExposure extension object to expose the API server.
func HasExtensionExposure(shoot *gardencorev1beta1.Shoot) bool {
	exposure := ControlPlaneExposureForShoot(shoot)
	return exposure != nil && exposure.Extension != nil
}

// HasDNSExposure returns true if the shoot's control plane is configured to be exposed directly via DNS, i.e. the
// external DNSRecord points at the control-plane node addresses without an exposure extension in between.
func HasDNSExposure(shoot *gardencorev1beta1.Shoot) bool {
	exposure := ControlPlaneExposureForShoot(shoot)
	return exposure != nil && exposure.DNS != nil
}

// SelfHostedShootExposureExtensionType returns the exposure extension type configured for the shoot,
// defaulting to the provider type when it is not configured.
func SelfHostedShootExposureExtensionType(shoot *gardencorev1beta1.Shoot) string {
	exposure := ControlPlaneExposureForShoot(shoot)
	if exposure == nil || exposure.Extension == nil {
		return shoot.Spec.Provider.Type
	}
	return ptr.Deref(exposure.Extension.Type, shoot.Spec.Provider.Type)
}

// ControlPlaneWorkerPoolForShoot returns the worker pool running the control plane in case the shoot is self-hosted.
func ControlPlaneWorkerPoolForShoot(workers []gardencorev1beta1.Worker) *gardencorev1beta1.Worker {
	idx := slices.IndexFunc(workers, func(worker gardencorev1beta1.Worker) bool {
		return worker.ControlPlane != nil
	})
	if idx == -1 {
		return nil
	}

	return &workers[idx]
}

// ControlPlaneNamespaceForShoot returns the control plane namespace for the shoot. If it is a self-hosted shoot,
// kube-system is returned. Otherwise, it is the technical ID of the shoot.
func ControlPlaneNamespaceForShoot(shoot *gardencorev1beta1.Shoot) string {
	if IsShootSelfHosted(shoot.Spec.Provider.Workers) {
		return metav1.NamespaceSystem
	}
	return shoot.Status.TechnicalID
}

// IsSSHKeypairAutoRotationEnabled checks if automatic rotation of SSH keypair for worker nodes is enabled in the maintenance window.
func IsSSHKeypairAutoRotationEnabled(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.Spec.Maintenance != nil &&
		shoot.Spec.Maintenance.AutoRotation != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials.SSHKeypair != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials.SSHKeypair.RotationPeriod != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials.SSHKeypair.RotationPeriod.Duration != 0
}

// IsObservabilityAutoRotationEnabled checks if automatic rotation of observability credentials is enabled in the maintenance window.
func IsObservabilityAutoRotationEnabled(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.Spec.Maintenance != nil &&
		shoot.Spec.Maintenance.AutoRotation != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials.Observability != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials.Observability.RotationPeriod != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials.Observability.RotationPeriod.Duration != 0
}

// IsETCDEncryptionKeyAutoRotationEnabled checks if automatic rotation of etcd encryption key is enabled in the maintenance window.
func IsETCDEncryptionKeyAutoRotationEnabled(shoot *gardencorev1beta1.Shoot) bool {
	return shoot.Spec.Maintenance != nil &&
		shoot.Spec.Maintenance.AutoRotation != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials.ETCDEncryptionKey != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials.ETCDEncryptionKey.RotationPeriod != nil &&
		shoot.Spec.Maintenance.AutoRotation.Credentials.ETCDEncryptionKey.RotationPeriod.Duration != 0
}

// SSHKeypairRotationPassedRotationPeriod returns true if the SSH keypair rotation period has passed.
// If the credentials have never been rotated, the shoot's creation timestamp is used as the reference point.
func SSHKeypairRotationPassedRotationPeriod(shoot *gardencorev1beta1.Shoot, now time.Time, period metav1.Duration) bool {
	latestRotationCompletionTime := shoot.CreationTimestamp.Time
	if shoot.Status.Credentials != nil &&
		shoot.Status.Credentials.Rotation != nil &&
		shoot.Status.Credentials.Rotation.SSHKeypair != nil &&
		shoot.Status.Credentials.Rotation.SSHKeypair.LastCompletionTime != nil {
		latestRotationCompletionTime = shoot.Status.Credentials.Rotation.SSHKeypair.LastCompletionTime.Time
	}
	return latestRotationCompletionTime.Before(now.Add(-period.Duration))
}

// ObservabilityRotationPassedRotationPeriod returns true if the observability passwords rotation period has passed.
// If the credentials have never been rotated, the shoot's creation timestamp is used as the reference point.
func ObservabilityRotationPassedRotationPeriod(shoot *gardencorev1beta1.Shoot, now time.Time, period metav1.Duration) bool {
	latestRotationCompletionTime := shoot.CreationTimestamp.Time
	if shoot.Status.Credentials != nil &&
		shoot.Status.Credentials.Rotation != nil &&
		shoot.Status.Credentials.Rotation.Observability != nil &&
		shoot.Status.Credentials.Rotation.Observability.LastCompletionTime != nil {
		latestRotationCompletionTime = shoot.Status.Credentials.Rotation.Observability.LastCompletionTime.Time
	}
	return latestRotationCompletionTime.Before(now.Add(-period.Duration))
}

// ETCDEncryptionKeyRotationPassedRotationPeriod returns true if the ETCD encryption key rotation period has passed.
// If the credentials have never been rotated, the shoot's creation timestamp is used as the reference point.
func ETCDEncryptionKeyRotationPassedRotationPeriod(shoot *gardencorev1beta1.Shoot, now time.Time, period metav1.Duration) bool {
	latestRotationCompletionTime := shoot.CreationTimestamp.Time
	if shoot.Status.Credentials != nil &&
		shoot.Status.Credentials.Rotation != nil &&
		shoot.Status.Credentials.Rotation.ETCDEncryptionKey != nil &&
		shoot.Status.Credentials.Rotation.ETCDEncryptionKey.LastCompletionTime != nil {
		latestRotationCompletionTime = shoot.Status.Credentials.Rotation.ETCDEncryptionKey.LastCompletionTime.Time
	}
	return latestRotationCompletionTime.Before(now.Add(-period.Duration))
}

// GetEncryptionProviderType returns the encryption provider type.
func GetEncryptionProviderType(apiServerConfig *gardencorev1beta1.KubeAPIServerConfig) gardencorev1beta1.EncryptionProviderType {
	if apiServerConfig != nil &&
		apiServerConfig.EncryptionConfig != nil &&
		apiServerConfig.EncryptionConfig.Provider.Type != nil {
		return *apiServerConfig.EncryptionConfig.Provider.Type
	}

	return ""
}

// GetEncryptionProviderTypeInStatus returns the encryption provider from the shoot status.
func GetEncryptionProviderTypeInStatus(gardenStatus gardencorev1beta1.ShootStatus) gardencorev1beta1.EncryptionProviderType {
	if gardenStatus.Credentials != nil && gardenStatus.Credentials.EncryptionAtRest != nil {
		return gardenStatus.Credentials.EncryptionAtRest.Provider.Type
	}

	return ""
}

// IsUpdateStrategyInPlace returns true if the given machine update strategy is either AutoInPlaceUpdate or ManualInPlaceUpdate.
func IsUpdateStrategyInPlace(updateStrategy *gardencorev1beta1.MachineUpdateStrategy) bool {
	if updateStrategy == nil {
		return false
	}

	return *updateStrategy == gardencorev1beta1.AutoInPlaceUpdate || *updateStrategy == gardencorev1beta1.ManualInPlaceUpdate
}

// IsUpdateStrategyManualInPlace returns true if the given machine update strategy is ManualInPlaceUpdate.
func IsUpdateStrategyManualInPlace(updateStrategy *gardencorev1beta1.MachineUpdateStrategy) bool {
	return ptr.Deref(updateStrategy, "") == gardencorev1beta1.ManualInPlaceUpdate
}

// IsShootIstioTLSTerminationEnabled returns true if the Istio TLS termination for the shoot kube-apiserver is enabled.
func IsShootIstioTLSTerminationEnabled(shoot *gardencorev1beta1.Shoot) bool {
	if IsShootSelfHosted(shoot.Spec.Provider.Workers) {
		return false
	}

	value, ok := shoot.Annotations[v1beta1constants.ShootDisableIstioTLSTermination]
	if !ok {
		return true
	}

	noTLSTermination, _ := strconv.ParseBool(value)
	return !noTLSTermination
}

// GetBackupConfigForShoot returns the backup config from the Seed resource in case the shoot is a regular shoot.
// For self-hosted shoots, it is returned from the Shoot resource.
func GetBackupConfigForShoot(shoot *gardencorev1beta1.Shoot, seed *gardencorev1beta1.Seed) *gardencorev1beta1.Backup {
	if !IsShootSelfHosted(shoot.Spec.Provider.Workers) {
		if seed == nil {
			return nil
		}
		return seed.Spec.Backup
	}
	return ControlPlaneWorkerPoolForShoot(shoot.Spec.Provider.Workers).ControlPlane.Backup
}

// GetAPIServerDomain returns the fully qualified domain name for the api-server of a Shoot or Virtual Garden cluster. The
// end result is 'api.<domain>'.
func GetAPIServerDomain(domain string) string {
	return fmt.Sprintf("%s.%s", v1beta1constants.APIServerFQDNPrefix, domain)
}

// GetDomainFromAPIServerURL returns the domain for an api-server URL as it is advertised in
// Shoot.status.advertisedAddresses, i.e. it reverses "https://" + GetAPIServerDomain(domain).
func GetDomainFromAPIServerURL(url string) string {
	return strings.TrimPrefix(strings.TrimPrefix(url, "https://"), v1beta1constants.APIServerFQDNPrefix+".")
}

// IsKubeProxyIPVSMode checks if the shoot is running with kube-proxy in IPVS mode.
func IsKubeProxyIPVSMode(kubeProxyConfig *gardencorev1beta1.KubeProxyConfig) bool {
	return kubeProxyConfig != nil && kubeProxyConfig.Enabled != nil && *kubeProxyConfig.Enabled &&
		kubeProxyConfig.Mode != nil && *kubeProxyConfig.Mode == gardencorev1beta1.ProxyModeIPVS
}

// IsOneWorkerPoolLowerKubernetes134 checks if at least one worker pool has a Kubernetes version lower than 1.34.
func IsOneWorkerPoolLowerKubernetes134(controlPlaneVersion *semver.Version, workers []gardencorev1beta1.Worker) (bool, error) {
	atLeastOnePoolLowerKubernetes134 := false
	for _, worker := range workers {
		kubernetesVersion, err := CalculateEffectiveKubernetesVersion(controlPlaneVersion, worker.Kubernetes)
		if err != nil {
			return false, fmt.Errorf("failed to calculate effective Kubernetes version for worker %q: %w", worker.Name, err)
		}

		if versionutils.ConstraintK8sLess134.Check(kubernetesVersion) {
			atLeastOnePoolLowerKubernetes134 = true
			break
		}
	}
	return atLeastOnePoolLowerKubernetes134, nil
}

// GetShootEncryptedResourcesInStatus returns the encrypted resources from the shoot status.
func GetShootEncryptedResourcesInStatus(shootStatus gardencorev1beta1.ShootStatus) []string {
	if shootStatus.Credentials != nil && shootStatus.Credentials.EncryptionAtRest != nil {
		return shootStatus.Credentials.EncryptionAtRest.Resources
	}

	return nil
}

// GetShootEncryptedResourcesInSpec returns the resources configured for encryption in the shoot spec.
func GetShootEncryptedResourcesInSpec(shootSpec gardencorev1beta1.ShootSpec) []string {
	if shootSpec.Kubernetes.KubeAPIServer != nil && shootSpec.Kubernetes.KubeAPIServer.EncryptionConfig != nil {
		return shootSpec.Kubernetes.KubeAPIServer.EncryptionConfig.Resources
	}

	return nil
}

// GetShootGardenerOperations returns the Shoot's gardener operations specified in the operation annotation.
func GetShootGardenerOperations(annotations map[string]string) []string {
	return utils.SplitAndTrimString(annotations[v1beta1constants.GardenerOperation], v1beta1constants.GardenerOperationsSeparator)
}

// GetShootMaintenanceOperations returns the Shoot's maintenance operations specified in the operation annotation.
func GetShootMaintenanceOperations(annotations map[string]string) []string {
	return utils.SplitAndTrimString(annotations[v1beta1constants.GardenerMaintenanceOperation], v1beta1constants.GardenerOperationsSeparator)
}

// RemoveOperation removes listed operations from the operations slice and returns a new slice that does not contain these operations.
// Note that the input operations slice is modified.
func RemoveOperation(operations []string, operationsToRemove ...string) []string {
	return slices.DeleteFunc(operations, func(operation string) bool {
		return slices.Contains(operationsToRemove, operation)
	})
}
