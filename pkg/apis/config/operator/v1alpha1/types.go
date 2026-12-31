// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	componentbaseconfigv1alpha1 "k8s.io/component-base/config/v1alpha1"

	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
)

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// OperatorConfiguration defines the configuration for the Gardener operator.
type OperatorConfiguration struct {
	metav1.TypeMeta `json:",inline"`

	// RuntimeClientConnection specifies the kubeconfig file and the client connection settings for the proxy server to
	// use when communicating with the kube-apiserver of the runtime cluster.
	// +required
	RuntimeClientConnection componentbaseconfigv1alpha1.ClientConnectionConfiguration `json:"runtimeClientConnection"`
	// VirtualClientConnection specifies the kubeconfig file and the client connection settings for the proxy server to
	// use when communicating with the kube-apiserver of the virtual cluster.
	// +required
	VirtualClientConnection componentbaseconfigv1alpha1.ClientConnectionConfiguration `json:"virtualClientConnection"`
	// LeaderElection defines the configuration of leader election client.
	// +required
	LeaderElection componentbaseconfigv1alpha1.LeaderElectionConfiguration `json:"leaderElection"`
	// LogLevel is the level/severity for the logs. Must be one of [info,debug,error].
	// +required
	LogLevel string `json:"logLevel"`
	// LogFormat is the output format for the logs. Must be one of [text,json].
	// +required
	LogFormat string `json:"logFormat"`
	// Server defines the configuration of the HTTP server.
	// +required
	Server ServerConfiguration `json:"server"`
	// Debugging holds configuration for Debugging related features.
	// +optional
	Debugging *componentbaseconfigv1alpha1.DebuggingConfiguration `json:"debugging,omitempty"`
	// FeatureGates is a map of feature names to bools that enable or disable alpha/experimental features. This field
	// modifies piecemeal the built-in default values from "github.com/gardener/gardener/pkg/operator/features/features.go".
	// Default: nil
	// +optional
	FeatureGates map[string]bool `json:"featureGates,omitempty"`
	// Controllers defines the configuration of the controllers.
	// +required
	Controllers ControllerConfiguration `json:"controllers"`
	// NodeToleration contains optional settings for default tolerations.
	// +optional
	NodeToleration *NodeTolerationConfiguration `json:"nodeToleration,omitempty"`
	// Logging contains an optional configuration for the logging stack deployed by the gardener-operator in the
	// runtime cluster.
	// +optional
	Logging *Logging `json:"logging,omitempty"`
}

// ConditionThreshold defines the threshold of the given condition type.
type ConditionThreshold struct {
	// Type is the type of the condition to define the threshold for.
	// +required
	Type string `json:"type"`
	// Duration is the duration how long the condition can stay in the progressing state.
	// +required
	Duration metav1.Duration `json:"duration"`
}

// ControllerConfiguration defines the configuration of the controllers.
type ControllerConfiguration struct {
	// Garden is the configuration for the garden controller.
	// +required
	Garden GardenControllerConfig `json:"garden"`
	// GardenCare is the configuration for the garden care controller
	// +required
	GardenCare GardenCareControllerConfiguration `json:"gardenCare"`
	// GardenletDeployer is the configuration for the gardenlet deployer controller.
	// +required
	GardenletDeployer GardenletDeployerControllerConfig `json:"gardenletDeployer"`
	// NetworkPolicy is the configuration for the NetworkPolicy controller.
	// +required
	NetworkPolicy NetworkPolicyControllerConfiguration `json:"networkPolicy"`
	// VPAEvictionRequirements is the configuration for the VPAEvictionrequirements controller.
	// +required
	VPAEvictionRequirements VPAEvictionRequirementsControllerConfiguration `json:"vpaEvictionRequirements"`
	// Extension defines the configuration of the extension controller.
	// +required
	Extension ExtensionControllerConfiguration `json:"extension"`
	// ExtensionCare is the configuration for the extension care controller
	// +required
	ExtensionCare ExtensionCareControllerConfiguration `json:"extensionCare"`
	// ExtensionReference is the configuration for the extension reference controller
	// +required
	ExtensionReference ExtensionReferenceControllerConfiguration `json:"extensionReference"`
	// ExtensionRequiredRuntime defines the configuration of the ExtensionRequiredRuntime controller.
	// +required
	ExtensionRequiredRuntime ExtensionRequiredRuntimeControllerConfiguration `json:"extensionRequiredRuntime"`
	// ExtensionRequiredVirtual defines the configuration of the ExtensionRequiredVirtual controller.
	// +required
	ExtensionRequiredVirtual ExtensionRequiredVirtualControllerConfiguration `json:"extensionRequiredVirtual"`
	// TokenRequestor is the configuration for the token-requestor controller.
	// +required
	TokenRequestor TokenRequestorControllerConfiguration `json:"tokenRequestor"`
	// ServiceAccountExternalIdentity is the configuration for the ServiceAccountExternalIdentity controller.
	// +required
	ServiceAccountExternalIdentity ServiceAccountExternalIdentityControllerConfiguration `json:"serviceAccountExternalIdentity"`
}

