## gardenadm destroy

Destroy the infrastructure of a Self-Hosted Shoot Cluster

### Synopsis

Destroy a Self-Hosted Shoot Cluster with managed infrastructure that was created with "gardenadm bootstrap".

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

See https://gardener.cloud/docs/gardener/deployment/gardenadm_destroy/ for details and limitations.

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
  -s, --shoot-kubeconfig string   Path to the kubeconfig file pointing to the running self-hosted shoot cluster (recommended). If set, gardenlet, cluster-autoscaler, and machine-controller-manager are stopped in the shoot cluster, and the current Shoot and ShootState are read from the shoot cluster instead of the config directory
```

### Options inherited from parent commands

```
      --log-format string   The format for the logs. Must be one of [json text] (default "text")
      --log-level string    The level/severity for the logs. Must be one of [debug info error] (default "info")
```

### SEE ALSO

* [gardenadm](gardenadm.md)	 - gardenadm bootstraps and manages self-hosted shoot clusters in the Gardener project.

