// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package maintenance

import (
	"context"
	"fmt"
	"slices"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/controllermanager/controller/shoot/maintenance/helper"
)

// extensionComponentKey identifies an extension component in the maintenance results.
type extensionComponentKey struct {
	extensionType string
	componentName string
}

// maintainExtensionComponentVersions updates the pinned extension component versions of the shoot if necessary. It
// must run after the machine image and Kubernetes maintenance since it evaluates the already maintained shoot.
func (r *Reconciler) maintainExtensionComponentVersions(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot) map[extensionComponentKey]updateResult {
	maintenanceResults := make(map[extensionComponentKey]updateResult)

	for i := range shoot.Spec.Extensions {
		extension := &shoot.Spec.Extensions[i]
		if !v1beta1helper.ExtensionPinsAnyComponentVersion(*extension) {
			continue
		}

		extensionProfile := &gardencorev1beta1.ExtensionProfile{}
		if err := r.Client.Get(ctx, client.ObjectKey{Name: extension.Type}, extensionProfile); err != nil {
			description := fmt.Sprintf("failed to read ExtensionProfile %q: %v", extension.Type, err)
			if apierrors.IsNotFound(err) {
				description = fmt.Sprintf("ExtensionProfile %q not found", extension.Type)
			}

			for _, component := range extension.Components {
				if component.Version != nil {
					maintenanceResults[extensionComponentKey{extensionType: extension.Type, componentName: component.Name}] = updateResult{description: description, reason: "Extension component version maintenance"}
				}
			}
			continue
		}

		for j := range extension.Components {
			component := &extension.Components[j]
			if component.Version == nil {
				continue
			}

			componentLog := log.WithValues("extension", extension.Type, "component", component.Name, "version", *component.Version)
			result, newVersion := r.maintainExtensionComponentVersion(ctx, componentLog, shoot, extensionProfile, extension, component)
			if result == nil {
				continue
			}

			key := extensionComponentKey{extensionType: extension.Type, componentName: component.Name}
			maintenanceResults[key] = *result
			if !result.isSuccessful {
				componentLog.Info("Maintenance of extension component version failed", "reason", result.reason, "error", result.description)
				continue
			}

			componentLog.Info("Extension component version will be updated", "newVersion", newVersion, "reason", result.reason)
			component.Version = &newVersion
		}
	}

	return maintenanceResults
}

// maintainExtensionComponentVersion determines the maintenance result and target version of a single component. It
// returns a nil result if no update is required.
func (r *Reconciler) maintainExtensionComponentVersion(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot, extensionProfile *gardencorev1beta1.ExtensionProfile, extension *gardencorev1beta1.Extension, component *gardencorev1beta1.ShootExtensionComponent) (*updateResult, string) {
	currentVersion := *component.Version

	profileComponent := v1beta1helper.FindExtensionProfileComponent(&extensionProfile.Spec, component.Name)
	if profileComponent == nil {
		return &updateResult{
			description: fmt.Sprintf("component %q is not offered by ExtensionProfile %q", component.Name, extensionProfile.Name),
			reason:      "Extension component version maintenance",
		}, ""
	}

	enabled, strategy := effectiveExtensionAutoUpdate(extensionProfile, profileComponent, extension, component)
	strategySupported := slices.Contains(supportedExtensionUpdateStrategies(extensionProfile, profileComponent), strategy)

	reason, forceUpdate := extensionComponentUpdateReason(profileComponent, currentVersion, strategy)
	if forceUpdate {
		// Expired versions are force-updated regardless of the auto-update configuration. The configured strategy is only
		// honoured if auto-update is enabled and the strategy is supported, otherwise the smallest possible step is taken.
		if !enabled || !strategySupported {
			strategy = gardencorev1beta1.UpdateStrategyPatch
		}
	} else {
		if !enabled {
			return nil, ""
		}
		if !strategySupported {
			return &updateResult{
				description: fmt.Sprintf("update strategy %q is not supported by ExtensionProfile %q", strategy, extensionProfile.Name),
				reason:      reason,
			}, ""
		}
	}

	targetVersion, err := determineExtensionComponentVersion(currentVersion, r.extensionComponentCandidates(ctx, log, shoot, profileComponent), strategy, forceUpdate)
	if err != nil {
		return &updateResult{
			description: fmt.Sprintf("failed to determine the target version: %v", err),
			reason:      reason,
		}, ""
	}
	// current version is already the latest
	if targetVersion == "" {
		return nil, ""
	}

	return &updateResult{
		description:  fmt.Sprintf("Updated version from %q to %q", currentVersion, targetVersion),
		reason:       reason,
		isSuccessful: true,
	}, targetVersion
}

