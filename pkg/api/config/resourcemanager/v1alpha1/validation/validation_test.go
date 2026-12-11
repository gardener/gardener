// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"

	. "github.com/gardener/gardener/pkg/api/config/resourcemanager/v1alpha1/validation"
	resourcemanagerconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/resourcemanager/v1alpha1"
)

var _ = Describe("Validation", func() {
	Describe("#ValidateResourceManagerConfiguration", func() {
		var conf *resourcemanagerconfigv1alpha1.ResourceManagerConfiguration

		BeforeEach(func() {
			conf = &resourcemanagerconfigv1alpha1.ResourceManagerConfiguration{
				LogLevel:  "info",
				LogFormat: "text",
				Server: resourcemanagerconfigv1alpha1.ServerConfiguration{
					HealthProbes: &resourcemanagerconfigv1alpha1.Server{
						Port: 1234,
					},
					Metrics: &resourcemanagerconfigv1alpha1.Server{
						Port: 5678,
					},
				},
				Controllers: resourcemanagerconfigv1alpha1.ResourceManagerControllerConfiguration{
					ClusterID:     new(""),
					ResourceClass: new("foo"),
					Health: resourcemanagerconfigv1alpha1.HealthControllerConfig{
						ConcurrentSyncs: new(int32(5)),
						SyncPeriod:      &metav1.Duration{Duration: time.Minute},
					},
					ManagedResource: resourcemanagerconfigv1alpha1.ManagedResourceControllerConfig{
						ConcurrentSyncs:     new(int32(5)),
						SyncPeriod:          &metav1.Duration{Duration: time.Minute},
						ManagedByLabelValue: new("foo"),
					},
				},
			}
		})

		It("should return no errors because the config is valid", func() {
			Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
		})

		Context("client connection configuration", func() {
			var (
				clientConnection *resourcemanagerconfigv1alpha1.ClientConnection
				fldPath          *field.Path
			)

			BeforeEach(func() {
				resourcemanagerconfigv1alpha1.SetObjectDefaults_ResourceManagerConfiguration(conf)
				conf.LeaderElection.ResourceNamespace = "garden"
			})

			commonTests := func() {
				It("should allow default client connection configuration", func() {
					Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
				})

				It("should return errors because some values are invalid", func() {
					clientConnection.CacheResyncPeriod = &metav1.Duration{Duration: time.Second}
					clientConnection.Burst = -1

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal(fldPath.Child("cacheResyncPeriod").String()),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal(fldPath.Child("burst").String()),
						})),
					))
				})
			}

			Context("source client connection", func() {
				BeforeEach(func() {
					clientConnection = &conf.SourceClientConnection
					fldPath = field.NewPath("sourceClientConnection")
				})

				commonTests()
			})

			Context("target client connection", func() {
				BeforeEach(func() {
					conf.TargetClientConnection = &resourcemanagerconfigv1alpha1.ClientConnection{}
					clientConnection = conf.TargetClientConnection
					fldPath = field.NewPath("targetClientConnection")
				})

				It("should allow omitting target client connection", func() {
					conf.TargetClientConnection = nil

					Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
				})

				commonTests()
			})
		})

		Context("leader election configuration", func() {
			BeforeEach(func() {
				resourcemanagerconfigv1alpha1.SetObjectDefaults_ResourceManagerConfiguration(conf)
				conf.LeaderElection.ResourceNamespace = "garden"
			})

			It("should allow not enabling leader election", func() {
				conf.LeaderElection.LeaderElect = nil

				Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
			})

			It("should allow disabling leader election", func() {
				conf.LeaderElection.LeaderElect = new(false)

				Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
			})

			It("should allow default leader election configuration with required fields", func() {
				Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
			})

			It("should reject leader election config with missing required fields", func() {
				conf.LeaderElection.ResourceNamespace = ""

				Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("leaderElection.resourceNamespace"),
					})),
				))
			})
		})

		Context("logging config", func() {
			It("should return errors because log level is not supported", func() {
				conf.LogLevel = "foo"

				Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeNotSupported),
						"Field": Equal("logLevel"),
					})),
				))
			})

			It("should return errors because log level is not supported", func() {
				conf.LogFormat = "bar"

				Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeNotSupported),
						"Field": Equal("logFormat"),
					})),
				))
			})
		})

		Context("server configuration", func() {
			It("should return errors because configuration is nil", func() {
				conf.Server.HealthProbes = nil
				conf.Server.Metrics = nil

				Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("server.healthProbes"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("server.metrics"),
					})),
				))
			})

			It("should return errors because ports are negative", func() {
				conf.Server.HealthProbes.Port = -1
				conf.Server.Metrics.Port = -2

				Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("server.healthProbes.port"),
					})),
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeInvalid),
						"Field": Equal("server.metrics.port"),
					})),
				))
			})
		})

		Context("controller configuration", func() {
			It("should return errors because cluster id is nil", func() {
				conf.Controllers.ClusterID = nil

				Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("controllers.clusterID"),
					})),
				))
			})

			It("should return errors because resource class is nil", func() {
				conf.Controllers.ResourceClass = nil

				Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
					PointTo(MatchFields(IgnoreExtras, Fields{
						"Type":  Equal(field.ErrorTypeRequired),
						"Field": Equal("controllers.resourceClass"),
					})),
				))
			})

			Context("csr approver", func() {
				It("should return errors because concurrent syncs are <= 0", func() {
					conf.Controllers.CSRApprover.Enabled = true
					conf.Controllers.CSRApprover.ConcurrentSyncs = new(int32(0))

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("controllers.csrApprover.concurrentSyncs"),
						})),
					))
				})

				It("should return errors when machine namespace is empty", func() {
					conf.Controllers.CSRApprover.Enabled = true
					conf.Controllers.CSRApprover.ConcurrentSyncs = new(int32(1))
					conf.Controllers.CSRApprover.MachineNamespace = new("")

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeRequired),
							"Field": Equal("controllers.csrApprover.machineNamespace"),
						})),
					))
				})

				It("should return succeed when machine namespace is nil", func() {
					conf.Controllers.CSRApprover.Enabled = true
					conf.Controllers.CSRApprover.ConcurrentSyncs = new(int32(1))

					Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
				})
			})

			Context("kube-apiserver endpoints", func() {
				It("should return errors when namespace and targetClientConnection are missing", func() {
					conf.Controllers.KubeAPIServerEndpoints.Enabled = true

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeRequired),
							"Field": Equal("controllers.kubeAPIServerEndpoints.namespace"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeRequired),
							"Field": Equal("targetClientConnection"),
						})),
					))
				})

				It("should return errors when namespace is not in sourceClientConnection.namespaces", func() {
					conf.SourceClientConnection.Namespaces = []string{"shoot--foo--bar"}
					conf.TargetClientConnection = &resourcemanagerconfigv1alpha1.ClientConnection{}
					conf.Controllers.KubeAPIServerEndpoints.Enabled = true
					conf.Controllers.KubeAPIServerEndpoints.Namespace = "other-ns"

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("controllers.kubeAPIServerEndpoints.namespace"),
						})),
					))
				})

				It("should succeed when targetClientConnection and namespace are properly configured", func() {
					conf.SourceClientConnection.Namespaces = []string{"shoot--foo--bar"}
					conf.TargetClientConnection = &resourcemanagerconfigv1alpha1.ClientConnection{}
					conf.Controllers.KubeAPIServerEndpoints.Enabled = true
					conf.Controllers.KubeAPIServerEndpoints.Namespace = "shoot--foo--bar"

					Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
				})
			})

			Context("garbage collector", func() {
				It("should return errors because sync period is nil", func() {
					conf.Controllers.GarbageCollector.Enabled = true

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("controllers.garbageCollector.syncPeriod"),
						})),
					))
				})

				It("should return errors because sync period is < 15s", func() {
					conf.Controllers.GarbageCollector.Enabled = true
					conf.Controllers.GarbageCollector.SyncPeriod = &metav1.Duration{Duration: time.Second}

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("controllers.garbageCollector.syncPeriod"),
						})),
					))
				})
			})

			Context("health", func() {
				It("should return errors because concurrent syncs are <= 0", func() {
					conf.Controllers.Health.ConcurrentSyncs = new(int32(0))
					conf.Controllers.Health.SyncPeriod = &metav1.Duration{Duration: time.Hour}

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("controllers.health.concurrentSyncs"),
						})),
					))
				})

				It("should return errors because sync period is nil", func() {
					conf.Controllers.Health.ConcurrentSyncs = new(int32(5))
					conf.Controllers.Health.SyncPeriod = nil

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("controllers.health.syncPeriod"),
						})),
					))
				})

				It("should return errors because sync period is < 15s", func() {
					conf.Controllers.Health.ConcurrentSyncs = new(int32(5))
					conf.Controllers.Health.SyncPeriod = &metav1.Duration{Duration: time.Second}

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("controllers.health.syncPeriod"),
						})),
					))
				})
			})

			Context("managed resources", func() {
				It("should return errors because concurrent syncs are <= 0", func() {
					conf.Controllers.ManagedResource.ConcurrentSyncs = new(int32(0))
					conf.Controllers.ManagedResource.SyncPeriod = &metav1.Duration{Duration: time.Hour}

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("controllers.managedResources.concurrentSyncs"),
						})),
					))
				})

				It("should return errors because sync period is nil", func() {
					conf.Controllers.ManagedResource.ConcurrentSyncs = new(int32(5))
					conf.Controllers.ManagedResource.SyncPeriod = nil

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("controllers.managedResources.syncPeriod"),
						})),
					))
				})

				It("should return errors because sync period is < 15s", func() {
					conf.Controllers.ManagedResource.ConcurrentSyncs = new(int32(5))
					conf.Controllers.ManagedResource.SyncPeriod = &metav1.Duration{Duration: time.Second}

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("controllers.managedResources.syncPeriod"),
						})),
					))
				})

				It("should return errors because managed by label value is nil", func() {
					conf.Controllers.ManagedResource.ManagedByLabelValue = nil

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeRequired),
							"Field": Equal("controllers.managedResources.managedByLabelValue"),
						})),
					))
				})

				It("should return errors because managed by label value is empty", func() {
					conf.Controllers.ManagedResource.ManagedByLabelValue = new("")

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeRequired),
							"Field": Equal("controllers.managedResources.managedByLabelValue"),
						})),
					))
				})
			})

			Context("node agent reconciliation delay", func() {
				BeforeEach(func() {
					conf.Controllers.NodeAgentReconciliationDelay.Enabled = true
				})

				It("should return errors because delays are <= 0", func() {
					conf.Controllers.NodeAgentReconciliationDelay.MinDelay = &metav1.Duration{Duration: -1}
					conf.Controllers.NodeAgentReconciliationDelay.MaxDelay = &metav1.Duration{Duration: -1}

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("controllers.nodeAgentReconciliationDelay.minDelay"),
							"Detail": ContainSubstring("must be non-negative"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("controllers.nodeAgentReconciliationDelay.maxDelay"),
							"Detail": ContainSubstring("must be non-negative"),
						})),
					))
				})

				It("should return an error because min delay > max delay", func() {
					conf.Controllers.NodeAgentReconciliationDelay.MinDelay = &metav1.Duration{Duration: 4}
					conf.Controllers.NodeAgentReconciliationDelay.MaxDelay = &metav1.Duration{Duration: 3}

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":   Equal(field.ErrorTypeInvalid),
							"Field":  Equal("controllers.nodeAgentReconciliationDelay.minDelay"),
							"Detail": ContainSubstring("minimum delay must not be higher than maximum delay"),
						})),
					))
				})
			})
		})

		Context("webhook configuration", func() {
			Context("pod scheduler name", func() {
				It("should return errors when scheduler name is nil", func() {
					conf.Webhooks.PodSchedulerName.Enabled = true

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeRequired),
							"Field": Equal("webhooks.podSchedulerName.schedulerName"),
						})),
					))
				})

				It("should return errors when scheduler name is empty", func() {
					conf.Webhooks.PodSchedulerName.Enabled = true
					conf.Webhooks.PodSchedulerName.SchedulerName = new("")

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeRequired),
							"Field": Equal("webhooks.podSchedulerName.schedulerName"),
						})),
					))
				})
			})

			Context("projected token mount", func() {
				It("should return errors when expiration seconds is nil", func() {
					conf.Webhooks.ProjectedTokenMount.Enabled = true

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("webhooks.projectedTokenMount.expirationSeconds"),
						})),
					))
				})

				It("should return errors when expiration seconds is lower than 600", func() {
					conf.Webhooks.ProjectedTokenMount.Enabled = true
					conf.Webhooks.ProjectedTokenMount.ExpirationSeconds = new(int64(123))

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("webhooks.projectedTokenMount.expirationSeconds"),
						})),
					))
				})
			})

			Context("high availability config", func() {
				It("should succeed with valid toleration options", func() {
					conf.Webhooks.HighAvailabilityConfig.DefaultNotReadyTolerationSeconds = new(int64(60))
					conf.Webhooks.HighAvailabilityConfig.DefaultUnreachableTolerationSeconds = new(int64(120))

					Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
				})

				It("should fail with invalid toleration options", func() {
					conf.Webhooks.HighAvailabilityConfig.DefaultNotReadyTolerationSeconds = new(int64(-1))
					conf.Webhooks.HighAvailabilityConfig.DefaultUnreachableTolerationSeconds = new(int64(-2))

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("webhooks.highAvailabilityConfig.defaultNotReadyTolerationSeconds"),
						})),
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeInvalid),
							"Field": Equal("webhooks.highAvailabilityConfig.defaultUnreachableTolerationSeconds"),
						})),
					))
				})
			})

			Context("node agent authorizer", func() {
				It("should succeed with a valid machine namespace", func() {
					conf.Webhooks.NodeAgentAuthorizer.Enabled = true
					conf.Webhooks.NodeAgentAuthorizer.MachineNamespace = new("foo-namespace")

					Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
				})

				It("should succeed when machine namespace is nil", func() {
					conf.Webhooks.NodeAgentAuthorizer.Enabled = true

					Expect(ValidateResourceManagerConfiguration(conf)).To(BeEmpty())
				})

				It("should return errors when machine namespace is empty", func() {
					conf.Webhooks.NodeAgentAuthorizer.Enabled = true
					conf.Webhooks.NodeAgentAuthorizer.MachineNamespace = new("")

					Expect(ValidateResourceManagerConfiguration(conf)).To(ConsistOf(
						PointTo(MatchFields(IgnoreExtras, Fields{
							"Type":  Equal(field.ErrorTypeRequired),
							"Field": Equal("webhooks.nodeAgentAuthorizer.machineNamespace"),
						})),
					))
				})
			})
		})
	})
})
