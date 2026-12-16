// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package v1beta1

import (
	"math"
	"slices"
	"strconv"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/apis/utils/timewindow"
)

// SetDefaults_Shoot sets default values for Shoot objects.
func SetDefaults_Shoot(obj *Shoot) {
	if obj.Spec.Kubernetes.KubeAPIServer == nil {
		obj.Spec.Kubernetes.KubeAPIServer = &KubeAPIServerConfig{}
	}

	if obj.Spec.Purpose == nil {
		p := ShootPurposeEvaluation
		obj.Spec.Purpose = &p
	}

	// In previous Gardener versions that weren't supporting tolerations, it was hard-coded to (only) allow shoots in the
	// `garden` namespace to use seeds that had the 'protected' taint. In order to be backwards compatible, now with the
	// introduction of tolerations, we add the 'protected' toleration to the garden namespace by default.
	if obj.Namespace == v1beta1constants.GardenNamespace {
		addTolerations(&obj.Spec.Tolerations, Toleration{Key: SeedTaintProtected})
	}

	if obj.Spec.Maintenance == nil {
		obj.Spec.Maintenance = &Maintenance{}
	}
	if obj.Spec.Maintenance.AutoUpdate == nil {
		obj.Spec.Maintenance.AutoUpdate = &MaintenanceAutoUpdate{
			KubernetesVersion: true,
		}
	}

	if obj.Spec.Networking == nil {
		obj.Spec.Networking = &Networking{}
	}

	unmanagedSelfHosted := obj.Spec.CredentialsBindingName == nil && obj.Spec.SecretBindingName == nil &&
		slices.ContainsFunc(obj.Spec.Provider.Workers, func(worker Worker) bool { return worker.ControlPlane != nil })

	for i, worker := range obj.Spec.Provider.Workers {
		if worker.CRI == nil {
			obj.Spec.Provider.Workers[i].CRI = &CRI{Name: CRINameContainerD}
		}

		if worker.Kubernetes != nil && worker.Kubernetes.Kubelet != nil {
			if worker.Kubernetes.Kubelet.FailSwapOn == nil {
				obj.Spec.Provider.Workers[i].Kubernetes.Kubelet.FailSwapOn = new(true)
			}

			if nodeSwapFeatureGateEnabled, ok := worker.Kubernetes.Kubelet.FeatureGates["NodeSwap"]; ok && nodeSwapFeatureGateEnabled && !*worker.Kubernetes.Kubelet.FailSwapOn {
				if worker.Kubernetes.Kubelet.MemorySwap == nil {
					obj.Spec.Provider.Workers[i].Kubernetes.Kubelet.MemorySwap = &MemorySwapConfiguration{}
				}

				if worker.Kubernetes.Kubelet.MemorySwap.SwapBehavior == nil {
					limitedSwap := LimitedSwap
					obj.Spec.Provider.Workers[i].Kubernetes.Kubelet.MemorySwap.SwapBehavior = &limitedSwap
				}
			}
		}

		if worker.ControlPlane != nil && worker.ControlPlane.Exposure != nil && worker.ControlPlane.Exposure.Extension != nil && worker.ControlPlane.Exposure.Extension.Type == nil {
			worker.ControlPlane.Exposure.Extension.Type = new(obj.Spec.Provider.Type)
		}

		if unmanagedSelfHosted && worker.UpdateStrategy == nil {
			obj.Spec.Provider.Workers[i].UpdateStrategy = new(AutoInPlaceUpdate)
		}
	}

	if obj.Spec.ControlPlane == nil {
		obj.Spec.ControlPlane = &ControlPlane{}
	}
	if obj.Spec.ControlPlane.Exposure == nil {
		obj.Spec.ControlPlane.Exposure = &ControlPlaneExposure{}
	}

	if obj.Spec.ControlPlane.Exposure.LoadBalancingMode == nil {
		isSelfHosted := slices.ContainsFunc(obj.Spec.Provider.Workers, func(worker Worker) bool {
			return worker.ControlPlane != nil
		})

		// TODO(oliver-goetz): remove migration after Gardener v1.170 has been released
		tlsTerminationDisabled := false
		if value, ok := obj.Annotations[v1beta1constants.ShootDisableIstioTLSTermination]; ok {
			tlsTerminationDisabled, _ = strconv.ParseBool(value)
		}

		switch {
		case isSelfHosted:
			// Self-hosted Shoots support L4 load-balancing only
			obj.Spec.ControlPlane.Exposure.LoadBalancingMode = new(LoadBalancingL4)
		case tlsTerminationDisabled:
			obj.Spec.ControlPlane.Exposure.LoadBalancingMode = new(LoadBalancingL4)
		default:
			obj.Spec.ControlPlane.Exposure.LoadBalancingMode = new(LoadBalancingL7)
		}
	}

	// these fields are relevant only for shoot with workers
	if len(obj.Spec.Provider.Workers) > 0 {
		if obj.Spec.Kubernetes.KubeAPIServer.DefaultNotReadyTolerationSeconds == nil {
			obj.Spec.Kubernetes.KubeAPIServer.DefaultNotReadyTolerationSeconds = new(int64(300))
		}
		if obj.Spec.Kubernetes.KubeAPIServer.DefaultUnreachableTolerationSeconds == nil {
			obj.Spec.Kubernetes.KubeAPIServer.DefaultUnreachableTolerationSeconds = new(int64(300))
		}

		if obj.Spec.Kubernetes.KubeControllerManager == nil {
			obj.Spec.Kubernetes.KubeControllerManager = &KubeControllerManagerConfig{}
		}

		if IsIPv4SingleStack(obj.Spec.Networking.IPFamilies) &&
			obj.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize == nil {
			obj.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = calculateDefaultNodeCIDRMaskSize(&obj.Spec)
		}

		// For IPv6 single-stack, NodeCIDRMaskSize and NodeCIDRMaskSizeIPv6 are intentionally not defaulted
		// here: the usable value depends on the infrastructure-allocated pod CIDR. Gardenlet derives a
		// suitable value from the actual pod CIDR at deploy time.

		if IsDualStack(obj.Spec.Networking.IPFamilies) {
			if obj.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize == nil {
				obj.Spec.Kubernetes.KubeControllerManager.NodeCIDRMaskSize = calculateDefaultNodeCIDRMaskSize(&obj.Spec)
			}
			// NodeCIDRMaskSizeIPv6 is intentionally not defaulted here: for most providers the usable value
			// depends on the infrastructure-allocated pod CIDR (e.g. OpenStack hands out a /64, for which a
			// mask of 64 would only allow a single node). When the user does not set it, gardenlet derives a
			// suitable value from the actual pod CIDR at deploy time.
		}

		if obj.Spec.Kubernetes.KubeControllerManager.NodeMonitorGracePeriod == nil {
			obj.Spec.Kubernetes.KubeControllerManager.NodeMonitorGracePeriod = &metav1.Duration{Duration: 40 * time.Second}
		}

		if obj.Spec.Kubernetes.KubeScheduler == nil {
			obj.Spec.Kubernetes.KubeScheduler = &KubeSchedulerConfig{}
		}
		if obj.Spec.Kubernetes.KubeScheduler.Profile == nil {
			defaultProfile := SchedulingProfileBalanced
			obj.Spec.Kubernetes.KubeScheduler.Profile = &defaultProfile
		}

		if obj.Spec.Kubernetes.KubeProxy == nil {
			obj.Spec.Kubernetes.KubeProxy = &KubeProxyConfig{}
		}
		if obj.Spec.Kubernetes.KubeProxy.Mode == nil {
			defaultProxyMode := ProxyModeIPTables
			obj.Spec.Kubernetes.KubeProxy.Mode = &defaultProxyMode
		}
		if obj.Spec.Kubernetes.KubeProxy.Enabled == nil {
			obj.Spec.Kubernetes.KubeProxy.Enabled = new(true)
		}

		if obj.Spec.Addons != nil && obj.Spec.Addons.KubernetesDashboard != nil && obj.Spec.Addons.KubernetesDashboard.Enabled {
			if obj.Spec.Addons.KubernetesDashboard.AuthenticationMode == nil {
				defaultAuthMode := KubernetesDashboardAuthModeToken
				obj.Spec.Addons.KubernetesDashboard.AuthenticationMode = &defaultAuthMode
			}
		}

		if obj.Spec.Kubernetes.Kubelet == nil {
			obj.Spec.Kubernetes.Kubelet = &KubeletConfig{}
		}
		if obj.Spec.Kubernetes.Kubelet.FailSwapOn == nil {
			obj.Spec.Kubernetes.Kubelet.FailSwapOn = new(true)
		}

		if nodeSwapFeatureGateEnabled, ok := obj.Spec.Kubernetes.Kubelet.FeatureGates["NodeSwap"]; ok && nodeSwapFeatureGateEnabled && !*obj.Spec.Kubernetes.Kubelet.FailSwapOn {
			if obj.Spec.Kubernetes.Kubelet.MemorySwap == nil {
				obj.Spec.Kubernetes.Kubelet.MemorySwap = &MemorySwapConfiguration{}
			}
			if obj.Spec.Kubernetes.Kubelet.MemorySwap.SwapBehavior == nil {
				limitedSwap := LimitedSwap
				obj.Spec.Kubernetes.Kubelet.MemorySwap.SwapBehavior = &limitedSwap
			}
		}
		if obj.Spec.Kubernetes.Kubelet.ImageMinimumGCAge == nil {
			obj.Spec.Kubernetes.Kubelet.ImageMinimumGCAge = &metav1.Duration{Duration: 2 * time.Minute}
		}
		if obj.Spec.Kubernetes.Kubelet.ImageMaximumGCAge == nil {
			obj.Spec.Kubernetes.Kubelet.ImageMaximumGCAge = &metav1.Duration{}
		}
		if obj.Spec.Kubernetes.Kubelet.ImageGCHighThresholdPercent == nil {
			obj.Spec.Kubernetes.Kubelet.ImageGCHighThresholdPercent = new(int32(50))
		}
		if obj.Spec.Kubernetes.Kubelet.ImageGCLowThresholdPercent == nil {
			obj.Spec.Kubernetes.Kubelet.ImageGCLowThresholdPercent = new(int32(40))
		}
		if obj.Spec.Kubernetes.Kubelet.SerializeImagePulls == nil {
			// SerializeImagePulls defaults to true when MaxParallelImagePulls is not set
			if obj.Spec.Kubernetes.Kubelet.MaxParallelImagePulls == nil || *obj.Spec.Kubernetes.Kubelet.MaxParallelImagePulls < 2 {
				obj.Spec.Kubernetes.Kubelet.SerializeImagePulls = new(true)
			} else {
				obj.Spec.Kubernetes.Kubelet.SerializeImagePulls = new(false)
			}
		}

		if obj.Spec.Maintenance.AutoUpdate.MachineImageVersion == nil && (obj.Spec.CredentialsBindingName != nil || obj.Spec.SecretBindingName != nil) {
			obj.Spec.Maintenance.AutoUpdate.MachineImageVersion = new(true)
		}

		if obj.Spec.SystemComponents == nil {
			obj.Spec.SystemComponents = &SystemComponents{}
		}
		if obj.Spec.SystemComponents.CoreDNS == nil {
			obj.Spec.SystemComponents.CoreDNS = &CoreDNS{}
		}
		if obj.Spec.SystemComponents.CoreDNS.Autoscaling == nil {
			obj.Spec.SystemComponents.CoreDNS.Autoscaling = &CoreDNSAutoscaling{}
		}
		if obj.Spec.SystemComponents.CoreDNS.Autoscaling.Mode != CoreDNSAutoscalingModeHorizontal && obj.Spec.SystemComponents.CoreDNS.Autoscaling.Mode != CoreDNSAutoscalingModeClusterProportional {
			obj.Spec.SystemComponents.CoreDNS.Autoscaling.Mode = CoreDNSAutoscalingModeHorizontal
		}
	}

	if obj.Spec.SchedulerName == nil {
		obj.Spec.SchedulerName = new(v1beta1constants.DefaultSchedulerName)
	}
}

