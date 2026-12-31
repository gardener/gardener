---
title: ExtensionProfiles
---

# `ExtensionProfile`s

> [!NOTE]
> This feature is introduced by [GEP-78](https://github.com/gardener/enhancements/blob/master/geps/0078-extension-profile/README.md). Extensions that do not publish an `ExtensionProfile` and shoots that pin no component versions are unaffected: the fields described here are optional and inert until used.

`ExtensionProfile`s give extension-managed components (for example Traefik, Envoy Gateway, Falco) the same version-lifecycle experience that `CloudProfile` already provides for Kubernetes and machine-image versions. A landscape operator lists the offered component versions with a `preview → supported → deprecated → expired` lifecycle, and a cluster owner pins a version on the `Shoot` and optionally opts in to auto-upgrade.

The unit of versioning is the **component** the extension installs, not the extension controller binary (which remains an operator concern).

## The `ExtensionProfile` resource (operator)

An `ExtensionProfile` is a cluster-scoped `core.gardener.cloud` resource in the garden cluster. The operator maintains **one profile per participating extension type**. The binding to the extension type is the object's name: `metadata.name` equals the extension `type` (the value used in `Shoot.spec.extensions[].type`). There is no separate `spec.type` field. Because the name is the extension type, it must be a valid extension-type string (a DNS1123 label); `gardener-apiserver` rejects any other name.

```yaml
apiVersion: core.gardener.cloud/v1beta1
kind: ExtensionProfile
metadata:
  name: shoot-traefik           # equals the extension type
spec:
  # Default auto-update policy for this extension type. `default` applies to shoots that do not set an
  # explicit autoUpdate; `supported` is the allow-list of strategies the extension implements. A strategy
  # not in `supported` (including the resolved default) is rejected.
  updateStrategy:
    default: patch               # patch | minor | major
    supported: [patch, minor, major]
  components:
  - name: traefik
    # Optional per-component override of the profile-level updateStrategy.
    updateStrategy:
      default: patch
      supported: [patch, minor]
    versions:
    - version: "3.1.4"
      # Optional compatibility envelope: CEL rules (ANDed) evaluated against the shoot on admission.
      # The CEL environment binds the variable `shoot` to the Shoot being admitted.
      compatibility:
        validations:
        - message: "Requires Kubernetes 1.32 or newer"
          rule: "shoot.spec.kubernetes.version.matches('^1\\.(3[2-9]|[4-9][0-9])')"
      # Same lifecycle shape as CloudProfile versions (GEP-32).
      lifecycle:
      - classification: preview
      - classification: supported
        startTime: "2026-07-15T00:00:00Z"
      - classification: deprecated
        startTime: "2026-11-01T00:00:00Z"
      - classification: expired
        startTime: "2026-12-15T00:00:00Z"
    - version: "3.2.0"
      # Optional, opaque, extension-owned per-version configuration. It is not written to the Shoot spec;
      # gardenlet carries it into the seed Extension resource when this version is resolved.
      providerConfig:
        apiVersion: traefik.extensions.gardener.cloud/v1alpha1
        kind: TraefikComponentConfig
      lifecycle:
      - classification: preview
        startTime: "2026-08-01T00:00:00Z"
```

A profile offers one or more named `components`, each with an independent list of `versions`. Each version carries its own `lifecycle` and optional `compatibility` and `providerConfig`, and is promoted/deprecated/expired as a unit.

### Version-string format (semver facade)

Component versions **must be semantic versions**. The lifecycle classifier and the auto-upgrade logic both require a total order over the offered versions, and nothing works without one. A component that publishes non-semver versions must be wrapped in a semver-compatible facade in the profile, exactly as GardenLinux already does for OS versions. For example, a calendar tag like `2026.03` is listed as `2026.3.0`.

## Pinning a version (cluster owner)

Cluster owners select component versions on `Shoot.spec.extensions[]`, the same entry used today, extended with an extension-level `autoUpdate` default and a `components` list:

```yaml
apiVersion: core.gardener.cloud/v1beta1
kind: Shoot
spec:
  extensions:
  - type: shoot-traefik
    # Extension-level default auto-update policy for every component that does not set its own autoUpdate.
    autoUpdate:
      enabled: true
      updateStrategy: patch       # patch | minor | major
    components:
    - name: traefik
      version: "3.1.4"            # per-component pin (optional; a partial version like "3.1" is resolved)
      # Optional per-component override of the extension-level autoUpdate.
      autoUpdate:
        enabled: true
        updateStrategy: patch
```

- **Pinning is optional.** If a shoot lists no `components[].version`, the extension behaves exactly as before and the profile is not consulted.
- **A pin requires a matching profile.** `gardener-apiserver` rejects pinning a version for an extension type that has no `ExtensionProfile`.
- **Only selectable classifications are accepted.** When the pin changes, the selected version must be classified `preview`, `supported`, or `deprecated`; `unavailable` and `expired` are rejected. A `preview` version may be explicitly pinned but is never an auto-upgrade or defaulting target.
- **Partial versions are resolved.** A pin that is not an offered version is interpreted as a semver constraint and resolved to the highest matching supported version at admission, then persisted. A bare `3.1` means "the latest `3.1.x`" (it does not match `3.10.x`); `3` means "the latest `3.x`". Explicit range syntax works too: `3.1.x`, `~3.1`, `^3`. An unparsable value is rejected.
- **Compatibility is checked old-vs-new.** The version's `compatibility.validations[]` CEL rules are evaluated against the shoot; admission rejects only a violation the update introduces.
- **In-use versions are protected.** The operator cannot remove a version from a profile (or delete the profile) while a shoot still pins that version.

### Auto-update strategies

| Strategy | Behaviour while `autoUpdate.enabled: true` |
| --- | --- |
| `patch` | Upgrade to newer supported patch releases within the pinned minor (`3.1.4 → 3.1.7`). |
| `minor` | Upgrade to newer supported minor releases within the pinned major (`3.1.4 → 3.2.0`). |
| `major` | Always track the newest supported version, crossing major boundaries (`3.2.0 → 4.0.1`). |

Setting `autoUpdate.enabled: false` freezes the component on its pinned version until that version expires, at which point a force-upgrade fires regardless (see the [versioning policy, GEP-5](https://github.com/gardener/enhancements/tree/main/geps/0005-versioning-policy)). See [Classification and maintenance](#classification-and-maintenance) for how the effective policy of a component is resolved.

## Classification and maintenance

`gardener-controller-manager` computes the current classification of every offered version from its `lifecycle` and writes it to the profile's `.status.components[].versions[]`. It is the only writer of the status.

Pinned component versions are maintained in the shoot's [maintenance time window](../shoot/shoot_maintenance.md), after the machine image and Kubernetes versions. All updates of one maintenance run are applied with a single update of the `Shoot`, and the results are recorded in `.status.lastMaintenance`.

- **Effective policy.** `autoUpdate.enabled` is taken from the component, then the extension, and defaults to `true`. The strategy is taken from the component's `updateStrategy`, then its `autoUpdate.updateStrategy`, then the extension's `autoUpdate.updateStrategy`, then the profile's component and profile-level `updateStrategy.default`, falling back to `patch`. A strategy not listed in the applicable `updateStrategy.supported` is not applied and the maintenance is marked as failed.
- **Candidates.** Only `supported` and `deprecated` versions are update targets, `supported` ones are preferred. A candidate is only considered if its `compatibility.validations[]` hold for the shoot as already maintained in the same run (e.g. after a Kubernetes update).
- **Auto-update.** While enabled, a component is updated to the latest candidate within its strategy boundary. Like for machine images, a higher patch version of the current minor is preferred, so `minor` and `major` may cross the boundary only in a subsequent maintenance run.
- **Force-update.** If the pinned version is `expired`, it is updated even if auto-update is disabled ([GEP-5](https://github.com/gardener/enhancements/tree/main/geps/0005-versioning-policy)). If auto-update is enabled with a supported strategy, the version is updated to the latest candidate within the strategy boundary, otherwise to the highest candidate of the current minor. If there is no such candidate, it is updated to the highest candidate of the next higher minor, and finally of the next higher major version. If no compatible candidate exists, the version is kept and the maintenance is marked as failed. A pinned version cannot be removed from the profile (see above), but if it is not offered anyway, e.g. because the admission plugin is disabled, it is force-updated in the same way.
- **Events.** Every update or failure is reported as `ExtensionComponentVersionMaintenance` event on the `Shoot`, including the source and target version.
