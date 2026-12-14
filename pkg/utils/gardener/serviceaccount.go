// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardener

import (
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
)

// IsServiceAccountSubject checks if a subject is a ServiceAccount
func IsServiceAccountSubject(subject rbacv1.Subject) bool {
	// Service account groups, e.g. (subject.Kind == "Group" && strings.HasPrefix(subject.Name, serviceaccount.ServiceAccountGroupPrefix))
	// are not considered as service account subjects, otherwise it would allow project admins to manage also service account groups
	// which is not allowed (see docs/usage/project/projects.md#user-access-management).
	if subject.APIGroup == "" && subject.Kind == rbacv1.ServiceAccountKind {
		return true
	}
	if subject.APIGroup == rbacv1.GroupName && subject.Kind == rbacv1.UserKind {
		_, _, err := serviceaccount.SplitUsername(subject.Name)
		return err == nil
	}
	return false
}

// ExtensionShootServiceAccountName returns the name of the garden ServiceAccount for an extension in a self-hosted shoot cluster.
func ExtensionShootServiceAccountName(shootName, controllerInstallationName string) string {
	return v1beta1constants.ExtensionShootServiceAccountPrefix + shootName + "--" + controllerInstallationName
}

// ParseExtensionShootServiceAccountName parses the shoot name out of an
// `extension-shoot--<shootName>--<controllerInstallationName>` ServiceAccount name. Returns false if
// the name does not carry the prefix or the expected two-separator structure.
func ParseExtensionShootServiceAccountName(serviceAccountName string) (string, bool) {
	withoutPrefix, ok := strings.CutPrefix(serviceAccountName, v1beta1constants.ExtensionShootServiceAccountPrefix)
	if !ok {
		return "", false
	}
	shootName, _, found := strings.Cut(withoutPrefix, "--")
	if !found || shootName == "" {
		return "", false
	}
	return shootName, true
}