// SetDefaults_MaintenanceRotationConfig sets default values for MaintenanceRotationConfig objects.
func SetDefaults_MaintenanceRotationConfig(obj *MaintenanceRotationConfig) {
	if obj.RotationPeriod == nil {
		obj.RotationPeriod = &metav1.Duration{Duration: 7 * 24 * time.Hour}
	}
}

// SetDefaults_KubeAPIServerConfig sets default values for KubeAPIServerConfig objects.
func SetDefaults_KubeAPIServerConfig(obj *KubeAPIServerConfig) {
	if obj.Requests == nil {
		obj.Requests = &APIServerRequests{}
	}
	if obj.Requests.MaxNonMutatingInflight == nil {
		obj.Requests.MaxNonMutatingInflight = new(int32(400))
	}
	if obj.Requests.MaxMutatingInflight == nil {
		obj.Requests.MaxMutatingInflight = new(int32(200))
	}
	if obj.EventTTL == nil {
		obj.EventTTL = &metav1.Duration{Duration: time.Hour}
	}
	if obj.Logging == nil {
		obj.Logging = &APIServerLogging{}
	}
	if obj.Logging.Verbosity == nil {
		obj.Logging.Verbosity = new(int32(2))
	}
	if obj.EncryptionConfig == nil {
		obj.EncryptionConfig = &EncryptionConfig{}
	}
	if obj.EncryptionConfig.Provider.Type == nil {
		obj.EncryptionConfig.Provider.Type = new(EncryptionProviderTypeAESCBC)
	}
}

