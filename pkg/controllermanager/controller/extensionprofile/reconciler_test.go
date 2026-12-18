// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package extensionprofile_test

import (
	"context"
	"errors"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	. "github.com/gardener/gardener/pkg/controllermanager/controller/extensionprofile"
)

var _ = Describe("Reconciler", func() {
	const name = "shoot-traefik"

	var (
		ctx        = context.TODO()
		fakeClient client.Client
		fakeClock  *testclock.FakeClock
		reconciler reconcile.Reconciler
		request    reconcile.Request

		extensionProfile *gardencorev1beta1.ExtensionProfile

		now    time.Time
		past   *metav1.Time
		future *metav1.Time
	)

	BeforeEach(func() {
		fakeClock = testclock.NewFakeClock(time.Now())
		now = fakeClock.Now()
		past = &metav1.Time{Time: now.Add(-24 * time.Hour)}
		future = &metav1.Time{Time: now.Add(24 * time.Hour)}

		fakeClient = fakeclient.NewClientBuilder().
			WithScheme(kubernetes.GardenScheme).
			WithStatusSubresource(&gardencorev1beta1.ExtensionProfile{}).
			Build()
		reconciler = &Reconciler{Client: fakeClient, Clock: fakeClock}
		request = reconcile.Request{NamespacedName: types.NamespacedName{Name: name}}

		extensionProfile = &gardencorev1beta1.ExtensionProfile{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: gardencorev1beta1.ExtensionProfileSpec{
				Components: []gardencorev1beta1.ExtensionProfileComponent{
					{
						Name: "traefik",
						Versions: []gardencorev1beta1.ExtensionVersion{
							{
								Version: "3.1.0",
								Lifecycle: []gardencorev1beta1.LifecycleStage{
									{Classification: gardencorev1beta1.ClassificationSupported, StartTime: past},
									{Classification: gardencorev1beta1.ClassificationExpired, StartTime: past},
								},
							},
							{
								Version: "3.2.0",
								Lifecycle: []gardencorev1beta1.LifecycleStage{
									{Classification: gardencorev1beta1.ClassificationPreview},
									{Classification: gardencorev1beta1.ClassificationSupported, StartTime: future},
								},
							},
						},
					},
					{
						Name: "proxy",
						Versions: []gardencorev1beta1.ExtensionVersion{{
							Version:   "1.0.0",
							Lifecycle: []gardencorev1beta1.LifecycleStage{{Classification: gardencorev1beta1.ClassificationSupported}},
						}},
					},
				},
			},
		}
	})

	It("should return nil because object not found", func() {
		result, err := reconciler.Reconcile(ctx, request)
		Expect(result).To(Equal(reconcile.Result{}))
		Expect(err).NotTo(HaveOccurred())
	})

	It("should return err because object reading failed", func() {
		fakeErr := errors.New("fake err")
		fakeClient = fakeclient.NewClientBuilder().
			WithScheme(kubernetes.GardenScheme).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(_ context.Context, _ client.WithWatch, _ client.ObjectKey, _ client.Object, _ ...client.GetOption) error {
					return fakeErr
				},
			}).
			Build()
		reconciler = &Reconciler{Client: fakeClient, Clock: fakeClock}

		result, err := reconciler.Reconcile(ctx, request)
		Expect(result).To(Equal(reconcile.Result{}))
		Expect(err).To(MatchError(ContainSubstring(fakeErr.Error())))
	})

	It("should compute the status classifications and requeue for the next transition", func() {
		Expect(fakeClient.Create(ctx, extensionProfile)).To(Succeed())

		result, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(BeNumerically("~", future.Sub(now), time.Second))

		Expect(fakeClient.Get(ctx, request.NamespacedName, extensionProfile)).To(Succeed())
		Expect(extensionProfile.Status).To(Equal(gardencorev1beta1.ExtensionProfileStatus{
			Components: []gardencorev1beta1.ExtensionProfileComponentStatus{
				{
					Name: "traefik",
					Versions: []gardencorev1beta1.ExpirableVersionStatus{
						{Version: "3.1.0", Classification: gardencorev1beta1.ClassificationExpired},
						{Version: "3.2.0", Classification: gardencorev1beta1.ClassificationPreview},
					},
				},
				{
					Name: "proxy",
					Versions: []gardencorev1beta1.ExpirableVersionStatus{
						{Version: "1.0.0", Classification: gardencorev1beta1.ClassificationSupported},
					},
				},
			},
		}))
	})

	It("should not requeue without upcoming transition", func() {
		extensionProfile.Spec.Components = extensionProfile.Spec.Components[1:]
		Expect(fakeClient.Create(ctx, extensionProfile)).To(Succeed())

		result, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(result).To(Equal(reconcile.Result{}))
	})

	It("should remove the status of components no longer offered", func() {
		extensionProfile.Status.Components = []gardencorev1beta1.ExtensionProfileComponentStatus{{Name: "removed"}}
		extensionProfile.Spec.Components = nil
		Expect(fakeClient.Create(ctx, extensionProfile)).To(Succeed())

		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())

		Expect(fakeClient.Get(ctx, request.NamespacedName, extensionProfile)).To(Succeed())
		Expect(extensionProfile.Status.Components).To(BeEmpty())
	})
})
