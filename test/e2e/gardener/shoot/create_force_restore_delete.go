// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shoot

import (
	"encoding/json"
	"os"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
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

		BeforeAll(func() {
			s.Init()
			Expect(os.Getenv("FORCE_RESTORE_TEST_STATE")).NotTo(BeEmpty(), "run via make ci-e2e-kind-force-restore")
		})

		Describe("Before Seed disaster", Label("pre-restore"), func() {
			ItShouldCreateShoot(s)
			ItShouldWaitForShootToBeReconciledAndHealthy(s)
			ItShouldGetResponsibleSeed(s)
			seed.ItShouldInitializeSeedClient(s.SeedContext)

			It("Save comparison elements and wait for ShootState backups before the disaster", func(ctx SpecContext) {
				var secrets map[string]corev1.Secret
				Eventually(ctx, func(g Gomega) {
					var err error
					secrets, err = shootmigration.GetPersistedSecrets(ctx, s.SeedClientSet.Client(), s.Shoot.Status.TechnicalID)
					g.Expect(err).To(Succeed())
					g.Expect(secrets).NotTo(BeEmpty())
					state := &gardencorev1beta1.ShootState{}
					g.Expect(s.GardenClient.Get(ctx, client.ObjectKeyFromObject(s.Shoot), state)).To(Succeed())
					persisted := make(map[string]corev1.Secret)
					for _, data := range state.Spec.Gardener {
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
					g.Expect(state.Spec.Extensions).NotTo(BeEmpty())
				}).WithPolling(10 * time.Second).Should(Succeed())

				data, err := json.Marshal(forceRestoreTestState{ShootUID: s.Shoot.UID, Secrets: secrets})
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
			seed.ItShouldWaitForSeedToBeReady(s.SeedContext)
			// The new process uses the updated endpoint and CA after Kind recreation.
			seed.ItShouldInitializeSeedClient(s.SeedContext)

			ItShouldAnnotateShoot(s, map[string]string{
				v1beta1constants.GardenerOperation: v1beta1constants.GardenerOperationForceRestore,
			})

			It("Remove the emergency-stop annotation from Seed local2", func(ctx SpecContext) {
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

			It("Verify that the force-restore annotation was removed from the Shoot", func(ctx SpecContext) {
				Eventually(ctx, func(g Gomega) {
					g.Expect(s.GardenKomega.Get(s.Shoot)()).To(Succeed())
					g.Expect(s.Shoot.Annotations).NotTo(HaveKey(v1beta1constants.GardenerOperation))
					g.Expect(s.Shoot.Status.LastOperation.Type).To(Equal(gardencorev1beta1.LastOperationTypeRestore))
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
					secrets, err := shootmigration.GetPersistedSecrets(ctx, s.SeedClientSet.Client(), s.Shoot.Status.TechnicalID)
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
}