// GardenCareControllerConfiguration defines the configuration of the GardenCare controller.
type GardenCareControllerConfiguration struct {
	// SyncPeriod is the duration how often the existing resources are reconciled (how
	// often the health check is performed).
	// +optional
	SyncPeriod *metav1.Duration `json:"syncPeriod,omitempty"`
	// ConditionThresholds defines the condition threshold per condition type.
	// +optional
	ConditionThresholds []ConditionThreshold `json:"conditionThresholds,omitempty"`
}

// GardenControllerConfig is the configuration for the garden controller.
type GardenControllerConfig struct {
	// ConcurrentSyncs is the number of concurrent worker routines for this controller.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
	// SyncPeriod is the duration how often the controller performs its reconciliation.
	// +optional
	SyncPeriod *metav1.Duration `json:"syncPeriod,omitempty"`
	// ETCDConfig contains an optional configuration for the
	// backup compaction feature of ETCD backup-restore functionality.
	// +optional
	ETCDConfig *gardenletconfigv1alpha1.ETCDConfig `json:"etcdConfig,omitempty"`
}

// GardenletDeployerControllerConfig is the configuration for the gardenlet deployer controller.
type GardenletDeployerControllerConfig struct {
	// ConcurrentSyncs is the number of concurrent worker routines for this controller.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
}

// NetworkPolicyControllerConfiguration defines the configuration of the NetworkPolicy controller.
type NetworkPolicyControllerConfiguration struct {
	// ConcurrentSyncs is the number of concurrent worker routines for this controller.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
	// AdditionalNamespaceSelectors is a list of label selectors for additional namespaces that should be considered by
	// the controller.
	// +optional
	AdditionalNamespaceSelectors []metav1.LabelSelector `json:"additionalNamespaceSelectors,omitempty"`
}

// VPAEvictionRequirementsControllerConfiguration defines the configuration of the VPAEvictionRequirements controller.
type VPAEvictionRequirementsControllerConfiguration struct {
	// ConcurrentSyncs is the number of workers used for the controller to work on events.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
}

// ExtensionControllerConfiguration defines the configuration of the extension controller.
type ExtensionControllerConfiguration struct {
	// ConcurrentSyncs is the number of concurrent worker routines for this controller.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
}

// ExtensionCareControllerConfiguration defines the configuration of the ExtensionCare controller.
type ExtensionCareControllerConfiguration struct {
	// ConcurrentSyncs is the number of concurrent worker routines for this controller.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
	// SyncPeriod is the duration how often the existing resources are reconciled (how
	// often the health check is performed).
	// +optional
	SyncPeriod *metav1.Duration `json:"syncPeriod,omitempty"`
	// ConditionThresholds defines the condition threshold per condition type.
	// +optional
	ConditionThresholds []ConditionThreshold `json:"conditionThresholds,omitempty"`
}

// ExtensionReferenceControllerConfiguration defines the configuration of the ExtensionReference controller.
type ExtensionReferenceControllerConfiguration struct {
	// ConcurrentSyncs is the number of workers used for the controller to work on extensions.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
}

// ExtensionRequiredRuntimeControllerConfiguration defines the configuration of the extension-required-runtime controller.
type ExtensionRequiredRuntimeControllerConfiguration struct {
	// ConcurrentSyncs is the number of concurrent worker routines for this controller.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
}

