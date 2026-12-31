// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package helper

import (
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"

	gardencore "github.com/gardener/gardener/pkg/apis/core"
)

// CanonicalizeSubject returns a canonical representation of the given subject,
// normalizing ServiceAccount subjects specified as User (system:serviceaccount:<namespace>:<name>)
// to Kind=ServiceAccount.
func CanonicalizeSubject(subject rbacv1.Subject) rbacv1.Subject {
	if subject.Kind == rbacv1.UserKind && (subject.APIGroup == rbacv1.GroupName || subject.APIGroup == "") && subject.Namespace == "" {
		if namespace, name, err := serviceaccount.SplitUsername(subject.Name); err == nil {
			return rbacv1.Subject{
				Kind:      rbacv1.ServiceAccountKind,
				Namespace: namespace,
				Name:      name,
			}
		}
	}
	return subject
}

// SubjectsEqual reports whether two subjects refer to the same identity, treating
// ServiceAccount subjects in Kind=ServiceAccount and Kind=User
// (system:serviceaccount:<namespace>:<name>) forms as equal.
func SubjectsEqual(a, b rbacv1.Subject) bool {
	return CanonicalizeSubject(a) == CanonicalizeSubject(b)
}

// NormalizeProjectOwner ensures that a non-nil .spec.owner is a member with admin and owner roles, and removes the owner role from all other members.
func NormalizeProjectOwner(project *gardencore.Project) {
	ensureOwnerIsMember(project)
	ensureOwnerHasOwnerAndAdminRole(project)
	ensureOwnerUnique(project)
}

// ensureOwnerIsMember ensures that .Spec.Owner is present in .Spec.Members[]
func ensureOwnerIsMember(project *gardencore.Project) {
	if project.Spec.Owner == nil {
		return
	}

	ownerIsMember := slices.ContainsFunc(project.Spec.Members, func(member gardencore.ProjectMember) bool {
		return SubjectsEqual(member.Subject, *project.Spec.Owner)
	})

	if !ownerIsMember {
		project.Spec.Members = append(project.Spec.Members, gardencore.ProjectMember{
			Subject: *project.Spec.Owner,
			Roles: []string{
				gardencore.ProjectMemberAdmin,
				gardencore.ProjectMemberOwner,
			},
		})
		return
	}
}

// ensureOwnerHasOwnerAndAdminRole ensures that the member has the admin and owner role
func ensureOwnerHasOwnerAndAdminRole(project *gardencore.Project) {
	owner := project.Spec.Owner
	if owner == nil {
		return
	}
	memberIndex := slices.IndexFunc(project.Spec.Members, func(member gardencore.ProjectMember) bool {
		return SubjectsEqual(member.Subject, *owner)
	})
	if memberIndex == -1 {
		return
	}

	rolesOfOwner := project.Spec.Members[memberIndex].Roles
	if !slices.Contains(rolesOfOwner, gardencore.ProjectMemberAdmin) {
		rolesOfOwner = append(rolesOfOwner, gardencore.ProjectMemberAdmin)
	}
	if !slices.Contains(rolesOfOwner, gardencore.ProjectMemberOwner) {
		rolesOfOwner = append(rolesOfOwner, gardencore.ProjectMemberOwner)
	}
	project.Spec.Members[memberIndex].Roles = rolesOfOwner
}

// ensureOwnerUnique ensures that the owner role is unique to one member
func ensureOwnerUnique(project *gardencore.Project) {
	if project.Spec.Owner == nil {
		return
	}
	for i := range project.Spec.Members {
		member := &project.Spec.Members[i]
		if !SubjectsEqual(member.Subject, *project.Spec.Owner) {
			member.Roles = slices.DeleteFunc(member.Roles, func(role string) bool { return role == gardencore.ProjectMemberOwner })
		}
	}
}
