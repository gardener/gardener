// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package project

import (
	"context"
	"fmt"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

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
			}))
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
			Expect(result.Spec.Members).To(BeEmpty())
			Expect(result.Spec.Owner).To(Equal(&rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "system:gardener:project-owner-removed"}))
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
})