// SetDefaults_Networking sets default values for Networking objects.
func SetDefaults_Networking(obj *Networking) {
	if len(obj.IPFamilies) == 0 {
		obj.IPFamilies = []IPFamily{IPFamilyIPv4}
	}
}

// SetDefaults_Maintenance sets default values for Maintenance objects.
func SetDefaults_Maintenance(obj *Maintenance) {
	if obj.TimeWindow == nil {
		mt := timewindow.RandomMaintenanceTimeWindow()
		obj.TimeWindow = &MaintenanceTimeWindow{
			Begin: mt.Begin().Formatted(),
			End:   mt.End().Formatted(),
		}
	}
}

// SetDefaults_VerticalPodAutoscaler sets default values for VerticalPodAutoscaler objects.
func SetDefaults_VerticalPodAutoscaler(obj *VerticalPodAutoscaler) {
	if obj.EvictAfterOOMThreshold == nil {
		obj.EvictAfterOOMThreshold = new(DefaultEvictAfterOOMThreshold)
	}
	if obj.EvictionRateBurst == nil {
		obj.EvictionRateBurst = new(DefaultEvictionRateBurst)
	}
	if obj.EvictionRateLimit == nil {
		obj.EvictionRateLimit = new(DefaultEvictionRateLimit)
	}
	if obj.EvictionTolerance == nil {
		obj.EvictionTolerance = new(DefaultEvictionTolerance)
	}
	if obj.RecommendationMarginFraction == nil {
		obj.RecommendationMarginFraction = new(DefaultRecommendationMarginFraction)
	}
	if obj.UpdaterInterval == nil {
		obj.UpdaterInterval = new(DefaultUpdaterInterval)
	}
	if obj.RecommenderInterval == nil {
		obj.RecommenderInterval = new(DefaultRecommenderInterval)
	}
	if obj.TargetCPUPercentile == nil {
		obj.TargetCPUPercentile = new(DefaultTargetCPUPercentile)
	}
	if obj.RecommendationLowerBoundCPUPercentile == nil {
		obj.RecommendationLowerBoundCPUPercentile = new(DefaultRecommendationLowerBoundCPUPercentile)
	}
	if obj.RecommendationUpperBoundCPUPercentile == nil {
		obj.RecommendationUpperBoundCPUPercentile = new(DefaultRecommendationUpperBoundCPUPercentile)
	}
	if obj.CPUHistogramDecayHalfLife == nil {
		obj.CPUHistogramDecayHalfLife = new(DefaultCPUHistogramDecayHalfLife)
	}
	if obj.TargetMemoryPercentile == nil {
		obj.TargetMemoryPercentile = new(DefaultTargetMemoryPercentile)
	}
	if obj.RecommendationLowerBoundMemoryPercentile == nil {
		obj.RecommendationLowerBoundMemoryPercentile = new(DefaultRecommendationLowerBoundMemoryPercentile)
	}
	if obj.RecommendationUpperBoundMemoryPercentile == nil {
		obj.RecommendationUpperBoundMemoryPercentile = new(DefaultRecommendationUpperBoundMemoryPercentile)
	}
	if obj.MemoryHistogramDecayHalfLife == nil {
		obj.MemoryHistogramDecayHalfLife = new(DefaultMemoryHistogramDecayHalfLife)
	}
	if obj.MemoryAggregationInterval == nil {
		obj.MemoryAggregationInterval = new(DefaultMemoryAggregationInterval)
	}
	if obj.MemoryAggregationIntervalCount == nil {
		obj.MemoryAggregationIntervalCount = new(DefaultMemoryAggregationIntervalCount)
	}
	if obj.RecommenderUpdateWorkerCount == nil {
		obj.RecommenderUpdateWorkerCount = new(DefaultRecommenderUpdateWorkerCount)
	}
}

