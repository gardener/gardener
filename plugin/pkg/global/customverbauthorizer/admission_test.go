// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package customverbauthorizer_test

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	gomegatypes "github.com/onsi/gomega/types"
	"go.uber.org/mock/gomock"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/admission"
	servieaccount "k8s.io/apiserver/pkg/authentication/serviceaccount"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/gardener/gardener/pkg/apis/core"
	"github.com/gardener/gardener/pkg/apis/core/v1beta1"
	projectregistry "github.com/gardener/gardener/pkg/apiserver/registry/core/project"
	gardencoreinformers "github.com/gardener/gardener/pkg/client/core/informers/externalversions"
	. "github.com/gardener/gardener/plugin/pkg/global/customverbauthorizer"
	projectmutator "github.com/gardener/gardener/plugin/pkg/project/mutator"
	mockauthorizer "github.com/gardener/gardener/third_party/mock/apiserver/authorization/authorizer"
)

var _ = Describe("customverbauthorizer", func() {
	var auth *mockauthorizer.MockAuthorizer

	BeforeEach(func() {
		ctrl := gomock.NewController(GinkgoT())
		auth = mockauthorizer.NewMockAuthorizer(ctrl)
	})

	Describe("#Validate", func() {
		var (
			ctx = context.Background()

			attrs               admission.Attributes
			admissionHandler    *projectMutatingAuthorizer
			coreInformerFactory gardencoreinformers.SharedInformerFactory

			userInfo            user.Info
			authorizeAttributes authorizer.AttributesRecord
		)

		BeforeEach(func() {
			admissionHandler = &projectMutatingAuthorizer{CustomVerbAuthorizer: New()}
			admissionHandler.SetAuthorizer(auth)
			admissionHandler.AssignReadyFunc(func() bool { return true })
			coreInformerFactory = gardencoreinformers.NewSharedInformerFactory(nil, 0)
			admissionHandler.SetCoreInformerFactory(coreInformerFactory)
			userInfo = &user.DefaultInfo{Name: "foo"}
		})

		Context("Projects", func() {
			var (
				project *core.Project
			)

			BeforeEach(func() {
				project = &core.Project{
					ObjectMeta: metav1.ObjectMeta{
						Name: "dummy",
					},
				}

				authorizeAttributes = authorizer.AttributesRecord{
					User:            userInfo,
					APIGroup:        "core.gardener.cloud",
					Name:            project.Name,
					ResourceRequest: true,
					Resource:        "projects",
				}
			})

			It("should do nothing because the resource is not Project", func() {
				attrs = admission.NewAttributesRecord(nil, nil, core.Kind("Foo").WithVersion("version"), "", project.Name, core.Resource("foos").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)
				err := admissionHandler.Validate(ctx, attrs, nil)
				Expect(err).NotTo(HaveOccurred())
			})

			DescribeTable("should allow unrelated updates while normalizing legacy ownership without modifying the old object",
				func(ownerPresent, otherOwnerRole bool) {
					project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "owner"}
					project.Spec.Members = []core.ProjectMember{{
						Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()},
						Roles:   []string{core.ProjectMemberAdmin},
					}}
					if ownerPresent {
						project.Spec.Members = append(project.Spec.Members, core.ProjectMember{Subject: *project.Spec.Owner, Roles: []string{core.ProjectMemberAdmin}})
					}
					if otherOwnerRole {
						project.Spec.Members = append(project.Spec.Members, core.ProjectMember{
							Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "other"},
							Roles:   []string{core.ProjectMemberAdmin, core.ProjectMemberOwner},
						})
					}
					oldProject := project.DeepCopy()
					original := oldProject.DeepCopy()
					project.Spec.Description = new("updated description")
					attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)

					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					Expect(oldProject).To(Equal(original))
				},
				Entry("owner without the owner role", true, false),
				Entry("missing owner membership", false, false),
				Entry("owner role assigned to another member", true, true),
			)

			It("should ignore subresource updates even when legacy ownership is not normalized", func() {
				project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "owner"}
				project.Spec.Members = []core.ProjectMember{{
					Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "other"},
					Roles:   []string{core.ProjectMemberAdmin, core.ProjectMemberOwner},
				}}
				oldProject := project.DeepCopy()
				project.Status.Phase = core.ProjectReady
				attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "status", admission.Update, &metav1.UpdateOptions{}, false, userInfo)

				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})

			Context("modify-spec-tolerations-whitelist verb", func() {
				BeforeEach(func() {
					authorizeAttributes.Verb = CustomVerbModifyProjectTolerationsWhitelist
				})

				It("should always allow creating a project without whitelist tolerations", func() {
					attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})

				Describe("permissions granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionAllow, "", nil)
					})

					It("should allow creating a project with whitelist tolerations", func() {
						project.Spec.Tolerations = &core.ProjectTolerations{Whitelist: []core.Toleration{{Key: "foo"}}}

						attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow updating a project's whitelist tolerations", func() {
						project.Spec.Tolerations = &core.ProjectTolerations{Whitelist: []core.Toleration{{Key: "foo"}}}
						oldProject := project.DeepCopy()
						project.Spec.Tolerations.Whitelist = append(project.Spec.Tolerations.Whitelist, core.Toleration{Key: "bar"})

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow removing a project's whitelist tolerations", func() {
						project.Spec.Tolerations = &core.ProjectTolerations{Whitelist: []core.Toleration{{Key: "foo"}}}
						oldProject := project.DeepCopy()
						project.Spec.Tolerations.Whitelist = nil

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})
				})

				Describe("permissions not granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)
					})

					It("should forbid creating a project with whitelist tolerations", func() {
						project.Spec.Tolerations = &core.ProjectTolerations{Whitelist: []core.Toleration{{Key: "foo"}}}

						attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})

					It("should forbid updating a project's whitelist tolerations", func() {
						project.Spec.Tolerations = &core.ProjectTolerations{Whitelist: []core.Toleration{{Key: "foo"}}}
						oldProject := project.DeepCopy()
						project.Spec.Tolerations.Whitelist = append(project.Spec.Tolerations.Whitelist, core.Toleration{Key: "bar"})

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})

					It("should forbid removing a project's whitelist tolerations", func() {
						project.Spec.Tolerations = &core.ProjectTolerations{Whitelist: []core.Toleration{{Key: "foo"}}}
						oldProject := project.DeepCopy()
						project.Spec.Tolerations.Whitelist = nil

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})
				})
			})

			Context("manage-members verb", func() {
				BeforeEach(func() {
					authorizeAttributes.Verb = CustomVerbProjectManageMembers
				})

				var (
					owner                       rbacv1.Subject
					projectMembersWithHumans    []core.ProjectMember
					projectMembersWithoutHumans []core.ProjectMember
				)

				BeforeEach(func() {
					owner = rbacv1.Subject{
						APIGroup: rbacv1.GroupName,
						Kind:     rbacv1.UserKind,
						Name:     "owner",
					}
					projectMembersWithHumans = []core.ProjectMember{
						{
							Subject: owner,
						},
						{
							Subject: rbacv1.Subject{
								APIGroup: rbacv1.GroupName,
								Kind:     rbacv1.UserKind,
								Name:     "foo",
							},
						},
						{
							Subject: rbacv1.Subject{
								APIGroup: rbacv1.GroupName,
								Kind:     rbacv1.GroupKind,
								Name:     "bar",
							},
						},
					}
					projectMembersWithoutHumans = []core.ProjectMember{
						{
							Subject: rbacv1.Subject{
								APIGroup: "",
								Kind:     rbacv1.ServiceAccountKind,
								Name:     "foo",
							},
						},
						{
							Subject: rbacv1.Subject{
								APIGroup: rbacv1.GroupName,
								Kind:     rbacv1.UserKind,
								Name:     servieaccount.ServiceAccountUsernamePrefix + "foo:bar",
							},
						},
					}
					project.Spec.Owner = &owner
				})

				It("should always allow creating a project without members", func() {
					attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})

				It("should always allow creating a project with only owner as member", func() {
					project.Spec.Owner = &owner
					project.Spec.Members = []core.ProjectMember{{Subject: owner}}
					attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})

				It("should always allow adding non-human members to project", func() {
					project.Spec.Members = projectMembersWithHumans
					oldProject := project.DeepCopy()
					project.Spec.Members = append(projectMembersWithHumans, projectMembersWithoutHumans...)

					attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})

				Describe("permissions granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionAllow, "", nil).AnyTimes()
					})

					Context("CREATE", func() {
						It("should allow creating a project with human members if creator=owner", func() {
							project.Spec.Members = projectMembersWithHumans
							project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()}
							attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})

						It("should allow creating a project without human members if creator=owner", func() {
							project.Spec.Members = projectMembersWithoutHumans
							project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()}
							attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})

						It("should allow creating a project with owner plus additional human members", func() {
							project.Spec.Owner = &owner
							project.Spec.Members = append([]core.ProjectMember{{Subject: owner}}, projectMembersWithHumans...)
							attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})
					})

					Context("UPDATE", func() {
						It("should allow to add human users", func() {
							project.Spec.Members = projectMembersWithoutHumans
							oldProject := project.DeepCopy()
							project.Spec.Members = append(projectMembersWithoutHumans, projectMembersWithHumans...)

							attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})

						It("should allow to remove human users", func() {
							project.Spec.Members = projectMembersWithHumans
							oldProject := project.DeepCopy()
							project.Spec.Members = projectMembersWithoutHumans

							attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})
					})
				})

				Describe("permissions not granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil).AnyTimes()
					})

					Context("CREATE", func() {
						It("should allow creating a project without human members if owner=nil (meaning creator=owner)", func() {
							project.Spec.Owner = nil
							project.Spec.Members = projectMembersWithoutHumans
							attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})

						It("should allow creating a project with owner plus additional human members if creator=owner", func() {
							project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()}
							project.Spec.Members = append([]core.ProjectMember{{Subject: owner}}, projectMembersWithHumans...)
							attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})

						It("should allow creating a project with human members if owner=nil (meaning creator=owner)", func() {
							project.Spec.Owner = nil
							project.Spec.Members = projectMembersWithHumans
							attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})

						It("should allow creating a project with human and group members even if creator!=owner", func() {
							project.Spec.Owner = &owner
							project.Spec.Members = projectMembersWithHumans
							attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						})
					})

					Context("UPDATE", func() {
						It("should forbid to add human users even when user=owner without manage-members", func() {
							project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()}
							project.Spec.Members = projectMembersWithoutHumans
							oldProject := project.DeepCopy()
							project.Spec.Members = append(projectMembersWithoutHumans, projectMembersWithHumans...)

							attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
						})

						It("should forbid to remove human users even when user=owner without manage-members", func() {
							project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()}
							project.Spec.Members = projectMembersWithHumans
							oldProject := project.DeepCopy()
							project.Spec.Members = projectMembersWithoutHumans

							attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
						})

						It("should forbid to add human users (user!=owner)", func() {
							project.Spec.Owner = &owner
							project.Spec.Members = projectMembersWithoutHumans
							oldProject := project.DeepCopy()
							project.Spec.Members = append(projectMembersWithoutHumans, projectMembersWithHumans...)

							attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
						})

						It("should forbid to remove human users (user!=owner)", func() {
							project.Spec.Owner = &owner
							project.Spec.Members = projectMembersWithHumans
							oldProject := project.DeepCopy()
							project.Spec.Members = projectMembersWithoutHumans

							attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
						})

						It("should forbid to add groups (user!=owner)", func() {
							project.Spec.Owner = &owner
							project.Spec.Members = projectMembersWithoutHumans
							oldProject := project.DeepCopy()
							project.Spec.Members = append(projectMembersWithoutHumans, core.ProjectMember{Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "baz"}})

							attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
						})

						It("should forbid to remove groups (user!=owner)", func() {
							project.Spec.Owner = &owner
							project.Spec.Members = []core.ProjectMember{{Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "baz"}}}
							oldProject := project.DeepCopy()
							project.Spec.Members = []core.ProjectMember{}

							attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
						})

						It("should trigger authorization check when only member roles are changed (user!=owner)", func() {
							project.Spec.Owner = &owner
							project.Spec.Members = []core.ProjectMember{
								{
									Subject: rbacv1.Subject{
										APIGroup: rbacv1.GroupName,
										Kind:     rbacv1.UserKind,
										Name:     "test-user",
									},
									Roles: []string{"viewer"},
								},
							}
							oldProject := project.DeepCopy()
							// Only change the roles, keep the subject the same
							project.Spec.Members[0].Roles = []string{"admin"}

							attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
						})

						It("should trigger authorization check when owner member roles are changed", func() {
							project.Spec.Owner = &owner
							project.Spec.Members = []core.ProjectMember{{
								Subject: owner,
								Roles:   []string{core.ProjectMemberAdmin, core.ProjectMemberOwner, core.ProjectMemberUserAccessManager},
							}}
							oldProject := project.DeepCopy()
							project.Spec.Members[0].Roles = []string{core.ProjectMemberAdmin, core.ProjectMemberOwner}

							attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("not allowed to manage human users or groups")))
						})
					})
				})
			})

			Context("service account role changes", func() {
				BeforeEach(func() {
					project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "owner"}
					authorizeAttributes.Verb = CustomVerbProjectManageMembers
				})

				It("should allow creating a project with owner roles without checking old membership", func() {
					project.Spec.Owner.Name = userInfo.GetName()
					project.Spec.Members = []core.ProjectMember{{Subject: *project.Spec.Owner, Roles: []string{"admin", "owner"}}}
					attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})

				It("should allow the existing owner to grant roles absent from their old membership when authorized", func() {
					project.Spec.Owner.Name = userInfo.GetName()
					oldProject := project.DeepCopy()
					project.Spec.Members = []core.ProjectMember{{
						Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"},
						Roles:   []string{"uam"},
					}}
					auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionAllow, "", nil)
					attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})

				It("should not exempt the requester when the existing project has no owner", func() {
					project.Spec.Owner = nil
					oldProject := project.DeepCopy()
					project.Spec.Members = []core.ProjectMember{{
						Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"},
						Roles:   []string{"uam"},
					}}
					auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)
					attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("add roles beyond their own assigned ones")))
				})

				It("should require manage-members for adding human members when the existing project has no owner", func() {
					project.Spec.Owner = nil
					project.Spec.Members = []core.ProjectMember{{
						Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()},
						Roles:   []string{"admin"},
					}}
					oldProject := project.DeepCopy()
					project.Spec.Members = append(project.Spec.Members, core.ProjectMember{
						Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "other"},
						Roles:   []string{"admin"},
					})
					auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)
					attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("not allowed to manage human users or groups")))
				})

				DescribeTable("should require manage-members only for added roles the requester does not hold",
					func(oldRoles, newRoles []string, added, removed, requiresAuthorization, allowed bool) {
						project.Spec.Members = []core.ProjectMember{{
							Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()},
							Roles:   []string{"admin"},
						}}
						member := core.ProjectMember{
							Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"},
							Roles:   oldRoles,
						}
						if !added {
							project.Spec.Members = append(project.Spec.Members, member)
						}
						oldProject := project.DeepCopy()
						member.Roles = newRoles
						if added {
							project.Spec.Members = append(project.Spec.Members, member)
						} else if removed {
							project.Spec.Members = project.Spec.Members[:1]
						} else {
							project.Spec.Members[1] = member
						}

						if requiresAuthorization {
							decision := authorizer.DecisionDeny
							if allowed {
								decision = authorizer.DecisionAllow
							}
							auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(decision, "", nil)
						}
						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						if requiresAuthorization && !allowed {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("add roles beyond their own assigned ones")))
						} else {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						}
					},
					Entry("adding a member with an assigned role", nil, []string{"admin"}, true, false, false, false),
					Entry("adding a viewer member as admin", nil, []string{"viewer"}, true, false, false, false),
					Entry("adding a member without roles", nil, nil, true, false, false, false),
					Entry("denying a new member with an unassigned role", nil, []string{"uam"}, true, false, true, false),
					Entry("denying a new service account manager member as admin", nil, []string{"serviceaccountmanager"}, true, false, true, false),
					Entry("allowing a new member with an unassigned role when authorized", nil, []string{"uam"}, true, false, true, true),
					Entry("adding an assigned role", []string{"viewer"}, []string{"viewer", "admin"}, false, false, false, false),
					Entry("adding viewer to an existing member as admin", []string{"admin"}, []string{"admin", "viewer"}, false, false, false, false),
					Entry("adding an unassigned role", []string{"admin"}, []string{"admin", "uam"}, false, false, true, false),
					Entry("removing an assigned role", []string{"viewer", "admin"}, []string{"viewer"}, false, false, false, false),
					Entry("removing viewer from an existing member as admin", []string{"admin", "viewer"}, []string{"admin"}, false, false, false, false),
					Entry("removing an unassigned role", []string{"admin", "uam"}, []string{"admin"}, false, false, false, false),
					Entry("removing a member with assigned roles", []string{"admin"}, nil, false, true, false, false),
					Entry("removing a viewer member as admin", []string{"viewer"}, nil, false, true, false, false),
					Entry("removing a member with unassigned roles", []string{"uam"}, nil, false, true, false, false),
					Entry("replacing an assigned role with an unassigned one", []string{"admin"}, []string{"uam"}, false, false, true, false),
					Entry("reordering roles", []string{"admin", "uam"}, []string{"uam", "admin"}, false, false, false, false),
				)

				DescribeTable("should match requester subjects by kind and namespace",
					func(requester user.Info, subject rbacv1.Subject, requiresAuthorization bool) {
						userInfo = requester
						project.Spec.Members = []core.ProjectMember{{Subject: subject, Roles: []string{"admin"}}}
						oldProject := project.DeepCopy()
						project.Spec.Members = append(project.Spec.Members, core.ProjectMember{
							Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"},
							Roles:   []string{"admin"},
						})
						if requiresAuthorization {
							authorizeAttributes.User = userInfo
							auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)
						}
						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						if requiresAuthorization {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
						} else {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						}
					},
					Entry("group membership", &user.DefaultInfo{Name: "foo", Groups: []string{"admins"}}, rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "admins"}, false),
					Entry("a group sharing the username", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "foo"}, true),
					Entry("a user sharing a group name", &user.DefaultInfo{Name: "foo", Groups: []string{"admins"}}, rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "admins"}, true),
					Entry("service account membership", &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:requester"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "requester"}, false),
					Entry("a service account in a different namespace", &user.DefaultInfo{Name: "system:serviceaccount:other:requester"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "requester"}, true),
				)

				DescribeTable("should treat ServiceAccount and User representations of the same ServiceAccount as equivalent",
					func(oldSubject, newSubject rbacv1.Subject, oldRoles, newRoles []string, requiresAuthorization bool) {
						project.Spec.Members = []core.ProjectMember{
							{
								Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()},
								Roles:   []string{"admin"},
							},
							{
								Subject: oldSubject,
								Roles:   oldRoles,
							},
						}
						oldProject := project.DeepCopy()
						project.Spec.Members[1] = core.ProjectMember{Subject: newSubject, Roles: newRoles}

						if requiresAuthorization {
							auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)
						}
						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						if requiresAuthorization {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("add roles beyond their own assigned ones")))
						} else {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						}
					},
					Entry("switching from ServiceAccount to User without changing unassigned roles",
						rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"},
						rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-dummy:robot"},
						[]string{"uam"}, []string{"uam"}, false,
					),
					Entry("switching from User to ServiceAccount without changing unassigned roles",
						rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-dummy:robot"},
						rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"},
						[]string{"uam"}, []string{"uam"}, false,
					),
					Entry("switching from ServiceAccount to User while adding an unassigned role",
						rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"},
						rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-dummy:robot"},
						[]string{"admin"}, []string{"admin", "uam"}, true,
					),
				)
			})

			Context("DELETE", func() {
				DescribeTable("should require manage-members",
					func(decision authorizer.Decision, matcher gomegatypes.GomegaMatcher) {
						authorizeAttributes.Verb = CustomVerbProjectManageMembers
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(decision, "", nil)
						attrs = admission.NewAttributesRecord(nil, project, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Delete, &metav1.DeleteOptions{}, false, userInfo)

						// The project mutator does not handle DELETE.
						Expect(admissionHandler.CustomVerbAuthorizer.Validate(ctx, attrs, nil)).To(matcher)
					},
					Entry("allowed", authorizer.DecisionAllow, Succeed()),
					Entry("denied", authorizer.DecisionDeny, MatchError(ContainSubstring("not allowed to delete the project"))),
				)

				It("should not check the deletion of other resources", func() {
					attrs = admission.NewAttributesRecord(nil, &core.Shoot{}, core.Kind("Shoot").WithVersion("version"), "garden-dummy", "shoot", core.Resource("shoots").WithVersion("version"), "", admission.Delete, &metav1.DeleteOptions{}, false, userInfo)
					Expect(admissionHandler.CustomVerbAuthorizer.Validate(ctx, attrs, nil)).To(Succeed())
				})
			})

			Context("own role changes", func() {
				const (
					ownRolesForbidden      = "not allowed to change their own roles"
					humanMembersForbidden  = "not allowed to manage human users or groups"
					elevatedRolesForbidden = "not allowed to add roles beyond their own assigned ones"
				)

				DescribeTable("should require modify-self when becoming owner",
					func(ownerInitiallySet, selfModifyAllowed bool) {
						if ownerInitiallySet {
							project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "owner"}
						}
						oldProject := project.DeepCopy()
						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()}
						// Becoming owner adds membership roles even when the old owner is nil.
						manageMembersAttributes := authorizeAttributes
						manageMembersAttributes.Verb = CustomVerbProjectManageMembers
						auth.EXPECT().Authorize(ctx, manageMembersAttributes).Return(authorizer.DecisionAllow, "", nil)
						selfModifyAttributes := authorizeAttributes
						selfModifyAttributes.Verb = CustomVerbProjectSelfModify
						decision := authorizer.DecisionDeny
						if selfModifyAllowed {
							decision = authorizer.DecisionAllow
						}
						auth.EXPECT().Authorize(ctx, selfModifyAttributes).Return(decision, "", nil)
						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						if selfModifyAllowed {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						} else {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring(ownRolesForbidden)))
						}
					},
					Entry("existing owner with modify-self", true, true),
					Entry("existing owner without modify-self", true, false),
					Entry("ownerless project with modify-self", false, true),
					Entry("ownerless project without modify-self", false, false),
				)

				DescribeTable("should check modify-self and manage-members permissions independently for own role changes",
					func(requester user.Info, subject rbacv1.Subject, oldRoles, newRoles []string, manageMembersAllowed, selfModifyAllowed bool, expectedError string) {
						userInfo = requester
						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "owner"}
						if oldRoles != nil {
							project.Spec.Members = []core.ProjectMember{{Subject: subject, Roles: oldRoles}}
						}
						oldProject := project.DeepCopy()
						project.Spec.Members = nil
						if newRoles != nil {
							project.Spec.Members = []core.ProjectMember{{Subject: subject, Roles: newRoles}}
						}
						authorizeAttributes.User = userInfo
						authorizeAttributes.Verb = CustomVerbProjectManageMembers
						decision := authorizer.DecisionDeny
						if manageMembersAllowed {
							decision = authorizer.DecisionAllow
						}
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(decision, "", nil).AnyTimes()
						selfModifyAttributes := authorizeAttributes
						selfModifyAttributes.Verb = CustomVerbProjectSelfModify
						selfModifyDecision := authorizer.DecisionDeny
						if selfModifyAllowed {
							selfModifyDecision = authorizer.DecisionAllow
						}
						auth.EXPECT().Authorize(ctx, selfModifyAttributes).Return(selfModifyDecision, "", nil).AnyTimes()
						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						if expectedError != "" {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring(expectedError)))
						} else {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						}
					},
					Entry("adding own roles without modify-self", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, nil, []string{"admin"}, true, false, ownRolesForbidden),
					Entry("globally authorized nonmember can add themselves", &user.DefaultInfo{Name: "foo", Groups: []string{"system:masters"}}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, nil, []string{"admin"}, true, true, ""),
					Entry("changing own roles with both permissions", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, []string{"admin"}, []string{"uam"}, true, true, ""),
					Entry("existing admin membership does not bypass modify-self", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, []string{"admin"}, []string{"admin", "uam"}, true, false, ownRolesForbidden),
					Entry("removing own roles with both permissions", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, []string{"admin"}, nil, true, true, ""),
					Entry("reordering own roles without either permission", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, []string{"admin", "viewer"}, []string{"viewer", "admin"}, false, false, ""),
					Entry("adding oneself without roles", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, nil, []string{}, true, false, ""),
					Entry("adding own group roles without modify-self", &user.DefaultInfo{Name: "foo", Groups: []string{"admins"}}, rbacv1.Subject{Kind: rbacv1.GroupKind, Name: "admins"}, nil, []string{"admin"}, true, false, ownRolesForbidden),
					Entry("changing own group roles with both permissions", &user.DefaultInfo{Name: "foo", Groups: []string{"admins"}}, rbacv1.Subject{Kind: rbacv1.GroupKind, Name: "admins"}, []string{"admin"}, []string{"uam"}, true, true, ""),
					Entry("a group sharing the username", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.GroupKind, Name: "foo"}, []string{"admin"}, []string{"uam"}, true, false, ""),
					Entry("a user sharing a group name", &user.DefaultInfo{Name: "foo", Groups: []string{"admins"}}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "admins"}, nil, []string{"admin"}, true, false, ""),
					Entry("adding own service account roles without modify-self", &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:robot"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"}, nil, []string{"admin"}, true, false, ownRolesForbidden),
					Entry("changing own service account roles with both permissions", &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:robot"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"}, []string{"admin"}, []string{"uam"}, true, true, ""),
					Entry("a service account in a different namespace", &user.DefaultInfo{Name: "system:serviceaccount:other:robot"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"}, []string{"admin"}, []string{"uam"}, true, false, ""),
					Entry("a service account sharing the username", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "foo"}, nil, []string{"admin"}, true, false, ""),

					Entry("human admin cannot grant themselves uam without manage-members", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, []string{"admin"}, []string{"admin", "uam"}, false, true, humanMembersForbidden),
					Entry("human admin cannot self-demote without manage-members", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, []string{"admin", "serviceaccountmanager"}, []string{"admin"}, false, true, humanMembersForbidden),
					Entry("human admin cannot remove their membership without manage-members", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, []string{"admin"}, nil, false, true, humanMembersForbidden),
					Entry("group admin cannot self-promote without manage-members", &user.DefaultInfo{Name: "foo", Groups: []string{"admins"}}, rbacv1.Subject{Kind: rbacv1.GroupKind, Name: "admins"}, []string{"admin"}, []string{"admin", "uam"}, false, true, humanMembersForbidden),
					Entry("group admin cannot self-demote without manage-members", &user.DefaultInfo{Name: "foo", Groups: []string{"admins"}}, rbacv1.Subject{Kind: rbacv1.GroupKind, Name: "admins"}, []string{"admin", "serviceaccountmanager"}, []string{"admin"}, false, true, humanMembersForbidden),
					Entry("service account admin cannot grant themselves uam without manage-members", &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:robot"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"}, []string{"admin"}, []string{"admin", "uam"}, false, true, elevatedRolesForbidden),
					Entry("service account admin can self-demote without manage-members", &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:robot"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"}, []string{"admin", "serviceaccountmanager"}, []string{"admin"}, false, true, ""),
					Entry("service account admin can remove their membership without manage-members", &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:robot"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"}, []string{"admin"}, nil, false, true, ""),
					Entry("service account admin can assign themselves viewer without manage-members", &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:robot"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"}, []string{"admin"}, []string{"admin", "viewer"}, false, true, ""),
					Entry("service account self-demotion still requires modify-self", &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:robot"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"}, []string{"admin", "serviceaccountmanager"}, []string{"admin"}, false, false, ownRolesForbidden),
					Entry("human admin with uam can self-promote", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, []string{"admin", "uam"}, []string{"admin", "uam", "serviceaccountmanager"}, true, true, ""),
					Entry("service account admin with uam can self-promote", &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:robot"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"}, []string{"admin", "uam"}, []string{"admin", "uam", "serviceaccountmanager"}, true, true, ""),
					Entry("human uam without modify-self cannot self-promote", &user.DefaultInfo{Name: "foo"}, rbacv1.Subject{Kind: rbacv1.UserKind, Name: "foo"}, []string{"uam"}, []string{"uam", "admin"}, true, false, ownRolesForbidden),
					Entry("service account uam without modify-self cannot self-promote", &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:robot"}, rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"}, []string{"uam"}, []string{"uam", "admin"}, true, false, ownRolesForbidden),
				)

				DescribeTable("should treat ServiceAccount and User representations of the requester as equivalent",
					func(oldSubject, newSubject rbacv1.Subject, oldRoles, newRoles []string, expectedError string) {
						userInfo = &user.DefaultInfo{Name: "system:serviceaccount:garden-dummy:robot"}
						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "owner"}
						project.Spec.Members = []core.ProjectMember{{Subject: oldSubject, Roles: oldRoles}}
						oldProject := project.DeepCopy()
						project.Spec.Members = []core.ProjectMember{{Subject: newSubject, Roles: newRoles}}

						authorizeAttributes.User = userInfo
						authorizeAttributes.Verb = CustomVerbProjectManageMembers
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionAllow, "", nil).AnyTimes()
						selfModifyAttributes := authorizeAttributes
						selfModifyAttributes.Verb = CustomVerbProjectSelfModify
						auth.EXPECT().Authorize(ctx, selfModifyAttributes).Return(authorizer.DecisionDeny, "", nil).AnyTimes()

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						if expectedError != "" {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring(expectedError)))
						} else {
							Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
						}
					},
					Entry("switching own representation without changing roles does not require modify-self",
						rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"},
						rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-dummy:robot"},
						[]string{"uam"}, []string{"uam"}, "",
					),
					Entry("switching own representation while adding a role still requires modify-self",
						rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-dummy", Name: "robot"},
						rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-dummy:robot"},
						[]string{"uam"}, []string{"uam", "admin"}, ownRolesForbidden,
					),
				)
			})

			Context("owner configuration", func() {
				Context("CREATE", func() {
					It("should allow setting the owner", func() {
						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()}
						attrs = admission.NewAttributesRecord(project, nil, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})
				})

				Context("UPDATE", func() {
					BeforeEach(func() {
						authorizeAttributes.Verb = CustomVerbProjectManageMembers
					})

					It("should succeed without owner change", func() {
						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()}
						oldProject := project.DeepCopy()

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow changing the owner for owner", func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionAllow, "", nil)
						// Transferring ownership removes the requester's own owner role.
						selfModifyAttributes := authorizeAttributes
						selfModifyAttributes.Verb = CustomVerbProjectSelfModify
						auth.EXPECT().Authorize(ctx, selfModifyAttributes).Return(authorizer.DecisionAllow, "", nil)
						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()}
						oldProject := project.DeepCopy()
						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "new-owner"}

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow changing the owner when authorized", func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionAllow, "", nil)

						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "old-owner"}
						oldProject := project.DeepCopy()
						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "new-owner"}

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should deny changing the owner", func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)

						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "old-owner"}
						oldProject := project.DeepCopy()
						project.Spec.Owner.Name = "new-owner"

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("not allowed to manage owner")))
					})

					It("should deny setting the owner on an ownerless project", func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)

						project.Spec.Owner = nil
						project.Spec.Members = []core.ProjectMember{{
							Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()},
							Roles:   []string{core.ProjectMemberAdmin, core.ProjectMemberOwner},
						}}
						oldProject := project.DeepCopy()
						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()}
						project.Spec.Members = append(project.Spec.Members, core.ProjectMember{
							Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "other"},
							Roles:   []string{core.ProjectMemberAdmin},
						})

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("not allowed to manage owner")))
					})

					It("should deny adding human members on an ownerless project", func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)

						project.Spec.Owner = nil
						project.Spec.Members = []core.ProjectMember{{
							Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: userInfo.GetName()},
							Roles:   []string{core.ProjectMemberAdmin},
						}}
						oldProject := project.DeepCopy()
						project.Spec.Members = append(project.Spec.Members, core.ProjectMember{
							Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "other"},
							Roles:   []string{core.ProjectMemberAdmin},
						})

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("not allowed to manage human users or groups")))
					})

					It("should deny unsetting the owner", func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)

						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "owner"}
						oldProject := project.DeepCopy()
						project.Spec.Owner = nil

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("not allowed to manage owner")))
					})
				})

				When("multiple fields change in the same update", func() {
					var tolerationsAttributes, manageMembersAttributes authorizer.AttributesRecord

					BeforeEach(func() {
						tolerationsAttributes = authorizeAttributes
						tolerationsAttributes.Verb = CustomVerbModifyProjectTolerationsWhitelist
						manageMembersAttributes = authorizeAttributes
						manageMembersAttributes.Verb = CustomVerbProjectManageMembers

						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "owner"}
						project.Spec.Tolerations = &core.ProjectTolerations{Whitelist: []core.Toleration{{Key: "foo"}}}
						project.Spec.Members = []core.ProjectMember{{Subject: *project.Spec.Owner}}
					})

					It("should still check manage-members when the tolerations whitelist also changes", func() {
						auth.EXPECT().Authorize(ctx, tolerationsAttributes).Return(authorizer.DecisionAllow, "", nil)
						auth.EXPECT().Authorize(ctx, manageMembersAttributes).Return(authorizer.DecisionDeny, "", nil)

						oldProject := project.DeepCopy()
						project.Spec.Tolerations.Whitelist = append(project.Spec.Tolerations.Whitelist, core.Toleration{Key: "bar"})
						project.Spec.Members = append(project.Spec.Members, core.ProjectMember{
							Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "system:authenticated"},
							Roles:   []string{"admin"},
						})

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("not allowed to manage human users or groups")))
					})

					It("should still check manage-members for owner changes when the tolerations whitelist also changes", func() {
						auth.EXPECT().Authorize(ctx, tolerationsAttributes).Return(authorizer.DecisionAllow, "", nil)
						auth.EXPECT().Authorize(ctx, manageMembersAttributes).Return(authorizer.DecisionDeny, "", nil)

						oldProject := project.DeepCopy()
						project.Spec.Tolerations.Whitelist = append(project.Spec.Tolerations.Whitelist, core.Toleration{Key: "bar"})
						project.Spec.Owner = &rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "new-owner"}

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(MatchError(ContainSubstring("not allowed to manage owner")))
					})

					It("should allow the update when the user is authorized for all changed fields", func() {
						auth.EXPECT().Authorize(ctx, tolerationsAttributes).Return(authorizer.DecisionAllow, "", nil)
						auth.EXPECT().Authorize(ctx, manageMembersAttributes).Return(authorizer.DecisionAllow, "", nil)

						oldProject := project.DeepCopy()
						project.Spec.Tolerations.Whitelist = append(project.Spec.Tolerations.Whitelist, core.Toleration{Key: "bar"})
						project.Spec.Members = append(project.Spec.Members, core.ProjectMember{
							Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "new-member"},
							Roles:   []string{"admin"},
						})

						attrs = admission.NewAttributesRecord(project, oldProject, core.Kind("Project").WithVersion("version"), "", project.Name, core.Resource("projects").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})
				})
			})
		})

		Context("NamespacedCloudProfiles", func() {
			var (
				parentCloudProfile     *v1beta1.CloudProfile
				namespacedCloudProfile *core.NamespacedCloudProfile
			)

			BeforeEach(func() {
				parentCloudProfile = &v1beta1.CloudProfile{
					ObjectMeta: metav1.ObjectMeta{
						Name: "parent-cloud-profile",
					},
				}
				Expect(coreInformerFactory.Core().V1beta1().CloudProfiles().Informer().GetStore().Add(parentCloudProfile)).To(Succeed())

				namespacedCloudProfile = &core.NamespacedCloudProfile{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "dummy",
						Namespace: "dummy-namespace",
					},
					Spec: core.NamespacedCloudProfileSpec{
						Parent: core.CloudProfileReference{
							Name: parentCloudProfile.Name,
							Kind: "CloudProfile",
						},
					},
				}

				authorizeAttributes = authorizer.AttributesRecord{
					User:            userInfo,
					APIGroup:        "core.gardener.cloud",
					Namespace:       namespacedCloudProfile.Namespace,
					Name:            namespacedCloudProfile.Name,
					ResourceRequest: true,
				}

				authorizeAttributes.Resource = "namespacedcloudprofiles"
			})

			It("should do nothing because the resource is not NamespacedCloudProfile", func() {
				attrs = admission.NewAttributesRecord(nil, nil, core.Kind("Foo").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("foos").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)
				err := admissionHandler.Validate(ctx, attrs, nil)
				Expect(err).NotTo(HaveOccurred())
			})

			Context("modify-spec-kubernetes verb", func() {
				BeforeEach(func() {
					authorizeAttributes.Verb = CustomVerbNamespacedCloudProfileModifyKubernetes
				})

				It("should always allow creating a NamespacedCloudProfile without kubernetes settings", func() {
					attrs = admission.NewAttributesRecord(namespacedCloudProfile, nil, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})

				Describe("permissions granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionAllow, "", nil)
					})

					It("should allow creating a NamespacedCloudProfile with kubernetes section", func() {
						namespacedCloudProfile.Spec.Kubernetes = &core.KubernetesSettings{Versions: []core.ExpirableVersion{
							{Version: "1.30.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})},
						}}

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, nil, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow updating a NamespacedCloudProfile's kubernetes section", func() {
						namespacedCloudProfile.Spec.Kubernetes = &core.KubernetesSettings{Versions: []core.ExpirableVersion{
							{Version: "1.30.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})},
						}}
						oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
						namespacedCloudProfile.Spec.Kubernetes = &core.KubernetesSettings{Versions: []core.ExpirableVersion{
							{Version: "1.30.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(48 * time.Hour)})},
						}}

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow removing a NamespacedCloudProfile's kubernetes section", func() {
						namespacedCloudProfile.Spec.Kubernetes = &core.KubernetesSettings{Versions: []core.ExpirableVersion{
							{Version: "1.30.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})},
						}}
						oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
						namespacedCloudProfile.Spec.Kubernetes = nil

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})
				})

				Describe("permissions not granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)
					})

					It("should forbid creating a NamespacedCloudProfile with kubernetes section", func() {
						namespacedCloudProfile.Spec.Kubernetes = &core.KubernetesSettings{Versions: []core.ExpirableVersion{
							{Version: "1.30.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})},
						}}

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, nil, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})

					It("should forbid updating a NamespacedCloudProfile's kubernetes section", func() {
						namespacedCloudProfile.Spec.Kubernetes = &core.KubernetesSettings{Versions: []core.ExpirableVersion{
							{Version: "1.30.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})},
						}}
						oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
						namespacedCloudProfile.Spec.Kubernetes = &core.KubernetesSettings{Versions: []core.ExpirableVersion{
							{Version: "1.30.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(48 * time.Hour)})},
						}}

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})

					It("should forbid removing a NamespacedCloudProfile's kubernetes section", func() {
						namespacedCloudProfile.Spec.Kubernetes = &core.KubernetesSettings{Versions: []core.ExpirableVersion{
							{Version: "1.30.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})},
						}}
						oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
						namespacedCloudProfile.Spec.Kubernetes = nil

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})
				})
			})

			Context("modify-spec-machineimages verb", func() {
				BeforeEach(func() {
					authorizeAttributes.Verb = CustomVerbNamespacedCloudProfileModifyMachineImages
				})

				It("should always allow creating a NamespacedCloudProfile without machineImages settings", func() {
					attrs = admission.NewAttributesRecord(namespacedCloudProfile, nil, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})

				Describe("permissions granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionAllow, "", nil)
					})

					It("should allow creating a NamespacedCloudProfile with machineImages section", func() {
						namespacedCloudProfile.Spec.MachineImages = []core.MachineImage{
							{Name: "dummy-image", Versions: []core.MachineImageVersion{
								{ExpirableVersion: core.ExpirableVersion{Version: "1.0.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})}},
							}},
						}

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, nil, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow updating a NamespacedCloudProfile's machineImages section", func() {
						namespacedCloudProfile.Spec.MachineImages = []core.MachineImage{
							{Name: "dummy-image", Versions: []core.MachineImageVersion{
								{ExpirableVersion: core.ExpirableVersion{Version: "1.0.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})}},
							}},
						}
						oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
						namespacedCloudProfile.Spec.MachineImages = []core.MachineImage{
							{Name: "dummy-image", Versions: []core.MachineImageVersion{
								{ExpirableVersion: core.ExpirableVersion{Version: "1.0.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(48 * time.Hour)})}},
							}},
						}

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow removing a NamespacedCloudProfile's machineImages section", func() {
						namespacedCloudProfile.Spec.MachineImages = []core.MachineImage{
							{Name: "dummy-image", Versions: []core.MachineImageVersion{
								{ExpirableVersion: core.ExpirableVersion{Version: "1.0.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})}},
							}},
						}
						oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
						namespacedCloudProfile.Spec.MachineImages = nil

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})
				})

				Describe("permissions not granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)
					})

					It("should forbid creating a NamespacedCloudProfile with machineImages section", func() {
						namespacedCloudProfile.Spec.MachineImages = []core.MachineImage{
							{Name: "dummy-image", Versions: []core.MachineImageVersion{
								{ExpirableVersion: core.ExpirableVersion{Version: "1.0.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})}},
							}},
						}

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, nil, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})

					It("should forbid updating a NamespacedCloudProfile's machineImages section", func() {
						namespacedCloudProfile.Spec.MachineImages = []core.MachineImage{
							{Name: "dummy-image", Versions: []core.MachineImageVersion{
								{ExpirableVersion: core.ExpirableVersion{Version: "1.0.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})}},
							}},
						}
						oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
						namespacedCloudProfile.Spec.MachineImages = []core.MachineImage{
							{Name: "dummy-image", Versions: []core.MachineImageVersion{
								{ExpirableVersion: core.ExpirableVersion{Version: "1.0.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(48 * time.Hour)})}},
							}},
						}

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})

					It("should forbid removing a NamespacedCloudProfile's machineImages section", func() {
						namespacedCloudProfile.Spec.MachineImages = []core.MachineImage{
							{Name: "dummy-image", Versions: []core.MachineImageVersion{
								{ExpirableVersion: core.ExpirableVersion{Version: "1.0.0", ExpirationDate: new(metav1.Time{Time: time.Now().Add(24 * time.Hour)})}},
							}},
						}
						oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
						namespacedCloudProfile.Spec.MachineImages = nil

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})
				})
			})

			Context("modify-spec-providerconfig verb", func() {
				BeforeEach(func() {
					authorizeAttributes.Verb = CustomVerbNamespacedCloudProfileModifyProviderConfig
				})

				It("should always allow creating a NamespacedCloudProfile without providerConfig settings", func() {
					attrs = admission.NewAttributesRecord(namespacedCloudProfile, nil, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})

				Describe("permissions granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionAllow, "", nil)
					})

					It("should allow creating a NamespacedCloudProfile with providerConfig section", func() {
						namespacedCloudProfile.Spec.ProviderConfig = &runtime.RawExtension{Raw: []byte{}}

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, nil, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow removing a NamespacedCloudProfile's providerConfig section", func() {
						namespacedCloudProfile.Spec.ProviderConfig = &runtime.RawExtension{Raw: []byte{}}
						oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
						namespacedCloudProfile.Spec.ProviderConfig = nil

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})
				})

				Describe("permissions not granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)
					})

					It("should forbid creating a NamespacedCloudProfile with providerConfig section", func() {
						namespacedCloudProfile.Spec.ProviderConfig = &runtime.RawExtension{Raw: []byte{}}

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, nil, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})

					It("should forbid removing a NamespacedCloudProfile's providerConfig section", func() {
						namespacedCloudProfile.Spec.ProviderConfig = &runtime.RawExtension{Raw: []byte{}}
						oldNamespacedCloudProfile := namespacedCloudProfile.DeepCopy()
						namespacedCloudProfile.Spec.ProviderConfig = nil

						attrs = admission.NewAttributesRecord(namespacedCloudProfile, oldNamespacedCloudProfile, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})
				})
			})
			It("should allow creating a NamespacedCloudProfile with limits above parent CloudProfile limits", func() {
				namespacedCloudProfile.Spec.Limits = &core.Limits{MaxNodesTotal: new(int32(15))}

				attrs = admission.NewAttributesRecord(namespacedCloudProfile, nil, core.Kind("NamespacedCloudProfile").WithVersion("version"), namespacedCloudProfile.Namespace, namespacedCloudProfile.Name, core.Resource("namespacedcloudprofiles").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
				Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
			})
		})

		Context("Shoots", func() {
			var (
				shoot *core.Shoot
			)

			BeforeEach(func() {
				shoot = &core.Shoot{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "dummy",
						Namespace: "dummy-namespace",
					},
				}

				authorizeAttributes = authorizer.AttributesRecord{
					User:            userInfo,
					APIGroup:        "core.gardener.cloud",
					Namespace:       shoot.Namespace,
					Name:            shoot.Name,
					ResourceRequest: true,
				}

				authorizeAttributes.Resource = "shoots"
			})

			It("should do nothing because the resource is not Shoot", func() {
				attrs = admission.NewAttributesRecord(nil, nil, core.Kind("Foo").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("foos").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, nil)
				err := admissionHandler.Validate(ctx, attrs, nil)
				Expect(err).NotTo(HaveOccurred())
			})

			Context("mark self-hosted", func() {
				BeforeEach(func() {
					authorizeAttributes.Verb = "mark-self-hosted"
				})

				It("should always allow creating a shoot without whitelist tolerations", func() {
					attrs = admission.NewAttributesRecord(shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
					Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
				})

				Describe("permissions granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionAllow, "", nil)
					})

					It("should allow creating a self-hosted shoot", func() {
						shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, core.Worker{ControlPlane: &core.WorkerControlPlane{}})

						attrs = admission.NewAttributesRecord(shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow marking an existing shoot as 'self-hosted'", func() {
						// NB: This is already forbidden by validation, but this admission plugin does not know about it, so let's test it for completeness.
						shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, core.Worker{})
						oldShoot := shoot.DeepCopy()
						shoot.Spec.Provider.Workers[0].ControlPlane = &core.WorkerControlPlane{}

						attrs = admission.NewAttributesRecord(shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})

					It("should allow removing the control plane field of self-hosted shoots", func() {
						// NB: This is already forbidden by validation, but this admission plugin does not know about it, so let's test it for completeness.
						shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, core.Worker{ControlPlane: &core.WorkerControlPlane{}})
						oldShoot := shoot.DeepCopy()
						shoot.Spec.Provider.Workers[0].ControlPlane = nil

						attrs = admission.NewAttributesRecord(shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).To(Succeed())
					})
				})

				Describe("permissions not granted", func() {
					BeforeEach(func() {
						auth.EXPECT().Authorize(ctx, authorizeAttributes).Return(authorizer.DecisionDeny, "", nil)
					})

					It("should forbid creating a self-hosted shoot", func() {
						shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, core.Worker{ControlPlane: &core.WorkerControlPlane{}})

						attrs = admission.NewAttributesRecord(shoot, nil, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Create, &metav1.CreateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})

					It("should allow removing the control plane field of self-hosted shoots", func() {
						// NB: This is already forbidden by validation, but this admission plugin does not know about it, so let's test it for completeness.
						shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, core.Worker{ControlPlane: &core.WorkerControlPlane{}})
						oldShoot := shoot.DeepCopy()
						shoot.Spec.Provider.Workers[0].ControlPlane = nil

						attrs = admission.NewAttributesRecord(shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})

					It("should forbid modifying the control plane worker pool via the binding subresource", func() {
						shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, core.Worker{Name: "pool-1", ControlPlane: &core.WorkerControlPlane{}})
						oldShoot := shoot.DeepCopy()
						shoot.Spec.Provider.Workers[0].Name = "pool-2"

						attrs = admission.NewAttributesRecord(shoot, oldShoot, core.Kind("Shoot").WithVersion("version"), shoot.Namespace, shoot.Name, core.Resource("shoots").WithVersion("version"), "binding", admission.Update, &metav1.UpdateOptions{}, false, userInfo)
						Expect(admissionHandler.Validate(ctx, attrs, nil)).NotTo(Succeed())
					})
				})
			})
		})
	})

	Describe("#Register", func() {
		It("should register the plugin", func() {
			plugins := admission.NewPlugins()
			Register(plugins)

			registered := plugins.Registered()
			Expect(registered).To(HaveLen(1))
			Expect(registered).To(ContainElement("CustomVerbAuthorizer"))
		})
	})

	Describe("#NewFactory", func() {
		It("should create a new PluginFactory", func() {
			f, err := NewFactory(nil)

			Expect(f).NotTo(BeNil())
			Expect(err).ToNot(HaveOccurred())
		})
	})

	Describe("#New", func() {
		It("should only handle CREATE, UPDATE, and DELETE operations", func() {
			dr := New()

			Expect(dr.Handles(admission.Create)).To(BeTrue())
			Expect(dr.Handles(admission.Update)).To(BeTrue())
			Expect(dr.Handles(admission.Connect)).NotTo(BeTrue())
			Expect(dr.Handles(admission.Delete)).To(BeTrue())
		})
	})

	Describe("#ValidateInitialization", func() {
		It("should not return error", func() {
			cva := New()
			cva.SetCoreInformerFactory(gardencoreinformers.NewSharedInformerFactory(nil, 0))
			Expect(cva.ValidateInitialization()).To(Succeed())
		})
	})
})

// projectMutatingAuthorizer models the admission order: ProjectMutator and the
// Project storage strategy run before CustomVerbAuthorizer validates the normalized new object.
type projectMutatingAuthorizer struct {
	*CustomVerbAuthorizer
}

func (a *projectMutatingAuthorizer) Validate(ctx context.Context, attrs admission.Attributes, interfaces admission.ObjectInterfaces) error {
	if err := projectmutator.New().Admit(ctx, attrs, interfaces); err != nil {
		return err
	}
	if attrs.GetKind().GroupKind() == core.Kind("Project") && attrs.GetSubresource() == "" {
		switch attrs.GetOperation() {
		case admission.Create:
			projectregistry.Strategy.PrepareForCreate(ctx, attrs.GetObject())
		case admission.Update:
			projectregistry.Strategy.PrepareForUpdate(ctx, attrs.GetObject(), attrs.GetOldObject())
		}
	}
	return a.CustomVerbAuthorizer.Validate(ctx, attrs, interfaces)
}