// extensionComponentUpdateReason returns the reason for updating the given version and whether the update is forced,
// i.e. whether the version is expired or not offered by the ExtensionProfile (anymore).
func extensionComponentUpdateReason(profileComponent *gardencorev1beta1.ExtensionProfileComponent, currentVersion string, strategy gardencorev1beta1.UpdateStrategy) (string, bool) {
	version := findExtensionVersion(profileComponent, currentVersion)
	if version == nil {
		return "Version does not exist in ExtensionProfile - force update required", true
	}
	if v1beta1helper.VersionIsExpired(v1beta1helper.ExtensionVersionToExpirableVersion(*version)) {
		return "Extension component version expired - force update required", true
	}
	return fmt.Sprintf("Automatic update of the extension component version is configured (update strategy: %s)", strategy), false
}

// extensionComponentCandidates returns the versions of the component which qualify as update target, i.e. which are
// classified as supported or deprecated and whose compatibility rules hold for the given shoot.
func (r *Reconciler) extensionComponentCandidates(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot, profileComponent *gardencorev1beta1.ExtensionProfileComponent) []gardencorev1beta1.ExpirableVersion {
	var candidates []gardencorev1beta1.ExpirableVersion

	for _, version := range profileComponent.Versions {
		expirableVersion := v1beta1helper.ExtensionVersionToExpirableVersion(version)

		switch v1beta1helper.CurrentLifecycleClassification(expirableVersion) {
		case gardencorev1beta1.ClassificationSupported, gardencorev1beta1.ClassificationDeprecated:
		default:
			continue
		}

		if err := r.checkExtensionVersionCompatibility(ctx, shoot, version); err != nil {
			log.V(1).Info("Skipping incompatible extension component version", "candidate", version.Version, "reason", err.Error())
			continue
		}

		candidates = append(candidates, expirableVersion)
	}

	return candidates
}

// checkExtensionVersionCompatibility returns an error if any compatibility rule of the version does not hold for the
// given shoot. A rule that cannot be compiled or evaluated is treated as not satisfied.
func (r *Reconciler) checkExtensionVersionCompatibility(ctx context.Context, shoot *gardencorev1beta1.Shoot, version gardencorev1beta1.ExtensionVersion) error {
	if version.Compatibility == nil {
		return nil
	}

	for _, validation := range version.Compatibility.Validations {
		compiled, err := r.CELCompiler.Compile(validation.Rule)
		if err != nil {
			return fmt.Errorf("failed to compile compatibility rule %q: %w", validation.Rule, err)
		}

		ok, err := compiled.EvalBool(ctx, shoot)
		if err != nil {
			return fmt.Errorf("failed to evaluate compatibility rule %q: %w", validation.Rule, err)
		}
		if !ok {
			return fmt.Errorf("compatibility rule %q is not satisfied", validation.Rule)
		}
	}

	return nil
}

