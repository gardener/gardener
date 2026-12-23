// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package care_test

import (
	"context"
	"errors"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	"github.com/onsi/gomega/types"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	seedmanagementv1alpha1 "github.com/gardener/gardener/pkg/apis/seedmanagement/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/client/kubernetes/clientmap"
	fakeclientmap "github.com/gardener/gardener/pkg/client/kubernetes/clientmap/fake"
	fakekubernetes "github.com/gardener/gardener/pkg/client/kubernetes/fake"
	. "github.com/gardener/gardener/pkg/gardenlet/controller/shoot/care"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	seedpkg "github.com/gardener/gardener/pkg/gardenlet/operation/seed"
	shootpkg "github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Shoot Care Control", func() {
	var (
		ctx           context.Context
		gardenClient  client.WithWatch
		reconciler    reconcile.Reconciler
		gardenletConf gardenletconfigv1alpha1.GardenletConfiguration
		fakeClock     *testclock.FakeClock

		shootName, shootNamespace, seedName string

		shoot *gardencorev1beta1.Shoot
	)

	BeforeEach(func() {
		ctx = context.Background()

		shootName = "shoot"
		shootNamespace = "project"
		seedName = "seed"

		shoot = &gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{
				Name:      shootName,
				Namespace: shootNamespace,
			},
			Spec: gardencorev1beta1.ShootSpec{
				SeedName: new(seedName),
				Provider: gardencorev1beta1.Provider{
					Workers: []gardencorev1beta1.Worker{
						{Name: "foo"},
					},
				},
			},
			Status: gardencorev1beta1.ShootStatus{
				SeedName: new(seedName),
			},
		}

		gardenClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).WithStatusSubresource(&gardencorev1beta1.Shoot{}).Build()

		fakeClock = testclock.NewFakeClock(time.Now())
	})

	AfterEach(func() {
		reconciler = nil
	})

	Describe("#Care", func() {
		var (
			careSyncPeriod time.Duration

			gardenSecrets []corev1.Secret
			req           reconcile.Request
			seed          *gardencorev1beta1.Seed
		)

		BeforeEach(func() {
			careSyncPeriod = 1 * time.Minute

			gardenSecrets = []corev1.Secret{{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "internal-domain-secret",
					Namespace:   gardenerutils.ComputeGardenNamespace(seedName),
					Annotations: map[string]string{gardenerutils.DNSProvider: "fooDNS", gardenerutils.DNSDomain: "foo.bar"},
				},
			}}

			req = reconcile.Request{NamespacedName: client.ObjectKey{Namespace: shootNamespace, Name: shootName}}

			gardenletConf = gardenletconfigv1alpha1.GardenletConfiguration{
				Controllers: &gardenletconfigv1alpha1.GardenletControllerConfiguration{
					ShootCare: &gardenletconfigv1alpha1.ShootCareControllerConfiguration{
						SyncPeriod: &metav1.Duration{Duration: careSyncPeriod},
					},
				},
			}

			seed = &gardencorev1beta1.Seed{
				ObjectMeta: metav1.ObjectMeta{
					Name: seedName,
				},
				Spec: gardencorev1beta1.SeedSpec{
					DNS: gardencorev1beta1.SeedDNS{
						Internal: &gardencorev1beta1.SeedDNSProviderConfig{
							Type:   "fooDNS",
							Domain: "foo.bar",
							CredentialsRef: corev1.ObjectReference{
								APIVersion: "v1",
								Kind:       "Secret",
								Name:       "internal-domain-secret",
								Namespace:  gardenerutils.ComputeGardenNamespace(seedName),
							},
						},
					},
				},
			}
		})

		JustBeforeEach(func() {
			Expect(gardenClient.Create(ctx, shoot)).To(Succeed())

			for _, secret := range gardenSecrets {
				Expect(gardenClient.Create(ctx, secret.DeepCopy())).To(Succeed())
			}

			Expect(gardenClient.Create(ctx, seed)).To(Succeed())
		})

		Context("when health check setup is broken", func() {
			Context("when operation cannot be created", func() {
				extraneousCondition := gardencorev1beta1.Condition{
					Type:    "foo",
					Status:  gardencorev1beta1.ConditionTrue,
					Reason:  "test",
					Message: "test",
				}

				extraneousConstraint := gardencorev1beta1.Condition{
					Type:    "bar",
					Status:  gardencorev1beta1.ConditionTrue,
					Reason:  "test",
					Message: "test",
				}

				JustBeforeEach(func() {
					fakeErr := errors.New("foo")
					DeferCleanup(test.WithVar(&NewOperation, opFunc(nil, fakeErr)))

					shoot.Status.Conditions = append(shoot.Status.Conditions, extraneousCondition)
					shoot.Status.Constraints = append(shoot.Status.Constraints, extraneousConstraint)
					Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())

					reconciler = &Reconciler{
						GardenClient:  gardenClient,
						SeedClientSet: fakekubernetes.NewClientSet(),
						Config:        gardenletConf,
						Clock:         fakeClock,
						SeedName:      seedName,
					}

					result, err := reconciler.Reconcile(ctx, req)
					Expect(result).To(Equal(reconcile.Result{}))
					Expect(err).To(MatchError(fakeErr))
				})

				Context("shoot with workers", func() {
					It("should report a setup failure", func() {
						updatedShoot := &gardencorev1beta1.Shoot{}
						Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updatedShoot)).To(Succeed())
						Expect(updatedShoot.Status.Conditions).To(containConditionsInUnknownStatus("Precondition failed: operation could not be initialized", v1beta1helper.IsWorkerless(shoot)))
						Expect(updatedShoot.Status.Constraints).To(containConstraintsInUnknownStatus("Precondition failed: operation could not be initialized"))
						Expect(updatedShoot.Status.Conditions).To(ContainCondition(
							OfType(extraneousCondition.Type),
							WithStatus(extraneousCondition.Status),
							WithReason(extraneousCondition.Reason),
							WithMessage(extraneousCondition.Message),
						))
						Expect(updatedShoot.Status.Constraints).To(ContainCondition(
							OfType(extraneousConstraint.Type),
							WithStatus(extraneousConstraint.Status),
							WithReason(extraneousConstraint.Reason),
							WithMessage(extraneousConstraint.Message),
						))
					})
				})

				Context("workerless shoot", func() {
					BeforeEach(func() {
						shoot.Spec.Provider.Workers = nil
					})

					It("should report a setup failure", func() {
						updatedShoot := &gardencorev1beta1.Shoot{}
						Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updatedShoot)).To(Succeed())
						Expect(updatedShoot.Status.Conditions).To(containConditionsInUnknownStatus("Precondition failed: operation could not be initialized", v1beta1helper.IsWorkerless(shoot)))
						Expect(updatedShoot.Status.Constraints).To(containConstraintsInUnknownStatus("Precondition failed: operation could not be initialized"))
						Expect(updatedShoot.Status.Conditions).To(ContainCondition(
							OfType(extraneousCondition.Type),
							WithStatus(extraneousCondition.Status),
							WithReason(extraneousCondition.Reason),
							WithMessage(extraneousCondition.Message),
						))
						Expect(updatedShoot.Status.Constraints).To(ContainCondition(
							OfType(extraneousConstraint.Type),
							WithStatus(extraneousConstraint.Status),
							WithReason(extraneousConstraint.Reason),
							WithMessage(extraneousConstraint.Message),
						))
					})
				})
			})

			Context("when Garden secrets are incomplete", func() {
				BeforeEach(func() {
					gardenSecrets = nil
				})

				It("should report a setup failure", func() {
					operationFunc := opFunc(nil, errors.New("foo"))
					defer test.WithVars(&NewOperation, operationFunc)()
					reconciler = &Reconciler{
						GardenClient:  gardenClient,
						SeedClientSet: fakekubernetes.NewClientSet(),
						Config:        gardenletConf,
						Clock:         fakeClock,
						SeedName:      seedName,
					}

					_, err := reconciler.Reconcile(ctx, req)
					Expect(err).To(MatchError(ContainSubstring("cannot fetch internal domain credentials from reference")))
				})
			})
		})

		Context("when health check setup is successful", func() {
			var (
				shootClientMap clientmap.ClientMap
				managedSeed    *seedmanagementv1alpha1.ManagedSeed
				operationFunc  NewOperationFunc
			)

			JustBeforeEach(func() {
				shootClientMap = fakeclientmap.NewClientMapBuilder().Build()

				op := &operation.Operation{
					GardenClient:  gardenClient,
					SeedClientSet: fakekubernetes.NewClientSetBuilder().Build(),
					ManagedSeed:   managedSeed,
					Shoot:         &shootpkg.Shoot{},
					Logger:        logr.Discard(),
				}
				op.Shoot.SetInfo(shoot)
				operationFunc = opFunc(op, nil)

				DeferCleanup(test.WithVars(
					&NewOperation, operationFunc,
					&NewGarbageCollector, nopGarbageCollectorFunc(),
				))
				reconciler = &Reconciler{
					GardenClient:   gardenClient,
					SeedClientSet:  fakekubernetes.NewClientSet(),
					ShootClientMap: shootClientMap,
					Config:         gardenletConf,
					Clock:          fakeClock,
					SeedName:       seedName,
				}
			})

			AfterEach(func() {
				shoot = nil
			})

			Context("when no conditions / constraints are returned", func() {
				BeforeEach(func() {
					DeferCleanup(test.WithVars(
						&NewHealthCheck, healthCheckFunc(func(_ ShootConditions) []gardencorev1beta1.Condition { return nil }),
						&NewConstraintCheck, constraintCheckFunc(func(_ ShootConstraints) []gardencorev1beta1.Condition { return nil }),
					))
				})

				It("should not set conditions / constraints", func() {
					Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

					updatedShoot := &gardencorev1beta1.Shoot{}
					Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updatedShoot)).To(Succeed())
					Expect(updatedShoot.Status.Conditions).To(BeEmpty())
					Expect(updatedShoot.Status.Constraints).To(BeEmpty())
				})

				It("should remove conditions / constraints", func() {
					apiServerCondition := gardencorev1beta1.Condition{
						Type:   gardencorev1beta1.ShootAPIServerAvailable,
						Status: gardencorev1beta1.ConditionTrue,
					}

					hibernationConstraint := gardencorev1beta1.Condition{
						Type:   gardencorev1beta1.ShootHibernationPossible,
						Status: gardencorev1beta1.ConditionFalse,
					}

					shoot.Status.Conditions = []gardencorev1beta1.Condition{apiServerCondition}
					shoot.Status.Constraints = []gardencorev1beta1.Condition{hibernationConstraint}
					Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())

					Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

					updatedShoot := &gardencorev1beta1.Shoot{}
					Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updatedShoot)).To(Succeed())
					Expect(updatedShoot.Status.Conditions).To(BeEmpty())
					Expect(updatedShoot.Status.Constraints).To(BeEmpty())
				})
			})

			Context("when conditions / constraints are returned unchanged", func() {
				BeforeEach(func() {
					DeferCleanup(test.WithVars(
						&NewHealthCheck, healthCheckFunc(func(cond ShootConditions) []gardencorev1beta1.Condition {
							conditions := cond.ConvertToSlice()
							conditionsCopy := append(conditions[:0:0], conditions...)
							return conditionsCopy
						}),
						&NewConstraintCheck, constraintCheckFunc(func(constr ShootConstraints) []gardencorev1beta1.Condition {
							constraints := constr.ConvertToSlice()
							constraintsCopy := append(constraints[:0:0], constraints...)
							return constraintsCopy
						}),
					))
				})

				It("should not set conditions / constraints", func() {
					Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

					updatedShoot := &gardencorev1beta1.Shoot{}
					Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updatedShoot)).To(Succeed())
					Expect(updatedShoot.Status.Conditions).To(BeEmpty())
				})

				It("should not amend existing conditions / constraints", func() {
					apiServerCondition := gardencorev1beta1.Condition{
						Type:   gardencorev1beta1.ShootAPIServerAvailable,
						Status: gardencorev1beta1.ConditionTrue,
					}

					hibernationConstraint := gardencorev1beta1.Condition{
						Type:   gardencorev1beta1.ShootHibernationPossible,
						Status: gardencorev1beta1.ConditionFalse,
					}

					shoot.Status.Conditions = []gardencorev1beta1.Condition{apiServerCondition}
					shoot.Status.Constraints = []gardencorev1beta1.Condition{hibernationConstraint}
					Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())

					Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

					updatedShoot := &gardencorev1beta1.Shoot{}
					Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updatedShoot)).To(Succeed())
					Expect(updatedShoot.Status.Conditions).To(ConsistOf(apiServerCondition))
					Expect(updatedShoot.Status.Constraints).To(ConsistOf(hibernationConstraint))
				})
			})

			Context("when conditions / constraints are changed", func() {
				var conditions, constraints []gardencorev1beta1.Condition

				BeforeEach(func() {
					conditions = []gardencorev1beta1.Condition{
						{
							Type:   gardencorev1beta1.ShootAPIServerAvailable,
							Status: gardencorev1beta1.ConditionTrue,
							Reason: "foo",
						},
						{
							Type:   gardencorev1beta1.ShootControlPlaneHealthy,
							Status: gardencorev1beta1.ConditionFalse,
							Reason: "bar",
						},
						{
							Type:   gardencorev1beta1.ShootObservabilityComponentsHealthy,
							Status: gardencorev1beta1.ConditionFalse,
							Reason: "dash",
						},
						{
							Type:   gardencorev1beta1.ShootEveryNodeReady,
							Status: gardencorev1beta1.ConditionProgressing,
						},
						{
							Type:    gardencorev1beta1.ShootSystemComponentsHealthy,
							Status:  gardencorev1beta1.ConditionFalse,
							Message: "foo bar",
						},
					}

					constraints = []gardencorev1beta1.Condition{
						{
							Type:   gardencorev1beta1.ShootHibernationPossible,
							Status: gardencorev1beta1.ConditionProgressing,
							Reason: "foo",
						},
						{
							Type:   gardencorev1beta1.ShootMaintenancePreconditionsSatisfied,
							Status: gardencorev1beta1.ConditionFalse,
							Reason: "bar",
						},
					}

					DeferCleanup(test.WithVars(
						&NewHealthCheck, healthCheckFunc(func(_ ShootConditions) []gardencorev1beta1.Condition {
							return conditions
						}),
						&NewConstraintCheck, constraintCheckFunc(func(_ ShootConstraints) []gardencorev1beta1.Condition {
							return constraints
						}),
					))
				})

				It("should update shoot conditions", func() {
					Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

					updatedShoot := &gardencorev1beta1.Shoot{}
					Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updatedShoot)).To(Succeed())
					Expect(updatedShoot.Status.Conditions).To(ConsistOf(conditions))
					Expect(updatedShoot.Status.Constraints).To(ConsistOf(constraints))
				})

				Context("when shoot doesn't have a last operation", func() {
					It("should update the shoot conditions", func() {
						apiServerCondition := gardencorev1beta1.Condition{
							Type:   gardencorev1beta1.ShootAPIServerAvailable,
							Status: gardencorev1beta1.ConditionUnknown,
						}

						hibernationConstraint := gardencorev1beta1.Condition{
							Type:   gardencorev1beta1.ShootHibernationPossible,
							Status: gardencorev1beta1.ConditionFalse,
						}

						shoot.Status.Conditions = []gardencorev1beta1.Condition{apiServerCondition}
						shoot.Status.Constraints = []gardencorev1beta1.Condition{hibernationConstraint}
						Expect(gardenClient.Update(ctx, shoot)).To(Succeed())

						Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

						updatedShoot := &gardencorev1beta1.Shoot{}
						Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updatedShoot)).To(Succeed())
						Expect(updatedShoot.Status.Conditions).To(ConsistOf(conditions))
						Expect(updatedShoot.Status.Constraints).To(ConsistOf(constraints))
					})
				})

				Context("when shoot has a successful last operation", func() {
					BeforeEach(func() {
						shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{
							Type:  gardencorev1beta1.LastOperationTypeReconcile,
							State: gardencorev1beta1.LastOperationStateSucceeded,
						}
					})

					It("should set shoot to unhealthy", func() {
						Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

						updatedShoot := &gardencorev1beta1.Shoot{}
						Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updatedShoot)).To(Succeed())
						Expect(updatedShoot.Status.Conditions).To(ConsistOf(conditions))
						Expect(updatedShoot.Status.Constraints).To(ConsistOf(constraints))
					})
				})
			})

			Context("when conditions / constraints are changed to healthy", func() {
				var conditions, constraints []gardencorev1beta1.Condition

				BeforeEach(func() {
					conditions = []gardencorev1beta1.Condition{
						{
							Type:   gardencorev1beta1.ShootAPIServerAvailable,
							Status: gardencorev1beta1.ConditionTrue,
							Reason: "foo",
						},
						{
							Type:   gardencorev1beta1.ShootControlPlaneHealthy,
							Status: gardencorev1beta1.ConditionTrue,
							Reason: "bar",
						},
						{
							Type:           gardencorev1beta1.ShootEveryNodeReady,
							Status:         gardencorev1beta1.ConditionTrue,
							LastUpdateTime: metav1.NewTime(metav1.Now().Round(time.Second)),
						},
						{
							Type:    gardencorev1beta1.ShootSystemComponentsHealthy,
							Status:  gardencorev1beta1.ConditionTrue,
							Message: "foo bar",
						},
					}

					constraints = []gardencorev1beta1.Condition{
						{
							Type:   gardencorev1beta1.ShootHibernationPossible,
							Status: gardencorev1beta1.ConditionTrue,
							Reason: "foo",
						},
						{
							Type:   gardencorev1beta1.ShootMaintenancePreconditionsSatisfied,
							Status: gardencorev1beta1.ConditionTrue,
							Reason: "bar",
						},
					}

					DeferCleanup(test.WithVars(
						&NewHealthCheck, healthCheckFunc(func(_ ShootConditions) []gardencorev1beta1.Condition {
							return conditions
						}),
						&NewConstraintCheck, constraintCheckFunc(func(_ ShootConstraints) []gardencorev1beta1.Condition {
							return constraints
						}),
					))
				})

				Context("when shoot has a successful last operation", func() {
					BeforeEach(func() {
						shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{
							Type:  gardencorev1beta1.LastOperationTypeReconcile,
							State: gardencorev1beta1.LastOperationStateSucceeded,
						}
					})

					It("should set shoot to healthy", func() {
						Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

						updatedShoot := &gardencorev1beta1.Shoot{}
						Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updatedShoot)).To(Succeed())
						Expect(updatedShoot.Status.Conditions).To(ConsistOf(conditions))
					})
				})
			})

		})

		Describe("kstatus condition preservation", func() {
			// The shoot care controller must not touch Reconciling or Stalled conditions because those are owned by the shoot reconciler.
			JustBeforeEach(func() {
				op := &operation.Operation{
					GardenClient:  gardenClient,
					SeedClientSet: fakekubernetes.NewClientSetBuilder().Build(),
					Shoot:         &shootpkg.Shoot{},
					Logger:        logr.Discard(),
				}
				op.Shoot.SetInfo(shoot)

				DeferCleanup(test.WithVars(
					&NewOperation, opFunc(op, nil),
					&NewGarbageCollector, nopGarbageCollectorFunc(),
					&NewHealthCheck, healthCheckFunc(func(_ ShootConditions) []gardencorev1beta1.Condition {
						return []gardencorev1beta1.Condition{
							{
								Type:   gardencorev1beta1.ShootAPIServerAvailable,
								Status: gardencorev1beta1.ConditionTrue,
								Reason: "Available",
							},
						}
					}),
					&NewConstraintCheck, constraintCheckFunc(func(_ ShootConstraints) []gardencorev1beta1.Condition { return nil }),
				))

				reconciler = &Reconciler{
					GardenClient:   gardenClient,
					SeedClientSet:  fakekubernetes.NewClientSet(),
					ShootClientMap: fakeclientmap.NewClientMapBuilder().Build(),
					Config:         gardenletConf,
					Clock:          fakeClock,
					SeedName:       seedName,
				}
			})

			DescribeTable("preserves pre-existing kstatus conditions updated by the shoot reconciler during health checks", func(conditionType gardencorev1beta1.ConditionType) {
				kstatusCondition := gardencorev1beta1.Condition{
					Type:   conditionType,
					Status: gardencorev1beta1.ConditionTrue,
					Reason: "ConcurrentUpdate",
				}
				shoot.Status.Conditions = []gardencorev1beta1.Condition{{
					Type:   conditionType,
					Status: gardencorev1beta1.ConditionFalse,
					Reason: "BeforeConcurrentUpdate",
				}}
				Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())
				healthCondition := gardencorev1beta1.Condition{
					Type:   gardencorev1beta1.ShootAPIServerAvailable,
					Status: gardencorev1beta1.ConditionTrue,
					Reason: "Available",
				}
				DeferCleanup(test.WithVars(&NewHealthCheck,
					healthCheckFunc(func(_ ShootConditions) []gardencorev1beta1.Condition {
						defer GinkgoRecover()

						// The shoot reconciler updates its pre-existing condition after care has read the Shoot.
						current := &gardencorev1beta1.Shoot{}
						Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), current)).To(Succeed())
						patch := client.MergeFrom(current.DeepCopy())
						Expect(current.Status.Conditions).To(HaveLen(1))
						Expect(current.Status.Conditions[0].Type).To(Equal(conditionType))
						current.Status.Conditions[0] = kstatusCondition
						Expect(gardenClient.Status().Patch(ctx, current, patch)).To(Succeed())

						// Return changed health conditions to force care to patch status.conditions.
						return []gardencorev1beta1.Condition{healthCondition}
					}),
				))

				Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

				updated := &gardencorev1beta1.Shoot{}
				Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())
				Expect(updated.Status.Conditions).To(ConsistOf(healthCondition, kstatusCondition))
			},
				Entry("Reconciling=True", gardencorev1beta1.ConditionReconciling),
				Entry("Stalled=True", gardencorev1beta1.ConditionStalled),
			)

			DescribeTable("preserves pre-existing kstatus conditions updated by the shoot reconciler immediately before the care status patch", func(conditionType gardencorev1beta1.ConditionType) {
				kstatusCondition := gardencorev1beta1.Condition{
					Type:   conditionType,
					Status: gardencorev1beta1.ConditionTrue,
					Reason: "ConcurrentUpdate",
				}
				shoot.Status.Conditions = []gardencorev1beta1.Condition{{
					Type:   conditionType,
					Status: gardencorev1beta1.ConditionFalse,
					Reason: "BeforeConcurrentUpdate",
				}}
				Expect(gardenClient.Status().Update(ctx, shoot)).To(Succeed())
				reconciler.(*Reconciler).GardenClient = interceptor.NewClient(gardenClient, interceptor.Funcs{
					SubResourcePatch: func(ctx context.Context, c client.Client, subResource string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
						current := &gardencorev1beta1.Shoot{}
						Expect(c.Get(ctx, client.ObjectKeyFromObject(shoot), current)).To(Succeed())
						Expect(current.Status.Conditions).To(HaveLen(1))
						Expect(current.Status.Conditions[0].Type).To(Equal(conditionType))
						current.Status.Conditions[0] = kstatusCondition
						Expect(c.Status().Update(ctx, current)).To(Succeed())
						return c.SubResource(subResource).Patch(ctx, obj, patch, opts...)
					},
				})

				Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

				updated := &gardencorev1beta1.Shoot{}
				Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())
				Expect(updated.Status.Conditions).To(ConsistOf(kstatusCondition, gardencorev1beta1.Condition{
					Type:   gardencorev1beta1.ShootAPIServerAvailable,
					Status: gardencorev1beta1.ConditionTrue,
					Reason: "Available",
				}))
			},
				Entry("Reconciling=True", gardencorev1beta1.ConditionReconciling),
				Entry("Stalled=True", gardencorev1beta1.ConditionStalled),
			)

			It("preserves Stalled=True through a care reconcile", func() {
				patch := client.MergeFrom(shoot.DeepCopy())
				shoot.Status.Conditions = []gardencorev1beta1.Condition{
					{
						Type:               gardencorev1beta1.ConditionStalled,
						Status:             gardencorev1beta1.ConditionTrue,
						Reason:             "Error",
						Message:            "reconcile error",
						LastTransitionTime: metav1.NewTime(fakeClock.Now()),
						LastUpdateTime:     metav1.NewTime(fakeClock.Now()),
					},
				}
				Expect(gardenClient.Status().Patch(ctx, shoot, patch)).To(Succeed())

				Expect(reconciler.Reconcile(ctx, req)).To(Equal(reconcile.Result{RequeueAfter: careSyncPeriod}))

				updated := &gardencorev1beta1.Shoot{}
				Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(shoot), updated)).To(Succeed())
				Expect(updated.Status.Conditions).To(ContainElement(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(gardencorev1beta1.ConditionStalled),
					"Status": Equal(gardencorev1beta1.ConditionTrue),
				})), "care controller must not remove Stalled condition set by the reconciler")
			})
		})
	})
})

