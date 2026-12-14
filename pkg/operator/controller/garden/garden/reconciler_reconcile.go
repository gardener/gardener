// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package garden

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/go-logr/logr"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	monitoringv1alpha1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1alpha1"
	istionetworkingv1beta1 "istio.io/client-go/pkg/apis/networking/v1beta1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/util/sets"
	kubernetesclientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdlatest "k8s.io/client-go/tools/clientcmd/api/latest"
	clientcmdv1 "k8s.io/client-go/tools/clientcmd/api/v1"
	"k8s.io/component-base/version"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/yaml"

	"github.com/gardener/gardener/imagevector"
	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	extensionsv1alpha1helper "github.com/gardener/gardener/pkg/api/extensions/v1alpha1/helper"
	"github.com/gardener/gardener/pkg/api/operator/v1alpha1/helper"
	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1 "github.com/gardener/gardener/pkg/apis/core/v1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	seedmanagementv1alpha1 "github.com/gardener/gardener/pkg/apis/seedmanagement/v1alpha1"
	"github.com/gardener/gardener/pkg/apis/utils/timewindow"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/client/kubernetes/clientmap/keys"
	"github.com/gardener/gardener/pkg/component"
	"github.com/gardener/gardener/pkg/component/etcd/etcd"
	"github.com/gardener/gardener/pkg/component/extensions/dnsrecord"
	gardenerapiserver "github.com/gardener/gardener/pkg/component/gardener/apiserver"
	gardenerdashboard "github.com/gardener/gardener/pkg/component/gardener/dashboard"
	"github.com/gardener/gardener/pkg/component/gardener/resourcemanager"
	kubeapiserver "github.com/gardener/gardener/pkg/component/kubernetes/apiserver"
	kubeapiserverexposure "github.com/gardener/gardener/pkg/component/kubernetes/apiserverexposure"
	"github.com/gardener/gardener/pkg/component/networking/istio"
	"github.com/gardener/gardener/pkg/component/observability/monitoring/prometheus"
	aggregateprometheus "github.com/gardener/gardener/pkg/component/observability/monitoring/prometheus/aggregate"
	gardenprometheus "github.com/gardener/gardener/pkg/component/observability/monitoring/prometheus/garden"
	monitoringutils "github.com/gardener/gardener/pkg/component/observability/monitoring/utils"
	"github.com/gardener/gardener/pkg/component/shared"
	"github.com/gardener/gardener/pkg/controllerutils"
	"github.com/gardener/gardener/pkg/extensions"
	"github.com/gardener/gardener/pkg/features"
	"github.com/gardener/gardener/pkg/utils"
	"github.com/gardener/gardener/pkg/utils/flow"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	"github.com/gardener/gardener/pkg/utils/gardener/operator"
	"github.com/gardener/gardener/pkg/utils/gardener/secretsrotation"
	"github.com/gardener/gardener/pkg/utils/gardener/tokenrequest"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
	"github.com/gardener/gardener/pkg/utils/retry"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
	secretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager"
)

