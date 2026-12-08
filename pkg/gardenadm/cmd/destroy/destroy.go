// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package destroy

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/component"
	extensionsdnsrecord "github.com/gardener/gardener/pkg/component/extensions/dnsrecord"
	"github.com/gardener/gardener/pkg/gardenadm"
	gardenadmbotanist "github.com/gardener/gardener/pkg/gardenadm/botanist"
	"github.com/gardener/gardener/pkg/gardenadm/cmd"
	"github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	"github.com/gardener/gardener/pkg/utils/flow"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	"github.com/gardener/gardener/pkg/utils/gardener/shootstate"
)

// NewCommand creates a new cobra.Command.
func NewCommand(globalOpts *cmd.Options) *cobra.Command {
	opts := &Options{Options: globalOpts}

	cmd := &cobra.Command{
		Use:   "destroy",
		Short: "Destroy the infrastructure of a Self-Hosted Shoot Cluster",
		Long: `Destroy the infrastructure of a Self-Hosted Shoot Cluster (machines, networks, etc.) that was created with
"gardenadm bootstrap".

Like "gardenadm bootstrap", this command deploys the provider extensions and machine-controller-manager to a
temporary bootstrap cluster. It restores the Infrastructure, Worker, DNSRecord, and SelfHostedShootExposure resources
from the ShootState and deletes them, which deletes all machines, the infrastructure, the DNS records of the API server,
and the load balancer exposing the API server in the cloud provider account.

The config directory must contain the manifests that were used for "gardenadm bootstrap".

The current ShootState of the self-hosted shoot cluster is required to restore the machines and the infrastructure.
The recommended way is to pass the kubeconfig of the running self-hosted shoot cluster (--shoot-kubeconfig): the
command then stops gardenlet, cluster-autoscaler, and machine-controller-manager in the shoot cluster, so that they
don't recreate the machines, and computes the ShootState from the shoot cluster. It also uses the current spec of the
Shoot from the shoot cluster instead of the one in the config directory, which is outdated if the shoot cluster has
been changed since "gardenadm bootstrap" (e.g., Kubernetes or machine image versions). A ShootState in the config
directory is ignored in this case.
Before deleting the machines, the command also cleans up the shoot cluster on a best-effort basis, like the deletion
of a Gardener-managed shoot cluster: it deletes webhooks, CRDs, APIServices, and workload resources (e.g., Services,
PersistentVolumeClaims, Deployments, and Pods), so that the cloud provider resources created for them (e.g., load
balancers and volumes) are deleted. The control plane of the self-hosted shoot cluster runs in the kube-system,
garden, and extension namespaces, hence these namespaces are skipped, as well as webhooks and APIServices served from
them and protected CRDs (gardener.cloud/deletion-protected=true). If you deployed workloads to these namespaces,
delete them yourself before running this command.

Without --shoot-kubeconfig, the ShootState is read from the config directory. Note that the ShootState copied to the
control plane machines by "gardenadm bootstrap" is outdated as soon as the shoot cluster has changed its machines
(e.g., created the machines of other worker pools). Also, the self-hosted shoot cluster must not be running anymore,
or at least its gardenlet, cluster-autoscaler, and machine-controller-manager must be stopped. Otherwise, they recreate
the machines that are deleted by this command.

Before machine-controller-manager is started, the command verifies that the restored machines use the same
MachineClasses as in the ShootState. Otherwise, machine-controller-manager would replace the machines with new ones
before deleting them, e.g., when the Shoot doesn't match the running shoot cluster. In this case, the command fails
without creating or deleting any machine.

The command stores its state in the bootstrap cluster (secret "gardenadm-destroy" in the shoot's namespace). When it
is run again with the same bootstrap cluster, e.g., after a failure, it continues where the previous run stopped and
doesn't restore the resources that have already been deleted.

Limitations:
- Without --shoot-kubeconfig, the DNS records of the API server, the load balancer exposing the API server, and the
  resources created by workloads in the cluster (load balancers of Services, volumes of PersistentVolumeClaims, etc.)
  are left behind.
- Machines that are missing in the ShootState (e.g., because it is outdated) are not deleted.
- Running the command with a new bootstrap cluster after a previous run already deleted machines or parts of the
  infrastructure might create them again, because they are restored from the ShootState before they are deleted.`,

		Example: `# Destroy the infrastructure, computing the current ShootState from the self-hosted shoot cluster (recommended)
gardenadm destroy --config-dir /path/to/manifests --shoot-kubeconfig /path/to/shoot-kubeconfig

# Destroy the infrastructure, with the ShootState in the config directory
gardenadm destroy --config-dir /path/to/manifests`,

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

// NewClientSetFromFile is an alias for botanist.NewClientSetFromFile.
// Exposed for unit testing.
var NewClientSetFromFile = gardenadmbotanist.NewClientSetFromFile

// extensionKinds are the extension kinds that `gardenadm destroy` restores and deletes in the bootstrap cluster.
var extensionKinds = sets.New(
	extensionsv1alpha1.InfrastructureResource,
	extensionsv1alpha1.OperatingSystemConfigResource,
	extensionsv1alpha1.WorkerResource,
	extensionsv1alpha1.DNSRecordResource,
	extensionsv1alpha1.SelfHostedShootExposureResource,
)

func run(ctx context.Context, opts *Options) error {
	resources, err := gardenadm.ReadManifests(opts.Log, gardenadmbotanist.DirFS(opts.ConfigDir))
	if err != nil {
		return fmt.Errorf("failed reading Kubernetes resources from config directory %s: %w", opts.ConfigDir, err)
	}

	if !v1beta1helper.HasManagedInfrastructure(resources.Shoot) {
		return fmt.Errorf("shoot has unmanaged infrastructure, there is nothing to destroy: " +
			"use `gardenadm reset` on the nodes instead")
	}
	if resources.Project == nil {
		return fmt.Errorf("project is missing in the config directory")
	}

	clientSet, err := NewClientSetFromFile(opts.Kubeconfig, kubernetes.SeedScheme)
	if err != nil {
		return fmt.Errorf("failed creating client: %w", err)
	}

	if err := cmd.EnsureNoGardenletOrOperator(ctx, clientSet.Client(), "destroy"); err != nil {
		return err
	}
	if err := ensureNotSelfHostedShoot(ctx, clientSet.Client()); err != nil {
		return err
	}

	store := &stateStore{
		client:    clientSet.Client(),
		namespace: gardenerutils.ComputeTechnicalID(resources.Project.Name, resources.Shoot),
	}
	st, err := store.load(ctx)
	if err != nil {
		return err
	}

	resume := st != nil
	if resume {
		opts.Log.Info("Continuing the previous run with its state stored in the bootstrap cluster",
			"secret", client.ObjectKey{Namespace: store.namespace, Name: stateSecretName}, "deleted", st.Deleted)
		if resources.ShootState != nil {
			opts.Log.Info("Ignoring the ShootState in the config directory because the state of the previous run is used")
		}
		resources.Shoot, resources.ShootState = st.Shoot, st.ShootState
	} else {
		st = &state{}
	}
	store.state = st

	workerKey := objectKey(extensionsv1alpha1.WorkerResource, resources.Shoot.Name)

	var shootCleanupBotanist *botanist.Botanist
	if opts.ShootKubeconfig != "" {
		if store.isDeleted(workerKey) {
			// The machines and hence the control plane of the shoot cluster are gone.
			opts.Log.Info("Skipping the shoot cluster because its machines have already been deleted")
		} else {
			shootClientSet, err := NewClientSetFromFile(opts.ShootKubeconfig, kubernetes.SeedScheme)
			if err != nil {
				return fmt.Errorf("failed creating client for the shoot cluster: %w", err)
			}

			if err := stopMachineControllers(ctx, opts.Log, shootClientSet.Client()); err != nil {
				return err
			}

			if !resume {
				if resources.ShootState != nil {
					opts.Log.Info("Ignoring the ShootState in the config directory because --shoot-kubeconfig is set")
				}

				resources.Shoot, err = currentShootFromCluster(ctx, shootClientSet.Client(), resources.Shoot)
				if err != nil {
					return err
				}

				opts.Log.Info("Computing ShootState from the shoot cluster")
				resources.ShootState, err = shootstate.Compute(ctx, shootClientSet.Client(), resources.Shoot, v1beta1helper.ControlPlaneNamespaceForShoot(resources.Shoot))
				if err != nil {
					return fmt.Errorf("failed computing ShootState from the shoot cluster: %w", err)
				}

				if err := readDNSRecordsAndExposure(ctx, shootClientSet.Client(), resources.Shoot, st); err != nil {
					return err
				}
				st.FromShootCluster = true
			}

			// The cleanup lists and deletes resources of the shoot scheme (e.g., APIServices and VolumeSnapshots).
			shootCleanupClientSet, err := NewClientSetFromFile(opts.ShootKubeconfig, kubernetes.ShootScheme)
			if err != nil {
				return fmt.Errorf("failed creating client for cleaning up the shoot cluster: %w", err)
			}
			shootCleanupBotanist = newShootCleanupBotanist(opts.Log, shootCleanupClientSet, resources.Shoot)
		}
	}

	if !resume {
		if resources.ShootState == nil {
			return fmt.Errorf("ShootState is missing in the config directory: " +
				"the state of the infrastructure and machines is required to destroy them, " +
				"either put it into the config directory or set --shoot-kubeconfig")
		}
		if resources.ShootState.Name != resources.Shoot.Name || resources.ShootState.Namespace != resources.Shoot.Namespace {
			return fmt.Errorf("ShootState %s does not belong to Shoot %s: their names and namespaces must match",
				client.ObjectKeyFromObject(resources.ShootState), client.ObjectKeyFromObject(resources.Shoot))
		}

		if err := removeNodeLabelsFromMachineState(resources.ShootState); err != nil {
			return err
		}

		st.Shoot = resources.Shoot.DeepCopy()
		st.ShootState = resources.ShootState
	}

	var (
		c         = clientSet.Client()
		namespace = store.namespace

		infrastructureKey = objectKey(extensionsv1alpha1.InfrastructureResource, resources.Shoot.Name)
		infrastructureDel = store.isDeleted(infrastructureKey)
		workerDel         = store.isDeleted(workerKey)
	)

	// Objects whose deletion was started by a previous run are not restored again, but only deleted.
	infrastructureDeleting, err := deletionStarted(ctx, c, &extensionsv1alpha1.Infrastructure{ObjectMeta: metav1.ObjectMeta{Name: resources.Shoot.Name, Namespace: namespace}})
	if err != nil {
		return err
	}
	workerDeleting, err := deletionStarted(ctx, c, &extensionsv1alpha1.Worker{ObjectMeta: metav1.ObjectMeta{Name: resources.Shoot.Name, Namespace: namespace}})
	if err != nil {
		return err
	}

	// Instruct the botanist to restore the extension resources from the ShootState, like after a control plane
	// migration. The machine objects are restored as well, so that machine-controller-manager can delete the machines.
	resources.Shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{
		Type: gardencorev1beta1.LastOperationTypeRestore,
	}

	extensions, err := gardenadmbotanist.ComputeExtensionsForKinds(resources, extensionKinds)
	if err != nil {
		return fmt.Errorf("failed computing extensions: %w", err)
	}
	b, err := gardenadmbotanist.NewGardenadmBotanist(ctx, opts.Log, clientSet, resources, extensions, false)
	if err != nil {
		return fmt.Errorf("failed constructing botanist: %w", err)
	}
	// Like in `gardenadm bootstrap`, the botanist doesn't run the control plane, so its Worker only contains the
	// control plane worker pool reduced to a single machine. The Worker actuator only restores the machines of the
	// worker pools in the Worker, so use all worker pools to restore and delete all machines.
	b.Shoot.Components.Extensions.Worker, err = b.WorkerWithAllPools()
	if err != nil {
		return err
	}

	if b.Shoot.ControlPlaneNamespace != namespace {
		return fmt.Errorf("unexpected control plane namespace %q, expected %q", b.Shoot.ControlPlaneNamespace, namespace)
	}

	destroyAndMarkDeleted := func(obj component.DeployWaiter, key string) flow.TaskFn {
		return func(ctx context.Context) error {
			if err := component.OpDestroyAndWait(obj).Destroy(ctx); err != nil {
				return err
			}
			return store.markDeleted(ctx, key)
		}
	}

	var (
		g        = flow.NewGraph("destroy")
		reporter = flow.NewCommandLineProgressReporter(opts.ErrOut)

		syncPointBootstrapped = b.AddBootstrapClusterTasks(g)

		// The state is stored before any object is restored, so that a re-run continues with it.
		saveState = g.Add(flow.Task{
			Name:         "Saving the state of gardenadm destroy in the bootstrap cluster",
			Fn:           store.save,
			Dependencies: flow.NewTaskIDs(syncPointBootstrapped),
		})

		restoreInfrastructure = g.AddGroup(
			b.ReconcileInfrastructureTaskGroup(false).
				WithDependencies(saveState).
				SkipIf(infrastructureDel || infrastructureDeleting),
		)
		reconcileOperatingSystemConfig = g.AddGroup(
			b.ReconcileOperatingSystemConfigTaskGroup().
				WithDependencies(syncPointBootstrapped).
				SkipIf(workerDel),
		)

		// Like in the deletion of hosted shoots, clean up the resources in the shoot cluster before deleting the
		// machines, so that the cloud provider resources created for them (e.g., load balancers of Services and volumes
		// of PersistentVolumeClaims) are deleted by the control plane components running on the machines.
		cleanupWebhooks = g.Add(flow.Task{
			Name:   "Cleaning up webhooks in the shoot cluster",
			Fn:     flow.TaskFn(func(ctx context.Context) error { return shootCleanupBotanist.CleanWebhooks(ctx) }).Timeout(10 * time.Minute),
			SkipIf: shootCleanupBotanist == nil,
		})
		cleanExtendedAPIs = g.Add(flow.Task{
			Name:         "Cleaning extended API groups in the shoot cluster",
			Fn:           flow.TaskFn(func(ctx context.Context) error { return shootCleanupBotanist.CleanExtendedAPIs(ctx) }).Timeout(10 * time.Minute),
			SkipIf:       shootCleanupBotanist == nil || metav1.HasAnnotation(resources.Shoot.ObjectMeta, v1beta1constants.AnnotationShootSkipCleanup),
			Dependencies: flow.NewTaskIDs(cleanupWebhooks),
		})
		cleanKubernetesResources = g.Add(flow.Task{
			Name:         "Cleaning Kubernetes resources in the shoot cluster",
			Fn:           flow.TaskFn(func(ctx context.Context) error { return shootCleanupBotanist.CleanKubernetesResources(ctx) }).Timeout(10 * time.Minute),
			SkipIf:       shootCleanupBotanist == nil,
			Dependencies: flow.NewTaskIDs(cleanExtendedAPIs),
		})

		// The machine-controller-manager is deployed only after the Worker extension has restored the machines and the
		// shoot cluster has been cleaned up. On start, it deletes the VMs without a Machine object as orphans, e.g., when
		// the bootstrap cluster still contains the MachineClasses of `gardenadm bootstrap`. This would delete the
		// machines before they are restored, and while the control plane on the machines still cleans up the resources of
		// the shoot cluster. Hence, the tasks of the Worker and machine-controller-manager task groups are added
		// explicitly, as the Worker task group depends on the machine-controller-manager task group.
		restoreWorker = g.Add(flow.Task{
			Name:         "Restoring shoot workers",
			Fn:           b.DeployWorker,
			SkipIf:       workerDel || workerDeleting,
			Dependencies: flow.NewTaskIDs(saveState, restoreInfrastructure, reconcileOperatingSystemConfig),
		})
		waitUntilMachinesRestored = g.Add(flow.Task{
			Name:         "Waiting until the machines of the shoot workers have been restored",
			Fn:           b.Shoot.Components.Extensions.Worker.WaitUntilWorkerStatusMachineDeploymentsUpdated,
			SkipIf:       workerDel || workerDeleting,
			Dependencies: flow.NewTaskIDs(restoreWorker),
		})
		checkRestoredMachineClasses = g.Add(flow.Task{
			Name:         "Checking the MachineClasses of the restored machines",
			Fn:           func(ctx context.Context) error { return checkMachineClasses(ctx, c, namespace, resources.ShootState) },
			SkipIf:       workerDel || workerDeleting,
			Dependencies: flow.NewTaskIDs(waitUntilMachinesRestored),
		})
		deployMachineControllerManager = g.Add(flow.Task{
			Name:         "Deploying machine-controller-manager",
			Fn:           flow.TaskFn(b.DeployMachineControllerManager).RetryUntilTimeout(time.Second, time.Minute),
			SkipIf:       workerDel,
			Dependencies: flow.NewTaskIDs(checkRestoredMachineClasses, cleanKubernetesResources),
		})
		waitUntilWorkerRestored = g.Add(flow.Task{
			Name:         "Waiting until shoot workers have been restored",
			Fn:           b.Shoot.Components.Extensions.Worker.Wait,
			SkipIf:       workerDel || workerDeleting,
			Dependencies: flow.NewTaskIDs(deployMachineControllerManager),
		})

		// machine-controller-manager runs without a target cluster in the bootstrap cluster (see
		// `gardenadm bootstrap`), so the machines are deleted without draining the nodes.
		destroyWorker = g.Add(flow.Task{
			Name:         "Destroying shoot workers",
			Fn:           destroyAndMarkDeleted(b.Shoot.Components.Extensions.Worker, workerKey),
			SkipIf:       workerDel,
			Dependencies: flow.NewTaskIDs(waitUntilWorkerRestored),
		})
		_ = g.Add(flow.Task{
			Name:         "Deleting machine-controller-manager",
			Fn:           component.OpDestroyAndWait(b.Shoot.Components.ControlPlane.MachineControllerManager).Destroy,
			Dependencies: flow.NewTaskIDs(destroyWorker),
		})
		_ = g.Add(flow.Task{
			Name:         "Destroying shoot infrastructure",
			Fn:           destroyAndMarkDeleted(b.Shoot.Components.Extensions.Infrastructure, infrastructureKey),
			SkipIf:       infrastructureDel,
			Dependencies: flow.NewTaskIDs(restoreInfrastructure, destroyWorker),
		})
	)

	// The DNSRecords and the SelfHostedShootExposure are deleted after the shoot cluster has been cleaned up, as the
	// cleanup accesses the API server via them.
	destroyDNSRecords := flow.NewTaskIDs()
	for _, dnsRecord := range []extensionsdnsrecord.Interface{
		b.Shoot.Components.Extensions.ExternalDNSRecord,
		b.Shoot.Components.Extensions.InternalDNSRecord,
	} {
		name := dnsRecord.GetValues().Name
		values, ok := st.DNSRecords[name]
		if !ok {
			continue
		}
		if dnsRecord.GetValues().Type == "" {
			opts.Log.Info("Skipping DNSRecord because the Shoot doesn't configure its DNS provider", "dnsRecord", name)
			continue
		}

		key := objectKey(extensionsv1alpha1.DNSRecordResource, name)
		deleted := store.isDeleted(key)
		deleting, err := deletionStarted(ctx, c, &extensionsv1alpha1.DNSRecord{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}})
		if err != nil {
			return err
		}

		restoreDNSRecord := g.Add(flow.Task{
			Name: "Restoring DNSRecord " + name,
			Fn: flow.TaskFn(func(ctx context.Context) error {
				dnsRecord.SetRecordType(values.RecordType)
				dnsRecord.SetValues(values.Values)
				if err := dnsRecord.Restore(ctx, resources.ShootState); err != nil {
					return err
				}
				return dnsRecord.Wait(ctx)
			}).RetryUntilTimeout(5*time.Second, 5*time.Minute),
			SkipIf:       deleted || deleting,
			Dependencies: flow.NewTaskIDs(saveState),
		})
		destroyDNSRecords.Insert(g.Add(flow.Task{
			Name:         "Deleting DNSRecord " + name,
			Fn:           destroyAndMarkDeleted(dnsRecord, key),
			SkipIf:       deleted,
			Dependencies: flow.NewTaskIDs(restoreDNSRecord, cleanKubernetesResources),
		}))
	}

	if exposure := b.Shoot.Components.Extensions.SelfHostedShootExposure; exposure != nil && st.SelfHostedShootExposureEndpoints != nil {
		key := objectKey(extensionsv1alpha1.SelfHostedShootExposureResource, exposure.Values.Name)
		deleted := store.isDeleted(key)
		deleting, err := deletionStarted(ctx, c, &extensionsv1alpha1.SelfHostedShootExposure{ObjectMeta: metav1.ObjectMeta{Name: exposure.Values.Name, Namespace: namespace}})
		if err != nil {
			return err
		}

		restoreExposure := g.Add(flow.Task{
			Name: "Restoring SelfHostedShootExposure",
			Fn: flow.TaskFn(func(ctx context.Context) error {
				exposure.Values.Endpoints = st.SelfHostedShootExposureEndpoints
				if err := exposure.Restore(ctx, resources.ShootState); err != nil {
					return err
				}
				return exposure.Wait(ctx)
			}).RetryUntilTimeout(5*time.Second, 15*time.Minute),
			SkipIf:       deleted || deleting,
			Dependencies: flow.NewTaskIDs(saveState),
		})
		_ = g.Add(flow.Task{
			Name:         "Deleting SelfHostedShootExposure",
			Fn:           destroyAndMarkDeleted(exposure, key),
			SkipIf:       deleted,
			Dependencies: flow.NewTaskIDs(restoreExposure, cleanKubernetesResources).Insert(destroyDNSRecords),
		})
	}

	if err := g.Compile().Run(ctx, flow.Opts{
		Log:              opts.Log,
		ProgressReporter: reporter,
	}); err != nil {
		return flow.Errors(err)
	}

	fmt.Fprint(opts.Out, `
The machines and the infrastructure of the self-hosted shoot cluster have been destroyed.
`)
	if st.FromShootCluster {
		fmt.Fprint(opts.Out, `The DNS records of the API server and the load balancer exposing the API server have been deleted as well.
`)
	} else {
		fmt.Fprint(opts.Out, `The DNS records of the API server, the load balancer exposing the API server, and the resources created by
workloads in the cluster (load balancers of Services, volumes of PersistentVolumeClaims, etc.) are left behind,
because --shoot-kubeconfig was not set.
`)
	}
	fmt.Fprint(opts.Out, `
You can delete the bootstrap cluster now.
`)

	return nil
}
