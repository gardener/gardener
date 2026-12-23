# Live Control Plane Migration

> [!IMPORTANT]
> Live control plane migration ([GEP-39](https://github.com/gardener/enhancements/tree/main/geps/0039-live-control-plane-migration)) is a work in progress. Only the trigger and its prerequisites are wired up today; the gardenlet-side flow and retry semantics will be added in follow-up work. This document is intentionally minimal and will be enhanced along the way.

Live control plane migration moves a highly-available `Shoot` control plane from a *Source Seed* to a *Destination Seed* without the API-server downtime of [control plane migration](./control_plane_migration.md).

## Feature Gate

Live control plane migration is guarded by the `LiveControlPlaneMigration` feature gate in `gardener-apiserver`. The gate is currently in **alpha** and disabled by default. See [Feature Gates in Gardener](../deployment/feature_gates.md).

## Prerequisites

The `Shoot` and the involved `Seed`s must satisfy the following:

- The `Shoot` has `spec.controlPlane.highAvailability` configured.
- The `Shoot` is not hibernated and is not waking up (`spec.hibernation.enabled` and `.status.isHibernated` are both `false`).
- The `Source Seed` and `Destination Seed` use the same cloud provider type.
- The `Source Seed` and `Destination Seed` report the same gardenlet version.
- The [inter-region](#inter-region-distance) distance between the `Source Seed` and `Destination Seed` does not exceed the configured threshold. If the seeds are in the same region, this check is skipped.

### Inter-region distance

The distance check compares the `.spec.provider.region` of the two `Seed`s against a scheduler region `ConfigMap` in the `garden` namespace, labelled `scheduling.gardener.cloud/purpose: region-config` and annotated with `scheduling.gardener.cloud/cloudprofiles`. The `ConfigMap` maps each source region to the distances to other regions; the distance is an operator-defined metric (for example, network latency in milliseconds) used to decide how far apart two seeds may be. The default threshold is `180` (i.e. a maximum distance of 180 in the units used by the `ConfigMap`) and can be overridden per `ConfigMap` via `migration.gardener.cloud/inter-region-distance-threshold`.

To allow migration between distant regions for a specific `Shoot`, set `migration.gardener.cloud/allow-distant-regions=true` on the `Shoot`.

## Triggering the Migration

Both of the following are required on the `Shoot` to trigger a live control plane migration:

1. The intent annotation:

    ```yaml
    metadata:
      annotations:
        migration.gardener.cloud/live-migrate: "true"
    ```

2. A change of `.spec.seedName` to the `Destination Seed` via the [`shoots/binding`](../concepts/scheduler.md#shootsbinding-subresource) subresource:

    ```bash
    NAMESPACE=my-namespace
    SHOOT_NAME=my-shoot
    DEST_SEED_NAME=destination-seed

    kubectl get --raw /apis/core.gardener.cloud/v1beta1/namespaces/${NAMESPACE}/shoots/${SHOOT_NAME} | jq -c '.spec.seedName = "'${DEST_SEED_NAME}'"' | kubectl replace --raw /apis/core.gardener.cloud/v1beta1/namespaces/${NAMESPACE}/shoots/${SHOOT_NAME}/binding -f - | jq -r '.spec.seedName'
    ```

## Aborting a Migration

If the temporary 5-member etcd cluster cannot form because the `Destination Seed` etcd members fail to join the cluster (typically due to a distant-region/latency issue), the migration can be aborted. The control plane then stays on the `Source Seed`.

To abort, set the following annotation on the `Shoot`:

```yaml
metadata:
  annotations:
    migration.gardener.cloud/abort-live-migrate: "true"
```

The operator only sets the annotation; they do **not** change `.spec.seedName`. The source and destination gardenlets then clean up the migration-specific resources on both seeds, revert `.spec.seedName` to the `Source Seed`, and the `Shoot` resumes normal reconciliation there.

### Preconditions

The `gardener-apiserver` only accepts the abort annotation if:

- the `LiveControlPlaneMigration` feature gate is enabled,
- a live migration is in progress, i.e. the `migration.gardener.cloud/live-migrate` annotation is set and `.spec.seedName` differs from `.status.seedName`,
- the `Shoot`'s last operation is in `Error` state, and
- the migration has not progressed past the `DestinationEtcdPeersJoined` step, i.e. neither that condition nor any later one under `.status.liveMigration.conditions` has status `True`.

These preconditions are only checked when the annotation is added. Once it is set, the abort is in progress and other updates to the `Shoot` are not blocked.

### After Setting the Annotation

#### The Abort Fails Because Destination etcd Members Have Already Joined

Even when `DestinationEtcdPeersJoined` failed, some of the `Destination Seed`'s etcd members may already have joined the source etcd cluster. Deleting the destination etcd would then leave them registered there. The gardenlet therefore does not clean up while the destination `etcd-main` `Etcd` resource lists any member in `.status.members` or has the `BootstrappedWithExistingCluster` condition set to `True`. In that case, the `Shoot`'s last operation reports that destination etcd members have already joined and must be removed manually.

To fix it:

1. Find the destination members with `etcdctl member list` against the source etcd cluster, and remove each of them with `etcdctl member remove <member-id>`.
2. Delete the `etcd-main` `Etcd` resource in the `Shoot`'s control plane namespace in the `Destination Seed`. etcd-druid keeps reporting the members in `.status.members` even after they were removed from the cluster, so the abort only continues once the resource is gone.

The abort then proceeds with the next reconciliation.

#### The Abort Succeeds, but Learner Members Remain in the Source etcd Cluster

A destination member can be added to the source etcd cluster as a learner without ever starting. The gardenlet cannot detect such a member, and the abort does not remove it.

To fix it, once the abort has completed, check the source etcd cluster and remove every destination member that is still listed:

```bash
etcdctl member list -w table              # remaining destination members show IS LEARNER = true
etcdctl member remove <member-id>
```

Afterwards, the source etcd cluster must only contain its own members.
