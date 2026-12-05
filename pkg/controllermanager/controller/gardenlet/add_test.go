// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardenlet_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	seedmanagementv1alpha1 "github.com/gardener/gardener/pkg/apis/seedmanagement/v1alpha1"
	. "github.com/gardener/gardener/pkg/controllermanager/controller/gardenlet"
)

var _ = Describe("Add", func() {
	var reconciler *Reconciler

	BeforeEach(func() {
		reconciler = &Reconciler{GardenNamespace: "garden"}
	})

	Describe("GardenletPredicate", func() {
		var (
			p         predicate.Predicate
			gardenlet *seedmanagementv1alpha1.Gardenlet
		)

		BeforeEach(func() {
			p = reconciler.GardenletPredicate()
			gardenlet = &seedmanagementv1alpha1.Gardenlet{}
		})

		Describe("#Create", func() {
			It("should return true", func() {
				Expect(p.Create(event.CreateEvent{Object: gardenlet})).To(BeTrue())
			})
		})

		Describe("#Update", func() {
			var gardenletNew *seedmanagementv1alpha1.Gardenlet

			BeforeEach(func() {
				gardenletNew = gardenlet.DeepCopy()
			})

			It("should return false if the owner references did not change", func() {
				Expect(p.Update(event.UpdateEvent{ObjectOld: gardenlet, ObjectNew: gardenletNew})).To(BeFalse())
			})

			It("should return true if the owner references changed", func() {
				gardenletNew.OwnerReferences = []metav1.OwnerReference{{APIVersion: "core.gardener.cloud/v1beta1", Kind: "Seed", Name: "some-seed"}}
				Expect(p.Update(event.UpdateEvent{ObjectOld: gardenlet, ObjectNew: gardenletNew})).To(BeTrue())
			})

			It("should return true if the owner references got removed", func() {
				gardenlet.OwnerReferences = []metav1.OwnerReference{{APIVersion: "core.gardener.cloud/v1beta1", Kind: "Seed", Name: "some-seed"}}
				Expect(p.Update(event.UpdateEvent{ObjectOld: gardenlet, ObjectNew: gardenletNew})).To(BeTrue())
			})
		})

		Describe("#Delete", func() {
			It("should return false", func() {
				Expect(p.Delete(event.DeleteEvent{Object: gardenlet})).To(BeFalse())
			})
		})

		Describe("#Generic", func() {
			It("should return false", func() {
				Expect(p.Generic(event.GenericEvent{Object: gardenlet})).To(BeFalse())
			})
		})
	})

	Describe("#MapSeedToGardenlet", func() {
		It("should map the Seed to the Gardenlet in the garden namespace", func() {
			seed := &gardencorev1beta1.Seed{ObjectMeta: metav1.ObjectMeta{Name: "some-seed"}}
			Expect(reconciler.MapSeedToGardenlet(context.Background(), seed)).To(ConsistOf(reconcile.Request{NamespacedName: types.NamespacedName{Namespace: "garden", Name: "some-seed"}}))
		})
	})

	Describe("#MapShootToGardenlet", func() {
		It("should map the Shoot to the self-hosted Gardenlet in the Shoot's namespace", func() {
			shoot := &gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Name: "some-shoot", Namespace: "garden-local"}}
			Expect(reconciler.MapShootToGardenlet(context.Background(), shoot)).To(ConsistOf(reconcile.Request{NamespacedName: types.NamespacedName{Namespace: "garden-local", Name: "self-hosted-shoot-some-shoot"}}))
		})
	})
})
