// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardener

import (
	"encoding/json"
	"os"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/apis/utils/timewindow"
)

// DefaultManagedSeedName returns the name of the managed seed used in e2e tests
func DefaultManagedSeedName() string {
	if os.Getenv("OPERATOR_SEED") == "true" {
		return "e2e-mngdseed-op"
	}
	return "e2e-managedseed"
}

func baseShoot(name string) *gardencorev1beta1.Shoot {
	return &gardencorev1beta1.Shoot{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "garden-local",
		},
		Spec: gardencorev1beta1.ShootSpec{
			ControlPlane: getShootControlPlane(),
			Region:       "local",
			CloudProfile: &gardencorev1beta1.CloudProfileReference{
				Name: "local",
			},
			Kubernetes: gardencorev1beta1.Kubernetes{
				Version:               "1.37",
				KubeAPIServer:         &gardencorev1beta1.KubeAPIServerConfig{},
				KubeControllerManager: &gardencorev1beta1.KubeControllerManagerConfig{},
			},
			Provider: gardencorev1beta1.Provider{
				Type: "local",
			},
			Extensions: []gardencorev1beta1.Extension{
				{Type: "local-ext-seed"},
				{Type: "local-ext-shoot"},
			},
			Maintenance: getDelayedShootMaintenance(),
		},
	}
}

// DefaultShoot returns a Shoot object with default values for the e2e tests.
func DefaultShoot(name string) *gardencorev1beta1.Shoot {
	return defaultShoot(name, true)
}

func defaultShoot(name string, overlay bool) *gardencorev1beta1.Shoot {
	shoot := baseShoot(name)

	metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.AnnotationShootCloudConfigExecutionMaxDelaySeconds, "0")
	metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.AnnotationAuthenticationIssuer, v1beta1constants.AnnotationAuthenticationIssuerManaged)

	shoot.Spec.CredentialsBindingName = new("local")
	shoot.Spec.Kubernetes.Kubelet = &gardencorev1beta1.KubeletConfig{
		SerializeImagePulls: new(false),
		RegistryPullQPS:     new(int32(10)),
		RegistryBurst:       new(int32(20)),
	}
	shoot.Spec.Networking = &gardencorev1beta1.Networking{
		Type: new("calico"),
		// Must be within 10.0.0.0/16 (subnet of kind pod CIDR 10.0.0.0/15, but disjoint with seed pod CIDR 10.1.0.0/16).
		Nodes: new("10.0.0.0/16"),
	}
	shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, DefaultWorker("local", nil))
	shoot.Spec.Extensions = append(shoot.Spec.Extensions, gardencorev1beta1.Extension{Type: "local-ext-shoot-after-worker"})

	isIPv6 := os.Getenv("IPFAMILY") == "ipv6"
	if isIPv6 {
		shoot.Spec.Networking.IPFamilies = []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv6}
		// Must be within fd00:10:1:100::/56 (subnet of kind pod CIDR fd00:10:1::/48, but disjoint with seed pod CIDR fd00:10:1::/56).
		shoot.Spec.Networking.Nodes = new("fd00:10:1:100::/56")
	}

	calicoCfg := calicoConfig(isIPv6, overlay)
	raw, err := json.Marshal(calicoCfg)
	if err != nil {
		panic(err)
	}
	shoot.Spec.Networking.ProviderConfig = &runtime.RawExtension{Raw: raw}

	return shoot
}

// DefaultWorkerlessShoot returns a workerless Shoot object with default values for the e2e tests.
func DefaultWorkerlessShoot(name string) *gardencorev1beta1.Shoot {
	shoot := baseShoot(name + "-wl")

	if os.Getenv("IPFAMILY") == "ipv6" {
		shoot.Spec.Networking = &gardencorev1beta1.Networking{
			IPFamilies: []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv6},
		}
	}

	return shoot
}

// DefaultOverlappingShoot returns a Shoot object with CIDR ranges overlapping with the
// seed pod and service ranges of the default garden for the e2e tests.
func DefaultOverlappingShoot(name string) *gardencorev1beta1.Shoot {
	shoot := DefaultShoot(name + "-ovr")
	shoot.Spec.Networking.Pods = new("10.1.0.0/16")
	shoot.Spec.Networking.Services = new("10.2.0.0/16")

	return shoot
}

// DefaultNativeRoutingShoot returns a Shoot object with native networking enabled (overlay disabled).
func DefaultNativeRoutingShoot(name string) *gardencorev1beta1.Shoot {
	return defaultShoot(name, false)
}

