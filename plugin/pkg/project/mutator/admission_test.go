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
			})

			It("should default project owner to the member with the owner role", func() {
				memberOwner := rbacv1.Subject{
					APIGroup: rbacv1.GroupName,
					Kind:     rbacv1.UserKind,
					Name:     "bar",
				}
				project.Spec.Members = []core.ProjectMember{{
					Subject: memberOwner,
					Roles:   []string{core.ProjectMemberOwner},
				}}

				Expect(admissionHandler.Admit(context.TODO(), attrs, nil)).To(Succeed())

				Expect(project.Spec.Owner).To(Equal(&memberOwner))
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
		It("should handle CREATE operations only", func() {
			dr := New()
			Expect(dr.Handles(admission.Create)).To(BeTrue())
			Expect(dr.Handles(admission.Update)).To(BeFalse())
			Expect(dr.Handles(admission.Connect)).To(BeFalse())
			Expect(dr.Handles(admission.Delete)).To(BeFalse())
		})
	})
})
