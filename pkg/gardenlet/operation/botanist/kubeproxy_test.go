// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist_test

import (
	"context"
	"errors"
	"net"
	"sort"

	"github.com/Masterminds/semver/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	fakekubernetes "github.com/gardener/gardener/pkg/client/kubernetes/fake"
	kubeproxy "github.com/gardener/gardener/pkg/component/kubernetes/proxy"
	mockkubeproxy "github.com/gardener/gardener/pkg/component/kubernetes/proxy/mock"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	. "github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	shootpkg "github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	secretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager"
	fakesecretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager/fake"
)

var _ = Describe("KubeProxy", func() {
	var (
		ctrl                         *gomock.Controller
		fakeSeedClient               client.Client
		fakeSeedKubernetesInterface  kubernetes.Interface
		fakeShootClient              client.Client
		fakeShootKubernetesInterface kubernetes.Interface
		sm                           secretsmanager.Interface
		botanist                     *Botanist

		namespace             = "shoot--foo--bar"
		apiServerAddress      = "1.2.3.4"
		internalClusterDomain = "example.com"

		repositoryKubeProxyImage = "registry.k8s.io/kube-proxy"

		poolName1                     = "pool1"
		poolName2                     = "pool2"
		poolName3                     = "pool3"
		kubernetesVersionControlPlane = semver.MustParse("1.35.0")
		kubernetesVersionPool2        = semver.MustParse("1.34.4")
		kubernetesVersionPool3        = kubernetesVersionControlPlane
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		fakeSeedClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
		fakeSeedKubernetesInterface = fakekubernetes.NewClientSetBuilder().WithClient(fakeSeedClient).Build()
		fakeShootClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.ShootScheme).Build()
		fakeShootKubernetesInterface = fakekubernetes.NewClientSetBuilder().WithClient(fakeShootClient).Build()
		sm = fakesecretsmanager.New(fakeSeedClient, namespace)

		By("Create secrets managed outside of this function for which secretsmanager.Get() will be called")
		Expect(fakeSeedClient.Create(context.TODO(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "ca", Namespace: namespace}})).To(Succeed())

		botanist = &Botanist{
			Operation: &operation.Operation{
				APIServerAddress: apiServerAddress,
				SeedClientSet:    fakeSeedKubernetesInterface,
				ShootClientSet:   fakeShootKubernetesInterface,
				SecretsManager:   sm,
				Shoot: &shootpkg.Shoot{
					InternalClusterDomain: new(internalClusterDomain),
					KubernetesVersion:     kubernetesVersionControlPlane,
					ControlPlaneNamespace: namespace,
				},
			},
		}
		botanist.Shoot.SetInfo(&gardencorev1beta1.Shoot{
			Spec: gardencorev1beta1.ShootSpec{
				Kubernetes: gardencorev1beta1.Kubernetes{
					Version: kubernetesVersionControlPlane.String(),
				},
				Provider: gardencorev1beta1.Provider{
					Workers: []gardencorev1beta1.Worker{
						{
							Name: poolName1,
						},
						{
							Name: poolName2,
							Kubernetes: &gardencorev1beta1.WorkerKubernetes{
								Version: new(kubernetesVersionPool2.String()),
							},
						},
						{
							Name: poolName3,
							Kubernetes: &gardencorev1beta1.WorkerKubernetes{
								Version: new(kubernetesVersionPool3.String()),
							},
						},
					},
				},
			},
		})
	})

	AfterEach(func() {
		ctrl.Finish()
	})

	Describe("#DefaultKubeProxy", func() {
		It("should successfully create a kube-proxy interface", func() {
			kubeProxy, err := botanist.DefaultKubeProxy()
			Expect(kubeProxy).NotTo(BeNil())
			Expect(err).NotTo(HaveOccurred())
		})
	})

	Describe("#DeployKubeProxy", func() {
		var (
			kubeProxy *mockkubeproxy.MockInterface

			ctx     = context.TODO()
			fakeErr = errors.New("fake err")

			expectedServer string
		)

		BeforeEach(func() {
			kubeProxy = mockkubeproxy.NewMockInterface(ctrl)
			expectedServer = "api." + internalClusterDomain

			botanist.Shoot.Components = &shootpkg.Components{
				SystemComponents: &shootpkg.SystemComponents{
					KubeProxy: kubeProxy,
				},
			}
			botanist.Shoot.Networks = &shootpkg.Networks{
				Pods: []net.IPNet{{IP: net.ParseIP("22.23.24.25")}},
			}
			kubeProxy.EXPECT().SetPodNetworkCIDRs(botanist.Shoot.Networks.Pods)
		})

		JustBeforeEach(func() {
			kubeProxy.EXPECT().SetKubeconfig([]byte(`apiVersion: v1
clusters:
- cluster:
    server: https://` + expectedServer + `
  name: ` + namespace + `
contexts:
- context:
    cluster: ` + namespace + `
    user: ` + namespace + `
  name: ` + namespace + `
current-context: ` + namespace + `
kind: Config
users:
- name: ` + namespace + `
  user:
    tokenFile: /var/run/secrets/kubernetes.io/serviceaccount/token
`))
		})

		It("should fail when the deploy function fails", func() {
			kubeProxy.EXPECT().SetWorkerPools(gomock.Any())
			kubeProxy.EXPECT().Deploy(ctx).Return(fakeErr)

			Expect(botanist.DeployKubeProxy(ctx)).To(MatchError(fakeErr))
		})

		Context("self-hosted shoot with exposed control plane", func() {
			BeforeEach(func() {
				externalClusterDomain := "external.example.com"
				botanist.Shoot.InternalClusterDomain = nil
				botanist.Shoot.ExternalClusterDomain = &externalClusterDomain
				expectedServer = "api.internal." + externalClusterDomain

				shoot := botanist.Shoot.GetInfo()
				shoot.Spec.CredentialsBindingName = new("credentials")
				shoot.Spec.DNS = &gardencorev1beta1.DNS{Domain: &externalClusterDomain}
				shoot.Spec.Provider.Workers[0].ControlPlane = &gardencorev1beta1.WorkerControlPlane{
					Exposure: &gardencorev1beta1.Exposure{DNS: &gardencorev1beta1.DNSExposure{}},
				}
				botanist.Shoot.SetInfo(shoot)
			})

			It("should use the internal domain pointing to the control plane nodes", func() {
				kubeProxy.EXPECT().SetWorkerPools(gomock.Any())
				kubeProxy.EXPECT().Deploy(ctx)

				Expect(botanist.DeployKubeProxy(ctx)).To(Succeed())
			})
		})

		Context("successful deployment", func() {
			It("with no still existing worker pools", func() {
				kubeProxy.EXPECT().SetWorkerPools(gomock.AssignableToTypeOf([]kubeproxy.WorkerPool{})).DoAndReturn(func(actual []kubeproxy.WorkerPool) {
					verifyWorkerPools(actual, []kubeproxy.WorkerPool{
						{
							Name:              poolName1,
							KubernetesVersion: kubernetesVersionControlPlane,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionControlPlane.String(),
						},
						{
							Name:              poolName2,
							KubernetesVersion: kubernetesVersionPool2,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionPool2.String(),
						},
						{
							Name:              poolName3,
							KubernetesVersion: kubernetesVersionPool3,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionPool3.String(),
						},
					})
				})
				kubeProxy.EXPECT().Deploy(ctx)

				Expect(botanist.DeployKubeProxy(ctx)).To(Succeed())
			})

			It("with a control plane worker pool from worker spec", func() {
				botanist.Shoot.SetInfo(&gardencorev1beta1.Shoot{
					Spec: gardencorev1beta1.ShootSpec{
						Kubernetes: gardencorev1beta1.Kubernetes{
							Version: kubernetesVersionControlPlane.String(),
						},
						Provider: gardencorev1beta1.Provider{
							Workers: []gardencorev1beta1.Worker{
								{
									Name:         poolName1,
									ControlPlane: &gardencorev1beta1.WorkerControlPlane{},
								},
								{
									Name: poolName2,
									Kubernetes: &gardencorev1beta1.WorkerKubernetes{
										Version: new(kubernetesVersionPool2.String()),
									},
								},
							},
						},
					},
				})

				kubeProxy.EXPECT().SetWorkerPools(gomock.AssignableToTypeOf([]kubeproxy.WorkerPool{})).DoAndReturn(func(actual []kubeproxy.WorkerPool) {
					verifyWorkerPools(actual, []kubeproxy.WorkerPool{
						{
							Name:              poolName1,
							KubernetesVersion: kubernetesVersionControlPlane,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionControlPlane.String(),
							ControlPlane:      true,
						},
						{
							Name:              poolName2,
							KubernetesVersion: kubernetesVersionPool2,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionPool2.String(),
							ControlPlane:      false,
						},
					})
				})
				kubeProxy.EXPECT().Deploy(ctx)

				Expect(botanist.DeployKubeProxy(ctx)).To(Succeed())
			})

			It("with still existing worker pools", func() {
				for _, node := range []*corev1.Node{
					{
						ObjectMeta: metav1.ObjectMeta{
							Name: "node1",
							Labels: map[string]string{
								"worker.gardener.cloud/pool":               poolName1,
								"worker.gardener.cloud/kubernetes-version": kubernetesVersionControlPlane.String(),
							},
						},
					},
					{
						ObjectMeta: metav1.ObjectMeta{
							Name: "node2",
							Labels: map[string]string{
								"worker.gardener.cloud/pool":               poolName2,
								"worker.gardener.cloud/kubernetes-version": "1.27.3",
							},
						},
					},
					{
						ObjectMeta: metav1.ObjectMeta{
							Name: "node3",
							Labels: map[string]string{
								"worker.gardener.cloud/pool":               poolName2,
								"worker.gardener.cloud/kubernetes-version": kubernetesVersionPool2.String(),
							},
						},
					},
					{
						ObjectMeta: metav1.ObjectMeta{
							Name: "node4",
							Labels: map[string]string{
								"worker.gardener.cloud/pool":               "pool4",
								"worker.gardener.cloud/kubernetes-version": "1.27.3",
							},
						},
					},
				} {
					Expect(fakeShootClient.Create(ctx, node)).To(Succeed())
				}

				kubeProxy.EXPECT().SetWorkerPools(gomock.AssignableToTypeOf([]kubeproxy.WorkerPool{})).DoAndReturn(func(actual []kubeproxy.WorkerPool) {
					verifyWorkerPools(actual, []kubeproxy.WorkerPool{
						{
							Name:              poolName1,
							KubernetesVersion: kubernetesVersionControlPlane,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionControlPlane.String(),
						},
						{
							Name:              poolName2,
							KubernetesVersion: kubernetesVersionPool2,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionPool2.String(),
						},
						{
							Name:              poolName3,
							KubernetesVersion: kubernetesVersionPool3,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionPool3.String(),
						},
						{
							Name:              poolName2,
							KubernetesVersion: semver.MustParse("1.27.3"),
							Image:             repositoryKubeProxyImage + ":v1.27.3",
						},
						{
							Name:              "pool4",
							KubernetesVersion: semver.MustParse("1.27.3"),
							Image:             repositoryKubeProxyImage + ":v1.27.3",
						},
					})
				})
				kubeProxy.EXPECT().Deploy(ctx)

				Expect(botanist.DeployKubeProxy(ctx)).To(Succeed())
			})

			It("does not treat manually labeled nodes as control plane nodes", func() {
				// A shoot owner can set node-role.kubernetes.io/control-plane on any node.
				// ControlPlane must be derived from the worker spec, not the node label.
				for _, node := range []*corev1.Node{
					{
						ObjectMeta: metav1.ObjectMeta{
							Name: "manually-labeled-node",
							Labels: map[string]string{
								"worker.gardener.cloud/pool":               poolName1,
								"worker.gardener.cloud/kubernetes-version": kubernetesVersionControlPlane.String(),
								"node-role.kubernetes.io/control-plane":    "",
							},
						},
					},
					{
						ObjectMeta: metav1.ObjectMeta{
							Name: "worker-node",
							Labels: map[string]string{
								"worker.gardener.cloud/pool":               poolName2,
								"worker.gardener.cloud/kubernetes-version": kubernetesVersionPool2.String(),
							},
						},
					},
				} {
					Expect(fakeShootClient.Create(ctx, node)).To(Succeed())
				}

				kubeProxy.EXPECT().SetWorkerPools(gomock.AssignableToTypeOf([]kubeproxy.WorkerPool{})).DoAndReturn(func(actual []kubeproxy.WorkerPool) {
					verifyWorkerPools(actual, []kubeproxy.WorkerPool{
						{
							Name:              poolName1,
							KubernetesVersion: kubernetesVersionControlPlane,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionControlPlane.String(),
							ControlPlane:      false,
						},
						{
							Name:              poolName2,
							KubernetesVersion: kubernetesVersionPool2,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionPool2.String(),
							ControlPlane:      false,
						},
						{
							Name:              poolName3,
							KubernetesVersion: kubernetesVersionPool3,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionPool3.String(),
						},
					})
				})
				kubeProxy.EXPECT().Deploy(ctx)

				Expect(botanist.DeployKubeProxy(ctx)).To(Succeed())
			})

			It("preserves ControlPlane for a control plane pool during rolling kubernetes upgrade", func() {
				botanist.Shoot.SetInfo(&gardencorev1beta1.Shoot{
					Spec: gardencorev1beta1.ShootSpec{
						Kubernetes: gardencorev1beta1.Kubernetes{
							Version: kubernetesVersionControlPlane.String(),
						},
						Provider: gardencorev1beta1.Provider{
							Workers: []gardencorev1beta1.Worker{
								{
									Name:         poolName1,
									ControlPlane: &gardencorev1beta1.WorkerControlPlane{},
								},
								{
									Name: poolName2,
									Kubernetes: &gardencorev1beta1.WorkerKubernetes{
										Version: new(kubernetesVersionPool2.String()),
									},
								},
							},
						},
					},
				})

				// A node in the control plane pool at a newer version (rolling upgrade scenario).
				newVersion := semver.MustParse("1.36.0")
				for _, node := range []*corev1.Node{
					{
						ObjectMeta: metav1.ObjectMeta{
							Name: "cp-node-new-version",
							Labels: map[string]string{
								"worker.gardener.cloud/pool":               poolName1,
								"worker.gardener.cloud/kubernetes-version": newVersion.String(),
							},
						},
					},
					{
						ObjectMeta: metav1.ObjectMeta{
							Name: "worker-node",
							Labels: map[string]string{
								"worker.gardener.cloud/pool":               poolName2,
								"worker.gardener.cloud/kubernetes-version": kubernetesVersionPool2.String(),
							},
						},
					},
				} {
					Expect(fakeShootClient.Create(ctx, node)).To(Succeed())
				}

				kubeProxy.EXPECT().SetWorkerPools(gomock.AssignableToTypeOf([]kubeproxy.WorkerPool{})).DoAndReturn(func(actual []kubeproxy.WorkerPool) {
					verifyWorkerPools(actual, []kubeproxy.WorkerPool{
						{
							Name:              poolName1,
							KubernetesVersion: kubernetesVersionControlPlane,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionControlPlane.String(),
							ControlPlane:      true,
						},
						{
							Name:              poolName1,
							KubernetesVersion: newVersion,
							Image:             repositoryKubeProxyImage + ":v" + newVersion.String(),
							ControlPlane:      true,
						},
						{
							Name:              poolName2,
							KubernetesVersion: kubernetesVersionPool2,
							Image:             repositoryKubeProxyImage + ":v" + kubernetesVersionPool2.String(),
							ControlPlane:      false,
						},
					})
				})
				kubeProxy.EXPECT().Deploy(ctx)

				Expect(botanist.DeployKubeProxy(ctx)).To(Succeed())
			})
		})
	})
})

func verifyWorkerPools(expected, actual []kubeproxy.WorkerPool) {
	getSortFn := func(slice []kubeproxy.WorkerPool) func(i, j int) bool {
		return func(i, j int) bool {
			if slice[i].Name < slice[j].Name {
				return true
			}
			if slice[i].Name > slice[j].Name {
				return false
			}
			return slice[i].KubernetesVersion.String() < slice[j].KubernetesVersion.String()
		}
	}

	sort.Slice(actual, getSortFn(actual))
	sort.Slice(expected, getSortFn(expected))

	Expect(actual).To(Equal(expected))
}