// DefaultWorker returns a Worker object with default values for the e2e tests.
func DefaultWorker(name string, updateStrategy *gardencorev1beta1.MachineUpdateStrategy) gardencorev1beta1.Worker {
	return gardencorev1beta1.Worker{
		Name: name,
		Machine: gardencorev1beta1.Machine{
			Type: "local",
		},
		CRI: &gardencorev1beta1.CRI{
			Name: gardencorev1beta1.CRINameContainerD,
		},
		Labels: map[string]string{
			"foo": "bar",
		},
		UpdateStrategy: new(ptr.Deref(updateStrategy, gardencorev1beta1.AutoRollingUpdate)),
		Minimum:        1,
		Maximum:        1,
	}
}

// DefaultNamespacedCloudProfile returns a NamespacedCloudProfile object with default values for the e2e tests.
func DefaultNamespacedCloudProfile() *gardencorev1beta1.NamespacedCloudProfile {
	return &gardencorev1beta1.NamespacedCloudProfile{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "my-profile",
			Namespace: "garden-local",
		},
		Spec: gardencorev1beta1.NamespacedCloudProfileSpec{
			Parent: gardencorev1beta1.CloudProfileReference{
				Kind: "CloudProfile",
				Name: "local",
			},
		},
	}
}

// getShootControlPlane returns a ControlPlane object based on env variable SHOOT_FAILURE_TOLERANCE_TYPE value
func getShootControlPlane() *gardencorev1beta1.ControlPlane {
	if os.Getenv("SHOOT_FAILURE_TOLERANCE_TYPE") == "" {
		return nil
	}

	return &gardencorev1beta1.ControlPlane{
		HighAvailability: &gardencorev1beta1.HighAvailability{
			FailureTolerance: gardencorev1beta1.FailureTolerance{
				Type: GetFailureToleranceType(),
			},
		},
	}
}

// GetFailureToleranceType returns a failureToleranceType based on env variable SHOOT_FAILURE_TOLERANCE_TYPE value
func GetFailureToleranceType() gardencorev1beta1.FailureToleranceType {
	var failureToleranceType gardencorev1beta1.FailureToleranceType

	switch os.Getenv("SHOOT_FAILURE_TOLERANCE_TYPE") {
	case "zone":
		failureToleranceType = gardencorev1beta1.FailureToleranceTypeZone
	case "node":
		failureToleranceType = gardencorev1beta1.FailureToleranceTypeNode
	}
	return failureToleranceType
}

// This computes a time window for Shoot maintenance which is ensured to be at least 2 hours in the future.
// This is to prevent that we create Shoots in our e2e tests which are immediately in maintenance, since this can cause
// that they might be reconciled multiple times (e.g., when gardenlet restarts). This might be undesired in some
// test cases (e.g., upgrade tests).
func getDelayedShootMaintenance() *gardencorev1beta1.Maintenance {
	hour := (time.Now().UTC().Hour() + 3) % 24

	return &gardencorev1beta1.Maintenance{TimeWindow: &gardencorev1beta1.MaintenanceTimeWindow{
		Begin: timewindow.NewMaintenanceTime(hour, 0, 0).Formatted(),
		End:   timewindow.NewMaintenanceTime((hour+1)%24, 0, 0).Formatted(),
	}}
}

// calicoNetworkConfig redefines some config options from calico's NetworkConfig to avoid importing calico extension
type calicoNetworkConfig struct {
	Typha   *calicoNetworkConfigTypha   `json:"typha,omitempty"`
	IPv6    *calicoNetworkConfigIPv6    `json:"ipv6,omitempty"`
	Overlay *calicoNetworkConfigOverlay `json:"overlay,omitempty"`
}

type calicoNetworkConfigIPv6 struct {
	SourceNATEnabled bool `json:"sourceNATEnabled"`
}

type calicoNetworkConfigOverlay struct {
	Enabled bool `json:"enabled"`
}

type calicoNetworkConfigTypha struct {
	Enabled bool `json:"enabled"`
}

func calicoConfig(ipv6, overlay bool) calicoNetworkConfig {
	calicoCfg := calicoNetworkConfig{
		// Disable calico-typha: during data plane rolls (e.g. HA zone updates, control plane migration) Typha's
		// watcher cache can block resync for 30m after a transient kube-apiserver outage, leaving newly rolled pods
		// with unprogrammed network interfaces. Without Typha, Felix watches the kube-apiserver directly.
		Typha: &calicoNetworkConfigTypha{
			Enabled: false,
		},
		Overlay: &calicoNetworkConfigOverlay{
			Enabled: overlay,
		},
	}
	if ipv6 {
		calicoCfg.IPv6 = &calicoNetworkConfigIPv6{
			SourceNATEnabled: true,
		}
	}

	return calicoCfg
}
