---
title: APIServer Admission Plugins
description: A list of all gardener managed admission plugins together with their responsibilities
---

## Overview

Similar to the kube-apiserver, the gardener-apiserver comes with a few in-tree managed admission plugins.
If you want to get an overview of the what and why of admission plugins then [this document](https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/) might be a good start.

This document lists all existing admission plugins with a short explanation of what it is responsible for.

## Admission Plugins and `gardenadm`

`gardenadm init` runs a subset of the `gardener-apiserver` admission chain in-process before executing its bootstrap flow (see `pkg/gardenadm/admission/`).
This ensures the `Shoot` read from the config directory is mutated and validated exactly as it would be by the real `gardener-apiserver`.

**Which plugins run:** Only plugins that are enabled by default (`DefaultOnPlugins` in `plugin/pkg/plugins.go`) and not listed in `GardenadmSkipPlugins` are executed.
`GardenadmSkipPlugins` excludes plugins that are inapplicable in the offline `gardenadm` context: non-`Shoot` plugins, `DELETE`-only plugins, webhook plugins, and plugins requiring infrastructure that does not exist during bootstrap (namespace lifecycle, RBAC, resource quotas).

**When adding or changing a plugin, check the following:**

- **New default-on plugin** — it will be picked up by `gardenadm` automatically.
  Verify that running the plugin offline (fake client, no real API server, `CREATE`-only) is safe.
  If it is not applicable in the `gardenadm` context, add it to `GardenadmSkipPlugins` with a comment explaining why.
- **New non-default plugin** — no action needed; `gardenadm` only runs default-on plugins.
- **Plugin changed from non-default to default-on** — treat it as a new default-on plugin (see above).
- **Plugin produces a non-reproducible mutation** — add it to `GardenadmSkipPlugins`.
  `gardenadm init` runs the admission chain in-memory only; nothing is written back to the config directory.
  `gardenadm connect` later registers the unmodified on-disk `Shoot` in the garden cluster, where the real `gardener-apiserver` re-runs the same admission chain on it.
  A mutation is therefore safe as long as the real `gardener-apiserver` re-derives the identical result from the on-disk manifest (e.g. `kubeReserved` defaulting by `ShootResourceReservation` — deterministic, so `gardenadm init` and the gardenlet compute the same worker pool hash and no Node is rolled).
  It is _not_ safe if the mutation depends on state that is unavailable or different at `gardenadm connect` time (transient in-memory data, randomness, ordering), because then what `gardenadm init` deployed to the Nodes diverges from what the gardenlet later reconciles.

<!-- Keep the list of admission plugins in (case-sensitive) lexicographical order. -->

## `BackupBucketValidator`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `BackupBuckets`s.
When the backup bucket is using `WorkloadIdentity` as backup credentials, the plugin ensures the backup bucket and the workload identity have the same provider type, i.e. `backupBucket.spec.provider.type` and `workloadIdentity.spec.targetSystem.type` have the same value.

## `BastionMutator`

**Type**: Mutating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `Bastion`s.

It mutates the `Bastion` in the following way:
- it sets`.spec.seedName` to the `Shoot` `.spec.seedName`.
- it sets `.spec.providerType` to the `Shoot` `.spec.provider.type`.
- it sets the `gardener.cloud/created-by=<username>` annotation for `CREATE` operations.
- it adds an owner reference to the `Shoot` to ensure the `Bastion` is deleted when the `Shoot` is deleted.

## `BastionValidator`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `Bastion`s.

It validates that the `Shoot` referenced in the `Bastion`:
- is not in deletion.
- is assigned to a `Seed`.
- does not disable SSH access for the worker Nodes.

If set, it validates the `Bastion` `.spec.machine` override against the `Shoot`'s `CloudProfile`.

## `ControllerRegistrationResources`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `ControllerRegistration`s.
It validates that there exists only one `ControllerRegistration` in the system that is primarily responsible for a given kind/type resource combination.
This prevents misconfiguration by the Gardener administrator/operator.

## `CustomVerbAuthorizer`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `Project`s, `NamespacedCloudProfile`s, and `Shoot`s.

For `Project`s it validates whether the user is bound to an RBAC role with the `modify-spec-tolerations-whitelist` verb in case the user tries to change the `.spec.tolerations.whitelist` field of the respective `Project` resource.
Usually, regular project members are not bound to this custom verb, allowing the Gardener administrator to manage certain toleration whitelists on `Project` basis.