// SetDefaults_Worker sets default values for Worker objects.
func SetDefaults_Worker(obj *Worker) {
	if obj.UpdateStrategy == nil {
		obj.UpdateStrategy = new(AutoRollingUpdate)
	}

	if *obj.UpdateStrategy == AutoInPlaceUpdate || *obj.UpdateStrategy == ManualInPlaceUpdate {
		if *obj.UpdateStrategy == AutoInPlaceUpdate {
			if obj.MaxSurge == nil {
				obj.MaxSurge = &DefaultAutoInPlaceWorkerMaxSurge
			}
			if obj.MaxUnavailable == nil {
				obj.MaxUnavailable = &DefaultAutoInPlaceWorkerMaxUnavailable
			}
		}
		if obj.MachineControllerManagerSettings == nil {
			obj.MachineControllerManagerSettings = &MachineControllerManagerSettings{}
		}
		if obj.MachineControllerManagerSettings.DisableHealthTimeout == nil {
			obj.MachineControllerManagerSettings.DisableHealthTimeout = new(true)
		}
	} else {
		if obj.MaxSurge == nil {
			obj.MaxSurge = &DefaultWorkerMaxSurge
		}

		if obj.MaxUnavailable == nil {
			obj.MaxUnavailable = &DefaultWorkerMaxUnavailable
		}
	}

	if obj.SystemComponents == nil {
		obj.SystemComponents = &WorkerSystemComponents{
			Allow: DefaultWorkerSystemComponentsAllow,
		}
	}
}

