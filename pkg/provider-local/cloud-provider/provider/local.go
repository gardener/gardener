// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"io"
	"strconv"

	dockerclient "github.com/docker/docker/client"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	cloudprovider "k8s.io/cloud-provider"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gardener/gardener/pkg/client/kubernetes"
	cloudproviderv1alpha1 "github.com/gardener/gardener/pkg/provider-local/cloud-provider/api/v1alpha1"
	"github.com/gardener/gardener/pkg/provider-local/cloud-provider/instances"
	"github.com/gardener/gardener/pkg/provider-local/cloud-provider/loadbalancer"
	"github.com/gardener/gardener/pkg/provider-local/cloud-provider/routes"
)

// Name is the name of the local cloud provider as specified in the cloud controller manager's --cloud-provider flag.
const Name = "local"

var configDecoder runtime.Decoder

func init() {
	configScheme := runtime.NewScheme()
	utilruntime.Must(cloudproviderv1alpha1.AddToScheme(configScheme))
	configDecoder = serializer.NewCodecFactory(configScheme, serializer.EnableStrict).UniversalDecoder()
}

// Register registers the cloud provider implementation for the cloud-controller-manager.
// Other implementations typically call this function from their init() function, requiring an anyonymous import of this
// package in the main package of the cloud-controller-manager. We take a more explicit approach here by calling this
// function directly from the main package.
func Register() {
	cloudprovider.RegisterCloudProvider(Name, func(config io.Reader) (cloudprovider.Interface, error) {
		cfg, err := readConfig(config)
		if err != nil {
			return nil, err
		}

		return New(cfg)
	})
}

func readConfig(reader io.Reader) (*cloudproviderv1alpha1.CloudProviderConfig, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("error reading config file: %w", err)
	}

	cfg := &cloudproviderv1alpha1.CloudProviderConfig{}
	if err = runtime.DecodeInto(configDecoder, data, cfg); err != nil {
		return nil, fmt.Errorf("error decoding config: %w", err)
	}

	return cfg, nil
}

// New returns a new instance of the local cloud provider implementation.
func New(cfg *cloudproviderv1alpha1.CloudProviderConfig) (cloudprovider.Interface, error) {
	dockerClient, err := dockerclient.NewClientWithOpts(dockerclient.WithAPIVersionNegotiation())
	if err != nil {
		return nil, fmt.Errorf("failed to create Docker client: %w", err)
	}

	runtimeClientSet, err := createRuntimeClientSet(cfg.RuntimeCluster)
	if err != nil {
		return nil, fmt.Errorf("failed to create clientset for runtime cluster: %w", err)
	}

	cloudProvider := &Local{
		loadBalancer: &loadbalancer.Provider{
			Config:       cfg,
			DockerClient: dockerClient,
		},
	}

	// Node instances and routes are only supported for shoot clusters with managed infrastructure, where shoot nodes are backed by
	// machine pods in the runtime cluster. When running for the kind cluster itself or for self-hosted shoots with
	// unmanaged infrastructure (nodes are kind containers), the node controllers are not supported.
	if runtimeClientSet != nil {
		runtimeClient := runtimeClientSet.Client()
		cloudProvider.loadBalancer.RuntimeClient = runtimeClient
		cloudProvider.instances = &instances.Provider{
			Config:        cfg,
			RuntimeClient: runtimeClient,
		}

		if cfg.Routes != nil {
			cloudProvider.routes = routes.NewProvider(runtimeClient, dockerClient, runtimeClientSet.PodExecutor(), strconv.Itoa(int(cfg.Routes.TableID)), cfg.RuntimeCluster.Namespace)
		}
	}

	return cloudProvider, nil
}

func createRuntimeClientSet(cfg *cloudproviderv1alpha1.RuntimeCluster) (kubernetes.Interface, error) {
	if cfg == nil {
		return nil, nil
	}
	if cfg.Namespace == "" {
		return nil, fmt.Errorf("runtime cluster is configured but namespace is not set")
	}

	return kubernetes.NewClientFromFile("", ptr.Deref(cfg.Kubeconfig, ""),
		kubernetes.WithClientOptions(client.Options{Scheme: kubernetes.SeedScheme}),
		kubernetes.WithDisabledCachedClient(),
	)
}

// Local implements the cloudprovider.Interface.
type Local struct {
	loadBalancer *loadbalancer.Provider
	instances    *instances.Provider
	routes       *routes.Provider
}

// ProviderName returns the cloud provider ID. Selected by the --cloud-provider flag of cloud-controller-manager.
func (l *Local) ProviderName() string {
	return Name
}

// HasClusterID returns true if a ClusterID is required and set
func (l *Local) HasClusterID() bool {
	return true
}

// Initialize provides the cloud with a kubernetes client builder and may spawn goroutines to perform housekeeping or
// run custom controllers specific to the cloud provider.
// Any tasks started here should be cleaned up when the stop channel closes.
func (l *Local) Initialize(_ cloudprovider.ControllerClientBuilder, _ <-chan struct{}) {
	// no initialization needed for now
}

// LoadBalancer returns a balancer interface. Also returns true if the interface is supported, false otherwise.
func (l *Local) LoadBalancer() (cloudprovider.LoadBalancer, bool) { return l.loadBalancer, true }

// Instances returns an instances interface. Also returns true if the interface is supported, false otherwise.
func (l *Local) Instances() (cloudprovider.Instances, bool) { return nil, false }

// InstancesV2 is an implementation for instances and should only be implemented by external cloud providers.
// Implementing InstancesV2 is behaviorally identical to Instances but is optimized to significantly reduce API calls to
// the cloud provider when registering and syncing nodes. Implementation of this interface will disable calls to the
// Zones interface. Also returns true if the interface is supported, false otherwise.
func (l *Local) InstancesV2() (cloudprovider.InstancesV2, bool) {
	if l.instances == nil {
		return nil, false
	}
	return l.instances, true
}

// Zones returns a zones interface. Also returns true if the interface is supported, false otherwise.
//
// Deprecated: Zones is deprecated in favor of retrieving zone/region information from InstancesV2.
// This interface will not be called if InstancesV2 is enabled.
func (l *Local) Zones() (cloudprovider.Zones, bool) { return nil, false }

// Clusters returns a clusters interface.  Also returns true if the interface is supported, false otherwise.
func (l *Local) Clusters() (cloudprovider.Clusters, bool) { return nil, false }

// Routes returns a routes interface along with whether the interface is supported.
func (l *Local) Routes() (cloudprovider.Routes, bool) { return l.routes, l.routes != nil }
