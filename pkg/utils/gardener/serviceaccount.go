// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardener

import (
	"strings"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
)

// ExtensionShootServiceAccountName returns the name of the garden ServiceAccount for an extension in a self-hosted shoot cluster.
func ExtensionShootServiceAccountName(shootName, controllerInstallationName string) string {
	return v1beta1constants.ExtensionShootServiceAccountPrefix + shootName + "--" + controllerInstallationName
}

// ParseExtensionShootServiceAccountName parses the shoot name and controller installation name out of an
// `extension-shoot--<shootName>--<controllerInstallationName>` ServiceAccount name. Returns false if the name does not
// carry the prefix or the expected two-separator structure. The split on the first `--` is unambiguous because shoot
// names may not contain two consecutive hyphens.
func ParseExtensionShootServiceAccountName(serviceAccountName string) (string, string, bool) {
	withoutPrefix, ok := strings.CutPrefix(serviceAccountName, v1beta1constants.ExtensionShootServiceAccountPrefix)
	if !ok {
		return "", "", false
	}
	shootName, controllerInstallationName, found := strings.Cut(withoutPrefix, "--")
	if !found || shootName == "" || controllerInstallationName == "" {
		return "", "", false
	}
	return shootName, controllerInstallationName, true
}

// ParseExtensionGardenServiceAccountName parses the controller installation name out of an
// `extension-<controllerInstallationName>` ServiceAccount name of an extension deployed to a seed cluster. Returns
// false if the name does not carry the prefix. ServiceAccounts of self-hosted shoot extensions (prefixed with
// `extension-shoot--`) are not considered as they live in project namespaces rather than seed namespaces.
func ParseExtensionGardenServiceAccountName(serviceAccountName string) (string, bool) {
	if strings.HasPrefix(serviceAccountName, v1beta1constants.ExtensionShootServiceAccountPrefix) {
		return "", false
	}

	controllerInstallationName, ok := strings.CutPrefix(serviceAccountName, v1beta1constants.ExtensionGardenServiceAccountPrefix)
	if !ok || controllerInstallationName == "" {
		return "", false
	}

	return controllerInstallationName, true
}

// customPermissionGardenServiceAccountSeparator separates the operator-chosen name of a custom permission garden
// ServiceAccount from the controller installation name gardenlet appends to it. The `extension-` infix is reused so that
// the resulting suffix cannot start the name (which would make it inherit gardenlet permissions).
const customPermissionGardenServiceAccountSeparator = "--" + v1beta1constants.ExtensionGardenServiceAccountPrefix

// CustomPermissionGardenServiceAccountName returns the custom permission garden ServiceAccount name for the given
// operator-chosen name and controller installation. gardenlet appends the controller installation name so that the
// gardener-controller-manager can verify the ServiceAccount's provenance before binding it to an extension ClusterRole.
func CustomPermissionGardenServiceAccountName(name, controllerInstallationName string) string {
	return name + customPermissionGardenServiceAccountSeparator + controllerInstallationName
}

// ParseCustomPermissionGardenServiceAccountName parses the operator-chosen name and controller installation name out of
// a `<name>--extension-<controllerInstallationName>` custom permission garden ServiceAccount name. Returns false if the
// name does not carry the suffix. The operator-chosen name may itself contain the separator, hence the split happens on
// its last occurrence.
func ParseCustomPermissionGardenServiceAccountName(serviceAccountName string) (string, string, bool) {
	index := strings.LastIndex(serviceAccountName, customPermissionGardenServiceAccountSeparator)
	if index <= 0 {
		return "", "", false
	}

	controllerInstallationName := serviceAccountName[index+len(customPermissionGardenServiceAccountSeparator):]
	if controllerInstallationName == "" {
		return "", "", false
	}

	return serviceAccountName[:index], controllerInstallationName, true
}
