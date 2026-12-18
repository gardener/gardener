// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package seed

import (
	"context"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	fakekubernetes "github.com/gardener/gardener/pkg/client/kubernetes/fake"
)

var _ = Describe("Seed reconciler kstatus conditions", func() {
	var (
		ctx          context.Context
		gardenClient client.Client
		reconciler   *Reconciler
		seed         *gardencorev1beta1.Seed
		fakeClock    *testclock.FakeClock
	)

	BeforeEach(func() {
		ctx = context.Background()
		logf.IntoContext(ctx, logr.Discard())

		fakeClock = testclock.NewFakeClock(time.Now())

		seed = &gardencorev1beta1.Seed{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "test-seed",
				Generation: 3,
			},
		}

		gardenClient = fakeclient.NewClientBuilder().
			WithScheme(kubernetes.GardenScheme).
			WithStatusSubresource(&gardencorev1beta1.Seed{}).
			Build()

		reconciler = &Reconciler{
			GardenClient: gardenClient,
			SeedClientSet: fakekubernetes.NewClientSetBuilder().
				WithClient(fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()).
				WithVersion("1.30.0").
				Build(),
			Config: gardenletconfigv1alpha1.GardenletConfiguration{
				Controllers: &gardenletconfigv1alpha1.GardenletControllerConfiguration{
					Seed: &gardenletconfigv1alpha1.SeedControllerConfiguration{
						SyncPeriod: &metav1.Duration{Duration: time.Minute},
					},
				},
				SeedConfig: &gardenletconfigv1alpha1.SeedConfig{
					SeedTemplate: gardencorev1beta1.SeedTemplate{
						ObjectMeta: metav1.ObjectMeta{Name: "test-seed"},
					},
				},
			},
			Identity:        &gardencorev1beta1.Gardener{Version: "1.2.3"},
			GardenNamespace: "garden-test-seed",
			Clock:           fakeClock,
		}

		Expect(gardenClient.Create(ctx, seed)).To(Succeed())
	})

	Describe("reconciliation start and success", func() {
		It("sets Reconciling=True when the reconciler starts reconciling and removes the condition upon a successful reconcile", func() {
			Expect(reconciler.updateStatusOperationStart(ctx, seed, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())

			updated := &gardencorev1beta1.Seed{}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(seed), updated)).To(Succeed())

			By("ObservedGeneration must equal Generation")
			Expect(updated.Status.ObservedGeneration).To(Equal(seed.Generation))

			By("Reconciling must be True when the reconciler starts reconciling")
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionReconciling),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))

			Expect(reconciler.updateStatusOperationSuccess(ctx, updated, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(seed), updated)).To(Succeed())

			By("ObservedGeneration must equal Generation")
			Expect(updated.Status.ObservedGeneration).To(Equal(seed.Generation))

			By("Reconciling condition must be removed upon a successful reconcile")
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionReconciling),
			})))
		})
	})

	Describe("transient reconciliation failures", func() {
		It("persists Reconciling=True condition across transient failures and removes it upon a successful reconciliation run", func() {
			result, err := reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: client.ObjectKey{Name: seed.Name},
			})
			Expect(err).To(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{}))

			updated := &gardencorev1beta1.Seed{}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(seed), updated)).To(Succeed())

			By("ObservedGeneration must equal Generation")
			Expect(updated.Status.ObservedGeneration).To(Equal(seed.Generation))

			By("LastOperation.State must be Error")
			Expect(updated.Status.LastOperation).NotTo(BeNil())
			Expect(updated.Status.LastOperation.State).To(Equal(gardencorev1beta1.LastOperationStateError))

			By("Reconciling condition must be set to True despite the transient reconciliation failure")
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionReconciling),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))

			By("Reconciling condition persists across subsequent transient failures")
			result, err = reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: client.ObjectKey{Name: seed.Name},
			})
			Expect(err).To(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{}))

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(seed), updated)).To(Succeed())
			Expect(updated.Status.LastOperation.State).To(Equal(gardencorev1beta1.LastOperationStateError))
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionReconciling),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))

			By("Reconciling condition is removed upon a successful reconciliation run")
			Expect(reconciler.updateStatusOperationSuccess(ctx, updated, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(seed), updated)).To(Succeed())

			Expect(updated.Status.LastOperation.State).To(Equal(gardencorev1beta1.LastOperationStateSucceeded))
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionReconciling),
			})))
		})
	})
})