func (r *Reconciler) reconcile(
	ctx context.Context,
	log logr.Logger,
	garden *operatorv1alpha1.Garden,
	secretsManager secretsmanager.Interface,
	targetVersion *semver.Version,
	runtimeIsSelfHostedShoot bool,
) error {
	if !controllerutil.ContainsFinalizer(garden, operatorv1alpha1.FinalizerName) {
		log.Info("Adding finalizer")
		if err := controllerutils.AddFinalizers(ctx, r.RuntimeClientSet.Client(), garden, operatorv1alpha1.FinalizerName); err != nil {
			return err
		}
	}

	// VPA is a prerequisite. If it's enabled then we deploy the CRD (and later also the related components) as part of
	// the flow. However, when it's disabled then we check whether it is indeed available (and fail, otherwise).
	if !vpaEnabled(garden.Spec.RuntimeCluster.Settings) {
		if _, err := r.RuntimeClientSet.Client().RESTMapper().RESTMapping(schema.GroupKind{Group: "autoscaling.k8s.io", Kind: "VerticalPodAutoscaler"}); err != nil {
			return fmt.Errorf("VPA is required for runtime cluster but CRD is not installed: %s", err)
		}
	}

	log.Info("Labeling and annotating namespace", "namespaceName", r.GardenNamespace)
	if err := gardenerutils.ReconcileGardenNamespace(ctx, r.RuntimeClientSet.Client(), r.GardenNamespace, garden.Spec.RuntimeCluster.Provider.Zones, true, nil); err != nil {
		return fmt.Errorf("failed to reconcile garden namespace %q: %w", r.GardenNamespace, err)
	}

	log.Info("Generating CA certificates for runtime and virtual clusters")
	for _, config := range caCertConfigurations() {
		if _, err := secretsManager.Generate(ctx, config, caCertGenerateOptionsFor(config.GetName(), helper.GetCARotationPhase(garden.Status.Credentials))...); err != nil {
			return err
		}
	}

	wildcardCert, err := gardenerutils.GetGardenWildcardCertificate(ctx, r.RuntimeClientSet.Client(), r.GardenNamespace)
	if err != nil {
		return err
	}

	log.Info("Instantiating component deployers")

	enableVali, err := valiEnabled(garden.Spec.RuntimeCluster.Networking)
	if err != nil {
		return err
	}

	extensionList := &operatorv1alpha1.ExtensionList{}
	if err := r.RuntimeClientSet.Client().List(ctx, extensionList); err != nil {
		return err
	}

	c, err := r.instantiateComponents(
		ctx,
		log,
		garden,
		secretsManager,
		targetVersion,
		wildcardCert,
		true,
		extensionList,
		runtimeIsSelfHostedShoot,
	)
	if err != nil {
		return err
	}

	if err := r.runRuntimeSetupFlow(ctx, log, garden, c, extensionList); err != nil {
		return err
	}

	const (
		secretsTypeKey                 = "secretsType"
		secretsTypeGardenAccess        = "garden access"
		secretsTypeWorkloadIdentity    = "workload identity"
		secretsTypeGardenletKubeconfig = "gardenlet kubeconfig" // #nosec G101 -- No credential.

		defaultTimeout  = 30 * time.Second
		defaultInterval = 5 * time.Second
	)

	var (
		kubeAPIServerConfig         *gardencorev1beta1.KubeAPIServerConfig
		kubeControllerManagerConfig *gardencorev1beta1.KubeControllerManagerConfig
	)

	if garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer != nil {
		kubeAPIServerConfig = garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.KubeAPIServerConfig
	}

	if garden.Spec.VirtualCluster.Kubernetes.KubeControllerManager != nil {
		kubeControllerManagerConfig = garden.Spec.VirtualCluster.Kubernetes.KubeControllerManager.KubeControllerManagerConfig
	}

	var (
		backupConfigured        = helper.GetETCDMainBackup(garden) != nil
		virtualClusterClientSet kubernetes.Interface
		virtualClusterClient    client.Client
		defaultEncryptedGVKs    = append(gardenerutils.DefaultGardenerGVKsForEncryption(), gardenerutils.DefaultGVKsForEncryption()...)
		defaultEncryptedGRs     = append(gardenerutils.DefaultGardenerGroupResourcesForEncryption(), gardenerutils.DefaultGroupResourcesForEncryption()...)
		resourcesToEncrypt      = append(shared.StringifyGroupResources(getKubernetesResourcesForEncryption(garden)), shared.StringifyGroupResources(getGardenerResourcesForEncryption(garden))...)
		encryptedResources      = shared.NormalizeResources(helper.GetEncryptedResourcesInStatus(garden.Status))
		// Both kube-apiserver and garden-apiserver must use the same encryption provider type.
		// This is validated by a webhook, so we can read from either apiserver config.
		encryptionProviderToUse       = v1beta1helper.GetEncryptionProviderType(kubeAPIServerConfig)
		encryptionProvider            = helper.GetEncryptionProviderTypeInStatus(garden.Status)
		storageVersionMigratorEnabled = gardenerutils.IsStorageVersionMigratorFeatureGateEnabled(kubeAPIServerConfig, kubeControllerManagerConfig, targetVersion)

		globalObservabilitySecretLastRotationInitiationTimestamp int64

		g                              = flow.NewGraph("Garden reconciliation")
		generateGenericTokenKubeconfig = g.Add(flow.Task{
			Name: "Generating generic token kubeconfig",
			Fn: func(ctx context.Context) error {
				return r.generateGenericTokenKubeconfig(ctx, garden, secretsManager)
			},
		})
		reconcileIstioInternalLoadBalancingConfigMap = g.Add(flow.Task{
			Name: "Reconcile Istio internal load balancing ConfigMap",
			Fn: func(ctx context.Context) error {
				return r.reconcileIstioInternalLoadbalancingConfigMap(ctx, garden, c.istio.GetValues().IngressGateway)
			},
		})
		generateObservabilityIngressPassword = g.Add(flow.Task{
			Name: "Generating observability ingress password",
			Fn: func(ctx context.Context) error {
				return r.generateObservabilityIngressPassword(ctx, secretsManager)
			},
		})
		_ = g.Add(flow.Task{
			Name: "Deploying VPA for gardener-operator",
			Fn: func(ctx context.Context) error {
				return gardenerutils.ReconcileVPAForGardenerComponent(ctx, r.RuntimeClientSet.Client(), v1beta1constants.DeploymentNameGardenerOperator, r.GardenNamespace)
			},
		})
		_ = g.Add(flow.Task{
			Name: "Deploying ServiceMonitor for gardener-operator",
			Fn: func(ctx context.Context) error {
				return r.deployOperatorServiceMonitor(ctx)
			},
		})
		deployVPA = g.Add(flow.Task{
			Name: "Reconciling Kubernetes vertical pod autoscaler",
			Fn:   c.verticalPodAutoscaler.Deploy,
		})
		deployEtcdDruid = g.Add(flow.Task{
			Name: "Deploying ETCD Druid",
			Fn:   c.etcdDruid.Deploy,
		})
		deployIstio = g.Add(flow.Task{
			Name: "Deploying Istio",
			Fn:   component.OpWait(c.istio).Deploy,
		})
		syncPointSystemComponents = flow.NewTaskIDs(
			generateGenericTokenKubeconfig,
			generateObservabilityIngressPassword,
			deployVPA,
			deployEtcdDruid,
			deployIstio,
			reconcileIstioInternalLoadBalancingConfigMap,
		)

		waitUntilEtcdDruidReady = g.Add(flow.Task{
			Name:         "Waiting for ETCD Druid to be ready",
			Fn:           c.etcdDruid.Wait,
			Dependencies: flow.NewTaskIDs(deployEtcdDruid),
		})
		_ = g.Add(flow.Task{
			Name:         "Reconciling DNSRecords for virtual garden cluster and ingress controller",
			Fn:           func(ctx context.Context) error { return r.reconcileDNSRecords(ctx, log, garden) },
			SkipIf:       garden.Spec.DNS == nil,
			Dependencies: flow.NewTaskIDs(syncPointSystemComponents),
		})

		backupBucket = etcdMainBackupBucket(garden)

		deployEtcdBackupBucket = g.Add(flow.Task{
			Name: "Reconciling main ETCD backup bucket",
			Fn: func(ctx context.Context) error {
				if err := r.deployEtcdMainBackupBucket(ctx, garden, backupBucket); err != nil {
					return err
				}

				return extensions.WaitUntilExtensionObjectReady(
					ctx,
					r.RuntimeClientSet.Client(),
					log,
					backupBucket,
					extensionsv1alpha1.BackupBucketResource,
					2*time.Second,
					30*time.Second,
					time.Minute,
					nil,
				)
			},
			SkipIf: !backupConfigured,
		})
		deployEtcdBackupEntry = g.Add(flow.Task{
			Name: "Reconciling main ETCD backup entry",
			Fn: func(ctx context.Context) error {
				if backupBucket.Status.GeneratedSecretRef != nil {
					secretRef := *backupBucket.Status.GeneratedSecretRef
					if secretRef.Namespace == "" {
						secretRef.Namespace = r.GardenNamespace
					}
					c.etcdMainBackupEntry.SetSecretRef(secretRef)
				}

				c.etcdMainBackupEntry.SetBackupBucketProviderStatus(backupBucket.Status.ProviderStatus)
				return component.OpWait(c.etcdMainBackupEntry).Deploy(ctx)
			},
			SkipIf:       !backupConfigured,
			Dependencies: flow.NewTaskIDs(deployEtcdBackupBucket),
		})
		deployEtcds = g.Add(flow.Task{
			Name:         "Deploying main and events ETCDs of virtual garden",
			Fn:           r.deployEtcdsFunc(garden, c.etcdMain, c.etcdEvents),
			Dependencies: flow.NewTaskIDs(waitUntilEtcdDruidReady, deployEtcdBackupEntry),
		})
		waitUntilEtcdsReady = g.Add(flow.Task{
			Name:         "Waiting until main and event ETCDs report readiness",
			Fn:           flow.Parallel(c.etcdMain.Wait, c.etcdEvents.Wait),
			Dependencies: flow.NewTaskIDs(deployEtcds),
		})
		deployExtensionResourcesBeforeKAPI = g.Add(flow.Task{
			Name: "Deploying extension resources before kube-apiserver",
			Fn:   flow.TaskFn(c.extensions.DeployBeforeKubeAPIServer).RetryUntilTimeout(defaultInterval, defaultTimeout),
		})
		waitUntilExtensionResourcesBeforeKAPIReady = g.Add(flow.Task{
			Name:         "Waiting until extension resources handled before kube-apiserver are ready",
			Fn:           c.extensions.WaitBeforeKubeAPIServer,
			Dependencies: flow.NewTaskIDs(deployExtensionResourcesBeforeKAPI),
		})
		deployKubeAPIServerService = g.Add(flow.Task{
			Name:         "Deploying and waiting for kube-apiserver service in the runtime cluster",
			Fn:           component.OpWait(c.kubeAPIServerService).Deploy,
			Dependencies: flow.NewTaskIDs(syncPointSystemComponents),
		})
		deployKubeAPIServer = g.Add(flow.Task{
			Name:         "Deploying Kubernetes API Server",
			Fn:           r.deployKubeAPIServerFunc(garden, c.kubeAPIServer),
			Dependencies: flow.NewTaskIDs(waitUntilEtcdsReady, waitUntilExtensionResourcesBeforeKAPIReady),
		})
		waitUntilKubeAPIServerIsReady = g.Add(flow.Task{
			Name:         "Waiting until Kubernetes API server rolled out",
			Fn:           c.kubeAPIServer.Wait,
			Dependencies: flow.NewTaskIDs(deployKubeAPIServer),
		})
		deployKubeAPIServerServiceSNI = g.Add(flow.Task{
			Name:         "Deploying and waiting for Kubernetes API server service SNI",
			Fn:           component.OpWait(c.kubeAPIServerSNI).Deploy,
			Dependencies: flow.NewTaskIDs(waitUntilKubeAPIServerIsReady),
		})
		_ = g.Add(flow.Task{
			Name: "Cleaning up kube-apiserver TLS services",
			Fn: func(ctx context.Context) error {
				return r.cleanupKubeAPIServerTLSServices(ctx, log, garden, c.istio.GetValues().IngressGateway)
			},
			SkipIf:       features.DefaultFeatureGate.Enabled(features.IstioTLSTermination),
			Dependencies: flow.NewTaskIDs(deployKubeAPIServerServiceSNI),
		})
		deployKubeControllerManager = g.Add(flow.Task{
			Name: "Deploying Kubernetes Controller Manager",
			Fn: func(ctx context.Context) error {
				c.kubeControllerManager.SetReplicaCount(1)
				c.kubeControllerManager.SetRuntimeConfig(c.kubeAPIServer.GetValues().RuntimeConfig)
				var services []net.IPNet
				for _, svc := range garden.Spec.VirtualCluster.Networking.Services {
					_, cidr, err := net.ParseCIDR(svc)
					if err != nil {
						return fmt.Errorf("cannot parse service network CIDR '%s': %w", svc, err)
					}
					services = append(services, *cidr)
				}
				c.kubeControllerManager.SetServiceNetworks(services)
				return component.OpWait(c.kubeControllerManager).Deploy(ctx)
			},
			Dependencies: flow.NewTaskIDs(waitUntilKubeAPIServerIsReady),
		})
		deployVirtualGardenGardenerResourceManager = g.Add(flow.Task{
			Name:         "Deploying gardener-resource-manager for virtual garden",
			Fn:           r.deployVirtualGardenGardenerResourceManager(secretsManager, c.virtualGardenGardenerResourceManager),
			Dependencies: flow.NewTaskIDs(waitUntilKubeAPIServerIsReady),
		})
		waitUntilVirtualGardenGardenerResourceManagerIsReady = g.Add(flow.Task{
			Name:         "Waiting until gardener-resource-manager for virtual garden rolled out",
			Fn:           c.virtualGardenGardenerResourceManager.Wait,
			Dependencies: flow.NewTaskIDs(deployVirtualGardenGardenerResourceManager),
		})

		deployGardenerAPIServer = g.Add(flow.Task{
			Name:         "Deploying Gardener API Server",
			Fn:           r.deployGardenerAPIServerFunc(garden, c.gardenerAPIServer),
			Dependencies: flow.NewTaskIDs(waitUntilEtcdsReady, waitUntilKubeAPIServerIsReady, waitUntilVirtualGardenGardenerResourceManagerIsReady),
		})
		waitUntilGardenerAPIServerReady = g.Add(flow.Task{
			Name:         "Waiting until Gardener API server rolled out",
			Fn:           c.gardenerAPIServer.Wait,
			Dependencies: flow.NewTaskIDs(deployGardenerAPIServer),
		})
		deployGardenerAdmissionController = g.Add(flow.Task{
			Name:         "Deploying Gardener Admission Controller",
			Fn:           component.OpWait(c.gardenerAdmissionController).Deploy,
			Dependencies: flow.NewTaskIDs(waitUntilGardenerAPIServerReady),
		})
		deployGardenerControllerManager = g.Add(flow.Task{
			Name:         "Deploying Gardener Controller Manager",
			Fn:           component.OpWait(c.gardenerControllerManager).Deploy,
			Dependencies: flow.NewTaskIDs(waitUntilGardenerAPIServerReady),
		})
		deployGardenerScheduler = g.Add(flow.Task{
			Name:         "Deploying Gardener Scheduler",
			Fn:           component.OpWait(c.gardenerScheduler).Deploy,
			Dependencies: flow.NewTaskIDs(waitUntilGardenerAPIServerReady),
		})
		_ = g.Add(flow.Task{
			Name: "Deploying Gardener Discovery Server",
			Fn: func(ctx context.Context) error {
				if garden.Spec.VirtualCluster.Gardener.DiscoveryServer == nil {
					return component.OpDestroyAndWait(c.gardenerDiscoveryServer).Destroy(ctx)
				}
				return component.OpWait(c.gardenerDiscoveryServer).Deploy(ctx)
			},
			Dependencies: flow.NewTaskIDs(waitUntilGardenerAPIServerReady),
		})

		_ = g.Add(flow.Task{
			Name:         "Deploying virtual system resources",
			Fn:           c.virtualSystem.Deploy,
			Dependencies: flow.NewTaskIDs(deployVirtualGardenGardenerResourceManager),
		})
		deployVirtualGardenGardenerAccess = g.Add(flow.Task{
			Name:         "Deploying resources for gardener-operator access to virtual garden",
			Fn:           component.OpWait(c.virtualGardenGardenerAccess).Deploy,
			Dependencies: flow.NewTaskIDs(waitUntilKubeAPIServerIsReady),
		})
		renewVirtualClusterAccess = g.Add(flow.Task{
			Name: "Renewing virtual garden access secrets after creation of new ServiceAccount signing key",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				// TODO(timuthy): Drop renewing secrets with class `shoot` when the TokenRequestor controller is disabled in GRM, after release v1.162
				if err := tokenrequest.RenewAccessSecrets(ctx, r.RuntimeClientSet.Client(),
					client.InNamespace(r.GardenNamespace),
					client.MatchingLabels{resourcesv1alpha1.ResourceManagerClass: resourcesv1alpha1.ResourceManagerClassShoot},
				); err != nil {
					return err
				}
				return tokenrequest.RenewAccessSecrets(ctx, r.RuntimeClientSet.Client(),
					client.MatchingLabels{resourcesv1alpha1.ResourceManagerClass: resourcesv1alpha1.ResourceManagerClassGarden},
				)
			}).RetryUntilTimeout(defaultInterval, defaultTimeout),
			SkipIf:       helper.GetServiceAccountKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(deployKubeControllerManager, deployVirtualGardenGardenerAccess, deployGardenerAPIServer, deployGardenerAdmissionController, deployGardenerControllerManager, deployGardenerScheduler),
		})
		initializeVirtualClusterClient = g.Add(flow.Task{
			Name: "Initializing connection to virtual garden cluster",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				virtualClusterClientSet, err = r.GardenClientMap.GetClient(ctx, keys.ForGarden(garden))
				if err != nil {
					return err
				}
				virtualClusterClient = virtualClusterClientSet.Client()
				return nil
			}).RetryUntilTimeout(time.Second, defaultTimeout),
			Dependencies: flow.NewTaskIDs(deployKubeAPIServerService, deployVirtualGardenGardenerAccess, renewVirtualClusterAccess),
		})
		_ = g.Add(flow.Task{
			Name: "Deploy gardener-info ConfigMap",
			Fn: func(ctx context.Context) error {
				return reconcileGardenerInfoConfigMap(ctx, log, virtualClusterClient, secretsManager, workloadIdentityTokenIssuerURL(garden))
			},
			Dependencies: flow.NewTaskIDs(waitUntilGardenerAPIServerReady, initializeVirtualClusterClient),
		})
		deployExtensionResources = g.Add(flow.Task{
			Name:         "Deploying extension resources",
			Fn:           flow.Parallel(c.extensions.DeployAfterKubeAPIServer, c.extensions.DeployAfterWorker).RetryUntilTimeout(defaultInterval, defaultTimeout),
			Dependencies: flow.NewTaskIDs(initializeVirtualClusterClient),
		})
		_ = g.Add(flow.Task{
			Name:         "Waiting until extension resources are ready",
			Fn:           flow.Parallel(c.extensions.WaitAfterKubeAPIServer, c.extensions.WaitAfterWorker),
			Dependencies: flow.NewTaskIDs(deployExtensionResources),
		})
		deleteStaleExtensionResources = g.Add(flow.Task{
			Name:         "Deleting stale extension resources",
			Fn:           flow.TaskFn(c.extensions.DeleteStaleResources).RetryUntilTimeout(defaultInterval, defaultTimeout),
			Dependencies: flow.NewTaskIDs(initializeVirtualClusterClient),
		})
		_ = g.Add(flow.Task{
			Name:         "Waiting until stale extension resources are deleted",
			Fn:           c.extensions.WaitCleanupStaleResources,
			Dependencies: flow.NewTaskIDs(deleteStaleExtensionResources),
		})
		_ = g.Add(flow.Task{
			Name: "Reconciling Gardener Dashboard",
			Fn: func(ctx context.Context) error {
				return r.deployGardenerDashboard(ctx, c.gardenerDashboard, garden, secretsManager, virtualClusterClient)
			},
			Dependencies: flow.NewTaskIDs(waitUntilGardenerAPIServerReady, initializeVirtualClusterClient),
		})
		_ = g.Add(flow.Task{
			Name:         "Reconciling Gardener Dashboard web terminal controller manager",
			Fn:           c.terminalControllerManager.Deploy,
			Dependencies: flow.NewTaskIDs(waitUntilGardenerAPIServerReady),
		})

		generateAndReplicateGlobalObservabilityIngressPassword = g.Add(flow.Task{
			Name: "Generating and replicating global observability ingress password",
			Fn: func(ctx context.Context) error {
				secret, err := r.generateGlobalObservabilityIngressPassword(ctx, secretsManager)
				if err != nil {
					return fmt.Errorf("failed to generate global observability ingress secret: %w", err)
				}

				// accept missing and empty last-rotation-initiation-time label values for human-generated or
				// brand new generated secrets, but fail for any other content that cannot be parsed as an integer.
				if lastRotationInitiationTime := secret.Labels[secretsmanager.LabelKeyLastRotationInitiationTime]; lastRotationInitiationTime != "" {
					globalObservabilitySecretLastRotationInitiationTimestamp, err = strconv.ParseInt(lastRotationInitiationTime, 10, 64)
					if err != nil {
						return fmt.Errorf("error parsing last rotation initiation time of global observability secret in namespace %q: %w", r.GardenNamespace, err)
					}
				}

				_, err = gardenerutils.ReplicateGlobalMonitoringSecret(ctx, virtualClusterClient, secret, r.GardenNamespace, func(name string) string {
					return strings.TrimPrefix(name, "global-")
				})
				if err != nil {
					return fmt.Errorf("failed to replicate global observability ingress secret to virtual garden cluster: %w", err)
				}

				return nil
			},
			Dependencies: flow.NewTaskIDs(initializeVirtualClusterClient),
		})

		// Renew seed secrets tasks must run sequentially. They all use "gardener.cloud/operation" annotation of the seeds and there can be only one annotation at the same time.

		// Functions that check if credentials rotations have completed are relatively fast as they just
		// read all seeds with single call and check if an annotation with specific value is not present.
		// However, the time needed for the annotation to be removed may vary and it depends on how fast
		// gardenlets will succeed to execute the requested operation.
		// Therefore the 30s timeout is not sufficient in some cases and longer timeout is needed.
		renewGardenAccessSecretsInAllSeeds = g.Add(flow.Task{
			Name: "Annotate Seed resources to trigger renewal of their garden access secrets",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.RenewGardenSecretsInAllSeeds(ctx, log.WithValues(secretsTypeKey, secretsTypeGardenAccess), virtualClusterClient, v1beta1constants.SeedOperationRenewGardenAccessSecrets)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetServiceAccountKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(initializeVirtualClusterClient),
		})
		checkIfGardenAccessSecretsRenewalCompletedInAllSeeds = g.Add(flow.Task{
			Name: "Check if all seeds finished the renewal of their garden access secrets",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.CheckIfGardenSecretsRenewalCompletedInAllSeeds(ctx, virtualClusterClient, v1beta1constants.SeedOperationRenewGardenAccessSecrets, secretsTypeGardenAccess)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetServiceAccountKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(renewGardenAccessSecretsInAllSeeds),
		})
		renewGardenAccessSecretsInAllSelfHostedShoots = g.Add(flow.Task{
			Name: "Annotate self-hosted Shoot resources to trigger renewal of their garden access secrets",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.RenewGardenSecretsInAllSelfHostedShoots(ctx, log.WithValues(secretsTypeKey, secretsTypeGardenAccess), virtualClusterClient, v1beta1constants.SeedOperationRenewGardenAccessSecrets)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetServiceAccountKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(initializeVirtualClusterClient),
		})
		checkIfGardenAccessSecretsRenewalCompletedInAllSelfHostedShoots = g.Add(flow.Task{
			Name: "Check if all self-hosted shoots finished the renewal of their garden access secrets",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.CheckIfGardenSecretsRenewalCompletedInAllSelfHostedShoots(ctx, virtualClusterClient, v1beta1constants.SeedOperationRenewGardenAccessSecrets, secretsTypeGardenAccess)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetServiceAccountKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(renewGardenAccessSecretsInAllSelfHostedShoots),
		})
		renewWorkloadIdentityTokensInAllSeeds = g.Add(flow.Task{
			Name: "Annotate Seed resources to trigger renewal of workload identity tokens",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.RenewGardenSecretsInAllSeeds(ctx, log.WithValues(secretsTypeKey, secretsTypeWorkloadIdentity), virtualClusterClient, v1beta1constants.SeedOperationRenewWorkloadIdentityTokens)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetWorkloadIdentityKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(initializeVirtualClusterClient, waitUntilGardenerAPIServerReady, checkIfGardenAccessSecretsRenewalCompletedInAllSeeds, checkIfGardenAccessSecretsRenewalCompletedInAllSelfHostedShoots),
		})
		checkIfWorkloadIdentityTokensRenewalCompletedInAllSeeds = g.Add(flow.Task{
			Name: "Check if all seeds finished the renewal of their workload identity tokens",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.CheckIfGardenSecretsRenewalCompletedInAllSeeds(ctx, virtualClusterClient, v1beta1constants.SeedOperationRenewWorkloadIdentityTokens, secretsTypeWorkloadIdentity)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetWorkloadIdentityKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(renewWorkloadIdentityTokensInAllSeeds),
		})
		renewWorkloadIdentityTokensInAllSelfHostedShoots = g.Add(flow.Task{
			Name: "Annotate self-hosted Shoot resources to trigger renewal of workload identity tokens",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.RenewGardenSecretsInAllSelfHostedShoots(ctx, log.WithValues(secretsTypeKey, secretsTypeWorkloadIdentity), virtualClusterClient, v1beta1constants.SeedOperationRenewWorkloadIdentityTokens)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetWorkloadIdentityKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(initializeVirtualClusterClient, waitUntilGardenerAPIServerReady, checkIfGardenAccessSecretsRenewalCompletedInAllSelfHostedShoots),
		})
		checkIfWorkloadIdentityTokensRenewalCompletedInAllSelfHostedShoots = g.Add(flow.Task{
			Name: "Check if all self-hosted shoots finished the renewal of their workload identity tokens",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.CheckIfGardenSecretsRenewalCompletedInAllSelfHostedShoots(ctx, virtualClusterClient, v1beta1constants.SeedOperationRenewWorkloadIdentityTokens, secretsTypeWorkloadIdentity)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetWorkloadIdentityKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(renewWorkloadIdentityTokensInAllSelfHostedShoots),
		})
		renewKubeconfigsOfSeedGardenlets = g.Add(flow.Task{
			Name: "Annotate Seed resources to trigger renewal of their gardenlet kubeconfig",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.RenewGardenSecretsInAllSeeds(ctx, log.WithValues(secretsTypeKey, secretsTypeGardenletKubeconfig), virtualClusterClient, v1beta1constants.GardenerOperationRenewKubeconfig)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetCARotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(checkIfWorkloadIdentityTokensRenewalCompletedInAllSeeds, checkIfWorkloadIdentityTokensRenewalCompletedInAllSelfHostedShoots),
		})
		checkIfSeedGardenletKubeconfigRenewalsCompleted = g.Add(flow.Task{
			Name: "Check if all seed gardenlets finished the renewal of their kubeconfig",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.CheckIfGardenSecretsRenewalCompletedInAllSeeds(ctx, virtualClusterClient, v1beta1constants.GardenerOperationRenewKubeconfig, secretsTypeGardenletKubeconfig)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetCARotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(renewKubeconfigsOfSeedGardenlets),
		})
		renewKubeconfigsOfShootGardenlets = g.Add(flow.Task{
			Name: "Annotate Gardenlet resources of self-hosted shoots to trigger renewal of their kubeconfig",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.RenewKubeconfigInAllShootGardenlets(ctx, log.WithValues(secretsTypeKey, secretsTypeGardenletKubeconfig), virtualClusterClient)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetCARotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(initializeVirtualClusterClient),
		})
		waitUntilGlobalObservabilitySecretPropagatedToAllSeeds = g.Add(flow.Task{
			Name: "Wait until global observability secret is propagated to all seed namespaces",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.CheckIfGlobalObservabilitySecretPropagatedToAllSeeds(ctx, virtualClusterClient, globalObservabilitySecretLastRotationInitiationTimestamp)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       !helper.IsObservabilityRotationInitiationTimeAfterLastCompletionTime(garden.Status.Credentials),
			Dependencies: flow.NewTaskIDs(generateAndReplicateGlobalObservabilityIngressPassword),
		})
		_ = g.Add(flow.Task{
			Name: "Check if all shoot gardenlets finished the renewal of their kubeconfig",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.CheckIfKubeconfigRenewalCompletedInAllShootGardenlets(ctx, virtualClusterClient)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       helper.GetCARotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing,
			Dependencies: flow.NewTaskIDs(renewKubeconfigsOfShootGardenlets),
		})
		_ = g.Add(flow.Task{
			Name: "Annotate Seed resources to trigger reconciliation after observability credentials rotation",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.RenewGardenSecretsInAllSeeds(ctx, log, virtualClusterClient, v1beta1constants.GardenerOperationReconcile)
			}).RetryUntilTimeout(defaultInterval, 10*time.Minute),
			SkipIf:       !helper.IsObservabilityRotationInitiationTimeAfterLastCompletionTime(garden.Status.Credentials),
			Dependencies: flow.NewTaskIDs(waitUntilGlobalObservabilitySecretPropagatedToAllSeeds, checkIfSeedGardenletKubeconfigRenewalsCompleted),
		})

		rewriteResourcesAddLabel = g.Add(flow.Task{
			Name: "Rewriting encrypted resources after modification of encryption config or to re-encrypt them with new ETCD encryption key",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				return secretsrotation.RewriteEncryptedData(ctx, log, r.RuntimeClientSet.APIReader(), r.RuntimeClientSet.Client(), virtualClusterClientSet, secretsManager, r.GardenNamespace, operatorv1alpha1.DeploymentNameVirtualGardenKubeAPIServer, resourcesToEncrypt, encryptedResources, defaultEncryptedGVKs, defaultEncryptedGRs, storageVersionMigratorEnabled)
			}).RetryUntilTimeout(30*time.Second, 10*time.Minute),
			SkipIf: helper.GetETCDEncryptionKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing &&
				sets.New(resourcesToEncrypt...).Equal(sets.New(encryptedResources...)) && (encryptionProviderToUse == encryptionProvider ||
				helper.GetETCDEncryptionKeyRotationPhase(garden.Status.Credentials) == gardencorev1beta1.RotationCompleting),
			Dependencies: flow.NewTaskIDs(initializeVirtualClusterClient, waitUntilGardenerAPIServerReady),
		})
		snapshotETCD = g.Add(flow.Task{
			Name: "Snapshotting ETCD after modification of encryption config or resources are re-encrypted with new ETCD encryption key",
			Fn: func(ctx context.Context) error {
				return secretsrotation.SnapshotETCDAfterRewritingEncryptedData(ctx, r.RuntimeClientSet.APIReader(), r.RuntimeClientSet.Client(), r.snapshotETCDFunc(secretsManager, c.etcdMain), r.GardenNamespace, operatorv1alpha1.DeploymentNameVirtualGardenKubeAPIServer)
			},
			SkipIf: !backupConfigured ||
				(helper.GetETCDEncryptionKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationPreparing &&
					sets.New(resourcesToEncrypt...).Equal(sets.New(encryptedResources...)) && (encryptionProviderToUse == encryptionProvider ||
					helper.GetETCDEncryptionKeyRotationPhase(garden.Status.Credentials) == gardencorev1beta1.RotationCompleting)),
			Dependencies: flow.NewTaskIDs(rewriteResourcesAddLabel),
		})
		_ = g.Add(flow.Task{
			Name: "Finalizing encrypted data rewrite after modification of encryption config or rotation of ETCD encryption key",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				if err := secretsrotation.CompleteEncryptedDataRewrite(ctx, log, r.RuntimeClientSet.Client(), virtualClusterClientSet, r.GardenNamespace, operatorv1alpha1.DeploymentNameVirtualGardenKubeAPIServer, resourcesToEncrypt, encryptedResources, defaultEncryptedGVKs, storageVersionMigratorEnabled); err != nil {
					return err
				}

				if !sets.New(resourcesToEncrypt...).Equal(sets.New(encryptedResources...)) ||
					encryptionProviderToUse != encryptionProvider {
					encryptedResources := append(getKubernetesResourcesForEncryption(garden), getGardenerResourcesForEncryption(garden)...)

					patch := client.MergeFrom(garden.DeepCopy())

					if garden.Status.Credentials == nil {
						garden.Status.Credentials = &operatorv1alpha1.Credentials{}
					}
					if garden.Status.Credentials.EncryptionAtRest == nil {
						garden.Status.Credentials.EncryptionAtRest = &operatorv1alpha1.EncryptionAtRest{}
					}

					garden.Status.Credentials.EncryptionAtRest.Provider.Type = encryptionProviderToUse

					if len(encryptedResources) > 0 {
						garden.Status.Credentials.EncryptionAtRest.Resources = shared.StringifyGroupResources(encryptedResources)
					} else {
						garden.Status.Credentials.EncryptionAtRest.Resources = nil
					}

					if err := r.RuntimeClientSet.Client().Status().Patch(ctx, garden, patch); err != nil {
						return fmt.Errorf("error patching Garden status after snapshotting ETCD: %w", err)
					}
				}

				return nil
			}).RetryUntilTimeout(30*time.Second, 10*time.Minute),
			SkipIf: helper.GetETCDEncryptionKeyRotationPhase(garden.Status.Credentials) != gardencorev1beta1.RotationCompleting &&
				sets.New(resourcesToEncrypt...).Equal(sets.New(encryptedResources...)) && (encryptionProviderToUse == encryptionProvider ||
				helper.GetETCDEncryptionKeyRotationPhase(garden.Status.Credentials) == gardencorev1beta1.RotationPreparing ||
				helper.GetETCDEncryptionKeyRotationPhase(garden.Status.Credentials) == gardencorev1beta1.RotationPrepared),
			Dependencies: flow.NewTaskIDs(initializeVirtualClusterClient, waitUntilGardenerAPIServerReady, snapshotETCD),
		})

		_ = g.AddGroup(reconcileFluentTaskGroup(c, isLoggingEnabled(r.Config.Logging)))
		_ = g.Add(flow.Task{
			Name: "Deploying VictoriaLogs",
			Fn:   c.victoriaLogs.Deploy,
			// TODO(rrhubenov): the `enableVali` flag is false only if the runtime cluster is running in an IPv6 environment.
			// When we completely remove `Vali`, this needs to be reviewed and VictoriaLogs introduced to IPv6 environments as well.
			// For now, IPv6 clusters remain without a logging backend.
			SkipIf: !enableVali,
		})
		_ = g.Add(flow.Task{
			Name: "Deploying Vali",
			Fn:   c.vali.Deploy,
			// TODO(rrhubenov): the `enableVali` flag is false only if the runtime cluster is running in an IPv6 environment.
			// When we completely remove `Vali`, this needs to be reviewed and VictoriaLogs introduced to IPv6 environments as well.
			// For now, IPv6 clusters remain without a logging backend.
			SkipIf: !enableVali,
		})
		_ = g.Add(flow.Task{
			Name: "Deploying prometheus-operator",
			Fn:   c.prometheusOperator.Deploy,
		})
		deployOpenTelemetryOperator = g.Add(flow.Task{
			Name: "Deploying OpenTelemetry Operator",
			Fn:   c.openTelemetryOperator.Deploy,
		})
		deployAlertmanager = g.Add(flow.Task{
			Name: "Deploying Alertmanager",
			Fn: func(ctx context.Context) error {
				c.alertManager.SetIngressAuthSecret(v1beta1constants.SecretNameObservabilityIngress, true)
				return c.alertManager.Deploy(ctx)
			},
			Dependencies: flow.NewTaskIDs(generateObservabilityIngressPassword),
		})
		waitUntilAlertmanagerReady = g.Add(flow.Task{
			Name:         "Waiting until Alertmanager is ready",
			Fn:           c.alertManager.Wait,
			Dependencies: flow.NewTaskIDs(deployAlertmanager),
		})
		deployPrometheusGarden = g.Add(flow.Task{
			Name: "Deploying Garden Prometheus",
			Fn: func(ctx context.Context) error {
				aggregatePrometheusHost, err := r.getAggregatePrometheusHost(ctx)
				if err != nil {
					return err
				}
				discoveryServerEnabled := garden.Spec.VirtualCluster.Gardener.DiscoveryServer != nil
				dashboardDomain := helper.PrimaryDashboardDomain(garden)
				return r.deployGardenPrometheus(ctx, c.prometheusGarden, virtualClusterClient, aggregatePrometheusHost, dashboardDomain, discoveryServerEnabled)
			},
			Dependencies: flow.NewTaskIDs(waitUntilGardenerAPIServerReady, initializeVirtualClusterClient, generateAndReplicateGlobalObservabilityIngressPassword),
		})
		waitUntilPrometheusGardenReady = g.Add(flow.Task{
			Name:         "Waiting until Garden Prometheus is ready",
			Fn:           c.prometheusGarden.Wait,
			Dependencies: flow.NewTaskIDs(deployPrometheusGarden),
		})
		deployPrometheusLongTerm = g.Add(flow.Task{
			Name: "Deploying long-term Prometheus",
			Fn: func(ctx context.Context) error {
				return r.deployLongTermPrometheus(ctx, c.prometheusLongTerm)
			},
			Dependencies: flow.NewTaskIDs(deployPrometheusGarden),
		})
		waitUntilPrometheusLongTermReady = g.Add(flow.Task{
			Name:         "Waiting until long-term Prometheus is ready",
			Fn:           c.prometheusLongTerm.Wait,
			Dependencies: flow.NewTaskIDs(deployPrometheusLongTerm),
		})
		_ = g.Add(flow.Task{
			Name:         "Deploying OpenTelemetry Collector",
			Fn:           c.openTelemetryCollector.Deploy,
			Dependencies: flow.NewTaskIDs(deployOpenTelemetryOperator),
		})
		_ = g.Add(flow.Task{
			Name:         "Deploying blackbox-exporter",
			Fn:           c.blackboxExporter.Deploy,
			Dependencies: flow.NewTaskIDs(waitUntilKubeAPIServerIsReady, deployPrometheusGarden),
		})

		_ = g.Add(flow.Task{
			Name:         "Deploying Kube State Metrics",
			Fn:           c.kubeStateMetrics.Deploy,
			Dependencies: flow.NewTaskIDs(syncPointSystemComponents),
		})
		_ = g.Add(flow.Task{
			Name:         "Deploying Gardener Metrics Exporter",
			Fn:           c.gardenerMetricsExporter.Deploy,
			Dependencies: flow.NewTaskIDs(waitUntilKubeAPIServerIsReady, waitUntilGardenerAPIServerReady),
		})
		deployPlutono = g.Add(flow.Task{
			Name:         "Deploying Plutono",
			Fn:           c.plutono.Deploy,
			Dependencies: flow.NewTaskIDs(generateObservabilityIngressPassword),
		})
		waitUntilPlutonoReady = g.Add(flow.Task{
			Name:         "Waiting until Plutono is ready",
			Fn:           c.plutono.Wait,
			Dependencies: flow.NewTaskIDs(deployPlutono),
		})
		deployPerses = g.Add(flow.Task{
			Name:         "Deploying Perses",
			Fn:           c.perses.Deploy,
			Dependencies: flow.NewTaskIDs(generateObservabilityIngressPassword),
		})
		waitUntilPersesReady = g.Add(flow.Task{
			Name:         "Waiting until Perses is ready",
			Fn:           c.perses.Wait,
			Dependencies: flow.NewTaskIDs(deployPerses),
		})
		_ = g.Add(flow.Task{
			Name:         "Deploying istio-basic-auth-server",
			Fn:           c.istioBasicAuthServer.Deploy,
			Dependencies: flow.NewTaskIDs(waitUntilAlertmanagerReady, waitUntilPrometheusGardenReady, waitUntilPrometheusLongTermReady, waitUntilPlutonoReady, waitUntilPersesReady),
		})
		_ = g.Add(flow.Task{
			Name: "Deploying perses-operator",
			Fn:   c.persesOperator.Deploy,
		})
		_ = g.Add(flow.Task{
			Name: "Deploying victoria-operator",
			Fn:   c.victoriaOperator.Deploy,
		})
		_ = g.Add(flow.Task{
			Name:         "Deploying pvc-autoscaler",
			Fn:           c.pvcAutoscaler.Deploy,
			Dependencies: flow.NewTaskIDs(waitUntilPrometheusGardenReady),
		})
	)

	gardenCopy := garden.DeepCopy()
	if err := g.Compile().Run(ctx, flow.Opts{
		Log:              log,
		ProgressReporter: r.reportProgress(log, gardenCopy, true),
	}); err != nil {
		return flow.Errors(err)
	}
	*garden = *gardenCopy

	if err := r.updateHelmChartRefForGardenlets(ctx, log, virtualClusterClient); err != nil {
		return fmt.Errorf("failed updating the Helm chart references in Gardenlet resources: %w", err)
	}

	return secretsManager.Cleanup(ctx)
}

