// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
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
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	. "github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	seedpkg "github.com/gardener/gardener/pkg/gardenlet/operation/seed"
	shootpkg "github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	fakesecretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager/fake"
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

	Describe("#ShootUsesL7LoadBalancing", func() {
		var shoot *gardencorev1beta1.Shoot

		BeforeEach(func() {
			shoot = botanist.Shoot.GetInfo()
		})

		Context("when the load-balancing mode is set", func() {
			It("should return true for mode L7", func() {
				shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{Exposure: &gardencorev1beta1.ControlPlaneExposure{LoadBalancingMode: new(gardencorev1beta1.LoadBalancingL7)}}
				botanist.Shoot.SetInfo(shoot)

				Expect(botanist.ShootUsesL7LoadBalancing()).To(BeTrue())
			})

			It("should return false for mode L4", func() {
				shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{Exposure: &gardencorev1beta1.ControlPlaneExposure{LoadBalancingMode: new(gardencorev1beta1.LoadBalancingL4)}}
				botanist.Shoot.SetInfo(shoot)

				Expect(botanist.ShootUsesL7LoadBalancing()).To(BeFalse())
			})
		})

		Context("when the control plane exposure is not set yet (migration path)", func() {
			It("should return true for a regular shoot", func() {
				botanist.Shoot.SetInfo(shoot)

				Expect(botanist.ShootUsesL7LoadBalancing()).To(BeTrue())
			})

			It("should return true for a regular shoot with control plane but without exposure", func() {
				shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{}
				botanist.Shoot.SetInfo(shoot)

				Expect(botanist.ShootUsesL7LoadBalancing()).To(BeTrue())
			})

			It("should return false when the disable-istio-tls-termination annotation is true", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.ShootDisableIstioTLSTermination, "true")
				botanist.Shoot.SetInfo(shoot)

				Expect(botanist.ShootUsesL7LoadBalancing()).To(BeFalse())
			})

			It("should return true when the disable-istio-tls-termination annotation is false", func() {
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, v1beta1constants.ShootDisableIstioTLSTermination, "false")
				botanist.Shoot.SetInfo(shoot)

				Expect(botanist.ShootUsesL7LoadBalancing()).To(BeTrue())
			})

			It("should return false for a self-hosted shoot", func() {
				shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{ControlPlane: &gardencorev1beta1.WorkerControlPlane{}}}
				botanist.Shoot.SetInfo(shoot)

				Expect(botanist.ShootUsesL7LoadBalancing()).To(BeFalse())
			})
		})
	})
})
