// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardenlet

import (
	"context"
	"errors"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	"go.uber.org/mock/gomock"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	seedmanagementv1alpha1 "github.com/gardener/gardener/pkg/apis/seedmanagement/v1alpha1"
	mockgardenletdeployer "github.com/gardener/gardener/pkg/controller/gardenletdeployer/mock"
	operatorclient "github.com/gardener/gardener/pkg/operator/client"
)

var _ = Describe("Gardenlet reconciler kstatus conditions", func() {
	var (
		ctx              context.Context
		log              logr.Logger
		virtualClient    client.Client
		reconciler       *Reconciler
		gardenlet        *seedmanagementv1alpha1.Gardenlet
		fakeClock        *testclock.FakeClock
		ctrl             *gomock.Controller
		mockActuator     *mockgardenletdeployer.MockInterface
		statusUpdates    []seedmanagementv1alpha1.GardenletStatus
		failSecretDelete bool
	)

	BeforeEach(func() {
		ctx = context.Background()
		log = logr.Discard()
		logf.IntoContext(ctx, log)

		fakeClock = testclock.NewFakeClock(time.Now())

		ctrl = gomock.NewController(GinkgoT())
		mockActuator = mockgardenletdeployer.NewMockInterface(ctrl)

		statusUpdates = nil
		failSecretDelete = false

		gardenlet = &seedmanagementv1alpha1.Gardenlet{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "test-gardenlet",
				Namespace:  "garden",
				Generation: 5,
			},
			Spec: seedmanagementv1alpha1.GardenletSpec{
				Config: runtime.RawExtension{Raw: []byte("{}")},
			},
		}

		virtualClient = fakeclient.NewClientBuilder().
			WithScheme(operatorclient.VirtualScheme).
			WithStatusSubresource(&seedmanagementv1alpha1.Gardenlet{}).
			WithInterceptorFuncs(interceptor.Funcs{
				SubResourcePatch: func(ctx context.Context, c client.Client, subResourceName string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
					if subResourceName == "status" {
						if g, ok := obj.(*seedmanagementv1alpha1.Gardenlet); ok {
							statusUpdates = append(statusUpdates, *g.Status.DeepCopy())
						}
					}
					return c.SubResource(subResourceName).Patch(ctx, obj, patch, opts...)
				},
				Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
					if _, ok := obj.(*corev1.Secret); ok && failSecretDelete {
						return errors.New("cannot delete secret")
					}
					return c.Delete(ctx, obj, opts...)
				},
			}).
			Build()

		reconciler = &Reconciler{
			VirtualClient:               virtualClient,
			DefaultGardenClusterAddress: "https://garden.local",
			Clock:                       fakeClock,
		}

		Expect(virtualClient.Create(ctx, gardenlet)).To(Succeed())
	})

	Describe("reconciliation start and success", func() {
		It("sets Reconciling=True when the reconciler starts reconciling the resource and the condition is removed upon a successful reconcile", func() {
			Expect(virtualClient.Create(ctx, &gardencorev1beta1.Seed{
				ObjectMeta: metav1.ObjectMeta{Name: gardenlet.Name},
			})).To(Succeed())

			result, err := reconciler.reconcile(ctx, log, gardenlet, mockActuator)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{}))

			Expect(statusUpdates).NotTo(BeEmpty())

			By("ObservedGeneration must equal Generation at start")
			Expect(statusUpdates[0].ObservedGeneration).To(Equal(gardenlet.Generation))

			By("Reconciling must be True when the reconciler starts reconciling")
			Expect(statusUpdates[0].Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionReconciling),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))

			updated := &seedmanagementv1alpha1.Gardenlet{}
			Expect(virtualClient.Get(ctx, client.ObjectKeyFromObject(gardenlet), updated)).To(Succeed())

			By("ObservedGeneration must equal Generation")
			Expect(updated.Status.ObservedGeneration).To(Equal(gardenlet.Generation))

			By("Reconciling condition must be removed upon a successful reconcile")
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionReconciling),
			})))

			By("SeedRegistered must be True")
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(seedmanagementv1alpha1.SeedRegistered),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))
		})
	})

	Describe("transient reconciliation failures", func() {
		var secret *corev1.Secret

		BeforeEach(func() {
			Expect(virtualClient.Create(ctx, &gardencorev1beta1.Seed{
				ObjectMeta: metav1.ObjectMeta{Name: gardenlet.Name},
			})).To(Succeed())

			secret = &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gardenlet-kubeconfig",
					Namespace: gardenlet.Namespace,
				},
			}
			Expect(virtualClient.Create(ctx, secret)).To(Succeed())

			patch := client.MergeFrom(gardenlet.DeepCopy())
			gardenlet.Spec.KubeconfigSecretRef = &corev1.LocalObjectReference{Name: secret.Name}
			Expect(virtualClient.Patch(ctx, gardenlet, patch)).To(Succeed())
		})

		It("persists Reconciling=True condition across transient failures and removes it upon a successful reconciliation run", func() {
			failSecretDelete = true

			result, err := reconciler.reconcile(ctx, log, gardenlet, mockActuator)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{}))

			updated := &seedmanagementv1alpha1.Gardenlet{}
			Expect(virtualClient.Get(ctx, client.ObjectKeyFromObject(gardenlet), updated)).To(Succeed())

			By("ObservedGeneration must equal Generation")
			Expect(updated.Status.ObservedGeneration).To(Equal(gardenlet.Generation))

			By("SeedRegistered must be False with ReconcileError reason")
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":    Equal(seedmanagementv1alpha1.SeedRegistered),
				"Status":  Equal(gardencorev1beta1.ConditionFalse),
				"Reason":  Equal(gardencorev1beta1.EventReconcileError),
				"Message": ContainSubstring("could not delete kubeconfig secret"),
			})))

			By("Reconciling condition must be set to True despite the transient reconciliation failure")
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionReconciling),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))

			By("Reconciling condition persists across subsequent transient failures")
			Expect(virtualClient.Get(ctx, client.ObjectKeyFromObject(gardenlet), gardenlet)).To(Succeed())
			result, err = reconciler.reconcile(ctx, log, gardenlet, mockActuator)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{}))

			Expect(virtualClient.Get(ctx, client.ObjectKeyFromObject(gardenlet), updated)).To(Succeed())
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(seedmanagementv1alpha1.SeedRegistered),
				"Status": Equal(gardencorev1beta1.ConditionFalse),
				"Reason": Equal(gardencorev1beta1.EventReconcileError),
			})))
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(gardencorev1beta1.ConditionReconciling),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
			})))

			By("Reconciling condition is removed upon a successful reconciliation run")
			failSecretDelete = false

			Expect(virtualClient.Get(ctx, client.ObjectKeyFromObject(gardenlet), gardenlet)).To(Succeed())
			result, err = reconciler.reconcile(ctx, log, gardenlet, mockActuator)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{}))

			Expect(virtualClient.Get(ctx, client.ObjectKeyFromObject(gardenlet), updated)).To(Succeed())
			Expect(updated.Status.ObservedGeneration).To(Equal(gardenlet.Generation))
			Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(seedmanagementv1alpha1.SeedRegistered),
				"Status": Equal(gardencorev1beta1.ConditionTrue),
				"Reason": Equal(gardencorev1beta1.EventReconciled),
			})))
			Expect(updated.Status.Conditions).NotTo(ContainElement(MatchFields(IgnoreExtras, Fields{
				"Type": Equal(gardencorev1beta1.ConditionReconciling),
			})))
			Expect(updated.Spec.KubeconfigSecretRef).To(BeNil())
		})
	})
})