// ExtensionRequiredVirtualControllerConfiguration defines the configuration of the extension-required-virtual controller.
type ExtensionRequiredVirtualControllerConfiguration struct {
	// ConcurrentSyncs is the number of concurrent worker routines for this controller.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
}

// TokenRequestorControllerConfiguration defines the configuration of the token-requestor controller.
type TokenRequestorControllerConfiguration struct {
	// ConcurrentSyncs is the number of concurrent worker routines for this controller.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
}

// ServiceAccountExternalIdentityControllerConfiguration defines the configuration of the
// ServiceAccountExternalIdentity controller.
type ServiceAccountExternalIdentityControllerConfiguration struct {
	// ConcurrentSyncs is the number of concurrent worker routines for this controller.
	// +optional
	ConcurrentSyncs *int32 `json:"concurrentSyncs,omitempty"`
	// TokenExpirationDuration is the duration for which the controller requests tokens.
	// The kube-apiserver of the runtime cluster may still issue tokens with a different duration based on its
	// configuration.
	// Defaults to 6h.
	// +optional
	TokenExpirationDuration *metav1.Duration `json:"tokenExpirationDuration,omitempty"`
}

// ServerConfiguration contains details for the HTTP(S) servers.
type ServerConfiguration struct {
	// Webhooks is the configuration for the HTTPS webhook server.
	// +required
	Webhooks Server `json:"webhooks"`
	// HealthProbes is the configuration for serving the healthz and readyz endpoints.
	// +optional
	HealthProbes *Server `json:"healthProbes,omitempty"`
	// Metrics is the configuration for serving the metrics endpoint.
	// +optional
	Metrics *Server `json:"metrics,omitempty"`
}

// Server contains information for HTTP(S) server configuration.
type Server struct {
	// BindAddress is the IP address on which to listen for the specified port.
	// +required
	BindAddress string `json:"bindAddress"`
	// Port is the port on which to serve requests.
	// +required
	Port int32 `json:"port"`
}

// NodeTolerationConfiguration contains information about node toleration options.
type NodeTolerationConfiguration struct {
	// DefaultNotReadyTolerationSeconds specifies the seconds for the `node.kubernetes.io/not-ready` toleration that
	// should be added to pods not already tolerating this taint.
	// +optional
	DefaultNotReadyTolerationSeconds *int64 `json:"defaultNotReadyTolerationSeconds,omitempty"`
	// DefaultUnreachableTolerationSeconds specifies the seconds for the `node.kubernetes.io/unreachable` toleration that
	// should be added to pods not already tolerating this taint.
	// +optional
	DefaultUnreachableTolerationSeconds *int64 `json:"defaultUnreachableTolerationSeconds,omitempty"`
}

// Logging contains configuration for the logging stack.
type Logging struct {
	// Enabled is used to enable or disable the logging stack in the runtime cluster.
	// If not set, by default the logging stack is enabled.
	// If the runtime cluster is a seed cluster at the same time, this should be aligned with the gardenlet's logging
	// configuration, see docs/concepts/operator.md#using-garden-runtime-cluster-as-seed-cluster.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
	// Vali contains configuration for Vali.
	// +optional
	Vali *Vali `json:"vali,omitempty"`
	// VictoriaLogs contains configuration for VictoriaLogs.
	// +optional
	VictoriaLogs *VictoriaLogs `json:"victoriaLogs,omitempty"`
}

// Vali contains configuration for Vali.
type Vali struct {
	// Enabled is used to enable or disable Vali in the runtime cluster.
	// If not set, by default Vali is enabled.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// VictoriaLogs contains configuration for VictoriaLogs.
type VictoriaLogs struct {
	// Enabled is used to enable or disable VictoriaLogs in the runtime cluster.
	// If not set, by default VictoriaLogs is enabled when the VictoriaLogsBackend feature gate is enabled.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

const (
	// DefaultLockObjectNamespace is the default lock namespace for leader election.
	DefaultLockObjectNamespace = "garden"
	// DefaultLockObjectName is the default lock name for leader election.
	DefaultLockObjectName = "gardener-operator-leader-election"
)
