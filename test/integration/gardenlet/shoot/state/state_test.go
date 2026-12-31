// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package state_test

import (
	"encoding/json"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/controllerutils"
	"github.com/gardener/gardener/pkg/features"
	"github.com/gardener/gardener/pkg/gardenlet/controller/shoot/state"
	"github.com/gardener/gardener/pkg/utils/gardener/shootstate"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Shoot State controller tests", func() {
	var (
		shoot      *gardencorev1beta1.Shoot
		shootState *gardencorev1beta1.ShootState
		secret     *corev1.Secret

		lastOperation *gardencorev1beta1.LastOperation
		technicalID   string
	)

	BeforeEach(func() {
		DeferCleanup(test.WithVars(
			&state.RequeueWhenShootIsNotReadyForBackup, 100*time.Millisecond,
			&state.JitterDuration, time.Duration(0),
		))

		technicalID = seedNamespace.Name

		shoot = &gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "shoot-",
				Namespace:    projectNamespace.Name,
				Labels:       map[string]string{testID: testRunID},
			},
			Spec: gardencorev1beta1.ShootSpec{
				Region:           "local",
				CloudProfileName: new("local"),
				Kubernetes:       gardencorev1beta1.Kubernetes{Version: "1.33.1"},
				Provider:         gardencorev1beta1.Provider{Type: "local"},
				SeedName:         &seedName,
			},
		}
		lastOperation = &gardencorev1beta1.LastOperation{
			Type:  gardencorev1beta1.LastOperationTypeReconcile,
			State: gardencorev1beta1.LastOperationStateSucceeded,
		}

		secret = &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "some-secret",
				Namespace: seedNamespace.Name,
				Labels: map[string]string{
					testID:    testRunID,
					"persist": "true",
				},
			},
		}
	})

	createPersistableSecret := func() {
		By("Create secret for next backup")
		ExpectWithOffset(1, testClient.Create(ctx, secret)).To(Succeed())
		log.Info("Created Secret for test", "secret", secret.Name)

		DeferCleanup(func() {
			By("Delete Secret")
			ExpectWithOffset(1, testClient.Delete(ctx, secret)).To(Succeed())

			By("Ensure Secret is gone")
			EventuallyWithOffset(1, func() error {
				return mgrClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)
			}).Should(BeNotFoundError())
		})
	}

	JustBeforeEach(func() {
		By("Create Shoot")
		Expect(testClient.Create(ctx, shoot)).To(Succeed())
		log.Info("Created Shoot for test", "shoot", shoot.Name)
		shootState = &gardencorev1beta1.ShootState{ObjectMeta: shoot.ObjectMeta}

		By("Patch shoot status")
		patch := client.MergeFrom(shoot.DeepCopy())
		shoot.Status.TechnicalID = technicalID
		shoot.Status.SeedName = shoot.Spec.SeedName
		shoot.Status.LastOperation = lastOperation
		Expect(testClient.Status().Patch(ctx, shoot, patch)).To(Succeed())

		By("Ensure manager has observed status patch")
		Eventually(func(g Gomega) string {
			g.Expect(mgrClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
			return shoot.Status.TechnicalID
		}).ShouldNot(BeEmpty())

		DeferCleanup(func() {
			By("Delete Shoot")
			Expect(testClient.Delete(ctx, shoot)).To(Or(Succeed(), BeNotFoundError()))

			By("Ensure Shoot is gone")
			Eventually(func() error {
				return mgrClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)
			}).Should(BeNotFoundError())

			By("Delete ShootState")
			Expect(testClient.Delete(ctx, shootState)).To(Or(Succeed(), BeNotFoundError()))

			By("Ensure ShootState is gone")
			Eventually(func() error {
				return mgrClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)
			}).Should(BeNotFoundError())
		})
	})

	Context("when no periodic backup should be performed", func() {
		Context("seed name does not match", func() {
			BeforeEach(func() {
				shoot.Spec.SeedName = new("some-seed-name")
			})

			It("should do nothing", func() {
				By("Ensure no ShootState gets created")
				Consistently(func() error {
					return testClient.Get(ctx, client.ObjectKeyFromObject(shoot), &gardencorev1beta1.ShootState{})
				}).Should(BeNotFoundError())
			})
		})

		It("should do nothing when shoot has deletion timestamp", func() {
			By("Ensure ShootState is newly created")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Spec.Gardener).To(BeEmpty())
			}).Should(Succeed())

			By("Create secret for next backup")
			createPersistableSecret()

			By("Add finalizer to prevent Shoot from disappearing too soon")
			patch := client.MergeFrom(shoot.DeepCopy())
			controllerutil.AddFinalizer(shoot, "foo.com/bar")
			Expect(testClient.Patch(ctx, shoot, patch)).To(Succeed())

			DeferCleanup(func() {
				Expect(controllerutils.RemoveAllFinalizers(ctx, testClient, shoot)).To(Succeed())
			})

			By("Deleting Shoot")
			Expect(testClient.Delete(ctx, shoot)).To(Succeed())

			By("Ensure ShootState is not updated")
			Consistently(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Spec.Gardener).To(BeEmpty())
			}).Should(Succeed())
		})
	})

	Context("when shoot is not yet created successfully", func() {
		BeforeEach(func() {
			lastOperation = &gardencorev1beta1.LastOperation{
				Type:  gardencorev1beta1.LastOperationTypeCreate,
				State: gardencorev1beta1.LastOperationStateProcessing,
			}
		})

		It("should requeue until creation finished and eventually create the ShootState", func() {
			By("Ensure no ShootState gets created")
			Consistently(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(shoot), &gardencorev1beta1.ShootState{})
			}).Should(BeNotFoundError())

			By("Mark shoot as 'creation succeeded'")
			patch := client.MergeFrom(shoot.DeepCopy())
			shoot.Status.LastOperation.State = gardencorev1beta1.LastOperationStateSucceeded
			Expect(testClient.Status().Patch(ctx, shoot, patch)).To(Succeed())

			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(shoot), &gardencorev1beta1.ShootState{})
			}).Should(Succeed())
		})
	})

	Context("when shoot is in migration", func() {
		BeforeEach(func() {
			lastOperation = &gardencorev1beta1.LastOperation{
				Type:  gardencorev1beta1.LastOperationTypeMigrate,
				State: gardencorev1beta1.LastOperationStateProcessing,
			}
		})

		It("should requeue until migration finished and eventually create the ShootState", func() {
			By("Ensure no ShootState gets created")
			Consistently(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(shoot), &gardencorev1beta1.ShootState{})
			}).Should(BeNotFoundError())

			By("Mark shoot as 'restore processing'")
			patch := client.MergeFrom(shoot.DeepCopy())
			shoot.Status.LastOperation.Type = gardencorev1beta1.LastOperationTypeRestore
			Expect(testClient.Status().Patch(ctx, shoot, patch)).To(Succeed())

			By("Ensure no ShootState gets created")
			Consistently(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(shoot), &gardencorev1beta1.ShootState{})
			}).Should(BeNotFoundError())

			By("Mark shoot as 'restore succeeded'")
			patch = client.MergeFrom(shoot.DeepCopy())
			shoot.Status.LastOperation.State = gardencorev1beta1.LastOperationStateSucceeded
			Expect(testClient.Status().Patch(ctx, shoot, patch)).To(Succeed())

			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(shoot), &gardencorev1beta1.ShootState{})
			}).Should(Succeed())
		})
	})

	Context("when ShootState exists already", func() {
		It("should requeue until next periodic backup is due", func() {
			var lastBackup string

			By("Ensure ShootState is newly created")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				lastBackup = shootState.Annotations["gardener.cloud/timestamp"]
				g.Expect(shootState.Spec.Gardener).To(BeEmpty())
			}).Should(Succeed())

			By("Create secret for next backup")
			createPersistableSecret()

			By("Ensure ShootState is not updated")
			Consistently(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Annotations).To(HaveKeyWithValue("gardener.cloud/timestamp", lastBackup))
				g.Expect(shootState.Spec.Gardener).To(BeEmpty())
			}).Should(Succeed())

			By("Step clock")
			fakeClock.Step(2 * syncPeriod)

			By("Ensure ShootState gets updated")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Annotations).To(HaveKeyWithValue("gardener.cloud/timestamp", Not(Equal(lastBackup))))
				g.Expect(shootState.Spec.Gardener).To(HaveLen(1))
			}).Should(Succeed())
		})

		It("should update ShootState when persisted secret data is modified", func() {
			secret.Data = map[string][]byte{"key": []byte("initial-value")}
			createPersistableSecret()

			By("Step clock to trigger first backup")
			fakeClock.Step(2 * syncPeriod)

			By("Ensure ShootState is created with initial secret data")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Spec.Gardener).To(HaveLen(1))

				var (
					secretEntry = shootState.Spec.Gardener[0]
					secretState shootstate.SecretState
				)
				g.Expect(json.Unmarshal(secretEntry.Data.Raw, &secretState)).To(Succeed())
				g.Expect(secretState.Data).To(HaveKeyWithValue("key", []byte("initial-value")))
			}).Should(Succeed())

			lastBackup := shootState.Annotations["gardener.cloud/timestamp"]

			By("Update secret data")
			patch := client.MergeFrom(secret.DeepCopy())
			secret.Data = map[string][]byte{"key": []byte("updated-value")}
			Expect(testClient.Patch(ctx, secret, patch)).To(Succeed())

			By("Step clock to trigger next backup")
			fakeClock.Step(2 * syncPeriod)

			By("Ensure ShootState is updated with new secret data")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Annotations).To(HaveKeyWithValue("gardener.cloud/timestamp", Not(Equal(lastBackup))))
				g.Expect(shootState.Spec.Gardener).To(HaveLen(1))

				var (
					secretEntry = shootState.Spec.Gardener[0]
					secretState shootstate.SecretState
				)
				g.Expect(json.Unmarshal(secretEntry.Data.Raw, &secretState)).To(Succeed())
				g.Expect(secretState.Data).To(HaveKeyWithValue("key", []byte("updated-value")))
			}).Should(Succeed())
		})

		It("should preserve ShootState while Seed emergency stop is set and resume after it is lifted", func() {
			secret.Data = map[string][]byte{"key": []byte("initial-value")}
			createPersistableSecret()

			By("Step clock to trigger first backup")
			fakeClock.Step(2 * syncPeriod)

			By("Ensure ShootState is created with initial secret data")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Spec.Gardener).To(HaveLen(1))
			}).Should(Succeed())

			lastBackup := shootState.Annotations[v1beta1constants.GardenerTimestamp]

			By("Set emergency stop annotation on Seed")
			patch := client.MergeFrom(seed.DeepCopy())
			metav1.SetMetaDataAnnotation(&seed.ObjectMeta, v1beta1constants.AnnotationEmergencyStopShootReconciliations, "true")
			Expect(testClient.Patch(ctx, seed, patch)).To(Succeed())
			DeferCleanup(func() {
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(seed), seed)).To(Succeed())
				patch := client.MergeFrom(seed.DeepCopy())
				delete(seed.Annotations, v1beta1constants.AnnotationEmergencyStopShootReconciliations)
				Expect(testClient.Patch(ctx, seed, patch)).To(Succeed())
				Eventually(func(g Gomega) {
					g.Expect(mgrClient.Get(ctx, client.ObjectKeyFromObject(seed), seed)).To(Succeed())
					g.Expect(seed.Annotations).NotTo(HaveKey(v1beta1constants.AnnotationEmergencyStopShootReconciliations))
				}).Should(Succeed())
			})

			By("Ensure manager has observed emergency stop annotation on Seed")
			Eventually(func(g Gomega) {
				g.Expect(mgrClient.Get(ctx, client.ObjectKeyFromObject(seed), seed)).To(Succeed())
				g.Expect(seed.Annotations).To(HaveKeyWithValue(v1beta1constants.AnnotationEmergencyStopShootReconciliations, "true"))
			}).Should(Succeed())

			By("Update secret data")
			secretPatch := client.MergeFrom(secret.DeepCopy())
			secret.Data = map[string][]byte{"key": []byte("updated-value")}
			Expect(testClient.Patch(ctx, secret, secretPatch)).To(Succeed())

			By("Step clock while emergency stop is active")
			fakeClock.Step(2 * syncPeriod)

			By("Ensure ShootState is not overwritten")
			Consistently(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Annotations).To(HaveKeyWithValue(v1beta1constants.GardenerTimestamp, lastBackup))
				g.Expect(shootState.Spec.Gardener).To(HaveLen(1))
			}).Should(Succeed())

			By("Remove emergency stop annotation from Seed")
			patch = client.MergeFrom(seed.DeepCopy())
			delete(seed.Annotations, v1beta1constants.AnnotationEmergencyStopShootReconciliations)
			Expect(testClient.Patch(ctx, seed, patch)).To(Succeed())

			By("Ensure ShootState gets updated after emergency stop is lifted")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Annotations).To(HaveKeyWithValue(v1beta1constants.GardenerTimestamp, Not(Equal(lastBackup))))
				g.Expect(shootState.Spec.Gardener).To(HaveLen(1))

				var secretState shootstate.SecretState
				g.Expect(json.Unmarshal(shootState.Spec.Gardener[0].Data.Raw, &secretState)).To(Succeed())
				g.Expect(secretState.Data).To(HaveKeyWithValue("key", []byte("updated-value")))
			}).Should(Succeed())
		})

		It("should preserve ShootState while force-restore annotation is set and resume after it is removed", func() {
			secret.Data = map[string][]byte{"key": []byte("initial-value")}
			createPersistableSecret()

			By("Step clock to trigger first backup")
			fakeClock.Step(2 * syncPeriod)

			By("Ensure ShootState is created with initial secret data")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Spec.Gardener).To(HaveLen(1))
			}).Should(Succeed())

			lastBackup := shootState.Annotations[v1beta1constants.GardenerTimestamp]

			By("Set force-restore annotation on Shoot")
			patch := client.MergeFrom(shoot.DeepCopy())
			metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.GardenerOperation, v1beta1constants.GardenerOperationForceRestore)
			Expect(testClient.Patch(ctx, shoot, patch)).To(Succeed())

			By("Ensure manager has observed force-restore annotation")
			Eventually(func(g Gomega) {
				g.Expect(mgrClient.Get(ctx, client.ObjectKeyFromObject(shoot), shoot)).To(Succeed())
				g.Expect(shoot.Annotations).To(HaveKeyWithValue(v1beta1constants.GardenerOperation, v1beta1constants.GardenerOperationForceRestore))
			}).Should(Succeed())

			By("Update secret data")
			secretPatch := client.MergeFrom(secret.DeepCopy())
			secret.Data = map[string][]byte{"key": []byte("updated-value")}
			Expect(testClient.Patch(ctx, secret, secretPatch)).To(Succeed())

			By("Step clock while force-restore is requested")
			fakeClock.Step(2 * syncPeriod)

			By("Ensure ShootState is not overwritten")
			Consistently(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Annotations).To(HaveKeyWithValue(v1beta1constants.GardenerTimestamp, lastBackup))
				g.Expect(shootState.Spec.Gardener).To(HaveLen(1))
			}).Should(Succeed())

			By("Remove force-restore annotation from Shoot")
			patch = client.MergeFrom(shoot.DeepCopy())
			delete(shoot.Annotations, v1beta1constants.GardenerOperation)
			Expect(testClient.Patch(ctx, shoot, patch)).To(Succeed())

			By("Ensure ShootState gets updated after annotation is removed")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Annotations).To(HaveKeyWithValue(v1beta1constants.GardenerTimestamp, Not(Equal(lastBackup))))
				g.Expect(shootState.Spec.Gardener).To(HaveLen(1))

				var secretState shootstate.SecretState
				g.Expect(json.Unmarshal(shootState.Spec.Gardener[0].Data.Raw, &secretState)).To(Succeed())
				g.Expect(secretState.Data).To(HaveKeyWithValue("key", []byte("updated-value")))
			}).Should(Succeed())
		})

		Context("when the control plane namespace is missing", func() {
			BeforeEach(func() {
				technicalID = "shoot--missing-" + testRunID
				shoot.GenerateName = ""
				shoot.Name = "shoot-missing-ns-" + testRunID

				existingState := &gardencorev1beta1.ShootState{
					ObjectMeta: metav1.ObjectMeta{
						Name:      shoot.Name,
						Namespace: shoot.Namespace,
						Annotations: map[string]string{
							v1beta1constants.GardenerTimestamp: fakeClock.Now().Add(-2 * syncPeriod).UTC().Format(time.RFC3339),
						},
					},
					Spec: gardencorev1beta1.ShootStateSpec{
						Gardener: []gardencorev1beta1.GardenerResourceData{{
							Name: "saved-secret",
							Type: v1beta1constants.DataTypeSecret,
							Data: runtime.RawExtension{Raw: []byte(`{"data":{"key":"c2F2ZWQ="}}`)},
						}},
					},
				}
				Expect(testClient.Create(ctx, existingState)).To(Succeed())
				DeferCleanup(func() {
					Expect(testClient.Delete(ctx, existingState)).To(Or(Succeed(), BeNotFoundError()))
				})
			})

			It("should preserve ShootState instead of overwriting it with an empty snapshot", func() {
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				lastBackup := shootState.Annotations[v1beta1constants.GardenerTimestamp]

				By("Step clock while control plane namespace is missing")
				fakeClock.Step(2 * syncPeriod)

				By("Ensure ShootState is not overwritten")
				Consistently(func(g Gomega) {
					g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
					g.Expect(shootState.Annotations).To(HaveKeyWithValue(v1beta1constants.GardenerTimestamp, lastBackup))
					g.Expect(shootState.Spec.Gardener).To(HaveLen(1))
					g.Expect(shootState.Spec.Gardener[0].Name).To(Equal("saved-secret"))
				}).Should(Succeed())
			})
		})

		Context("when the control plane namespace is terminating", func() {
			var terminatingNamespace *corev1.Namespace

			BeforeEach(func() {
				terminatingNamespace = &corev1.Namespace{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "shoot--terminating-",
						Finalizers:   []string{"test.gardener.cloud/keep"},
					},
				}
				Expect(testClient.Create(ctx, terminatingNamespace)).To(Succeed())
				DeferCleanup(func() {
					Expect(controllerutils.RemoveAllFinalizers(ctx, testClient, terminatingNamespace)).To(Or(Succeed(), BeNotFoundError()))
				})

				technicalID = terminatingNamespace.Name
				secret.Namespace = terminatingNamespace.Name
			})

			It("should preserve ShootState", func() {
				secret.Data = map[string][]byte{"key": []byte("initial-value")}
				createPersistableSecret()

				By("Step clock to trigger first backup")
				fakeClock.Step(2 * syncPeriod)

				By("Ensure ShootState is created with initial secret data")
				Eventually(func(g Gomega) {
					g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
					g.Expect(shootState.Spec.Gardener).To(HaveLen(1))
				}).Should(Succeed())

				lastBackup := shootState.Annotations[v1beta1constants.GardenerTimestamp]

				By("Mark control plane namespace as terminating")
				Expect(testClient.Delete(ctx, terminatingNamespace)).To(Succeed())
				Eventually(func(g Gomega) *metav1.Time {
					g.Expect(mgrClient.Get(ctx, client.ObjectKeyFromObject(terminatingNamespace), terminatingNamespace)).To(Succeed())
					return terminatingNamespace.DeletionTimestamp
				}).ShouldNot(BeNil())

				By("Step clock while control plane namespace is terminating")
				fakeClock.Step(2 * syncPeriod)

				By("Ensure ShootState is not overwritten")
				Consistently(func(g Gomega) {
					g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
					g.Expect(shootState.Annotations).To(HaveKeyWithValue(v1beta1constants.GardenerTimestamp, lastBackup))
					g.Expect(shootState.Spec.Gardener).To(HaveLen(1))
				}).Should(Succeed())
			})
		})
	})

	Context("when shoot is self-hosted", func() {
		BeforeEach(func() {
			DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))

			shoot.Namespace = v1beta1constants.GardenNamespace
			shoot.Spec.SeedName = nil
			shoot.Spec.Networking = &gardencorev1beta1.Networking{Type: new("calico")}
			shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{
				{
					Name:           "control-plane",
					ControlPlane:   &gardencorev1beta1.WorkerControlPlane{},
					UpdateStrategy: new(gardencorev1beta1.AutoInPlaceUpdate),
					Machine: gardencorev1beta1.Machine{
						Type: "local",
						Image: &gardencorev1beta1.ShootMachineImage{
							Name:    "gardenlinux",
							Version: new("1.0.0"),
						},
					},
					Minimum: 1,
					Maximum: 1,
				},
				{
					Name: "worker",
					Machine: gardencorev1beta1.Machine{
						Type: "local",
						Image: &gardencorev1beta1.ShootMachineImage{
							Name:    "gardenlinux",
							Version: new("1.0.0"),
						},
					},
					Minimum: 1,
					Maximum: 1,
				},
			}
			secret.Namespace = metav1.NamespaceSystem
		})

		It("should back up ShootState from kube-system without a Seed resource", func() {
			secret.Data = map[string][]byte{"key": []byte("self-hosted")}
			createPersistableSecret()

			By("Step clock to trigger backup")
			fakeClock.Step(2 * syncPeriod)

			By("Ensure ShootState is created with secret from kube-system")
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				g.Expect(shootState.Spec.Gardener).To(HaveLen(1))
				g.Expect(shootState.Spec.Gardener[0].Name).To(Equal(secret.Name))

				var secretState shootstate.SecretState
				g.Expect(json.Unmarshal(shootState.Spec.Gardener[0].Data.Raw, &secretState)).To(Succeed())
				g.Expect(secretState.Data).To(HaveKeyWithValue("key", []byte("self-hosted")))
			}).Should(Succeed())
		})
	})
})
