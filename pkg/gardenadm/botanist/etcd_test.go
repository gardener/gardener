// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist

import (
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/component/garden/backupbucket"
	"github.com/gardener/gardener/pkg/component/garden/backupentry"
	"github.com/gardener/gardener/pkg/gardenadm"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	botanistpkg "github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	shootpkg "github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
)

var _ = Describe("ETCD backup", func() {
	const (
		bucketName = "some-uid"
		entryName  = "kube-system--some-uid"
		namespace  = "garden-gardenadm"
	)

	var (
		gardenClnt client.Client
		fakeClock  *testclock.FakeClock
		b          *GardenadmBotanist

		importedBucket *gardencorev1beta1.BackupBucket
		importedEntry  *gardencorev1beta1.BackupEntry
	)

	BeforeEach(func() {
		fakeClock = testclock.NewFakeClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
		gardenClnt = newFakeGardenClient()

		importedBucket = &gardencorev1beta1.BackupBucket{
			ObjectMeta: metav1.ObjectMeta{Name: bucketName, Annotations: map[string]string{"custom": "annotation"}},
			Spec: gardencorev1beta1.BackupBucketSpec{
				Provider:       gardencorev1beta1.BackupBucketProvider{Type: "imported-type", Region: "imported-region"},
				ProviderConfig: &runtime.RawExtension{Raw: []byte(`{"imported":"config"}`)},
				CredentialsRef: &corev1.ObjectReference{APIVersion: "v1", Kind: "Secret", Name: "imported", Namespace: "garden"},
			},
		}
		importedEntry = &gardencorev1beta1.BackupEntry{
			ObjectMeta: metav1.ObjectMeta{Name: entryName, Namespace: namespace, Annotations: map[string]string{"custom": "annotation"}},
			Spec:       gardencorev1beta1.BackupEntrySpec{BucketName: bucketName},
		}

		shoot := &gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{Name: "gardenadm", Namespace: namespace},
			Spec: gardencorev1beta1.ShootSpec{
				Region: "computed-region",
				Provider: gardencorev1beta1.Provider{
					Workers: []gardencorev1beta1.Worker{{
						Name: "control-plane",
						ControlPlane: &gardencorev1beta1.WorkerControlPlane{Backup: &gardencorev1beta1.Backup{
							Provider: "computed-type",
						}},
					}},
				},
			},
			Status: gardencorev1beta1.ShootStatus{UID: bucketName},
		}
		s := &shootpkg.Shoot{BackupEntryName: entryName, ControlPlaneNamespace: "kube-system"}
		s.SetInfo(shoot)

		b = &GardenadmBotanist{
			Botanist: &botanistpkg.Botanist{
				Operation: &operation.Operation{
					Logger:       logr.Discard(),
					Clock:        fakeClock,
					GardenClient: gardenClnt,
					Shoot:        s,
				},
			},
		}
	})

	Describe("restore", func() {
		BeforeEach(func(ctx SpecContext) {
			b.IsRestore = true
			// The components are intentionally left unset: calling `.Deploy()` on them would panic.
			b.Resources = gardenadm.Resources{BackupBucket: importedBucket, BackupEntry: importedEntry}

			Expect(initializeFakeGardenResources(ctx, gardenClnt, gardenadm.Resources{
				Shoot:        b.Shoot.GetInfo(),
				BackupBucket: importedBucket,
				BackupEntry:  importedEntry,
			}, nil)).To(Succeed())
		})

		It("should return the imported BackupBucket as is", func(ctx SpecContext) {
			result, err := b.reconcileCoreBackupBucketResource(ctx)
			Expect(err).NotTo(HaveOccurred())

			Expect(result.Name).To(Equal(bucketName))
			Expect(result.Annotations).To(And(
				HaveKeyWithValue("custom", "annotation"),
				Not(HaveKey(v1beta1constants.GardenerOperation)),
				Not(HaveKey(v1beta1constants.GardenerTimestamp)),
			))
			Expect(result.Spec).To(Equal(importedBucket.Spec))
		})

		It("should return the imported BackupEntry as is", func(ctx SpecContext) {
			result, err := b.reconcileCoreBackupEntryResource(ctx)
			Expect(err).NotTo(HaveOccurred())

			Expect(result.Name).To(Equal(entryName))
			Expect(result.Annotations).To(And(
				HaveKeyWithValue("custom", "annotation"),
				Not(HaveKey(v1beta1constants.GardenerOperation)),
				Not(HaveKey(v1beta1constants.GardenerTimestamp)),
			))
			Expect(result.Spec.BucketName).To(Equal(bucketName))
			Expect(result.OwnerReferences).To(HaveLen(1))
		})

		It("should fail if the BackupBucket was not imported", func(ctx SpecContext) {
			b.Resources.BackupBucket = nil
			Expect(b.reconcileCoreBackupBucketResource(ctx)).Error().To(MatchError(ContainSubstring("no BackupBucket was imported")))
		})

		It("should fail if the BackupEntry was not imported", func(ctx SpecContext) {
			b.Resources.BackupEntry = nil
			Expect(b.reconcileCoreBackupEntryResource(ctx)).Error().To(MatchError(ContainSubstring("no BackupEntry was imported")))
		})
	})

	Describe("init", func() {
		It("should deploy the computed BackupBucket", func(ctx SpecContext) {
			b.Shoot.Components = &shootpkg.Components{BackupBucket: backupbucket.New(logr.Discard(), gardenClnt, &backupbucket.Values{
				Name:          bucketName,
				Config:        b.Shoot.GetInfo().Spec.Provider.Workers[0].ControlPlane.Backup,
				DefaultRegion: b.Shoot.GetInfo().Spec.Region,
				Clock:         fakeClock,
				Shoot:         b.Shoot.GetInfo(),
			}, time.Second, time.Second)}

			result, err := b.reconcileCoreBackupBucketResource(ctx)
			Expect(err).NotTo(HaveOccurred())

			Expect(result.Spec.Provider).To(Equal(gardencorev1beta1.BackupBucketProvider{Type: "computed-type", Region: "computed-region"}))
			Expect(result.Annotations).To(HaveKeyWithValue(v1beta1constants.GardenerOperation, v1beta1constants.GardenerOperationReconcile))
		})

		It("should deploy the computed BackupEntry", func(ctx SpecContext) {
			b.Shoot.Components = &shootpkg.Components{BackupEntry: backupentry.New(logr.Discard(), gardenClnt, &backupentry.Values{
				Namespace:  namespace,
				Name:       entryName,
				Shoot:      b.Shoot.GetInfo(),
				BucketName: "computed-bucket",
			}, time.Second, time.Second)}

			result, err := b.reconcileCoreBackupEntryResource(ctx)
			Expect(err).NotTo(HaveOccurred())

			Expect(result.Spec.BucketName).To(Equal("computed-bucket"))
			Expect(result.Annotations).To(HaveKeyWithValue(v1beta1constants.GardenerOperation, v1beta1constants.GardenerOperationReconcile))
		})
	})
})
