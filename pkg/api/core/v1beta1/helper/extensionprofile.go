// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package helper

import (
	"time"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
)

// ExtensionVersionToExpirableVersion converts an ExtensionVersion to an ExpirableVersion.
func ExtensionVersionToExpirableVersion(version gardencorev1beta1.ExtensionVersion) gardencorev1beta1.ExpirableVersion {
	return gardencorev1beta1.ExpirableVersion{Version: version.Version, Lifecycle: version.Lifecycle}
}

// FindExtensionProfileComponent returns the component with the given name from the ExtensionProfile spec.
func FindExtensionProfileComponent(spec *gardencorev1beta1.ExtensionProfileSpec, name string) *gardencorev1beta1.ExtensionProfileComponent {
	for i, component := range spec.Components {
		if component.Name == name {
			return &spec.Components[i]
		}
	}
	return nil
}

// DurationUntilNextExtensionVersionTransition returns the duration until the earliest upcoming lifecycle start time
// of any component version in the given ExtensionProfile spec. If no future lifecycle start is found, it returns 0.
func DurationUntilNextExtensionVersionTransition(spec *gardencorev1beta1.ExtensionProfileSpec, now time.Time) time.Duration {
	var versions []gardencorev1beta1.ExpirableVersion
	for _, component := range spec.Components {
		for _, version := range component.Versions {
			versions = append(versions, ExtensionVersionToExpirableVersion(version))
		}
	}

	return durationUntilNextLifecycleTransition(versions, now)
}
