// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardener_test

import (
	"context"
	"fmt"
	"time"

	"github.com/Masterminds/semver/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	gomegatypes "github.com/onsi/gomega/types"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	kubernetesscheme "k8s.io/client-go/kubernetes/scheme"
	clientcmdlatest "k8s.io/client-go/tools/clientcmd/api/latest"
	clientcmdv1 "k8s.io/client-go/tools/clientcmd/api/v1"
	"k8s.io/component-base/version"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	"github.com/gardener/gardener/pkg/apis/utils/timewindow"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	. "github.com/gardener/gardener/pkg/utils/gardener"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Shoot", func() {
	DescribeTable("#RespectSyncPeriodOverwrite",
		func(respectSyncPeriodOverwrite bool, shoot *gardencorev1beta1.Shoot, match gomegatypes.GomegaMatcher) {
			Expect(RespectShootSyncPeriodOverwrite(respectSyncPeriodOverwrite, shoot)).To(match)
		},

		Entry("respect overwrite",
			true,
			&gardencorev1beta1.Shoot{},
			BeTrue()),
		Entry("don't respect overwrite",
			false,
			&gardencorev1beta1.Shoot{},
			BeFalse()),
		Entry("don't respect overwrite but garden namespace",
			false,
			&gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Namespace: v1beta1constants.GardenNamespace, Name: "foo"}},
			BeTrue()),
	)

	DescribeTable("#ShouldIgnoreShoot",
		func(respectSyncPeriodOverwrite bool, shoot *gardencorev1beta1.Shoot, match gomegatypes.GomegaMatcher) {
			Expect(ShouldIgnoreShoot(respectSyncPeriodOverwrite, shoot)).To(match)
		},

		Entry("respect overwrite with annotation",
			true,
			&gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{v1beta1constants.ShootIgnore: "true"}}},
			BeTrue()),
		Entry("respect overwrite with wrong annotation",
			true,
			&gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{v1beta1constants.ShootIgnore: "foo"}}},
			BeFalse()),
		Entry("respect overwrite with no annotation",
			true,
			&gardencorev1beta1.Shoot{},
			BeFalse()),
	)

	DescribeTable("#IsShootFailedAndUpToDate",
		func(shoot *gardencorev1beta1.Shoot, match gomegatypes.GomegaMatcher) {
			Expect(IsShootFailedAndUpToDate(shoot)).To(match)
		},

		Entry("no last operation",
			&gardencorev1beta1.Shoot{},
			BeFalse()),
		Entry("with last operation but not in failed state",
			&gardencorev1beta1.Shoot{
				Status: gardencorev1beta1.ShootStatus{
					LastOperation: &gardencorev1beta1.LastOperation{
						State: gardencorev1beta1.LastOperationStateSucceeded,
					},
				},
			},
			BeFalse()),
		Entry("with last operation in failed state but not at latest generation",
			&gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{Generation: 1},
				Status: gardencorev1beta1.ShootStatus{
					LastOperation: &gardencorev1beta1.LastOperation{
						State: gardencorev1beta1.LastOperationStateFailed,
					},
				},
			},
			BeFalse()),
		Entry("with last operation in failed state and matching generation but not latest gardener version",
			&gardencorev1beta1.Shoot{
				Status: gardencorev1beta1.ShootStatus{
					LastOperation: &gardencorev1beta1.LastOperation{
						State: gardencorev1beta1.LastOperationStateFailed,
					},
					Gardener: gardencorev1beta1.Gardener{
						Version: version.Get().GitVersion + "foo",
					},
				},
			},
			BeFalse()),
		Entry("with last operation in failed state and matching generation and latest gardener version",
			&gardencorev1beta1.Shoot{
				Status: gardencorev1beta1.ShootStatus{
					LastOperation: &gardencorev1beta1.LastOperation{
						State: gardencorev1beta1.LastOperationStateFailed,
					},
					Gardener: gardencorev1beta1.Gardener{
						Version: version.Get().GitVersion,
					},
				},
			},
			BeTrue()),
	)

	DescribeTable("#IsObservedAtLatestGenerationAndSucceeded",
		func(shoot *gardencorev1beta1.Shoot, match gomegatypes.GomegaMatcher) {
			Expect(IsObservedAtLatestGenerationAndSucceeded(shoot)).To(match)
		},

		Entry("not at observed generation",
			&gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{Generation: 1},
			},
			BeFalse()),
		Entry("last operation state not succeeded",
			&gardencorev1beta1.Shoot{
				Status: gardencorev1beta1.ShootStatus{
					LastOperation: &gardencorev1beta1.LastOperation{
						State: gardencorev1beta1.LastOperationStateError,
					},
				},
			},
			BeFalse()),
		Entry("observed at latest generation and no last operation state",
			&gardencorev1beta1.Shoot{},
			BeFalse()),
		Entry("observed at latest generation and last operation state succeeded",
			&gardencorev1beta1.Shoot{
				Status: gardencorev1beta1.ShootStatus{
					LastOperation: &gardencorev1beta1.LastOperation{
						State: gardencorev1beta1.LastOperationStateSucceeded,
					},
				},
			},
			BeTrue()),
	)

	DescribeTable("#SyncPeriodOfShoot",
		func(respectSyncPeriodOverwrite bool, defaultMinSyncPeriod time.Duration, shoot *gardencorev1beta1.Shoot, expected time.Duration) {
			Expect(SyncPeriodOfShoot(respectSyncPeriodOverwrite, defaultMinSyncPeriod, shoot)).To(Equal(expected))
		},

		Entry("don't respect overwrite",
			false,
			1*time.Second,
			&gardencorev1beta1.Shoot{},
			1*time.Second),
		Entry("respect overwrite but no overwrite",
			true,
			1*time.Second,
			&gardencorev1beta1.Shoot{},
			1*time.Second),
		Entry("respect overwrite but overwrite invalid",
			true,
			1*time.Second,
			&gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{v1beta1constants.ShootSyncPeriod: "foo"},
				},
			},
			1*time.Second),
		Entry("respect overwrite but overwrite too short",
			true,
			2*time.Second,
			&gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{v1beta1constants.ShootSyncPeriod: (1 * time.Second).String()},
				},
			},
			2*time.Second),
		Entry("respect overwrite with longer overwrite",
			true,
			2*time.Second,
			&gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{v1beta1constants.ShootSyncPeriod: (3 * time.Second).String()},
				},
			},
			3*time.Second),
	)

	Describe("#EffectiveMaintenanceTimeWindow", func() {
		It("should shorten the end of the time window by 15 minutes", func() {
			var (
				begin = timewindow.NewMaintenanceTime(0, 0, 0)
				end   = timewindow.NewMaintenanceTime(1, 0, 0)
			)

			Expect(EffectiveMaintenanceTimeWindow(timewindow.NewMaintenanceTimeWindow(begin, end))).
				To(Equal(timewindow.NewMaintenanceTimeWindow(begin, timewindow.NewMaintenanceTime(0, 45, 0))))
		})
	})

	DescribeTable("#EffectiveShootMaintenanceTimeWindow",
		func(shoot *gardencorev1beta1.Shoot, window *timewindow.MaintenanceTimeWindow) {
			Expect(EffectiveShootMaintenanceTimeWindow(shoot)).To(Equal(window))
		},

		Entry("no maintenance section",
			&gardencorev1beta1.Shoot{},
			timewindow.AlwaysTimeWindow),
		Entry("no time window",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Maintenance: &gardencorev1beta1.Maintenance{},
				},
			},
			timewindow.AlwaysTimeWindow),
		Entry("invalid time window",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Maintenance: &gardencorev1beta1.Maintenance{
						TimeWindow: &gardencorev1beta1.MaintenanceTimeWindow{},
					},
				},
			},
			timewindow.AlwaysTimeWindow),
		Entry("valid time window",
			&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Maintenance: &gardencorev1beta1.Maintenance{
						TimeWindow: &gardencorev1beta1.MaintenanceTimeWindow{
							Begin: "010000+0000",
							End:   "020000+0000",
						},
					},
				},
			},
			timewindow.NewMaintenanceTimeWindow(
				timewindow.NewMaintenanceTime(1, 0, 0),
				timewindow.NewMaintenanceTime(1, 45, 0))),
	)

	DescribeTable("#GetShootNameFromOwnerReferences",
		func(ownerRefs []metav1.OwnerReference, expectedName string) {
			obj := &gardencorev1beta1.BackupEntry{
				ObjectMeta: metav1.ObjectMeta{
					OwnerReferences: ownerRefs,
				},
			}
			name := GetShootNameFromOwnerReferences(obj)
			Expect(name).To(Equal(expectedName))
		},
		Entry("object is owned by shoot", []metav1.OwnerReference{{Kind: "Shoot", Name: "foo"}}, "foo"),
		Entry("object has no OwnerReferences", nil, ""),
		Entry("object is not owned by shoot", []metav1.OwnerReference{{Kind: "Foo", Name: "foo"}}, ""),
	)

	Describe("#NodeLabelsForWorkerPool", func() {
		var workerPool gardencorev1beta1.Worker

		BeforeEach(func() {
			workerPool = gardencorev1beta1.Worker{
				Name: "worker",
				Machine: gardencorev1beta1.Machine{
					Architecture: new("arm64"),
				},
				SystemComponents: &gardencorev1beta1.WorkerSystemComponents{
					Allow: true,
				},
			}
		})

		It("should maintain the common labels", func() {
			Expect(NodeLabelsForWorkerPool(workerPool, false, "osc-key", "test")).To(And(
				HaveKeyWithValue("node.kubernetes.io/role", "node"),
				HaveKeyWithValue("kubernetes.io/arch", "arm64"),
				HaveKeyWithValue("networking.gardener.cloud/node-local-dns-enabled", "false"),
				HaveKeyWithValue("worker.gardener.cloud/system-components", "true"),
				HaveKeyWithValue("worker.gardener.cloud/pool", "worker"),
				HaveKeyWithValue("worker.garden.sapcloud.io/group", "worker"),
				HaveKeyWithValue("worker.gardener.cloud/gardener-node-agent-secret-name", "osc-key"),
				HaveKeyWithValue("topology.kubernetes.io/region", "test"),
			))
		})

		It("should add user-specified labels", func() {
			workerPool.Labels = map[string]string{
				"test": "foo",
				"bar":  "baz",
			}
			Expect(NodeLabelsForWorkerPool(workerPool, false, "osc-key", "")).To(And(
				HaveKeyWithValue("test", "foo"),
				HaveKeyWithValue("bar", "baz"),
			))
		})

		It("should not add system components label if they are not allowed", func() {
			workerPool.SystemComponents.Allow = false
			Expect(NodeLabelsForWorkerPool(workerPool, false, "osc-key", "")).NotTo(
				HaveKey("worker.gardener.cloud/system-components"),
			)
		})

		It("should correctly handle the node-local-dns label", func() {
			Expect(NodeLabelsForWorkerPool(workerPool, false, "osc-key", "")).To(
				HaveKeyWithValue("networking.gardener.cloud/node-local-dns-enabled", "false"),
			)
			Expect(NodeLabelsForWorkerPool(workerPool, true, "osc-key", "")).To(
				HaveKeyWithValue("networking.gardener.cloud/node-local-dns-enabled", "true"),
			)
		})

		It("should correctly add the CRI labels", func() {
			workerPool.CRI = &gardencorev1beta1.CRI{
				Name: "containerd",
				ContainerRuntimes: []gardencorev1beta1.ContainerRuntime{
					{
						Type: "gvisor",
					},
					{
						Type: "kata",
					},
				},
			}
			Expect(NodeLabelsForWorkerPool(workerPool, false, "osc-key", "")).To(And(
				HaveKeyWithValue("worker.gardener.cloud/cri-name", "containerd"),
				HaveKeyWithValue("containerruntime.worker.gardener.cloud/gvisor", "true"),
				HaveKeyWithValue("containerruntime.worker.gardener.cloud/kata", "true"),
			))
		})

		It("should not add region label if it's an empty string", func() {
			Expect(NodeLabelsForWorkerPool(workerPool, false, "osc-key", "")).NotTo(
				HaveKey("topology.kubernetes.io/region"),
			)
		})

		It("should not add prefer-ipv6 label if workerPool.ControlPlane is nil", func() {
			Expect(NodeLabelsForWorkerPool(workerPool, false, "osc-key", "")).NotTo(
				HaveKey("networking.gardener.cloud/prefer-ipv6"),
			)
		})
	})

	Describe("#ContainerRuntimeLabelsForWorkerPools", func() {
		It("should return an empty map when no workers are provided", func() {
			Expect(ContainerRuntimeLabelsForWorkerPools()).To(BeEmpty())
		})

		It("should return an empty map when workers have nil CRI or no container runtimes", func() {
			workers := []gardencorev1beta1.Worker{
				{Name: "worker-1"},
				{Name: "worker-2", CRI: &gardencorev1beta1.CRI{Name: "containerd"}},
			}
			Expect(ContainerRuntimeLabelsForWorkerPools(workers...)).To(BeEmpty())
		})

		It("should return the correct container runtime labels across multiple workers", func() {
			workers := []gardencorev1beta1.Worker{
				{
					Name: "worker-1",
					CRI: &gardencorev1beta1.CRI{
						Name: "containerd",
						ContainerRuntimes: []gardencorev1beta1.ContainerRuntime{
							{Type: "kata"},
							{Type: "gvisor"},
						},
					},
				},
				{
					Name: "worker-2",
					CRI: &gardencorev1beta1.CRI{
						Name: "containerd",
						ContainerRuntimes: []gardencorev1beta1.ContainerRuntime{
							{Type: "gvisor"},
						},
					},
				},
			}
			Expect(ContainerRuntimeLabelsForWorkerPools(workers...)).To(Equal(map[string]string{
				"containerruntime.worker.gardener.cloud/kata":   "true",
				"containerruntime.worker.gardener.cloud/gvisor": "true",
			}))
		})
	})

	Describe("#OperatingSystemConfigLabelsForWorkerPool", func() {
		var workerPool gardencorev1beta1.Worker

		BeforeEach(func() {
			workerPool = gardencorev1beta1.Worker{
				Name: "worker",
			}
		})

		It("should return the base labels when CRI is nil", func() {
			Expect(OperatingSystemConfigLabelsForWorkerPool(workerPool)).To(Equal(map[string]string{
				"worker.gardener.cloud/pool":                                         "worker",
				"provider.extensions.gardener.cloud/mutated-by-controlplane-webhook": "true",
			}))
		})

		It("should return the base labels when CRI has no container runtimes", func() {
			workerPool.CRI = &gardencorev1beta1.CRI{
				Name: "containerd",
			}
			Expect(OperatingSystemConfigLabelsForWorkerPool(workerPool)).To(Equal(map[string]string{
				"worker.gardener.cloud/pool":                                         "worker",
				"provider.extensions.gardener.cloud/mutated-by-controlplane-webhook": "true",
			}))
		})

		It("should correctly add the container runtime labels", func() {
			workerPool.CRI = &gardencorev1beta1.CRI{
				Name: "containerd",
				ContainerRuntimes: []gardencorev1beta1.ContainerRuntime{
					{
						Type: "gvisor",
					},
					{
						Type: "kata",
					},
				},
			}
			Expect(OperatingSystemConfigLabelsForWorkerPool(workerPool)).To(Equal(map[string]string{
				"worker.gardener.cloud/pool":                                         "worker",
				"provider.extensions.gardener.cloud/mutated-by-controlplane-webhook": "true",
				"containerruntime.worker.gardener.cloud/gvisor":                      "true",
				"containerruntime.worker.gardener.cloud/kata":                        "true",
			}))
		})
	})

	Describe("#GetShootProjectSecretSuffixes", func() {
		It("should return the expected list", func() {
			Expect(GetShootProjectSecretSuffixes()).To(ConsistOf("ca-cluster", "ssh-keypair", "ssh-keypair.old", "monitoring"))
		})
	})

	Describe("#GetShootProjectInternalSecretSuffixes", func() {
		It("should return the expected list", func() {
			Expect(GetShootProjectInternalSecretSuffixes()).To(ConsistOf("ca-client"))
		})
	})

	Describe("#ComputeShootProjectResourceName", func() {
		It("should compute the expected name", func() {
			Expect(ComputeShootProjectResourceName("foo", "bar")).To(Equal("foo.bar"))
		})
	})

	DescribeTable("#IsShootProjectSecret",
		func(name, expectedShootName string, expectedOK bool) {
			shootName, ok := IsShootProjectSecret(name)
			Expect(shootName).To(Equal(expectedShootName))
			Expect(ok).To(Equal(expectedOK))
		},
		Entry("no suffix", "foo", "", false),
		Entry("unrelated suffix", "foo.bar", "", false),
		Entry("wrong suffix delimiter", "foo:monitoring", "", false),
		Entry("ca-cluster suffix", "baz.ca-cluster", "baz", true),
		Entry("ssh-keypair suffix", "bar.ssh-keypair", "bar", true),
		Entry("ssh-keypair.old suffix", "bar.ssh-keypair.old", "bar", true),
		Entry("monitoring suffix", "baz.monitoring", "baz", true),
	)

	DescribeTable("#IsShootProjectInternalSecret",
		func(name, expectedShootName string, expectedOK bool) {
			shootName, ok := IsShootProjectInternalSecret(name)
			Expect(shootName).To(Equal(expectedShootName))
			Expect(ok).To(Equal(expectedOK))
		},
		Entry("no suffix", "foo", "", false),
		Entry("unrelated suffix", "foo.bar", "", false),
		Entry("wrong suffix delimiter", "foo:kubeconfig", "", false),
		Entry("ca-client suffix", "baz.ca-client", "baz", true),
	)

	DescribeTable("#ComputeManagedShootIssuerSecretName",
		func(projectName string, shootUID types.UID, expectedName string) {
			Expect(ComputeManagedShootIssuerSecretName(projectName, shootUID)).To(Equal(expectedName))
		},
		Entry("test one", "foo", types.UID("123"), "foo--123"),
		Entry("test two", "bar", types.UID("4-5"), "bar--4-5"),
	)

	DescribeTable("#ComputeManagedServiceAccountIssuerURL",
		func(hostname, projectName, shootUID, expected string) {
			Expect(ComputeManagedServiceAccountIssuerURL(hostname, projectName, shootUID)).To(Equal(expected))
		},
		Entry("standard inputs", "discovery.example.com", "my-project", "abc-123", "https://discovery.example.com/projects/my-project/shoots/abc-123/issuer"),
		Entry("custom domain", "custom.issuer.io", "garden-prod", "uid-456", "https://custom.issuer.io/projects/garden-prod/shoots/uid-456/issuer"),
	)

	DescribeTable("#IsShootProjectConfigMap",
		func(name, expectedShootName string, expectedOK bool) {
			shootName, ok := IsShootProjectConfigMap(name)
			Expect(shootName).To(Equal(expectedShootName))
			Expect(ok).To(Equal(expectedOK))
		},
		Entry("no suffix", "foo", "", false),
		Entry("unrelated suffix", "foo.bar", "", false),
		Entry("wrong suffix delimiter", "foo:kubeconfig", "", false),
		Entry("ca-cluster suffix", "baz.ca-cluster", "baz", true),
		Entry("ca-kubelet suffix", "baz.ca-kubelet", "baz", true),
	)

	Describe("#NewShootAccessSecret", func() {
		var (
			name      = "name"
			namespace = "namespace"
		)

		DescribeTable("default name/namespace",
			func(prefix string) {
				Expect(NewShootAccessSecret(prefix+name, namespace)).To(Equal(&AccessSecret{
					Secret:             &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "shoot-access-" + name, Namespace: namespace}},
					ServiceAccountName: name,
					Class:              "shoot",
				}))
			},

			Entry("no prefix", ""),
			Entry("prefix", "shoot-access-"),
		)

		It("should override the name and namespace", func() {
			Expect(NewShootAccessSecret(name, namespace).
				WithNameOverride("other-name").
				WithNamespaceOverride("other-namespace"),
			).To(Equal(&AccessSecret{
				Secret:             &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "other-name", Namespace: "other-namespace"}},
				ServiceAccountName: name,
				Class:              "shoot",
			}))
		})
	})

	Describe("AccessSecret", func() {
		var (
			ctx                     = context.TODO()
			fakeClient              client.Client
			accessSecret            *AccessSecret
			serviceAccountName      = "serviceaccount"
			tokenExpirationDuration = "1234h"
		)

		BeforeEach(func() {
			fakeClient = fakeclient.NewClientBuilder().WithScheme(kubernetesscheme.Scheme).Build()
			accessSecret = &AccessSecret{
				Secret: &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "access-secret",
						Namespace: "namespace",
					},
				},
				ServiceAccountName: serviceAccountName,
				Class:              "foo",
			}
		})

		Describe("#Reconcile", func() {
			validate := func() {
				Expect(accessSecret.Reconcile(ctx, fakeClient)).To(Succeed())

				Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(accessSecret.Secret), accessSecret.Secret)).To(Succeed())
				Expect(accessSecret.Secret.Type).To(Equal(corev1.SecretTypeOpaque))
				Expect(accessSecret.Secret.Labels).To(And(
					HaveKeyWithValue("resources.gardener.cloud/purpose", "token-requestor"),
					HaveKeyWithValue("resources.gardener.cloud/class", accessSecret.Class),
				))
				Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", serviceAccountName))
			}

			Context("create", func() {
				BeforeEach(func() {
					Expect(fakeClient.Get(ctx, client.ObjectKeyFromObject(accessSecret.Secret), accessSecret.Secret)).To(BeNotFoundError())
				})

				It("should work w/o settings", func() {
					validate()
					Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("serviceaccount.resources.gardener.cloud/namespace", "kube-system"))
				})

				It("should work w/ token expiration duration", func() {
					accessSecret.WithTokenExpirationDuration(tokenExpirationDuration)
					validate()
					Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("serviceaccount.resources.gardener.cloud/token-expiration-duration", tokenExpirationDuration))
				})

				It("should work w/ kubeconfig", func() {
					kubeconfig := &clientcmdv1.Config{}
					kubeconfigRaw, err := runtime.Encode(clientcmdlatest.Codec, kubeconfig)
					Expect(err).NotTo(HaveOccurred())

					accessSecret.WithKubeconfig(kubeconfig)
					validate()
					Expect(accessSecret.Secret.Data).To(HaveKeyWithValue("kubeconfig", kubeconfigRaw))
				})

				It("should work w/ target secret", func() {
					targetSecretName, targetSecretNamespace := "tname", "tnamespace"

					accessSecret.WithTargetSecret(targetSecretName, targetSecretNamespace)
					validate()
					Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("token-requestor.resources.gardener.cloud/target-secret-name", targetSecretName))
					Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("token-requestor.resources.gardener.cloud/target-secret-namespace", targetSecretNamespace))
				})

				It("should work w/ service account labels", func() {
					accessSecret.WithServiceAccountLabels(map[string]string{"foo": "bar"})
					validate()
					Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("serviceaccount.resources.gardener.cloud/labels", `{"foo":"bar"}`))
				})

				It("should set ServiceAccount namespace from WithServiceAccountNamespace for garden class", func() {
					accessSecret.WithServiceAccountNamespace("garden-my-project")
					validate()
					Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("serviceaccount.resources.gardener.cloud/namespace", "garden-my-project"))
				})
			})

			Context("update", func() {
				BeforeEach(func() {
					accessSecret.Secret.Type = corev1.SecretTypeServiceAccountToken
					accessSecret.Secret.Annotations = map[string]string{"foo": "bar"}
					accessSecret.Secret.Labels = map[string]string{"bar": "foo"}
					Expect(fakeClient.Create(ctx, accessSecret.Secret)).To(Succeed())
				})

				AfterEach(func() {
					Expect(accessSecret.Secret.Labels).To(HaveKeyWithValue("bar", "foo"))
					Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("foo", "bar"))
				})

				It("should work w/o settings", func() {
					validate()
				})

				It("should work w/ token expiration duration", func() {
					accessSecret.WithTokenExpirationDuration(tokenExpirationDuration)
					validate()
					Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("serviceaccount.resources.gardener.cloud/token-expiration-duration", tokenExpirationDuration))
				})

				It("should work w/ kubeconfig", func() {
					existingAuthInfos := []clientcmdv1.NamedAuthInfo{{AuthInfo: clientcmdv1.AuthInfo{Token: "some-token"}}}

					existingKubeconfig := &clientcmdv1.Config{AuthInfos: existingAuthInfos}
					existingKubeconfigRaw, err := runtime.Encode(clientcmdlatest.Codec, existingKubeconfig)
					Expect(err).NotTo(HaveOccurred())

					accessSecret.Secret.Data = map[string][]byte{"kubeconfig": existingKubeconfigRaw}
					Expect(fakeClient.Update(ctx, accessSecret.Secret)).To(Succeed())

					newKubeconfig := existingKubeconfig.DeepCopy()
					newKubeconfig.AuthInfos = nil
					accessSecret.WithKubeconfig(newKubeconfig)

					expectedKubeconfig := newKubeconfig.DeepCopy()
					expectedKubeconfig.AuthInfos = existingAuthInfos
					expectedKubeconfigRaw, err := runtime.Encode(clientcmdlatest.Codec, expectedKubeconfig)
					Expect(err).NotTo(HaveOccurred())

					validate()
					Expect(accessSecret.Secret.Data).To(HaveKeyWithValue("kubeconfig", expectedKubeconfigRaw))
				})

				It("should delete the kubeconfig key", func() {
					accessSecret.Secret.Data = map[string][]byte{"kubeconfig": []byte("foo")}
					Expect(fakeClient.Update(ctx, accessSecret.Secret)).To(Succeed())

					validate()
					Expect(accessSecret.Secret.Data).NotTo(HaveKey("kubeconfig"))
				})

				It("should delete the token key", func() {
					accessSecret.Secret.Data = map[string][]byte{"token": []byte("foo")}
					Expect(fakeClient.Update(ctx, accessSecret.Secret)).To(Succeed())

					accessSecret.WithKubeconfig(&clientcmdv1.Config{})

					validate()
					Expect(accessSecret.Secret.Data).NotTo(HaveKey("token"))
				})

				It("should work w/ target secret", func() {
					targetSecretName, targetSecretNamespace := "tname", "tnamespace"

					accessSecret.WithTargetSecret(targetSecretName, targetSecretNamespace)
					validate()
					Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("token-requestor.resources.gardener.cloud/target-secret-name", targetSecretName))
					Expect(accessSecret.Secret.Annotations).To(HaveKeyWithValue("token-requestor.resources.gardener.cloud/target-secret-namespace", targetSecretNamespace))
				})
			})
		})
	})

	Describe("#InjectGenericKubeconfig", func() {
		var (
			genericTokenKubeconfigSecretName = "generic-token-kubeconfig-12345"
			tokenSecretName                  = "tokensecret"
			containerName1                   = "container1"
			containerName2                   = "container2"

			deployment *appsv1.Deployment
			podSpec    *corev1.PodSpec
		)

		BeforeEach(func() {
			deployment = &appsv1.Deployment{
				Spec: appsv1.DeploymentSpec{
					Template: corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{
								{Name: containerName1},
								{Name: containerName2},
							},
						},
					},
				},
			}

			podSpec = &deployment.Spec.Template.Spec
		})

		It("should do nothing because object is not handled", func() {
			Expect(InjectGenericKubeconfig(&corev1.Service{}, genericTokenKubeconfigSecretName, tokenSecretName)).To(MatchError(ContainSubstring("unhandled object type")))
		})

		It("should inject the generic kubeconfig into the specified container", func() {
			Expect(InjectGenericKubeconfig(deployment, genericTokenKubeconfigSecretName, tokenSecretName, containerName1)).To(Succeed())

			Expect(podSpec.Volumes).To(ContainElement(corev1.Volume{
				Name: "kubeconfig",
				VolumeSource: corev1.VolumeSource{
					Projected: &corev1.ProjectedVolumeSource{
						DefaultMode: new(int32(420)),
						Sources: []corev1.VolumeProjection{
							{
								Secret: &corev1.SecretProjection{
									LocalObjectReference: corev1.LocalObjectReference{
										Name: genericTokenKubeconfigSecretName,
									},
									Items: []corev1.KeyToPath{{
										Key:  "kubeconfig",
										Path: "kubeconfig",
									}},
									Optional: new(false),
								},
							},
							{
								Secret: &corev1.SecretProjection{
									LocalObjectReference: corev1.LocalObjectReference{
										Name: tokenSecretName,
									},
									Items: []corev1.KeyToPath{{
										Key:  "token",
										Path: "token",
									}},
									Optional: new(false),
								},
							},
						},
					},
				},
			}))

			Expect(podSpec.Containers[0].VolumeMounts).To(ContainElement(corev1.VolumeMount{
				Name:      "kubeconfig",
				MountPath: "/var/run/secrets/gardener.cloud/shoot/generic-kubeconfig",
				ReadOnly:  true,
			}))

			Expect(podSpec.Containers[1].VolumeMounts).To(BeEmpty())
		})
	})

	Describe("#GenerateGenericKubeconfigVolume", func() {
		var (
			genericTokenKubeconfigSecretName = "generic-token-kubeconfig-12345"
			volumeName                       = "kubeconfig"
			accessSecretName                 = "shoot-access-secret"

			volume = corev1.Volume{
				Name: volumeName,
				VolumeSource: corev1.VolumeSource{
					Projected: &corev1.ProjectedVolumeSource{
						DefaultMode: new(int32(420)),
						Sources: []corev1.VolumeProjection{
							{
								Secret: &corev1.SecretProjection{
									LocalObjectReference: corev1.LocalObjectReference{
										Name: genericTokenKubeconfigSecretName,
									},
									Items: []corev1.KeyToPath{{
										Key:  "kubeconfig",
										Path: "kubeconfig",
									}},
									Optional: new(false),
								},
							},
							{
								Secret: &corev1.SecretProjection{
									LocalObjectReference: corev1.LocalObjectReference{
										Name: accessSecretName,
									},
									Items: []corev1.KeyToPath{{
										Key:  "token",
										Path: "token",
									}},
									Optional: new(false),
								},
							},
						},
					},
				},
			}
		)

		It("should return the expected Volume", func() {
			Expect(GenerateGenericKubeconfigVolume(genericTokenKubeconfigSecretName, accessSecretName, volumeName)).To(Equal(volume))
		})
	})

	Describe("#GenerateGenericKubeconfigVolumeMount", func() {
		var (
			volumeName = "kubeconfig"
			mountPath  = "/some/path"

			volumeMount = corev1.VolumeMount{
				Name:      volumeName,
				MountPath: mountPath,
				ReadOnly:  true,
			}
		)

		It("should return the expected VolumeMount", func() {
			Expect(GenerateGenericKubeconfigVolumeMount(volumeName, mountPath)).To(Equal(volumeMount))
		})
	})

	Describe("#GetShootSeedNames", func() {
		It("returns nil for other objects than Shoot", func() {
			specSeedName, statusSeedName := GetShootSeedNames(&corev1.Secret{})
			Expect(specSeedName).To(BeNil())
			Expect(statusSeedName).To(BeNil())
		})

		It("returns the correct seed names of a Shoot", func() {
			specSeedName, statusSeedName := GetShootSeedNames(&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					SeedName: new("spec"),
				},
				Status: gardencorev1beta1.ShootStatus{
					SeedName: new("status"),
				},
			})
			Expect(specSeedName).To(Equal(new("spec")))
			Expect(statusSeedName).To(Equal(new("status")))
		})
	})

	Describe("#GetShootSeedNames", func() {
		It("returns nil for other objects than Shoot", func() {
			specSeedName, statusSeedName := GetShootSeedNames(&corev1.Secret{})
			Expect(specSeedName).To(BeNil())
			Expect(statusSeedName).To(BeNil())
		})

		It("returns the correct seed names of a Shoot", func() {
			specSeedName, statusSeedName := GetShootSeedNames(&gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					SeedName: new("spec"),
				},
				Status: gardencorev1beta1.ShootStatus{
					SeedName: new("status"),
				},
			})
			Expect(specSeedName).To(Equal(new("spec")))
			Expect(statusSeedName).To(Equal(new("status")))
		})
	})

	Describe("#ExtractSystemComponentsTolerations", func() {
		It("should return no tolerations when workers are 'nil'", func() {
			Expect(ExtractSystemComponentsTolerations(nil)).To(BeEmpty())
		})

		It("should return no tolerations when workers are empty", func() {
			Expect(ExtractSystemComponentsTolerations([]gardencorev1beta1.Worker{})).To(BeEmpty())
		})

		It("should return no tolerations when no taints are defined for system worker group", func() {
			Expect(ExtractSystemComponentsTolerations([]gardencorev1beta1.Worker{
				{
					SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true},
				},
				{
					SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: false},
					Taints: []corev1.Taint{
						{
							Key:    "someKey",
							Value:  "someValue",
							Effect: corev1.TaintEffectNoSchedule,
						},
					},
				},
			})).To(BeEmpty())
		})

		It("should return the control plane toleration when the pool is a control plane pool", func() {
			Expect(ExtractSystemComponentsTolerations([]gardencorev1beta1.Worker{
				{
					ControlPlane: &gardencorev1beta1.WorkerControlPlane{},
				},
			})).To(HaveExactElements(
				corev1.Toleration{
					Key:      "node-role.kubernetes.io/control-plane",
					Operator: corev1.TolerationOpExists,
				},
			))
		})

		It("should return tolerations in order", func() {
			Expect(ExtractSystemComponentsTolerations([]gardencorev1beta1.Worker{
				{
					SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true},
					Taints: []corev1.Taint{
						{
							Key:    "b",
							Value:  "someValue",
							Effect: corev1.TaintEffectNoExecute,
						},
					},
				},
				{
					SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true},
					Taints: []corev1.Taint{
						{
							Key:    "a",
							Value:  "someValue",
							Effect: corev1.TaintEffectNoSchedule,
						},
					},
				},
				{
					SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true},
					Taints: []corev1.Taint{
						{
							Key:    "c",
							Value:  "someValue",
							Effect: corev1.TaintEffectNoSchedule,
						},
					},
				},
			})).To(HaveExactElements(
				corev1.Toleration{
					Key:      "a",
					Operator: corev1.TolerationOpEqual,
					Value:    "someValue",
					Effect:   corev1.TaintEffectNoSchedule,
				},
				corev1.Toleration{
					Key:      "b",
					Operator: corev1.TolerationOpEqual,
					Value:    "someValue",
					Effect:   corev1.TaintEffectNoExecute,
				},
				corev1.Toleration{
					Key:      "c",
					Operator: corev1.TolerationOpEqual,
					Value:    "someValue",
					Effect:   corev1.TaintEffectNoSchedule,
				},
			))
		})

		It("should return tolerations when taints are defined for system worker group", func() {
			Expect(ExtractSystemComponentsTolerations([]gardencorev1beta1.Worker{
				{
					SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true},
					Taints: []corev1.Taint{
						{
							Key:    "someKey",
							Value:  "someValue",
							Effect: corev1.TaintEffectNoExecute,
						},
					},
				},
				{
					SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: false},
					Taints: []corev1.Taint{
						{
							Key:    "someKey",
							Value:  "someValue",
							Effect: corev1.TaintEffectNoSchedule,
						},
					},
				},
			})).To(ConsistOf(corev1.Toleration{
				Key:      "someKey",
				Operator: corev1.TolerationOpEqual,
				Value:    "someValue",
				Effect:   corev1.TaintEffectNoExecute,
			}))
		})

		It("should return tolerations when taints are defined multiple times for system worker group", func() {
			Expect(ExtractSystemComponentsTolerations([]gardencorev1beta1.Worker{
				{
					SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true},
					Taints: []corev1.Taint{
						{
							Key:    "someKey",
							Value:  "someValue",
							Effect: corev1.TaintEffectNoExecute,
						},
					},
				},
				{
					SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true},
					Taints: []corev1.Taint{
						{
							Key:    "someKey",
							Value:  "someValue",
							Effect: corev1.TaintEffectNoSchedule,
						},
					},
				},
				{
					SystemComponents: &gardencorev1beta1.WorkerSystemComponents{Allow: true},
					Taints: []corev1.Taint{
						{
							Key:    "someKey",
							Value:  "someValue",
							Effect: corev1.TaintEffectNoSchedule,
						},
					},
				},
			})).To(ConsistOf(
				corev1.Toleration{
					Key:      "someKey",
					Operator: corev1.TolerationOpEqual,
					Value:    "someValue",
					Effect:   corev1.TaintEffectNoExecute,
				},
				corev1.Toleration{
					Key:      "someKey",
					Operator: corev1.TolerationOpEqual,
					Value:    "someValue",
					Effect:   corev1.TaintEffectNoSchedule,
				},
			))
		})
	})

	DescribeTable("#ConstructInternalClusterDomain",
		func(shootName, shootProject, internalDomain, expected string) {
			Expect(ConstructInternalClusterDomain(shootName, shootProject, &Domain{Domain: internalDomain})).To(HaveValue(Equal(expected)))
		},

		Entry("with internal domain key", "foo", "bar", "internal.example.com", "foo.bar.internal.example.com"),
		Entry("without internal domain key", "foo", "bar", "example.com", "foo.bar.internal.example.com"),
	)

	Describe("#ConstructExternalClusterDomain", func() {
		It("should return nil", func() {
			Expect(ConstructExternalClusterDomain(&gardencorev1beta1.Shoot{})).To(BeNil())
		})

		It("should return the constructed domain", func() {
			var (
				domain = "foo.bar.com"
				shoot  = &gardencorev1beta1.Shoot{
					Spec: gardencorev1beta1.ShootSpec{
						DNS: &gardencorev1beta1.DNS{
							Domain: &domain,
						},
					},
				}
			)

			Expect(ConstructExternalClusterDomain(shoot)).To(Equal(&domain))
		})
	})

	Describe("#GetSelfHostedShootInternalAPIServerDomain", func() {
		It("should return the internal API server domain", func() {
			Expect(GetSelfHostedShootInternalAPIServerDomain("foo.bar.com")).To(Equal("api.internal.foo.bar.com"))
		})
	})

	Describe("#SelfHostedShootHasInternalAPIServerDomain", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					CredentialsBindingName: new("credentials"),
					DNS:                    &gardencorev1beta1.DNS{Domain: new("foo.bar.com")},
					Provider: gardencorev1beta1.Provider{
						Workers: []gardencorev1beta1.Worker{{
							Name: "control-plane",
							ControlPlane: &gardencorev1beta1.WorkerControlPlane{
								Exposure: &gardencorev1beta1.Exposure{DNS: &gardencorev1beta1.DNSExposure{}},
							},
						}},
					},
				},
			}
		})

		It("should return true for self-hosted shoots with managed infrastructure and DNS exposure", func() {
			Expect(SelfHostedShootHasInternalAPIServerDomain(shoot)).To(BeTrue())
		})

		It("should return true for self-hosted shoots with managed infrastructure and extension exposure", func() {
			shoot.Spec.Provider.Workers[0].ControlPlane.Exposure = &gardencorev1beta1.Exposure{Extension: &gardencorev1beta1.ExtensionExposure{}}
			Expect(SelfHostedShootHasInternalAPIServerDomain(shoot)).To(BeTrue())
		})

		It("should return false for shoots that are not self-hosted", func() {
			shoot.Spec.Provider.Workers[0].ControlPlane = nil
			Expect(SelfHostedShootHasInternalAPIServerDomain(shoot)).To(BeFalse())
		})

		It("should return false for self-hosted shoots with unmanaged infrastructure", func() {
			shoot.Spec.CredentialsBindingName = nil
			Expect(SelfHostedShootHasInternalAPIServerDomain(shoot)).To(BeFalse())
		})

		It("should return false for self-hosted shoots without control plane exposure", func() {
			shoot.Spec.Provider.Workers[0].ControlPlane.Exposure = nil
			Expect(SelfHostedShootHasInternalAPIServerDomain(shoot)).To(BeFalse())
		})

		It("should return false for self-hosted shoots without DNS domain", func() {
			shoot.Spec.DNS = nil
			Expect(SelfHostedShootHasInternalAPIServerDomain(shoot)).To(BeFalse())
		})
	})

	var (
		defaultDomainProvider   = "default-domain-provider"
		defaultDomainSecretData = map[string][]byte{"default": []byte("domain")}
		defaultDomain           = &Domain{
			Domain:   "bar.com",
			Provider: defaultDomainProvider,
			Credentials: &corev1.Secret{
				Data: defaultDomainSecretData,
			},
		}
	)

	Describe("#ConstructExternalDomain", func() {
		var (
			ctx       context.Context
			namespace = "default"
			provider  = "my-dns-provider"
			domain    = "foo.bar.com"

			fakeClient client.Client
		)

		BeforeEach(func() {
			ctx = context.Background()
			fakeClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).Build()
		})

		It("returns nil because no external domain is used", func() {
			var (
				shoot = &gardencorev1beta1.Shoot{}
			)

			externalDomain, err := ConstructExternalDomain(ctx, fakeClient, shoot, nil, nil)

			Expect(err).NotTo(HaveOccurred())
			Expect(externalDomain).To(BeNil())
		})

		It("returns the referenced secret", func() {
			var (
				dnsSecretName = "my-secret"
				dnsSecretData = map[string][]byte{"foo": []byte("bar")}

				shoot = &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: namespace,
					},
					Spec: gardencorev1beta1.ShootSpec{
						DNS: &gardencorev1beta1.DNS{
							Domain: &domain,
							Providers: []gardencorev1beta1.DNSProvider{
								{
									Type: &provider,
									CredentialsRef: &autoscalingv1.CrossVersionObjectReference{
										APIVersion: "v1",
										Kind:       "Secret",
										Name:       dnsSecretName,
									},
									Primary: new(true),
								},
							},
						},
					},
				}
			)
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: dnsSecretName, Namespace: namespace},
				Data:       dnsSecretData,
			}
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			externalDomain, err := ConstructExternalDomain(ctx, fakeClient, shoot, nil, nil)

			Expect(err).NotTo(HaveOccurred())
			Expect(externalDomain).To(Equal(&Domain{
				Domain:      domain,
				Provider:    provider,
				Credentials: secret,
			}))
		})

		It("returns the unmanaged external domain for self-hosted shoots", func(ctx SpecContext) {
			shoot := &gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: namespace,
				},
				Spec: gardencorev1beta1.ShootSpec{
					DNS: &gardencorev1beta1.DNS{
						Domain: &domain,
					},
					Provider: gardencorev1beta1.Provider{
						Workers: []gardencorev1beta1.Worker{{
							ControlPlane: &gardencorev1beta1.WorkerControlPlane{},
						}},
					},
				},
			}

			Expect(ConstructExternalDomain(ctx, fakeClient, shoot, nil, nil)).To(Equal(&Domain{
				Domain:   domain,
				Provider: "unmanaged",
			}))
		})

		It("returns the primary provider's domain for self-hosted shoots w/o managed infrastructure but with control plane exposure", func(ctx SpecContext) {
			dnsSecretName := "my-secret"
			shoot := &gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: namespace,
				},
				Spec: gardencorev1beta1.ShootSpec{
					DNS: &gardencorev1beta1.DNS{
						Domain: &domain,
						Providers: []gardencorev1beta1.DNSProvider{{
							Type: &provider,
							CredentialsRef: &autoscalingv1.CrossVersionObjectReference{
								APIVersion: "v1",
								Kind:       "Secret",
								Name:       dnsSecretName,
							},
							Primary: new(true),
						}},
					},
					Provider: gardencorev1beta1.Provider{
						Workers: []gardencorev1beta1.Worker{{
							ControlPlane: &gardencorev1beta1.WorkerControlPlane{
								Exposure: &gardencorev1beta1.Exposure{DNS: &gardencorev1beta1.DNSExposure{}},
							},
						}},
					},
				},
			}
			secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: dnsSecretName, Namespace: namespace}}
			Expect(fakeClient.Create(ctx, secret)).To(Succeed())

			Expect(ConstructExternalDomain(ctx, fakeClient, shoot, nil, nil)).To(Equal(&Domain{
				Domain:      domain,
				Provider:    provider,
				Credentials: secret,
			}))
		})

		It("returns the default domain secret", func() {
			var (
				shoot = &gardencorev1beta1.Shoot{
					Spec: gardencorev1beta1.ShootSpec{
						DNS: &gardencorev1beta1.DNS{
							Domain: &domain,
							Providers: []gardencorev1beta1.DNSProvider{
								{
									Type: &provider,
								},
							},
						},
					},
				}
			)

			externalDomain, err := ConstructExternalDomain(ctx, fakeClient, shoot, nil, []*Domain{defaultDomain})

			Expect(err).NotTo(HaveOccurred())
			Expect(externalDomain).To(Equal(&Domain{
				Domain:   domain,
				Provider: defaultDomainProvider,
				Credentials: &corev1.Secret{
					Data: defaultDomainSecretData,
				},
			}))
		})

		It("returns the shoot secret", func() {
			var (
				shootSecretData = map[string][]byte{"foo": []byte("bar")}
				shootSecret     = &corev1.Secret{Data: shootSecretData}
				shoot           = &gardencorev1beta1.Shoot{
					Spec: gardencorev1beta1.ShootSpec{
						DNS: &gardencorev1beta1.DNS{
							Domain: &domain,
							Providers: []gardencorev1beta1.DNSProvider{
								{
									Type:    &provider,
									Primary: new(true),
								},
							},
						},
					},
				}
			)

			externalDomain, err := ConstructExternalDomain(ctx, fakeClient, shoot, shootSecret, nil)

			Expect(err).NotTo(HaveOccurred())
			Expect(externalDomain).To(Equal(&Domain{
				Domain:   domain,
				Provider: provider,
				Credentials: &corev1.Secret{
					Data: shootSecretData,
				},
			}))
		})

		It("should allow dns credentials of type WorkloadIdentity", func() {
			var (
				workloadIdentityName = "workload-identity-1"
				shoot                = &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: namespace,
					},
					Spec: gardencorev1beta1.ShootSpec{
						DNS: &gardencorev1beta1.DNS{
							Domain: &domain,
							Providers: []gardencorev1beta1.DNSProvider{{
								Type:    &provider,
								Primary: new(true),
								CredentialsRef: &autoscalingv1.CrossVersionObjectReference{
									APIVersion: "security.gardener.cloud/v1alpha1",
									Kind:       "WorkloadIdentity",
									Name:       workloadIdentityName,
								},
							}},
						},
					},
				}
				workloadIdentity = &securityv1alpha1.WorkloadIdentity{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: namespace,
						Name:      workloadIdentityName,
					},
				}
			)

			Expect(fakeClient.Create(ctx, workloadIdentity)).To(Succeed())

			externalDomain, err := ConstructExternalDomain(ctx, fakeClient, shoot, nil, nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(externalDomain).To(Equal(&Domain{
				Domain:      domain,
				Provider:    provider,
				Credentials: workloadIdentity,
			}))
		})

		It("should fail because dns credentials of type other than WorkloadIdentity and Secret are not supported", func() {
			var (
				configMapName = "config-map-1"
				shoot         = &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: namespace,
					},
					Spec: gardencorev1beta1.ShootSpec{
						DNS: &gardencorev1beta1.DNS{
							Domain: &domain,
							Providers: []gardencorev1beta1.DNSProvider{{
								Type:    &provider,
								Primary: new(true),
								CredentialsRef: &autoscalingv1.CrossVersionObjectReference{
									APIVersion: "v1",
									Kind:       "ConfigMap",
									Name:       configMapName,
								},
							}},
						},
					},
				}
				configMap = &corev1.ConfigMap{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: namespace,
						Name:      configMapName,
					},
				}
			)

			Expect(fakeClient.Create(ctx, configMap)).To(Succeed())

			_, err := ConstructExternalDomain(ctx, fakeClient, shoot, nil, nil)
			Expect(err).To(And(
				MatchError(ContainSubstring(`could not get dns provider credentials from reference "&CrossVersionObjectReference{Kind:ConfigMap,Name:config-map-1,APIVersion:v1,}"`)),
				MatchError(ContainSubstring("unsupported credentials reference: default/config-map-1, /v1, Kind=ConfigMap")),
			))
		})

		It("should allow shoot credentials of type WorkloadIdentity", func() {
			var (
				workloadIdentity = &securityv1alpha1.WorkloadIdentity{}
				shoot            = &gardencorev1beta1.Shoot{
					Spec: gardencorev1beta1.ShootSpec{
						DNS: &gardencorev1beta1.DNS{
							Domain: &domain,
							Providers: []gardencorev1beta1.DNSProvider{
								{
									Type:    &provider,
									Primary: new(true),
								},
							},
						},
					},
				}
			)

			externalDomain, err := ConstructExternalDomain(ctx, fakeClient, shoot, workloadIdentity, nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(externalDomain).To(Equal(&Domain{
				Domain:      domain,
				Provider:    provider,
				Credentials: workloadIdentity,
			}))
		})

		It("returns error because shoot credential type is not supported", func() {
			var (
				pod   = &corev1.Pod{}
				shoot = &gardencorev1beta1.Shoot{
					Spec: gardencorev1beta1.ShootSpec{
						DNS: &gardencorev1beta1.DNS{
							Domain: &domain,
							Providers: []gardencorev1beta1.DNSProvider{
								{
									Type:    &provider,
									Primary: new(true),
								},
							},
						},
					},
				}
			)

			_, err := ConstructExternalDomain(ctx, fakeClient, shoot, pod, nil)
			Expect(err).To(MatchError(Equal("unexpected shoot credentials type *v1.Pod")))
		})
	})

	Describe("#ComputeEnabledTypesForKindExtensionShoot", func() {
		const (
			extensionType1 = "extension1"
			extensionType2 = "extension2"
			extensionType3 = "extension3"
			extensionType4 = "extension4"
		)

		var (
			shoot                      *gardencorev1beta1.Shoot
			controllerRegistrationList *gardencorev1beta1.ControllerRegistrationList
		)

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Provider: gardencorev1beta1.Provider{
						Workers: []gardencorev1beta1.Worker{
							{
								Name: "worker1",
							},
						},
					},
				},
			}
			controllerRegistrationList = &gardencorev1beta1.ControllerRegistrationList{}
		})

		It("should return empty set when no extensions are configured", func() {
			Expect(ComputeEnabledTypesForKindExtensionShoot(shoot, controllerRegistrationList)).To(BeEmpty())
		})

		It("should return extensions explicitly enabled in shoot spec", func() {
			shoot.Spec.Extensions = []gardencorev1beta1.Extension{
				{Type: extensionType1},
				{Type: extensionType2},
			}

			Expect(ComputeEnabledTypesForKindExtensionShoot(shoot, controllerRegistrationList)).To(Equal(sets.New(
				extensionType1,
				extensionType2,
			)))
		})

		It("should return auto-enabled extensions from controller registrations", func() {
			controllerRegistrationList = &gardencorev1beta1.ControllerRegistrationList{
				Items: []gardencorev1beta1.ControllerRegistration{
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType1,
									AutoEnable: []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeShoot},
								},
							},
						},
					},
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType2,
									AutoEnable: []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeSeed},
								},
							},
						},
					},
				},
			}

			Expect(ComputeEnabledTypesForKindExtensionShoot(shoot, controllerRegistrationList)).To(Equal(sets.New(
				extensionType1,
			)))
		})

		It("should not return auto-enabled extensions that are explicitly disabled", func() {
			shoot.Spec.Extensions = []gardencorev1beta1.Extension{
				{Type: extensionType1, Disabled: new(true)},
			}
			controllerRegistrationList = &gardencorev1beta1.ControllerRegistrationList{
				Items: []gardencorev1beta1.ControllerRegistration{
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType1,
									AutoEnable: []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeShoot},
								},
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType2,
									AutoEnable: []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeShoot},
								},
							},
						},
					},
				},
			}

			Expect(ComputeEnabledTypesForKindExtensionShoot(shoot, controllerRegistrationList)).To(Equal(sets.New(
				extensionType2,
			)))
		})

		It("should combine explicitly enabled and auto-enabled extensions", func() {
			shoot.Spec.Extensions = []gardencorev1beta1.Extension{
				{Type: extensionType1},
			}
			controllerRegistrationList = &gardencorev1beta1.ControllerRegistrationList{
				Items: []gardencorev1beta1.ControllerRegistration{
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType2,
									AutoEnable: []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeShoot},
								},
							},
						},
					},
				},
			}

			Expect(ComputeEnabledTypesForKindExtensionShoot(shoot, controllerRegistrationList)).To(Equal(sets.New(
				extensionType1,
				extensionType2,
			)))
		})

		It("should exclude non-extension controller resources", func() {
			controllerRegistrationList = &gardencorev1beta1.ControllerRegistrationList{
				Items: []gardencorev1beta1.ControllerRegistration{
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType1,
									AutoEnable: []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeShoot},
								},
								{
									Kind: extensionsv1alpha1.WorkerResource,
									Type: "some-worker",
								},
							},
						},
					},
				},
			}

			Expect(ComputeEnabledTypesForKindExtensionShoot(shoot, controllerRegistrationList)).To(Equal(sets.New(
				extensionType1,
			)))
		})

		It("should handle multiple controller registrations with mixed settings", func() {
			shoot.Spec.Extensions = []gardencorev1beta1.Extension{
				{Type: extensionType1},
				{Type: extensionType4, Disabled: new(true)},
			}
			controllerRegistrationList = &gardencorev1beta1.ControllerRegistrationList{
				Items: []gardencorev1beta1.ControllerRegistration{
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType2,
									AutoEnable: []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeShoot},
								},
							},
						},
					},
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType3,
									AutoEnable: []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeSeed},
								},
							},
						},
					},
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType4,
									AutoEnable: []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeShoot},
								},
							},
						},
					},
				},
			}

			Expect(ComputeEnabledTypesForKindExtensionShoot(shoot, controllerRegistrationList)).To(Equal(sets.New(
				extensionType1,
				extensionType2,
			)))
		})

		Context("workerless shoot", func() {
			BeforeEach(func() {
				shoot.Spec.Provider.Workers = nil
			})

			It("should enable extensions with WorkerlessSupported=true and exclude those with false", func() {
				controllerRegistrationList = &gardencorev1beta1.ControllerRegistrationList{
					Items: []gardencorev1beta1.ControllerRegistration{
						{
							Spec: gardencorev1beta1.ControllerRegistrationSpec{
								Resources: []gardencorev1beta1.ControllerResource{
									{
										Kind:                extensionsv1alpha1.ExtensionResource,
										Type:                extensionType1,
										AutoEnable:          []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeShoot},
										WorkerlessSupported: new(true),
									},
									{
										Kind:                extensionsv1alpha1.ExtensionResource,
										Type:                extensionType2,
										AutoEnable:          []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeShoot},
										WorkerlessSupported: new(false),
									},
									{
										Kind:                extensionsv1alpha1.ExtensionResource,
										Type:                extensionType3,
										AutoEnable:          []gardencorev1beta1.ClusterType{gardencorev1beta1.ClusterTypeShoot},
										WorkerlessSupported: new(true),
									},
								},
							},
						},
					},
				}

				Expect(ComputeEnabledTypesForKindExtensionShoot(shoot, controllerRegistrationList)).To(Equal(sets.New(
					extensionType1,
					extensionType3,
				)))
			})
		})
	})

	Describe("#ComputeRequiredExtensionsForShoot", func() {
		const (
			backupProvider       = "backupprovider"
			seedProvider         = "seedprovider"
			shootProvider        = "providertype"
			networkingType       = "networkingtype"
			extensionType1       = "extension1"
			extensionType2       = "extension2"
			extensionType3       = "extension3"
			oscType              = "osctype"
			containerRuntimeType = "containerruntimetype"
			dnsProviderType1     = "dnsprovider1"
			dnsProviderType2     = "dnsprovider2"
			dnsProviderType3     = "dnsprovider3"
		)

		var (
			shoot                      *gardencorev1beta1.Shoot
			seed                       *gardencorev1beta1.Seed
			controllerRegistrationList *gardencorev1beta1.ControllerRegistrationList
			internalDomain             *Domain
			externalDomain             *Domain
		)

		BeforeEach(func() {
			controllerRegistrationList = &gardencorev1beta1.ControllerRegistrationList{
				Items: []gardencorev1beta1.ControllerRegistration{
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind: extensionsv1alpha1.ContainerRuntimeResource,
									Type: extensionType3,
								},
							},
						},
					},
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind: extensionsv1alpha1.ExtensionResource,
									Type: extensionType1,
								},
							},
						},
					},
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType2,
									AutoEnable: []gardencorev1beta1.ClusterType{"shoot"},
								},
							},
						},
					},
				},
			}
			internalDomain = &Domain{Provider: dnsProviderType1}
			externalDomain = &Domain{Provider: dnsProviderType2}
			seed = &gardencorev1beta1.Seed{
				Spec: gardencorev1beta1.SeedSpec{
					Backup: &gardencorev1beta1.Backup{
						Provider: backupProvider,
					},
					Provider: gardencorev1beta1.SeedProvider{
						Type: seedProvider,
					},
				},
			}
			shoot = &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Provider: gardencorev1beta1.Provider{
						Type: shootProvider,
						Workers: []gardencorev1beta1.Worker{
							{
								Machine: gardencorev1beta1.Machine{
									Image: &gardencorev1beta1.ShootMachineImage{
										Name: oscType,
									},
								},
								CRI: &gardencorev1beta1.CRI{
									ContainerRuntimes: []gardencorev1beta1.ContainerRuntime{
										{Type: containerRuntimeType},
									},
								},
							},
						},
					},
					Networking: &gardencorev1beta1.Networking{
						Type: new(networkingType),
					},
					Extensions: []gardencorev1beta1.Extension{
						{Type: extensionType1},
					},
					DNS: &gardencorev1beta1.DNS{
						Providers: []gardencorev1beta1.DNSProvider{
							{Type: new(dnsProviderType3)},
						},
					},
				},
			}
		})

		It("should compute the correct list of required extensions", func() {
			Expect(ComputeRequiredExtensionsForShoot(shoot, seed, controllerRegistrationList, internalDomain, externalDomain)).To(Equal(sets.New(
				ExtensionsID(extensionsv1alpha1.BackupBucketResource, backupProvider),
				ExtensionsID(extensionsv1alpha1.BackupEntryResource, backupProvider),
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, seedProvider),
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.InfrastructureResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.NetworkResource, networkingType),
				ExtensionsID(extensionsv1alpha1.WorkerResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType1),
				ExtensionsID(extensionsv1alpha1.OperatingSystemConfigResource, oscType),
				ExtensionsID(extensionsv1alpha1.ContainerRuntimeResource, containerRuntimeType),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType1),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType2),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType2),
			)))
		})

		It("should compute the correct list of required extensions (no seed backup)", func() {
			seed.Spec.Backup = nil

			Expect(ComputeRequiredExtensionsForShoot(shoot, seed, controllerRegistrationList, internalDomain, externalDomain)).To(Equal(sets.New(
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, seedProvider),
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.InfrastructureResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.NetworkResource, networkingType),
				ExtensionsID(extensionsv1alpha1.WorkerResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType1),
				ExtensionsID(extensionsv1alpha1.OperatingSystemConfigResource, oscType),
				ExtensionsID(extensionsv1alpha1.ContainerRuntimeResource, containerRuntimeType),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType1),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType2),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType2),
			)))
		})

		It("should compute the correct list of required extensions (shoot explicitly disables automatically enabled extension)", func() {
			shoot.Spec.Extensions = append(shoot.Spec.Extensions, gardencorev1beta1.Extension{
				Type:     extensionType2,
				Disabled: new(true),
			})

			Expect(ComputeRequiredExtensionsForShoot(shoot, seed, controllerRegistrationList, internalDomain, externalDomain)).To(Equal(sets.New(
				ExtensionsID(extensionsv1alpha1.BackupBucketResource, backupProvider),
				ExtensionsID(extensionsv1alpha1.BackupEntryResource, backupProvider),
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, seedProvider),
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.InfrastructureResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.NetworkResource, networkingType),
				ExtensionsID(extensionsv1alpha1.WorkerResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType1),
				ExtensionsID(extensionsv1alpha1.OperatingSystemConfigResource, oscType),
				ExtensionsID(extensionsv1alpha1.ContainerRuntimeResource, containerRuntimeType),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType1),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType2),
			)))
		})

		It("should compute the correct list of required extensions (workerless Shoot)", func() {
			shoot.Spec.Provider.Workers = nil

			Expect(ComputeRequiredExtensionsForShoot(shoot, seed, controllerRegistrationList, internalDomain, externalDomain)).To(Equal(sets.New(
				ExtensionsID(extensionsv1alpha1.BackupBucketResource, backupProvider),
				ExtensionsID(extensionsv1alpha1.BackupEntryResource, backupProvider),
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, seedProvider),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType1),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType1),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType2),
			)))
		})

		It("should compute the correct list of required extensions (no seed)", func() {
			Expect(ComputeRequiredExtensionsForShoot(shoot, nil, controllerRegistrationList, internalDomain, externalDomain)).To(Equal(sets.New(
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.InfrastructureResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.NetworkResource, networkingType),
				ExtensionsID(extensionsv1alpha1.WorkerResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType1),
				ExtensionsID(extensionsv1alpha1.OperatingSystemConfigResource, oscType),
				ExtensionsID(extensionsv1alpha1.ContainerRuntimeResource, containerRuntimeType),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType1),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType2),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType2),
			)))
		})

		It("should compute the correct list of required extensions and omit the externalDomain with an empty provider", func() {
			externalDomain = &Domain{}
			Expect(ComputeRequiredExtensionsForShoot(shoot, nil, controllerRegistrationList, internalDomain, externalDomain)).To(Equal(sets.New(
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.InfrastructureResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.NetworkResource, networkingType),
				ExtensionsID(extensionsv1alpha1.WorkerResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType1),
				ExtensionsID(extensionsv1alpha1.OperatingSystemConfigResource, oscType),
				ExtensionsID(extensionsv1alpha1.ContainerRuntimeResource, containerRuntimeType),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType1),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType2),
			)))
		})

		It("should compute the correct list of required extensions (workerless Shoot and globally enabled extension)", func() {
			shoot.Spec.Extensions = []gardencorev1beta1.Extension{}
			shoot.Spec.Provider.Workers = nil
			controllerRegistrationList = &gardencorev1beta1.ControllerRegistrationList{
				Items: []gardencorev1beta1.ControllerRegistration{
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:                extensionsv1alpha1.ExtensionResource,
									Type:                extensionType1,
									AutoEnable:          []gardencorev1beta1.ClusterType{"shoot"},
									WorkerlessSupported: new(false),
								},
							},
						},
					},
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:                extensionsv1alpha1.ExtensionResource,
									Type:                extensionType2,
									AutoEnable:          []gardencorev1beta1.ClusterType{"shoot"},
									WorkerlessSupported: new(true),
								},
							},
						},
					},
					{
						Spec: gardencorev1beta1.ControllerRegistrationSpec{
							Resources: []gardencorev1beta1.ControllerResource{
								{
									Kind:       extensionsv1alpha1.ExtensionResource,
									Type:       extensionType3,
									AutoEnable: []gardencorev1beta1.ClusterType{"shoot"},
								},
							},
						},
					},
				},
			}

			Expect(ComputeRequiredExtensionsForShoot(shoot, seed, controllerRegistrationList, internalDomain, externalDomain)).To(Equal(sets.New(
				ExtensionsID(extensionsv1alpha1.BackupBucketResource, backupProvider),
				ExtensionsID(extensionsv1alpha1.BackupEntryResource, backupProvider),
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, seedProvider),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType2),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType1),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType2),
			)))
		})

		It("should compute the correct list of required extensions (self-hosted shoot with backup)", func() {
			shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, gardencorev1beta1.Worker{
				ControlPlane: &gardencorev1beta1.WorkerControlPlane{Backup: &gardencorev1beta1.Backup{Provider: backupProvider}},
			})

			Expect(ComputeRequiredExtensionsForShoot(shoot, nil, controllerRegistrationList, internalDomain, externalDomain)).To(Equal(sets.New(
				ExtensionsID(extensionsv1alpha1.BackupBucketResource, backupProvider),
				ExtensionsID(extensionsv1alpha1.BackupEntryResource, backupProvider),
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.InfrastructureResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.NetworkResource, networkingType),
				ExtensionsID(extensionsv1alpha1.WorkerResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType1),
				ExtensionsID(extensionsv1alpha1.OperatingSystemConfigResource, oscType),
				ExtensionsID(extensionsv1alpha1.ContainerRuntimeResource, containerRuntimeType),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType1),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType2),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType2),
			)))
		})

		It("should compute the correct list of required extensions (self-hosted shoot with exposure)", func() {
			exposureType := "stackit"
			shoot.Spec.Provider.Workers = append(shoot.Spec.Provider.Workers, gardencorev1beta1.Worker{
				ControlPlane: &gardencorev1beta1.WorkerControlPlane{
					Exposure: &gardencorev1beta1.Exposure{
						Extension: &gardencorev1beta1.ExtensionExposure{
							Type: new(exposureType),
						},
					},
				},
			})

			Expect(ComputeRequiredExtensionsForShoot(shoot, nil, controllerRegistrationList, internalDomain, externalDomain)).To(Equal(sets.New(
				ExtensionsID(extensionsv1alpha1.ControlPlaneResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.InfrastructureResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.NetworkResource, networkingType),
				ExtensionsID(extensionsv1alpha1.WorkerResource, shootProvider),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType1),
				ExtensionsID(extensionsv1alpha1.OperatingSystemConfigResource, oscType),
				ExtensionsID(extensionsv1alpha1.ContainerRuntimeResource, containerRuntimeType),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType1),
				ExtensionsID(extensionsv1alpha1.DNSRecordResource, dnsProviderType2),
				ExtensionsID(extensionsv1alpha1.ExtensionResource, extensionType2),
				ExtensionsID(extensionsv1alpha1.SelfHostedShootExposureResource, exposureType),
			)))
		})
	})

	Describe("#ExtensionsID", func() {
		It("should return the expected identifier", func() {
			Expect(ExtensionsID("foo", "bar")).To(Equal("foo/bar"))
		})
	})

	Describe("#ComputeTechnicalID", func() {
		var (
			projectName string
			shoot       *gardencorev1beta1.Shoot
		)

		BeforeEach(func() {
			projectName = "project-a"
			shoot = &gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test",
				},
			}
		})

		It("should return the ID from status", func() {
			shoot.Status = gardencorev1beta1.ShootStatus{
				TechnicalID: "some-id",
			}

			Expect(ComputeTechnicalID(projectName, shoot)).To(Equal("some-id"))
		})

		It("should calculate a new ID", func() {
			Expect(ComputeTechnicalID(projectName, shoot)).To(Equal(fmt.Sprintf("shoot--%s--%s", projectName, shoot.Name)))
		})
	})

	Describe("#IsShootNamespace", func() {
		var (
			client client.Client

			namespace *corev1.Namespace
		)

		JustBeforeEach(func() {
			namespace = &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "shoot--foo--bar",
					Labels: map[string]string{
						v1beta1constants.GardenRole: v1beta1constants.GardenRoleShoot,
					},
				},
			}

			client = fakeclient.NewClientBuilder().
				WithScheme(kubernetesscheme.Scheme).
				WithObjects(namespace).
				Build()
		})

		It("returns true if the namespace has the shoot role label", func(ctx SpecContext) {
			Expect(IsShootNamespace(ctx, client, namespace.Name)).To(BeTrue())
		})

		It("returns false if the namespace does not have the shoot role label", func(ctx SpecContext) {
			namespace.Labels["gardener.cloud/role"] = "some-other-role"
			Expect(client.Update(ctx, namespace)).To(Succeed())

			Expect(IsShootNamespace(ctx, client, namespace.Name)).To(BeFalse())
		})

		Context("kube-system (used in self-hosted shoots)", func() {
			BeforeEach(func() {
				namespace.Name = "kube-system"
			})

			It("returns true if the namespace has the shoot role label", func(ctx SpecContext) {
				Expect(IsShootNamespace(ctx, client, namespace.Name)).To(BeTrue())
			})

			It("returns false if the namespace does not have the shoot role label", func(ctx SpecContext) {
				namespace.Labels["gardener.cloud/role"] = "kube-system"
				Expect(client.Update(ctx, namespace)).To(Succeed())

				Expect(IsShootNamespace(ctx, client, namespace.Name)).To(BeFalse())
			})
		})

		It("returns error if the namespace does not exist", func(ctx SpecContext) {
			Expect(IsShootNamespace(ctx, client, "missing")).Error().To(BeNotFoundError())
		})
	})

	Describe("#GetShootConditionTypes", func() {
		It("should return all shoot condition types", func() {
			Expect(GetShootConditionTypes(false)).To(HaveExactElements(
				gardencorev1beta1.ConditionType("APIServerAvailable"),
				gardencorev1beta1.ConditionType("ControlPlaneHealthy"),
				gardencorev1beta1.ConditionType("ObservabilityComponentsHealthy"),
				gardencorev1beta1.ConditionType("EveryNodeReady"),
				gardencorev1beta1.ConditionType("SystemComponentsHealthy"),
			))
		})

		It("should return all shoot condition types for workerless shoot", func() {
			Expect(GetShootConditionTypes(true)).To(HaveExactElements(
				gardencorev1beta1.ConditionType("APIServerAvailable"),
				gardencorev1beta1.ConditionType("ControlPlaneHealthy"),
				gardencorev1beta1.ConditionType("ObservabilityComponentsHealthy"),
				gardencorev1beta1.ConditionType("SystemComponentsHealthy"),
			))
		})
	})

	Describe("#DefaultGVKsForEncryption", func() {
		It("should return all default GroupVersionKinds", func() {
			Expect(DefaultGVKsForEncryption()).To(ConsistOf(
				schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Secret"},
			))
		})
	})

	Describe("#DefaultGroupResourcesForEncryption", func() {
		It("should return all default resources", func() {
			Expect(DefaultGroupResourcesForEncryption()).To(ConsistOf(
				schema.GroupResource{Group: "", Resource: "secrets"},
			))
		})
	})

	Describe("#DefaultResourcesForEncryption", func() {
		It("should return all default resources", func() {
			Expect(DefaultResourcesForEncryption().UnsortedList()).To(ConsistOf(
				"secrets",
			))
		})
	})

	DescribeTable("#GetIPStackForShoot",
		func(shoot *gardencorev1beta1.Shoot, expectedResult string) {
			Expect(GetIPStackForShoot(shoot)).To(Equal(expectedResult))
		},

		Entry("default shoot", &gardencorev1beta1.Shoot{}, "ipv4"),
		Entry("ipv4 shoot", &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Networking: &gardencorev1beta1.Networking{IPFamilies: []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv4}}}}, "ipv4"),
		Entry("ipv6 shoot", &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Networking: &gardencorev1beta1.Networking{IPFamilies: []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv6}}}}, "ipv6"),
		Entry("dual-stack shoot (ipv4 preferred)", &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Networking: &gardencorev1beta1.Networking{IPFamilies: []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv4, gardencorev1beta1.IPFamilyIPv6}}}}, "dual-stack"),
		Entry("dual-stack shoot (ipv6 preferred)", &gardencorev1beta1.Shoot{Spec: gardencorev1beta1.ShootSpec{Networking: &gardencorev1beta1.Networking{IPFamilies: []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv6, gardencorev1beta1.IPFamilyIPv4}}}}, "dual-stack"),
	)

	Describe("CalculateDataStringForKubeletConfiguration", func() {
		var kubeletConfig *gardencorev1beta1.KubeletConfig

		BeforeEach(func() {
			kubeletConfig = &gardencorev1beta1.KubeletConfig{}
		})

		It("should return nil if the kubelet config is nil", func() {
			Expect(CalculateDataStringForKubeletConfiguration(nil)).To(BeNil())
		})

		It("should return an empty string if the kubelet config is empty", func() {
			Expect(CalculateDataStringForKubeletConfiguration(kubeletConfig)).To(BeEmpty())
		})

		It("should return the correct data string for the kubelet config", func() {
			kubeletConfig = &gardencorev1beta1.KubeletConfig{
				CPUManagerPolicy: new("static"),
				EvictionHard: &gardencorev1beta1.KubeletConfigEviction{
					ImageFSAvailable:  new("200Mi"),
					ImageFSInodesFree: new("1k"),
					MemoryAvailable:   new("200Mi"),
					NodeFSAvailable:   new("200Mi"),
					NodeFSInodesFree:  new("1k"),
				},
				KubeReserved: &gardencorev1beta1.KubeletConfigReserved{
					CPU:              new(resource.MustParse("100m")),
					Memory:           new(resource.MustParse("2Gi")),
					PID:              new(resource.MustParse("15k")),
					EphemeralStorage: new(resource.MustParse("42Gi")),
				},
			}

			Expect(CalculateDataStringForKubeletConfiguration(kubeletConfig)).To(ConsistOf(
				"100m-2Gi-15k-42Gi",
				"200Mi-1k-200Mi-200Mi-1k",
				"static",
			))
		})
	})

	Describe("IsMatchLabelKeysInPodTopologySpreadFeatureGateDisabled", func() {
		var (
			shoot *gardencorev1beta1.Shoot
		)

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{
				Spec: gardencorev1beta1.ShootSpec{
					Kubernetes: gardencorev1beta1.Kubernetes{
						KubeAPIServer: &gardencorev1beta1.KubeAPIServerConfig{},
						KubeScheduler: &gardencorev1beta1.KubeSchedulerConfig{},
					},
				},
			}
		})

		It("should return false if the shoot is nil", func() {
			Expect(IsMatchLabelKeysInPodTopologySpreadFeatureGateDisabled(nil)).To(BeFalse())
		})

		It("should return false if the shoot.spec.kubernetes.kubeAPIServer is nil", func() {
			shoot.Spec.Kubernetes.KubeAPIServer = nil
			Expect(IsMatchLabelKeysInPodTopologySpreadFeatureGateDisabled(shoot)).To(BeFalse())
		})

		It("should return false if the shoot.spec.kubernetes.kubeScheduler is nil", func() {
			shoot.Spec.Kubernetes.KubeScheduler = nil
			Expect(IsMatchLabelKeysInPodTopologySpreadFeatureGateDisabled(shoot)).To(BeFalse())
		})

		It("should return false if the feature gate is not present in the kube-apiserver", func() {
			shoot.Spec.Kubernetes.KubeAPIServer.FeatureGates = nil
			Expect(IsMatchLabelKeysInPodTopologySpreadFeatureGateDisabled(shoot)).To(BeFalse())
		})

		It("should return false if the feature gate is not present in the kube-scheduler", func() {
			shoot.Spec.Kubernetes.KubeScheduler.FeatureGates = nil
			Expect(IsMatchLabelKeysInPodTopologySpreadFeatureGateDisabled(shoot)).To(BeFalse())
		})

		It("should return false if the feature gate is disabled only in the kube-apiserver", func() {
			shoot.Spec.Kubernetes.KubeAPIServer.FeatureGates = map[string]bool{
				"MatchLabelKeysInPodTopologySpread": false,
			}
			Expect(IsMatchLabelKeysInPodTopologySpreadFeatureGateDisabled(shoot)).To(BeFalse())
		})

		It("should return false if the feature gate is disabled only in the kube-scheduler", func() {
			shoot.Spec.Kubernetes.KubeScheduler.FeatureGates = map[string]bool{
				"MatchLabelKeysInPodTopologySpread": false,
			}
			Expect(IsMatchLabelKeysInPodTopologySpreadFeatureGateDisabled(shoot)).To(BeFalse())
		})

		It("should return true if the feature gate is disabled in both kube-apiserver and kube-scheduler", func() {
			shoot.Spec.Kubernetes.KubeAPIServer.FeatureGates = map[string]bool{
				"MatchLabelKeysInPodTopologySpread": false,
			}
			shoot.Spec.Kubernetes.KubeScheduler.FeatureGates = map[string]bool{
				"MatchLabelKeysInPodTopologySpread": false,
			}
			Expect(IsMatchLabelKeysInPodTopologySpreadFeatureGateDisabled(shoot)).To(BeTrue())
		})
	})

	DescribeTable("IsStorageVersionMigratorFeatureGateEnabled",
		func(version string, kapiGates, kcmGates, runtimeConfig map[string]bool, expected bool) {
			kubeAPIServer := &gardencorev1beta1.KubeAPIServerConfig{}
			kubeControllerManager := &gardencorev1beta1.KubeControllerManagerConfig{}

			if kapiGates != nil {
				kubeAPIServer.FeatureGates = kapiGates
			}
			if kcmGates != nil {
				kubeControllerManager.FeatureGates = kcmGates
			}
			if runtimeConfig != nil {
				kubeAPIServer.RuntimeConfig = runtimeConfig
			}

			Expect(IsStorageVersionMigratorFeatureGateEnabled(kubeAPIServer, kubeControllerManager, semver.MustParse(version))).To(Equal(expected))
		},

		// kapi StorageVersionMigrator gate: active unless explicitly disabled
		Entry("1.37, kapi StorageVersionMigrator disabled → false", "1.37.0", map[string]bool{"StorageVersionMigrator": false}, nil, nil, false),
		Entry("1.37, kapi StorageVersionMigrator enabled → true", "1.37.0", map[string]bool{"StorageVersionMigrator": true}, nil, nil, true),
		Entry("1.37, kapi StorageVersionMigrator absent from populated gates → true", "1.37.0", map[string]bool{"SomeOtherGate": false}, nil, nil, true),

		// kapi storagemigration.k8s.io/v1 runtime config: active unless explicitly disabled
		Entry("1.37, kapi storagemigration API disabled → false", "1.37.0", nil, nil, map[string]bool{"storagemigration.k8s.io/v1": false}, false),
		Entry("1.37, kapi storagemigration API enabled → true", "1.37.0", nil, nil, map[string]bool{"storagemigration.k8s.io/v1": true}, true),
		Entry("1.37, kapi storagemigration API absent from populated runtime config → true", "1.37.0", nil, nil, map[string]bool{"someother.k8s.io/v1": false}, true),

		// kcm StorageVersionMigrator gate: active unless explicitly disabled
		Entry("1.37, kcm StorageVersionMigrator disabled → false", "1.37.0", nil, map[string]bool{"StorageVersionMigrator": false}, nil, false),
		Entry("1.37, kcm StorageVersionMigrator enabled → true", "1.37.0", nil, map[string]bool{"StorageVersionMigrator": true}, nil, true),
		Entry("1.37, kcm StorageVersionMigrator absent from populated gates → true", "1.37.0", nil, map[string]bool{"SomeOtherGate": false}, nil, true),

		// kcm InformerResourceVersion gate: active unless explicitly disabled
		Entry("1.37, kcm InformerResourceVersion disabled → false", "1.37.0", nil, map[string]bool{"InformerResourceVersion": false}, nil, false),
		Entry("1.37, kcm InformerResourceVersion enabled → true", "1.37.0", nil, map[string]bool{"InformerResourceVersion": true}, nil, true),
		Entry("1.37, kcm InformerResourceVersion absent from populated gates → true", "1.37.0", nil, map[string]bool{"SomeOtherGate": false}, nil, true),

		// combined: default true when nothing is set; true when all set true; false when all set false
		Entry("1.37, nil components → true", "1.37.0", nil, nil, nil, true),
		Entry("1.37, all inputs enabled → true", "1.37.0", map[string]bool{"StorageVersionMigrator": true}, map[string]bool{"StorageVersionMigrator": true, "InformerResourceVersion": true}, map[string]bool{"storagemigration.k8s.io/v1": true}, true),
		Entry("1.37, all inputs disabled → false", "1.37.0", map[string]bool{"StorageVersionMigrator": false}, map[string]bool{"StorageVersionMigrator": false, "InformerResourceVersion": false}, map[string]bool{"storagemigration.k8s.io/v1": false}, false),

		// < v1.37: Always false
		Entry("1.36, nil components → false", "1.36.0", nil, nil, nil, false),
	)

	DescribeTable("#IsAuthorizeWithSelectorsEnabled",
		func(kubeAPIServerConfig *gardencorev1beta1.KubeAPIServerConfig, match gomegatypes.GomegaMatcher) {
			Expect(IsAuthorizeWithSelectorsEnabled(kubeAPIServerConfig)).To(match)
		},

		Entry("feature gate not specified",
			&gardencorev1beta1.KubeAPIServerConfig{},
			BeTrue()),
		Entry("AuthorizeWithSelectors feature is true",
			&gardencorev1beta1.KubeAPIServerConfig{
				KubernetesConfig: gardencorev1beta1.KubernetesConfig{
					FeatureGates: map[string]bool{
						"AuthorizeWithSelectors": true,
					},
				},
			},
			BeTrue()),
		Entry("AuthorizeWithSelectors feature is false",
			&gardencorev1beta1.KubeAPIServerConfig{
				KubernetesConfig: gardencorev1beta1.KubernetesConfig{
					FeatureGates: map[string]bool{
						"AuthorizeWithSelectors": false,
					},
				},
			},
			BeFalse()),
	)

	Describe("#CalculateWorkerPoolHashForInPlaceUpdate", func() {
		var (
			kubernetesVersion *string
			kubeletConfig     *gardencorev1beta1.KubeletConfig
			credentials       *gardencorev1beta1.ShootCredentials

			machineImageVersion string
			workerPoolName      string

			hash                        string
			lastCARotationInitiation    = metav1.Time{Time: time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)}
			lastSAKeyRotationInitiation = metav1.Time{Time: time.Date(1, 1, 2, 0, 0, 0, 0, time.UTC)}
		)

		BeforeEach(func() {
			workerPoolName = "worker"
			kubernetesVersion = new("1.2.3")
			machineImageVersion = "1.1.1"

			kubeletConfig = &gardencorev1beta1.KubeletConfig{
				KubeReserved: &gardencorev1beta1.KubeletConfigReserved{
					CPU:              new(resource.MustParse("80m")),
					Memory:           new(resource.MustParse("1Gi")),
					PID:              new(resource.MustParse("10k")),
					EphemeralStorage: new(resource.MustParse("20Gi")),
				},
				EvictionHard: &gardencorev1beta1.KubeletConfigEviction{
					MemoryAvailable: new("100Mi"),
				},
				CPUManagerPolicy: nil,
			}

			credentials = &gardencorev1beta1.ShootCredentials{
				Rotation: &gardencorev1beta1.ShootCredentialsRotation{
					CertificateAuthorities: &gardencorev1beta1.CARotation{
						LastInitiationTime: &lastCARotationInitiation,
					},
					ServiceAccountKey: &gardencorev1beta1.ServiceAccountKeyRotation{
						LastInitiationTime: &lastSAKeyRotationInitiation,
					},
				},
			}

			var err error
			hash, err = CalculateWorkerPoolHashForInPlaceUpdate(workerPoolName, kubernetesVersion, kubeletConfig, machineImageVersion, credentials)
			Expect(err).ToNot(HaveOccurred())
		})

		Context("hash value should change", func() {
			AfterEach(func() {
				actual, err := CalculateWorkerPoolHashForInPlaceUpdate(workerPoolName, kubernetesVersion, kubeletConfig, machineImageVersion, credentials)
				Expect(err).NotTo(HaveOccurred())
				Expect(actual).NotTo(Equal(hash))
			})

			It("when changing machine image version", func() {
				machineImageVersion = "new-version"
			})

			It("when changing the kubernetes major/minor version of the worker pool version", func() {
				kubernetesVersion = new("1.3.2")
			})

			It("when a shoot CA rotation is triggered", func() {
				newRotationTime := metav1.Time{Time: lastCARotationInitiation.Add(time.Hour)}
				credentials.Rotation.CertificateAuthorities.LastInitiationTime = &newRotationTime
			})

			It("when a shoot CA rotation is triggered for the first time (lastInitiationTime was nil)", func() {
				var err error
				credentialStatusWithInitiatedRotation := credentials.Rotation.CertificateAuthorities.DeepCopy()
				credentials.Rotation.CertificateAuthorities = nil
				hash, err = CalculateWorkerPoolHashForInPlaceUpdate(workerPoolName, kubernetesVersion, kubeletConfig, machineImageVersion, credentials)
				Expect(err).ToNot(HaveOccurred())

				credentials.Rotation.CertificateAuthorities = credentialStatusWithInitiatedRotation
			})

			It("when a shoot service account key rotation is triggered", func() {
				newRotationTime := metav1.Time{Time: lastSAKeyRotationInitiation.Add(time.Hour)}
				credentials.Rotation.ServiceAccountKey.LastInitiationTime = &newRotationTime
			})

			It("when a shoot service account key rotation is triggered for the first time (lastInitiationTime was nil)", func() {
				var err error
				credentialStatusWithInitiatedRotation := credentials.Rotation.ServiceAccountKey.DeepCopy()
				credentials.Rotation.ServiceAccountKey = nil
				hash, err = CalculateWorkerPoolHashForInPlaceUpdate(workerPoolName, kubernetesVersion, kubeletConfig, machineImageVersion, credentials)
				Expect(err).ToNot(HaveOccurred())

				credentials.Rotation.ServiceAccountKey = credentialStatusWithInitiatedRotation
			})

			It("when changing kubeReserved CPU", func() {
				kubeletConfig.KubeReserved.CPU = new(resource.MustParse("100m"))
			})

			It("when changing kubeReserved memory", func() {
				kubeletConfig.KubeReserved.Memory = new(resource.MustParse("2Gi"))
			})

			It("when changing kubeReserved PID", func() {
				kubeletConfig.KubeReserved.PID = new(resource.MustParse("15k"))
			})

			It("when changing kubeReserved ephemeral storage", func() {
				kubeletConfig.KubeReserved.EphemeralStorage = new(resource.MustParse("42Gi"))
			})

			It("when changing evictionHard memory threshold", func() {
				kubeletConfig.EvictionHard.MemoryAvailable = new("200Mi")
			})

			It("when changing evictionHard image fs threshold", func() {
				kubeletConfig.EvictionHard.ImageFSAvailable = new("200Mi")
			})

			It("when changing evictionHard image fs inodes threshold", func() {
				kubeletConfig.EvictionHard.ImageFSInodesFree = new("1k")
			})

			It("when changing evictionHard node fs threshold", func() {
				kubeletConfig.EvictionHard.NodeFSAvailable = new("200Mi")
			})

			It("when changing evictionHard node fs inodes threshold", func() {
				kubeletConfig.EvictionHard.NodeFSInodesFree = new("1k")
			})

			It("when changing CPUManagerPolicy", func() {
				kubeletConfig.CPUManagerPolicy = new("test")
			})
		})

		Context("hash value should not change", func() {
			AfterEach(func() {
				actual, err := CalculateWorkerPoolHashForInPlaceUpdate(workerPoolName, kubernetesVersion, kubeletConfig, machineImageVersion, credentials)
				Expect(err).NotTo(HaveOccurred())
				Expect(actual).To(Equal(hash))
			})

			It("when a shoot CA rotation is triggered but the pool name is present in pendingWorkersRollouts", func() {
				credentials.Rotation.CertificateAuthorities.PendingWorkersRollouts = []gardencorev1beta1.PendingWorkersRollout{
					{
						Name:               workerPoolName,
						LastInitiationTime: &lastCARotationInitiation,
					},
				}

				newRotationTime := metav1.Time{Time: lastCARotationInitiation.Add(time.Hour)}
				credentials.Rotation.CertificateAuthorities.LastInitiationTime = &newRotationTime
			})

			It("when a shoot ServiceAccountKey rotation is triggered but the pool name is present in pendingWorkersRollouts", func() {
				credentials.Rotation.ServiceAccountKey.PendingWorkersRollouts = []gardencorev1beta1.PendingWorkersRollout{
					{
						Name:               workerPoolName,
						LastInitiationTime: &lastSAKeyRotationInitiation,
					},
				}

				newRotationTime := metav1.Time{Time: lastSAKeyRotationInitiation.Add(time.Hour)}
				credentials.Rotation.ServiceAccountKey.LastInitiationTime = &newRotationTime
			})
		})

		It("should return an error if kubernetes version is invalid", func() {
			kubernetesVersion = new("invalid")

			_, err := CalculateWorkerPoolHashForInPlaceUpdate(workerPoolName, kubernetesVersion, kubeletConfig, machineImageVersion, credentials)
			Expect(err).To(MatchError(ContainSubstring("failed to parse")))
		})
	})
})
