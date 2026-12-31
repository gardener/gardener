// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package project

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	controllermanagerconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/controllermanager/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
)

var _ = Describe("Default Resource Quota", func() {
	var (
		fakeClient client.Client
		ctx        = context.TODO()

		namespace   = "namespace"
		projectName = "name"
	)

	BeforeEach(func() {
		fakeClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).Build()
	})

	Describe("#quotaConfigurationForProject", func() {
		var (
			project     *gardencorev1beta1.Project
			conf        controllermanagerconfigv1alpha1.ProjectControllerConfiguration
			fooSelector *metav1.LabelSelector

			resourceQuota, resourceQuota2 corev1.ResourceQuota
		)

		BeforeEach(func() {
			project = &gardencorev1beta1.Project{
				ObjectMeta: metav1.ObjectMeta{
					Name:      projectName,
					Namespace: namespace,
					UID:       "1",
				},
			}
			fooSelector, _ = metav1.ParseToLabelSelector("role = foo")
			resourceQuota = corev1.ResourceQuota{
				Spec: corev1.ResourceQuotaSpec{
					Hard: map[corev1.ResourceName]resource.Quantity{
						"count/foo": resource.MustParse("1"),
					},
				},
			}
			resourceQuota2 = *resourceQuota.DeepCopy()
			resourceQuota2.Spec.Hard["count/bar"] = resource.MustParse("1")
		})

		It("should return no quota configuration because no project controller config is specified", func() {
			Expect(quotaConfigurationForProject(conf, project)).To(BeNil())
		})

		It("should return no quota configuration because no quota config is specified", func() {
			conf = controllermanagerconfigv1alpha1.ProjectControllerConfiguration{}
			Expect(quotaConfigurationForProject(conf, project)).To(BeNil())
		})

		It("should return no quota configuration because label selector does not match project", func() {
			conf = controllermanagerconfigv1alpha1.ProjectControllerConfiguration{
				Quotas: []controllermanagerconfigv1alpha1.QuotaConfiguration{
					{
						ProjectSelector: fooSelector,
					},
				},
			}
			Expect(quotaConfigurationForProject(conf, project)).To(BeNil())
		})

		It("should return no quota configuration because label selector is invalid", func() {
			conf = controllermanagerconfigv1alpha1.ProjectControllerConfiguration{
				Quotas: []controllermanagerconfigv1alpha1.QuotaConfiguration{
					{
						ProjectSelector: &metav1.LabelSelector{
							MatchExpressions: []metav1.LabelSelectorRequirement{
								{},
							},
						},
					},
				},
			}
			quotaConf, err := quotaConfigurationForProject(conf, project)
			Expect(err).To(HaveOccurred())
			Expect(quotaConf).To(BeNil())
		})

		It("should return no quota configuration because label selector is nil", func() {
			conf = controllermanagerconfigv1alpha1.ProjectControllerConfiguration{
				Quotas: []controllermanagerconfigv1alpha1.QuotaConfiguration{
					{
						ProjectSelector: nil,
					},
				},
			}
			Expect(quotaConfigurationForProject(conf, project)).To(BeNil())
		})

		It("should return the quota configuration because label selector matches project", func() {
			conf = controllermanagerconfigv1alpha1.ProjectControllerConfiguration{
				Quotas: []controllermanagerconfigv1alpha1.QuotaConfiguration{
					{
						Config:          resourceQuota2,
						ProjectSelector: fooSelector,
					},
					{
						Config:          resourceQuota,
						ProjectSelector: &metav1.LabelSelector{},
					},
				},
			}
			Expect(quotaConfigurationForProject(conf, project)).To(Equal(&conf.Quotas[1]))
		})

		It("should return the first matching quota configuration", func() {
			additionalQuota := *resourceQuota.DeepCopy()
			additionalQuota.Spec.Hard["count/bar"] = resource.MustParse("2")
			conf = controllermanagerconfigv1alpha1.ProjectControllerConfiguration{
				Quotas: []controllermanagerconfigv1alpha1.QuotaConfiguration{
					{
						Config:          resourceQuota2,
						ProjectSelector: fooSelector,
					},
					{
						Config:          additionalQuota,
						ProjectSelector: &metav1.LabelSelector{},
					},
					{
						Config:          resourceQuota,
						ProjectSelector: &metav1.LabelSelector{},
					},
				},
			}
			Expect(quotaConfigurationForProject(conf, project)).To(Equal(&conf.Quotas[1]))
		})
	})

	Describe("#createOrUpdateResourceQuota", func() {
		var (
			project       *gardencorev1beta1.Project
			ownerRef      *metav1.OwnerReference
			resourceQuota corev1.ResourceQuota
			shoots        corev1.ResourceName
			secrets       corev1.ResourceName
			quantity      resource.Quantity
		)

		BeforeEach(func() {
			project = &gardencorev1beta1.Project{
				ObjectMeta: metav1.ObjectMeta{
					Name:      projectName,
					Namespace: namespace,
					UID:       "1",
				},
			}
			ownerRef = metav1.NewControllerRef(project, gardencorev1beta1.SchemeGroupVersion.WithKind("Project"))
			shoots = "shoots.core.gardener.cloud"
			secrets = "secrets"
			quantity = resource.MustParse("10")
			resourceQuota = corev1.ResourceQuota{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{
						"foo": "bar",
					},
					Labels: map[string]string{
						"bar": "baz",
					},
				},
				Spec: corev1.ResourceQuotaSpec{
					Hard: map[corev1.ResourceName]resource.Quantity{
						shoots:  quantity,
						secrets: quantity,
					},
				},
			}
		})

		It("should create a new ResourceQuota", func() {
			config := controllermanagerconfigv1alpha1.QuotaConfiguration{
				Config: resourceQuota,
			}

			Expect(createOrUpdateResourceQuota(ctx, fakeClient, namespace, ownerRef, config)).To(Succeed())

			// Verify the ResourceQuota was created
			created := &corev1.ResourceQuota{}
			Expect(fakeClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ResourceQuotaName}, created)).To(Succeed())
			Expect(created.OwnerReferences).To(ConsistOf(*ownerRef))
			Expect(created.Labels).To(Equal(map[string]string{"bar": "baz"}))
			Expect(created.Annotations).To(Equal(map[string]string{"foo": "bar"}))
			Expect(created.Spec.Hard[shoots]).To(Equal(quantity))
			Expect(created.Spec.Hard[secrets]).To(Equal(quantity))
		})

		It("should update a existing ResourceQuota", func() {
			config := controllermanagerconfigv1alpha1.QuotaConfiguration{
				Config: resourceQuota,
			}

			existingOwnerRef := metav1.OwnerReference{Name: "foo"}
			existingResourceQuota := &corev1.ResourceQuota{
				ObjectMeta: metav1.ObjectMeta{
					Name:            ResourceQuotaName,
					Namespace:       namespace,
					OwnerReferences: []metav1.OwnerReference{existingOwnerRef},
				},
				Spec: corev1.ResourceQuotaSpec{
					Hard: map[corev1.ResourceName]resource.Quantity{
						shoots: resource.MustParse("50"),
					},
				},
			}
			Expect(fakeClient.Create(ctx, existingResourceQuota)).To(Succeed())

			Expect(createOrUpdateResourceQuota(ctx, fakeClient, namespace, ownerRef, config)).To(Succeed())

			// Verify the ResourceQuota was updated
			updated := &corev1.ResourceQuota{}
			Expect(fakeClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ResourceQuotaName}, updated)).To(Succeed())
			Expect(updated.OwnerReferences).To(ConsistOf(existingOwnerRef, *ownerRef))
			Expect(updated.Labels).To(Equal(map[string]string{"bar": "baz"}))
			Expect(updated.Annotations).To(Equal(map[string]string{"foo": "bar"}))
			// The existing quota value for shoots should be preserved (not overwritten)
			Expect(updated.Spec.Hard[shoots]).To(Equal(resource.MustParse("50")))
			// The new quota for secrets should be added
			Expect(updated.Spec.Hard[secrets]).To(Equal(quantity))
		})
	})

	Describe("#removeServiceAccountMembersReferencingNamespace", func() {
		var (
			log          logr.Logger
			reconciler   *Reconciler
			project      *gardencorev1beta1.Project
			otherProject *gardencorev1beta1.Project
		)

		BeforeEach(func() {
			log = logr.Discard()
			reconciler = &Reconciler{Client: fakeClient}
			project = &gardencorev1beta1.Project{
				ObjectMeta: metav1.ObjectMeta{Name: projectName},
				Spec:       gardencorev1beta1.ProjectSpec{Namespace: &namespace},
			}
			otherProject = &gardencorev1beta1.Project{
				ObjectMeta: metav1.ObjectMeta{Name: "other"},
			}
		})

		It("should remove ServiceAccount members referencing the namespace via the ServiceAccount kind", func() {
			otherProject.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}},
				{Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "bar", Namespace: "other-namespace"}},
			}
			Expect(fakeClient.Create(ctx, otherProject)).To(Succeed())

			Expect(reconciler.removeServiceAccountMembersReferencingNamespace(ctx, log, project, namespace)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherProject), result)).To(Succeed())
			Expect(result.Spec.Members).To(ConsistOf(gardencorev1beta1.ProjectMember{
				Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "bar", Namespace: "other-namespace"},
			}))
		})

		It("should remove ServiceAccount members referencing the namespace via the User kind", func() {
			otherProject.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: fmt.Sprintf("system:serviceaccount:%s:foo", namespace)}},
				{Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:other-namespace:bar"}},
			}
			Expect(fakeClient.Create(ctx, otherProject)).To(Succeed())

			Expect(reconciler.removeServiceAccountMembersReferencingNamespace(ctx, log, project, namespace)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherProject), result)).To(Succeed())
			Expect(result.Spec.Members).To(ConsistOf(gardencorev1beta1.ProjectMember{
				Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:other-namespace:bar"},
			}))
		})

		It("should not touch non-ServiceAccount members", func() {
			otherProject.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "foo"}},
				{Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "bar"}},
			}
			Expect(fakeClient.Create(ctx, otherProject)).To(Succeed())

			Expect(reconciler.removeServiceAccountMembersReferencingNamespace(ctx, log, project, namespace)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherProject), result)).To(Succeed())
			Expect(result.Spec.Members).To(ConsistOf(otherProject.Spec.Members))
		})

		It("should not touch ServiceAccount members of the deleting project itself", func() {
			project.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}},
			}
			Expect(fakeClient.Create(ctx, project)).To(Succeed())

			Expect(reconciler.removeServiceAccountMembersReferencingNamespace(ctx, log, project, namespace)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(project), result)).To(Succeed())
			Expect(result.Spec.Members).To(ConsistOf(project.Spec.Members))
		})

		It("should be idempotent when there are no matching members", func() {
			otherProject.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "bar", Namespace: "other-namespace"}},
			}
			Expect(fakeClient.Create(ctx, otherProject)).To(Succeed())
			resourceVersionBefore := otherProject.ResourceVersion

			Expect(reconciler.removeServiceAccountMembersReferencingNamespace(ctx, log, project, namespace)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherProject), result)).To(Succeed())
			Expect(result.ResourceVersion).To(Equal(resourceVersionBefore))
		})

		It("should reassign the ownership to the first remaining member when the owner references the namespace", func() {
			otherProject.Spec.Owner = &rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}
			otherProject.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}},
				{Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "human"}},
			}
			Expect(fakeClient.Create(ctx, otherProject)).To(Succeed())

			Expect(reconciler.removeServiceAccountMembersReferencingNamespace(ctx, log, project, namespace)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherProject), result)).To(Succeed())
			Expect(result.Spec.Members).To(ConsistOf(gardencorev1beta1.ProjectMember{
				Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "human"},
				Role:    gardencorev1beta1.ProjectMemberAdmin,
				Roles:   []string{gardencorev1beta1.ProjectMemberOwner},
			}))
			Expect(result.Spec.Owner).To(Equal(&rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "human"}))
			Expect(result.Annotations).To(HaveKeyWithValue("project.gardener.cloud/previous-owner", "foo"))
		})

		It("should preserve existing roles without duplicating admin when reassigning ownership", func() {
			otherProject.Spec.Owner = &rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}
			otherProject.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}},
				{Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "human"}, Role: gardencorev1beta1.ProjectMemberAdmin},
			}
			Expect(fakeClient.Create(ctx, otherProject)).To(Succeed())

			Expect(reconciler.removeServiceAccountMembersReferencingNamespace(ctx, log, project, namespace)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherProject), result)).To(Succeed())
			Expect(result.Spec.Members).To(ConsistOf(gardencorev1beta1.ProjectMember{
				Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "human"},
				Role:    gardencorev1beta1.ProjectMemberAdmin,
				Roles:   []string{gardencorev1beta1.ProjectMemberOwner},
			}))
			Expect(result.Spec.Owner).To(Equal(&rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "human"}))
			Expect(result.Annotations).To(HaveKeyWithValue("project.gardener.cloud/previous-owner", "foo"))
		})

		It("should remove a stale owner role from other remaining members when reassigning ownership", func() {
			otherProject.Spec.Owner = &rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}
			otherProject.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}},
				{Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "human"}, Role: gardencorev1beta1.ProjectMemberViewer},
				{Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "other"}, Role: gardencorev1beta1.ProjectMemberOwner, Roles: []string{gardencorev1beta1.ProjectMemberViewer}},
			}
			Expect(fakeClient.Create(ctx, otherProject)).To(Succeed())

			Expect(reconciler.removeServiceAccountMembersReferencingNamespace(ctx, log, project, namespace)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherProject), result)).To(Succeed())
			Expect(result.Spec.Members).To(ConsistOf(
				gardencorev1beta1.ProjectMember{
					Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "human"},
					Role:    gardencorev1beta1.ProjectMemberViewer,
					Roles:   []string{gardencorev1beta1.ProjectMemberAdmin, gardencorev1beta1.ProjectMemberOwner},
				},
				gardencorev1beta1.ProjectMember{
					Subject: rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "other"},
					Role:    gardencorev1beta1.ProjectMemberViewer,
				},
			))
			Expect(result.Spec.Owner).To(Equal(&rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "human"}))
			Expect(result.Annotations).To(HaveKeyWithValue("project.gardener.cloud/previous-owner", "foo"))
		})

		It("should assign the placeholder owner when the owner references the namespace and no members remain", func() {
			otherProject.Spec.Owner = &rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}
			otherProject.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}},
			}
			Expect(fakeClient.Create(ctx, otherProject)).To(Succeed())

			Expect(reconciler.removeServiceAccountMembersReferencingNamespace(ctx, log, project, namespace)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherProject), result)).To(Succeed())
			Expect(result.Spec.Owner).To(Equal(&rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:gardener:project-owner-removed"}))
			Expect(result.Spec.Members).To(ConsistOf(gardencorev1beta1.ProjectMember{
				Subject: *result.Spec.Owner,
				Role:    gardencorev1beta1.ProjectMemberAdmin,
				Roles:   []string{gardencorev1beta1.ProjectMemberOwner},
			}))
			Expect(result.Annotations).To(HaveKeyWithValue("project.gardener.cloud/previous-owner", "foo"))
		})

		It("should not touch the owner when it does not reference the namespace", func() {
			otherProject.Spec.Owner = &rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: "other-namespace"}
			otherProject.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: namespace}},
			}
			Expect(fakeClient.Create(ctx, otherProject)).To(Succeed())

			Expect(reconciler.removeServiceAccountMembersReferencingNamespace(ctx, log, project, namespace)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(otherProject), result)).To(Succeed())
			Expect(result.Spec.Members).To(BeEmpty())
			Expect(result.Spec.Owner).To(Equal(&rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "foo", Namespace: "other-namespace"}))
			Expect(result.Annotations).NotTo(HaveKey("project.gardener.cloud/previous-owner"))
		})
	})

	Describe("#ensureOwner", func() {
		var (
			log     logr.Logger
			project *gardencorev1beta1.Project

			owner = rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "owner"}
			other = rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "other"}
		)

		BeforeEach(func() {
			log = logr.Discard()
			project = &gardencorev1beta1.Project{ObjectMeta: metav1.ObjectMeta{Name: projectName}}
		})

		ensureOwnerAndGet := func() *gardencorev1beta1.Project {
			Expect(fakeClient.Create(ctx, project)).To(Succeed())
			Expect(ensureOwner(ctx, log, fakeClient, project)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(project), result)).To(Succeed())
			return result
		}

		It("should not patch a project which already has a valid owner", func() {
			project.Spec.Owner = owner.DeepCopy()
			project.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: owner, Role: gardencorev1beta1.ProjectMemberAdmin, Roles: []string{gardencorev1beta1.ProjectMemberOwner}},
				{Subject: other, Role: gardencorev1beta1.ProjectMemberViewer},
			}
			Expect(fakeClient.Create(ctx, project)).To(Succeed())
			resourceVersion := project.ResourceVersion

			Expect(ensureOwner(ctx, log, fakeClient, project)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(project), result)).To(Succeed())
			Expect(result.ResourceVersion).To(Equal(resourceVersion))
		})

		It("should add the owner as member if it is missing", func() {
			project.Spec.Owner = owner.DeepCopy()
			project.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: other, Role: gardencorev1beta1.ProjectMemberViewer},
			}

			result := ensureOwnerAndGet()
			Expect(result.Spec.Owner).To(Equal(&owner))
			Expect(result.Spec.Members).To(ConsistOf(
				gardencorev1beta1.ProjectMember{Subject: other, Role: gardencorev1beta1.ProjectMemberViewer},
				gardencorev1beta1.ProjectMember{Subject: owner, Role: gardencorev1beta1.ProjectMemberAdmin, Roles: []string{gardencorev1beta1.ProjectMemberOwner}},
			))
		})

		It("should add the admin and owner roles to the owner member", func() {
			project.Spec.Owner = owner.DeepCopy()
			project.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: owner, Role: gardencorev1beta1.ProjectMemberViewer},
			}

			result := ensureOwnerAndGet()
			Expect(result.Spec.Members).To(ConsistOf(
				gardencorev1beta1.ProjectMember{Subject: owner, Role: gardencorev1beta1.ProjectMemberViewer, Roles: []string{gardencorev1beta1.ProjectMemberAdmin, gardencorev1beta1.ProjectMemberOwner}},
			))
		})

		It("should add the admin and owner roles to a ServiceAccount member matching a User owner without duplicating it", func() {
			saUserOwner := rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:serviceaccount:garden-demo:robot"}
			saMember := rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Namespace: "garden-demo", Name: "robot"}
			project.Spec.Owner = saUserOwner.DeepCopy()
			project.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: saMember, Role: gardencorev1beta1.ProjectMemberViewer},
			}

			result := ensureOwnerAndGet()
			Expect(result.Spec.Owner).To(Equal(&saUserOwner))
			Expect(result.Spec.Members).To(ConsistOf(
				gardencorev1beta1.ProjectMember{Subject: saMember, Role: gardencorev1beta1.ProjectMemberViewer, Roles: []string{gardencorev1beta1.ProjectMemberAdmin, gardencorev1beta1.ProjectMemberOwner}},
			))
		})

		It("should remove the owner role from other members", func() {
			project.Spec.Owner = owner.DeepCopy()
			project.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: owner, Role: gardencorev1beta1.ProjectMemberAdmin, Roles: []string{gardencorev1beta1.ProjectMemberOwner}},
				{Subject: other, Role: gardencorev1beta1.ProjectMemberOwner, Roles: []string{gardencorev1beta1.ProjectMemberViewer}},
			}

			result := ensureOwnerAndGet()
			Expect(result.Spec.Members).To(ConsistOf(
				gardencorev1beta1.ProjectMember{Subject: owner, Role: gardencorev1beta1.ProjectMemberAdmin, Roles: []string{gardencorev1beta1.ProjectMemberOwner}},
				gardencorev1beta1.ProjectMember{Subject: other, Role: gardencorev1beta1.ProjectMemberViewer},
			))
		})

		It("should use the member with the owner role if no owner is set", func() {
			project.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: other, Role: gardencorev1beta1.ProjectMemberViewer},
				{Subject: owner, Role: gardencorev1beta1.ProjectMemberOwner},
			}

			result := ensureOwnerAndGet()
			Expect(result.Spec.Owner).To(Equal(&owner))
			Expect(result.Spec.Members).To(ConsistOf(
				gardencorev1beta1.ProjectMember{Subject: other, Role: gardencorev1beta1.ProjectMemberViewer},
				gardencorev1beta1.ProjectMember{Subject: owner, Role: gardencorev1beta1.ProjectMemberOwner, Roles: []string{gardencorev1beta1.ProjectMemberAdmin}},
			))
		})

		It("should assign the placeholder owner if no owner is set and no member has the owner role", func() {
			project.Spec.Members = []gardencorev1beta1.ProjectMember{
				{Subject: other, Role: gardencorev1beta1.ProjectMemberAdmin},
			}

			result := ensureOwnerAndGet()
			Expect(result.Spec.Owner).To(Equal(&placeholderOwner))
			Expect(result.Spec.Members).To(ConsistOf(
				gardencorev1beta1.ProjectMember{Subject: other, Role: gardencorev1beta1.ProjectMemberAdmin},
				gardencorev1beta1.ProjectMember{Subject: placeholderOwner, Role: gardencorev1beta1.ProjectMemberAdmin, Roles: []string{gardencorev1beta1.ProjectMemberOwner}},
			))
		})

		It("should ensure the owner for projects in deletion", func() {
			project.Finalizers = []string{gardencorev1beta1.GardenerName}
			project.Spec.Owner = owner.DeepCopy()
			Expect(fakeClient.Create(ctx, project)).To(Succeed())
			Expect(fakeClient.Delete(ctx, project)).To(Succeed())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(project), project)).To(Succeed())
			Expect(project.DeletionTimestamp).NotTo(BeNil())

			Expect(ensureOwner(ctx, log, fakeClient, project)).To(Succeed())

			result := &gardencorev1beta1.Project{}
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(project), result)).To(Succeed())
			Expect(result.Spec.Members).To(ConsistOf(
				gardencorev1beta1.ProjectMember{Subject: owner, Role: gardencorev1beta1.ProjectMemberAdmin, Roles: []string{gardencorev1beta1.ProjectMemberOwner}},
			))
		})

		DescribeTable("Reconcile handling of ensureOwner failures",
			func(deleting bool, patchErr error, expectFailedPhase bool, expectedEventReason string) {
				if deleting {
					project.Finalizers = []string{gardencorev1beta1.GardenerName}
				}
				project.Spec.Owner = owner.DeepCopy()

				recorder := events.NewFakeRecorder(1)
				c := fakeclient.NewClientBuilder().
					WithScheme(kubernetes.GardenScheme).
					WithStatusSubresource(&gardencorev1beta1.Project{}).
					WithInterceptorFuncs(interceptor.Funcs{
						Patch: func(_ context.Context, _ client.WithWatch, _ client.Object, _ client.Patch, _ ...client.PatchOption) error {
							return patchErr
						},
					}).
					Build()

				Expect(c.Create(ctx, project)).To(Succeed())
				if deleting {
					Expect(c.Delete(ctx, project)).To(Succeed())
				}

				r := &Reconciler{Client: c, Recorder: recorder}
				_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: project.Name}})
				Expect(err).To(MatchError(ContainSubstring("failed to ensure project owner")))

				result := &gardencorev1beta1.Project{}
				Expect(c.Get(ctx, client.ObjectKeyFromObject(project), result)).To(Succeed())
				if expectFailedPhase {
					Expect(result.Status.Phase).To(Equal(gardencorev1beta1.ProjectFailed))
					Expect(recorder.Events).To(Receive(And(
						ContainSubstring(expectedEventReason),
						ContainSubstring("Error while ensuring project owner"),
					)))
				} else {
					Expect(result.Status.Phase).To(BeEmpty())
					Expect(recorder.Events).NotTo(Receive())
				}
			},
			Entry("non-conflict error during reconcile", false, errors.New("patch failed"), true, gardencorev1beta1.ProjectEventNamespaceReconcileFailed),
			Entry("non-conflict error during deletion", true, errors.New("patch failed"), true, gardencorev1beta1.ProjectEventNamespaceDeletionFailed),
			Entry("conflict error", false, apierrors.NewConflict(schema.GroupResource{Group: gardencorev1beta1.GroupName, Resource: "projects"}, projectName, errors.New("conflict")), false, ""),
		)
	})
})