type resultingConditionFunc func(ShootConditions) []gardencorev1beta1.Condition

func (h resultingConditionFunc) Check(_ context.Context, _ *metav1.Duration, con ShootConditions) []gardencorev1beta1.Condition {
	return h(con)
}

func healthCheckFunc(fn resultingConditionFunc) NewHealthCheckFunc {
	return func(
		_ logr.Logger,
		_ *shootpkg.Shoot,
		_ *seedpkg.Seed,
		_ kubernetes.Interface,
		_ client.Client,
		_ ShootClientInit,
		_ clock.Clock,
		_ *gardenletconfigv1alpha1.GardenletConfiguration,
		_ map[gardencorev1beta1.ConditionType]time.Duration,
	) HealthCheck {
		return fn
	}
}

type resultingConstraintFunc func(ShootConstraints) []gardencorev1beta1.Condition

func (c resultingConstraintFunc) Check(_ context.Context, constraints ShootConstraints) []gardencorev1beta1.Condition {
	return c(constraints)
}

func constraintCheckFunc(fn resultingConstraintFunc) NewConstraintCheckFunc {
	return func(_ logr.Logger,
		_ *shootpkg.Shoot,
		_ client.Client,
		_ client.Client,
		_ ShootClientInit,
		_ clock.Clock,
	) ConstraintCheck {
		return fn
	}
}

