// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package init

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	gardenadmbotanist "github.com/gardener/gardener/pkg/gardenadm/botanist"
	"github.com/gardener/gardener/pkg/gardenadm/cmd"
	"github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	"github.com/gardener/gardener/pkg/utils/flow"
	gardenletutils "github.com/gardener/gardener/pkg/utils/gardener/gardenlet"
)

// NewCommand creates a new cobra.Command.
func NewCommand(globalOpts *cmd.Options) *cobra.Command {
	opts := &Options{Options: globalOpts}

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Bootstrap the first control plane node",
		Long:  "Bootstrap the first control plane node",

		Example: `# Bootstrap the first control plane node
gardenadm init --config-dir /path/to/manifests

# Bootstrap the first control plane node in a specific zone (required when multiple zones are configured in the ` + "`Shoot`" + ` resource)
gardenadm init --config-dir /path/to/manifests --zone zone-a`,

		Args: cobra.NoArgs,

		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.ParseArgs(args); err != nil {
				return err
			}

			if err := opts.Validate(); err != nil {
				return err
			}

			if err := opts.Complete(); err != nil {
				return err
			}

			return run(cmd.Context(), opts)
		},
	}

	opts.addFlags(cmd.Flags())

	return cmd
}

// run bootstraps the control plane and then runs the main init flow that deploys the shoot components.
func run(ctx context.Context, opts *Options) error {
	b, err := BootstrapControlPlane(ctx, opts, "", "", false)
	if err != nil {
		return fmt.Errorf("failed bootstrapping control plane: %w", err)
	}

	return RunInitFlow(ctx, b, opts)
}

