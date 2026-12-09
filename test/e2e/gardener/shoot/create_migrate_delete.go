// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shoot

import (
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	. "github.com/gardener/gardener/test/e2e"
	. "github.com/gardener/gardener/test/e2e/gardener"
	"github.com/gardener/gardener/test/e2e/gardener/seed"
	"github.com/gardener/gardener/test/e2e/gardener/shoot/internal/inclusterclient"
	shootmigration "github.com/gardener/gardener/test/utils/shoots/migration"
	"github.com/gardener/gardener/test/utils/shoots/update/highavailability"
)

var _ = Describe("Shoot Tests", Label("Shoot", "control-plane-migration"), func() {
	test := func(tc *ShootContext, liveMigrate bool) {
		// Assign seedName so that shoot does not get scheduled to the seed that will be used as target.
		tc.Shoot.Spec.SeedName = new(getSeedName(false))

		BeforeAll(func() {
			tc.Init()
		})

		ItShouldCreateShoot(tc)
		ItShouldWaitForShootToBeReconciledAndHealthy(tc)
		ItShouldGetResponsibleSeed(tc)
		seed.ItShouldInitializeSeedClient(tc.SeedContext)

		// The shoot client (admin kubeconfig) is needed for the in-cluster access check (worker shoots) and for the API
		// server availability probe during live migration (both worker and workerless shoots).
		if liveMigrate || (!v1beta1helper.IsWorkerless(tc.Shoot) && !v1beta1helper.HibernationIsEnabled(tc.Shoot)) {
			ItShouldInitializeShootClient(tc)
		}
		if !v1beta1helper.IsWorkerless(tc.Shoot) && !v1beta1helper.HibernationIsEnabled(tc.Shoot) {
			inclusterclient.VerifyInClusterAccessToAPIServer(tc)
		}

		var (
			seedClientSourceCluster  client.Client
			secretsBeforeMigration   map[string]corev1.Secret
			zeroDownTimeValidatorJob *batchv1.Job
		)

		It("Record current seed client", func() {
			seedClientSourceCluster = tc.SeedClient
		})

		machinePodNamesBeforeTest := ItShouldFindAllMachinePodsBefore(tc, func() client.Client { return seedClientSourceCluster })

		It("Populate comparison elements before migration", func(ctx SpecContext) {
			Eventually(ctx, func() error {
				var err error
				secretsBeforeMigration, err = shootmigration.GetPersistedSecrets(ctx, tc.SeedClientSet.Client(), tc.Shoot.Status.TechnicalID)
				return err
			}).Should(Succeed())
		}, SpecTimeout(time.Minute))

		if liveMigrate {
			It("Deploy zero-downtime validator job against the shoot's external endpoint", func(ctx SpecContext) {
				deployment := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: v1beta1constants.DeploymentNameKubeAPIServer, Namespace: tc.Shoot.Status.TechnicalID}}
				Eventually(ctx, tc.SeedKomega.Get(deployment)).Should(Succeed())
				authToken := deployment.Spec.Template.Spec.Containers[0].ReadinessProbe.HTTPGet.HTTPHeaders[0].Value
				externalURL := strings.TrimRight(tc.ShootClientSet.RESTConfig().Host, "/")

				Eventually(ctx, func() error {
					var err error
					// Deploy in the default namespace of the source seed so the job survives migration cleanup
					// of the shoot's technical namespace. Use the shoot name as the job name to avoid
					// collisions when the worker and workerless live migration tests run in parallel.
					zeroDownTimeValidatorJob, err = highavailability.DeployZeroDownTimeValidatorJob(ctx, seedClientSourceCluster, tc.Shoot.Name, metav1.NamespaceDefault, authToken,
						highavailability.ZeroDownTimeValidatorJobOptions{
							ExternalURL:  externalURL,
							PollInterval: 5 * time.Second,
						})
					if apierrors.IsAlreadyExists(err) {
						// A previous failed run left the job behind; delete it so the next retry can create it.
						_ = seedClientSourceCluster.Delete(ctx, highavailability.EmptyZeroDownTimeValidatorJob(tc.Shoot.Name, metav1.NamespaceDefault), client.PropagationPolicy(metav1.DeletePropagationBackground))
					}
					return err
				}).Should(Succeed())
			}, SpecTimeout(time.Minute))

			ItShouldAnnotateShoot(tc, map[string]string{v1beta1constants.AnnotationMigrationLiveMigrate: "true"})
		}

		It("Migrate Shoot", func(ctx SpecContext) {
			patch := client.MergeFrom(tc.Shoot.DeepCopy())
			tc.Shoot.Spec.SeedName = new(getSeedName(true))
			Eventually(ctx, func() error {
				return tc.GardenClient.SubResource("binding").Patch(ctx, tc.Shoot, patch)
			}).Should(Succeed())
		}, SpecTimeout(time.Minute))

		ItShouldWaitForShootToBeReconciledAndHealthy(tc)
		ItShouldGetResponsibleSeed(tc)
		seed.ItShouldInitializeSeedClient(tc.SeedContext)

		if liveMigrate {
			It("Ensure zero-downtime validator job detected no downtime during live migration", func(ctx SpecContext) {
				Eventually(ctx, func() error {
					return seedClientSourceCluster.Get(ctx, client.ObjectKeyFromObject(zeroDownTimeValidatorJob), zeroDownTimeValidatorJob)
				}).Should(Succeed())
				Expect(zeroDownTimeValidatorJob.Status.Failed).To(BeZero())
			}, SpecTimeout(time.Minute))

			AfterAll(func(ctx SpecContext) {
				if zeroDownTimeValidatorJob == nil || seedClientSourceCluster == nil {
					return
				}
				_ = seedClientSourceCluster.Delete(ctx, zeroDownTimeValidatorJob, client.PropagationPolicy(metav1.DeletePropagationForeground))
			}, NodeTimeout(time.Minute))
		}

		It("Verify that all secrets have been migrated without regeneration", func(ctx SpecContext) {
			var secretsAfterMigration map[string]corev1.Secret
			Eventually(ctx, func() error {
				var err error
				secretsAfterMigration, err = shootmigration.GetPersistedSecrets(ctx, tc.SeedClientSet.Client(), tc.Shoot.Status.TechnicalID)
				return err
			}).Should(Succeed())
			Expect(shootmigration.ComparePersistedSecrets(secretsBeforeMigration, secretsAfterMigration)).To(Succeed())
		}, SpecTimeout(time.Minute))

		It("Verify that there are no orphaned resources in the source seed", func(ctx SpecContext) {
			Expect(shootmigration.CheckForOrphanedNonNamespacedResources(ctx, tc.Shoot.Namespace, seedClientSourceCluster)).To(Succeed())
		}, SpecTimeout(time.Minute))

		// the "infrastructure" (aka the machine pods), still exist in the "kind-gardener-local" cluster
		ItShouldCompareMachinePodNamesAfter(tc, func() client.Client { return seedClientSourceCluster }, machinePodNamesBeforeTest)

		if !v1beta1helper.IsWorkerless(tc.Shoot) && !v1beta1helper.HibernationIsEnabled(tc.Shoot) {
			ItShouldInitializeShootClient(tc)
			inclusterclient.VerifyInClusterAccessToAPIServer(tc)
		}

		ItShouldDeleteShoot(tc)
		ItShouldWaitForShootToBeDeleted(tc)
	}

	Context("Shoot with workers", Ordered, PriorityLonger, func() {
		test(NewShootContext(DefaultShoot("e2e-migrate")), false)
	})

	Context("Workerless Shoot", Label("workerless"), Ordered, PriorityLong, func() {
		test(NewShootContext(DefaultWorkerlessShoot("e2e-migrate")), false)
	})

	Context("Hibernated Shoot", Label("hibernated"), Ordered, PriorityLong, func() {
		shoot := DefaultShoot("e2e-mgr-hib")
		shoot.Spec.Hibernation = &gardencorev1beta1.Hibernation{
			Enabled: new(true),
		}
		test(NewShootContext(shoot), false)
	})

	Context("Live Migration Shoot with workers", Label("worker", "live-migration"), Ordered, PriorityLong, func() {
		test(NewShootContext(DefaultShoot("e2e-live-mgr")), true)
	})

	Context("Live Migration Workerless Shoot", Label("workerless", "live-migration"), Ordered, PriorityLong, func() {
		test(NewShootContext(DefaultWorkerlessShoot("e2e-live-mgr")), true)
	})
})

func getSeedName(isTarget bool) (seedName string) {
	seedName = "local"
	if isTarget {
		seedName = "local2"
	}
	return
}
