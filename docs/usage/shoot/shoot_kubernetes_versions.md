---
title: Shoot cluster supported Kubernetes versions and specifics
description: Defining the differences and requirements for upgrading to a supported Kubernetes version
---

# Shoot Kubernetes Minor Version Upgrades

Breaking changes may be introduced with new Kubernetes versions.
This documentation describes the Gardener specific differences and requirements for upgrading to a supported Kubernetes version.
For Kubernetes specific upgrade notes the upstream Kubernetes release notes, [changelogs](https://github.com/kubernetes/kubernetes/tree/master/CHANGELOG) and release blogs should be considered before upgrade.

## Upgrading to Kubernetes `v1.38`

- The `Shoot`'s `.spec.provider.workers` field must not contain more than 300 worker pools. `Shoot` owners must reduce the number of worker pools to at most 300 before upgrading. Forceful updates to `v1.38` during the maintenance fail until the number of worker pools is reduced. For more information, see [Maximum Worker Pool Count](shoot_limits.md#maximum-worker-pool-count).
- The default value of the `Shoot`'s `.spec.provider.workersSettings.sshAccess.enabled` field changed from `true` to `false`, i.e. SSH access to the worker nodes is now disabled by default. Existing `Shoot`s keep their current value when upgrading to Kubernetes `v1.38`, unless `sshAccess` is omitted in a full update of the `Shoot`, in which case it is defaulted to `false`. To enable SSH access to the worker nodes, set `.spec.provider.workersSettings.sshAccess.enabled` to `true` explicitly. For more information, see [Shoot Worker Nodes Settings](shoot_workers_settings.md#ssh-access).

## Upgrading to Kubernetes `v1.37`

No Gardener-specific upgrade notes for this version.

## Upgrading to Kubernetes `v1.36`

No Gardener-specific upgrade notes for this version.

## Upgrading to Kubernetes `v1.35`

- The `Shoot`'s `.spec.kubernetes.kubeAPIServer.enableAnonymousAuthentication` field is forbidden. Gardener continues to disable anonymous authentication by default. If you need to configure anonymous authentication, use [Structured Authentication Configuration](shoot_access.md#configuring-anonymous-authentication) with the [anonymous authenticator](https://kubernetes.io/docs/reference/access-authn-authz/authentication/#anonymous-authenticator-configuration) instead.
- The `Shoot`'s `.spec.addons` field is forbidden. The retirement of the previously contained components [Kubernetes Dashboard](https://github.com/kubernetes-retired/dashboard) and [Ingress NGINX Controller](https://github.com/kubernetes/ingress-nginx), requires owners to remove any existing addon configurations from the `Shoot`.
- The `Shoot`'s `.spec.kubernetes.kubeAPIServer.watchCacheSizes.default` field is forbidden. Watch cache sizes are automatically sized by Kubernetes.
- The `Shoot`'s `.spec.kubernetes.kubeScheduler.kubeMaxPDVols` field is forbidden. The maximum number of attachable volumes is maintained by the respective CSI plugin.
- The `Shoot`'s `.spec.dns.providers[].secretName` field is forbidden, use `.spec.dns.providers[].credentialsRef` instead. A single update request must simultaneously update `.spec.kubernetes.version` and remove all `spec.dns.providers[].secretName` fields.

## Upgrading to Kubernetes `v1.34`

- The `Shoot`'s `.spec.cloudProfileName` field is forbidden. `Shoot` owners must migrate their `CloudProfile` reference to the new `spec.cloudProfile.name` field.
- The `Shoot`'s `.spec.secretBindingName` field is forbidden. `Shoot` owners must migrate their `SecretBinding` references to `CredentialsBinding` and use the new `.spec.credentialsBindingName` field. For more information, see the [SecretBinding to CredentialsBinding migration guide](../shoot-operations/secretbinding-to-credentialsbinding-migration.md).
- The `Shoot`'s operation annotations `rotate-etcd-encryption-key-(start|complete)` are forbidden. `Shoot` owners must use the `rotate-etcd-encryption-key` operation annotation instead, which performs a complete etcd encryption key rotation. `Shoot` clusters with an ongoing etcd encryption key rotation that is currently in the `Prepared` phase will move forward to the `Completing` phase.
