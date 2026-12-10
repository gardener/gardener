// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	goruntime "runtime"
	"slices"
	"strconv"
	"time"

	"github.com/go-logr/logr"
	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	eventsv1 "k8s.io/api/events/v1"
	eventsv1beta1 "k8s.io/api/events/v1beta1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	kubernetesclientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/component-base/version/verflag"
	"k8s.io/utils/clock"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	controllerconfig "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	controllerwebhook "sigs.k8s.io/controller-runtime/pkg/webhook"

	"github.com/gardener/gardener/cmd/utils/initrun"
	"github.com/gardener/gardener/pkg/api/indexer"
	resourcemanagerconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/resourcemanager/v1alpha1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/controllerutils"
	"github.com/gardener/gardener/pkg/controllerutils/routes"
	gardenerhealthz "github.com/gardener/gardener/pkg/healthz"
	"github.com/gardener/gardener/pkg/resourcemanager/bootstrappers"
	resourcemanagerclient "github.com/gardener/gardener/pkg/resourcemanager/client"
	"github.com/gardener/gardener/pkg/resourcemanager/controller"
	"github.com/gardener/gardener/pkg/resourcemanager/controller/kubeapiserverendpoints"
	"github.com/gardener/gardener/pkg/resourcemanager/webhook"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
)

// Name is a const for the name of this component.
const Name = "gardener-resource-manager"

// NewCommand creates a new cobra.Command for running gardener-resource-manager.
func NewCommand() *cobra.Command {
	opts := &options{
		extraTargetNamespaces: make([]string, 0),
	}

	cmd := &cobra.Command{
		Use:   Name,
		Short: "Launch the " + Name,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			log, err := initrun.InitRun(cmd, opts, Name)
			if err != nil {
				return err
			}
			return run(cmd.Context(), log, opts.config)
		},
	}

	flags := cmd.Flags()
	verflag.AddFlags(flags)
	opts.addFlags(flags)

	return cmd
}

