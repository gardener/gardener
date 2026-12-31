// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shoot

import (
	"encoding/json"
	"os"
	"strconv"
	"time"

	druidcorev1alpha1 "github.com/gardener/etcd-druid/api/core/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	shootstate "github.com/gardener/gardener/pkg/utils/gardener/shootstate"
	. "github.com/gardener/gardener/test/e2e"
	. "github.com/gardener/gardener/test/e2e/gardener"
	"github.com/gardener/gardener/test/e2e/gardener/seed"
	shootmigration "github.com/gardener/gardener/test/utils/shoots/migration"
)

// The CI script recreates local2 between the pre-restore and post-restore phases, retaining its backup bucket.
// Expected secrets are passed between test processes in a private temporary file, removed by the CI script.
var _ = Describe("Shoot Tests", Label("Shoot", "control-plane-force-restore"), func() {
	test := func(s *ShootContext) {
		s.Shoot.Spec.SeedName = new(getSeedName(true))
		sentinel := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "force-restore-sentinel", Namespace: "default"}}

		BeforeAll(func() {
			s.Init()
			Expect(os.Getenv("FORCE_RESTORE_TEST_STATE")).NotTo(BeEmpty(), "run via make ci-e2e-kind-force-restore")
		})

		Describe("Before Seed disaster", Label("pre-restore"), func() {
			ItShouldCreateShoot(s)
			ItShouldWaitForShootToBeReconciledAndHealthy(s)
			ItShouldGetResponsibleSeed(s)
			seed.ItShouldInitializeSeedClient(s.SeedContext)
			ItShouldInitializeShootClient(s)

			It("Persist a Shoot data sentinel and wait until it is backed up", func(ctx SpecContext) {
				Eventually(ctx, func(g Gomega) {
					toCreate := &corev1.ConfigMap{
						ObjectMeta: metav1.ObjectMeta{Name: sentinel.Name, Namespace: sentinel.Namespace},
						Data:       map[string]string{"shootUID": string(s.Shoot.UID)},
					}
					g.Expect(client.IgnoreAlreadyExists(s.ShootClient.Create(ctx, toCreate))).To(Succeed())
					g.Expect(s.ShootClient.Get(ctx, client.ObjectKeyFromObject(sentinel), sentinel)).To(Succeed())
					g.Expect(sentinel.Data).To(HaveKeyWithValue("shootUID", string(s.Shoot.UID)))
				}).Should(Succeed())
				revision, err := strconv.ParseUint(sentinel.ResourceVersion, 10, 64)
				Expect(err).To(Succeed())
				Expect(revision).To(BeNumerically(">", 0))

				// Snapshot leases report the last etcd revision persisted to the backup store.
				// Wait for the sentinel's revision, rather than merely sleeping for a snapshot interval.
				etcdMeta := metav1.ObjectMeta{Name: "etcd-main"}
				Eventually(ctx, func(g Gomega) {
					var backedUpRevision uint64
					for _, name := range []string{druidcorev1alpha1.GetFullSnapshotLeaseName(etcdMeta), druidcorev1alpha1.GetDeltaSnapshotLeaseName(etcdMeta)} {
						lease := &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Namespace: s.Shoot.Status.TechnicalID, Name: name}}
						err := s.SeedClient.Get(ctx, client.ObjectKeyFromObject(lease), lease)
						if apierrors.IsNotFound(err) {
							continue
						}
						g.Expect(err).To(Succeed())
						if lease.Spec.HolderIdentity == nil {
							continue
						}
						lastRevision, err := strconv.ParseUint(*lease.Spec.HolderIdentity, 10, 64)
						g.Expect(err).To(Succeed())
						backedUpRevision = max(backedUpRevision, lastRevision)
					}
					g.Expect(backedUpRevision).To(BeNumerically(">=", revision))
				}).WithPolling(10 * time.Second).Should(Succeed())
			}, SpecTimeout(10*time.Minute))

			It("Save comparison elements and wait for ShootState backups before the disaster", func(ctx SpecContext) {
				var secrets map[string]corev1.Secret
				Eventually(ctx, func(g Gomega) {
					var err error
					secrets, err = shootmigration.GetPersistedSecrets(ctx, s.SeedClient, s.Shoot.Status.TechnicalID)
					g.Expect(err).To(Succeed())
					g.Expect(secrets).NotTo(BeEmpty())
					shootState := &gardencorev1beta1.ShootState{}
					g.Expect(s.GardenClient.Get(ctx, client.ObjectKeyFromObject(s.Shoot), shootState)).To(Succeed())
					persisted := make(map[string]corev1.Secret)
					for _, data := range shootState.Spec.Gardener {
						if data.Type != v1beta1constants.DataTypeSecret {
							continue
						}
						var secretState shootstate.SecretState
						g.Expect(json.Unmarshal(data.Data.Raw, &secretState)).To(Succeed())
						secret := corev1.Secret{Data: secretState.Data, Type: secretState.Type, Immutable: secretState.Immutable}
						secret.Labels = data.Labels
						persisted[data.Name] = secret
					}
					g.Expect(shootmigration.ComparePersistedSecrets(secrets, persisted)).To(Succeed())
				}).WithPolling(10 * time.Second).Should(Succeed())

				data, err := json.Marshal(forceRestoreTestState{ShootUID: s.Shoot.UID, Secrets: secrets, Sentinel: *sentinel})
				Expect(err).To(Succeed())
				Expect(os.WriteFile(os.Getenv("FORCE_RESTORE_TEST_STATE"), data, 0600)).To(Succeed()) // #nosec G703 -- Private temporary file supplied by the CI script.
			}, SpecTimeout(5*time.Minute))

			// Block ordinary reconciliation before recovery can regenerate secrets against an empty Seed.
			seed.ItShouldAnnotateSeed(s.SeedContext, map[string]string{
				v1beta1constants.AnnotationEmergencyStopShootReconciliations: "true",
			})
		})

		Describe("After Seed disaster", Label("post-restore"), func() {
			ItShouldGetResponsibleSeed(s)
			// The new process uses the updated endpoint and CA after Kind recreation.
			seed.ItShouldInitializeSeedClient(s.SeedContext)

			It("Wait for a successful Seed reconciliation after cluster recreation", func(ctx SpecContext) {
				// Seed status survives the disaster. Do not accept its old successful operation.
				Eventually(ctx, func(g Gomega) {
					namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: metav1.NamespaceSystem}}
					g.Expect(s.SeedClient.Get(ctx, client.ObjectKeyFromObject(namespace), namespace)).To(Succeed())
					g.Expect(s.GardenClient.Get(ctx, client.ObjectKeyFromObject(s.SeedContext.Seed), s.SeedContext.Seed)).To(Succeed())
					g.Expect(s.SeedContext.Seed.Status.LastOperation).NotTo(BeNil())
					g.Expect(s.SeedContext.Seed.Status.LastOperation.Type).To(Equal(gardencorev1beta1.LastOperationTypeReconcile))
					g.Expect(s.SeedContext.Seed.Status.LastOperation.State).To(Equal(gardencorev1beta1.LastOperationStateSucceeded))
					g.Expect(s.SeedContext.Seed.Status.LastOperation.LastUpdateTime.Time).To(BeTemporally(">", namespace.CreationTimestamp.Time))
				}).Should(Succeed())
			}, SpecTimeout(10*time.Minute))

			seed.ItShouldWaitForSeedToBeReady(s.SeedContext)

			ItShouldAnnotateShoot(s, map[string]string{
				v1beta1constants.GardenerOperation: v1beta1constants.GardenerOperationForceRestore,
			})

			It("Remove the emergency-stop annotation from the Seed", func(ctx SpecContext) {
				Eventually(ctx, func() error {
					if err := s.GardenClient.Get(ctx, client.ObjectKeyFromObject(s.SeedContext.Seed), s.SeedContext.Seed); err != nil {
						return err
					}
					patch := client.MergeFrom(s.SeedContext.Seed.DeepCopy())
					delete(s.SeedContext.Seed.Annotations, v1beta1constants.AnnotationEmergencyStopShootReconciliations)
					return s.GardenClient.Patch(ctx, s.SeedContext.Seed, patch)
				}).Should(Succeed())
			}, SpecTimeout(time.Minute))

			ItShouldWaitForShootToBeReconciledAndHealthy(s)
			ItShouldInitializeShootClient(s)

			It("Verify that Shoot data survived etcd restoration", func(ctx SpecContext) {
				data, err := os.ReadFile(os.Getenv("FORCE_RESTORE_TEST_STATE")) // #nosec G703 -- Private temporary file supplied by the CI script.
				Expect(err).To(Succeed())
				var before forceRestoreTestState
				Expect(json.Unmarshal(data, &before)).To(Succeed())
				Expect(before.ShootUID).To(Equal(s.Shoot.UID))
				Expect(before.Sentinel.UID).NotTo(BeEmpty())
				Eventually(ctx, func(g Gomega) {
					restored := &corev1.ConfigMap{}
					g.Expect(s.ShootClient.Get(ctx, client.ObjectKeyFromObject(&before.Sentinel), restored)).To(Succeed())
					g.Expect(restored.UID).To(Equal(before.Sentinel.UID))
					g.Expect(restored.Data).To(Equal(before.Sentinel.Data))
				}).Should(Succeed())
			}, SpecTimeout(time.Minute))

			It("Verify that restoration completed and the force-restore annotation was removed from the Shoot", func(ctx SpecContext) {
				Eventually(ctx, func(g Gomega) {
					g.Expect(s.GardenKomega.Get(s.Shoot)()).To(Succeed())
					g.Expect(s.Shoot.Annotations).NotTo(HaveKey(v1beta1constants.GardenerOperation))
					// A subsequent reconciliation may already have replaced lastOperation. The completion
					// event proves the restore flow finished without relying on transient status.
					events := &corev1.EventList{}
					g.Expect(s.GardenClient.List(ctx, events, client.InNamespace(s.Shoot.Namespace), client.MatchingFields{
						"involvedObject.uid": string(s.Shoot.UID),
					})).To(Succeed())
					g.Expect(events.Items).To(ContainElement(MatchFields(IgnoreExtras, Fields{
						"Reason":  Equal(gardencorev1beta1.EventReconciled),
						"Message": Equal("Restored Shoot cluster"),
					})))
				}).WithPolling(10 * time.Second).Should(Succeed())
			}, SpecTimeout(time.Minute))

			It("Verify that all secrets have been restored without regeneration", func(ctx SpecContext) {
				data, err := os.ReadFile(os.Getenv("FORCE_RESTORE_TEST_STATE")) // #nosec G703 -- Private temporary file supplied by the CI script.
				Expect(err).To(Succeed())
				var before forceRestoreTestState
				Expect(json.Unmarshal(data, &before)).To(Succeed())
				Expect(before.ShootUID).To(Equal(s.Shoot.UID))
				Expect(before.Secrets).NotTo(BeEmpty())
				Eventually(ctx, func(g Gomega) {
					secrets, err := shootmigration.GetPersistedSecrets(ctx, s.SeedClient, s.Shoot.Status.TechnicalID)
					g.Expect(err).To(Succeed())
					g.Expect(shootmigration.ComparePersistedSecrets(before.Secrets, secrets)).To(Succeed())
				}).Should(Succeed())
			}, SpecTimeout(time.Minute))

			ItShouldDeleteShoot(s)
			ItShouldWaitForShootToBeDeleted(s)
		})
	}

	Context("Shoot with workers", Ordered, PriorityLonger, func() {
		test(NewTestContext().ForShoot(DefaultShoot("e2e-frestore")))
	})
})

type forceRestoreTestState struct {
	ShootUID types.UID                `json:"shootUID"`
	Secrets  map[string]corev1.Secret `json:"secrets"`
	Sentinel corev1.ConfigMap         `json:"sentinel"`
}
