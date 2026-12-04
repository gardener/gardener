// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shoot

import (
	"context"
	"fmt"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	fakekubernetes "github.com/gardener/gardener/pkg/client/kubernetes/fake"
)

var _ = Describe("Reconciler", func() {
	var (
		ctx           = context.TODO()
		gardenClient  client.Client
		seedClient    client.Client
		seedClientSet kubernetes.Interface

		namespace  *corev1.Namespace
		shoot      *gardencorev1beta1.Shoot
		reconciler *Reconciler
		fakeClock  *testclock.FakeClock
	)

	BeforeEach(func() {
		namespace = &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: "garden-local"},
		}

		shoot = &gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "shoot",
				Namespace: "namespace",
			},
			Spec: gardencorev1beta1.ShootSpec{
				Provider: gardencorev1beta1.Provider{
					Workers: []gardencorev1beta1.Worker{
						{Name: "worker1", UpdateStrategy: new(gardencorev1beta1.AutoInPlaceUpdate)},
						{Name: "worker2", UpdateStrategy: new(gardencorev1beta1.ManualInPlaceUpdate)},
						{Name: "worker3", UpdateStrategy: new(gardencorev1beta1.AutoRollingUpdate)},
						{Name: "worker4", UpdateStrategy: new(gardencorev1beta1.AutoInPlaceUpdate)},
						{Name: "worker5", UpdateStrategy: new(gardencorev1beta1.ManualInPlaceUpdate)},
					},
				},
				Kubernetes: gardencorev1beta1.Kubernetes{
					Version: "1.33.0",
				},
			},
			Status: gardencorev1beta1.ShootStatus{
				TechnicalID: "shoot--namespace--shoot",
				Credentials: &gardencorev1beta1.ShootCredentials{
					Rotation: &gardencorev1beta1.ShootCredentialsRotation{
						CertificateAuthorities: &gardencorev1beta1.CARotation{
							PendingWorkersRollouts: []gardencorev1beta1.PendingWorkersRollout{
								{Name: "worker1"},
								{Name: "worker3"},
								{Name: "worker5"},
							},
						},
						ServiceAccountKey: &gardencorev1beta1.ServiceAccountKeyRotation{
							PendingWorkersRollouts: []gardencorev1beta1.PendingWorkersRollout{
								{Name: "worker2"},
								{Name: "worker3"},
								{Name: "worker4"},
							},
						},
					},
				},
				InPlaceUpdates: &gardencorev1beta1.InPlaceUpdatesStatus{
					PendingWorkerUpdates: &gardencorev1beta1.PendingWorkerUpdates{
						AutoInPlaceUpdate:   []string{"worker1", "worker4"},
						ManualInPlaceUpdate: []string{"worker2", "worker5"},
					},
				},
				ManualWorkerPoolRollout: &gardencorev1beta1.ManualWorkerPoolRollout{
					PendingWorkersRollouts: []gardencorev1beta1.PendingWorkersRollout{
						{Name: "worker1"},
						{Name: "worker3"},
					},
				},
			},
		}
	})

	Describe("#validateForceRestore", func() {
		BeforeEach(func() {
			seedClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
			seedClientSet = fakekubernetes.NewClientSetBuilder().WithClient(seedClient).WithAPIReader(seedClient).Build()
			reconciler = &Reconciler{SeedClientSet: seedClientSet}
			shoot.Annotations = map[string]string{v1beta1constants.GardenerOperation: v1beta1constants.GardenerOperationForceRestore}
		})

		It("should allow restoring a lost control plane", func() {
			Expect(reconciler.validateForceRestore(ctx, shoot)).To(Succeed())
		})

		It("should not check ordinary reconciliations", func() {
			shoot.Annotations = nil
			reconciler.SeedClientSet = nil
			Expect(reconciler.validateForceRestore(ctx, shoot)).To(Succeed())
		})

		It("should reject an existing control plane without changing operation status on repeated attempts", func() {
			Expect(seedClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: shoot.Status.TechnicalID}})).To(Succeed())
			shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeReconcile, State: gardencorev1beta1.LastOperationStateSucceeded}
			before := shoot.DeepCopy()
			for range 2 {
				_, err := reconciler.reconcileShoot(ctx, logr.Discard(), shoot)
				Expect(err).To(MatchError(`force-restore requires the control plane namespace "shoot--namespace--shoot" to be absent from the Seed`))
				Expect(shoot).To(Equal(before))
			}
		})

		DescribeTable("should allow incomplete restores to resume but guard new restores", func(state gardencorev1beta1.LastOperationState, allowed bool) {
			Expect(seedClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: shoot.Status.TechnicalID}})).To(Succeed())
			shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeRestore, State: state}
			err := reconciler.validateForceRestore(ctx, shoot)
			if allowed {
				Expect(err).To(Succeed())
			} else {
				Expect(err).To(MatchError(ContainSubstring("to be absent from the Seed")))
			}
		},
			Entry("processing", gardencorev1beta1.LastOperationStateProcessing, true),
			Entry("error", gardencorev1beta1.LastOperationStateError, true),
			Entry("failed", gardencorev1beta1.LastOperationStateFailed, true),
			Entry("completed restore", gardencorev1beta1.LastOperationStateSucceeded, false),
		)

		It("should fail closed when the Seed API cannot be read", func() {
			reader := fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).WithInterceptorFuncs(interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return fmt.Errorf("seed API unavailable")
				},
			}).Build()
			reconciler.SeedClientSet = fakekubernetes.NewClientSetBuilder().WithClient(seedClient).WithAPIReader(reader).Build()
			Expect(reconciler.validateForceRestore(ctx, shoot)).To(MatchError("failed checking control plane namespace before force-restore: seed API unavailable"))
		})

		It("should reject Shoots without a previously created control plane", func() {
			shoot.Status.TechnicalID = ""
			Expect(reconciler.validateForceRestore(ctx, shoot)).To(MatchError("force-restore requires a previously created Shoot control plane"))
		})
	})

	Describe("#removeNonExistentPoolsFromPendingWorkersRollouts", func() {
		It("should remove non-existent pools from pending workers rollouts", func() {
			shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{
				{Name: "worker3", UpdateStrategy: new(gardencorev1beta1.AutoRollingUpdate)},
				{Name: "worker4", UpdateStrategy: new(gardencorev1beta1.AutoInPlaceUpdate)},
				{Name: "worker5", UpdateStrategy: new(gardencorev1beta1.ManualInPlaceUpdate)},
			}

			removeNonExistentPoolsFromPendingWorkersRollouts(shoot, false)

			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.PendingWorkersRollouts).To(ConsistOf(
				gardencorev1beta1.PendingWorkersRollout{Name: "worker3"},
				gardencorev1beta1.PendingWorkersRollout{Name: "worker5"},
			))
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.PendingWorkersRollouts).To(ConsistOf(
				gardencorev1beta1.PendingWorkersRollout{Name: "worker3"},
				gardencorev1beta1.PendingWorkersRollout{Name: "worker4"},
			))

			Expect(shoot.Status.ManualWorkerPoolRollout.PendingWorkersRollouts).To(ConsistOf(
				gardencorev1beta1.PendingWorkersRollout{Name: "worker3"},
			))

			Expect(shoot.Status.InPlaceUpdates.PendingWorkerUpdates.AutoInPlaceUpdate).To(ConsistOf("worker4"))
			Expect(shoot.Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate).To(ConsistOf("worker5"))
		})

		It("should remove all worker pools from pending workers rollouts if hibernation is enabled", func() {
			removeNonExistentPoolsFromPendingWorkersRollouts(shoot, true)

			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.PendingWorkersRollouts).To(BeEmpty())
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.PendingWorkersRollouts).To(BeEmpty())
			Expect(shoot.Status.InPlaceUpdates).To(BeNil())
		})
	})

	Describe("#patchShootStatusOperationSuccess", func() {
		BeforeEach(func() {
			gardenClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).WithStatusSubresource(&gardencorev1beta1.Shoot{}).Build()

			seedClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
			seedClientSet = fakekubernetes.NewClientSetBuilder().WithClient(seedClient).Build()

			fakeDateAndTime, _ := time.Parse(time.DateTime, "2024-05-14 19:59:39")
			fakeClock = testclock.NewFakeClock(fakeDateAndTime)

			reconciler = &Reconciler{
				GardenClient:  gardenClient,
				SeedClientSet: seedClientSet,
				Clock:         fakeClock,
				Identity:      &gardencorev1beta1.Gardener{},
			}

			Expect(gardenClient.Create(ctx, namespace)).To(Succeed())
			Expect(gardenClient.Create(ctx, shoot)).To(Succeed())

			shootForCluster := shoot.DeepCopy()
			shootForCluster.TypeMeta = metav1.TypeMeta{APIVersion: gardencorev1beta1.SchemeGroupVersion.String(), Kind: "Shoot"}
			Expect(seedClient.Create(ctx, &extensionsv1alpha1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: shoot.Status.TechnicalID},
				Spec: extensionsv1alpha1.ClusterSpec{
					Shoot: runtime.RawExtension{Object: shootForCluster},
				},
			})).To(Succeed())

			DeferCleanup(func() {
				Expect(gardenClient.Delete(ctx, shoot)).To(Succeed())
				Expect(gardenClient.Delete(ctx, namespace)).To(Succeed())
			})
		})

		DescribeTable("should persist both phases of SSH keypair rotation",
			func(start, complete string) {
				shoot.Annotations = map[string]string{"gardener.cloud/operation": start}
				Expect(gardenClient.Update(ctx, shoot)).To(Succeed())
				Expect(reconciler.updateShootStatusOperationStart(ctx, shoot, shoot.Status.TechnicalID, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())
				Expect(shoot.Status.Credentials.Rotation.SSHKeypair.Phase).To(PointTo(Equal(gardencorev1beta1.RotationPreparing)))
				initiationTime := shoot.Status.Credentials.Rotation.SSHKeypair.LastInitiationTime.DeepCopy()
				fakeClock.Step(time.Minute)
				Expect(reconciler.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())
				Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
				Expect(shoot.Status.Credentials.Rotation.SSHKeypair.Phase).To(PointTo(Equal(gardencorev1beta1.RotationPrepared)))
				Expect(shoot.Status.Credentials.Rotation.SSHKeypair.LastCompletionTime).To(BeNil())

				shoot.Annotations = map[string]string{"gardener.cloud/operation": complete}
				Expect(gardenClient.Update(ctx, shoot)).To(Succeed())
				Expect(reconciler.updateShootStatusOperationStart(ctx, shoot, shoot.Status.TechnicalID, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())
				Expect(shoot.Status.Credentials.Rotation.SSHKeypair.Phase).To(PointTo(Equal(gardencorev1beta1.RotationCompleting)))
				Expect(shoot.Status.Credentials.Rotation.SSHKeypair.LastInitiationTime).To(Equal(initiationTime))
				fakeClock.Step(time.Minute)
				Expect(reconciler.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())
				Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
				Expect(shoot.Status.Credentials.Rotation.SSHKeypair.Phase).To(PointTo(Equal(gardencorev1beta1.RotationCompleted)))
				Expect(shoot.Status.Credentials.Rotation.SSHKeypair.LastCompletionTime.UTC()).To(Equal(fakeClock.Now()))
			},
			Entry("explicit", "rotate-ssh-keypair-start", "rotate-ssh-keypair-complete"),
			Entry("legacy", "rotate-ssh-keypair", "rotate-ssh-keypair"),
			Entry("all credentials", "rotate-credentials-start", "rotate-credentials-complete"),
		)

		It("should clean the pending workers", func() {
			shoot.Status.ManualWorkerPoolRollout.PendingWorkersRollouts = []gardencorev1beta1.PendingWorkersRollout{{Name: "worker-1"}}
			Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())

			Expect(reconciler.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
			Expect(shoot.Status.ManualWorkerPoolRollout.PendingWorkersRollouts).To(BeNil())
		})

		It("should not set the rotation status to Prepared if current status is Preparing and manual in-place update pending workers are present", func() {
			shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase = gardencorev1beta1.RotationPreparing
			shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase = gardencorev1beta1.RotationPreparing
			Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())

			Expect(reconciler.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase).To(Equal(gardencorev1beta1.RotationPreparing))
			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.LastInitiationFinishedTime).To(BeNil())
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase).To(Equal(gardencorev1beta1.RotationPreparing))
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.LastInitiationFinishedTime).To(BeNil())
		})

		It("should set the rotation status to Prepared if current status is Preparing and manual in-place update pending workers are empty", func() {
			shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase = gardencorev1beta1.RotationPreparing
			shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase = gardencorev1beta1.RotationPreparing
			shoot.Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate = nil
			Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())

			Expect(reconciler.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase).To(Equal(gardencorev1beta1.RotationPrepared))
			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.LastInitiationFinishedTime.UTC()).To(Equal(fakeClock.Now()))
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase).To(Equal(gardencorev1beta1.RotationPrepared))
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.LastInitiationFinishedTime.UTC()).To(Equal(fakeClock.Now()))
		})

		It("should not set the rotation status to Prepared if current status is WaitingForWorkersRollout and manual in-place update pending workers are present", func() {
			shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase = gardencorev1beta1.RotationWaitingForWorkersRollout
			shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase = gardencorev1beta1.RotationWaitingForWorkersRollout
			shoot.Status.Credentials.Rotation.CertificateAuthorities.PendingWorkersRollouts = nil
			shoot.Status.Credentials.Rotation.ServiceAccountKey.PendingWorkersRollouts = nil
			Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())

			Expect(reconciler.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase).To(Equal(gardencorev1beta1.RotationWaitingForWorkersRollout))
			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.LastInitiationFinishedTime).To(BeNil())
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase).To(Equal(gardencorev1beta1.RotationWaitingForWorkersRollout))
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.LastInitiationFinishedTime).To(BeNil())
		})

		It("should not set the rotation status to Prepared if current status is WaitingForWorkersRollout and certificateAuthorities.PendingWorkersRollouts are present", func() {
			shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase = gardencorev1beta1.RotationWaitingForWorkersRollout
			shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase = gardencorev1beta1.RotationWaitingForWorkersRollout
			shoot.Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate = nil
			Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())

			Expect(reconciler.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase).To(Equal(gardencorev1beta1.RotationWaitingForWorkersRollout))
			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.LastInitiationFinishedTime).To(BeNil())
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase).To(Equal(gardencorev1beta1.RotationWaitingForWorkersRollout))
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.LastInitiationFinishedTime).To(BeNil())
		})

		It("should set the rotation status to Prepared if current status is WaitingForWorkersRollout and manual in-place update pending workers and certificateAuthorities.PendingWorkersRollouts are empty", func() {
			shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase = gardencorev1beta1.RotationWaitingForWorkersRollout
			shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase = gardencorev1beta1.RotationWaitingForWorkersRollout
			shoot.Status.Credentials.Rotation.CertificateAuthorities.PendingWorkersRollouts = nil
			shoot.Status.Credentials.Rotation.ServiceAccountKey.PendingWorkersRollouts = nil
			shoot.Status.InPlaceUpdates.PendingWorkerUpdates.ManualInPlaceUpdate = nil
			Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())

			Expect(reconciler.patchShootStatusOperationSuccess(ctx, shoot, gardencorev1beta1.LastOperationTypeReconcile)).To(Succeed())

			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.Phase).To(Equal(gardencorev1beta1.RotationPrepared))
			Expect(shoot.Status.Credentials.Rotation.CertificateAuthorities.LastInitiationFinishedTime.UTC()).To(Equal(fakeClock.Now()))
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.Phase).To(Equal(gardencorev1beta1.RotationPrepared))
			Expect(shoot.Status.Credentials.Rotation.ServiceAccountKey.LastInitiationFinishedTime.UTC()).To(Equal(fakeClock.Now()))
		})
	})

	Describe("#removeFinalizerFromShoot", func() {
		BeforeEach(func() {
			gardenClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).WithStatusSubresource(&gardencorev1beta1.Shoot{}).Build()

			seedClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
			seedClientSet = fakekubernetes.NewClientSetBuilder().WithClient(seedClient).Build()

			fakeDateAndTime, _ := time.Parse(time.DateTime, "2024-05-14 19:59:39")
			fakeClock = testclock.NewFakeClock(fakeDateAndTime)

			reconciler = &Reconciler{
				GardenClient:  gardenClient,
				SeedClientSet: seedClientSet,
				Clock:         fakeClock,
			}

			deletionTimestamp := metav1.NewTime(fakeClock.Now())
			shoot.DeletionTimestamp = &deletionTimestamp
			shoot.Finalizers = []string{gardencorev1beta1.GardenerName}
		})

		It("should emit an event and return the error if the finalizer removal fails", func() {
			fakeRecorder := &events.FakeRecorder{Events: make(chan string, 1)}

			gardenClient = fakeclient.NewClientBuilder().
				WithScheme(kubernetes.GardenScheme).
				WithStatusSubresource(&gardencorev1beta1.Shoot{}).
				WithInterceptorFuncs(interceptor.Funcs{
					// Let the status patch ('Delete Succeeded') through, but fail the subsequent finalizer removal
					// (a merge patch on the Shoot's metadata) to exercise the failure path.
					Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
						if _, ok := obj.(*gardencorev1beta1.Shoot); ok && patch.Type() == types.MergePatchType {
							return fmt.Errorf("fake patch error")
						}
						return c.Patch(ctx, obj, patch, opts...)
					},
				}).
				Build()

			reconciler.GardenClient = gardenClient
			reconciler.Recorder = fakeRecorder

			Expect(gardenClient.Create(ctx, shoot)).To(Succeed())

			err := reconciler.removeFinalizerFromShoot(ctx, logr.Discard(), shoot)
			Expect(err).To(MatchError(ContainSubstring("failed to remove finalizer")))

			Eventually(fakeRecorder.Events).Should(Receive(ContainSubstring("failed to remove finalizer")))
		})
	})
})