func opFunc(op *operation.Operation, err error) NewOperationFunc {
	return func(
		_ context.Context,
		_ logr.Logger,
		_ client.Client,
		_ client.Reader,
		_ kubernetes.Interface,
		_ clientmap.ClientMap,
		_ *gardenletconfigv1alpha1.GardenletConfiguration,
		_ *gardencorev1beta1.Gardener,
		_ string,
		_ map[string]*corev1.Secret,
		_ *gardenerutils.Domain,
		_ []*gardenerutils.Domain,
		_ *gardencorev1beta1.Shoot,
	) (*operation.Operation, error) {
		return op, err
	}
}

type nopGarbageCollector struct{}

func (n *nopGarbageCollector) Collect(_ context.Context) {}

func nopGarbageCollectorFunc() NewGarbageCollectorFunc {
	return func(_ *operation.Operation, _ ShootClientInit) GarbageCollector {
		return &nopGarbageCollector{}
	}
}

func containConditionsInUnknownStatus(message string, isWorkerless bool) types.GomegaMatcher {
	var expectedLength = 5
	matcher := And(
		ContainCondition(
			OfType(gardencorev1beta1.ShootAPIServerAvailable),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		),
		ContainCondition(
			OfType(gardencorev1beta1.ShootControlPlaneHealthy),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		),
		ContainCondition(
			OfType(gardencorev1beta1.ShootObservabilityComponentsHealthy),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		),
		ContainCondition(
			OfType(gardencorev1beta1.ShootSystemComponentsHealthy),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		),
	)

	if !isWorkerless {
		expectedLength = 6
		matcher = And(matcher,
			ContainCondition(
				OfType(gardencorev1beta1.ShootEveryNodeReady),
				WithStatus(gardencorev1beta1.ConditionUnknown),
				WithMessage(message),
			),
		)
	}

	return And(matcher, HaveLen(expectedLength))
}