// SetDefaults_ClusterAutoscaler sets default values for ClusterAutoscaler object.
func SetDefaults_ClusterAutoscaler(obj *ClusterAutoscaler) {
	if obj.ScaleDownDelayAfterAdd == nil {
		obj.ScaleDownDelayAfterAdd = &metav1.Duration{Duration: 1 * time.Hour}
	}
	if obj.ScaleDownDelayAfterDelete == nil {
		obj.ScaleDownDelayAfterDelete = &metav1.Duration{Duration: 0}
	}
	if obj.ScaleDownDelayAfterFailure == nil {
		obj.ScaleDownDelayAfterFailure = &metav1.Duration{Duration: 3 * time.Minute}
	}
	if obj.ScaleDownUnneededTime == nil {
		obj.ScaleDownUnneededTime = &metav1.Duration{Duration: 30 * time.Minute}
	}
	if obj.ScaleDownUtilizationThreshold == nil {
		obj.ScaleDownUtilizationThreshold = new(float64(0.5))
	}
	if obj.ScanInterval == nil {
		obj.ScanInterval = &metav1.Duration{Duration: 10 * time.Second}
	}
	if obj.Expander == nil {
		leastWaste := ClusterAutoscalerExpanderLeastWaste
		obj.Expander = &leastWaste
	}
	if obj.MaxNodeProvisionTime == nil {
		obj.MaxNodeProvisionTime = &metav1.Duration{Duration: 20 * time.Minute}
	}
	if obj.MaxGracefulTerminationSeconds == nil {
		obj.MaxGracefulTerminationSeconds = new(int32(600))
	}
	if obj.IgnoreDaemonsetsUtilization == nil {
		obj.IgnoreDaemonsetsUtilization = new(false)
	}
	if obj.EmitPerNodeGroupMetrics == nil {
		obj.EmitPerNodeGroupMetrics = new(false)
	}
	if obj.Verbosity == nil {
		obj.Verbosity = new(int32(2))
	}
	if obj.NewPodScaleUpDelay == nil {
		obj.NewPodScaleUpDelay = &metav1.Duration{Duration: 0}
	}
	if obj.MaxScaleDownParallelism == nil {
		obj.MaxScaleDownParallelism = new(int32(10))
	}
	if obj.MaxDrainParallelism == nil {
		obj.MaxDrainParallelism = new(int32(1))
	}
	if obj.InitialNodeGroupBackoffDuration == nil {
		obj.InitialNodeGroupBackoffDuration = &metav1.Duration{Duration: 5 * time.Minute}
	}
	if obj.MaxNodeGroupBackoffDuration == nil {
		obj.MaxNodeGroupBackoffDuration = &metav1.Duration{Duration: 30 * time.Minute}
	}
	if obj.NodeGroupBackoffResetTimeout == nil {
		obj.NodeGroupBackoffResetTimeout = &metav1.Duration{Duration: 3 * time.Hour}
	}
	if obj.MaxBinpackingTime == nil {
		obj.MaxBinpackingTime = &metav1.Duration{Duration: 5 * time.Minute}
	}
	if obj.MaxTotalUnreadyPercentage == nil {
		obj.MaxTotalUnreadyPercentage = new(float64(45))
	}
	if obj.OkTotalUnreadyCount == nil {
		obj.OkTotalUnreadyCount = new(int32(3))
	}
}