// RunInitFlow runs the main init flow that deploys the shoot components on an already-bootstrapped control plane.
// It is exported so that the `gardenadm restore` command can reuse the same graph.
func RunInitFlow(ctx context.Context, b *gardenadmbotanist.GardenadmBotanist, opts *Options) error {
	dir := filepath.Dir(cmd.ConfigDirLocation)
	if err := b.FS.MkdirAll(dir, os.ModeDir); err != nil {
		return fmt.Errorf("failed creating config directory location dir %s: %w", dir, err)
	}
	if err := b.FS.WriteFile(cmd.ConfigDirLocation, []byte(opts.ConfigDir), 0640); err != nil {
		return fmt.Errorf("failed writing config directory location file %s: %w", cmd.ConfigDirLocation, err)
	}

	podNetworkAvailable, err := b.IsPodNetworkAvailable(ctx)
	if err != nil {
		return fmt.Errorf("failed checking whether pod network is already available: %w", err)
	}

	// If the self-hosted shoot is also the garden runtime cluster, then gardener-operator is taking over
	// responsibility of some components (e.g., etcd-druid). Detect this by checking whether a Garden resource exists.
	shootIsGarden, err := gardenletutils.ClusterIsGarden(ctx, b.SeedClientSet.Client())
	if err != nil {
		return fmt.Errorf("failed checking whether shoot is garden: %w", err)
	}

	var (
		g                = flow.NewGraph("init")
		allowBackup      = v1beta1helper.GetBackupConfigForShoot(b.Shoot.GetInfo(), nil) != nil
		kubeProxyEnabled = v1beta1helper.KubeProxyEnabled(b.Shoot.GetInfo().Spec.Kubernetes.KubeProxy)

		_                           = g.AddGroup(b.DeployNamespacesTaskGroup())
		_                           = g.AddGroup(b.DeployCloudProviderSecretTaskGroup())
		_                           = g.AddGroup(b.ReconcileCustomResourceDefinitionsTaskGroup())
		_                           = g.AddGroup(b.ReconcileClusterResourceTaskGroup())
		initializeSecretsManagement = g.AddGroup(b.InitializeSecretsManagementTaskGroup())
		activateGardenerNodeAgent   = g.Add(flow.Task{
			Name:         "Activating gardener-node-agent",
			Fn:           b.ActivateGardenerNodeAgent,
			Dependencies: flow.NewTaskIDs(initializeSecretsManagement),
		})
		approveGardenerNodeAgentCSR = g.Add(flow.Task{
			Name:         "Approving gardener-node-agent client certificate signing request",
			Fn:           flow.TaskFn(b.ApproveNodeAgentCertificateSigningRequest).RetryUntilTimeout(2*time.Second, time.Minute),
			Dependencies: flow.NewTaskIDs(activateGardenerNodeAgent),
		})
		waitUntilControlPlaneNodeLabeled = g.Add(flow.Task{
			Name:         "Waiting until the control plane Node is labeled",
			Fn:           flow.TaskFn(b.CheckControlPlaneNodeLabeled).RetryUntilTimeout(2*time.Second, 2*time.Minute),
			SkipIf:       podNetworkAvailable,
			Dependencies: flow.NewTaskIDs(approveGardenerNodeAgentCSR),
		})
		reconcileRuntimeGardenerResourceManager = g.AddGroup(
			b.ReconcileRuntimeGardenerResourceManagerTaskGroup(podNetworkAvailable, shootIsGarden, false).
				WithDependencies(approveGardenerNodeAgentCSR, waitUntilControlPlaneNodeLabeled),
		)
		reconcileGardenerResourceManager = g.AddGroup(
			b.ReconcileGardenerResourceManagerTaskGroup(podNetworkAvailable, false).
				WithDependencies(approveGardenerNodeAgentCSR, waitUntilControlPlaneNodeLabeled),
		)
		_                             = g.AddGroup(b.ReconcileReferencedResourcesTaskGroup())
		_                             = g.AddGroup(b.ReconcileSystemResourcesTaskGroup())
		reconcileExtensionControllers = g.AddGroup(b.ReconcileExtensionControllersTaskGroup(podNetworkAvailable).
						WithDependencies(waitUntilControlPlaneNodeLabeled))
		reconcileNetworkPolicies = g.AddGroup(b.ReconcileNetworkPoliciesTaskGroup())
		_                        = g.AddGroup(
			b.ReconcileInfrastructureTaskGroup(false).
				WithDependencies(gardenadmbotanist.TaskGroupReconcileExtensionControllers),
		)
		_                         = g.AddGroup(b.ReconcileShootNamespacesTaskGroup(false))
		reconcileSystemComponents = g.AddGroup(
			b.ReconcileSystemComponentsTaskGroup(kubeProxyEnabled, false).
				WithDependencies(gardenadmbotanist.TaskGroupReconcileNetworkPolicies),
		)

		reconcileRuntimeGardenerResourceManagerInPodNetwork = g.AddGroup(
			b.ReconcileRuntimeGardenerResourceManagerTaskGroup(true, shootIsGarden, false).
				WithID(botanist.TaskGroupReconcileRuntimeGardenerResourceManager + "InPodNetwork").
				WithDependencies(reconcileSystemComponents).
				SkipIf(podNetworkAvailable || opts.UseHostNetwork),
		)
		reconcileGardenerResourceManagerInPodNetwork = g.AddGroup(
			b.ReconcileGardenerResourceManagerTaskGroup(true, false).
				WithID(botanist.TaskGroupReconcileGardenerResourceManager + "InPodNetwork").
				WithDependencies(reconcileSystemComponents).
				SkipIf(podNetworkAvailable || opts.UseHostNetwork),
		)
		reconcileExtensionControllersInPodNetwork = g.AddGroup(
			b.ReconcileExtensionControllersTaskGroup(true).
				WithID(gardenadmbotanist.TaskGroupReconcileExtensionControllers + "InPodNetwork").
				WithDependencies(reconcileGardenerResourceManagerInPodNetwork).
				SkipIf(podNetworkAvailable || opts.UseHostNetwork),
		)
		syncPointBootstrapped = flow.NewTaskIDs(
			reconcileNetworkPolicies,
			reconcileRuntimeGardenerResourceManager,
			reconcileRuntimeGardenerResourceManagerInPodNetwork,
			reconcileGardenerResourceManager,
			reconcileGardenerResourceManagerInPodNetwork,
			reconcileExtensionControllers,
			reconcileExtensionControllersInPodNetwork,
		)

		reconcileControlPlane = g.AddGroup(
			b.ReconcileControlPlaneTaskGroup(false).
				WithDependencies(gardenadmbotanist.TaskGroupReconcileExtensionControllers),
		)
		// When extension-based exposure is configured, first deploy the SelfHostedShootExposure object
		// so the extension controller provisions the necessary resources. The DNSRecord step then reads the
		// resulting ingress from the status. For DNS-based exposure the SelfHostedShootExposure
		// step is skipped and the DNSRecord step points directly at the control-plane node addresses.
		deploySelfHostedShootExposure = g.Add(flow.Task{
			Name: "Deploying SelfHostedShootExposure",
			// Retry because provisioning a load balancer can take several minutes. Meanwhile, the extension controller
			// reports the pending provisioning as an error in the status, so a single Deploy+Wait hits the severe-error
			// threshold long before the load balancer is ready.
			Fn:           flow.TaskFn(b.DeploySelfHostedShootExposure).RetryUntilTimeout(5*time.Second, 15*time.Minute),
			SkipIf:       !b.Shoot.HasExtensionExposure(),
			Dependencies: flow.NewTaskIDs(syncPointBootstrapped),
		})
		deployExternalDNSRecord = g.Add(flow.Task{
			Name: "Deploying external DNSRecord",
			// Retry to tolerate the warmup window of the in-cluster extension controllers that were just redeployed
			// into the pod network: their pods are Ready, but leader-election and informer cache sync can take
			// long enough that the first Deploy+Wait hits the severe-error threshold before the controller observes
			// the new generation.
			Fn:           flow.TaskFn(b.DeployExternalDNSRecord).RetryUntilTimeout(5*time.Second, 5*time.Minute),
			SkipIf:       !b.Shoot.HasManagedInfrastructure(),
			Dependencies: flow.NewTaskIDs(syncPointBootstrapped, deploySelfHostedShootExposure),
		})
		deployInternalDNSRecord = g.Add(flow.Task{
			Name: "Deploying internal DNSRecord",
			// Retry to tolerate the warmup window of the in-cluster extension controllers that were just redeployed
			// into the pod network (see above).
			Fn:           flow.TaskFn(b.DeployInternalDNSRecord).RetryUntilTimeout(5*time.Second, 5*time.Minute),
			SkipIf:       b.Shoot.SelfHostedShootInternalAPIServerDomain() == nil,
			Dependencies: flow.NewTaskIDs(syncPointBootstrapped),
		})
		// gardener-node-agent on all nodes as well as kubelet and kube-proxy on the worker nodes talk to the control plane
		// via the internal DNSRecord if it exists, and via the external DNSRecord otherwise (kubelet and kube-proxy on the
		// control plane nodes use localhost instead). Hence, the DNSRecords must exist before rolling out the
		// OperatingSystemConfig of the control plane nodes and before deploying the Worker.
		syncPointDNSRecordsDeployed = flow.NewTaskIDs(
			deployExternalDNSRecord,
			deployInternalDNSRecord,
		)
		reconcileBackupBucket = g.Add(flow.Task{
			Name:         "Deploying BackupBucket for ETCD data",
			Fn:           b.ReconcileBackupBucket,
			SkipIf:       !allowBackup || opts.UseBootstrapEtcd,
			Dependencies: flow.NewTaskIDs(syncPointBootstrapped),
		})
		reconcileBackupEntry = g.Add(flow.Task{
			Name:         "Deploying BackupEntry for ETCD data",
			Fn:           b.ReconcileBackupEntry,
			SkipIf:       !allowBackup || opts.UseBootstrapEtcd,
			Dependencies: flow.NewTaskIDs(reconcileBackupBucket),
		})

		_ = g.AddGroup(
			b.ReconcileETCDsTaskGroup(shootIsGarden, false, false).
				WithDependencies(syncPointBootstrapped, reconcileBackupEntry).
				SkipIf(opts.UseBootstrapEtcd),
		)
		reconcileStaticControlPlanePods = g.AddGroup(
			b.ReconcileStaticControlPlanePodsTaskGroup(opts.UseBootstrapEtcd).
				WithDependencies(syncPointDNSRecordsDeployed),
		)

		_ = g.Add(flow.Task{
			Name:         "Finalizing ETCD bootstrap transition (cleanup bootstrap ETCD left-overs)",
			Fn:           b.FinalizeEtcdBootstrapTransition,
			SkipIf:       opts.UseBootstrapEtcd,
			Dependencies: flow.NewTaskIDs(reconcileStaticControlPlanePods),
		})
		// A lot of health checks rely on the kube-controller-manager being active. It might take some time after the
		// etcd migration for the kube-controller-manager to become active again, so we explicitly wait for that here.
		waitUntilKubeControllerManagerIsActive = g.Add(flow.Task{
			Name: "Waiting until kube-controller-manager is active",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				b.Shoot.Components.ControlPlane.KubeControllerManager.SetShootClient(b.SeedClientSet.Client())
				return b.Shoot.Components.ControlPlane.KubeControllerManager.WaitForControllerToBeActive(ctx)
			}).RetryUntilTimeout(time.Second, 5*time.Minute),
			Dependencies: flow.NewTaskIDs(reconcileStaticControlPlanePods),
		})
		// During the migration from the bootstrap etcds to the druid-managed etcds, components serving webhooks might be
		// crash-looping while retrying to connect to the API server. Therefore, we explicitly wait for them to be healthy
		// again before deploying other components.
		waitUntilWebhookComponentsReady = g.Add(flow.Task{
			Name: "Waiting until components with webhooks are ready",
			Fn: flow.Sequential(
				flow.Parallel(
					b.Shoot.Components.ControlPlane.RuntimeResourceManager.Wait,
					b.Shoot.Components.ControlPlane.ResourceManager.Wait,
				),
				b.WaitUntilExtensionControllerInstallationsHealthy,
			).RetryUntilTimeout(time.Second, 5*time.Minute),
			Dependencies: flow.NewTaskIDs(waitUntilKubeControllerManagerIsActive),
		})

		_ = g.AddGroup(
			b.ReconcileMachineControllerManagerTaskGroup().
				WithDependencies(waitUntilWebhookComponentsReady),
		)
		reconcileWorker = g.AddGroup(
			b.ReconcileWorkerTaskGroup(false).
				WithDependencies(syncPointBootstrapped, syncPointDNSRecordsDeployed),
		)

		// We need to deploy the worker before activating the node-agent-authorizer. Without the machine objects,
		// the node-agent-authorizer would reject requests from gardener-node-agent because it cannot find a corresponding
		// machine for them.
		finalizeGardenerNodeAgentBootstrapping = g.Add(flow.Task{
			Name:         "Finalizing gardener-node-agent bootstrapping (remove cluster-admin access, activate node-agent authorizer)",
			Fn:           b.FinalizeGardenerNodeAgentBootstrapping,
			Dependencies: flow.NewTaskIDs(reconcileWorker),
		})
		waitUntilGardenerNodeAgentLeaseIsRenewed = g.Add(flow.Task{
			Name:         "Waiting until gardener-node-agent lease is renewed",
			Fn:           b.WaitUntilGardenerNodeAgentLeaseIsRenewed,
			Dependencies: flow.NewTaskIDs(finalizeGardenerNodeAgentBootstrapping),
		})

		// The first control plane node was registered by kubelet before the provider extension (and its webhook adding
		// --cloud-provider=external to the kubelet flags) was running, i.e., without the cloud provider taint. Hence, the
		// node controller of the cloud-controller-manager did not initialize it yet. We add the taint ourselves now that
		// the cloud-controller-manager and the system components it depends on have been deployed.
		taintControlPlaneNodeForCloudProviderInitialization = g.Add(flow.Task{
			Name:         "Tainting control plane node so that cloud-controller-manager initializes it",
			Fn:           b.TaintControlPlaneNodeForCloudProviderInitialization,
			SkipIf:       !b.Shoot.HasManagedInfrastructure(),
			Dependencies: flow.NewTaskIDs(reconcileSystemComponents, reconcileControlPlane, waitUntilGardenerNodeAgentLeaseIsRenewed),
		})
		_ = g.Add(flow.Task{
			Name:         "Waiting until control plane node is initialized by cloud-controller-manager",
			Fn:           flow.TaskFn(b.WaitUntilControlPlaneNodeIsInitializedByCloudProvider).RetryUntilTimeout(5*time.Second, 5*time.Minute),
			SkipIf:       !b.Shoot.HasManagedInfrastructure(),
			Dependencies: flow.NewTaskIDs(taintControlPlaneNodeForCloudProviderInitialization),
		})
	)

	if err := g.Compile().Run(ctx, flow.Opts{
		Log:              opts.Log,
		ProgressReporter: flow.NewCommandLineProgressReporter(opts.ErrOut),
	}); err != nil {
		return flow.Errors(err)
	}

	fmt.Fprintf(opts.Out, `
Your Shoot cluster control-plane has initialized successfully!

To start using your cluster, you need to run the following as a regular user:

  mkdir -p $HOME/.kube
  sudo cp -i %s $HOME/.kube/config
  sudo chown $(id -u):$(id -g) $HOME/.kube/config
  kubectl get nodes

You can now join any number of control-plane or worker nodes. A bootstrap token
is required to authenticate a new machine when joining the cluster. To create
such a token, run this on a control-plane node:

  gardenadm token create --print-join-command

Copy the output and run it as root on the machine you would like to join the
cluster. Append '--control-plane' to the printed command if the machine should
be joined as a control-plane node.

Note that the above mentioned kubeconfig file will be disabled once you deploy
the gardenlet and connect this cluster to an existing Gardener installation.
Run this while targeting the garden cluster to which you want to connect this
self-hosted shoot cluster:

  gardenadm token create --print-connect-command --shoot-namespace=%s --shoot-name=%s

Copy the output and run it on a control plane node in order to deploy the
gardenlet for connectivity to Gardener. Alternatively, run it anywhere else with
the KUBECONFIG environment variable pointing to this cluster and the
--config-dir flag pointing to the resources used for creating it.

Please use the shoots/adminkubeconfig subresource to retrieve a kubeconfig,
see https://gardener.cloud/docs/gardener/shoot/shoot_access/.
`, botanist.PathKubeconfig, b.Shoot.GetInfo().Namespace, b.Shoot.GetInfo().Name)

	return nil
}

