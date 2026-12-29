// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package mutator_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authentication/user"

	"github.com/gardener/gardener/pkg/api/core/validation"
	"github.com/gardener/gardener/pkg/apis/core"
	. "github.com/gardener/gardener/plugin/pkg/project/mutator"
)

var _ = Describe("Admission", func() {
	Describe("#Admit", func() {
		var (
			project          core.Project
			admissionHandler admission.MutationInterface
			attrs            admission.Attributes

			projectName = "my-project"
			projectBase = core.Project{
				ObjectMeta: metav1.ObjectMeta{
					Name: projectName,
				},
			}

			userInfo user.Info
		)

		BeforeEach(func() {
			admissionHandler = New()

			project = projectBase

			userInfo = &user.DefaultInfo{Name: "foo"}
		})

		When("project is created", func() {
			BeforeEach(func() {
				attrs = admission.NewAttributesRecord(&project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
			})

			It("should maintain createdBy and project owner", func() {
				Expect(admissionHandler.Admit(context.TODO(), attrs, nil)).To(Succeed())

				Expect(project.Spec.CreatedBy).To(Equal(&rbacv1.Subject{
					APIGroup: "rbac.authorization.k8s.io",
					Kind:     "User",
					Name:     userInfo.GetName(),
				}))

				Expect(project.Spec.Owner).To(Equal(&rbacv1.Subject{
					APIGroup: "rbac.authorization.k8s.io",
					Kind:     "User",
					Name:     userInfo.GetName(),
				}))

				Expect(project.Spec.Members).To(ConsistOf(core.ProjectMember{
					Subject: rbacv1.Subject{
						APIGroup: "rbac.authorization.k8s.io",
						Kind:     "User",
						Name:     userInfo.GetName(),
					},
					Roles: []string{
						core.ProjectMemberAdmin,
						core.ProjectMemberOwner,
					},
				}))
			})

			It("should not overwrite project owner", func() {
				project.Spec.Owner = &rbacv1.Subject{
					APIGroup: "rbac.authorization.k8s.io",
					Kind:     "User",
					Name:     "bar",
				}

				Expect(admissionHandler.Admit(context.TODO(), attrs, nil)).To(Succeed())

				Expect(project.Spec.Owner).To(Equal(&rbacv1.Subject{
					APIGroup: "rbac.authorization.k8s.io",
					Kind:     "User",
					Name:     "bar",
				}))
			})

			It("should assign admin and owner roles to an owner who is already a viewer", func() {
				owner := rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "bar"}
				project.Spec.Owner = &owner
				project.Spec.Members = []core.ProjectMember{{Subject: owner, Roles: []string{core.ProjectMemberViewer}}}

				Expect(admissionHandler.Admit(context.TODO(), attrs, nil)).To(Succeed())

				Expect(project.Spec.Owner).To(Equal(&owner))
				Expect(project.Spec.Members).To(ConsistOf(core.ProjectMember{
					Subject: owner,
					Roles:   []string{core.ProjectMemberViewer, core.ProjectMemberAdmin, core.ProjectMemberOwner},
				}))
				Expect(validation.ValidateProject(&project)).To(BeEmpty())
			})
		})

		When("project is updated", func() {
			BeforeEach(func() {
				attrs = admission.NewAttributesRecord(&project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
			})

			It("should add project owner to members", func() {
				projectOwner := core.ProjectMember{
					Subject: rbacv1.Subject{
						APIGroup: "rbac.authorization.k8s.io",
						Kind:     "User",
						Name:     "foo",
					},
					Roles: []string{
						core.ProjectMemberAdmin,
						core.ProjectMemberOwner,
					},
				}

				projectMemberBar := core.ProjectMember{
					Subject: rbacv1.Subject{
						APIGroup: "rbac.authorization.k8s.io",
						Kind:     "User",
						Name:     "bar",
					},
					Roles: []string{
						core.ProjectMemberViewer,
					},
				}

				project.Spec.Owner = &projectOwner.Subject
				project.Spec.Members = []core.ProjectMember{projectMemberBar}

				Expect(admissionHandler.Admit(context.TODO(), attrs, nil)).To(Succeed())

				Expect(project.Spec.Members).To(ConsistOf(projectMemberBar, projectOwner))
			})

			It("should not re-add owner as member", func() {
				projectOwner := core.ProjectMember{
					Subject: rbacv1.Subject{
						APIGroup: "rbac.authorization.k8s.io",
						Kind:     "User",
						Name:     "foo",
					},
					Roles: []string{
						core.ProjectMemberAdmin,
						core.ProjectMemberOwner,
					},
				}

				project.Spec.Owner = &projectOwner.Subject
				project.Spec.Members = []core.ProjectMember{projectOwner}

				Expect(admissionHandler.Admit(context.TODO(), attrs, nil)).To(Succeed())

				Expect(project.Spec.Members).To(ConsistOf(projectOwner))
			})

			It("should transfer the owner role to an existing viewer while preserving other roles", func() {
				oldOwner := rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "foo"}
				newOwner := rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "bar"}
				project.Spec.Owner = &oldOwner
				project.Spec.Members = []core.ProjectMember{
					{Subject: oldOwner, Roles: []string{core.ProjectMemberAdmin, core.ProjectMemberOwner, core.ProjectMemberUserAccessManager}},
					{Subject: newOwner, Roles: []string{core.ProjectMemberViewer}},
				}
				oldProject := project.DeepCopy()
				project.ResourceVersion = "1"
				project.Spec.Owner = &newOwner
				attrs = admission.NewAttributesRecord(&project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)

				Expect(admissionHandler.Admit(context.TODO(), attrs, nil)).To(Succeed())

				Expect(project.Spec.Owner).To(Equal(&newOwner))
				Expect(project.Spec.Members).To(ConsistOf(
					core.ProjectMember{Subject: oldOwner, Roles: []string{core.ProjectMemberAdmin, core.ProjectMemberUserAccessManager}},
					core.ProjectMember{Subject: newOwner, Roles: []string{core.ProjectMemberViewer, core.ProjectMemberAdmin, core.ProjectMemberOwner}},
				))
				Expect(oldProject.Spec.Owner).To(Equal(&oldOwner))
				Expect(oldProject.Spec.Members[0].Roles).To(ContainElement(core.ProjectMemberOwner))
				Expect(validation.ValidateProjectUpdate(&project, oldProject)).To(BeEmpty())
			})
		})
	})

	Describe("#Register", func() {
		It("should register the plugin", func() {
			plugins := admission.NewPlugins()
			Register(plugins)

			registered := plugins.Registered()
			Expect(registered).To(HaveLen(1))
			Expect(registered).To(ContainElement("ProjectMutator"))
		})
	})

	Describe("#New", func() {
		It("should handle CREATE and UPDATE operations", func() {
			dr := New()
			Expect(dr.Handles(admission.Create)).To(BeTrue())
			Expect(dr.Handles(admission.Update)).To(BeTrue())
			Expect(dr.Handles(admission.Connect)).To(BeFalse())
			Expect(dr.Handles(admission.Delete)).To(BeFalse())
		})
	})
})
