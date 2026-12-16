// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package loadbalancing

import (
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	istionetworkingv1alpha3 "istio.io/client-go/pkg/apis/networking/v1alpha3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/component/kubernetes/apiserverexposure"
	. "github.com/gardener/gardener/test/e2e/gardener"
	"github.com/gardener/gardener/test/e2e/gardener/shoot/internal/inclusterclient"
)

// VerifyLoadBalancingModeSwitch verifies the current load-balancing mode of the shoot kube-apiserver in the shoot spec,
// switches it to the other mode and back to the original one. After each update, it waits until the shoot is reconciled
// and healthy, and verifies the load-balancing mode deployed in the seed and the connectivity to the API server.
func VerifyLoadBalancingModeSwitch(tc *ShootContext, waitForShootToBeReconciledAndHealthy func(tc *ShootContext)) {
	GinkgoHelper()

	// Spec names are evaluated when the spec tree is built, hence the original mode is derived from the defaulted shoot
	// definition and verified against the actual shoot spec in the first spec.
	originalMode := defaultedLoadBalancingMode(tc.Shoot)
	otherMode := gardencorev1beta1.LoadBalancingL7
	if originalMode == gardencorev1beta1.LoadBalancingL7 {
		otherMode = gardencorev1beta1.LoadBalancingL4
	}

	Describe("switching kube-apiserver load-balancing mode", Ordered, func() {
		It(fmt.Sprintf("Verify load-balancing mode %s in shoot spec", originalMode), func(ctx SpecContext) {
			Eventually(ctx, tc.GardenKomega.Get(tc.Shoot)).Should(Succeed())
			Expect(tc.Shoot.Spec.ControlPlane).NotTo(BeNil())
			Expect(tc.Shoot.Spec.ControlPlane.Exposure).NotTo(BeNil())
			Expect(tc.Shoot.Spec.ControlPlane.Exposure.LoadBalancingMode).To(PointTo(Equal(originalMode)))
		}, SpecTimeout(time.Minute))

		verifyLoadBalancingMode(tc, originalMode)

		for _, mode := range []gardencorev1beta1.LoadBalancingMode{otherMode, originalMode} {
			It(fmt.Sprintf("Switch load-balancing mode to %s", mode), func(ctx SpecContext) {
				Eventually(ctx, tc.GardenKomega.Update(tc.Shoot, func() {
					tc.Shoot.Spec.ControlPlane.Exposure = &gardencorev1beta1.ControlPlaneExposure{LoadBalancingMode: &mode}
				})).Should(Succeed())
			}, SpecTimeout(time.Minute))

			waitForShootToBeReconciledAndHealthy(tc)
			verifyLoadBalancingMode(tc, mode)
		}
	})
}

func defaultedLoadBalancingMode(shoot *gardencorev1beta1.Shoot) gardencorev1beta1.LoadBalancingMode {
	defaultedShoot := shoot.DeepCopy()
	gardencorev1beta1.SetObjectDefaults_Shoot(defaultedShoot)
	return ptr.Deref(defaultedShoot.Spec.ControlPlane.Exposure.LoadBalancingMode, "")
}

func verifyLoadBalancingMode(tc *ShootContext, mode gardencorev1beta1.LoadBalancingMode) {
	GinkgoHelper()

	Describe(fmt.Sprintf("with load-balancing mode %s", mode), func() {
		// L7 load balancing is active when the `kube-apiserver-mtls` service exists in the control plane namespace.
		It("should deploy the load-balancing mode in the seed", func(ctx SpecContext) {
			Eventually(ctx, func(g Gomega) {
				err := tc.SeedClient.Get(ctx, client.ObjectKey{Name: "kube-apiserver-mtls", Namespace: tc.Shoot.Status.TechnicalID}, &corev1.Service{})
				if mode == gardencorev1beta1.LoadBalancingL7 {
					g.Expect(err).NotTo(HaveOccurred())
				} else {
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue(), "expected kube-apiserver-mtls service to be absent, got: %v", err)
				}
			}).Should(Succeed())
		}, SpecTimeout(time.Minute))

		// With L7 load balancing, the `kube-apiserver-sni` managed resource deploys the envoy filters for TLS termination
		// (and for apiserver-proxy if the shoot has workers) to the istio ingress gateway namespaces.
		It("should configure the istio ingress gateway for the load-balancing mode", func(ctx SpecContext) {
			var (
				technicalID                   = tc.Shoot.Status.TechnicalID
				envoyFilterNameTLSTermination = technicalID + apiserverexposure.IstioTLSTerminationEnvoyFilterSuffix
				envoyFilterNameAPIServerProxy = technicalID + "-apiserver-proxy"
				shootEnvoyFilterNames         = sets.New(envoyFilterNameTLSTermination, envoyFilterNameAPIServerProxy)
				expectedEnvoyFilterNames      = sets.New[string]()
			)

			if mode == gardencorev1beta1.LoadBalancingL7 {
				expectedEnvoyFilterNames.Insert(envoyFilterNameTLSTermination)
				if !v1beta1helper.IsWorkerless(tc.Shoot) {
					expectedEnvoyFilterNames.Insert(envoyFilterNameAPIServerProxy)
				}
			}

			Eventually(ctx, func(g Gomega) {
				err := tc.SeedClient.Get(ctx, client.ObjectKey{Name: "kube-apiserver-sni", Namespace: technicalID}, &resourcesv1alpha1.ManagedResource{})
				if mode == gardencorev1beta1.LoadBalancingL7 {
					g.Expect(err).NotTo(HaveOccurred())
				} else {
					g.Expect(apierrors.IsNotFound(err)).To(BeTrue(), "expected kube-apiserver-sni managed resource to be absent, got: %v", err)
				}

				envoyFilterList := &istionetworkingv1alpha3.EnvoyFilterList{}
				g.Expect(tc.SeedClient.List(ctx, envoyFilterList)).To(Succeed())

				actualEnvoyFilterNames := sets.New[string]()
				for _, envoyFilter := range envoyFilterList.Items {
					if shootEnvoyFilterNames.Has(envoyFilter.Name) {
						g.Expect(envoyFilter.Namespace).To(HavePrefix("istio-ingress"), "for envoy filter %s", client.ObjectKeyFromObject(envoyFilter))
						actualEnvoyFilterNames.Insert(envoyFilter.Name)
					}
				}
				g.Expect(sets.List(actualEnvoyFilterNames)).To(ConsistOf(sets.List(expectedEnvoyFilterNames)))
			}).Should(Succeed())
		}, SpecTimeout(time.Minute))

		It("should be able to talk to API server", func(ctx SpecContext) {
			Eventually(ctx, tc.ShootKomega.Get(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: metav1.NamespaceSystem}})).Should(Succeed())
		}, SpecTimeout(time.Minute))

		if !v1beta1helper.IsWorkerless(tc.Shoot) {
			inclusterclient.VerifyInClusterAccessToAPIServer(tc)
		}
	})
}
