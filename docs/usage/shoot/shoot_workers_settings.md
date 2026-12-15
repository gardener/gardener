---
title: Shoot Worker Nodes Settings
description: Configuring SSH Access and sysctls through '.spec.provider.workersSettings`
---

# Shoot Worker Nodes Settings

Users can configure settings affecting all worker nodes via `.spec.provider.workersSettings` in the `Shoot` resource.

## SSH Access

`SSHAccess` indicates whether the `sshd.service` should be running on the worker nodes. This is ensured by a systemd service called `sshd-ensurer.service` which runs every 15 seconds on each worker node. When set to `true`, the systemd service ensures that the `sshd.service` is unmasked, enabled and running. If it is set to `false`, the systemd service ensures that `sshd.service` is disabled, masked and stopped. This also terminates all established SSH connections on the host. In addition, when this value is set to `false`, existing `Bastion` resources are deleted during `Shoot` reconciliation and new ones are prevented from being created, SSH keypairs are not created/rotated, SSH keypair secrets are deleted from the Garden cluster, and the `gardener-user.service` is not deployed to the worker nodes.

`sshAccess.enabled` is defaulted by the [`ShootMutator`](../../concepts/apiserver-admission-plugins.md#shootmutator) admission plugin when it is not set, depending on the Kubernetes version of the `Shoot`: for Kubernetes version `< 1.38` it defaults to `true`, while for Kubernetes version `>= 1.38` it defaults to `false` (SSH access to the worker nodes is disabled by default). Self-hosted `Shoot`s with managed infrastructure are an exception: `sshAccess.enabled` always defaults to `true` for them because `gardenadm bootstrap` requires SSH access to the control plane machines. Existing `Shoot`s keep their current value when they are upgraded to Kubernetes `1.38`. However, if `sshAccess` is omitted in a full update of the `Shoot` (e.g., `kubectl replace`), it is defaulted again based on the current Kubernetes version. Regardless of the Kubernetes version, you can always opt in or out explicitly by setting `sshAccess.enabled`.

> [!TIP]
> If you do not need SSH access to the worker nodes, it is recommended to explicitly set `sshAccess.enabled` to `false`, regardless of the Kubernetes version of the `Shoot`, as this is the more secure option.

### Example Usage in a `Shoot`

```yaml
spec:
  provider:
    workersSettings:
      sshAccess:
        enabled: false
```

## Sysctls

`sysctls` is a map of kernel settings that is applied to all worker pools, so the same settings do not have to be repeated in every `.spec.provider.workers[].sysctls` entry.

A worker pool can still define its own non-empty `.spec.provider.workers[].sysctls`. If it does, the per-pool value **fully overrides** the global one for that pool — the two maps are **not merged**. Worker pools that do not set their own `sysctls` inherit the global value by default.

To opt out of the global sysctls, set `.spec.provider.workers[].inheritWorkerSettingsSysctls` to `false`. The pool will then use only its own `sysctls`, if any. This flag defaults to `true`. Setting `sysctls: {}` alone does not opt out; an empty map is treated the same as an unset one. Gardener's built-in sysctl settings still apply.

Setting `inheritWorkerSettingsSysctls` to `false` has no effect if the pool defines its own non-empty `sysctls` or if `.spec.provider.workersSettings.sysctls` is not set. Such a Shoot is still accepted, but the API server returns a warning.

### Example Usage in a `Shoot`

```yaml
spec:
  provider:
    workersSettings:
      sysctls:
        net.ipv4.tcp_wmem: "4096 131072 16777216"
        net.ipv4.tcp_rmem: "4096 131072 16777216"
    workers:
    - name: pool-with-override
      # This pool ignores the global sysctls above and uses only these.
      sysctls:
        vm.swappiness: "10"
    - name: pool-inheriting-global
      # This pool has no sysctls of its own and inherits the global settings.
    - name: pool-without-global-sysctls
      # This pool uses no custom sysctls.
      inheritWorkerSettingsSysctls: false
```
