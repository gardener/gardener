// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	istioapinetworkingv1beta1 "istio.io/api/networking/v1beta1"
	istionetworkingv1beta1 "istio.io/client-go/pkg/apis/networking/v1beta1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/client/kubernetes/fake"
	"github.com/gardener/gardener/pkg/component/kubernetes/apiserver"
	kubeapiserverexposure "github.com/gardener/gardener/pkg/component/kubernetes/apiserverexposure"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	. "github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	seedpkg "github.com/gardener/gardener/pkg/gardenlet/operation/seed"
	shootpkg "github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	fakesecretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager/fake"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("KubeAPIServerExposure", func() {
	var (
		botanist *Botanist
	)

	BeforeEach(func() {
		botanist = &Botanist{
			Operation: &operation.Operation{
				Config: &gardenletconfigv1alpha1.GardenletConfiguration{
					SNI: &gardenletconfigv1alpha1.SNI{
						Ingress: &gardenletconfigv1alpha1.SNIIngress{
							Namespace:   new(v1beta1constants.DefaultSNIIngressNamespace),
							ServiceName: new(v1beta1constants.DefaultSNIIngressServiceName),
							Labels: map[string]string{
								v1beta1constants.LabelApp: v1beta1constants.DefaultIngressGatewayAppLabelValue,
								"istio":                   "ingressgateway",
							},
						},
					},
				},
				Shoot: &shootpkg.Shoot{
					ControlPlaneNamespace: "shoot--foo--bar",
					Components: &shootpkg.Components{
						ControlPlane: &shootpkg.ControlPlane{},
					},
				},
			},
		}
		botanist.Shoot.SetInfo(&gardencorev1beta1.Shoot{
			Spec: gardencorev1beta1.ShootSpec{
				Networking: &gardencorev1beta1.Networking{
					IPFamilies: []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv4},
				},
			},
		})
		botanist.Seed = &seedpkg.Seed{}
		botanist.Seed.SetInfo(&gardencorev1beta1.Seed{})

		botanist.SeedClientSet = fake.NewClientSetBuilder().WithClient(fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()).Build()
		Expect(botanist.SeedClientSet.Client().Create(context.TODO(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: botanist.Shoot.ControlPlaneNamespace}})).To(Succeed())

		botanist.SecretsManager = fakesecretsmanager.New(botanist.SeedClientSet.Client(), botanist.Shoot.ControlPlaneNamespace)
	})

	Describe("#CleanupKubeAPIServerLoadBalancingServices", func() {
		newService := func(name string) *corev1.Service {
			return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: botanist.Shoot.ControlPlaneNamespace}}
		}

		It("should delete the mTLS and connection upgrade services but keep the default service", func() {
			defaultService := newService(v1beta1constants.DeploymentNameKubeAPIServer)
			mutualTLSService := newService(v1beta1constants.DeploymentNameKubeAPIServer + kubeapiserverexposure.MutualTLSServiceNameSuffix)
			connectionUpgradeService := newService(v1beta1constants.DeploymentNameKubeAPIServer + kubeapiserverexposure.ConnectionUpgradeServiceNameSuffix)

			for _, service := range []*corev1.Service{defaultService, mutualTLSService, connectionUpgradeService} {
				Expect(botanist.SeedClientSet.Client().Create(context.TODO(), service)).To(Succeed())
			}

			Expect(botanist.CleanupKubeAPIServerLoadBalancingServices(context.TODO())).To(Succeed())

			Expect(botanist.SeedClientSet.Client().Get(context.TODO(), client.ObjectKeyFromObject(mutualTLSService), mutualTLSService)).To(BeNotFoundError())
			Expect(botanist.SeedClientSet.Client().Get(context.TODO(), client.ObjectKeyFromObject(connectionUpgradeService), connectionUpgradeService)).To(BeNotFoundError())
			Expect(botanist.SeedClientSet.Client().Get(context.TODO(), client.ObjectKeyFromObject(defaultService), defaultService)).To(Succeed())
		})

		It("should succeed when the services do not exist", func() {
			Expect(botanist.CleanupKubeAPIServerLoadBalancingServices(context.TODO())).To(Succeed())
		})
	})

	Describe("#DefaultKubeAPIServerSNI", func() {
		It("should destroy the SNI resources when deployed", func() {
			gateway := &istionetworkingv1beta1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: v1beta1constants.DeploymentNameKubeAPIServer, Namespace: botanist.Shoot.ControlPlaneNamespace}}
			Expect(botanist.SeedClientSet.Client().Create(context.TODO(), gateway)).To(Succeed())

			Expect(botanist.DefaultKubeAPIServerSNI().Deploy(context.TODO())).To(Succeed())

			Expect(botanist.SeedClientSet.Client().Get(context.TODO(), client.ObjectKeyFromObject(gateway), gateway)).To(BeNotFoundError())
		})
	})

	Describe("#DefaultKubeAPIServerService cluster IP mapping", func() {
		BeforeEach(func() {
			Expect(botanist.SeedClientSet.Client().Create(context.TODO(), &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      v1beta1constants.DefaultSNIIngressServiceName,
					Namespace: v1beta1constants.DefaultSNIIngressNamespace,
				},
				Status: corev1.ServiceStatus{
					LoadBalancer: corev1.LoadBalancerStatus{
						Ingress: []corev1.LoadBalancerIngress{{IP: "1.2.3.4"}},
					},
				},
			})).To(Succeed())
		})

		DescribeTable("should map the cluster IP of the kube-apiserver service",
			func(clusterIPs []string, ipFamilies []gardencorev1beta1.IPFamily, expectedClusterIP string) {
				shoot := botanist.Shoot.GetInfo()
				shoot.Spec.Networking.IPFamilies = ipFamilies
				botanist.Shoot.SetInfo(shoot)

				Expect(botanist.SeedClientSet.Client().Create(context.TODO(), &corev1.Service{
					ObjectMeta: metav1.ObjectMeta{
						Name:      v1beta1constants.DeploymentNameKubeAPIServer,
						Namespace: botanist.Shoot.ControlPlaneNamespace,
					},
					Spec: corev1.ServiceSpec{
						ClusterIPs: clusterIPs,
					},
				})).To(Succeed())

				Expect(botanist.DefaultKubeAPIServerService().Deploy(context.TODO())).To(Succeed())

				Expect(botanist.APIServerClusterIP).To(Equal(expectedClusterIP))
			},

			Entry("IPv4 cluster IP in IPv4 shoot", []string{"10.1.2.3"}, []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv4}, "240.1.2.3"),
			Entry("IPv4 cluster IP in shoot preferring IPv6", []string{"10.1.2.3"}, []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv6, gardencorev1beta1.IPFamilyIPv4}, "64:ff9b:1::10.1.2.3"),
			Entry("IPv6 cluster IP in IPv6 shoot", []string{"fd00::1"}, []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv6}, "fd00::1"),
			Entry("IPv6 and IPv4 cluster IPs in IPv4 shoot", []string{"fd00::1", "10.1.2.3"}, []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv4}, "240.1.2.3"),
			Entry("IPv6 and IPv4 cluster IPs in dual-stack shoot preferring IPv6", []string{"fd00::1", "10.1.2.3"}, []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv6, gardencorev1beta1.IPFamilyIPv4}, "fd00::1"),
			Entry("only IPv6 cluster IP in IPv4 shoot", []string{"fd00::1"}, []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv4}, "fd00::1"),
		)
	})

	Describe("#DefaultKubeAPIServerService and #CleanupStaleIstioIngressNamespacesOfKubeAPIServerServices", func() {
		var service *corev1.Service

		BeforeEach(func() {
			botanist.Shoot.InternalClusterDomain = new("internal.foo.bar")

			service = &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:        v1beta1constants.DeploymentNameKubeAPIServer,
					Namespace:   botanist.Shoot.ControlPlaneNamespace,
					Annotations: map[string]string{"networking.istio.io/exportTo": "istio-ingress--1"},
				},
				Spec: corev1.ServiceSpec{
					ClusterIPs: []string{"10.0.0.1"},
				},
			}
			Expect(botanist.SeedClientSet.Client().Create(context.TODO(), service)).To(Succeed())

			Expect(botanist.SeedClientSet.Client().Create(context.TODO(), &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      v1beta1constants.DefaultSNIIngressServiceName,
					Namespace: v1beta1constants.DefaultSNIIngressNamespace,
				},
				Status: corev1.ServiceStatus{
					LoadBalancer: corev1.LoadBalancerStatus{
						Ingress: []corev1.LoadBalancerIngress{{IP: "1.2.3.4"}},
					},
				},
			})).To(Succeed())
		})

		It("should retain the previous Istio ingress namespace until the stale namespaces are cleaned up", func() {
			Expect(botanist.DefaultKubeAPIServerService().Deploy(context.TODO())).To(Succeed())
			Expect(botanist.SeedClientSet.Client().Get(context.TODO(), client.ObjectKeyFromObject(service), service)).To(Succeed())
			Expect(service.Annotations).To(HaveKeyWithValue("networking.istio.io/exportTo", v1beta1constants.DefaultSNIIngressNamespace+",istio-ingress--1"))

			Expect(botanist.CleanupStaleIstioIngressNamespacesOfKubeAPIServerServices(context.TODO())).To(Succeed())
			Expect(botanist.SeedClientSet.Client().Get(context.TODO(), client.ObjectKeyFromObject(service), service)).To(Succeed())
			Expect(service.Annotations).To(HaveKeyWithValue("networking.istio.io/exportTo", v1beta1constants.DefaultSNIIngressNamespace))
		})
	})

	Describe("#setAPIServerServiceClusterIPs", func() {
		BeforeEach(func() {
			botanist.Shoot.InternalClusterDomain = new("internal.foo.bar")

			By("Create secrets managed outside of this function for which secretsmanager.Get() will be called")
			for _, name := range []string{
				v1beta1constants.SecretNameCACluster,
				v1beta1constants.SecretNameCAClient,
				apiserver.SecretNameServerCert + "-current",
			} {
				Expect(botanist.SeedClientSet.Client().Create(context.TODO(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: botanist.Shoot.ControlPlaneNamespace}})).To(Succeed())
			}

			Expect(botanist.SeedClientSet.Client().Create(context.TODO(), &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      v1beta1constants.DeploymentNameKubeAPIServer,
					Namespace: botanist.Shoot.ControlPlaneNamespace,
				},
				Spec: corev1.ServiceSpec{
					ClusterIPs: []string{"10.0.0.1"},
				},
			})).To(Succeed())

			Expect(botanist.SeedClientSet.Client().Create(context.TODO(), &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      v1beta1constants.DefaultSNIIngressServiceName,
					Namespace: v1beta1constants.DefaultSNIIngressNamespace,
				},
				Status: corev1.ServiceStatus{
					LoadBalancer: corev1.LoadBalancerStatus{
						Ingress: []corev1.LoadBalancerIngress{{IP: "1.2.3.4"}},
					},
				},
			})).To(Succeed())
		})

		DescribeTable("should apply the TLS min version of the kube-apiserver to the gateway",
			func(kubeAPIServerConfig *gardencorev1beta1.KubeAPIServerConfig, expectedMinProtocolVersion istioapinetworkingv1beta1.ServerTLSSettings_TLSProtocol) {
				shoot := botanist.Shoot.GetInfo()
				shoot.Spec.Kubernetes.KubeAPIServer = kubeAPIServerConfig
				botanist.Shoot.SetInfo(shoot)

				Expect(botanist.DefaultKubeAPIServerService().Deploy(context.TODO())).To(Succeed())
				Expect(botanist.Shoot.Components.ControlPlane.KubeAPIServerSNI.Deploy(context.TODO())).To(Succeed())

				gateway := &istionetworkingv1beta1.Gateway{}
				Expect(botanist.SeedClientSet.Client().Get(context.TODO(), client.ObjectKey{Namespace: botanist.Shoot.ControlPlaneNamespace, Name: v1beta1constants.DeploymentNameKubeAPIServer}, gateway)).To(Succeed())
				Expect(gateway.Spec.Servers).To(HaveLen(1))
				Expect(gateway.Spec.Servers[0].Tls.MinProtocolVersion).To(Equal(expectedMinProtocolVersion))
			},

			Entry("no kube-apiserver config", nil, istioapinetworkingv1beta1.ServerTLSSettings_TLS_AUTO),
			Entry("no TLS min version", &gardencorev1beta1.KubeAPIServerConfig{}, istioapinetworkingv1beta1.ServerTLSSettings_TLS_AUTO),
			Entry("TLS 1.2", &gardencorev1beta1.KubeAPIServerConfig{TLSMinVersion: new("VersionTLS12")}, istioapinetworkingv1beta1.ServerTLSSettings_TLSV1_2),
			Entry("TLS 1.3", &gardencorev1beta1.KubeAPIServerConfig{TLSMinVersion: new("VersionTLS13")}, istioapinetworkingv1beta1.ServerTLSSettings_TLSV1_3),
		)

		It("should not panic when ExternalClusterDomain is nil", func() {
			botanist.Shoot.ExternalClusterDomain = nil

			Expect(botanist.DefaultKubeAPIServerService().Deploy(context.TODO())).To(Succeed())

			Expect(botanist.Shoot.Components.ControlPlane.KubeAPIServerSNI).NotTo(BeNil())

			// We call Deploy to trigger the valuesFunc and ensure it doesn't panic.
			Expect(botanist.Shoot.Components.ControlPlane.KubeAPIServerSNI.Deploy(context.TODO())).To(Succeed())
		})

		It("should route the prior external domain while a domain migration is running", func() {
			botanist.Shoot.ExternalClusterDomain = new("external.foo.bar")
			botanist.Shoot.PriorExternalClusterDomain = new("prior.foo.bar")

			Expect(botanist.DefaultKubeAPIServerService().Deploy(context.TODO())).To(Succeed())
			Expect(botanist.Shoot.Components.ControlPlane.KubeAPIServerSNI.Deploy(context.TODO())).To(Succeed())

			gateway := &istionetworkingv1beta1.Gateway{}
			Expect(botanist.SeedClientSet.Client().Get(context.TODO(), client.ObjectKey{Namespace: botanist.Shoot.ControlPlaneNamespace, Name: v1beta1constants.DeploymentNameKubeAPIServer}, gateway)).To(Succeed())
			Expect(gateway.Spec.Servers).NotTo(BeEmpty())
			Expect(gateway.Spec.Servers[0].Hosts).To(ConsistOf("api.internal.foo.bar", "api.external.foo.bar", "api.prior.foo.bar"))
		})

		It("should not panic when ExternalClusterDomain is not nil", func() {
			botanist.Shoot.ExternalClusterDomain = new("external.foo.bar")

			Expect(botanist.DefaultKubeAPIServerService().Deploy(context.TODO())).To(Succeed())

			Expect(botanist.Shoot.Components.ControlPlane.KubeAPIServerSNI).NotTo(BeNil())

			// We call Deploy to trigger the valuesFunc and ensure it doesn't panic.
			Expect(botanist.Shoot.Components.ControlPlane.KubeAPIServerSNI.Deploy(context.TODO())).To(Succeed())
		})
	})
})
