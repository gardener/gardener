// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package state_test

import (
	"context"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	. "github.com/gardener/gardener/pkg/gardenlet/controller/shoot/state"
)

var _ = Describe("Reconciler", func() {
	var (
		ctx                      = context.Background()
		r                        *Reconciler
		gardenClient, seedClient client.Client
		shoot                    *gardencorev1beta1.Shoot
		seed                     *gardencorev1beta1.Seed
		state                    *gardencorev1beta1.ShootState
		namespace                *corev1.Namespace
		request                  reconcile.Request
	)

	BeforeEach(func() {
		now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
		shoot = &gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{Name: "shoot", Namespace: "garden-project"},
			Spec:       gardencorev1beta1.ShootSpec{SeedName: new("seed")},
			Status: gardencorev1beta1.ShootStatus{
				TechnicalID:   "shoot--project--shoot",
				LastOperation: &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeReconcile, State: gardencorev1beta1.LastOperationStateSucceeded},
			},
		}
		seed = &gardencorev1beta1.Seed{ObjectMeta: metav1.ObjectMeta{Name: "seed"}}
		state = &gardencorev1beta1.ShootState{
			ObjectMeta: metav1.ObjectMeta{Name: shoot.Name, Namespace: shoot.Namespace, Annotations: map[string]string{
				v1beta1constants.GardenerTimestamp: now.Add(-48 * time.Hour).Format(time.RFC3339),
			}},
			Spec: gardencorev1beta1.ShootStateSpec{Gardener: []gardencorev1beta1.GardenerResourceData{{
				Name: "saved-secret", Type: v1beta1constants.DataTypeSecret, Data: runtime.RawExtension{Raw: []byte(`{"data":{"key":"c2F2ZWQ="}}`)},
			}}},
		}
		namespace = &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: shoot.Status.TechnicalID}}
		gardenClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).WithStatusSubresource(shoot).WithObjects(shoot, seed, state).Build()
		seedClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).WithObjects(namespace).Build()
		r = &Reconciler{
			GardenClient: gardenClient, GardenAPIReader: gardenClient, SeedClient: seedClient, SeedAPIReader: seedClient,
			SeedName: seed.Name, Clock: testclock.NewFakeClock(now),
			Config: gardenletconfigv1alpha1.ShootStateControllerConfiguration{SyncPeriod: &metav1.Duration{Duration: 24 * time.Hour}},
		}
		request = reconcile.Request{NamespacedName: client.ObjectKeyFromObject(shoot)}
	})

	DescribeTable("should preserve overdue pre-disaster state", func(scenario string) {
		switch scenario {
		case "emergency stop":
			seed.Annotations = map[string]string{v1beta1constants.AnnotationEmergencyStopShootReconciliations: "true"}
			Expect(gardenClient.Update(ctx, seed)).To(Succeed())
		case "missing namespace":
			Expect(seedClient.Delete(ctx, namespace)).To(Succeed())
		case "terminating namespace":
			namespace.Finalizers = []string{"test.gardener.cloud/keep"}
			Expect(seedClient.Update(ctx, namespace)).To(Succeed())
			Expect(seedClient.Delete(ctx, namespace)).To(Succeed())
		case "requested restore":
			shoot.Annotations = map[string]string{v1beta1constants.GardenerOperation: v1beta1constants.GardenerOperationForceRestore}
			Expect(gardenClient.Update(ctx, shoot)).To(Succeed())
		case "ongoing restore":
			shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeRestore, State: gardencorev1beta1.LastOperationStateProcessing}
			Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())
		}
		before := state.DeepCopy()
		result, err := r.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(Equal(RequeueWhenShootIsNotReadyForBackup))
		Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(state), state)).To(Succeed())
		Expect(state).To(Equal(before))
	},
		Entry("when the Seed emergency stop is set", "emergency stop"),
		Entry("when the control plane namespace is missing", "missing namespace"),
		Entry("when the control plane namespace is terminating", "terminating namespace"),
		Entry("before an annotated restore starts", "requested restore"),
		Entry("while restoration is in progress", "ongoing restore"),
	)

	It("should resume periodic backups after the emergency stop is lifted", func() {
		seed.Annotations = map[string]string{v1beta1constants.AnnotationEmergencyStopShootReconciliations: "true"}
		Expect(gardenClient.Update(ctx, seed)).To(Succeed())
		Expect(r.Reconcile(ctx, request)).To(Equal(reconcile.Result{RequeueAfter: RequeueWhenShootIsNotReadyForBackup}))
		delete(seed.Annotations, v1beta1constants.AnnotationEmergencyStopShootReconciliations)
		Expect(gardenClient.Update(ctx, seed)).To(Succeed())
		Expect(seedClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "restored-secret", Namespace: namespace.Name, Labels: map[string]string{"persist": "true"}},
			Data:       map[string][]byte{"key": []byte("restored")},
		})).To(Succeed())
		result, err := r.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(state), state)).To(Succeed())
		Expect(state.Spec.Gardener).To(HaveLen(1))
		Expect(state.Spec.Gardener[0].Name).To(Equal("restored-secret"))
		Expect(state.Annotations[v1beta1constants.GardenerTimestamp]).To(Equal(r.Clock.Now().Format(time.RFC3339)))
	})

	It("should preserve state when reading the namespace fails", func() {
		r.SeedAPIReader = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).WithInterceptorFuncs(interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return fmt.Errorf("seed API unavailable")
			},
		}).Build()
		before := state.DeepCopy()
		_, err := r.Reconcile(ctx, request)
		Expect(err).To(MatchError("failed fetching control plane namespace before ShootState backup: seed API unavailable"))
		Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(state), state)).To(Succeed())
		Expect(state).To(Equal(before))
	})

	It("should preserve state when the Seed cannot be read", func() {
		Expect(gardenClient.Delete(ctx, seed)).To(Succeed())
		before := state.DeepCopy()
		_, err := r.Reconcile(ctx, request)
		Expect(err).To(MatchError(ContainSubstring("failed fetching Seed before ShootState backup")))
		Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(state), state)).To(Succeed())
		Expect(state).To(Equal(before))
	})

	It("should honor the emergency stop even when the cached Seed is stale", func() {
		seed.Annotations = map[string]string{v1beta1constants.AnnotationEmergencyStopShootReconciliations: "true"}
		r.GardenAPIReader = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).WithObjects(shoot, seed).Build()
		before := state.DeepCopy()
		Expect(r.Reconcile(ctx, request)).To(Equal(reconcile.Result{RequeueAfter: RequeueWhenShootIsNotReadyForBackup}))
		Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(state), state)).To(Succeed())
		Expect(state).To(Equal(before))
	})

	It("should not trust a stale cached control plane namespace", func() {
		r.SeedAPIReader = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
		before := state.DeepCopy()
		Expect(r.Reconcile(ctx, request)).To(Equal(reconcile.Result{RequeueAfter: RequeueWhenShootIsNotReadyForBackup}))
		Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(state), state)).To(Succeed())
		Expect(state).To(Equal(before))
	})

	DescribeTable("should back up self-hosted Shoots without a Seed resource", func(existingState, managedInfrastructure bool) {
		shoot.Spec.SeedName = nil
		shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{Name: "control-plane", ControlPlane: &gardencorev1beta1.WorkerControlPlane{}}}
		if managedInfrastructure {
			shoot.Spec.CredentialsBindingName = new("credentials")
		}
		Expect(gardenClient.Update(ctx, shoot)).To(Succeed())
		if !existingState {
			Expect(gardenClient.Delete(ctx, state)).To(Succeed())
			shoot.Status.LastOperation.Type = gardencorev1beta1.LastOperationTypeCreate
			Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())
		}
		Expect(gardenClient.Delete(ctx, seed)).To(Succeed())
		r.SeedName = ""

		Expect(seedClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: metav1.NamespaceSystem}})).To(Succeed())
		Expect(seedClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "self-hosted-secret", Namespace: metav1.NamespaceSystem, Labels: map[string]string{"persist": "true"}},
			Data:       map[string][]byte{"key": []byte("self-hosted")},
		})).To(Succeed())
		// A self-hosted Shoot still has a technical ID, but its state comes from kube-system.
		Expect(seedClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "wrong-namespace", Namespace: shoot.Status.TechnicalID, Labels: map[string]string{"persist": "true"}},
		})).To(Succeed())

		result, err := r.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(state), state)).To(Succeed())
		Expect(state.Spec.Gardener).To(HaveLen(1))
		Expect(state.Spec.Gardener[0].Name).To(Equal("self-hosted-secret"))
		Expect(state.Annotations[v1beta1constants.GardenerTimestamp]).To(Equal(r.Clock.Now().Format(time.RFC3339)))
	},
		Entry("create initial state with unmanaged infrastructure", false, false),
		Entry("update overdue state with unmanaged infrastructure", true, false),
		Entry("create initial state with managed infrastructure", false, true),
		Entry("update overdue state with managed infrastructure", true, true),
	)
})
