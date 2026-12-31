// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation_test

import (
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	gomegatypes "github.com/onsi/gomega/types"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"

	. "github.com/gardener/gardener/pkg/api/core/validation"
	"github.com/gardener/gardener/pkg/apis/core"
)

var _ = Describe("Project Validation Tests", func() {
	Describe("#ValidateProject, #ValidateProjectUpdate", func() {
		var project *core.Project

		BeforeEach(func() {
			project = &core.Project{
				ObjectMeta: metav1.ObjectMeta{
					Name: "project-1",
				},
				Spec: core.ProjectSpec{
					CreatedBy: &rbacv1.Subject{
						APIGroup: "rbac.authorization.k8s.io",
						Kind:     rbacv1.UserKind,
						Name:     "john.doe@example.com",
					},
					Owner: &rbacv1.Subject{
						APIGroup: "rbac.authorization.k8s.io",
						Kind:     rbacv1.UserKind,
						Name:     "john.doe@example.com",
					},
					Members: []core.ProjectMember{
						{
							Subject: rbacv1.Subject{
								APIGroup: "rbac.authorization.k8s.io",
								Kind:     rbacv1.UserKind,
								Name:     "alice.doe@example.com",
							},
							Roles: []string{core.ProjectMemberAdmin},
						},
						{
							Subject: rbacv1.Subject{
								APIGroup: "rbac.authorization.k8s.io",
								Kind:     rbacv1.UserKind,
								Name:     "bob.doe@example.com",
							},
							Roles: []string{core.ProjectMemberViewer, core.ProjectMemberUserAccessManager},
						},
						{
							Subject: rbacv1.Subject{
								APIGroup: rbacv1.GroupName,
								Kind:     rbacv1.UserKind,
								Name:     "john.doe@example.com",
							},
							Roles: []string{core.ProjectMemberAdmin, core.ProjectMemberOwner},
						},
					},
				},
			}
		})

		It("should not return any errors", func() {
			errorList := ValidateProject(project)

			Expect(errorList).To(BeEmpty())
		})

		DescribeTable("Project metadata",
			func(objectMeta metav1.ObjectMeta, matcher gomegatypes.GomegaMatcher) {
				project.ObjectMeta = objectMeta

				errorList := ValidateProject(project)

				Expect(errorList).To(matcher)
			},

			Entry("should forbid Project with empty metadata",
				metav1.ObjectMeta{},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("metadata.name"),
				}))),
			),
			Entry("should forbid Project with empty name",
				metav1.ObjectMeta{Name: ""},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("metadata.name"),
				}))),
			),
			Entry("should allow Project with '.' in the name",
				metav1.ObjectMeta{Name: "project.a"},
				BeEmpty(),
			),
			Entry("should forbid Project with '_' in the name (not a DNS-1123 subdomain)",
				metav1.ObjectMeta{Name: "project_a"},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("metadata.name"),
				}))),
			),
			Entry("should forbid Project having too long names",
				metav1.ObjectMeta{Name: "project-name-too-long"},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeTooLong),
					"Field": Equal("metadata.name"),
				}))),
			),
			Entry("should forbid Project with name containing two consecutive hyphens",
				metav1.ObjectMeta{Name: "in--valid"},
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("metadata.name"),
				}))),
			),
		)

		DescribeTable("Project spec.namespace",
			func(namespace string, matcher gomegatypes.GomegaMatcher) {
				project.Spec.Namespace = new(namespace)

				errorList := ValidateProject(project)

				Expect(errorList).To(matcher)
			},

			Entry("should forbid Project with namespace gardener-system-seed-lease",
				"gardener-system-seed-lease",
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.namespace"),
					"BadValue": Equal("gardener-system-seed-lease"),
					"Detail":   Equal("Project namespaces [gardener-system-seed-lease, gardener-system-shoot-issuer, gardener-system-public] are reserved by Gardener"),
				}))),
			),
			Entry("should forbid Project with namespace gardener-system-shoot-issuer",
				"gardener-system-shoot-issuer",
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.namespace"),
					"BadValue": Equal("gardener-system-shoot-issuer"),
					"Detail":   Equal("Project namespaces [gardener-system-seed-lease, gardener-system-shoot-issuer, gardener-system-public] are reserved by Gardener"),
				}))),
			),
			Entry("should forbid Project with namespace gardener-system-public",
				"gardener-system-public",
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.namespace"),
					"BadValue": Equal("gardener-system-public"),
					"Detail":   Equal("Project namespaces [gardener-system-seed-lease, gardener-system-shoot-issuer, gardener-system-public] are reserved by Gardener"),
				}))),
			),
			Entry("should forbid Project with a non `garden-` prefixed namespace",
				"foo",
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.namespace"),
					"BadValue": Equal("foo"),
					"Detail":   Equal("must start with garden-"),
				}))),
			),
			Entry("should forbid Project with an invalid namespace name",
				"garden-foo%bar",
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.namespace"),
					"BadValue": Equal("garden-foo%bar"),
					"Detail":   Equal(`a lowercase RFC 1123 label must consist of lower case alphanumeric characters or '-', and must start and end with an alphanumeric character (e.g. 'my-name',  or '123-abc', regex used for validation is '[a-z0-9]([-a-z0-9]*[a-z0-9])?')`),
				}))),
			),
			Entry("should allow Project with namespace garden",
				"garden",
				BeEmpty(),
			),
		)

		DescribeTable("Project spec.description",
			func(description *string, matcher gomegatypes.GomegaMatcher) {
				project.Spec.Description = description

				errorList := ValidateProject(project)

				Expect(errorList).To(matcher)
			},
			Entry("should allow unset description",
				nil,
				BeEmpty(),
			),
			Entry("should allow valid description",
				new(`This is a project description, 庭師.`),
				BeEmpty(),
			),
			Entry("should forbid Project with empty description",
				new(""),
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.description"),
				}))),
			),
			Entry("should forbid Project description with special characters",
				new("<foo>"),
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.description"),
				}))),
			),
		)

		It("should allow already accepted invalid project description", func() {
			project.Spec.Description = new("<foo>")
			newProject := prepareProjectForUpdate(project)

			Expect(ValidateProjectUpdate(newProject, project)).To(BeEmpty())
		})

		It("should forbid Project description with special characters when updated", func() {
			project.Spec.Description = new("foo")
			newProject := prepareProjectForUpdate(project)
			newProject.Spec.Description = new("<foo>")

			Expect(ValidateProjectUpdate(newProject, project)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeForbidden),
				"Field": Equal("spec.description"),
			}))))
		})

		DescribeTable("Project spec.purpose",
			func(purpose *string, matcher gomegatypes.GomegaMatcher) {
				project.Spec.Purpose = purpose

				errorList := ValidateProject(project)

				Expect(errorList).To(matcher)
			},
			Entry("should allow unset purpose",
				nil,
				BeEmpty(),
			),
			Entry("should allow valid purpose",
				new(`This is a project purpose, 庭師.`),
				BeEmpty(),
			),
			Entry("should forbid Project with empty purpose",
				new(""),
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.purpose"),
				}))),
			),
			Entry("should forbid Project purpose with special characters",
				new("<foo>"),
				ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.purpose"),
				}))),
			),
		)

		It("should allow already accepted invalid project purpose", func() {
			project.Spec.Purpose = new("<foo>")
			newProject := prepareProjectForUpdate(project)

			Expect(ValidateProjectUpdate(newProject, project)).To(BeEmpty())
		})

		It("should forbid Project purpose with special characters when updated", func() {
			project.Spec.Purpose = new("foo")
			newProject := prepareProjectForUpdate(project)
			newProject.Spec.Purpose = new("<foo>")

			Expect(ValidateProjectUpdate(newProject, project)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeForbidden),
				"Field": Equal("spec.purpose"),
			}))))
		})

		It("should forbid invalid service account usernames", func() {
			project.Spec.Members = append(project.Spec.Members,
				core.ProjectMember{
					Subject: rbacv1.Subject{
						APIGroup: rbacv1.GroupName,
						Kind:     rbacv1.UserKind,
						Name:     "system:serviceaccount:abcd",
					},
				},
			)

			errorList := ValidateProject(project)

			Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal("spec.members[3].name"),
			}))))
		})

		It("should forbid duplicate members", func() {
			project.Spec.Members = append(project.Spec.Members,
				core.ProjectMember{
					Subject: rbacv1.Subject{
						APIGroup: rbacv1.GroupName,
						Kind:     rbacv1.UserKind,
						Name:     "system:serviceaccount:foo:bar",
					},
				},
				core.ProjectMember{
					Subject: rbacv1.Subject{
						Kind:      rbacv1.ServiceAccountKind,
						Name:      "bar",
						Namespace: "foo",
					},
				},
				core.ProjectMember{
					Subject: rbacv1.Subject{
						APIGroup: rbacv1.GroupName,
						Kind:     rbacv1.GroupKind,
						Name:     "baz",
					},
				},
				core.ProjectMember{
					Subject: rbacv1.Subject{
						APIGroup: rbacv1.GroupName,
						Kind:     rbacv1.GroupKind,
						Name:     "baz",
					},
				},
			)

			errorList := ValidateProject(project)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.members[4]"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.members[6]"),
				})),
			))
		})

		It("should not allow duplicate in roles", func() {
			project.Spec.Members[0].Roles = []string{"admin", "admin"}

			errorList := ValidateProject(project)

			Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeDuplicate),
				"Field": Equal("spec.members[0].roles[1]"),
			}))))
		})

		It("should not allow to use unknown roles without extension prefix", func() {
			project.Spec.Members[0].Roles = []string{"unknown-role"}

			errorList := ValidateProject(project)

			Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeNotSupported),
				"Field": Equal("spec.members[0].roles[0]"),
			}))))
		})

		It("should prevent extension roles from being too long", func() {
			project.Spec.Members[0].Roles = []string{"extension:astringthatislongerthan15chars"}

			errorList := ValidateProject(project)

			Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeTooLong),
				"Field": Equal("spec.members[0].roles[0]"),
			}))))
		})

		It("should prevent extension roles from containing invalid characters", func() {
			project.Spec.Members[0].Roles = []string{"extension:/?as"}

			errorList := ValidateProject(project)

			Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal("spec.members[0].roles[0]"),
			}))))
		})

		It("should allow to use unknown roles with extension prefix", func() {
			project.Spec.Members[0].Roles = []string{"extension:unknown-role"}

			errorList := ValidateProject(project)

			Expect(errorList).To(BeEmpty())
		})

		It("should not allow using the owner role more than once", func() {
			project.Spec.Members = project.Spec.Members[:2]
			project.Spec.Owner = project.Spec.Members[0].Subject.DeepCopy()
			project.Spec.Members[0].Roles = append(project.Spec.Members[0].Roles, core.ProjectMemberOwner)
			project.Spec.Members[1].Roles = append(project.Spec.Members[1].Roles, core.ProjectMemberOwner)

			errorList := ValidateProject(project)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.members[1].roles[2]"),
					"Detail": Equal("cannot have more than one member having the owner role"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("spec.members[1].roles[2]"),
					"Detail": Equal("the owner role may only be assigned to the subject specified in .spec.owner"),
				})),
			))
		})

		It("should require a member with the owner role", func() {
			project.Spec.Members[2].Roles = []string{core.ProjectMemberAdmin}
			Expect(ValidateProject(project)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeForbidden),
				"Field":  Equal("spec.members"),
				"Detail": Equal("must have exactly one member with the owner role"),
			}))))
		})

		It("should require the owner member to also have the admin role", func() {
			project.Spec.Members[2].Roles = []string{core.ProjectMemberOwner}
			Expect(ValidateProject(project)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeForbidden),
				"Field":  Equal("spec.members[2].roles"),
				"Detail": Equal("the owner member must also have the admin role"),
			}))))
		})

		It("should require the owner role to match spec.owner", func() {
			project.Spec.Owner = project.Spec.Members[0].Subject.DeepCopy()
			Expect(ValidateProject(project)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeForbidden),
				"Field":  Equal("spec.members[2].roles[1]"),
				"Detail": Equal("the owner role may only be assigned to the subject specified in .spec.owner"),
			}))))
		})

		DescribeTable("should accept ServiceAccount owner across ServiceAccount and User representations",
			func(ownerSubject, memberSubject rbacv1.Subject) {
				project.Spec.Owner = &ownerSubject
				project.Spec.Members[2] = core.ProjectMember{
					Subject: memberSubject,
					Roles:   []string{core.ProjectMemberAdmin, core.ProjectMemberOwner},
				}
				Expect(ValidateProject(project)).To(BeEmpty())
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

		It("should allow updates of projects which already had no valid owner member", func() {
			project.Spec.Members[2].Roles = []string{core.ProjectMemberAdmin}
			newProject := prepareProjectForUpdate(project)
			newProject.Spec.Members[0].Roles = []string{core.ProjectMemberViewer}

			Expect(ValidateProjectUpdate(newProject, project)).To(BeEmpty())
		})

		It("should allow updates of projects whose owner member already lacked the admin role", func() {
			project.Spec.Members[2].Roles = []string{core.ProjectMemberOwner}
			newProject := prepareProjectForUpdate(project)
			newProject.Spec.Members[0].Roles = []string{core.ProjectMemberViewer}

			Expect(ValidateProjectUpdate(newProject, project)).To(BeEmpty())
		})

		It("should allow updates of projects which already had no owner", func() {
			project.Spec.Owner = nil
			newProject := prepareProjectForUpdate(project)
			newProject.Spec.Members[0].Roles = []string{core.ProjectMemberViewer}

			Expect(ValidateProjectUpdate(newProject, project)).To(BeEmpty())
		})

		It("should forbid updates which remove the owner member of a valid project", func() {
			newProject := prepareProjectForUpdate(project)
			newProject.Spec.Members[2].Roles = []string{core.ProjectMemberAdmin}

			Expect(ValidateProjectUpdate(newProject, project)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeForbidden),
				"Field":  Equal("spec.members"),
				"Detail": Equal("must have exactly one member with the owner role"),
			}))))
		})

		It("should forbid updates which remove the admin role from the owner member of a valid project", func() {
			newProject := prepareProjectForUpdate(project)
			newProject.Spec.Members[2].Roles = []string{core.ProjectMemberOwner}

			Expect(ValidateProjectUpdate(newProject, project)).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeForbidden),
				"Field":  Equal("spec.members[2].roles"),
				"Detail": Equal("the owner member must also have the admin role"),
			}))))
		})

		DescribeTable("subject validation",
			func(apiGroup, kind, name, namespace string, expectType field.ErrorType, field string) {
				subject := rbacv1.Subject{
					APIGroup:  apiGroup,
					Kind:      kind,
					Name:      name,
					Namespace: namespace,
				}

				project.Spec.Owner = &subject
				project.Spec.CreatedBy = &subject
				project.Spec.Members = []core.ProjectMember{
					{
						Subject: subject,
						Roles:   []string{core.ProjectMemberAdmin, core.ProjectMemberOwner},
					},
				}

				errList := ValidateProject(project)

				Expect(errList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(expectType),
					"Field": Equal(fmt.Sprintf("spec.owner.%s", field)),
				})), PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(expectType),
					"Field": Equal(fmt.Sprintf("spec.createdBy.%s", field)),
				})), PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(expectType),
					"Field": Equal(fmt.Sprintf("spec.members[0].%s", field)),
				}))))
			},

			// general
			Entry("empty name", "rbac.authorization.k8s.io", rbacv1.UserKind, "", "", field.ErrorTypeRequired, "name"),
			Entry("unknown kind", "rbac.authorization.k8s.io", "unknown", "foo", "", field.ErrorTypeNotSupported, "kind"),

			// serviceaccounts
			Entry("invalid api group name", "apps/v1beta1", rbacv1.ServiceAccountKind, "foo", "default", field.ErrorTypeNotSupported, "apiGroup"),
			Entry("invalid name", "", rbacv1.ServiceAccountKind, "foo-", "default", field.ErrorTypeInvalid, "name"),
			Entry("no namespace", "", rbacv1.ServiceAccountKind, "foo", "", field.ErrorTypeRequired, "namespace"),
			Entry("invalid namespace", "", rbacv1.ServiceAccountKind, "foo", "foo%bar", field.ErrorTypeInvalid, "namespace"),

			// users
			Entry("invalid api group name", "rbac.authorization.invalid", rbacv1.UserKind, "john.doe@example.com", "", field.ErrorTypeNotSupported, "apiGroup"),
			Entry("namespace set", "rbac.authorization.k8s.io", rbacv1.UserKind, "john.doe@example.com", "garden", field.ErrorTypeForbidden, "namespace"),

			// groups
			Entry("invalid api group name", "rbac.authorization.invalid", rbacv1.GroupKind, "groupname", "", field.ErrorTypeNotSupported, "apiGroup"),
			Entry("namespace set", "rbac.authorization.k8s.io", rbacv1.GroupKind, "groupname", "garden", field.ErrorTypeForbidden, "namespace"),
		)

		It("should forbid invalid tolerations", func() {
			tolerations := []core.Toleration{
				{},
				{Key: "foo"},
				{Key: "foo"},
				{Key: "bar", Value: new("baz")},
				{Key: "bar", Value: new("baz")},
				{Key: "baz"},
				{Key: "baz", Value: new("baz")},
				{Key: "!nvalid", Value: new("va!ue")},
				{Key: strings.Repeat("n", 64)},
			}
			project.Spec.Tolerations = &core.ProjectTolerations{
				Defaults:  tolerations,
				Whitelist: tolerations,
			}

			errorList := ValidateProject(project)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.tolerations.defaults[0].key"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.tolerations.defaults[2]"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.tolerations.defaults[4]"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.tolerations.defaults[6]"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.tolerations.defaults[7].key"),
					"BadValue": Equal("!nvalid"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.tolerations.defaults[7].value"),
					"BadValue": Equal("va!ue"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.tolerations.defaults[8].key"),
					"BadValue": Equal(strings.Repeat("n", 64)),
					"Detail":   Equal("name part must be no more than 63 bytes"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeRequired),
					"Field": Equal("spec.tolerations.whitelist[0].key"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.tolerations.whitelist[2]"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.tolerations.whitelist[4]"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeDuplicate),
					"Field": Equal("spec.tolerations.whitelist[6]"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.tolerations.whitelist[7].key"),
					"BadValue": Equal("!nvalid"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.tolerations.whitelist[7].value"),
					"BadValue": Equal("va!ue"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":     Equal(field.ErrorTypeInvalid),
					"Field":    Equal("spec.tolerations.whitelist[8].key"),
					"BadValue": Equal(strings.Repeat("n", 64)),
					"Detail":   Equal("name part must be no more than 63 bytes"),
				})),
			))
		})

		It("should forbid using a default toleration which is not in the whitelist", func() {
			project.Spec.Tolerations = &core.ProjectTolerations{
				Defaults: []core.Toleration{{Key: "foo"}},
			}

			errorList := ValidateProject(project)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.tolerations.defaults[0]"),
				})),
			))
		})

		Context("dual approval for deletion config", func() {
			It("should forbid empty resources", func() {
				project.Spec.DualApprovalForDeletion = append(project.Spec.DualApprovalForDeletion, core.DualApprovalForDeletion{})

				Expect(ValidateProject(project)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("spec.dualApprovalForDeletion[0].resource"),
					})),
				))
			})

			It("should forbid unsupported resources", func() {
				project.Spec.DualApprovalForDeletion = append(project.Spec.DualApprovalForDeletion, core.DualApprovalForDeletion{
					Resource: "foos",
				})

				Expect(ValidateProject(project)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeNotSupported),
						"Field": Equal("spec.dualApprovalForDeletion[0].resource"),
					})),
				))
			})

			It("should forbid duplicate resources", func() {
				project.Spec.DualApprovalForDeletion = append(project.Spec.DualApprovalForDeletion,
					core.DualApprovalForDeletion{Resource: "shoots"},
					core.DualApprovalForDeletion{Resource: "shoots"},
				)

				Expect(ValidateProject(project)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeDuplicate),
						"Field": Equal("spec.dualApprovalForDeletion[1].resource"),
					})),
				))
			})

			It("should forbid invalid label selectors", func() {
				project.Spec.DualApprovalForDeletion = append(project.Spec.DualApprovalForDeletion, core.DualApprovalForDeletion{
					Resource: "shoots",
					Selector: metav1.LabelSelector{MatchLabels: map[string]string{"foo": "no/slash/allowed"}},
				})

				Expect(ValidateProject(project)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("spec.dualApprovalForDeletion[0].selector.matchLabels"),
					})),
				))
			})

			It("should allow valid configurations", func() {
				project.Spec.DualApprovalForDeletion = append(project.Spec.DualApprovalForDeletion, core.DualApprovalForDeletion{
					Resource:               "shoots",
					Selector:               metav1.LabelSelector{MatchLabels: map[string]string{}},
					IncludeServiceAccounts: new(false),
				})

				Expect(ValidateProject(project)).To(BeEmpty())
			})
		})

		DescribeTable("namespace immutability",
			func(oldNamespace, newNamespace *string, matcher gomegatypes.GomegaMatcher) {
				project.Spec.Namespace = oldNamespace
				newProject := prepareProjectForUpdate(project)
				newProject.Spec.Namespace = newNamespace

				errList := ValidateProjectUpdate(newProject, project)

				Expect(errList).To(matcher)
			},

			Entry("namespace change w/ preset namespace", new("garden-dev"), new("garden-core"), ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal("spec.namespace"),
			})))),
			Entry("namespace change w/o preset namespace", nil, new("garden-core"), BeEmpty()),
			Entry("no change (both unset)", nil, nil, BeEmpty()),
			Entry("no change (same value)", new("garden-dev"), new("garden-dev"), BeEmpty()),
		)

		It("should forbid Project updates trying to change the createdBy field", func() {
			newProject := prepareProjectForUpdate(project)
			newProject.Spec.CreatedBy.Name = "some-other-user"

			errorList := ValidateProjectUpdate(newProject, project)

			Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal("spec.createdBy"),
			}))))
		})

		It("should forbid Project updates trying to change the createdBy field", func() {
			newProject := prepareProjectForUpdate(project)
			newProject.Spec.CreatedBy.Name = "some-other-user"

			errorList := ValidateProjectUpdate(newProject, project)

			Expect(errorList).To(ConsistOf(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal("spec.createdBy"),
			}))))
		})

		It("should forbid Project updates trying to reset the owner field", func() {
			newProject := prepareProjectForUpdate(project)
			newProject.Spec.Owner = nil

			errorList := ValidateProjectUpdate(newProject, project)

			Expect(errorList).To(ConsistOf(
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeInvalid),
					"Field": Equal("spec.owner"),
				})),
				PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeForbidden),
					"Field": Equal("spec.members[2].roles[1]"),
				})),
			))
		})
	})
})

func prepareProjectForUpdate(project *core.Project) *core.Project {
	p := project.DeepCopy()
	p.ResourceVersion = "1"
	return p
}