// runRuntimeSetupFlow deploys the most basic components and resources in the garden runtime cluster, which are later required by the reconciliation flow.
func (r *Reconciler) runRuntimeSetupFlow(ctx context.Context, log logr.Logger, garden *operatorv1alpha1.Garden, c components, extensionList *operatorv1alpha1.ExtensionList) error {
	var (
		g = flow.NewGraph("Garden runtime setup")

		deployFluentCRDs = g.Add(flow.Task{
			Name: "Deploying custom resource definitions for fluent-operator",
			Fn:   c.fluentCRD.Deploy,
		})
		deployPrometheusCRDs = g.Add(flow.Task{
			Name: "Deploying custom resource definitions for prometheus-operator",
			Fn:   c.prometheusCRD.Deploy,
		})
		deployPersesCRDs = g.Add(flow.Task{
			Name: "Deploying custom resource definitions for perses-operator",
			Fn:   c.persesCRD.Deploy,
		})
		deployVictoriaCRDs = g.Add(flow.Task{
			Name: "Deploying custom resource definitions for victoria-operator",
			Fn:   c.victoriaCRD.Deploy,
		})
		deployExtensionCRDs = g.Add(flow.Task{
			Name: "Deploying custom resource definitions for extensions",
			Fn:   c.extensionCRD.Deploy,
		})
		deployEtcdCRD = g.Add(flow.Task{
			Name: "Deploying ETCD-related custom resource definitions",
			Fn:   c.etcdCRD.Deploy,
		})
		deployVPACRD = g.Add(flow.Task{
			Name:   "Deploying custom resource definitions for VPA",
			Fn:     c.vpaCRD.Deploy,
			SkipIf: !vpaEnabled(garden.Spec.RuntimeCluster.Settings),
		})
		deployIstioCRD = g.Add(flow.Task{
			Name: "Deploying custom resource definitions for Istio",
			Fn:   c.istioCRD.Deploy,
		})
		deployOpenTelemetryCRD = g.Add(flow.Task{
			Name: "Deploying custom resource definitions for OpenTelemetry",
			Fn:   c.openTelemetryCRD.Deploy,
		})
		deployPVCAutoscalerCRD = g.Add(flow.Task{
			Name:   "Deploying custom resource definitions for pvc-autoscaler",
			Fn:     c.pvcAutoscalerCRD.Deploy,
			SkipIf: !pvcAutoscalerEnabled(garden.Spec.RuntimeCluster.Settings),
		})

		_ = g.Add(flow.Task{
			Name:         "Waiting for custom resource definitions for fluent-operator",
			Fn:           c.fluentCRD.Wait,
			Dependencies: flow.NewTaskIDs(deployFluentCRDs),
		})

		_ = g.Add(flow.Task{
			Name:         "Waiting for custom resource definitions for extensions",
			Fn:           c.extensionCRD.Wait,
			Dependencies: flow.NewTaskIDs(deployExtensionCRDs),
		})

		waitForEtcdCRD = g.Add(flow.Task{
			Name:         "Waiting for ETCD-related custom resource definitions",
			Fn:           c.etcdCRD.Wait,
			Dependencies: flow.NewTaskIDs(deployEtcdCRD),
		})

		waitForVPACRD = g.Add(flow.Task{
			Name:         "Waiting for custom resource definitions for VPA",
			Fn:           c.vpaCRD.Wait,
			Dependencies: flow.NewTaskIDs(deployVPACRD),
			SkipIf:       !vpaEnabled(garden.Spec.RuntimeCluster.Settings),
		})

		waitForIstioCRD = g.Add(flow.Task{
			Name:         "Waiting for custom resource definitions for Istio",
			Fn:           c.istioCRD.Wait,
			Dependencies: flow.NewTaskIDs(deployIstioCRD),
		})
		_ = g.Add(flow.Task{
			Name:         "Waiting for custom resource definitions for prometheus-operator",
			Fn:           c.prometheusCRD.Wait,
			Dependencies: flow.NewTaskIDs(deployPrometheusCRDs),
		})
		_ = g.Add(flow.Task{
			Name:         "Waiting for custom resource definitions for perses-operator",
			Fn:           c.persesCRD.Wait,
			Dependencies: flow.NewTaskIDs(deployPersesCRDs),
		})
		_ = g.Add(flow.Task{
			Name:         "Waiting for custom resource definitions for victoria-operator",
			Fn:           c.victoriaCRD.Wait,
			Dependencies: flow.NewTaskIDs(deployVictoriaCRDs),
		})
		waitForOpenTelemetryCRD = g.Add(flow.Task{
			Name:         "Waiting for custom resource definitions for OpenTelemetry",
			Fn:           c.openTelemetryCRD.Wait,
			Dependencies: flow.NewTaskIDs(deployOpenTelemetryCRD),
		})
		_ = g.Add(flow.Task{
			Name:         "Waiting for custom resource definitions for pvc-autoscaler",
			Fn:           c.pvcAutoscalerCRD.Wait,
			Dependencies: flow.NewTaskIDs(deployPVCAutoscalerCRD),
			SkipIf:       !pvcAutoscalerEnabled(garden.Spec.RuntimeCluster.Settings),
		})
		deployGardenerResourceManager = g.Add(flow.Task{
			Name:         "Deploying gardener-resource-manager",
			Fn:           c.gardenerResourceManager.Deploy,
			Dependencies: flow.NewTaskIDs(waitForEtcdCRD, waitForVPACRD, waitForIstioCRD, waitForOpenTelemetryCRD),
		})
		_ = g.Add(flow.Task{
			Name:         "Waiting for gardener-resource-manager to be healthy",
			Fn:           c.gardenerResourceManager.Wait,
			Dependencies: flow.NewTaskIDs(deployGardenerResourceManager),
		})
		deploySystemResources = g.Add(flow.Task{
			Name:         "Deploying runtime system resources",
			Fn:           c.runtimeSystem.Deploy,
			Dependencies: flow.NewTaskIDs(deployGardenerResourceManager),
		})
		_ = g.Add(flow.Task{
			Name: "Waiting for Extensions to get ready",
			Fn: func(ctx context.Context) error {
				return r.waitUntilRequiredExtensionsReady(ctx, log, garden, extensionList)
			},
			Dependencies: flow.NewTaskIDs(deployGardenerResourceManager, deploySystemResources),
		})
	)

	if err := g.Compile().Run(ctx, flow.Opts{
		Log:              log,
		ProgressReporter: r.reportProgress(log, garden.DeepCopy(), false),
	}); err != nil {
		return flow.Errors(err)
	}

	return nil
}