func run(ctx context.Context, log logr.Logger, cfg *resourcemanagerconfigv1alpha1.ResourceManagerConfiguration) error {
	log.Info("Getting rest configs")
	if kubeconfig := os.Getenv("KUBECONFIG"); kubeconfig != "" {
		cfg.SourceClientConnection.Kubeconfig = kubeconfig
	}

	sourceRESTConfig, err := kubernetes.RESTConfigFromClientConnectionConfiguration(&cfg.SourceClientConnection.ClientConnectionConfiguration, nil, kubernetes.AuthTokenFile)
	if err != nil {
		return err
	}

	var (
		targetRESTConfig *rest.Config
		managerScheme    = resourcemanagerclient.CombinedScheme
	)

	if cfg.TargetClientConnection != nil {
		if kubeconfig := os.Getenv("TARGET_KUBECONFIG"); kubeconfig != "" {
			cfg.TargetClientConnection.Kubeconfig = kubeconfig
		}

		var err error
		targetRESTConfig, err = kubernetes.RESTConfigFromClientConnectionConfiguration(&cfg.TargetClientConnection.ClientConnectionConfiguration, nil, kubernetes.AuthTokenFile)
		if err != nil {
			return err
		}

		managerScheme = resourcemanagerclient.SourceScheme
	}

	var extraHandlers map[string]http.Handler
	if cfg.Debugging != nil && ptr.Deref(cfg.Debugging.EnableProfiling, false) {
		extraHandlers = routes.ProfilingHandlers
		if ptr.Deref(cfg.Debugging.EnableContentionProfiling, false) {
			goruntime.SetBlockProfileRate(1)
		}
	}

	var sourceCacheByObject map[client.Object]cache.ByObject
	if targetRESTConfig != nil && cfg.Controllers.KubeAPIServerEndpoints.Enabled {
		sourceCacheByObject = map[client.Object]cache.ByObject{
			&corev1.Pod{}: {
				Namespaces: map[string]cache.Config{
					cfg.Controllers.KubeAPIServerEndpoints.Namespace: {
						LabelSelector: labels.SelectorFromSet(kubeapiserverendpoints.KubeAPIServerPodLabels),
					},
				},
			},
		}
	}

	log.Info("Setting up manager")
	mgr, err := manager.New(sourceRESTConfig, manager.Options{
		Logger:                  log,
		Scheme:                  managerScheme,
		GracefulShutdownTimeout: new(5 * time.Second),
		Cache: cache.Options{
			DefaultNamespaces: getCacheConfig(cfg.SourceClientConnection.Namespaces),
			SyncPeriod:        &cfg.SourceClientConnection.CacheResyncPeriod.Duration,
			ByObject:          sourceCacheByObject,
		},
		Controller: controllerconfig.Controller{
			CacheSyncTimeout: cfg.Controllers.CacheSyncTimeout.Duration,
		},
		HealthProbeBindAddress: net.JoinHostPort(cfg.Server.HealthProbes.BindAddress, strconv.Itoa(int(cfg.Server.HealthProbes.Port))),
		Metrics: metricsserver.Options{
			BindAddress:   net.JoinHostPort(cfg.Server.Metrics.BindAddress, strconv.Itoa(int(cfg.Server.Metrics.Port))),
			ExtraHandlers: extraHandlers,
		},

		LeaderElection:                *cfg.LeaderElection.LeaderElect,
		LeaderElectionResourceLock:    cfg.LeaderElection.ResourceLock,
		LeaderElectionID:              cfg.LeaderElection.ResourceName,
		LeaderElectionNamespace:       cfg.LeaderElection.ResourceNamespace,
		LeaderElectionReleaseOnCancel: true,
		LeaseDuration:                 &cfg.LeaderElection.LeaseDuration.Duration,
		RenewDeadline:                 &cfg.LeaderElection.RenewDeadline.Duration,
		RetryPeriod:                   &cfg.LeaderElection.RetryPeriod.Duration,

		WebhookServer: controllerwebhook.NewServer(controllerwebhook.Options{
			Host:    cfg.Server.Webhooks.BindAddress,
			Port:    int(cfg.Server.Webhooks.Port),
			CertDir: cfg.Server.Webhooks.TLS.ServerCertDir,
		}),
	})
	if err != nil {
		return err
	}

	log.Info("Setting up health check endpoints")
	sourceClientSet, err := kubernetesclientset.NewForConfig(sourceRESTConfig)
	if err != nil {
		return fmt.Errorf("could not create clientset for source cluster: %+v", err)
	}

	if err := mgr.AddHealthzCheck("ping", healthz.Ping); err != nil {
		return err
	}
	if err := mgr.AddHealthzCheck("apiserver-healthz", gardenerhealthz.NewAPIServerHealthz(ctx, sourceClientSet.RESTClient())); err != nil {
		return err
	}
	if err := mgr.AddHealthzCheck("source-informer-sync", gardenerhealthz.NewCacheSyncHealthzWithDeadline(mgr.GetLogger(), clock.RealClock{}, mgr.GetCache(), gardenerhealthz.DefaultCacheSyncDeadline)); err != nil {
		return err
	}
	if err := mgr.AddReadyzCheck("source-informer-sync", gardenerhealthz.NewCacheSyncHealthz(mgr.GetCache())); err != nil {
		return err
	}
	if err := mgr.AddReadyzCheck("webhook-server", mgr.GetWebhookServer().StartedChecker()); err != nil {
		return err
	}

	var targetCluster cluster.Cluster = mgr
	if targetRESTConfig != nil {
		log.Info("Setting up cluster object for target")
		targetCluster, err = cluster.New(targetRESTConfig, func(opts *cluster.Options) {
			opts.Scheme = resourcemanagerclient.TargetScheme
			opts.Logger = log

			// use dynamic rest mapper for target cluster, which will automatically rediscover resources on NoMatchErrors
			// but is rate-limited to not issue to many discovery calls (rate-limit shared across all reconciliations)
			opts.MapperProvider = apiutil.NewDynamicRESTMapper

			opts.Cache.ByObject = map[client.Object]cache.ByObject{}

			if cfg.Webhooks.NodeAgentAuthorizer.Enabled {
				// If you add a new resource to opts.Cache.ByObject and explicitly set the Namespaces field, make sure
				// to check the usages of LIST calls for these objects in the pkg/resourcemanager directories. You might
				// need to add the client.InNamespace() filter option now that (potentially more) namespaces are
				// considered by the cache.
				// The same goes for WATCHes in controllers (you might need to add new predicates that filter by the
				// namespaces).
				opts.Cache.ByObject[&corev1.Pod{}] = cache.ByObject{
					Namespaces: map[string]cache.Config{cache.AllNamespaces: {}}, // Needed for node-agent-authorizer webhook
				}
			}

			if cfg.Controllers.KubeAPIServerEndpoints.Enabled &&
				len(cfg.TargetClientConnection.Namespaces) > 0 &&
				!slices.Contains(cfg.TargetClientConnection.Namespaces, corev1.NamespaceDefault) {
				endpointsNamespaces := getCacheConfig(cfg.TargetClientConnection.Namespaces)
				endpointsNamespaces[corev1.NamespaceDefault] = cache.Config{
					FieldSelector: fields.OneTermEqualSelector("metadata.name", "kubernetes"),
				}
				opts.Cache.ByObject[&corev1.Endpoints{}] = cache.ByObject{
					Namespaces: endpointsNamespaces,
				}

				endpointSliceNamespaces := getCacheConfig(cfg.TargetClientConnection.Namespaces)
				endpointSliceNamespaces[corev1.NamespaceDefault] = cache.Config{
					LabelSelector: labels.SelectorFromSet(map[string]string{
						discoveryv1.LabelServiceName: "kubernetes",
					}),
				}
				opts.Cache.ByObject[&discoveryv1.EndpointSlice{}] = cache.ByObject{
					Namespaces: endpointSliceNamespaces,
				}
			}

			// This restricts the cache to only watch the namespaces that are configured in the target client
			// connection. Note that this does not apply for the resources in opts.Cache.ByObject for which the
			// Namespaces are explicitly set (see above).
			opts.Cache.DefaultNamespaces = getCacheConfig(cfg.TargetClientConnection.Namespaces)
			opts.Cache.SyncPeriod = &cfg.TargetClientConnection.CacheResyncPeriod.Duration

			opts.Client.Cache = &client.CacheOptions{
				DisableFor: []client.Object{
					&corev1.Event{},
					&eventsv1beta1.Event{},
					&eventsv1.Event{},
				},
			}
		})
		if err != nil {
			return fmt.Errorf("could not instantiate target cluster: %w", err)
		}

		log.Info("Setting up checks for target informer sync")
		if err := mgr.AddHealthzCheck("target-informer-sync", gardenerhealthz.NewCacheSyncHealthzWithDeadline(mgr.GetLogger(), clock.RealClock{}, targetCluster.GetCache(), gardenerhealthz.DefaultCacheSyncDeadline)); err != nil {
			return err
		}
		if err := mgr.AddReadyzCheck("target-informer-sync", gardenerhealthz.NewCacheSyncHealthz(targetCluster.GetCache())); err != nil {
			return err
		}

		log.Info("Adding target cluster to manager")
		if err := mgr.Add(targetCluster); err != nil {
			return fmt.Errorf("failed adding target cluster to manager: %w", err)
		}
	}

	log.Info("Adding field indexes to informers")
	if err := addAllFieldIndexes(ctx, targetCluster.GetFieldIndexer()); err != nil {
		return fmt.Errorf("failed adding indexes: %w", err)
	}

	zoneCapNodeSelector, err := computeZoneCapNodeSelector(ctx, cfg, targetCluster.GetAPIReader())
	if err != nil {
		return fmt.Errorf("failed determining zone cap node selector: %w", err)
	}

	log.Info("Adding webhook handlers to manager")
	if err := webhook.AddToManager(mgr, mgr, targetCluster, cfg, zoneCapNodeSelector); err != nil {
		return fmt.Errorf("failed adding webhook handlers to manager: %w", err)
	}

	log.Info("Adding controllers to manager")
	if err := mgr.Add(&controllerutils.ControlledRunner{
		Manager:            mgr,
		BootstrapRunnables: []manager.Runnable{&bootstrappers.IdentityDeterminer{Logger: log, SourceClient: mgr.GetClient(), Config: cfg}},
		ActualRunnables: []manager.Runnable{manager.RunnableFunc(func(context.Context) error {
			return controller.AddToManager(ctx, mgr, mgr, targetCluster, cfg, zoneCapNodeSelector)
		})},
	}); err != nil {
		return fmt.Errorf("failed adding controllers to manager: %w", err)
	}

	log.Info("Starting manager")
	return mgr.Start(ctx)
}

