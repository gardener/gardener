// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shoot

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

	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	fakekubernetes "github.com/gardener/gardener/pkg/client/kubernetes/fake"
)

var _ = Describe("Shoot reconciler kstatus conditions", func() {
	var (
		ctx          context.Context
		gardenClient client.Client
		reconciler   *Reconciler
		shoot        *gardencorev1beta1.Shoot
		fakeClock    *testclock.FakeClock
		technicalID  = "shoot--garden-project--test-shoot"
	)

	BeforeEach(func() {
		ctx = context.Background()
		logf.IntoContext(ctx, logr.Discard())

		fakeClock = testclock.NewFakeClock(time.Now())

		shoot = &gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "test-shoot",
				Namespace:  "garden-project",
				Generation: 7,
			},
			Spec: gardencorev1beta1.ShootSpec{
				Kubernetes: gardencorev1beta1.Kubernetes{
					Version: "1.31.0",
				},
			},
		}

		gardenClient = fakeclient.NewClientBuilder().
			WithScheme(kubernetes.GardenScheme).
			WithStatusSubresource(&gardencorev1beta1.Shoot{}).
			Build()

		reconciler = &Reconciler{
			GardenClient: gardenClient,
			SeedClientSet: fakekubernetes.NewClientSetBuilder().
				WithClient(fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()).
				WithVersion("1.30.0").
				Build(),
			Config: gardenletconfigv1alpha1.GardenletConfiguration{
				Controllers: &gardenletconfigv1alpha1.GardenletControllerConfiguration{
					Shoot: &gardenletconfigv1alpha1.ShootControllerConfiguration{
						SyncPeriod:    &metav1.Duration{Duration: time.Minute},
						RetryDuration: &metav1.Duration{Duration: 24 * time.Hour},
					},
				},
				SeedConfig: &gardenletconfigv1alpha1.SeedConfig{
					SeedTemplate: gardencorev1beta1.SeedTemplate{
						ObjectMeta: metav1.ObjectMeta{Name: "test-seed"},
					},
				},
			},
			Identity: &gardencorev1beta1.Gardener{Version: "1.2.3"},
			Clock:    fakeClock,
		}

		Expect(gardenClient.Create(ctx, shoot)).To(Succeed())
	})

	Describe("reconciliation start and success", func() {
		It("sets Reconciling=True when the reconciler starts reconciling and removes the condition upon a successful reconcile", func() {
			Expect(reconciler.updateShootStatusOperationStart(
				ctx, shoot, technicalID, gardencorev1beta1.LastOperationTypeReconcile,
			)).To(Succeed())

			updated := &gardencorev1beta1.Shoot{}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())

			By("ObservedGeneration must equal Generation")
			Expect(updated.Status.ObservedGeneration).To(Equal(shoot.Generation))

			By("Reconciling must be True when the reconciler starts reconciling")
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionReconciling),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))

			By("Stalled must be absent")
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionStalled),
			})))

			Expect(reconciler.patchShootStatusOperationSuccess(
				ctx, updated, gardencorev1beta1.LastOperationTypeReconcile,
			)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())

			By("ObservedGeneration must equal Generation")
			Expect(updated.Status.ObservedGeneration).To(Equal(shoot.Generation))

			By("Reconciling condition must be removed upon a successful reconcile")
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionReconciling),
			})))
		})
	})

	Describe("transient reconciliation failures", func() {
		It("persists Reconciling=True condition across transient failures and removes it upon a successful reconciliation run", func() {
			Expect(reconciler.updateShootStatusOperationStart(
				ctx, shoot, technicalID, gardencorev1beta1.LastOperationTypeReconcile,
			)).To(Succeed())

			By("First transient error")
			Expect(reconciler.patchShootStatusOperationError(
				ctx, shoot, "transient error", gardencorev1beta1.LastOperationTypeReconcile, false,
			)).To(Succeed())

			updated := &gardencorev1beta1.Shoot{}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())

			By("LastOperation.State must be Error")
			Expect(updated.Status.LastOperation).NotTo(BeNil())
			Expect(updated.Status.LastOperation.State).To(Equal(gardencorev1beta1.LastOperationStateError))

			By("Reconciling must remain True and Stalled must be absent")
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionReconciling),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionStalled),
			})))

			By("Subsequent transient error")
			Expect(reconciler.updateShootStatusOperationStart(
				ctx, updated, technicalID, gardencorev1beta1.LastOperationTypeReconcile,
			)).To(Succeed())
			Expect(reconciler.patchShootStatusOperationError(
				ctx, updated, "another transient error", gardencorev1beta1.LastOperationTypeReconcile, false,
			)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())
			Expect(updated.Status.LastOperation.State).To(Equal(gardencorev1beta1.LastOperationStateError))
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionReconciling),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionStalled),
			})))

			By("Successful reconciliation removes Reconciling")
			Expect(reconciler.patchShootStatusOperationSuccess(
				ctx, updated, gardencorev1beta1.LastOperationTypeReconcile,
			)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())
			Expect(updated.Status.LastOperation.State).To(Equal(gardencorev1beta1.LastOperationStateSucceeded))
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionReconciling),
			})))
		})
	})

	Describe("terminal reconciliation failures (Stalled)", func() {
		var nonRetryableErr = gardencorev1beta1.LastError{
			Description: "non-retryable configuration error",
			Codes:       []gardencorev1beta1.ErrorCode{gardencorev1beta1.ErrorConfigurationProblem},
		}

		BeforeEach(func() {
			Expect(reconciler.updateShootStatusOperationStart(
				ctx, shoot, technicalID, gardencorev1beta1.LastOperationTypeReconcile,
			)).To(Succeed())
		})

		It("sets Stalled=True and removes Reconciling when LastOperation.State becomes Failed", func() {
			Expect(reconciler.patchShootStatusOperationError(
				ctx, shoot, nonRetryableErr.Description,
				gardencorev1beta1.LastOperationTypeReconcile, false, nonRetryableErr,
			)).To(Succeed())

			updated := &gardencorev1beta1.Shoot{}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())

			Expect(updated.Status.LastOperation).NotTo(BeNil())
			Expect(updated.Status.LastOperation.State).To(Equal(gardencorev1beta1.LastOperationStateFailed))

			By("Reconciling must be absent")
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionReconciling),
			})))

			By("Stalled must be True")
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionStalled),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))
		})

		It("removes Stalled=True on a subsequent successful reconciliation", func() {
			Expect(reconciler.patchShootStatusOperationError(
				ctx, shoot, nonRetryableErr.Description,
				gardencorev1beta1.LastOperationTypeReconcile, false, nonRetryableErr,
			)).To(Succeed())

			updated := &gardencorev1beta1.Shoot{}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionStalled),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))

			By("Subsequent reconciliation starts and succeeds")
			Expect(reconciler.updateShootStatusOperationStart(
				ctx, updated, technicalID, gardencorev1beta1.LastOperationTypeReconcile,
			)).To(Succeed())
			Expect(reconciler.patchShootStatusOperationSuccess(
				ctx, updated, gardencorev1beta1.LastOperationTypeReconcile,
			)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())
			Expect(updated.Status.LastOperation.State).To(Equal(gardencorev1beta1.LastOperationStateSucceeded))

			By("Both Reconciling and Stalled must be absent")
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionReconciling),
			})))
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionStalled),
			})))
		})

		It("removes Stalled=True on a subsequent reconcile attempt and reintroduces Stalled=True if that attempt fails with Failed", func() {
			By("First terminal failure sets Stalled=True")
			Expect(reconciler.patchShootStatusOperationError(
				ctx, shoot, nonRetryableErr.Description,
				gardencorev1beta1.LastOperationTypeReconcile, false, nonRetryableErr,
			)).To(Succeed())

			updated := &gardencorev1beta1.Shoot{}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionStalled),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))

			By("Subsequent reconcile attempt removes Stalled and sets Reconciling=True")
			Expect(reconciler.updateShootStatusOperationStart(
				ctx, updated, technicalID, gardencorev1beta1.LastOperationTypeReconcile,
			)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionStalled),
			})))
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionReconciling),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))

			By("Failing again with Failed reintroduces Stalled=True and removes Reconciling")
			Expect(reconciler.patchShootStatusOperationError(
				ctx, updated, nonRetryableErr.Description,
				gardencorev1beta1.LastOperationTypeReconcile, false, nonRetryableErr,
			)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())
			Expect(updated.Status.LastOperation.State).To(Equal(gardencorev1beta1.LastOperationStateFailed))
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionReconciling),
			})))
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionStalled),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))
		})
	})
})