func resolveETCDMainBackupConfig(garden *operatorv1alpha1.Garden) (*operatorv1alpha1.Backup, string, error) {
	backup := helper.GetETCDMainBackup(garden)
	if backup == nil {
		return nil, "", errors.New("no ETCD main backup configuration found in Garden resource")
	}

	switch {
	case backup.Region != nil:
		return backup, *backup.Region, nil
	case garden.Spec.RuntimeCluster.Provider.Region != nil:
		return backup, *garden.Spec.RuntimeCluster.Provider.Region, nil
	default:
		return nil, "", errors.New("no region found in spec.virtualCluster.etcd.main.backup.region or spec.runtimeCluster.provider.region in Garden resource")
	}
}

func (r *Reconciler) deployEtcdMainBackupBucket(ctx context.Context, garden *operatorv1alpha1.Garden, backupBucket *extensionsv1alpha1.BackupBucket) error {
	backup, bucketRegion, err := resolveETCDMainBackupConfig(garden)
	if err != nil {
		return err
	}

	_, err = controllerutils.GetAndCreateOrMergePatch(ctx, r.RuntimeClientSet.Client(), backupBucket, func() error {
		metav1.SetMetaDataAnnotation(&backupBucket.ObjectMeta, v1beta1constants.GardenerOperation, v1beta1constants.GardenerOperationReconcile)
		metav1.SetMetaDataAnnotation(&backupBucket.ObjectMeta, v1beta1constants.GardenerTimestamp, time.Now().UTC().Format(time.RFC3339Nano))

		backupBucket.Spec = extensionsv1alpha1.BackupBucketSpec{
			DefaultSpec: extensionsv1alpha1.DefaultSpec{
				Type:           backup.Provider,
				ProviderConfig: backup.ProviderConfig,
				Class:          new(extensionsv1alpha1.ExtensionClassGarden),
			},
			Region: bucketRegion,
			SecretRef: corev1.SecretReference{
				Name:      backup.SecretRef.Name,
				Namespace: r.GardenNamespace,
			},
		}
		return nil
	})
	return err
}