func containConstraintsInUnknownStatus(message string) types.GomegaMatcher {
	var expectedLength = 12
	matcher := And(
		ContainCondition(
			OfType(gardencorev1beta1.ShootHibernationPossible),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		),
		ContainCondition(
			OfType(gardencorev1beta1.ShootMaintenancePreconditionsSatisfied),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		),
		ContainCondition(
			OfType(gardencorev1beta1.ShootCACertificateValiditiesAcceptable),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		), ContainCondition(
			OfType(gardencorev1beta1.ShootCRDsWithProblematicConversionWebhooks),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		), ContainCondition(
			OfType(gardencorev1beta1.ShootManualInPlaceWorkersUpdated),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		), ContainCondition(
			OfType(gardencorev1beta1.ShootAutomaticCredentialsRotationPossible),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		), ContainCondition(
			OfType(gardencorev1beta1.ShootManagedResourcesHonored),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		), ContainCondition(
			OfType(gardencorev1beta1.ShootPreservedFailedMachinesAbsent),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		),
		ContainCondition(
			OfType(gardencorev1beta1.ShootWorkerPoolKubeletVersionSupported),
			WithStatus(gardencorev1beta1.ConditionUnknown),
			WithMessage(message),
		),
	)

	return And(matcher, HaveLen(expectedLength))
}
