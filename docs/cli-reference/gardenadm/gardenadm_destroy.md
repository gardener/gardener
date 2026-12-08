## gardenadm destroy

Destroy the infrastructure of a Self-Hosted Shoot Cluster

### Synopsis

Destroy the infrastructure of a Self-Hosted Shoot Cluster (machines, networks, etc.) that was created with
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
  infrastructure might create them again, because they are restored from the ShootState before they are deleted.

```
gardenadm destroy [flags]
```

### Examples

```
# Destroy the infrastructure, computing the current ShootState from the self-hosted shoot cluster (recommended)
gardenadm destroy --config-dir /path/to/manifests --shoot-kubeconfig /path/to/shoot-kubeconfig

# Destroy the infrastructure, with the ShootState in the config directory
gardenadm destroy --config-dir /path/to/manifests
```

### Options

```
  -d, --config-dir string         Path to a directory containing the Gardener configuration files for the init command, i.e., files containing resources like CloudProfile, Shoot, etc. The files must be in YAML/JSON and have .{yaml,yml,json} file extensions to be considered.
  -h, --help[=true|false]         help for destroy
  -k, --kubeconfig string         Path to the kubeconfig file pointing to the bootstrap cluster
  -s, --shoot-kubeconfig string   Path to the kubeconfig file pointing to the self-hosted shoot cluster (recommended). If set, cluster-autoscaler and machine-controller-manager are stopped in the shoot cluster, the current ShootState is computed from the shoot cluster instead of being read from the config directory
```

### Options inherited from parent commands

```
      --log-format string   The format for the logs. Must be one of [json text] (default "text")
      --log-level string    The level/severity for the logs. Must be one of [debug info error] (default "info")
```

### SEE ALSO

* [gardenadm](gardenadm.md)	 - gardenadm bootstraps and manages self-hosted shoot clusters in the Gardener project.