func etcdMainBackupBucket(garden *operatorv1alpha1.Garden) *extensionsv1alpha1.BackupBucket {
	name, _ := helper.EtcdMainBackupBucketNameAndPrefix(garden)
	return &extensionsv1alpha1.BackupBucket{ObjectMeta: metav1.ObjectMeta{Name: name}}
}

func (r *Reconciler) deployEtcdsFunc(garden *operatorv1alpha1.Garden, etcdMain, etcdEvents etcd.Interface) func(context.Context) error {
	return func(ctx context.Context) error {
		if backup := helper.GetETCDMainBackup(garden); backup != nil {
			snapshotSchedule, err := timewindow.DetermineSchedule(
				"%d %d * * *",
				garden.Spec.VirtualCluster.Maintenance.TimeWindow.Begin,
				garden.Spec.VirtualCluster.Maintenance.TimeWindow.End,
				garden.UID,
				garden.CreationTimestamp,
				timewindow.RandomizeWithinFirstHourOfTimeWindow,
			)
			if err != nil {
				return err
			}

			var backupLeaderElection *gardenletconfigv1alpha1.ETCDBackupLeaderElection
			if r.Config.Controllers.Garden.ETCDConfig != nil {
				backupLeaderElection = r.Config.Controllers.Garden.ETCDConfig.BackupLeaderElection
			}

			container, prefix := helper.EtcdMainBackupBucketNameAndPrefix(garden)

			etcdMain.SetBackupConfig(&etcd.BackupConfig{
				Provider:             backup.Provider,
				SecretRefName:        v1beta1constants.BackupSecretName,
				Container:            container,
				Prefix:               prefix,
				FullSnapshotSchedule: snapshotSchedule,
				LeaderElection:       backupLeaderElection,
			})
		}

		// Roll out the new peer CA first so that every member in the cluster trusts the old and the new CA.
		// This is required because peer certificates which are used for client and server authentication at the same time,
		// are re-created with the new CA in the `Deploy` step.
		if helper.GetCARotationPhase(garden.Status.Credentials) == gardencorev1beta1.RotationPreparing {
			if err := flow.Parallel(
				etcdMain.RolloutPeerCA,
				etcdEvents.RolloutPeerCA,
			)(ctx); err != nil {
				return err
			}
		}

		return flow.Parallel(etcdMain.Deploy, etcdEvents.Deploy)(ctx)
	}
}

