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
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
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
		Long: `Destroy a Self-Hosted Shoot Cluster with managed infrastructure that was created with "gardenadm bootstrap".

Like "gardenadm bootstrap", this command deploys the provider extensions and machine-controller-manager to a
temporary bootstrap cluster. There, it restores the Infrastructure, Worker, DNSRecord, and
SelfHostedShootExposure resources from the ShootState and deletes them. This deletes the machines, the
infrastructure, the DNS records of the API server, and the load balancer exposing the API server.

Passing the kubeconfig of the running shoot cluster with --shoot-kubeconfig is recommended: the command then
stops gardenlet, cluster-autoscaler, and machine-controller-manager in the shoot cluster, reads the current
Shoot and ShootState from it, and cleans up the resources created by workloads (e.g., load balancers of
Services and volumes of PersistentVolumeClaims) on a best-effort basis before deleting the machines.

The command stores the ShootState in the bootstrap cluster and removes the destroyed resources from it, so that a
re-run with the same bootstrap cluster continues where the previous run stopped.

See https://gardener.cloud/docs/gardener/deployment/gardenadm_destroy/ for details and limitations.`,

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

// shootClusterScheme is the scheme for the self-hosted shoot cluster. It contains the kinds of the seed scheme, as the
// shoot cluster runs its own control plane (e.g., Cluster and ManagedResources), and the kinds of the shoot scheme for
// cleaning up the shoot cluster (e.g., APIServices and VolumeSnapshots).
var shootClusterScheme = func() *runtime.Scheme {
	scheme := runtime.NewScheme()
	utilruntime.Must(kubernetes.AddSeedSchemeToScheme(scheme))
	utilruntime.Must(kubernetes.AddShootSchemeToScheme(scheme))
	return scheme
}()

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

	var (
		c         = clientSet.Client()
		namespace = gardenerutils.ComputeTechnicalID(resources.Project.Name, resources.Shoot)
		store     = &shootStateStore{client: c, namespace: namespace}
	)

	storedShootState, err := store.load(ctx)
	if err != nil {
		return err
	}

	resume := storedShootState != nil
	if resume {
		opts.Log.Info("Continuing the previous run with the ShootState stored in the bootstrap cluster",
			"secret", client.ObjectKey{Namespace: namespace, Name: shootStateSecretName})
		if resources.ShootState != nil {
			opts.Log.Info("Ignoring the ShootState in the config directory because the ShootState of the previous run is used")
		}
		resources.ShootState = storedShootState

		// The previous run reconciled the Cluster resource in the bootstrap cluster with the Shoot it used.
		resources.Shoot, err = currentShootFromCluster(ctx, c, namespace, resources.Shoot)
		if err != nil {
			return fmt.Errorf("failed reading the Shoot of the previous run from the bootstrap cluster: %w", err)
		}
	}

	var shootClientSet kubernetes.Interface
	if opts.ShootKubeconfig != "" {
		if resume && !hasExtension(resources.ShootState, extensionsv1alpha1.WorkerResource, resources.Shoot.Name) {
			// The machines and hence the control plane of the shoot cluster are gone.
			opts.Log.Info("Skipping the shoot cluster because its machines have already been deleted")
		} else {
			shootClientSet, err = NewClientSetFromFile(opts.ShootKubeconfig, shootClusterScheme)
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

				resources.Shoot, err = currentShootFromCluster(ctx, shootClientSet.Client(), metav1.NamespaceSystem, resources.Shoot)
				if err != nil {
					return err
				}

				opts.Log.Info("Computing ShootState from the shoot cluster")
				resources.ShootState, err = shootstate.Compute(ctx, shootClientSet.Client(), resources.Shoot, v1beta1helper.ControlPlaneNamespaceForShoot(resources.Shoot))
				if err != nil {
					return fmt.Errorf("failed computing ShootState from the shoot cluster: %w", err)
				}

				if err := readDNSRecordsAndExposure(ctx, shootClientSet.Client(), resources.Shoot, resources.ShootState); err != nil {
					return err
				}
			}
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

		// The stored ShootState contains what still needs to be destroyed, see shootStateStore.
		addExtension(resources.ShootState, extensionsv1alpha1.InfrastructureResource, resources.Shoot.Name)
		addExtension(resources.ShootState, extensionsv1alpha1.WorkerResource, resources.Shoot.Name)
	}
	// The store keeps its own copy, as the flow tasks remove the deleted objects from it while others restore objects from
	// resources.ShootState.
	store.shootState = resources.ShootState.DeepCopy()

	var (
		shootName             = resources.Shoot.Name
		infrastructureDeleted = !store.contains(extensionsv1alpha1.InfrastructureResource, shootName)
		workerDeleted         = !store.contains(extensionsv1alpha1.WorkerResource, shootName)
	)

	// Objects whose deletion was started by a previous run are not restored again, but only deleted.
	infrastructureDeleting, err := deletionStarted(ctx, c, &extensionsv1alpha1.Infrastructure{ObjectMeta: metav1.ObjectMeta{Name: shootName, Namespace: namespace}})
	if err != nil {
		return err
	}
	workerDeleting, err := deletionStarted(ctx, c, &extensionsv1alpha1.Worker{ObjectMeta: metav1.ObjectMeta{Name: shootName, Namespace: namespace}})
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

	// The botanist cleans up the shoot cluster with the same methods as in the deletion of hosted shoots. The cleanup
	// skips the control plane components of the self-hosted shoot cluster in kube-system, garden, and the extension
	// namespaces.
	cleanupShootCluster := shootClientSet != nil
	if cleanupShootCluster {
		b.ShootClientSet = shootClientSet
	}

	destroyAndRemove := func(obj component.DeployWaiter, kind, name string) flow.TaskFn {
		return func(ctx context.Context) error {
			if err := component.OpDestroyAndWait(obj).Destroy(ctx); err != nil {
				return err
			}
			return store.remove(ctx, kind, name)
		}
	}

	var (
		g        = flow.NewGraph("destroy")
		reporter = flow.NewCommandLineProgressReporter(opts.ErrOut)

		syncPointBootstrapped = b.AddBootstrapClusterTasks(g)

		// The ShootState is stored before any object is restored, so that a re-run continues with it. The bootstrap tasks
		// include reconciling the Cluster resource, from which a re-run reads the Shoot.
		saveShootState = g.Add(flow.Task{
			Name:         "Storing the ShootState in the bootstrap cluster",
			Fn:           store.save,
			Dependencies: flow.NewTaskIDs(syncPointBootstrapped),
		})

		restoreInfrastructure = g.AddGroup(
			b.ReconcileInfrastructureTaskGroup(false).
				WithDependencies(saveShootState).
				SkipIf(infrastructureDeleted || infrastructureDeleting),
		)
		reconcileOperatingSystemConfig = g.AddGroup(
			b.ReconcileOperatingSystemConfigTaskGroup().
				WithDependencies(syncPointBootstrapped).
				SkipIf(workerDeleted),
		)

		// Like in the deletion of hosted shoots, clean up the resources in the shoot cluster before deleting the
		// machines, so that the cloud provider resources created for them (e.g., load balancers of Services and volumes
		// of PersistentVolumeClaims) are deleted by the control plane components running on the machines. The cleanup
		// records its start time on the control plane namespace in the bootstrap cluster.
		cleanupWebhooks = g.Add(flow.Task{
			Name:         "Cleaning up webhooks in the shoot cluster",
			Fn:           flow.TaskFn(b.CleanWebhooks).Timeout(10 * time.Minute),
			SkipIf:       !cleanupShootCluster,
			Dependencies: flow.NewTaskIDs(syncPointBootstrapped),
		})
		cleanExtendedAPIs = g.Add(flow.Task{
			Name:         "Cleaning extended API groups in the shoot cluster",
			Fn:           flow.TaskFn(b.CleanExtendedAPIs).Timeout(10 * time.Minute),
			SkipIf:       !cleanupShootCluster || metav1.HasAnnotation(resources.Shoot.ObjectMeta, v1beta1constants.AnnotationShootSkipCleanup),
			Dependencies: flow.NewTaskIDs(cleanupWebhooks),
		})
		cleanKubernetesResources = g.Add(flow.Task{
			Name:         "Cleaning Kubernetes resources in the shoot cluster",
			Fn:           flow.TaskFn(b.CleanKubernetesResources).Timeout(10 * time.Minute),
			SkipIf:       !cleanupShootCluster,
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
			SkipIf:       workerDeleted || workerDeleting,
			Dependencies: flow.NewTaskIDs(saveShootState, restoreInfrastructure, reconcileOperatingSystemConfig),
		})
		waitUntilMachinesRestored = g.Add(flow.Task{
			Name:         "Waiting until the machines of the shoot workers have been restored",
			Fn:           b.Shoot.Components.Extensions.Worker.WaitUntilWorkerStatusMachineDeploymentsUpdated,
			SkipIf:       workerDeleted || workerDeleting,
			Dependencies: flow.NewTaskIDs(restoreWorker),
		})
		checkRestoredMachineClasses = g.Add(flow.Task{
			Name:         "Checking the MachineClasses of the restored machines",
			Fn:           func(ctx context.Context) error { return checkMachineClasses(ctx, c, namespace, resources.ShootState) },
			SkipIf:       workerDeleted || workerDeleting,
			Dependencies: flow.NewTaskIDs(waitUntilMachinesRestored),
		})
		deployMachineControllerManager = g.Add(flow.Task{
			Name:         "Deploying machine-controller-manager",
			Fn:           flow.TaskFn(b.DeployMachineControllerManager).RetryUntilTimeout(time.Second, time.Minute),
			SkipIf:       workerDeleted,
			Dependencies: flow.NewTaskIDs(checkRestoredMachineClasses, cleanKubernetesResources),
		})
		waitUntilWorkerRestored = g.Add(flow.Task{
			Name:         "Waiting until shoot workers have been restored",
			Fn:           b.Shoot.Components.Extensions.Worker.Wait,
			SkipIf:       workerDeleted || workerDeleting,
			Dependencies: flow.NewTaskIDs(deployMachineControllerManager),
		})

		// machine-controller-manager runs without a target cluster in the bootstrap cluster (see
		// `gardenadm bootstrap`), so the machines are deleted without draining the nodes.
		destroyWorker = g.Add(flow.Task{
			Name:         "Destroying shoot workers",
			Fn:           destroyAndRemove(b.Shoot.Components.Extensions.Worker, extensionsv1alpha1.WorkerResource, shootName),
			SkipIf:       workerDeleted,
			Dependencies: flow.NewTaskIDs(waitUntilWorkerRestored),
		})
		_ = g.Add(flow.Task{
			Name:         "Deleting machine-controller-manager",
			Fn:           component.OpDestroyAndWait(b.Shoot.Components.ControlPlane.MachineControllerManager).Destroy,
			Dependencies: flow.NewTaskIDs(destroyWorker),
		})
		_ = g.Add(flow.Task{
			Name:         "Destroying shoot infrastructure",
			Fn:           destroyAndRemove(b.Shoot.Components.Extensions.Infrastructure, extensionsv1alpha1.InfrastructureResource, shootName),
			SkipIf:       infrastructureDeleted,
			Dependencies: flow.NewTaskIDs(restoreInfrastructure, destroyWorker),
		})
	)

	// The DNSRecords and the SelfHostedShootExposure are only part of the ShootState if it was computed from the shoot
	// cluster. They are deleted after the shoot cluster has been cleaned up, as the cleanup accesses the API server via
	// them.
	destroyDNSRecords := flow.NewTaskIDs()
	for _, dnsRecord := range []extensionsdnsrecord.Interface{
		b.Shoot.Components.Extensions.ExternalDNSRecord,
		b.Shoot.Components.Extensions.InternalDNSRecord,
	} {
		name := dnsRecord.GetValues().Name
		if !store.contains(extensionsv1alpha1.DNSRecordResource, name) {
			continue
		}

		spec := &extensionsv1alpha1.DNSRecordSpec{}
		found, err := getExtensionSpec(resources.ShootState, extensionsv1alpha1.DNSRecordResource, name, spec)
		if err != nil {
			return err
		}
		if !found {
			opts.Log.Info("Skipping DNSRecord because its spec is not part of the ShootState", "dnsRecord", name)
			continue
		}
		if dnsRecord.GetValues().Type == "" {
			opts.Log.Info("Skipping DNSRecord because the Shoot doesn't configure its DNS provider", "dnsRecord", name)
			continue
		}

		deleting, err := deletionStarted(ctx, c, &extensionsv1alpha1.DNSRecord{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}})
		if err != nil {
			return err
		}

		restoreDNSRecord := g.Add(flow.Task{
			Name: "Restoring DNSRecord " + name,
			Fn: flow.TaskFn(func(ctx context.Context) error {
				dnsRecord.SetRecordType(spec.RecordType)
				dnsRecord.SetValues(spec.Values)
				if err := dnsRecord.Restore(ctx, resources.ShootState); err != nil {
					return err
				}
				return dnsRecord.Wait(ctx)
			}).RetryUntilTimeout(5*time.Second, 5*time.Minute),
			SkipIf:       deleting,
			Dependencies: flow.NewTaskIDs(saveShootState),
		})
		destroyDNSRecords.Insert(g.Add(flow.Task{
			Name:         "Deleting DNSRecord " + name,
			Fn:           destroyAndRemove(dnsRecord, extensionsv1alpha1.DNSRecordResource, name),
			Dependencies: flow.NewTaskIDs(restoreDNSRecord, cleanKubernetesResources),
		}))
	}

	if exposure := b.Shoot.Components.Extensions.SelfHostedShootExposure; exposure != nil && store.contains(extensionsv1alpha1.SelfHostedShootExposureResource, exposure.Values.Name) {
		spec := &extensionsv1alpha1.SelfHostedShootExposureSpec{}
		found, err := getExtensionSpec(resources.ShootState, extensionsv1alpha1.SelfHostedShootExposureResource, exposure.Values.Name, spec)
		if err != nil {
			return err
		}

		if !found {
			opts.Log.Info("Skipping SelfHostedShootExposure because its spec is not part of the ShootState", "selfHostedShootExposure", exposure.Values.Name)
		} else {
			deleting, err := deletionStarted(ctx, c, &extensionsv1alpha1.SelfHostedShootExposure{ObjectMeta: metav1.ObjectMeta{Name: exposure.Values.Name, Namespace: namespace}})
			if err != nil {
				return err
			}

			restoreExposure := g.Add(flow.Task{
				Name: "Restoring SelfHostedShootExposure",
				Fn: flow.TaskFn(func(ctx context.Context) error {
					exposure.Values.Endpoints = spec.Endpoints
					if err := exposure.Restore(ctx, resources.ShootState); err != nil {
						return err
					}
					return exposure.Wait(ctx)
				}).RetryUntilTimeout(5*time.Second, 15*time.Minute),
				SkipIf:       deleting,
				Dependencies: flow.NewTaskIDs(saveShootState),
			})
			_ = g.Add(flow.Task{
				Name:         "Deleting SelfHostedShootExposure",
				Fn:           destroyAndRemove(exposure, extensionsv1alpha1.SelfHostedShootExposureResource, exposure.Values.Name),
				Dependencies: flow.NewTaskIDs(restoreExposure, cleanKubernetesResources).Insert(destroyDNSRecords),
			})
		}
	}

	if err := g.Compile().Run(ctx, flow.Opts{
		Log:              opts.Log,
		ProgressReporter: reporter,
	}); err != nil {
		return flow.Errors(err)
	}

	fmt.Fprint(opts.Out, `
The machines and the infrastructure of the self-hosted shoot cluster have been destroyed.
If --shoot-kubeconfig was set, the DNS records of the API server, the load balancer exposing the API server, and the
resources created by workloads in the cluster (load balancers of Services, volumes of PersistentVolumeClaims, etc.)
have been deleted as well. Otherwise, they are left behind and must be cleaned up manually.

You can delete the bootstrap cluster now.
`)

	return nil
}
