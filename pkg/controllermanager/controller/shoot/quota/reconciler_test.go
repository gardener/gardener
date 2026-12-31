// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package quota_test

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/clock"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	controllermanagerconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/controllermanager/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	shootquota "github.com/gardener/gardener/pkg/controllermanager/controller/shoot/quota"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Reconciler", func() {
	var (
		ctx        = context.TODO()
		fakeClient client.Client
		reconciler reconcile.Reconciler

		lifetime           = new(int32(1))
		namespace          = "test-namespace"
		quotaName          = "test-quota"
		quota              *gardencorev1beta1.Quota
		secretBinding      *gardencorev1beta1.SecretBinding
		credentialsBinding *securityv1alpha1.CredentialsBinding
		shoot              *gardencorev1beta1.Shoot
	)

	BeforeEach(func() {
		fakeClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).Build()

		reconciler = &shootquota.Reconciler{
			Client: fakeClient,
			Clock:  clock.RealClock{},
			Config: controllermanagerconfigv1alpha1.ShootQuotaControllerConfiguration{
				ConcurrentSyncs: new(int32(1)),
				SyncPeriod:      &metav1.Duration{},
			},
		}
		quota = &gardencorev1beta1.Quota{
			ObjectMeta: metav1.ObjectMeta{
				Name:      quotaName,
				Namespace: namespace,
			},
			Spec: gardencorev1beta1.QuotaSpec{
				ClusterLifetimeDays: new(int32(1)),
			},
		}

		secretBinding = &gardencorev1beta1.SecretBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "test-secretbinding", Namespace: namespace},
			Quotas: []corev1.ObjectReference{
				{
					Name:      quotaName,
					Namespace: namespace,
				},
			},
		}

		credentialsBinding = &securityv1alpha1.CredentialsBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "test-credentialsbinding", Namespace: namespace},
			Quotas: []corev1.ObjectReference{
				{
					Name:      quotaName,
					Namespace: namespace,
				},
			},
		}

		shoot = &gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{Name: "test-shoot", Namespace: namespace, CreationTimestamp: metav1.Now()},
			Spec: gardencorev1beta1.ShootSpec{
				SecretBindingName: new("test-secretbinding"),
			},
		}
	})

	It("should delete the shoot using secret binding because it is expired", func() {
		expiredTime := shoot.CreationTimestamp.Add(-(time.Duration(*lifetime*24) * time.Hour) * 2)
		shoot.Annotations = map[string]string{
			"shoot.gardener.cloud/expiration-timestamp": expiredTime.Format(time.RFC3339),
		}

		Expect(fakeClient.Create(ctx, quota)).To(Succeed())
		Expect(fakeClient.Create(ctx, secretBinding)).To(Succeed())
		Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

		result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: shoot.Name, Namespace: shoot.Namespace}})
		Expect(result).To(Equal(reconcile.Result{}))
		Expect(err).NotTo(HaveOccurred())
		Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(BeNotFoundError())
	})

	It("should not delete the shoot using secret binding because it is not expired", func() {
		notExpiredTime := shoot.CreationTimestamp.Add((time.Duration(*lifetime*24) * time.Hour) * 2)
		shoot.Annotations = map[string]string{
			"shoot.gardener.cloud/expiration-timestamp": notExpiredTime.Format(time.RFC3339),
		}

		Expect(fakeClient.Create(ctx, quota)).To(Succeed())
		Expect(fakeClient.Create(ctx, secretBinding)).To(Succeed())
		Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

		result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: shoot.Name, Namespace: shoot.Namespace}})
		Expect(result).To(Equal(reconcile.Result{}))
		Expect(err).NotTo(HaveOccurred())
		Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
	})

	It("should delete the shoot using credentials binding because it is expired", func() {
		expiredTime := shoot.CreationTimestamp.Add(-(time.Duration(*lifetime*24) * time.Hour) * 2)
		shoot.Annotations = map[string]string{
			"shoot.gardener.cloud/expiration-timestamp": expiredTime.Format(time.RFC3339),
		}
		shoot.Spec.SecretBindingName = nil
		shoot.Spec.CredentialsBindingName = &credentialsBinding.Name

		Expect(fakeClient.Create(ctx, quota)).To(Succeed())
		Expect(fakeClient.Create(ctx, credentialsBinding)).To(Succeed())
		Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

		result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: shoot.Name, Namespace: shoot.Namespace}})
		Expect(result).To(Equal(reconcile.Result{}))
		Expect(err).NotTo(HaveOccurred())
		Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(BeNotFoundError())
	})

	It("should not delete the shoot using credentials binding because it is not expired", func() {
		notExpiredTime := shoot.CreationTimestamp.Add((time.Duration(*lifetime*24) * time.Hour) * 2)
		shoot.Annotations = map[string]string{
			"shoot.gardener.cloud/expiration-timestamp": notExpiredTime.Format(time.RFC3339),
		}
		shoot.Spec.SecretBindingName = nil
		shoot.Spec.CredentialsBindingName = &credentialsBinding.Name

		Expect(fakeClient.Create(ctx, quota)).To(Succeed())
		Expect(fakeClient.Create(ctx, credentialsBinding)).To(Succeed())
		Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

		result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: shoot.Name, Namespace: shoot.Namespace}})
		Expect(result).To(Equal(reconcile.Result{}))
		Expect(err).NotTo(HaveOccurred())
		Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
	})

	It("should set the expiration timestamp annotation on the shoot", func() {
		Expect(fakeClient.Create(ctx, quota)).To(Succeed())
		Expect(fakeClient.Create(ctx, secretBinding)).To(Succeed())
		Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

		result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: shoot.Name, Namespace: shoot.Namespace}})
		Expect(result).To(Equal(reconcile.Result{}))
		Expect(err).NotTo(HaveOccurred())
		Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
		_, ok := shoot.Annotations["shoot.gardener.cloud/expiration-timestamp"]
		Expect(ok).To(BeTrue())
	})

	Context("delete-after annotation", func() {
		var (
			fakeClock *testclock.FakeClock
			request   reconcile.Request
		)

		BeforeEach(func() {
			fakeClock = testclock.NewFakeClock(time.Now().Truncate(time.Second))
			reconciler = &shootquota.Reconciler{
				Client: fakeClient,
				Clock:  fakeClock,
				Config: controllermanagerconfigv1alpha1.ShootQuotaControllerConfiguration{
					SyncPeriod: &metav1.Duration{Duration: time.Hour},
				},
			}
			shoot.CreationTimestamp = metav1.NewTime(fakeClock.Now())
			shoot.Spec.SecretBindingName = nil
			request = reconcile.Request{NamespacedName: types.NamespacedName{Name: shoot.Name, Namespace: shoot.Namespace}}
		})

		It("should delete the shoot without quota because delete-after has passed", func() {
			shoot.Annotations = map[string]string{"shoot.gardener.cloud/delete-after": fakeClock.Now().Format(time.RFC3339)}
			Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

			result, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{}))
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(BeNotFoundError())
		})

		It("should requeue until delete-after if it is earlier than the sync period", func() {
			shoot.Annotations = map[string]string{"shoot.gardener.cloud/delete-after": fakeClock.Now().Add(10 * time.Minute).Format(time.RFC3339)}
			Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

			result, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{RequeueAfter: 10 * time.Minute}))
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
			Expect(shoot.Annotations).To(HaveKey("shoot.gardener.cloud/delete-after"))
		})

		It("should requeue after the sync period if delete-after is later", func() {
			shoot.Annotations = map[string]string{"shoot.gardener.cloud/delete-after": fakeClock.Now().Add(48 * time.Hour).Format(time.RFC3339)}
			Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

			result, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{RequeueAfter: time.Hour}))
		})

		It("should use delete-after if it is earlier than the quota expiration", func() {
			shoot.Spec.SecretBindingName = &secretBinding.Name
			shoot.Annotations = map[string]string{"shoot.gardener.cloud/delete-after": fakeClock.Now().Add(-time.Minute).Format(time.RFC3339)}
			Expect(fakeClient.Create(ctx, quota)).To(Succeed())
			Expect(fakeClient.Create(ctx, secretBinding)).To(Succeed())
			Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(BeNotFoundError())
		})

		It("should use the quota expiration if it is earlier than delete-after", func() {
			shoot.Spec.SecretBindingName = &secretBinding.Name
			shoot.Annotations = map[string]string{
				"shoot.gardener.cloud/delete-after":         fakeClock.Now().Add(48 * time.Hour).Format(time.RFC3339),
				"shoot.gardener.cloud/expiration-timestamp": fakeClock.Now().Add(-time.Minute).Format(time.RFC3339),
			}
			Expect(fakeClient.Create(ctx, quota)).To(Succeed())
			Expect(fakeClient.Create(ctx, secretBinding)).To(Succeed())
			Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(BeNotFoundError())
		})

		It("should not delete the shoot when the quota was removed but keep honoring delete-after", func() {
			shoot.Annotations = map[string]string{
				"shoot.gardener.cloud/delete-after":         fakeClock.Now().Add(10 * time.Minute).Format(time.RFC3339),
				"shoot.gardener.cloud/expiration-timestamp": fakeClock.Now().Add(-time.Minute).Format(time.RFC3339),
			}
			Expect(fakeClient.Create(ctx, shoot)).To(Succeed())

			result, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{RequeueAfter: 10 * time.Minute}))
			Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
			Expect(shoot.Annotations).NotTo(HaveKey("shoot.gardener.cloud/expiration-timestamp"))
			Expect(shoot.Annotations).To(HaveKey("shoot.gardener.cloud/delete-after"))
		})
	})
})