func (r *Reconciler) deployKubeAPIServerFunc(garden *operatorv1alpha1.Garden, kubeAPIServer kubeapiserver.Interface) flow.TaskFn {
	return func(ctx context.Context) error {
		var (
			serviceAccountConfig *gardencorev1beta1.ServiceAccountConfig
			sniConfig            = kubeapiserver.SNIConfig{Enabled: false}
			services             []net.IPNet
		)

		if apiServer := garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer; apiServer != nil {
			if apiServer.KubeAPIServerConfig != nil && apiServer.ServiceAccountConfig != nil {
				serviceAccountConfig = apiServer.ServiceAccountConfig
			}

			if apiServer.SNI != nil {
				tlsSecretName := apiServer.SNI.SecretName
				if tlsSecretName == nil {
					tlsSecret, err := gardenerutils.GetRequiredGardenWildcardCertificate(ctx, r.RuntimeClientSet.Client(), r.GardenNamespace)
					if err != nil {
						return fmt.Errorf("failed setting up SNI for API server: %w", err)
					}
					tlsSecretName = &tlsSecret.Name
				}

				sniConfig.TLS = append(sniConfig.TLS, kubeapiserver.TLSSNIConfig{
					SecretName:     tlsSecretName,
					DomainPatterns: apiServer.SNI.DomainPatterns,
				})
			}
		}

		for _, svc := range garden.Spec.VirtualCluster.Networking.Services {
			_, cidr, err := net.ParseCIDR(svc)
			if err != nil {
				return fmt.Errorf("failed to parse services CIDR '%s': %w", svc, err)
			}
			services = append(services, *cidr)
		}

		var (
			domains          = toDomainNames(getAPIServerDomains(garden.Spec.VirtualCluster.DNS.Domains))
			externalHostname = domains[0]
		)

		if serviceAccountConfig != nil && serviceAccountConfig.Issuer != nil {
			// If the hostname of the service account issuer matches a kube-apiserver domain
			// prefer that for external hostname instead of using the first kube-apiserver domain.
			// This allows operators to expose OpenID Discovery documents directly through the virtual kube-apiserver
			// by allowing certain paths to be accessed by uauthenticated users.
			issuerURL, err := url.Parse(*serviceAccountConfig.Issuer)
			if err != nil {
				return err
			}

			if slices.Contains(domains, issuerURL.Hostname()) {
				externalHostname = issuerURL.Host
			}
		}

		return shared.DeployKubeAPIServer(
			ctx,
			r.RuntimeClientSet.APIReader(),
			r.RuntimeClientSet.Client(),
			r.GardenNamespace,
			kubeAPIServer,
			kubeapiserver.ComputeKubeAPIServerServiceAccountConfig(
				serviceAccountConfig,
				externalHostname,
				helper.GetServiceAccountKeyRotationPhase(garden.Status.Credentials),
			),
			kubeapiserver.ServerCertificateConfig{
				ExtraDNSNames: domains,
			},
			sniConfig,
			externalHostname,
			nil,
			services,
			nil,
			nil,
			shared.StringifyGroupResources(getKubernetesResourcesForEncryption(garden)),
			utils.FilterEntriesByFilterFn(shared.NormalizeResources(helper.GetEncryptedResourcesInStatus(garden.Status)), operator.IsServedByKubeAPIServer),
			v1beta1helper.GetEncryptionProviderType(garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.KubeAPIServerConfig),
			helper.GetETCDEncryptionKeyRotationPhase(garden.Status.Credentials),
			false,
		)
	}
}

func (r *Reconciler) snapshotETCDFunc(secretsManager secretsmanager.Interface, etcdMain etcd.Interface) func(context.Context) error {
	return func(ctx context.Context) error {
		return shared.SnapshotEtcd(ctx, secretsManager, etcdMain)
	}
}

func (r *Reconciler) deployVirtualGardenGardenerResourceManager(secretsManager secretsmanager.Interface, resourceManager resourcemanager.Interface) flow.TaskFn {
	return func(ctx context.Context) error {
		return shared.DeployGardenerResourceManager(
			ctx,
			r.RuntimeClientSet.Client(),
			r.Clock,
			secretsManager,
			resourceManager,
			r.GardenNamespace,
			func(_ context.Context) (int32, error) {
				return 2, nil
			},
			func() string {
				return operatorv1alpha1.DeploymentNameVirtualGardenKubeAPIServer
			},
			false,
		)
	}
}

func (r *Reconciler) deployGardenerAPIServerFunc(garden *operatorv1alpha1.Garden, gardenerAPIServer gardenerapiserver.Interface) flow.TaskFn {
	return func(ctx context.Context) error {
		return shared.DeployGardenerAPIServer(
			ctx,
			r.RuntimeClientSet.Client(),
			r.RuntimeClientSet.APIReader(),
			r.GardenNamespace,
			gardenerAPIServer,
			shared.StringifyGroupResources(getGardenerResourcesForEncryption(garden)),
			utils.FilterEntriesByFilterFn(helper.GetEncryptedResourcesInStatus(garden.Status), operator.IsServedByGardenerAPIServer),
			helper.GetGardenAPIServerEncryptionProviderType(garden.Spec.VirtualCluster.Gardener.APIServer),
			helper.GetETCDEncryptionKeyRotationPhase(garden.Status.Credentials),
			helper.GetWorkloadIdentityKeyRotationPhase(garden.Status.Credentials),
		)
	}
}

func (r *Reconciler) deployGardenPrometheus(ctx context.Context, prometheus prometheus.Interface, virtualGardenClient client.Client, aggregatePrometheusHost string, dashboardDomain string, discoveryServerEnabled bool) error {
	if err := gardenerutils.NewGardenAccessSecret(gardenprometheus.AccessSecretName, r.GardenNamespace).Reconcile(ctx, r.RuntimeClientSet.Client()); err != nil {
		return fmt.Errorf("failed reconciling access secret for garden prometheus: %w", err)
	}

	prometheus.SetIngressAuthSecret(v1beta1constants.SecretNameObservabilityIngress, true)

	// fetch global monitoring secret for prometheus-aggregate scrape config
	globalMonitoringSecretRuntime, err := r.getGlobalObservabilitySecret(ctx)
	if err != nil {
		return err
	}
	if globalMonitoringSecretRuntime == nil {
		return fmt.Errorf("no global observability secret found in runtime cluster")
	}

	// fetch ingress urls of reachable seeds for prometheus-aggregate scrape config
	seedList := &gardencorev1beta1.SeedList{}
	if err := virtualGardenClient.List(ctx, seedList, client.MatchingLabelsSelector{Selector: labels.NewSelector().Add(utils.MustNewRequirement(v1beta1constants.LabelSeedNetwork, selection.NotEquals, v1beta1constants.LabelSeedNetworkPrivate))}); err != nil {
		return fmt.Errorf("failed listing secrets in virtual garden: %w", err)
	}

	var (
		prometheusAggregateTargets        []monitoringv1alpha1.Target
		prometheusAggregateIngressTargets []monitoringv1alpha1.Target
		prometheusAggregateTargetNames    []string
	)
	for _, seed := range seedList.Items {
		if seed.Spec.Ingress != nil {
			ingressHost := v1beta1constants.IngressDomainPrefixPrometheusAggregate + "." + seed.Spec.Ingress.Domain
			if ingressHost == aggregatePrometheusHost {
				prometheusAggregateTargets = append(prometheusAggregateTargets, monitoringv1alpha1.Target("prometheus-"+aggregateprometheus.Label))
			} else {
				prometheusAggregateIngressTargets = append(prometheusAggregateIngressTargets, monitoringv1alpha1.Target(ingressHost))
			}
			prometheusAggregateTargetNames = append(prometheusAggregateTargetNames, seed.Name)
		}
	}

	managedSeedList := &seedmanagementv1alpha1.ManagedSeedList{}
	if err := virtualGardenClient.List(ctx, managedSeedList); err != nil {
		return fmt.Errorf("failed listing managed seeds in virtual garden: %w", err)
	}

	var managedSeedNames []string
	for _, managedSeed := range managedSeedList.Items {
		managedSeedNames = append(managedSeedNames, managedSeed.Name)
	}

	additionalAlertRelabelConfigs := []monitoringv1.RelabelConfig{
		{
			SourceLabels: []monitoringv1.LabelName{"project", "name"},
			Regex:        "(.+);(.+)",
			Action:       "replace",
			Replacement:  new("https://" + dashboardDomain + "/namespace/garden-$1/shoots/$2"),
			TargetLabel:  "dashboard_url",
		},
		{
			SourceLabels: []monitoringv1.LabelName{"project", "name"},
			Regex:        "garden;(.+)",
			Action:       "replace",
			Replacement:  new("https://" + dashboardDomain + "/namespace/garden/shoots/$1"),
			TargetLabel:  "dashboard_url",
		},
		{
			SourceLabels: []monitoringv1.LabelName{"project", "name"},
			Regex:        ";(" + strings.Join(managedSeedNames, "|") + ")",
			Action:       "replace",
			Replacement:  new("https://" + dashboardDomain + "/namespace/garden/shoots/$1"),
			TargetLabel:  "dashboard_url",
		},
	}
	prometheus.SetAdditionalAlertRelabelConfigs(additionalAlertRelabelConfigs)

	prometheus.SetCentralScrapeConfigs(gardenprometheus.CentralScrapeConfigs(prometheusAggregateTargets, prometheusAggregateIngressTargets, globalMonitoringSecretRuntime))

	rules, err := gardenprometheus.CentralPrometheusRules(discoveryServerEnabled, prometheusAggregateTargetNames)
	if err != nil {
		return fmt.Errorf("failed creating central Prometheus rules: %w", err)
	}
	prometheus.SetCentralPrometheusRules(rules)

	return prometheus.Deploy(ctx)
}

