// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package v1alpha1_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	componentbaseconfigv1alpha1 "k8s.io/component-base/config/v1alpha1"

	"github.com/gardener/gardener/pkg/apis/config"
	. "github.com/gardener/gardener/pkg/apis/config/controllermanager/v1alpha1"
)

var _ = Describe("Defaults", func() {
	var obj *ControllerManagerConfiguration

	BeforeEach(func() {
		obj = &ControllerManagerConfiguration{}
	})

	Describe("ControllerManagerConfiguration defaulting", func() {
		It("should default ControllerManagerConfiguration correctly", func() {
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.LogLevel).To(Equal(config.LogLevelInfo))
			Expect(obj.LogFormat).To(Equal(config.LogFormatJSON))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				LogLevel:  "warning",
				LogFormat: "md",
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.LogLevel).To(Equal("warning"))
			Expect(obj.LogFormat).To(Equal("md"))
		})
	})

	Describe("ClientConnectionConfiguration defaulting", func() {
		It("should default ClientConnectionConfiguration correctly", func() {
			expected := &componentbaseconfigv1alpha1.ClientConnectionConfiguration{
				QPS:   50.0,
				Burst: 100,
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(&obj.GardenClientConnection).To(Equal(expected))
		})

		It("should not default ContentType and AcceptContentTypes", func() {
			SetObjectDefaults_ControllerManagerConfiguration(obj)
			// ContentType fields will be defaulted by client constructors / controller-runtime based on whether a
			// given APIGroup supports protobuf or not. defaults must not touch these, otherwise the intelligent
			// logic will be overwritten
			Expect(obj.GardenClientConnection.ContentType).To(BeEmpty())
			Expect(obj.GardenClientConnection.AcceptContentTypes).To(BeEmpty())
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				GardenClientConnection: componentbaseconfigv1alpha1.ClientConnectionConfiguration{
					QPS:   60.0,
					Burst: 120,
				},
			}
			expected := obj.GardenClientConnection.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(&obj.GardenClientConnection).To(Equal(expected))
		})
	})

	Describe("LeaderElectionConfiguration defaulting", func() {
		It("should default LeaderElectionConfiguration correctly", func() {
			expected := &componentbaseconfigv1alpha1.LeaderElectionConfiguration{
				LeaderElect:       new(true),
				ResourceLock:      "leases",
				RetryPeriod:       metav1.Duration{Duration: 2 * time.Second},
				RenewDeadline:     metav1.Duration{Duration: 10 * time.Second},
				LeaseDuration:     metav1.Duration{Duration: 15 * time.Second},
				ResourceNamespace: "garden",
				ResourceName:      "gardener-controller-manager-leader-election",
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.LeaderElection).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				LeaderElection: &componentbaseconfigv1alpha1.LeaderElectionConfiguration{
					LeaderElect:       new(true),
					ResourceLock:      "foo",
					RetryPeriod:       metav1.Duration{Duration: 40 * time.Second},
					RenewDeadline:     metav1.Duration{Duration: 41 * time.Second},
					LeaseDuration:     metav1.Duration{Duration: 42 * time.Second},
					ResourceNamespace: "other-garden-ns",
					ResourceName:      "lock-object",
				},
			}
			expected := obj.LeaderElection.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.LeaderElection).To(Equal(expected))
		})
	})

	Describe("ShootRetryControllerConfiguration defaulting", func() {
		It("should default ShootRetryControllerConfiguration correctly", func() {
			expected := &ShootRetryControllerConfiguration{
				ConcurrentSyncs:   new(DefaultControllerConcurrentSyncs),
				RetryPeriod:       &metav1.Duration{Duration: 10 * time.Minute},
				RetryJitterPeriod: &metav1.Duration{Duration: 5 * time.Minute},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootRetry).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ShootRetry: &ShootRetryControllerConfiguration{
						ConcurrentSyncs:   new(int32(10)),
						RetryPeriod:       &metav1.Duration{Duration: 12 * time.Minute},
						RetryJitterPeriod: &metav1.Duration{Duration: 8 * time.Minute},
					},
				},
			}
			expected := obj.Controllers.ShootRetry.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootRetry).To(Equal(expected))
		})
	})

	Describe("SeedControllerConfiguration defaulting", func() {
		It("should default SeedControllerConfiguration correctly", func() {
			expected := &SeedControllerConfiguration{
				ConcurrentSyncs:    new(DefaultControllerConcurrentSyncs),
				SyncPeriod:         &metav1.Duration{Duration: 10 * time.Second},
				MonitorPeriod:      &metav1.Duration{Duration: 40 * time.Second},
				ShootMonitorPeriod: &metav1.Duration{Duration: 5 * 40 * time.Second},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Seed).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					Seed: &SeedControllerConfiguration{
						ConcurrentSyncs:    new(int32(10)),
						SyncPeriod:         &metav1.Duration{Duration: 12 * time.Second},
						MonitorPeriod:      &metav1.Duration{Duration: 42 * time.Second},
						ShootMonitorPeriod: &metav1.Duration{Duration: 6 * 42 * time.Second},
					},
				},
			}
			expected := obj.Controllers.Seed.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Seed).To(Equal(expected))
		})
	})

	Describe("ProjectControllerConfiguration defaulting", func() {
		It("should default ProjectControllerConfiguration correctly", func() {
			expected := &ProjectControllerConfiguration{
				ConcurrentSyncs:         new(DefaultControllerConcurrentSyncs),
				MinimumLifetimeDays:     new(int32(30)),
				StaleGracePeriodDays:    new(int32(14)),
				StaleExpirationTimeDays: new(int32(90)),
				StaleSyncPeriod: &metav1.Duration{
					Duration: 12 * time.Hour,
				},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Project).To(Equal(expected))
		})

		It("should default ProjectControllerConfiguration unset QuotaConfiguration correctly", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					Project: &ProjectControllerConfiguration{
						Quotas: []QuotaConfiguration{
							{},
							{ProjectSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"foo": "bar"}}},
							{},
						},
					},
				},
			}
			expected := &ProjectControllerConfiguration{
				Quotas: []QuotaConfiguration{
					{ProjectSelector: &metav1.LabelSelector{}},
					{ProjectSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"foo": "bar"}}},
					{ProjectSelector: &metav1.LabelSelector{}},
				},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Project.Quotas).To(Equal(expected.Quotas))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					Project: &ProjectControllerConfiguration{
						ConcurrentSyncs:         new(int32(20)),
						MinimumLifetimeDays:     new(int32(40)),
						StaleGracePeriodDays:    new(int32(24)),
						StaleExpirationTimeDays: new(int32(100)),
						StaleSyncPeriod: &metav1.Duration{
							Duration: 12 * time.Hour,
						},
					},
				},
			}
			expected := obj.Controllers.Project.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Project).To(Equal(expected))
		})
	})

	Describe("ServerConfiguration defaulting", func() {
		It("should default ServerConfiguration correctly", func() {
			expected := &ServerConfiguration{
				HealthProbes: &Server{
					Port: 2718,
				},
				Metrics: &Server{
					Port: 2719,
				},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(&obj.Server).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Server: ServerConfiguration{
					HealthProbes: &Server{
						Port: 3000,
					},
					Metrics: &Server{
						Port: 4000,
					},
				},
			}
			expected := obj.Server.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(&obj.Server).To(Equal(expected))
		})
	})

	Describe("BastionControllerConfiguration defaulting", func() {
		It("should default BastionControllerConfiguration correctly", func() {
			expected := &BastionControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
				MaxLifetime:     &metav1.Duration{Duration: 24 * time.Hour},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Bastion).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					Bastion: &BastionControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
						MaxLifetime:     &metav1.Duration{Duration: 48 * time.Hour},
					},
				},
			}
			expected := obj.Controllers.Bastion.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Bastion).To(Equal(expected))
		})
	})

	Describe("CertificateSigningRequestControllerConfiguration defaulting", func() {
		It("should default CertificateSigningRequestControllerConfiguration correctly", func() {
			expected := &CertificateSigningRequestControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.CertificateSigningRequest).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					CertificateSigningRequest: &CertificateSigningRequestControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.CertificateSigningRequest.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.CertificateSigningRequest).To(Equal(expected))
		})
	})

	Describe("CloudProfileControllerConfiguration defaulting", func() {
		It("should default CloudProfileControllerConfiguration correctly", func() {
			expected := &CloudProfileControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.CloudProfile).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					CloudProfile: &CloudProfileControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.CloudProfile.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.CloudProfile).To(Equal(expected))
		})
	})

	Describe("ExtensionProfileControllerConfiguration defaulting", func() {
		It("should default ExtensionProfileControllerConfiguration correctly", func() {
			expected := &ExtensionProfileControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ExtensionProfile).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ExtensionProfile: &ExtensionProfileControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.ExtensionProfile.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ExtensionProfile).To(Equal(expected))
		})
	})

	Describe("ControllerDeploymentControllerConfiguration defaulting", func() {
		It("should default ControllerDeploymentControllerConfiguration correctly", func() {
			expected := &ControllerDeploymentControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ControllerDeployment).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ControllerDeployment: &ControllerDeploymentControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.ControllerDeployment.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ControllerDeployment).To(Equal(expected))
		})
	})

	Describe("ControllerDeploymentReferenceControllerConfiguration defaulting", func() {
		It("should default ControllerDeploymentReferenceControllerConfiguration correctly", func() {
			expected := &ControllerDeploymentReferenceControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ControllerDeploymentReference).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ControllerDeploymentReference: &ControllerDeploymentReferenceControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.ControllerDeploymentReference.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ControllerDeploymentReference).To(Equal(expected))
		})
	})

	Describe("ControllerRegistrationControllerConfiguration defaulting", func() {
		It("should default ControllerRegistrationControllerConfiguration correctly", func() {
			expected := &ControllerRegistrationControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ControllerRegistration).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ControllerRegistration: &ControllerRegistrationControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.ControllerRegistration.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ControllerRegistration).To(Equal(expected))
		})
	})

	Describe("ExposureClassControllerConfiguration defaulting", func() {
		It("should default ExposureClassControllerConfiguration correctly", func() {
			expected := &ExposureClassControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ExposureClass).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ExposureClass: &ExposureClassControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.ExposureClass.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ExposureClass).To(Equal(expected))
		})
	})

	Describe("GardenletControllerConfiguration defaulting", func() {
		It("should default GardenletControllerConfiguration correctly", func() {
			expected := &GardenletControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Gardenlet).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					Gardenlet: &GardenletControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.Gardenlet.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Gardenlet).To(Equal(expected))
		})
	})

	Describe("QuotaControllerConfiguration defaulting", func() {
		It("should default QuotaControllerConfiguration correctly", func() {
			expected := &QuotaControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Quota).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					Quota: &QuotaControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.Quota.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Quota).To(Equal(expected))
		})
	})

	Describe("SecretBindingControllerConfiguration defaulting", func() {
		It("should default SecretBindingControllerConfiguration correctly", func() {
			expected := &SecretBindingControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.SecretBinding).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					SecretBinding: &SecretBindingControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.SecretBinding.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.SecretBinding).To(Equal(expected))
		})
	})

	Describe("CredentialsBindingControllerConfiguration defaulting", func() {
		It("should default CredentialsBindingControllerConfiguration correctly", func() {
			expected := &CredentialsBindingControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.CredentialsBinding).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			for i := 10; i <= 11; i++ {
				obj = &ControllerManagerConfiguration{
					Controllers: ControllerManagerControllerConfiguration{
						CredentialsBinding: &CredentialsBindingControllerConfiguration{
							ConcurrentSyncs: new(int32(i)),
						},
					},
				}
				expected := obj.Controllers.CredentialsBinding.DeepCopy()
				SetObjectDefaults_ControllerManagerConfiguration(obj)

				Expect(obj.Controllers.CredentialsBinding).To(Equal(expected))
			}
		})
	})

	Describe("SeedExtensionsCheckControllerConfiguration defaulting", func() {
		It("should default SeedExtensionsCheckControllerConfiguration correctly", func() {
			expected := &SeedExtensionsCheckControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
				SyncPeriod:      &metav1.Duration{Duration: 30 * time.Second},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.SeedExtensionsCheck).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					SeedExtensionsCheck: &SeedExtensionsCheckControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
						SyncPeriod:      &metav1.Duration{Duration: 60 * time.Second},
					},
				},
			}
			expected := obj.Controllers.SeedExtensionsCheck.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.SeedExtensionsCheck).To(Equal(expected))
		})
	})

	Describe("SeedBackupBucketsCheckControllerConfiguration defaulting", func() {
		It("should default SeedBackupBucketsCheckControllerConfiguration correctly", func() {
			expected := &SeedBackupBucketsCheckControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
				SyncPeriod:      &metav1.Duration{Duration: 30 * time.Second},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.SeedBackupBucketsCheck).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					SeedBackupBucketsCheck: &SeedBackupBucketsCheckControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
						SyncPeriod:      &metav1.Duration{Duration: 60 * time.Second},
					},
				},
			}
			expected := obj.Controllers.SeedBackupBucketsCheck.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.SeedBackupBucketsCheck).To(Equal(expected))
		})
	})

	Describe("SeedReferenceControllerConfiguration defaulting", func() {
		It("should default SeedReferenceControllerConfiguration correctly", func() {
			expected := &SeedReferenceControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.SeedReference).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					SeedReference: &SeedReferenceControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.SeedReference.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.SeedReference).To(Equal(expected))
		})
	})

	Describe("SeedReferenceAllowlistControllerConfiguration defaulting", func() {
		It("should default SeedReferenceAllowlistControllerConfiguration correctly", func() {
			expected := &SeedReferenceAllowlistControllerConfiguration{
				ConcurrentSyncs: new(DefaultSeedReferenceAllowlistControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.SeedReferenceAllowlist).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					SeedReferenceAllowlist: &SeedReferenceAllowlistControllerConfiguration{
						ConcurrentSyncs: new(int32(50)),
					},
				},
			}
			expected := &SeedReferenceAllowlistControllerConfiguration{ConcurrentSyncs: new(int32(50))}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.SeedReferenceAllowlist).To(Equal(expected))
		})
	})

	Describe("ShootHibernationControllerConfiguration defaulting", func() {
		It("should default ShootHibernationControllerConfiguration correctly", func() {
			expected := &ShootHibernationControllerConfiguration{
				ConcurrentSyncs:         new(DefaultControllerConcurrentSyncs),
				TriggerDeadlineDuration: &metav1.Duration{Duration: 2 * time.Hour},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(&obj.Controllers.ShootHibernation).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ShootHibernation: ShootHibernationControllerConfiguration{
						ConcurrentSyncs:         new(int32(10)),
						TriggerDeadlineDuration: &metav1.Duration{Duration: 3 * time.Hour},
					},
				},
			}
			expected := obj.Controllers.ShootHibernation.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(&obj.Controllers.ShootHibernation).To(Equal(expected))
		})
	})

	Describe("ShootMaintenanceControllerConfiguration defaulting", func() {
		It("should default ShootMaintenanceControllerConfiguration correctly", func() {
			expected := &ShootMaintenanceControllerConfiguration{
				ConcurrentSyncs:                  new(DefaultControllerConcurrentSyncs),
				EnableShootControlPlaneRestarter: new(true),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(&obj.Controllers.ShootMaintenance).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ShootMaintenance: ShootMaintenanceControllerConfiguration{
						ConcurrentSyncs:                  new(int32(10)),
						EnableShootControlPlaneRestarter: new(false),
					},
				},
			}
			expected := obj.Controllers.ShootMaintenance.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(&obj.Controllers.ShootMaintenance).To(Equal(expected))
		})
	})

	Describe("ShootQuotaControllerConfiguration defaulting", func() {
		It("should default ShootQuotaControllerConfiguration correctly", func() {
			expected := &ShootQuotaControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
				SyncPeriod: &metav1.Duration{
					Duration: 60 * time.Minute,
				},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootQuota).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ShootQuota: &ShootQuotaControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
						SyncPeriod: &metav1.Duration{
							Duration: 120 * time.Minute,
						},
					},
				},
			}
			expected := obj.Controllers.ShootQuota.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootQuota).To(Equal(expected))
		})
	})

	Describe("ShootReferenceControllerConfiguration defaulting", func() {
		It("should default ShootReferenceControllerConfiguration correctly", func() {
			expected := &ShootReferenceControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootReference).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ShootReference: &ShootReferenceControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.ShootReference.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootReference).To(Equal(expected))
		})
	})

	Describe("ShootConditionsControllerConfiguration defaulting", func() {
		It("should default ShootConditionsControllerConfiguration correctly", func() {
			expected := &ShootConditionsControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootConditions).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ShootConditions: &ShootConditionsControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.ShootConditions.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootConditions).To(Equal(expected))
		})
	})

	Describe("EventControllerConfiguration defaulting", func() {
		It("should default EventControllerConfiguration correctly if set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					Event: &EventControllerConfiguration{},
				},
			}
			expected := &EventControllerConfiguration{
				ConcurrentSyncs:   new(DefaultControllerConcurrentSyncs),
				TTLNonShootEvents: &metav1.Duration{Duration: 1 * time.Hour},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Event).To(Equal(expected))
		})

		It("should not default EventControllerConfiguration if not set", func() {
			var expected *EventControllerConfiguration
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Event).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					Event: &EventControllerConfiguration{
						ConcurrentSyncs:   new(int32(10)),
						TTLNonShootEvents: &metav1.Duration{Duration: 2 * time.Hour},
					},
				},
			}
			expected := obj.Controllers.Event.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.Event).To(Equal(expected))
		})
	})

	Describe("ShootStatusLabelControllerConfiguration defaulting", func() {
		It("should default ShootStatusLabelControllerConfiguration correctly", func() {
			expected := &ShootStatusLabelControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootStatusLabel).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ShootStatusLabel: &ShootStatusLabelControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.ShootStatusLabel.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootStatusLabel).To(Equal(expected))
		})
	})

	Describe("ShootMigrationControllerConfiguration defaulting", func() {
		It("should default ShootMigrationControllerConfiguration correctly", func() {
			expected := &ShootMigrationControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootMigration).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ShootMigration: &ShootMigrationControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.ShootMigration.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootMigration).To(Equal(expected))
		})
	})

	Describe("ManagedSeedSetControllerConfiguration defaulting", func() {
		It("should default ManagedSeedSetControllerConfiguration correctly if nil", func() {
			expected := &ManagedSeedSetControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
				MaxShootRetries: new(int32(3)),
				SyncPeriod: metav1.Duration{
					Duration: 30 * time.Minute,
				},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ManagedSeedSet).To(Equal(expected))
		})

		It("should default ManagedSeedSetControllerConfiguration correctly if not nil", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ManagedSeedSet: &ManagedSeedSetControllerConfiguration{
						SyncPeriod: metav1.Duration{
							Duration: 20 * time.Minute,
						},
					},
				},
			}
			expected := &ManagedSeedSetControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
				MaxShootRetries: new(int32(3)),
				SyncPeriod: metav1.Duration{
					Duration: 20 * time.Minute,
				},
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ManagedSeedSet).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ManagedSeedSet: &ManagedSeedSetControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
						MaxShootRetries: new(int32(5)),
						SyncPeriod: metav1.Duration{
							Duration: 10 * time.Minute,
						},
					},
				},
			}
			expected := obj.Controllers.ManagedSeedSet.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ManagedSeedSet).To(Equal(expected))
		})
	})

	Describe("ShootStateControllerConfiguration defaulting", func() {
		It("should default ShootStateControllerConfiguration correctly if nil", func() {
			expected := &ShootStateControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootState).To(Equal(expected))
		})

		It("should default ShootStateControllerConfiguration correctly if not nil", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ShootState: &ShootStateControllerConfiguration{},
				},
			}
			expected := &ShootStateControllerConfiguration{
				ConcurrentSyncs: new(DefaultControllerConcurrentSyncs),
			}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootState).To(Equal(expected))
		})

		It("should not default fields that are set", func() {
			obj = &ControllerManagerConfiguration{
				Controllers: ControllerManagerControllerConfiguration{
					ShootState: &ShootStateControllerConfiguration{
						ConcurrentSyncs: new(int32(10)),
					},
				},
			}
			expected := obj.Controllers.ShootState.DeepCopy()
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.ShootState).To(Equal(expected))
		})
	})

	Describe("ControllerManagerControllerConfiguration CacheSyncTimeout defaulting", func() {
		It("should default the cache sync timeout", func() {
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.CacheSyncTimeout).To(PointTo(Equal(metav1.Duration{Duration: 2 * time.Minute})))
		})

		It("should not overwrite an already set cache sync timeout", func() {
			obj.Controllers.CacheSyncTimeout = &metav1.Duration{Duration: time.Minute}
			SetObjectDefaults_ControllerManagerConfiguration(obj)

			Expect(obj.Controllers.CacheSyncTimeout).To(PointTo(Equal(metav1.Duration{Duration: time.Minute})))
		})
	})
})
