// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package namespacedcloudprofile_test

import (
	"context"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/gardener/gardener/pkg/api/indexer"
	"github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	namespacedcloudprofilecontroller "github.com/gardener/gardener/pkg/controllermanager/controller/namespacedcloudprofile"
)

var _ = Describe("NamespacedCloudProfile controller", func() {
	Describe("#MapCloudProfileToNamespacedCloudProfile", func() {
		var (
			ctx        = context.TODO()
			fakeClient client.Client
			log        = logr.Discard()

			reconciler *namespacedcloudprofilecontroller.Reconciler

			namespaceName string

			cloudProfile           *gardencorev1beta1.CloudProfile
			namespacedCloudProfile *gardencorev1beta1.NamespacedCloudProfile
		)

		BeforeEach(func() {
			fakeClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).WithIndex(
				&gardencorev1beta1.NamespacedCloudProfile{},
				core.NamespacedCloudProfileParentRefName,
				indexer.NamespacedCloudProfileParentRefNameIndexerFunc,
			).Build()
			reconciler = &namespacedcloudprofilecontroller.Reconciler{Client: fakeClient, Recorder: &events.FakeRecorder{}}

			namespaceName = "garden-test"

			cloudProfile = &gardencorev1beta1.CloudProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-profile",
				},
			}

			namespacedCloudProfile = &gardencorev1beta1.NamespacedCloudProfile{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "n-profile-1",
					Namespace: namespaceName,
				},
				Spec: gardencorev1beta1.NamespacedCloudProfileSpec{
					Parent: gardencorev1beta1.CloudProfileReference{
						Kind: "CloudProfile",
						Name: cloudProfile.Name,
					},
				},
			}
		})

		It("should successfully find all related NamespacedCloudProfiles referencing a CloudProfile", func() {
			Expect(fakeClient.Create(ctx, cloudProfile)).To(Succeed())
			Expect(fakeClient.Create(ctx, namespacedCloudProfile)).To(Succeed())

			Expect(reconciler.MapCloudProfileToNamespacedCloudProfile(log)(ctx, cloudProfile)).To(ConsistOf(reconcile.Request{NamespacedName: types.NamespacedName{Name: "n-profile-1", Namespace: namespaceName}}))
		})

		It("should successfully return an empty result if no referencing NamespacedCloudProfiles exist", func() {
			Expect(fakeClient.Create(ctx, cloudProfile)).To(Succeed())

			Expect(reconciler.MapCloudProfileToNamespacedCloudProfile(log)(ctx, cloudProfile)).To(BeEmpty())
		})
	})

	Describe("#CloudProfilePredicate", func() {
		var (
			p            predicate.Predicate
			cloudProfile *gardencorev1beta1.CloudProfile
		)

		BeforeEach(func() {
			reconciler := &namespacedcloudprofilecontroller.Reconciler{}
			p = reconciler.CloudProfilePredicate()
			cloudProfile = &gardencorev1beta1.CloudProfile{
				ObjectMeta: metav1.ObjectMeta{Name: "test-profile"},
				Spec: gardencorev1beta1.CloudProfileSpec{
					Type: "local",
				},
			}
		})

		It("should return false for Create, Delete, and Generic events", func() {
			Expect(p.Create(event.CreateEvent{Object: cloudProfile})).To(BeFalse())
			Expect(p.Delete(event.DeleteEvent{Object: cloudProfile})).To(BeFalse())
			Expect(p.Generic(event.GenericEvent{Object: cloudProfile})).To(BeFalse())
		})

		It("should return false when only status changes", func() {
			updated := cloudProfile.DeepCopy()
			updated.Status.Kubernetes = &gardencorev1beta1.KubernetesStatus{
				Versions: []gardencorev1beta1.ExpirableVersionStatus{
					{Version: "1.30.0", Classification: gardencorev1beta1.ClassificationSupported},
				},
			}

			Expect(p.Update(event.UpdateEvent{ObjectOld: cloudProfile, ObjectNew: updated})).To(BeFalse())
		})

		It("should return true when spec changes", func() {
			updated := cloudProfile.DeepCopy()
			updated.Spec.Kubernetes.Versions = []gardencorev1beta1.ExpirableVersion{{Version: "1.30.0"}}

			Expect(p.Update(event.UpdateEvent{ObjectOld: cloudProfile, ObjectNew: updated})).To(BeTrue())
		})
	})
})