func (r *Reconciler) deployOperatorServiceMonitor(ctx context.Context) error {
	sm := &monitoringv1.ServiceMonitor{ObjectMeta: metav1.ObjectMeta{
		Name:      gardenprometheus.Label + "-" + v1beta1constants.DeploymentNameGardenerOperator,
		Namespace: r.GardenNamespace,
	}}

	_, err := controllerutils.CreateOrGetAndMergePatch(ctx, r.RuntimeClientSet.Client(), sm, func() error {
		sm.Labels = utils.MergeStringMaps(sm.Labels, monitoringutils.Labels(gardenprometheus.Label))

		sm.Spec.Endpoints = []monitoringv1.Endpoint{{
			Port: "metrics",
			MetricRelabelConfigs: monitoringutils.StandardMetricRelabelConfig(
				"rest_client_.+",
				"controller_runtime_.+",
				"workqueue_.+",
				"go_.+",
			)},
		}
		sm.Spec.Selector = metav1.LabelSelector{MatchLabels: map[string]string{
			v1beta1constants.LabelApp:  v1beta1constants.LabelGardener,
			v1beta1constants.LabelRole: "operator",
		}}
		return nil
	})
	return err
}

func (r *Reconciler) deployGardenerDashboard(ctx context.Context, dashboard gardenerdashboard.Interface, garden *operatorv1alpha1.Garden, secretsManager secretsmanager.Interface, virtualGardenClient client.Client) error {
	if garden.Spec.VirtualCluster.Gardener.Dashboard == nil {
		return component.OpDestroyAndWait(dashboard).Destroy(ctx)
	}

	// fetch the first managed seed that is not labeled with seed.gardener.cloud/network=private
	// TODO(rfranzke): Remove this once https://github.com/gardener/dashboard/issues/1789 has been fixed.
	seedList := &gardencorev1beta1.SeedList{}
	if err := virtualGardenClient.List(ctx, seedList, client.MatchingLabelsSelector{Selector: labels.NewSelector().Add(utils.MustNewRequirement(v1beta1constants.LabelSeedNetwork, selection.NotEquals, v1beta1constants.LabelSeedNetworkPrivate))}); err != nil {
		return fmt.Errorf("failed listing secrets in virtual garden: %w", err)
	}

	for _, seed := range seedList.Items {
		// The dashboard can only handle managed seeds for terminals (otherwise, it has no chance to acquire a
		// kubeconfig) - for managed seeds, it can use the shoots/adminkubeconfig subresource. Hence, let's find the
		// first managed seed here.
		if err := virtualGardenClient.Get(ctx, client.ObjectKey{Namespace: v1beta1constants.GardenNamespace, Name: seed.Name}, &metav1.PartialObjectMetadata{TypeMeta: metav1.TypeMeta{APIVersion: seedmanagementv1alpha1.SchemeGroupVersion.String(), Kind: "ManagedSeed"}}); err != nil {
			if !apierrors.IsNotFound(err) {
				return fmt.Errorf("failed checking whether seed %s is a managed seed: %w", seed.Name, err)
			}
			continue
		}

		dashboard.SetGardenTerminalSeedHost(seed.Name)
		break
	}

	if garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer == nil || garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.SNI == nil {
		caSecret, found := secretsManager.Get(v1beta1constants.SecretNameCACluster)
		if !found {
			return fmt.Errorf("secret %q not found", v1beta1constants.SecretNameCACluster)
		}
		dashboard.SetAPIServerCABundle(new(utils.EncodeBase64(caSecret.Data[secretsutils.DataKeyCertificateBundle])))
	} else if ptr.Deref(garden.Spec.VirtualCluster.Gardener.Dashboard.PropagateCAFromSNI, false) {
		tlsSecretName := garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer.SNI.SecretName
		if tlsSecretName == nil {
			tlsSecret, err := gardenerutils.GetRequiredGardenWildcardCertificate(ctx, r.RuntimeClientSet.Client(), r.GardenNamespace)
			if err != nil {
				return fmt.Errorf("failed getting SNI TLS secret for dashboard API server CA bundle: %w", err)
			}
			tlsSecretName = &tlsSecret.Name
		}

		tlsSecret := &corev1.Secret{}
		if err := r.RuntimeClientSet.Client().Get(ctx, client.ObjectKey{Name: *tlsSecretName, Namespace: r.GardenNamespace}, tlsSecret); err != nil {
			return fmt.Errorf("failed getting SNI TLS secret %q for dashboard API server CA bundle: %w", *tlsSecretName, err)
		}

		if caData, ok := tlsSecret.Data[secretsutils.DataKeyCertificateCA]; ok {
			dashboard.SetAPIServerCABundle(new(utils.EncodeBase64(caData)))
		}
	}

	// The dashboard never creates the announcement ConfigMap itself and its content is managed by dashboard editors.
	// Hence, it is only created if it does not exist yet and deliberately not part of a ManagedResource, since
	// gardener-resource-manager would revert the changes made by the editors.
	announcementConfigMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      gardenerdashboard.AnnouncementConfigMapName,
			Namespace: v1beta1constants.GardenNamespace,
		},
	}
	if err := virtualGardenClient.Get(ctx, client.ObjectKeyFromObject(announcementConfigMap), announcementConfigMap); err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("failed checking whether dashboard announcement ConfigMap exists in virtual garden: %w", err)
		}

		announcementConfigMap.Data = map[string]string{
			"announcements": "- message: \"\"\n  type: \"\"\n  identifier: \"\"\n",
		}
		if err := virtualGardenClient.Create(ctx, announcementConfigMap); err != nil {
			return fmt.Errorf("failed creating dashboard announcement ConfigMap in virtual garden: %w", err)
		}
	}

	return component.OpWait(dashboard).Deploy(ctx)
}

func (r *Reconciler) deployLongTermPrometheus(ctx context.Context, prometheus prometheus.Interface) error {
	prometheus.SetIngressAuthSecret(v1beta1constants.SecretNameObservabilityIngress, true)
	return prometheus.Deploy(ctx)
}

func (r *Reconciler) updateHelmChartRefForGardenlets(ctx context.Context, log logr.Logger, virtualClusterClient client.Client) error {
	gardenletChartImage, err := imagevector.Charts().FindImage(imagevector.ChartImageNameGardenlet)
	if err != nil {
		return err
	}
	gardenletChartImage.WithOptionalTag(version.Get().GitVersion)

	gardenletList := &seedmanagementv1alpha1.GardenletList{}
	if err := virtualClusterClient.List(ctx, gardenletList, client.MatchingLabels{operatorv1alpha1.LabelKeyGardenletAutoUpdates: "true"}); err != nil {
		return fmt.Errorf("failed listing Gardenlets with label %s: %w", operatorv1alpha1.LabelKeyGardenletAutoUpdates, err)
	}

	for _, gardenlet := range gardenletList.Items {
		if ptr.Deref(gardenlet.Spec.Deployment.Helm.OCIRepository.Ref, "") == gardenletChartImage.String() {
			continue
		}

		log.Info("Updating Helm chart reference of Gardenlet resource", "gardenlet", client.ObjectKeyFromObject(&gardenlet), "ref", gardenletChartImage.String())

		patch := client.MergeFrom(gardenlet.DeepCopy())
		gardenlet.Spec.Deployment.Helm.OCIRepository = gardencorev1.OCIRepository{Ref: new(gardenletChartImage.String())}
		if err := virtualClusterClient.Patch(ctx, &gardenlet, patch); err != nil {
			return fmt.Errorf("failed updating Helm chart reference of Gardenlet resource: %w", err)
		}
	}

	return nil
}

func (r *Reconciler) reconcileDNSRecords(ctx context.Context, log logr.Logger, garden *operatorv1alpha1.Garden) error {
	dnsRecordList := &extensionsv1alpha1.DNSRecordList{}
	if err := r.listManagedDNSRecords(ctx, dnsRecordList); err != nil {
		return fmt.Errorf("failed listing DNS records: %w", err)
	}

	staleDNSRecordNames := sets.New[string]()
	for _, dnsRecord := range dnsRecordList.Items {
		staleDNSRecordNames.Insert(dnsRecord.Name)
	}

	istioIngressGatewayLoadBalancerAddress, err := kubernetesutils.WaitUntilLoadBalancerIsReady(ctx, log, r.RuntimeClientSet.Client(), operatorv1alpha1.VirtualGardenDefaultSNIIngressNamespace, v1beta1constants.DefaultSNIIngressServiceName, time.Minute)
	if err != nil {
		return fmt.Errorf("failed waiting until %s/%s is ready: %w", operatorv1alpha1.VirtualGardenNamePrefix+v1beta1constants.DefaultSNIIngressNamespace, v1beta1constants.DefaultSNIIngressServiceName, err)
	}

	var taskFns []flow.TaskFn

	apiDomains := getAPIServerDomains(garden.Spec.VirtualCluster.DNS.Domains)
	ingressDomains := helper.GetAllIngressDomains(garden)

	for _, domain := range append(apiDomains, ingressDomains...) {
		dnsName := domain.Name
		provider := getDNSProvider(*garden.Spec.DNS, domain.Provider)
		if provider == nil {
			return fmt.Errorf("provider %q not found in DNS providers", *domain.Provider)
		}

		recordName := strings.ReplaceAll(strings.ReplaceAll(dnsName, ".", "-"), "*", "wildcard") + "-" + provider.Type
		staleDNSRecordNames.Delete(recordName)

		taskFns = append(taskFns, func(ctx context.Context) error {
			return component.OpWait(dnsrecord.New(
				log,
				r.RuntimeClientSet.Client(),
				&dnsrecord.Values{
					Name:                         recordName,
					Namespace:                    r.GardenNamespace,
					Labels:                       map[string]string{labelKeyOrigin: labelValueOperator},
					DNSName:                      dnsName,
					Values:                       []string{istioIngressGatewayLoadBalancerAddress},
					RecordType:                   extensionsv1alpha1helper.GetDNSRecordType(istioIngressGatewayLoadBalancerAddress),
					Type:                         provider.Type,
					Class:                        new(extensionsv1alpha1.ExtensionClassGarden),
					SecretName:                   provider.SecretRef.Name,
					UseExistingSecret:            true,
					ReconcileOnlyOnChangeOrError: true,
				},
				dnsrecord.DefaultInterval,
				dnsrecord.DefaultSevereThreshold,
				dnsrecord.DefaultTimeout,
				nil, // with values.UseExistingSecret=true credentialsDeployer is not needed
			)).Deploy(ctx)
		})
	}

	// cleanup no longer needed DNS records
	for _, staleDNSRecordName := range staleDNSRecordNames.UnsortedList() {
		taskFns = append(taskFns, func(ctx context.Context) error {
			return component.OpDestroyAndWait(dnsrecord.New(
				log,
				r.RuntimeClientSet.Client(),
				&dnsrecord.Values{
					Name:      staleDNSRecordName,
					Namespace: r.GardenNamespace,
				},
				dnsrecord.DefaultInterval,
				dnsrecord.DefaultSevereThreshold,
				dnsrecord.DefaultTimeout,
				nil, // when values.SecretName is not set credentialsDeployer is not needed
			)).Destroy(ctx)
		})
	}

	return flow.Parallel(taskFns...)(ctx)
}

