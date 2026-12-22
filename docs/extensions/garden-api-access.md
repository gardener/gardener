---
title: Access to the Garden Cluster for Extensions
---

# Access to the Garden Cluster for Extensions

Gardener offers different means to provide or equip registered extensions with a kubeconfig which may be used to connect to the garden cluster.

## Admission Controllers

For extensions with an admission controller deployment, `gardener-operator` injects a token-based kubeconfig as a volume and volume mount.
The token is valid for `12h`, automatically renewed, and associated with a dedicated `ServiceAccount` in the garden cluster.
The path to this kubeconfig is revealed under the `GARDEN_KUBECONFIG` environment variable, also added to the pod spec(s).

## Extensions on the Garden Runtime Cluster

Extensions that are deployed to the garden runtime cluster via `gardener-operator` (i.e., by setting `.spec.deployment.extension.runtimeClusterValues` in the [`Extension` resource](../concepts/operator.md#extension-deployment)) can request `gardener-operator` to inject a kubeconfig and a token for the (virtual) garden cluster.

In order to do so, `.spec.deployment.extension.injectGardenKubeconfigInRuntimeCluster` must be set to `true` in the `Extension` resource.
By default, the Kubeconfig is injected into all workload resources (`Deployment`, `StatefulSet`, etc.) owned by the extension.
An individual opt-out for a workload resource is possible by labeling it with `extensions.gardener.cloud/inject-garden-kubeconfig=false`.

When enabled, `gardener-operator` injects `volume`, `volumeMounts`, and environment variables into all containers in all objects in the `apps` and `batch` API groups — the same way `gardenlet` does it for `ControllerInstallation`s on seed clusters (see [below](#using-gardenlet-managed-garden-access)).
The environment variable `GARDEN_KUBECONFIG` points to a projected kubeconfig volume that combines a static kubeconfig skeleton (pointing at the `virtual-garden-kube-apiserver`) with a short-lived token (valid for `12h`) from a dedicated `ServiceAccount` in the virtual garden cluster.
The token is automatically renewed by the operator's [`TokenRequestor` controller](../concepts/operator.md#tokenrequestor-controller).

> [!IMPORTANT]
> If the virtual garden API server is not yet reachable when the extension is first reconciled, the injection is skipped, and the extension reconciliation runs a second time after the garden cluster has been reconciled successfully.

## Extensions on `Seed` Clusters

Extensions that are installed on seed clusters via a `ControllerInstallation` can request `gardenlet` to inject a kubeconfig and a token for the garden cluster.

In order to do so, `injectGardenKubeconfig` must be set to `true` in the referenced `ControllerDeployment`.
By default, the Kubeconfig is injected into all workload resources (`Deployment`, `StatefulSet`, etc.) owned by the extension.
An individual opt-out for a workload resource is possible by labeling it with `extensions.gardener.cloud/inject-garden-kubeconfig=false`.

When enabled, extensions can then simply read the kubeconfig file specified by the `GARDEN_KUBECONFIG` environment variable to create a garden cluster client.
With this, they use a short-lived token (valid for `12h`) associated with a dedicated `ServiceAccount` in the `seed-<seed-name>` namespace to securely access the garden cluster.
The used `ServiceAccounts` are granted permissions in the garden cluster similar to gardenlet clients.

### Background

Historically, `gardenlet` has been the only component running in the seed cluster that has access to both the seed cluster and the garden cluster.
Accordingly, extensions running on the seed cluster didn't have access to the garden cluster.

Starting from Gardener [`v1.74.0`](https://github.com/gardener/gardener/releases/v1.74.0), there is a new mechanism for components running on seed clusters to get access to the garden cluster.
For this, `gardenlet` runs an instance of the `TokenRequestor` for [`ServiceAccount`s](../concepts/gardenlet.md#tokenrequestor-controller-for-serviceaccounts) or [`WorkloadIdentity`s](../concepts/gardenlet.md#tokenrequestor-controller-for-workloadidentitys) for requesting tokens that can be used to communicate with the garden cluster.

### Using Gardenlet-Managed Garden Access

By default, extensions are equipped with secure access to the garden cluster using a dedicated `ServiceAccount` without requiring any additional action.
They can simply read the file specified by the `GARDEN_KUBECONFIG` and construct a garden client with it.

When installing a [`ControllerInstallation`](registration.md#deploying-extension-controllers), gardenlet creates two secrets in the installation's namespace: a generic garden kubeconfig (`generic-garden-kubeconfig-<hash>`) and a garden access secret (`garden-access-extension`).
Note that the `ServiceAccount` created based on this access secret will be created in the respective `seed-*` namespace in the garden cluster and labelled with `controllerregistration.core.gardener.cloud/name=<name>`.

Additionally, gardenlet injects `volume`, `volumeMounts`, and environment variables into all (init) containers in all objects in the `apps` and `batch` API groups:

- `GARDEN_KUBECONFIG`: points to the path where the generic garden kubeconfig is mounted.
- `SEED_NAME`: set to the name of the `Seed` where the extension is installed.
  This is useful for restricting watches in the garden cluster to relevant objects.
- `SHOOT_NAME`: set to the name of the self-hosted `Shoot` when the extension is installed in a [self-hosted shoot cluster](https://github.com/gardener/enhancements/tree/main/geps/0028-self-hosted-shoot-clusters).
  Only injected when the `ControllerInstallation` references `.spec.shootRef`.
- `SHOOT_NAMESPACE`: set to the namespace of the self-hosted `Shoot`.
  Only injected alongside `SHOOT_NAME`.

If an object already contains the `GARDEN_KUBECONFIG` environment variable, it is not overwritten and injection of `volume` and `volumeMounts` is skipped.

For example, a `Deployment` deployed via a `ControllerInstallation` will be mutated as follows:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: gardener-extension-provider-local
  annotations:
    reference.resources.gardener.cloud/secret-795f7ca6: garden-access-extension
    reference.resources.gardener.cloud/secret-d5f5a834: generic-garden-kubeconfig-81fb3a88
spec:
  template:
    metadata:
      annotations:
        reference.resources.gardener.cloud/secret-795f7ca6: garden-access-extension
        reference.resources.gardener.cloud/secret-d5f5a834: generic-garden-kubeconfig-81fb3a88
    spec:
      containers:
      - name: gardener-extension-provider-local
        env:
        - name: GARDEN_KUBECONFIG
          value: /var/run/secrets/gardener.cloud/garden/generic-kubeconfig/kubeconfig
        - name: SEED_NAME
          value: local
        volumeMounts:
        - mountPath: /var/run/secrets/gardener.cloud/garden/generic-kubeconfig
          name: garden-kubeconfig
          readOnly: true
      volumes:
      - name: garden-kubeconfig
        projected:
          defaultMode: 420
          sources:
          - secret:
              items:
              - key: kubeconfig
                path: kubeconfig
              name: generic-garden-kubeconfig-81fb3a88
              optional: false
          - secret:
              items:
              - key: token
                path: token
              name: garden-access-extension
              optional: false
```

The generic garden kubeconfig will look like this:

```yaml
apiVersion: v1
kind: Config
clusters:
- cluster:
    certificate-authority-data: LS0t...
    server: https://garden.local.gardener.cloud:6443
  name: garden
contexts:
- context:
    cluster: garden
    user: extension
  name: garden
current-context: garden
users:
- name: extension
  user:
    tokenFile: /var/run/secrets/gardener.cloud/garden/generic-kubeconfig/token
```

### Manually Requesting a Token for the Garden Cluster

Seed components that need to communicate with the garden cluster can request a token in the garden cluster by creating a garden access secret.
This secret has to be labelled with `resources.gardener.cloud/purpose=token-requestor` and `resources.gardener.cloud/class=garden`, e.g.:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: garden-access-example
  namespace: example
  labels:
    resources.gardener.cloud/purpose: token-requestor
    resources.gardener.cloud/class: garden
  annotations:
    serviceaccount.resources.gardener.cloud/name: example
    serviceaccount.resources.gardener.cloud/namespace: seed-<seed-name>
type: Opaque
```

This will instruct gardenlet to create a new `ServiceAccount` named `example` in its own `seed-<seed-name>` namespace in the garden cluster, request a token for it, and populate the token in the secret's data under the `token` key.

### Permissions in the Garden Cluster

Both the [`SeedAuthorizer` and the `SeedRestriction` plugin](../deployment/gardenlet_api_access.md) handle extensions clients and generally grant the same permissions in the garden cluster to them as to gardenlet clients.
With this, extensions are restricted to work with objects in the garden cluster that are related to seed they are running one just like gardenlet.
Note that if the plugins are not enabled, extension clients are only granted read access to global resources like `CloudProfiles` (this is granted to all authenticated users).
There are a few exceptions to the granted permissions as documented [here](../deployment/gardenlet_api_access.md#rule-exceptions-for-extension-clients).

### Additional Permissions

If an extension needs access to additional resources in the garden cluster (e.g., extension-specific custom resources), permissions need to be granted via the usual RBAC means.
Let's consider the following example: An extension requires the privileges to create [`authorization.k8s.io/v1.SubjectAccessReview`](https://kubernetes.io/docs/reference/kubernetes-api/authorization-resources/subject-access-review-v1/)s (which is not covered by the "default" permissions mentioned above).
This requires a human Gardener operator to create a `ClusterRole` in the garden cluster with the needed rules:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: extension-create-subjectaccessreviews
  annotations:
    authorization.gardener.cloud/extensions-serviceaccount-selector: '{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"<extension-name>"}}'
  labels:
    authorization.gardener.cloud/custom-extensions-permissions: "true"
rules:
- apiGroups:
  - authorization.k8s.io
  resources:
  - subjectaccessreviews
  verbs:
  - create
```

Note the label `authorization.gardener.cloud/extensions-serviceaccount-selector` which contains a label selector for `ServiceAccount`s.

There is a controller part of `gardener-controller-manager` which takes care of maintaining the respective `ClusterRoleBinding` resources.
It binds all extension `ServiceAccount`s in the garden cluster whose labels match: those in seed namespaces (all names), the `garden` namespace, and project namespaces (`garden-*`) — where the latter two are restricted to `ServiceAccount`s whose name is prefixed with `extension-shoot--` (i.e., extension clients of self-hosted shoot clusters).
Before binding a `ServiceAccount`, the controller verifies that it is genuinely backed by the `ControllerInstallation` encoded in its name: the `ControllerInstallation` must exist and its `.spec.shootRef`/`.spec.seedRef` (which only `gardener-controller-manager` may set) must point to the shoot/seed owning the `ServiceAccount`'s namespace.
For default extension `ServiceAccount`s, the selector is additionally re-evaluated against the backing `ControllerRegistration` instead of the `ServiceAccount`'s own (forgeable) labels; [custom permission `ServiceAccount`s](#custom-permissions) are matched by their own labels, but only if the selector pins the backing `ControllerRegistration`.
You can read more about this controller [here](../concepts/controller-manager.md#extension-clusterrole-reconciler).

#### Custom Permissions

If an extension wants to create a dedicated `ServiceAccount` for accessing the garden cluster **without** automatically inheriting all permissions of the gardenlet, it first needs to add a garden access secret for its extension namespace to the chart of its `ControllerDeployment`:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: my-custom-component
  namespace: <extension-namespace>
  labels:
    resources.gardener.cloud/purpose: token-requestor
    resources.gardener.cloud/class: garden
  annotations:
    serviceaccount.resources.gardener.cloud/name: my-custom-component
    serviceaccount.resources.gardener.cloud/labels: '{"foo":"bar"}'
type: Opaque
```

The secret must be part of the chart and explicitly set `metadata.namespace` to the extension namespace (e.g., `{{ .Release.Namespace }}`) since gardenlet adapts it when rendering the chart (see below).
Garden access secrets created at runtime (e.g., by the extension controller) are not adapted, hence their `ServiceAccount`s are not bound.

❗️**️Do not prefix the service account name with `extension-` to prevent inheriting the gardenlet permissions!** Such `ServiceAccount`s are not bound to the `ClusterRole`s for custom permissions.

> [!NOTE]
> gardenlet appends a `--extension-<controller-installation-name>` suffix to the configured `ServiceAccount` name (e.g., `my-custom-component--extension-foo-abc12`) and adds the `controllerregistration.core.gardener.cloud/name=<extension-name>` label to the configured labels so that `gardener-controller-manager` can verify the `ServiceAccount`'s provenance before binding it (see [above](#additional-permissions)).
> As the suffix does not start with `extension-`, it does not cause the gardenlet permissions to be inherited.

> [!NOTE]
> Custom permissions are only supported for extensions deployed to seed clusters, not yet for extensions deployed to self-hosted shoot clusters.

Next, you can follow the same approach [described above](#additional-permissions).
However, the `authorization.gardener.cloud/extensions-serviceaccount-selector` annotation must contain both `controllerregistration.core.gardener.cloud/name=<extension-name>` and custom labels, e.g. `{"matchLabels":{"controllerregistration.core.gardener.cloud/name":"<extension-name>","foo":"bar"}}`.
The custom labels ensure that the default extension `ServiceAccount` does not match, and `ClusterRole`s which only select `controllerregistration.core.gardener.cloud/name=<extension-name>` (i.e., those meant for the default extension `ServiceAccount`) are never bound to custom permission `ServiceAccount`s.

> [!IMPORTANT]
> Custom permission `ServiceAccount`s are only bound if the selector pins `controllerregistration.core.gardener.cloud/name` to the extension the `ServiceAccount` belongs to.
> Otherwise, a gardenlet could forge the custom labels and obtain the permissions meant for extensions which are not installed on its seed.

This way, the created `ServiceAccount` will only get the permissions of [above `ClusterRole`](#additional-permissions) and nothing else.

### Renewing All Garden Access Secrets

Operators can trigger an automatic renewal of all garden access secrets in a given `Seed` and their requested `ServiceAccount` tokens, e.g., when rotating the garden cluster's `ServiceAccount` signing key.
For this, the `Seed` has to be annotated with `gardener.cloud/operation=renew-garden-access-secrets`.
