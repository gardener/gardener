// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package helper_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/gardener/gardener/pkg/api/core/helper"
	"github.com/gardener/gardener/pkg/apis/core"
)

var _ = Describe("Project", func() {
	Describe("#CanonicalizeSubject", func() {
		DescribeTable("should canonicalize ServiceAccount subjects represented as Users",
			func(input, expected rbacv1.Subject) {
				Expect(helper.CanonicalizeSubject(input)).To(Equal(expected))
			},
			Entry("ServiceAccount as User",
				rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-demo:robot"},
				rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-demo", Name: "robot"},
			),
			Entry("ServiceAccount as User without APIGroup",
				rbacv1.Subject{Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-demo:robot"},
				rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-demo", Name: "robot"},
			),
			Entry("ServiceAccount",
				rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-demo", Name: "robot"},
				rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-demo", Name: "robot"},
			),
			Entry("human User",
				rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "alice"},
				rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "alice"},
			),
			Entry("Group",
				rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "system:serviceaccounts:garden-demo"},
				rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "system:serviceaccounts:garden-demo"},
			),
			Entry("malformed ServiceAccount username",
				rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-demo"},
				rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-demo"},
			),
		)
	})

	Describe("#SubjectsEqual", func() {
		It("should treat ServiceAccount subjects in ServiceAccount and User forms as equal", func() {
			saSubject := rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-demo", Name: "robot"}
			saUserSubject := rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-demo:robot"}
			otherSASubject := rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-other", Name: "robot"}

			Expect(helper.SubjectsEqual(saSubject, saUserSubject)).To(BeTrue())
			Expect(helper.SubjectsEqual(saUserSubject, saSubject)).To(BeTrue())
			Expect(helper.SubjectsEqual(saSubject, otherSASubject)).To(BeFalse())
		})
	})

	Describe("#NormalizeProjectOwner", func() {
		var owner, other rbacv1.Subject

		BeforeEach(func() {
			owner = rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "owner"}
			other = rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "other"}
		})

		DescribeTable("should synchronize ownership and preserve other roles",
			func(ownerPresent bool, ownerRoles []string) {
				project := &core.Project{Spec: core.ProjectSpec{
					Owner: &owner,
					Members: []core.ProjectMember{{
						Subject: other,
						Roles:   []string{core.ProjectMemberAdmin, core.ProjectMemberOwner, core.ProjectMemberUserAccessManager},
					}},
				}}
				if ownerPresent {
					project.Spec.Members = append(project.Spec.Members, core.ProjectMember{Subject: owner, Roles: ownerRoles})
				}

				helper.NormalizeProjectOwner(project)

				Expect(project.Spec.Owner).To(Equal(&owner))
				Expect(project.Spec.Members).To(HaveLen(2))
				Expect(project.Spec.Members[0]).To(Equal(core.ProjectMember{
					Subject: other,
					Roles:   []string{core.ProjectMemberAdmin, core.ProjectMemberUserAccessManager},
				}))
				Expect(project.Spec.Members[1].Subject).To(Equal(owner))
				Expect(project.Spec.Members[1].Roles).To(ContainElements(core.ProjectMemberAdmin, core.ProjectMemberOwner))
				if ownerPresent {
					Expect(project.Spec.Members[1].Roles).To(ContainElements(ownerRoles))
				}

				normalized := project.DeepCopy()
				helper.NormalizeProjectOwner(project)
				Expect(project).To(Equal(normalized))
			},
			Entry("missing owner membership", false, nil),
			Entry("existing owner without roles", true, nil),
			Entry("existing viewer", true, []string{core.ProjectMemberViewer}),
			Entry("already normalized owner", true, []string{core.ProjectMemberAdmin, core.ProjectMemberOwner}),
		)

		DescribeTable("should match ServiceAccount owner across ServiceAccount and User representations without duplicating members",
			func(ownerSubject, memberSubject rbacv1.Subject) {
				project := &core.Project{Spec: core.ProjectSpec{
					Owner: &ownerSubject,
					Members: []core.ProjectMember{
						{Subject: other, Roles: []string{core.ProjectMemberAdmin, core.ProjectMemberOwner}},
						{Subject: memberSubject, Roles: []string{core.ProjectMemberViewer}},
					},
				}}

				helper.NormalizeProjectOwner(project)

				Expect(project.Spec.Members).To(Equal([]core.ProjectMember{
					{Subject: other, Roles: []string{core.ProjectMemberAdmin}},
					{Subject: memberSubject, Roles: []string{core.ProjectMemberViewer, core.ProjectMemberAdmin, core.ProjectMemberOwner}},
				}))
			},
			Entry("User owner with ServiceAccount member",
				rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-demo:robot"},
				rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-demo", Name: "robot"},
			),
			Entry("ServiceAccount owner with User member",
				rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-demo", Name: "robot"},
				rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-demo:robot"},
			),
		)

		It("should leave a project without spec.owner unchanged", func() {
			project := &core.Project{Spec: core.ProjectSpec{Members: []core.ProjectMember{{Subject: other, Roles: []string{core.ProjectMemberOwner}}}}}
			original := project.DeepCopy()
			helper.NormalizeProjectOwner(project)
			Expect(project).To(Equal(original))
		})
	})
})