func (r *Reconciler) listManagedDNSRecords(ctx context.Context, dnsRecordList *extensionsv1alpha1.DNSRecordList) error {
	if err := r.RuntimeClientSet.Client().List(ctx, dnsRecordList, client.InNamespace(r.GardenNamespace), client.MatchingLabels{labelKeyOrigin: labelValueOperator}); err != nil {
		return fmt.Errorf("failed listing DNS records: %w", err)
	}
	return nil
}

func getKubernetesResourcesForEncryption(garden *operatorv1alpha1.Garden) []schema.GroupResource {
	var encryptionConfig *gardencorev1beta1.EncryptionConfig

	if apiServer := garden.Spec.VirtualCluster.Kubernetes.KubeAPIServer; apiServer != nil && apiServer.KubeAPIServerConfig != nil {
		encryptionConfig = apiServer.EncryptionConfig
	}

	return shared.GetResourcesForEncryptionFromConfig(encryptionConfig)
}

func getGardenerResourcesForEncryption(garden *operatorv1alpha1.Garden) []schema.GroupResource {
	var encryptionConfig *gardencorev1beta1.EncryptionConfig

	if garden.Spec.VirtualCluster.Gardener.APIServer != nil {
		encryptionConfig = garden.Spec.VirtualCluster.Gardener.APIServer.EncryptionConfig
	}

	return shared.GetResourcesForEncryptionFromConfig(encryptionConfig)
}

func getDNSProvider(dns operatorv1alpha1.DNSManagement, providerName *string) *operatorv1alpha1.DNSProvider {
	if len(dns.Providers) == 0 {
		return nil
	}
	if providerName == nil {
		return &dns.Providers[0]
	}

	for _, provider := range dns.Providers {
		if provider.Name == *providerName {
			return &provider
		}
	}
	return nil
}

func reconcileGardenerInfoConfigMap(ctx context.Context, log logr.Logger, virtualGardenClient client.Client, secretsManager secretsmanager.Interface, workloadIdentityIssuerURL string) error {
	var gardenerAPIServerVersion string
	if ver := getGardenerAPIServerVersion(log, secretsManager); ver != nil {
		gardenerAPIServerVersion = *ver
		log.Info("Successfully retrieved actual Gardener API Server version", "version", gardenerAPIServerVersion)
	} else {
		gardenerAPIServerVersion = version.Get().GitVersion
		log.Info("Failed to retrieve actual Gardener API Server version, will use the version of the Gardener Operator", "version", gardenerAPIServerVersion)
	}

	rawGardenerAPIServerInfo, err := yaml.Marshal(gardenerutils.APIServerInfo{
		Version:                   gardenerAPIServerVersion,
		WorkloadIdentityIssuerURL: workloadIdentityIssuerURL,
	})
	if err != nil {
		return err
	}

	configMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: gardencorev1beta1.GardenerSystemPublicNamespace, Name: v1beta1constants.ConfigMapNameGardenerInfo}}
	log.Info("Reconciling gardener-info ConfigMap", "configMap", configMap)
	_, err = controllerutils.CreateOrGetAndMergePatch(ctx, virtualGardenClient, configMap, func() error {
		if configMap.Data == nil {
			configMap.Data = make(map[string]string)
		}
		configMap.Data[v1beta1constants.GardenerInfoConfigMapDataKeyGardenerAPIServer] = string(rawGardenerAPIServerInfo)
		return nil
	})
	return err
}

func getGardenerAPIServerVersion(log logr.Logger, secretsManager secretsmanager.Interface) *string {
	caGardener, ok := secretsManager.Get(operatorv1alpha1.SecretNameCAGardener, secretsmanager.Bundle)
	if !ok {
		return nil
	}
	caBundle, ok := caGardener.Data[secretsutils.DataKeyCertificateBundle]
	if !ok {
		return nil
	}

	rawKubeconfig, err := runtime.Encode(clientcmdlatest.Codec, kubernetesutils.NewKubeconfig(gardenerapiserver.DeploymentName,
		clientcmdv1.Cluster{
			Server:                   gardenerapiserver.DeploymentName + "." + v1beta1constants.GardenNamespace + ".svc",
			CertificateAuthorityData: caBundle,
		},
		clientcmdv1.AuthInfo{},
	))
	if err != nil {
		log.Error(err, "Failed to encode kubeconfig")
		return nil
	}

	restConfig, err := clientcmd.RESTConfigFromKubeConfig(rawKubeconfig)
	if err != nil {
		log.Error(err, "Failed to create restConfig")
		return nil
	}

	c, err := kubernetesclientset.NewForConfig(restConfig)
	if err != nil {
		log.Error(err, "Failed to create client for gardener-apiserver service")
		return nil
	}

	v, err := c.Discovery().ServerVersion()
	if err != nil {
		log.Error(err, "Failed to get Gardener API Server version")
		return nil
	}
	return &v.GitVersion
}

// IntervalWaitUntilExtensionReady is the interval used to check if required extensions are ready. Exposed for testing.
var IntervalWaitUntilExtensionReady = 5 * time.Second

// waitUntilRequiredExtensionsReady waits until all the extensions required for a garden reconciliation are ready.
func (r *Reconciler) waitUntilRequiredExtensionsReady(ctx context.Context, log logr.Logger, garden *operatorv1alpha1.Garden, extensionList *operatorv1alpha1.ExtensionList) error {
	requiredExtensions := operator.ComputeRequiredExtensionsForGarden(garden, extensionList)

	return retry.UntilTimeout(ctx, IntervalWaitUntilExtensionReady, time.Minute, func(ctx context.Context) (done bool, err error) {
		extensionList := &operatorv1alpha1.ExtensionList{}
		if err := r.RuntimeClientSet.Client().List(ctx, extensionList); err != nil {
			return retry.SevereError(err)
		}

		if err := operator.RequiredGardenExtensionsReady(ctx, log, r.RuntimeClientSet.Client(), r.GardenNamespace, requiredExtensions); err != nil {
			log.Error(err, "Waiting until all the required extension controllers are ready")
			return retry.MinorError(err)
		}

		return retry.Ok()
	})
}

func (r *Reconciler) reconcileIstioInternalLoadbalancingConfigMap(ctx context.Context, garden *operatorv1alpha1.Garden, ingressGatewayValues []istio.IngressGatewayValues) error {
	if len(ingressGatewayValues) != 1 {
		return fmt.Errorf("exactly one Istio Ingress Gateway is required for the Istio internal load balancing config")
	}

	return kubeapiserverexposure.ReconcileIstioInternalLoadBalancingConfigMap(
		ctx,
		r.RuntimeClientSet.Client(),
		r.GardenNamespace,
		ingressGatewayValues[0].Namespace,
		[]string{
			v1beta1helper.GetAPIServerDomain(garden.Spec.VirtualCluster.DNS.Domains[0].Name),
		},
		features.DefaultFeatureGate.Enabled(features.IstioTLSTermination),
	)
}

// getAggregatePrometheusHost fetches the host of the prometheus-aggregate VirtualService, if it exists. Otherwise, it returns an empty string.
func (r *Reconciler) getAggregatePrometheusHost(ctx context.Context) (string, error) {
	vs := &istionetworkingv1beta1.VirtualService{}
	if err := r.RuntimeClientSet.Client().Get(ctx, client.ObjectKey{Namespace: v1beta1constants.GardenNamespace, Name: "prometheus-aggregate"}, vs); err != nil {
		if !apierrors.IsNotFound(err) {
			return "", fmt.Errorf("failed getting aggregate Prometheus virtual service: %w", err)
		}
		return "", nil
	}

	if len(vs.Spec.Hosts) == 0 {
		return "", nil
	}

	return vs.Spec.Hosts[0], nil
}

func (r *Reconciler) cleanupKubeAPIServerTLSServices(ctx context.Context, log logr.Logger, garden *operatorv1alpha1.Garden, ingressGatewayValues []istio.IngressGatewayValues) error {
	if len(ingressGatewayValues) != 1 {
		return fmt.Errorf("exactly one Istio Ingress Gateway is required for the SNI config")
	}

	mutualTLSService := r.newKubeAPIServerServiceWithSuffix(log, garden, ingressGatewayValues, kubeapiserverexposure.MutualTLSServiceNameSuffix)
	upgradeService := r.newKubeAPIServerServiceWithSuffix(log, garden, ingressGatewayValues, kubeapiserverexposure.ConnectionUpgradeServiceNameSuffix)

	return component.OpWait(
		component.OpDestroy(mutualTLSService),
		component.OpDestroy(upgradeService),
	).Deploy(ctx)
}

// reconcileFluentTaskGroup returns the flow.TaskGroup for reconciling fluent-operator, fluent-bit and the fluent-operator
// custom resources. They are deployed if the logging stack is enabled and destroyed otherwise.
func reconcileFluentTaskGroup(c components, loggingEnabled bool) flow.TaskGroup {
	group := flow.NewTaskGroup("TaskGroupReconcileFluent")

	if loggingEnabled {
		group.Add(flow.Task{
			Name: "Deploying fluent-operator",
			Fn:   c.fluentOperator.Deploy,
		})
		group.Add(flow.Task{
			Name: "Deploying fluent-operator CustomResources",
			Fn:   c.fluentOperatorCustomResources.Deploy,
		})
		group.Add(flow.Task{
			Name: "Deploying fluent-bit",
			Fn:   c.fluentBit.Deploy,
		})
		return group
	}

	destroyFluentOperatorCustomResources := group.Add(flow.Task{
		Name: "Destroying fluent-operator CustomResources",
		Fn:   component.OpDestroyAndWait(c.fluentOperatorCustomResources).Destroy,
	})
	destroyFluentBit := group.Add(flow.Task{
		Name: "Destroying fluent-bit",
		Fn:   component.OpDestroyAndWait(c.fluentBit).Destroy,
	})
	group.Add(flow.Task{
		Name: "Destroying fluent-operator",
		Fn:   component.OpDestroyAndWait(c.fluentOperator).Destroy,
		// The fluent-operator removes the finalizers from its custom resources, hence it must only be destroyed after they
		// are gone.
		Dependencies: flow.NewTaskIDs(destroyFluentOperatorCustomResources, destroyFluentBit),
	})
	return group
}
