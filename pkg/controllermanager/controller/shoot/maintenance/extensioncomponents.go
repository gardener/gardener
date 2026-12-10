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

// extensionComponentKey returns the key used for the maintenance results of an extension component.
func extensionComponentKey(extensionType, componentName string) string {
	return extensionType + "/" + componentName
}

// maintainExtensionComponentVersions updates the pinned extension component versions of the shoot if necessary. It
// must run after the machine image and Kubernetes maintenance since it evaluates the already maintained shoot.
func (r *Reconciler) maintainExtensionComponentVersions(ctx context.Context, log logr.Logger, shoot *gardencorev1beta1.Shoot) map[string]updateResult {
	maintenanceResults := make(map[string]updateResult)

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
					maintenanceResults[extensionComponentKey(extension.Type, component.Name)] = updateResult{description: description, reason: "Extension component version maintenance"}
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
			result, newVersion := r.maintainExtensionComponentVersion(extensionProfile, extension, component)
			if result == nil {
				continue
			}

			key := extensionComponentKey(extension.Type, component.Name)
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
func (r *Reconciler) maintainExtensionComponentVersion(extensionProfile *gardencorev1beta1.ExtensionProfile, extension *gardencorev1beta1.Extension, component *gardencorev1beta1.ShootExtensionComponent) (*updateResult, string) {
	currentVersion := *component.Version

	profileComponent := v1beta1helper.FindExtensionProfileComponent(&extensionProfile.Spec, component.Name)
	if profileComponent == nil {
		return &updateResult{
			description: fmt.Sprintf("component %q is not offered by ExtensionProfile %q", component.Name, extensionProfile.Name),
			reason:      "Extension component version maintenance",
		}, ""
	}

	enabled, strategy := effectiveExtensionAutoUpdate(extensionProfile, profileComponent, extension, component)
	if !enabled {
		return nil, ""
	}

	reason := fmt.Sprintf("Automatic update of the extension component version is configured (update strategy: %s)", strategy)
	if !slices.Contains(supportedExtensionUpdateStrategies(extensionProfile, profileComponent), strategy) {
		return &updateResult{
			description: fmt.Sprintf("update strategy %q is not supported by ExtensionProfile %q", strategy, extensionProfile.Name),
			reason:      reason,
		}, ""
	}

	targetVersion, err := determineExtensionComponentVersion(currentVersion, extensionComponentCandidates(profileComponent), strategy)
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

// extensionComponentCandidates returns the versions of the component which qualify as update target, i.e. which are
// classified as supported or deprecated.
func extensionComponentCandidates(profileComponent *gardencorev1beta1.ExtensionProfileComponent) []gardencorev1beta1.ExpirableVersion {
	var candidates []gardencorev1beta1.ExpirableVersion

	for _, version := range profileComponent.Versions {
		expirableVersion := v1beta1helper.ExtensionVersionToExpirableVersion(version)

		switch v1beta1helper.CurrentLifecycleClassification(expirableVersion) {
		case gardencorev1beta1.ClassificationSupported, gardencorev1beta1.ClassificationDeprecated:
			candidates = append(candidates, expirableVersion)
		}
	}

	return candidates
}

// determineExtensionComponentVersion returns the highest candidate version within the boundary of the given update
// strategy. It returns an empty string if the current version is already the latest.
func determineExtensionComponentVersion(currentVersion string, candidates []gardencorev1beta1.ExpirableVersion, strategy gardencorev1beta1.UpdateStrategy) (string, error) {
	getHigherVersionAutoUpdate := map[gardencorev1beta1.UpdateStrategy]helper.GetHigherVersion{
		gardencorev1beta1.UpdateStrategyPatch: v1beta1helper.GetLatestVersionForPatchAutoUpdate,
		gardencorev1beta1.UpdateStrategyMinor: v1beta1helper.GetLatestVersionForMinorAutoUpdate,
		gardencorev1beta1.UpdateStrategyMajor: v1beta1helper.GetOverallLatestVersionForAutoUpdate,
	}[strategy]

	found, version, err := getHigherVersionAutoUpdate(candidates, currentVersion)
	if err != nil || !found {
		return "", err
	}

	return version, nil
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
