# Destroying Self-Hosted Shoot Clusters With `gardenadm destroy`

> [!CAUTION]
> The `gardenadm` tool is currently under development and considered highly experimental.
> Do not use it in production environments.
> Read more about it in [GEP-0028](https://github.com/gardener/enhancements/tree/main/geps/0028-self-hosted-shoot-clusters).

`gardenadm destroy` deletes a self-hosted shoot cluster with managed infrastructure, i.e., one that was created with `gardenadm bootstrap`.
It deletes the machines, the infrastructure (e.g., networks), the DNS records of the API server, and the load balancer exposing the API server in the cloud provider account.

Deleting the `Shoot` in the garden doesn't delete any of these resources, and `gardenadm reset` only resets the nodes.
For self-hosted shoot clusters with unmanaged infrastructure, there is nothing to destroy: use `gardenadm reset` on the nodes instead.

## Prerequisites

- **A bootstrap cluster**, e.g., a new [kind](https://kind.sigs.k8s.io/) cluster.
  Like `gardenadm bootstrap`, `gardenadm destroy` deploys the provider extensions and `machine-controller-manager` to it.
  It must not be a runtime cluster of `gardener-operator`, a seed cluster, or the self-hosted shoot cluster itself.
- **A config directory** with the manifests of the shoot: `Shoot`, `CloudProfile`, `Project`, the credentials, and the `ControllerRegistration`s and `ControllerDeployment`s of the extensions.
  - For a shoot that is connected to a garden (`gardenadm connect`), `gardenadm discover existing --name <shoot> --namespace <namespace>` downloads them.
  - Otherwise, use the manifests that were used for `gardenadm bootstrap`.
- **The kubeconfig of the running shoot cluster** (recommended, see below).

## Usage

```shell
gardenadm destroy \
  --kubeconfig <bootstrap-cluster-kubeconfig> \
  --config-dir <manifests> \
  --shoot-kubeconfig <shoot-kubeconfig>
```

For trying it out with the local setup, see [Deploying Self-Hosted Shoot Clusters Locally](getting_started_locally_with_gardenadm.md#destroying-the-self-hosted-shoot-cluster).

## How It Works

`gardenadm destroy` works like the reverse of `gardenadm bootstrap`:

1. With `--shoot-kubeconfig`, it prepares the running shoot cluster:
   1. It scales down `gardenlet`, `cluster-autoscaler`, and `machine-controller-manager` in the `kube-system` namespace, so that they don't create or change machines anymore.
      `gardenlet` (deployed by `gardenadm connect`) is stopped first, as its reconciliation would start `machine-controller-manager` again.
   2. It reads the current `Shoot` from the `Cluster` resource of the shoot cluster.
      The `Shoot` in the config directory is outdated as soon as the shoot cluster has been changed after `gardenadm bootstrap` (e.g., Kubernetes or machine image versions, credentials rotation, additional worker pools).
   3. It computes the current `ShootState`, which includes the specs of the `DNSRecord`s and the `SelfHostedShootExposure` that are required for restoring them.
2. It deploys `gardener-resource-manager` and the extensions for the `Infrastructure`, `OperatingSystemConfig`, `Worker`, `DNSRecord`, and `SelfHostedShootExposure` resources to the bootstrap cluster.
3. It stores the `ShootState` in the bootstrap cluster (see [Re-Running `gardenadm destroy`](#re-running-gardenadm-destroy)).
4. It restores the `Infrastructure`, the `Worker` with the machines of all worker pools, the `DNSRecord`s, and the `SelfHostedShootExposure` in the bootstrap cluster, using the restore mechanism of the [control plane migration](../extensions/migration.md).
5. With `--shoot-kubeconfig`, it [cleans up the shoot cluster](#cleaning-up-the-shoot-cluster) while its control plane is still running (in parallel to steps 2 to 4).
6. It [checks the `MachineClass`es](#checking-the-machineclasses) of the restored machines and deploys `machine-controller-manager` to the bootstrap cluster.
7. It deletes the `DNSRecord`s and the `SelfHostedShootExposure`, then the `Worker`, so that `machine-controller-manager` deletes all machines, and finally the `Infrastructure`.

`machine-controller-manager` runs without a target cluster in the bootstrap cluster (like in `gardenadm bootstrap`), so the machines are deleted without draining the nodes.

### Cleaning Up the Shoot Cluster

Like the deletion of a hosted shoot cluster, `gardenadm destroy` deletes webhooks, CRDs, `APIService`s, and workload resources (e.g., `Service`s, `PersistentVolumeClaim`s, `Deployment`s, and `Pod`s) in the shoot cluster before deleting the machines.
This way, the cloud provider resources created for them (e.g., load balancers of `Service`s and volumes of `PersistentVolumeClaim`s) are deleted by the control plane components still running on the machines.

In contrast to hosted shoot clusters, the control plane of a self-hosted shoot cluster runs in the shoot cluster itself, and not all of its components are protected by the labels that exclude resources from the cleanup.
Hence, the cleanup skips

- resources in the `kube-system` and `garden` namespaces and in the extension namespaces (`gardener.cloud/role=extension`),
- webhooks and `APIService`s served from these namespaces, and
- CRDs labeled with `gardener.cloud/deletion-protected=true` (e.g., the extension, machine, and etcd CRDs).

The cleanup of workloads is best-effort: if you deployed workloads to the skipped namespaces, delete them yourself before running `gardenadm destroy`.
The shoot annotation `shoot.gardener.cloud/skip-cleanup` is respected like for hosted shoot clusters.

### Checking the `MachineClass`es

Before `machine-controller-manager` is deployed, `gardenadm destroy` verifies that each restored `MachineDeployment` references a `MachineClass` that its machines in the `ShootState` use, and that all `MachineDeployment`s with machines have been restored.
Otherwise, `machine-controller-manager` would replace the machines with new ones before deleting them, or wouldn't delete them at all.
This happens if the `Shoot` used by `gardenadm destroy` doesn't match the running shoot cluster, e.g., when it was taken from an outdated config directory.
In this case, `gardenadm destroy` fails without creating or deleting any machine.

### Re-Running `gardenadm destroy`

Before restoring anything, `gardenadm destroy` stores the `ShootState` in the secret `shootstate-gardenadm-destroy` in the shoot's namespace of the bootstrap cluster.
The stored `ShootState` contains what still needs to be destroyed: each resource is removed from it once it has been deleted (for the `Worker` including the machine state).
When the command is run again with the same bootstrap cluster, e.g., after a failure, it continues with the stored `ShootState` and reads the `Shoot` from the `Cluster` resource in the bootstrap cluster:

- It doesn't restore resources that have already been deleted.
- It only deletes (and doesn't restore) resources whose deletion has already been started.
- It doesn't access the shoot cluster anymore once its machines have been deleted.

Delete the bootstrap cluster only after `gardenadm destroy` has finished successfully.

## Without `--shoot-kubeconfig`

If the shoot cluster is not reachable anymore, `gardenadm destroy` can also be run without `--shoot-kubeconfig`.
In this case:

- The `ShootState` is read from the config directory.
  The `ShootState` that `gardenadm bootstrap` copies to the control plane machines is outdated as soon as the shoot cluster has changed its machines (e.g., created the machines of other worker pools).
  Machines that are missing in the `ShootState` are not deleted.
- The shoot cluster must not be running anymore, or at least its `gardenlet`, `cluster-autoscaler`, and `machine-controller-manager` must be stopped.
  Otherwise, they recreate the machines that are deleted by `gardenadm destroy`.
- The shoot cluster is not cleaned up, so the resources created by workloads (e.g., load balancers of `Service`s and volumes of `PersistentVolumeClaim`s) are left behind.
- The DNS records of the API server and the load balancer exposing the API server are left behind, as the `ShootState` in the config directory doesn't contain them.

## Limitations

- Running `gardenadm destroy` with a new bootstrap cluster after a previous run has already deleted machines or parts of the infrastructure might create them again, because the `ShootState` stored by the previous run is lost and the resources are restored from the original `ShootState` before they are deleted.
- Without `--shoot-kubeconfig`, see the limitations [above](#without---shoot-kubeconfig).