// BootstrapControlPlane bootstraps the control plane node and returns a GardenadmBotanist connected to the API server.
// When backupDataPath is non-empty, the bootstrap etcd is initialized from that local snapshot for disaster recovery.
// priorNodeName is empty for `gardenadm init` and set for `gardenadm restore`, where it identifies the prior control
// plane Node to be cleaned up together with the stale resources restored from the ETCD snapshot.
// isRestore is true when invoked by `gardenadm restore`. It is stored on the botanist as the reliable restore
// discriminator, since Shoot.IsRestorePhase() also returns true for `gardenadm init` retries with a persisted ShootState.
// It is exported so that the `gardenadm restore` command can reuse the same graph.
func BootstrapControlPlane(ctx context.Context, opts *Options, backupDataPath, priorNodeName string, isRestore bool) (*gardenadmbotanist.GardenadmBotanist, error) {
	b, err := gardenadmbotanist.NewGardenadmBotanistFromManifests(ctx, opts.Log, nil, opts.ConfigDir, true)
	if err != nil {
		return nil, err
	}

	if err := gardenadmbotanist.ValidateShootStateForInit(b.Resources); err != nil {
		return nil, err
	}

	if opts.Zone != "" {
		b.Zone = new(opts.Zone)
	}

	b.IsRestore = isRestore

	if isRestore {
		if err := b.ValidateBackupResourcesForRestore(ctx); err != nil {
			return nil, err
		}
	}

	kubeconfigFileExists, err := b.FS.Exists(botanist.PathKubeconfig)
	if err != nil {
		return nil, fmt.Errorf("failed checking whether kubeconfig file %s exists: %w", botanist.PathKubeconfig, err)
	}

	if kubeconfigFileExists {
		b.Logger.Info("Found existing kubeconfig file, skipping initialization of control plane", "path", botanist.PathKubeconfig)

		if opts.Force {
			b.Logger.Info("Force flag is set, skipping check for existing gardenlet deployment in shoot control plane namespace")
		} else {
			clientSet, err := b.CreateClientSet(ctx)
			if err != nil {
				return nil, fmt.Errorf("failed creating client set from existing kubeconfig file %s: %w", botanist.PathKubeconfig, err)
			}

			if gardenletExists, err := cmd.IsGardenletDeployed(ctx, clientSet.Client(), b.Shoot.ControlPlaneNamespace); err != nil {
				return nil, fmt.Errorf("failed checking if gardenlet is already deployed: %w", err)
			} else if gardenletExists {
				return nil, fmt.Errorf("found existing gardenlet deployment in shoot control plane namespace %s, aborting initialization", b.Shoot.ControlPlaneNamespace)
			}
		}
	}

	var (
		clientSet kubernetes.Interface
		g         = flow.NewGraph("bootstrap")
		reporter  = flow.NewCommandLineProgressReporter(opts.ErrOut)

		initializeSecretsManagement = g.Add(flow.Task{
			Name:   "Initializing secrets management",
			Fn:     b.InitializeSecretsManagement,
			SkipIf: kubeconfigFileExists && !b.Shoot.IsRestorePhase(),
		})
		writeKubeletBootstrapKubeconfig = g.Add(flow.Task{
			Name:         "Writing kubelet bootstrap kubeconfig with a fake token to disk to make kubelet start",
			Fn:           b.WriteKubeletBootstrapKubeconfig,
			SkipIf:       kubeconfigFileExists,
			Dependencies: flow.NewTaskIDs(initializeSecretsManagement),
		})
		deployOperatingSystemConfigSecretForNodeAgent = g.Add(flow.Task{
			Name: "Generating OperatingSystemConfig and deploying Secret for gardener-node-agent",
			Fn: func(ctx context.Context) error {
				return b.DeployOperatingSystemConfigSecretForBootstrap(ctx, backupDataPath)
			},
			SkipIf:       kubeconfigFileExists,
			Dependencies: flow.NewTaskIDs(initializeSecretsManagement),
		})
		persistBootstrapSecrets = g.Add(flow.Task{
			Name: "Persisting bootstrap secrets as ShootState for retry resilience",
			Fn: func(ctx context.Context) error {
				return b.PersistBootstrapSecrets(ctx, opts.ConfigDir)
			},
			SkipIf:       b.Shoot.IsRestorePhase(),
			Dependencies: flow.NewTaskIDs(deployOperatingSystemConfigSecretForNodeAgent),
		})
		applyOperatingSystemConfig = g.Add(flow.Task{
			Name:         "Applying OperatingSystemConfig using gardener-node-agent's reconciliation logic",
			Fn:           b.ApplyOperatingSystemConfig,
			SkipIf:       kubeconfigFileExists,
			Dependencies: flow.NewTaskIDs(writeKubeletBootstrapKubeconfig, persistBootstrapSecrets),
		})
		initializeClientSet = g.Add(flow.Task{
			Name: "Initializing connection to Kubernetes control plane",
			Fn: flow.TaskFn(func(_ context.Context) error {
				clientSet, err = b.CreateClientSet(ctx)
				return err
			}).RetryUntilTimeout(2*time.Second, 2*time.Minute),
			Dependencies: flow.NewTaskIDs(applyOperatingSystemConfig),
		})
		// For `gardenadm restore` these cleanups run after the connection to the control plane is established and
		// before the bootstrap secrets are imported. They are skipped for `gardenadm init` (nothing was restored, so
		// b.IsRestore is false even on an init retry) and when a kubeconfig already exists locally (a retried restore,
		// where the OperatingSystemConfig Secret was not recomputed). ScaleDownGardenlet is intentionally not part of
		// this group — it must run on every restore invocation, including retries.
		cleanUpStaleRestoredResources = g.AddGroup(b.CleanUpStaleRestoredResourcesTaskGroup(&clientSet, priorNodeName).
						WithDependencies(initializeClientSet).
						SkipIf(kubeconfigFileExists || !b.IsRestore))
		// Scale down gardenlet on every restore invocation (including retries where kubeconfigFileExists=true) so
		// that gardenlet cannot interfere with the restore flow. This must not be part of
		// CleanUpStaleRestoredResourcesTaskGroup because that group is skipped on retries.
		scaleDownGardenlet = g.Add(flow.Task{
			Name: "Scaling down gardenlet to prevent interference with restore",
			Fn: func(ctx context.Context) error {
				return b.ScaleDownGardenlet(ctx, clientSet.Client())
			},
			SkipIf:       !b.IsRestore,
			Dependencies: flow.NewTaskIDs(initializeClientSet),
		})
		importSecrets = g.Add(flow.Task{
			Name: "Importing secrets into control plane",
			Fn: func(ctx context.Context) error {
				return b.MigrateSecrets(ctx, b.SeedClientSet.Client(), clientSet.Client())
			},
			SkipIf:       kubeconfigFileExists && !b.Shoot.IsRestorePhase(),
			Dependencies: flow.NewTaskIDs(persistBootstrapSecrets, initializeClientSet, cleanUpStaleRestoredResources, scaleDownGardenlet),
		})
		_ = g.Add(flow.Task{
			Name: "Deleting temporary ShootState containing bootstrap secrets",
			Fn: func(_ context.Context) error {
				return b.CleanupBootstrapSecrets(opts.ConfigDir)
			},
			Dependencies: flow.NewTaskIDs(importSecrets),
		})
	)

	if err := g.Compile().Run(ctx, flow.Opts{
		Log:              b.Logger,
		ProgressReporter: reporter,
	}); err != nil {
		return nil, flow.Errors(err)
	}

	bootstrappedBotanist, err := gardenadmbotanist.NewGardenadmBotanistFromManifests(ctx, opts.Log, clientSet, opts.ConfigDir, true)
	if err != nil {
		return nil, err
	}
	// Carry the restore intent onto the returned botanist so that RunInitFlow can gate its restore-only steps on it.
	bootstrappedBotanist.IsRestore = b.IsRestore

	return bootstrappedBotanist, nil
}