// determineExtensionComponentVersion returns the highest candidate version within the boundary of the given update
// strategy. If the update is forced and there is no candidate within the strategy boundary, the version is updated to the
// highest candidate of the next higher minor version, or, if there is none, of the next higher major version. It returns
// an empty string if no update is required.
func determineExtensionComponentVersion(currentVersion string, candidates []gardencorev1beta1.ExpirableVersion, strategy gardencorev1beta1.UpdateStrategy, forceUpdate bool) (string, error) {
	getHigherVersions := []helper.GetHigherVersion{map[gardencorev1beta1.UpdateStrategy]helper.GetHigherVersion{
		gardencorev1beta1.UpdateStrategyPatch: v1beta1helper.GetLatestVersionForPatchAutoUpdate,
		gardencorev1beta1.UpdateStrategyMinor: v1beta1helper.GetLatestVersionForMinorAutoUpdate,
		gardencorev1beta1.UpdateStrategyMajor: v1beta1helper.GetOverallLatestVersionForAutoUpdate,
	}[strategy]}
	if forceUpdate {
		getHigherVersions = append(getHigherVersions, v1beta1helper.GetVersionForForcefulUpdateToNextHigherMinor, v1beta1helper.GetVersionForForcefulUpdateToNextHigherMajor)
	}

	for _, getHigherVersion := range getHigherVersions {
		found, version, err := getHigherVersion(candidates, currentVersion)
		if err != nil {
			return "", err
		}
		if found {
			return version, nil
		}
	}

	if forceUpdate {
		return "", fmt.Errorf("cannot perform forceful update of version %q, no supported and compatible higher version found in ExtensionProfile", currentVersion)
	}
	return "", nil
}

// findExtensionVersion returns the version entry of the component, or nil if it does not exist.
func findExtensionVersion(profileComponent *gardencorev1beta1.ExtensionProfileComponent, version string) *gardencorev1beta1.ExtensionVersion {
	for i := range profileComponent.Versions {
		if profileComponent.Versions[i].Version == version {
			return &profileComponent.Versions[i]
		}
	}
	return nil
}

// effectiveExtensionAutoUpdate resolves the auto-update policy of a component. The strategy is taken from the
// component, then the extension, then the profile component default, then the profile default, falling back to patch.
func effectiveExtensionAutoUpdate(extensionProfile *gardencorev1beta1.ExtensionProfile, profileComponent *gardencorev1beta1.ExtensionProfileComponent, extension *gardencorev1beta1.Extension, component *gardencorev1beta1.ShootExtensionComponent) (bool, gardencorev1beta1.UpdateStrategy) {
	enabled := true
	if extension.AutoUpdate != nil {
		enabled = extension.AutoUpdate.Enabled
	}
	if component.AutoUpdate != nil {
		enabled = component.AutoUpdate.Enabled
	}

	for _, strategy := range []*gardencorev1beta1.UpdateStrategy{
		component.UpdateStrategy,
		autoUpdateStrategy(component.AutoUpdate),
		autoUpdateStrategy(extension.AutoUpdate),
		profileUpdateStrategyDefault(profileComponent.UpdateStrategy),
		extensionProfile.Spec.UpdateStrategy.Default,
	} {
		if strategy != nil {
			return enabled, *strategy
		}
	}

	return enabled, gardencorev1beta1.UpdateStrategyPatch
}

// supportedExtensionUpdateStrategies returns the update strategies supported for the given component.
func supportedExtensionUpdateStrategies(extensionProfile *gardencorev1beta1.ExtensionProfile, profileComponent *gardencorev1beta1.ExtensionProfileComponent) []gardencorev1beta1.UpdateStrategy {
	if profileComponent.UpdateStrategy != nil && len(profileComponent.UpdateStrategy.Supported) > 0 {
		return profileComponent.UpdateStrategy.Supported
	}
	return extensionProfile.Spec.UpdateStrategy.Supported
}

func autoUpdateStrategy(autoUpdate *gardencorev1beta1.ExtensionAutoUpdate) *gardencorev1beta1.UpdateStrategy {
	if autoUpdate == nil {
		return nil
	}
	return autoUpdate.UpdateStrategy
}

func profileUpdateStrategyDefault(updateStrategy *gardencorev1beta1.ExtensionUpdateStrategy) *gardencorev1beta1.UpdateStrategy {
	if updateStrategy == nil {
		return nil
	}
	return updateStrategy.Default
}