func addAllFieldIndexes(ctx context.Context, i client.FieldIndexer) error {
	for _, fn := range []func(context.Context, client.FieldIndexer) error{
		// core/v1 API group
		indexer.AddPodNodeName,
		indexer.AddServiceNamespaceSelectors,
	} {
		if err := fn(ctx, i); err != nil {
			return err
		}
	}

	return nil
}

func getCacheConfig(namespaces []string) map[string]cache.Config {
	cacheConfig := map[string]cache.Config{}

	for _, namespace := range namespaces {
		cacheConfig[namespace] = cache.Config{}
	}

	return cacheConfig
}

// computeZoneCapNodeSelector determines the node label selector used to cap the zones derived from the HA config
// namespace annotation to the zones of actually schedulable nodes. In shoot-targeting GRMs (hosted or self-hosted)
// only nodes labeled with `worker.gardener.cloud/system-components=true` are considered; in seed/runtime GRMs all
// nodes are considered (no label filter); in GRMs targeting a non-shoot cluster (e.g. the virtual garden) zone
// capping is disabled entirely (nil).
func computeZoneCapNodeSelector(ctx context.Context, cfg *resourcemanagerconfigv1alpha1.ResourceManagerConfiguration, targetClient client.Reader) (client.MatchingLabels, error) {
	if !cfg.Webhooks.HighAvailabilityConfig.Enabled {
		return nil, nil
	}

	if cfg.TargetClientConnection != nil {
		// Two-cluster mode. Shoot clusters (hosted and self-hosted) have their `kube-system` namespace labeled with
		// `high-availability-config.resources.gardener.cloud/consider=true` by the shoot namespaces component. GRMs
		// targeting a non-shoot cluster such as the virtual garden do not have this label and must not cap zones
		// (their target has no system-component worker nodes).
		namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: metav1.NamespaceSystem}}
		if err := targetClient.Get(ctx, client.ObjectKeyFromObject(namespace), namespace); err != nil {
			return nil, fmt.Errorf("failed to read %q namespace in target cluster: %w", namespace.Name, err)
		}
		if namespace.Labels[resourcesv1alpha1.HighAvailabilityConfigConsider] == "true" {
			return client.MatchingLabels{v1beta1constants.LabelWorkerPoolSystemComponents: "true"}, nil
		}
		return nil, nil
	}

	// Single-cluster mode: check whether the cluster is a self-hosted shoot.
	if isSelfHostedShoot, err := gardenerutils.ClusterIsSelfHostedShoot(ctx, targetClient); err != nil {
		return nil, fmt.Errorf("failed to determine whether cluster is a self-hosted shoot: %w", err)
	} else if isSelfHostedShoot {
		return client.MatchingLabels{v1beta1constants.LabelWorkerPoolSystemComponents: "true"}, nil
	}

	// Single-cluster mode targeting a non-shoot (seed/runtime GRM): consider all nodes.
	return client.MatchingLabels{}, nil
}
