// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	druidcorev1alpha1 "github.com/gardener/etcd-druid/api/core/v1alpha1"
	"github.com/go-logr/logr"
	"github.com/hashicorp/go-multierror"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	gomegatypes "github.com/onsi/gomega/types"
	"go.uber.org/mock/gomock"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	kubernetesscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	fakekubernetes "github.com/gardener/gardener/pkg/client/kubernetes/fake"
	"github.com/gardener/gardener/pkg/component/etcd/etcd"
	mocketcd "github.com/gardener/gardener/pkg/component/etcd/etcd/mock"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	. "github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	seedpkg "github.com/gardener/gardener/pkg/gardenlet/operation/seed"
	shootpkg "github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	secretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager"
	fakesecretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager/fake"
)

var _ = Describe("Etcd", func() {
	var (
		ctrl             *gomock.Controller
		kubernetesClient kubernetes.Interface
		fakeClient       client.Client
		sm               secretsmanager.Interface
		botanist         *Botanist

		ctx                   = context.Background()
		fakeErr               = errors.New("fake err")
		namespace             = "shoot--foo--bar"
		role                  = "test"
		class                 = etcd.ClassImportant
		maintenanceTimeWindow = gardencorev1beta1.MaintenanceTimeWindow{
			Begin: "123456+0000",
			End:   "162543+0000",
		}

		validator *newEtcdValidator
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		fakeClient = fakeclient.NewClientBuilder().WithScheme(kubernetesscheme.Scheme).Build()
		kubernetesClient = fakekubernetes.NewClientSetBuilder().
			WithClient(fakeClient).
			WithAPIReader(fakeClient).
			Build()
		sm = fakesecretsmanager.New(fakeClient, namespace)
		botanist = &Botanist{Operation: &operation.Operation{}}
	})

	AfterEach(func() {
		ctrl.Finish()
	})

	Describe("#DefaultEtcd", func() {
		BeforeEach(func() {
			botanist.SecretsManager = sm
			botanist.SeedClientSet = kubernetesClient
			botanist.Seed = &seedpkg.Seed{}
			botanist.Shoot = &shootpkg.Shoot{
				ControlPlaneNamespace: namespace,
			}
			botanist.Config = &gardenletconfigv1alpha1.GardenletConfiguration{
				ETCDConfig: &gardenletconfigv1alpha1.ETCDConfig{
					FeatureGates: map[string]bool{"UpgradeEtcdVersion": true},
				},
			}
			botanist.Seed.SetInfo(&gardencorev1beta1.Seed{ObjectMeta: metav1.ObjectMeta{Name: "test-seed"}})
			botanist.Shoot.SetInfo(&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						Version: "1.27.2",
					},
					Maintenance: &gardencorev1beta1.Maintenance{
						TimeWindow: &maintenanceTimeWindow,
					},
				},
			})

			validator = &newEtcdValidator{
				expectedAPIReader:                 Equal(fakeClient),
				expectedClient:                    Equal(fakeClient),
				expectedLogger:                    BeAssignableToTypeOf(logr.Logger{}),
				expectedNamespace:                 Equal(namespace),
				expectedSecretsManager:            Equal(sm),
				expectedRole:                      Equal(role),
				expectedClass:                     Equal(class),
				expectedReplicas:                  PointTo(Equal(int32(1))),
				expectedETCDMainStorageCapacity:   Equal("25Gi"),
				expectedETCDEventsStorageCapacity: Equal("10Gi"),
				expectedDefragmentationSchedule:   Equal(new("34 12 * * *")),
				expectedMaintenanceTimeWindow:     Equal(maintenanceTimeWindow),
				expectedHighAvailabilityEnabled:   Equal(v1beta1helper.IsHAControlPlaneConfigured(botanist.Shoot.GetInfo())),
				expectedMemberNamePrefix:          Equal("test-seed"),
			}
		})

		Context("no ManagedSeed", func() {
			BeforeEach(func() {
				botanist.ManagedSeed = nil
			})

			for _, etcdClass := range []etcd.Class{etcd.ClassNormal, etcd.ClassImportant} {
				for _, shootPurpose := range []gardencorev1beta1.ShootPurpose{gardencorev1beta1.ShootPurposeEvaluation, gardencorev1beta1.ShootPurposeProduction, gardencorev1beta1.ShootPurposeInfrastructure} {
					var (
						class   = etcdClass
						purpose = shootPurpose
					)
					It(fmt.Sprintf("should successfully create an etcd interface: class = %q, purpose = %q", class, purpose), func() {
						botanist.Shoot.Purpose = purpose

						validator.expectedClass = Equal(class)

						oldNewEtcd := NewEtcd
						defer func() { NewEtcd = oldNewEtcd }()
						NewEtcd = validator.NewEtcd

						etcd, err := botanist.DefaultEtcd(ctx, role, class)
						Expect(etcd).NotTo(BeNil())
						Expect(err).NotTo(HaveOccurred())
					})
				}
			}
		})

		Context("with minAllowed configuration", func() {
			var (
				minAllowedETCDMain   corev1.ResourceList
				minAllowedETCDEvents corev1.ResourceList
			)

			BeforeEach(func() {
				minAllowedETCDMain = corev1.ResourceList{"cpu": resource.MustParse("500m"), "memory": resource.MustParse("1Gi")}
				minAllowedETCDEvents = corev1.ResourceList{"cpu": resource.MustParse("100m")}

				botanist.Shoot.GetInfo().Spec.Kubernetes.ETCD = &gardencorev1beta1.ETCD{
					Main: &gardencorev1beta1.ETCDConfig{
						Autoscaling: &gardencorev1beta1.ControlPlaneAutoscaling{
							MinAllowed: minAllowedETCDMain,
						},
					},
					Events: &gardencorev1beta1.ETCDConfig{
						Autoscaling: &gardencorev1beta1.ControlPlaneAutoscaling{
							MinAllowed: minAllowedETCDEvents,
						},
					},
				}
			})

			It("should successfully create an etcd-main interface", func() {
				validator.expectedRole = Equal("main")
				validator.expectedAutoscalingConfiguration = Equal(etcd.AutoscalingConfig{MinAllowed: minAllowedETCDMain})

				oldNewEtcd := NewEtcd
				defer func() { NewEtcd = oldNewEtcd }()
				NewEtcd = validator.NewEtcd

				etcd, err := botanist.DefaultEtcd(ctx, "main", class)
				Expect(etcd).NotTo(BeNil())
				Expect(err).NotTo(HaveOccurred())
			})

			It("should successfully create an etcd-events interface", func() {
				validator.expectedRole = Equal("events")
				validator.expectedAutoscalingConfiguration = Equal(etcd.AutoscalingConfig{MinAllowed: minAllowedETCDEvents})

				oldNewEtcd := NewEtcd
				defer func() { NewEtcd = oldNewEtcd }()
				NewEtcd = validator.NewEtcd

				etcd, err := botanist.DefaultEtcd(ctx, "events", class)
				Expect(etcd).NotTo(BeNil())
				Expect(err).NotTo(HaveOccurred())
			})
		})

		Context("self-hosted shoot", func() {
			BeforeEach(func() {
				botanist.Shoot.SetInfo(&gardencorev1beta1.Shoot{
					Spec: gardencorev1beta1.ShootSpec{
						Kubernetes: gardencorev1beta1.Kubernetes{
							Version: "1.27.2",
						},
						Maintenance: &gardencorev1beta1.Maintenance{
							TimeWindow: &maintenanceTimeWindow,
						},
						Provider: gardencorev1beta1.Provider{
							Workers: []gardencorev1beta1.Worker{
								{Name: "cp-pool", ControlPlane: &gardencorev1beta1.WorkerControlPlane{}},
							},
						},
					},
				})
				validator.expectedMemberNamePrefix = Equal("")
			})

			It("should not set MemberNamePrefix for self-hosted shoots", func() {
				oldNewEtcd := NewEtcd
				defer func() { NewEtcd = oldNewEtcd }()
				NewEtcd = validator.NewEtcd

				etcd, err := botanist.DefaultEtcd(ctx, role, class)
				Expect(etcd).NotTo(BeNil())
				Expect(err).NotTo(HaveOccurred())
			})
		})

		Context("UpgradeEtcdVersion feature gate disabled", func() {
			BeforeEach(func() {
				botanist.Config.ETCDConfig.FeatureGates["UpgradeEtcdVersion"] = false
				validator.expectedMemberNamePrefix = Equal("")
			})

			It("should not set MemberNamePrefix when UpgradeEtcdVersion is disabled", func() {
				oldNewEtcd := NewEtcd
				defer func() { NewEtcd = oldNewEtcd }()
				NewEtcd = validator.NewEtcd

				etcd, err := botanist.DefaultEtcd(ctx, role, class)
				Expect(etcd).NotTo(BeNil())
				Expect(err).NotTo(HaveOccurred())
			})
		})

		Context("UpgradeEtcdVersion feature gate not specified", func() {
			BeforeEach(func() {
				botanist.Config.ETCDConfig.FeatureGates = nil
				validator.expectedMemberNamePrefix = Equal("")
			})

			It("should not set MemberNamePrefix when FeatureGates is nil", func() {
				oldNewEtcd := NewEtcd
				defer func() { NewEtcd = oldNewEtcd }()
				NewEtcd = validator.NewEtcd

				etcd, err := botanist.DefaultEtcd(ctx, role, class)
				Expect(etcd).NotTo(BeNil())
				Expect(err).NotTo(HaveOccurred())
			})
		})

		It("should return an error because the maintenance time window cannot be parsed", func() {
			botanist.Shoot.GetInfo().Spec.Maintenance.TimeWindow = &gardencorev1beta1.MaintenanceTimeWindow{
				Begin: "foobar",
				End:   "barfoo",
			}

			etcd, err := botanist.DefaultEtcd(ctx, role, class)
			Expect(etcd).To(BeNil())
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("#DeployEtcd", func() {
		var (
			etcdMain, etcdEvents *mocketcd.MockInterface
			shootUID             = types.UID("uuid")
		)

		BeforeEach(func() {
			etcdMain, etcdEvents = mocketcd.NewMockInterface(ctrl), mocketcd.NewMockInterface(ctrl)

			botanist.SeedClientSet = kubernetesClient
			botanist.Seed = &seedpkg.Seed{}
			botanist.Shoot = &shootpkg.Shoot{
				Components: &shootpkg.Components{
					ControlPlane: &shootpkg.ControlPlane{
						EtcdMain:   etcdMain,
						EtcdEvents: etcdEvents,
					},
				},
				ControlPlaneNamespace: namespace,
				BackupEntryName:       namespace + "--" + string(shootUID),
				InternalClusterDomain: new("internal.example.com"),
			}
			botanist.Seed.SetInfo(&gardencorev1beta1.Seed{
				Status: gardencorev1beta1.SeedStatus{
					ClusterIdentity: new("seed-identity"),
				},
			})
			botanist.Shoot.SetInfo(&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Maintenance: &gardencorev1beta1.Maintenance{
						TimeWindow: &maintenanceTimeWindow,
					},
				},
				Status: gardencorev1beta1.ShootStatus{
					TechnicalID: namespace,
					UID:         shootUID,
				},
			})
		})

		It("should fail when the deploy function fails for etcd-main", func() {
			etcdMain.EXPECT().Deploy(ctx).Return(fakeErr)
			etcdEvents.EXPECT().Deploy(ctx)

			err := botanist.DeployEtcd(ctx)
			Expect(err).To(HaveOccurred())
			Expect(err).To(BeAssignableToTypeOf(&multierror.Error{}))
			Expect(err.(*multierror.Error).Errors).To(ConsistOf(Equal(fakeErr)))
		})

		It("should fail when the deploy function fails for etcd-events", func() {
			etcdMain.EXPECT().Deploy(ctx)
			etcdEvents.EXPECT().Deploy(ctx).Return(fakeErr)

			err := botanist.DeployEtcd(ctx)
			Expect(err).To(HaveOccurred())
			Expect(err).To(BeAssignableToTypeOf(&multierror.Error{}))
			Expect(err.(*multierror.Error).Errors).To(ConsistOf(Equal(fakeErr)))
		})

		Context("w/o backup", func() {
			BeforeEach(func() {
				botanist.Seed.GetInfo().Spec.Backup = nil
			})

			It("should set the secrets and deploy", func() {
				etcdMain.EXPECT().Deploy(ctx)
				etcdEvents.EXPECT().Deploy(ctx)

				Expect(botanist.DeployEtcd(ctx)).To(Succeed())
			})
		})

		Context("w/ backup", func() {
			var (
				backupProvider = "prov"
				bucketName     = "container"
				backupSecret   = &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "etcd-backup",
						Namespace: namespace,
					},
					Data: map[string][]byte{
						"bucketName": []byte(bucketName),
					},
				}
				backupLeaderElectionConfig = &gardenletconfigv1alpha1.ETCDBackupLeaderElection{
					ReelectionPeriod: &metav1.Duration{Duration: 2 * time.Second},
				}

				expectSetBackupConfig = func() {
					etcdMain.EXPECT().SetBackupConfig(&etcd.BackupConfig{
						Provider:             backupProvider,
						SecretRefName:        "etcd-backup",
						Prefix:               namespace + "--" + string(shootUID),
						Container:            bucketName,
						FullSnapshotSchedule: "1 12 * * *",
						LeaderElection:       backupLeaderElectionConfig,
					})
				}
			)

			BeforeEach(func() {
				botanist.Seed.GetInfo().Spec.Backup = &gardencorev1beta1.Backup{
					Provider: backupProvider,
				}
				botanist.Config = &gardenletconfigv1alpha1.GardenletConfiguration{
					ETCDConfig: &gardenletconfigv1alpha1.ETCDConfig{
						BackupLeaderElection: backupLeaderElectionConfig,
					},
				}
			})

			It("should set secrets and deploy", func() {
				botanist.Shoot.GetInfo().Spec.ControlPlane = &gardencorev1beta1.ControlPlane{
					HighAvailability: &gardencorev1beta1.HighAvailability{
						FailureTolerance: gardencorev1beta1.FailureTolerance{
							Type: gardencorev1beta1.FailureToleranceTypeNode,
						},
					},
				}

				Expect(fakeClient.Create(ctx, backupSecret.DeepCopy())).To(Succeed())

				expectSetBackupConfig()
				etcdMain.EXPECT().Deploy(ctx)
				etcdEvents.EXPECT().Deploy(ctx)

				Expect(botanist.DeployEtcd(ctx)).To(Succeed())
			})

			It("should fail when reading the backup secret fails", func() {
				Expect(botanist.DeployEtcd(ctx)).To(MatchError(ContainSubstring("secrets \"etcd-backup\" not found")))
			})

			It("should fail when the backup schedule cannot be determined", func() {
				botanist.Shoot.GetInfo().Spec.Maintenance.TimeWindow = &gardencorev1beta1.MaintenanceTimeWindow{
					Begin: "foobar",
					End:   "barfoo",
				}
				Expect(fakeClient.Create(ctx, backupSecret.DeepCopy())).To(Succeed())

				Expect(botanist.DeployEtcd(ctx)).To(HaveOccurred())
			})

			Context("cpm restore phase", func() {
				BeforeEach(func() {
					botanist.Shoot.GetInfo().Spec.ControlPlane = &gardencorev1beta1.ControlPlane{
						HighAvailability: &gardencorev1beta1.HighAvailability{
							FailureTolerance: gardencorev1beta1.FailureTolerance{
								Type: gardencorev1beta1.FailureToleranceTypeNode,
							},
						},
					}
					botanist.Shoot.GetInfo().Status.LastOperation = &gardencorev1beta1.LastOperation{
						Type: gardencorev1beta1.LastOperationTypeRestore,
					}

					expectSetBackupConfig()
					Expect(fakeClient.Create(ctx, backupSecret.DeepCopy())).To(Succeed())
				})

				It("should properly restore multi-node etcd from backup if etcd main does not exist yet", func() {
					// Expect the checks for whether multi-node etcd has to be restored
					etcdMain.EXPECT().Get(ctx).Return(nil, apierrors.NewNotFound(schema.GroupResource{}, ""))

					for _, etcd := range []*mocketcd.MockInterface{etcdMain, etcdEvents} {
						gomock.InOrder(
							etcd.EXPECT().GetReplicas().Return(new(int32(3))),
							etcd.EXPECT().SetReplicas(new(int32(1))),
							etcd.EXPECT().Deploy(ctx),
							etcd.EXPECT().SetReplicas(new(int32(3))),
						)
					}

					Expect(botanist.DeployEtcd(ctx)).To(Succeed())
				})

				It("should properly restore multi-node etcd from backup if it is deployed with 1 replica", func() {
					etcdMain.EXPECT().Get(ctx).DoAndReturn(func(_ context.Context) (*druidcorev1alpha1.Etcd, error) {
						return &druidcorev1alpha1.Etcd{
							Spec: druidcorev1alpha1.EtcdSpec{
								Replicas: 1,
							},
						}, nil
					})

					for _, etcd := range []*mocketcd.MockInterface{etcdMain, etcdEvents} {
						gomock.InOrder(
							etcd.EXPECT().GetReplicas().Return(new(int32(3))),
							etcd.EXPECT().SetReplicas(new(int32(1))),
							etcd.EXPECT().Deploy(ctx),
							etcd.EXPECT().SetReplicas(new(int32(3))),
						)
					}

					Expect(botanist.DeployEtcd(ctx)).To(Succeed())
				})

				It("should not try to restore multi-node etcd from backup if it has already been scaled up", func() {
					etcdMain.EXPECT().Get(ctx).DoAndReturn(func(_ context.Context) (*druidcorev1alpha1.Etcd, error) {
						return &druidcorev1alpha1.Etcd{
							Spec: druidcorev1alpha1.EtcdSpec{
								Replicas: 3,
							},
						}, nil
					})
					etcdMain.EXPECT().Deploy(ctx)
					etcdEvents.EXPECT().Deploy(ctx)

					Expect(botanist.DeployEtcd(ctx)).To(Succeed())
				})

				It("should not try to restore multi-node etcd from backup if it has already been scaled down and the shoot is hibernated", func() {
					botanist.Shoot.HibernationEnabled = true

					etcdMain.EXPECT().Get(ctx).DoAndReturn(func(_ context.Context) (*druidcorev1alpha1.Etcd, error) {
						return &druidcorev1alpha1.Etcd{
							Spec: druidcorev1alpha1.EtcdSpec{
								Replicas: 0,
							},
						}, nil
					})
					etcdMain.EXPECT().Deploy(ctx)
					etcdEvents.EXPECT().Deploy(ctx)

					Expect(botanist.DeployEtcd(ctx)).To(Succeed())
				})

				It("should never take the snapshot-restore path for a live-migration destination", func() {
					botanist.Shoot.LiveMigrationRole = v1beta1helper.LiveMigrationRoleDestination

					etcdMain.EXPECT().Deploy(ctx)
					etcdEvents.EXPECT().Deploy(ctx)

					Expect(botanist.DeployEtcd(ctx)).To(Succeed())
				})
			})
		})

		Context("peer CA rolled-out marker", func() {
			BeforeEach(func() {
				botanist.Seed.GetInfo().Spec.Backup = nil
			})

			It("should remove the peer-ca-rolled-out marker when the CA rotation phase is `Completing`", func() {
				botanist.Shoot.GetInfo().Status.Credentials = &gardencorev1beta1.ShootCredentials{
					Rotation: &gardencorev1beta1.ShootCredentialsRotation{
						CertificateAuthorities: &gardencorev1beta1.CARotation{
							Phase: gardencorev1beta1.RotationCompleting,
						},
					},
				}

				etcdMain.EXPECT().UnmarkAsPeerCARolloutCompleted(ctx)
				etcdEvents.EXPECT().UnmarkAsPeerCARolloutCompleted(ctx)
				etcdMain.EXPECT().Deploy(ctx)
				etcdEvents.EXPECT().Deploy(ctx)

				Expect(botanist.DeployEtcd(ctx)).To(Succeed())
			})

			It("should not remove the peer-ca-rolled-out marker when the CA rotation phase is neither `Preparing` nor `Completing`", func() {
				botanist.Shoot.GetInfo().Status.Credentials = &gardencorev1beta1.ShootCredentials{
					Rotation: &gardencorev1beta1.ShootCredentialsRotation{
						CertificateAuthorities: &gardencorev1beta1.CARotation{
							Phase: gardencorev1beta1.RotationCompleted,
						},
					},
				}

				etcdMain.EXPECT().Deploy(ctx)
				etcdEvents.EXPECT().Deploy(ctx)

				Expect(botanist.DeployEtcd(ctx)).To(Succeed())
			})

			It("should not remove the peer-ca-rolled-out marker when the CA rotation phase is `Preparing`", func() {
				botanist.Shoot.GetInfo().Status.Credentials = &gardencorev1beta1.ShootCredentials{
					Rotation: &gardencorev1beta1.ShootCredentialsRotation{
						CertificateAuthorities: &gardencorev1beta1.CARotation{
							Phase: gardencorev1beta1.RotationPreparing,
						},
					},
				}

				// During `Preparing`, the peer CA bundle is rolled out and the marker is set (not removed).
				etcdMain.EXPECT().IsPeerCARolledOut(ctx).Return(true, nil)
				etcdEvents.EXPECT().IsPeerCARolledOut(ctx).Return(true, nil)
				etcdMain.EXPECT().Deploy(ctx)
				etcdEvents.EXPECT().Deploy(ctx)

				Expect(botanist.DeployEtcd(ctx)).To(Succeed())
			})
		})
	})

	Describe("#DestroyEtcd", func() {
		var (
			etcdMain, etcdEvents *mocketcd.MockInterface
		)

		BeforeEach(func() {
			etcdMain, etcdEvents = mocketcd.NewMockInterface(ctrl), mocketcd.NewMockInterface(ctrl)

			botanist.Shoot = &shootpkg.Shoot{
				Components: &shootpkg.Components{
					ControlPlane: &shootpkg.ControlPlane{
						EtcdMain:   etcdMain,
						EtcdEvents: etcdEvents,
					},
				},
			}
		})

		It("should fail when the destroy function fails for etcd-main", func() {
			etcdMain.EXPECT().Destroy(ctx).Return(fakeErr)
			etcdEvents.EXPECT().Destroy(ctx)

			err := botanist.DestroyEtcd(ctx)
			Expect(err).To(HaveOccurred())
			Expect(err).To(BeAssignableToTypeOf(&multierror.Error{}))
			Expect(err.(*multierror.Error).Errors).To(ConsistOf(Equal(fakeErr)))
		})

		It("should fail when the destroy function fails for etcd-events", func() {
			etcdMain.EXPECT().Destroy(ctx)
			etcdEvents.EXPECT().Destroy(ctx).Return(fakeErr)

			err := botanist.DestroyEtcd(ctx)
			Expect(err).To(HaveOccurred())
			Expect(err).To(BeAssignableToTypeOf(&multierror.Error{}))
			Expect(err.(*multierror.Error).Errors).To(ConsistOf(Equal(fakeErr)))
		})

		It("should succeed when both etcd-main and etcd-events destroy is successful", func() {
			etcdMain.EXPECT().Destroy(ctx)
			etcdEvents.EXPECT().Destroy(ctx)

			Expect(botanist.DestroyEtcd(ctx)).To(Succeed())
		})
	})

	Describe("#AddAddressToETCD", func() {
		var etcdObj *druidcorev1alpha1.Etcd

		BeforeEach(func() {
			etcdObj = &druidcorev1alpha1.Etcd{
				Spec: druidcorev1alpha1.EtcdSpec{
					Replicas: 1,
					Etcd:     druidcorev1alpha1.EtcdConfig{ExternallyManagedMembers: &druidcorev1alpha1.ExternallyManagedMembersConfig{Addresses: []string{"192.168.0.1"}}},
				},
			}
		})

		It("should add the address and increase the replicas when the address is not yet present", func() {
			Expect(AddAddressToETCD(etcdObj, "192.168.0.2")).To(BeTrue())
			Expect(etcdObj.Spec.Etcd.ExternallyManagedMembers.Addresses).To(ConsistOf("192.168.0.1", "192.168.0.2"))
			Expect(etcdObj.Spec.Replicas).To(BeEquivalentTo(2))
		})

		It("should do nothing when the address is already present", func() {
			Expect(AddAddressToETCD(etcdObj, "192.168.0.1")).To(BeFalse())
			Expect(etcdObj.Spec.Etcd.ExternallyManagedMembers.Addresses).To(ConsistOf("192.168.0.1"))
			Expect(etcdObj.Spec.Replicas).To(BeEquivalentTo(1))
		})

		It("should add the address to an empty list", func() {
			etcdObj.Spec.Replicas = 0
			etcdObj.Spec.Etcd.ExternallyManagedMembers = nil

			Expect(AddAddressToETCD(etcdObj, "192.168.0.1")).To(BeTrue())
			Expect(etcdObj.Spec.Etcd.ExternallyManagedMembers.Addresses).To(ConsistOf("192.168.0.1"))
			Expect(etcdObj.Spec.Replicas).To(BeEquivalentTo(1))
		})
	})

	Describe("#RemoveAddressFromETCD", func() {
		var etcdObj *druidcorev1alpha1.Etcd

		BeforeEach(func() {
			etcdObj = &druidcorev1alpha1.Etcd{
				Spec: druidcorev1alpha1.EtcdSpec{
					Replicas: 2,
					Etcd:     druidcorev1alpha1.EtcdConfig{ExternallyManagedMembers: &druidcorev1alpha1.ExternallyManagedMembersConfig{Addresses: []string{"192.168.0.1", "192.168.0.2"}}},
				},
			}
		})

		It("should remove the address and decrease the replicas when the address is present", func() {
			Expect(RemoveAddressFromETCD(etcdObj, "192.168.0.2")).To(BeTrue())
			Expect(etcdObj.Spec.Etcd.ExternallyManagedMembers.Addresses).To(ConsistOf("192.168.0.1"))
			Expect(etcdObj.Spec.Replicas).To(BeEquivalentTo(1))
		})

		It("should do nothing when the address is not present", func() {
			Expect(RemoveAddressFromETCD(etcdObj, "192.168.0.3")).To(BeFalse())
			Expect(etcdObj.Spec.Etcd.ExternallyManagedMembers.Addresses).To(ConsistOf("192.168.0.1", "192.168.0.2"))
			Expect(etcdObj.Spec.Replicas).To(BeEquivalentTo(2))
		})

		It("should remove the last remaining address", func() {
			etcdObj.Spec.Replicas = 1
			etcdObj.Spec.Etcd.ExternallyManagedMembers.Addresses = []string{"192.168.0.1"}

			Expect(RemoveAddressFromETCD(etcdObj, "192.168.0.1")).To(BeTrue())
			Expect(etcdObj.Spec.Etcd.ExternallyManagedMembers.Addresses).To(BeEmpty())
			Expect(etcdObj.Spec.Replicas).To(BeEquivalentTo(0))
		})
	})
})