For `NamespacedCloudProfile`s, the modification of specific fields also require the user to be bound to an RBAC role with custom verbs.
Please see [this document](../usage/project/namespaced-cloud-profiles.md#field-modification-restrictions) for more information.

For `Shoot`s, the `mark-self-hosted` verb is required to set the `spec.provider.workers[].controlPlane` field (which marks a `Shoot` as "self-hosted shoot").
The custom `force-restore` verb on `shoots` is required to request [same-Seed control plane recovery](../operations/disaster_recovery_seed.md), independently of permission to change the Seed assignment through `shoots/binding`.
For example, an operator role can grant this permission with the following rule, in addition to the permissions needed to update the Shoot:

```yaml
apiGroups: [core.gardener.cloud]
resources: [shoots]
verbs: [force-restore]
```

Status updates, annotation removal, ongoing restoration with unchanged spec, and deletion cleanup do not require this additional permission.

## `DeletionConfirmation`

**Type**: Validating and Mutating. **Enabled by default**: Yes.

This admission controller reacts on `DELETE` operations for `Project`s, `Shoot`s, and `ShootState`s.
It validates that the respective resource is annotated with a deletion confirmation annotation, namely `confirmation.gardener.cloud/deletion=true`.
Only if this annotation is present it allows the `DELETE` operation to pass.
This prevents users from accidental/undesired deletions.
In addition, it applies the "four-eyes principle for deletion" concept if the `Project` is configured accordingly.
Find all information about it [in this document](../usage/project/projects.md#four-eyes-principle-for-resource-deletion).

Furthermore, this admission controller reacts on `CREATE` or `UPDATE` operations for `Shoot`s.
It makes sure that the `deletion.gardener.cloud/confirmed-by` annotation is properly maintained in case the `Shoot` deletion is confirmed with above mentioned annotation.

## `ExtensionLabels`

**Type**: Mutating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `BackupBucket`s, `BackupEntry`s, `CloudProfile`s, `NamespacedCloudProfile`s, `Seed`s, `SecretBinding`s, `CredentialsBinding`s, `WorkloadIdentity`s and `Shoot`s. For all the various extension types in the specifications of these objects, it adds a corresponding label in the resource. This would allow extension admission webhooks to filter out the resources they are responsible for and ignore all others. This label is of the form `<extension-type>.extensions.gardener.cloud/<extension-name> : "true"`. For example, an extension label for provider extension type `aws`, looks like `provider.extensions.gardener.cloud/aws : "true"`.

## `ExtensionValidator`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `BackupEntry`s, `BackupBucket`s, `Seed`s, and `Shoot`s.
For all the various extension types in the specifications of these objects, it validates whether there exists a `ControllerRegistration` in the system that is primarily responsible for the stated extension type(s).
This prevents misconfigurations that would otherwise allow users to create such resources with extension types that don't exist in the cluster, effectively leading to failing reconciliation loops.

## `FinalizerRemoval`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `UPDATE` operations for `CredentialsBinding`s, `SecretBinding`s, `Shoot`s.
It ensures that the finalizers of these resources are not removed by users, as long as the affected resource is still in use.
For `CredentialsBinding`s and `SecretBinding`s this means, that the `gardener` finalizer can only be removed if the binding is not referenced by any `Shoot`.
In case of `Shoot`s, the `gardener` finalizer can only be removed if the last operation of the `Shoot` indicates a successful deletion.

## `ManagedSeed`

**Type**: Validating and Mutating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `ManagedSeeds`s.
It validates certain configuration values in the specification against the referred `Shoot`, for example Seed provider, network ranges, DNS domain, etc.
Similar to `ShootValidator`, it performs validations that cannot be handled by the static API validation due to their dynamic nature.
Additionally, it performs certain defaulting tasks, making sure that configuration values that are not specified are defaulted to the values of the referred `Shoot`, for example Seed provider, network ranges, DNS domain, etc.

## `ManagedSeedShoot`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `DELETE` operations for `ManagedSeed`s.
It rejects the deletion if there are `Shoot`s that are scheduled onto the `Seed` that is registered by the `ManagedSeed`.

## `MutatingAdmissionPolicy`

**Type**: Mutating. **Enabled by default**: No.

This admission controller is defined in the generic API server library (`k8s.io/apiserver`). See the [Mutating Admission Policy page](https://kubernetes.io/docs/reference/access-authn-authz/mutating-admission-policy).

## `MutatingAdmissionWebhook`

**Type**: Mutating. **Enabled by default**: Yes.

This admission controller is defined in the generic API server library (`k8s.io/apiserver`). See the [MutatingAdmissionWebhook section](https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/#mutatingadmissionwebhook).

## `NamespaceLifecycle`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller is defined in the generic API server library (`k8s.io/apiserver`). See the [NamespaceLifecycle section](https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/#namespacelifecycle).

## `NamespacedCloudProfileValidator`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `NamespacedCloudProfile`s.
It primarily validates if the referenced parent `CloudProfile` exists in the system.

## `ProjectMutator`

**Type**: Mutating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `Project`s.

When the project specification is initialized during creation:
- `.spec.createdBy` is set to the user creating the project.
- `.spec.owner` defaults to the value of `.spec.createdBy` if it is not specified.

During subsequent updates, it ensures that the project owner is included in the `.spec.members` list.

## `ResourceQuota`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller is defined in the generic API server library (`k8s.io/apiserver`). See the [ResourceQuota section](https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/#resourcequota).

This admission controller enables [object count ResourceQuotas](https://kubernetes.io/docs/concepts/policy/resource-quotas/#object-count-quota) for Gardener resources, e.g. `Shoots`, `SecretBindings`, `Projects`, etc.
> :warning: In addition to this admission plugin, the [ResourceQuota controller](https://github.com/kubernetes/kubernetes/blob/release-1.2/docs/design/admission_control_resource_quota.md#resource-quota-controller) must be enabled for the Kube-Controller-Manager of your Garden cluster.

## `ResourceReferenceManager`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `CloudProfile`s, `Project`s, `SecretBinding`s, `Seed`s, and `Shoot`s.
Generally, it checks whether referred resources stated in the specifications of these objects exist in the system (e.g., if a referenced `Secret` exists).

However, it also has some special behaviours for certain resources:
* `CloudProfile`s: It rejects removing Kubernetes or machine image versions if there is at least one `Shoot` that refers to them.

## `SeedMutator`

**Type**: Mutating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `Seed`s.
It maintains the `name.seed.gardener.cloud/<name>` labels for it.
More specifically, it adds the `name.seed.gardener.cloud/<name>=true` label where `<name>` is
- the name of the `Seed` resource (a `Seed` named `foo` will get label `name.seed.gardener.cloud/foo=true`).
- the name of the parent `Seed` resource in case it is a `ManagedSeed` (a `Seed` named `foo` that is created by a `ManagedSeed` which references a `Shoot` running a `Seed` called `bar` will get label `name.seed.gardener.cloud/bar=true`).

## `SeedValidator`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE`, `UPDATE`, and `DELETE` operations for `Seed`s.
Rejects the deletion if `Shoot`(s) reference the seed cluster.
While the seed is still used by `Shoot`(s), the plugin disallows removal of entries from the `seed.spec.provider.zones` field.
When the seed is using `WorkloadIdentity` as backup credentials, the plugin ensures the seed backup and the workload identity have the same provider type, i.e. `seed.spec.backup.provider` and `workloadIdentity.spec.targetSystem.type` have the same value.

## `ShootDNS`

**Type**: Validating and Mutating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `Shoot`s.
It tries to assign a default domain to the `Shoot`.
It also validates the DNS configuration (`.spec.dns`) for shoots.

## `ShootDNSRewriting`

**Type**: Mutating. **Enabled by default**: No.

This admission controller reacts on `CREATE` operations for `Shoot`s.
If enabled, it adds a set of common suffixes configured in its admission plugin configuration to the `Shoot` (`spec.systemComponents.coreDNS.rewriting.commonSuffixes`) (for more information, see [DNS Search Path Optimization](../usage/networking/dns-search-path-optimization.md)).
Already existing `Shoot`s will not be affected by this admission plugin.

## `ShootExposureClass`

**Type**: Mutating. **Enabled by default**: Yes.

This admission controller reacts on `Create` operations for `Shoot`s.
It mutates `Shoot` resources which have an `ExposureClass` referenced by merging both their `shootSelectors` and/or `tolerations` into the `Shoot` resource.

## `ShootManagedSeed`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `UPDATE` and `DELETE` operations for `Shoot`s.
It validates certain configuration values in the specification that are specific to `ManagedSeed`s (e.g. the Shoot VPA has to be enabled).
It rejects the deletion if the `Shoot` is referred to by a `ManagedSeed`.

## `ShootMutator`

**Type**: Mutating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `Shoot`s.

It mutates the `Shoot` in the following way:
- It sets the `gardener.cloud/created-by=<username>` annotation for newly created `Shoot` resources.
- It defaults Shoot `.spec.networking.pods` and `.spec.networking.services` fields in case they are not provided and the Seed specifies the `.spec.networks.shootDefaults` field.
- It defaults the Shoot Kubernetes version (`.spec.kubernetes.version` and `.spec.provider.workers[].kubernetes.version`).
- It defaults the Shoot machine image version (`.spec.provider.workers[].machine.image.{name,version}`).
- It defaults the Shoot SSH access to the worker nodes (`.spec.provider.workersSettings.sshAccess.enabled`) based on the Shoot Kubernetes version. For more information, see [Shoot Worker Nodes Settings](../usage/shoot/shoot_workers_settings.md#ssh-access).
- It maintains annotations used for Shoot lifecycle operations such as `shoot.gardener.cloud/tasks` and `maintenance.shoot.gardener.cloud/needs-retry-operation`.

## `ShootNodeLocalDNSEnabledByDefault`

**Type**: Mutating. **Enabled by default**: No.

This admission controller reacts on `CREATE` operations for `Shoot`s.
If enabled, it will enable node local dns within the shoot cluster (for more information, see [NodeLocalDNS Configuration](../usage/networking/node-local-dns.md)) by setting `spec.systemComponents.nodeLocalDNS.enabled=true` for newly created Shoots.
Already existing Shoots and new Shoots that explicitly disable node local dns (`spec.systemComponents.nodeLocalDNS.enabled=false`)
will not be affected by this admission plugin.

## `ShootQuotaValidator`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `Shoot`s.
It validates the resource consumption declared in the specification against applicable `Quota` resources.
Only if the applicable `Quota` resources admit the configured resources in the `Shoot` then it allows the request.
Applicable `Quota`s are referred in the `SecretBinding` that is used by the `Shoot`.

## `ShootResourceReservation`

**Type**: Mutating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `Shoot`s.
It injects the `Kubernetes.Kubelet.KubeReserved` setting for kubelet either as global setting for a shoot or on a per worker pool basis.
If the admission configuration (see [this example](../../example/20-admissionconfig.yaml)) for the `ShootResourceReservation` plugin contains `useGKEFormula: false` (the default), then it sets a static default resource reservation for the shoot.

If `useGKEFormula: true` is set, then the plugin injects resource reservations based on the machine type similar to GKE's [formula for resource reservation](https://cloud.google.com/kubernetes-engine/docs/concepts/plan-node-sizes#resource_reservations) into each worker pool.
Already existing resource reservations are not modified; this also means that resource reservations are not automatically updated if the machine type for a worker pool is changed.
If a shoot contains global resource reservations, then no per worker pool resource reservations are injected.

By default, `useGKEFormula: true` applies to all Shoots.
Operators can provide an optional label selector via the `selector` field to limit which Shoots get worker specific resource reservations injected.

## `ShootTolerationRestriction`

**Type**: Validating and Mutating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` and `UPDATE` operations for `Shoot`s.
It validates the `.spec.tolerations` used in `Shoot`s against the whitelist of its `Project`, or against the whitelist configured in the admission controller's configuration, respectively.
Additionally, it defaults the `.spec.tolerations` in `Shoot`s with those configured in its `Project`, and those configured in the admission controller's configuration, respectively.

## `ShootVPAEnabledByDefault`

**Type**: Mutating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE` operations for `Shoot`s.
If enabled, it will enable the managed `VerticalPodAutoscaler` components (for more information, see [Vertical Pod Auto-Scaling](../usage/autoscaling/shoot_autoscaling.md#vertical-pod-auto-scaling))
by setting `spec.kubernetes.verticalPodAutoscaler.enabled=true` for newly created Shoots.
Already existing Shoots and new Shoots that explicitly disable VPA (`spec.kubernetes.verticalPodAutoscaler.enabled=false`)
will not be affected by this admission plugin.

## `ShootValidator`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller reacts on `CREATE`, `UPDATE` and `DELETE` operations for `Shoot`s.
It validates certain configurations in the specification against the referred `CloudProfile` (e.g., machine images, machine types, used Kubernetes version, ...).
Generally, it performs validations that cannot be handled by the static API validation due to their dynamic nature (e.g., when something needs to be checked against referred resources).

## `ValidatingAdmissionPolicy`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller is defined in the generic API server library (`k8s.io/apiserver`). See the [ValidatingAdmissionPolicy section](https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/#validatingadmissionpolicy).

## `ValidatingAdmissionWebhook`

**Type**: Validating. **Enabled by default**: Yes.

This admission controller is defined in the generic API server library (`k8s.io/apiserver`). See the [ValidatingAdmissionWebhook section](https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/#validatingadmissionwebhook).