// Helper functions

func calculateDefaultNodeCIDRMaskSize(shoot *ShootSpec) *int32 {
	var maxPods int32 = 110 // default maxPods setting on kubelet

	if shoot != nil && shoot.Kubernetes.Kubelet != nil && shoot.Kubernetes.Kubelet.MaxPods != nil {
		maxPods = *shoot.Kubernetes.Kubelet.MaxPods
	}

	for _, worker := range shoot.Provider.Workers {
		if worker.Kubernetes != nil && worker.Kubernetes.Kubelet != nil && worker.Kubernetes.Kubelet.MaxPods != nil && *worker.Kubernetes.Kubelet.MaxPods > maxPods {
			maxPods = *worker.Kubernetes.Kubelet.MaxPods
		}
	}

	// by having approximately twice as many available IP addresses as possible Pods, Kubernetes is able to mitigate IP address reuse as Pods are added to and removed from a node.
	nodeCidrRange := 32 - int32(math.Ceil(math.Log2(float64(maxPods*2))))
	return &nodeCidrRange
}

func addTolerations(tolerations *[]Toleration, additionalTolerations ...Toleration) {
	existingTolerations := sets.New(*tolerations...)

	for _, toleration := range additionalTolerations {
		if existingTolerations.Has(Toleration{Key: toleration.Key}) || existingTolerations.Has(toleration) {
			continue
		}

		*tolerations = append(*tolerations, toleration)
	}
}
