---
title: Gardener Admission Controller
description: Functions and list of handlers for the Gardener Admission Controller
---

## Overview

While the Gardener API server works with [admission plugins](./apiserver-admission-plugins.md) to validate and mutate resources belonging to Gardener related API groups, e.g. `core.gardener.cloud`, the same is needed for resources belonging to non-Gardener API groups as well, e.g. secrets in the `core` API group.
Therefore, the Gardener Admission Controller runs a http(s) server with the following handlers which serve as validating/mutating endpoints for [admission webhooks](https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/).
It is also used to serve http(s) handlers for authorization webhooks.

## Admission Webhook Handlers

This section describes the admission webhook handlers that are currently served.

### Audit Policy Validator

In `Shoot`s, it is possible to reference audit policy ConfigMaps that define the audit logging behavior for the kube-apiserver.
This validation handler validates that such audit policy configurations are valid and conform to the expected schema.

### Authentication Configuration Validator

In `Shoot`s, it is possible to reference [structured authentication configurations](https://kubernetes.io/blog/2024/04/25/structured-authentication-moves-to-beta).
This validation handler validates that such configurations are valid.

### Authorization Configuration Validator

In `Shoot`s, it is possible to reference [structured authorization configurations](https://kubernetes.io/blog/2024/04/26/multi-webhook-and-modular-authorization-made-much-easier).
This validation handler validates that such configurations are valid.

### Admission Plugin Secret Validator

In `Shoot`s, `AdmissionPlugin` can have reference to other files. This validation handler validates the referred admission plugin secret and ensures that the secret always contains the required data `kubeconfig`.

### Kubeconfig Secret Validator

[Malicious Kubeconfigs](https://github.com/kubernetes/kubectl/issues/697) applied by end users may cause a leakage of sensitive data.
This handler checks if the incoming request contains a Kubernetes secret with a `.data.kubeconfig` field and denies the request if the Kubeconfig structure violates Gardener's security standards.

### Namespace Validator

Namespaces are the backing entities of Gardener projects in which shoot cluster objects reside.
This validation handler protects active namespaces against premature deletion requests.
Therefore, it denies deletion requests if a namespace still contains shoot clusters or if it belongs to a non-deleting Gardener project (without `.metadata.deletionTimestamp`).

### Provider Secret Labels

`Secret`s and `InternalSecret`s referenced in `SecretBinding`s or `CredentialsBinding`s are automatically labeled with the corresponding provider types.
This mutating handler syncs provider labels (with prefix `provider.shoot.gardener.cloud/<type>=true`) on these resources to ensure they are properly tagged with the provider type(s) that reference them.
This helps with filtering (e.g., via label selectors in webhooks) and organizing credentials by their associated cloud providers.

### Resource Size Validator

Since users directly apply Kubernetes native objects to the Garden cluster, it also involves the risk of being vulnerable to DoS attacks because these resources are continuously watched and read by controllers.
One example is the creation of shoot resources with large annotation values (up to 256 kB per value), which can cause severe out-of-memory issues for the gardenlet component.
[Vertical autoscaling](https://github.com/kubernetes/autoscaler/tree/master/vertical-pod-autoscaler) can help to mitigate such situations, but we cannot expect to scale infinitely, and thus need means to block the attack itself.

The Resource Size Validator checks arbitrary incoming admission requests against a configured maximum size for the resource's group-version-kind combination. It denies the request if the object exceeds the quota.

> [!NOTE]
> The contents of `status` subresources and `metadata.managedFields` are not taken into account for the resource size calculation.

Example for Gardener Admission Controller configuration:

```yaml
server:
  resourceAdmissionConfiguration:
    limits:
    - apiGroups: ["core.gardener.cloud"]
      apiVersions: ["*"]
      resources: ["shoots"]
      size: 100k
    - apiGroups: ["core.gardener.cloud"]
      apiVersions: ["*"]
      resources: ["projects"]
      count: 200
    - apiGroups: [""]
      apiVersions: ["v1"]
      resources: ["secrets"]
      size: 100k
    unrestrictedSubjects:
    - kind: Group
      name: gardener.cloud:system:seeds
      apiGroup: rbac.authorization.k8s.io
 #  - kind: User
 #    name: admin
 #    apiGroup: rbac.authorization.k8s.io
 #  - kind: ServiceAccount
 #    name: "*"
 #    namespace: garden
 #    apiGroup: ""
    operationMode: block #log
```

With the configuration above, the Resource Size Validator denies requests for shoots with Gardener's core API group which exceed a size of 100 kB. The same is done for Kubernetes secrets.

As this feature is meant to protect the system from malicious requests sent by users, it is recommended to exclude trusted groups, users or service accounts from the size restriction via `resourceAdmissionConfiguration.unrestrictedSubjects`.
For example, the backing user for the gardenlet should always be capable of changing the shoot resource instead of being blocked due to size restrictions.
This is because the gardenlet itself occasionally changes the shoot specification, labels or annotations, and might violate the quota if the existing resource is already close to the quota boundary.
Also, operators are supposed to be trusted users and subjecting them to a size limitation can inhibit important operational tasks.
Wildcard ("*") in subject `name` is supported.

Size limitations depend on the individual Gardener setup and choosing the wrong values can affect the availability of your Gardener service.
`resourceAdmissionConfiguration.operationMode` allows to control if a violating request is actually denied (default) or only logged.
It's recommended to start with `log`, check the logs for exceeding requests, adjust the limits if necessary and finally switch to `block`.

In addition to that, it is also possible to restrict the number of **cluster-scoped** resources, using the `count` field, like in the example above.
This ensures that only a certain number of resources of the given type can exist in the cluster. 
Similar to restrictions, subjects configured under `unrestrictedSubjects` are exempt from this restriction.
The count restriction can also be used in combination with size restrictions.

### SeedRestriction

Please refer to [Scoped API Access for Gardenlets](../deployment/gardenlet_api_access.md) for more information.

### ShootRestriction

This handler restricts requests made by gardenlets running in self-hosted shoots.
It ensures that shoot gardenlets can only access resources that belong to their own shoot, preventing unauthorized access to other shoots' resources.

### ShootServiceAccounts

`ServiceAccount` names starting with `extension-shoot--` are reserved for extensions running on self-hosted shoots.
This handler ensures that only a self-hosted shoot gardenlet may create such `ServiceAccount`s or request tokens for them in project namespaces.
Any other caller receives a `403 Forbidden` response.

### UpdateRestriction

Gardener stores public data regarding shoot clusters, i.e. certificate authority bundles, OIDC discovery documents, etc.
This information can be used by third parties so that they establish trust to specific authorities, making the integrity of the stored data extremely important in a way that any unwanted modifications can be considered a security risk.
This handler protects `secrets` and `configmaps` against tampering.
It denies `CREATE`, `UPDATE` and `DELETE` requests if the resource is labeled with `gardener.cloud/update-restriction=true` and the request is not made by a `gardenlet`.

In addition, the following service accounts are allowed to perform certain operations:
- `system:serviceaccount:kube-system:generic-garbage-collector` is allowed to `DELETE` restricted resources.
- `system:serviceaccount:kube-system:gardener-internal` is allowed to `UPDATE` restricted resources.

### FinalizerRestriction

This handler restricts addition and removal of gardener finalizers (`gardener`, `gardener.cloud/reference-protection`) by regular user accounts for all gardener managed and related objects. The objects protected by this webhook are:
- from the kubernetes core API group:
  - secrets
  - configmaps
- from the `core.gardener.cloud` API group:
  - shoots
  - secretbindings
  - quotas
  - namespacedcloudprofiles
- from the `security.gardener.cloud` API group:
  - credentialsbindings
  - workloadidentities
- from the `operations.gardener.cloud` API group:
  - bastions
- from the `rbac.authorization.k8s.io` API group:
  - roles
  - rolebindings

Manually removing finalizers to delete resources can bring a cluster into a broken state that is hard to recover from.

> [!NOTE]
> The [`FinalizerRemoval`](apiserver-admission-plugins.md#finalizerremoval) gardener-apiserver admission plugin has a similar purpose but is inadequate for this task, as it only covers `*.gardener.cloud` resources.

### RoleBindingRestriction

This handler restricts `CREATE`, `UPDATE` and `DELETE` requests for `Role`s and `RoleBinding`s in project namespaces.
The `manage-members` verb on the `Project` is required to:
- add or remove human users or groups in `RoleBinding`s, including creating or deleting such `RoleBinding`s.
- create, delete, or change the rules of `Role`s which are bound to human users or groups.
- change lifecycle-relevant metadata (e.g. finalizers or owner references) of such `Role`s and `RoleBinding`s.

This prevents project `admin`s without the `uam` role from granting human users access to the project via RBAC.
`Role`s and `RoleBinding`s that only affect `ServiceAccount`s are not restricted.
The Kubernetes namespace controller and garbage collector are exempt for cleanup operations.

## Authorization Webhook Handlers

This section describes the authorization webhook handlers that are currently served.

### SeedAuthorization

Please refer to [Scoped API Access for Gardenlets](../deployment/gardenlet_api_access.md) for more information.

### ShootAuthorization

This handler authorizes requests from gardenlets running in self-hosted shoots.
It implements scoped API access for shoot gardenlets, ensuring they can only access resources related to their own shoot.
