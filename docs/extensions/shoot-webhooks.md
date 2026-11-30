# Shoot Resource Customization Webhooks

Gardener deploys several components/resources into the shoot cluster.
Some of these resources are essential (like the `kube-proxy`), others are optional addons (like the `kubernetes-dashboard` or the `nginx-ingress-controller`).
In either case, some provider extensions might need to mutate these resources and inject provider-specific bits into it.

## What's the approach to implement such mutations?

Similar to how [control plane components in the seed](controlplane-webhooks.md) are modified, we are using `MutatingWebhookConfiguration`s to achieve the same for resources in the shoot.
Both the provider extension and the kube-apiserver of the shoot cluster are running in the same seed.
Consequently, the kube-apiserver can talk cluster-internally to the provider extension webhook, which makes such operations even faster.

## How is the `MutatingWebhookConfiguration` object created in the shoot?

The preferred approach is to use a `ManagedResource` (see also [Deploy Resources to the Shoot Cluster](managedresources.md)) in the seed cluster.
This way the `gardener-resource-manager` ensures that end-users cannot delete/modify the webhook configuration.
The provider extension doesn't need to care about the same.

## What else is needed?

The shoot's kube-apiserver must be allowed to talk to the provider extension.
To achieve this, you need to make sure that the relevant `NetworkPolicy` get created for allowing the network traffic.
Please refer to [this guide](../operations/network_policies.md#webhook-servers) for more information.

## Self-Hosted Shoot Clusters

If running in a self-hosted shoot cluster, the shoot webhooks should be merged into the seed webhooks.
You can do so by setting the `mergeShootWebhooksIntoSeedWebhooks` to `true` in the `extensions/pkg/webhook/cmd.AddToManager` function.
Take a look at [this document](registration.md#helm-values) in order to determine whether the extension runs in a self-hosted shoot cluster.

## Identifying the Calling Shoot Cluster

A shoot webhook server is shared across all shoot control planes on the seed.
When a mutator/validator needs a privileged client for the shoot cluster (`WantsShootClient`) or the `Cluster` object (`WantsClusterObject`), the extension must determine *which* shoot the webhook call originated from.

The shoot's `kube-apiserver` authenticates itself towards extension shoot webhooks with a TLS client certificate.
`gardenlet` mints a dedicated per-shoot CA (`ca-apiserver-webhook`) and a client certificate whose subject encodes the shoot's control plane namespace in the seed (`CommonName`), marked with the `gardener.cloud:extensions:apiserver-webhook` `Organization`.
It injects this certificate - scoped so it is only presented to extension webhook endpoints, never to user-defined or Gardener-managed webhooks - into the shoot `kube-apiserver`'s admission egress configuration.

The webhook library handles this transparently.
It verifies the presented certificate against the trusted CAs and derives the shoot namespace from the verified certificate's subject before injecting the shoot client or `Cluster` object into the context.
**Extension developers do not need to implement anything for this** - just implement `WantsShootClient`/`WantsClusterObject` as before and read the client/object from the context.

> [!NOTE]
> This works out of the box only for shoot webhooks served under their default service port (`443`).
> A webhook exposed via a non-`443` `url` (development only) does not receive the client certificate and falls back to a less secure source-IP heuristic.

> [!IMPORTANT]
> The source-IP heuristic is a transitional fallback for shoots whose `kube-apiserver` does not present the certificate yet (during rollout).
> It will be removed after Q2/2027, after which client certificate authentication becomes mandatory.
> Extensions serving shoot webhooks do not have to take any action for this transition.