type newEtcdValidator struct {
	etcd.Interface

	expectedAPIReader                 gomegatypes.GomegaMatcher
	expectedClient                    gomegatypes.GomegaMatcher
	expectedLogger                    gomegatypes.GomegaMatcher
	expectedNamespace                 gomegatypes.GomegaMatcher
	expectedSecretsManager            gomegatypes.GomegaMatcher
	expectedRole                      gomegatypes.GomegaMatcher
	expectedClass                     gomegatypes.GomegaMatcher
	expectedReplicas                  gomegatypes.GomegaMatcher
	expectedETCDMainStorageCapacity   gomegatypes.GomegaMatcher
	expectedETCDEventsStorageCapacity gomegatypes.GomegaMatcher
	expectedDefragmentationSchedule   gomegatypes.GomegaMatcher
	expectedHighAvailabilityEnabled   gomegatypes.GomegaMatcher
	expectedMaintenanceTimeWindow     gomegatypes.GomegaMatcher
	expectedAutoscalingConfiguration  gomegatypes.GomegaMatcher
	expectedMemberNamePrefix          gomegatypes.GomegaMatcher
}

func (v *newEtcdValidator) NewEtcd(
	log logr.Logger,
	apiReader client.Reader,
	client client.Client,
	namespace string,
	secretsManager secretsmanager.Interface,
	values etcd.Values,
) etcd.Interface {
	Expect(log).To(v.expectedLogger)
	Expect(apiReader).To(v.expectedAPIReader)
	Expect(client).To(v.expectedClient)
	Expect(namespace).To(v.expectedNamespace)
	Expect(secretsManager).To(v.expectedSecretsManager)
	Expect(values.Role).To(v.expectedRole)
	Expect(values.Class).To(v.expectedClass)
	Expect(values.Replicas).To(v.expectedReplicas)
	Expect(values.DefragmentationSchedule).To(v.expectedDefragmentationSchedule)
	Expect(values.HighAvailabilityEnabled).To(v.expectedHighAvailabilityEnabled)
	switch values.Role {
	case v1beta1constants.ETCDRoleMain:
		Expect(values.StorageCapacity).To(v.expectedETCDMainStorageCapacity)
	case v1beta1constants.ETCDRoleEvents:
		Expect(values.StorageCapacity).To(v.expectedETCDEventsStorageCapacity)
	}
	if v.expectedAutoscalingConfiguration != nil {
		Expect(values.Autoscaling).To(v.expectedAutoscalingConfiguration)
	} else {
		Expect(values.Autoscaling).To(Equal(etcd.AutoscalingConfig{}))
	}
	if v.expectedMemberNamePrefix != nil {
		Expect(values.MemberNamePrefix).To(v.expectedMemberNamePrefix)
	}

	return v
}
