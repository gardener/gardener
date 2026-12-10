// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package kubeapiserverendpoints_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	resourcemanagerclient "github.com/gardener/gardener/pkg/resourcemanager/client"
	. "github.com/gardener/gardener/pkg/resourcemanager/controller/kubeapiserverendpoints"
)

var _ = Describe("Reconciler", func() {
	var (
		ctx             = context.Background()
		sourceNamespace = "shoot--foo--bar"
		req             = reconcile.Request{NamespacedName: types.NamespacedName{Namespace: corev1.NamespaceDefault, Name: "kubernetes"}}

		sourceClient client.Client
		targetClient client.Client
		reconciler   *Reconciler
	)

	createKubeAPIServerPod := func(name string, ready, terminating bool, args ...string) {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: sourceNamespace,
				Name:      name,
				Labels: map[string]string{
					"app":  "kubernetes",
					"role": "apiserver",
				},
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name: "kube-apiserver",
					Args: args,
				}},
			},
		}
		if ready {
			pod.Status.Conditions = []corev1.PodCondition{{
				Type:   corev1.PodReady,
				Status: corev1.ConditionTrue,
			}}
		}
		if terminating {
			pod.Finalizers = []string{"test-finalizer"}
		}
		ExpectWithOffset(1, sourceClient.Create(ctx, pod)).To(Succeed())
		if terminating {
			ExpectWithOffset(1, sourceClient.Delete(ctx, pod)).To(Succeed())
		}
	}

	BeforeEach(func() {
		sourceClient = fakeclient.NewClientBuilder().WithScheme(resourcemanagerclient.SourceScheme).Build()
		targetClient = fakeclient.NewClientBuilder().WithScheme(resourcemanagerclient.TargetScheme).Build()
		reconciler = &Reconciler{
			SourceClient:    sourceClient,
			TargetClient:    targetClient,
			SourceNamespace: sourceNamespace,
		}
	})

	It("should create default/kubernetes Endpoints and EndpointSlice for ready IPv4 kube-apiserver pods sharing an advertise-address", func() {
		createKubeAPIServerPod("kube-apiserver-1", true, false, "--advertise-address=240.168.102.23", "--endpoint-reconciler-type=none", "--secure-port=443")
		createKubeAPIServerPod("kube-apiserver-2", true, false, "--advertise-address=240.168.102.23", "--endpoint-reconciler-type=none", "--secure-port=443")

		result, err := reconciler.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())
		Expect(result).To(Equal(reconcile.Result{}))

		endpoints := &corev1.Endpoints{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpoints)).To(Succeed())
		Expect(endpoints.Labels).To(HaveKeyWithValue(discoveryv1.LabelSkipMirror, "true"))
		Expect(endpoints.Subsets).To(Equal([]corev1.EndpointSubset{{
			Addresses: []corev1.EndpointAddress{{IP: "240.168.102.23"}},
			Ports: []corev1.EndpointPort{{
				Name:     "https",
				Port:     443,
				Protocol: corev1.ProtocolTCP,
			}},
		}}))

		endpointSlice := &discoveryv1.EndpointSlice{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpointSlice)).To(Succeed())
		Expect(endpointSlice.Labels).To(And(
			HaveKeyWithValue(discoveryv1.LabelServiceName, "kubernetes"),
			HaveKeyWithValue(discoveryv1.LabelManagedBy, "gardener-resource-manager.gardener.cloud"),
		))
		Expect(endpointSlice.AddressType).To(Equal(discoveryv1.AddressTypeIPv4))
		Expect(endpointSlice.Endpoints).To(Equal([]discoveryv1.Endpoint{{
			Addresses:  []string{"240.168.102.23"},
			Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
		}}))
		Expect(endpointSlice.Ports).To(Equal([]discoveryv1.EndpointPort{{
			Name:     new("https"),
			Port:     new(int32(443)),
			Protocol: new(corev1.ProtocolTCP),
		}}))
	})

	It("should keep endpoints intact during rollout restart when old pod is terminating and new pod is ready", func() {
		createKubeAPIServerPod("kube-apiserver-old", true, true, "--advertise-address=240.168.102.23", "--endpoint-reconciler-type=none")
		createKubeAPIServerPod("kube-apiserver-new", true, false, "--advertise-address=240.168.102.23", "--endpoint-reconciler-type=none")

		_, err := reconciler.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())

		endpointSlice := &discoveryv1.EndpointSlice{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpointSlice)).To(Succeed())
		Expect(endpointSlice.Endpoints).To(HaveLen(1))
		Expect(endpointSlice.Endpoints[0].Addresses).To(Equal([]string{"240.168.102.23"}))
	})

	It("should support IPv6 advertise-address and two-arg flag syntax", func() {
		createKubeAPIServerPod("kube-apiserver-1", true, false, "--advertise-address", "64:ff9b:1::10.0.0.1", "--endpoint-reconciler-type", "none", "--secure-port", "6443")

		_, err := reconciler.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())

		endpoints := &corev1.Endpoints{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpoints)).To(Succeed())
		Expect(endpoints.Subsets).To(Equal([]corev1.EndpointSubset{{
			Addresses: []corev1.EndpointAddress{{IP: "64:ff9b:1::a00:1"}},
			Ports: []corev1.EndpointPort{{
				Name:     "https",
				Port:     6443,
				Protocol: corev1.ProtocolTCP,
			}},
		}}))

		endpointSlice := &discoveryv1.EndpointSlice{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpointSlice)).To(Succeed())
		Expect(endpointSlice.AddressType).To(Equal(discoveryv1.AddressTypeIPv6))
		Expect(endpointSlice.Endpoints).To(Equal([]discoveryv1.Endpoint{{
			Addresses:  []string{"64:ff9b:1::a00:1"},
			Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
		}}))
		Expect(endpointSlice.Ports).To(Equal([]discoveryv1.EndpointPort{{
			Name:     new("https"),
			Port:     new(int32(6443)),
			Protocol: new(corev1.ProtocolTCP),
		}}))
	})

	It("should clear Endpoints and EndpointSlice when 0 kube-apiserver pods are ready while preserving AddressType", func() {
		Expect(targetClient.Create(ctx, &corev1.Endpoints{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: corev1.NamespaceDefault,
				Name:      "kubernetes",
				Labels:    map[string]string{discoveryv1.LabelSkipMirror: "true"},
			},
			Subsets: []corev1.EndpointSubset{{
				Addresses: []corev1.EndpointAddress{{IP: "240.168.102.23"}},
			}},
		})).To(Succeed())
		Expect(targetClient.Create(ctx, &discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: corev1.NamespaceDefault,
				Name:      "kubernetes",
				Labels:    map[string]string{discoveryv1.LabelServiceName: "kubernetes"},
			},
			AddressType: discoveryv1.AddressTypeIPv4,
			Endpoints: []discoveryv1.Endpoint{{
				Addresses:  []string{"240.168.102.23"},
				Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
			}},
		})).To(Succeed())

		// Only a not-ready pod and a terminating pod exist.
		createKubeAPIServerPod("kube-apiserver-not-ready", false, false, "--advertise-address=240.168.102.23", "--endpoint-reconciler-type=none")
		createKubeAPIServerPod("kube-apiserver-terminating", true, true, "--advertise-address=240.168.102.23", "--endpoint-reconciler-type=none")

		_, err := reconciler.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())

		endpoints := &corev1.Endpoints{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpoints)).To(Succeed())
		Expect(endpoints.Subsets).To(BeEmpty())

		endpointSlice := &discoveryv1.EndpointSlice{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpointSlice)).To(Succeed())
		Expect(endpointSlice.AddressType).To(Equal(discoveryv1.AddressTypeIPv4))
		Expect(endpointSlice.Endpoints).To(BeEmpty())
		Expect(endpointSlice.Ports).To(BeEmpty())
		Expect(endpointSlice.Labels).To(HaveKeyWithValue(discoveryv1.LabelManagedBy, "gardener-resource-manager.gardener.cloud"))
	})

	It("should not create an EndpointSlice when 0 pods are ready and none exists yet", func() {
		_, err := reconciler.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())

		endpointSlice := &discoveryv1.EndpointSlice{}
		err = targetClient.Get(ctx, req.NamespacedName, endpointSlice)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
	})

	It("should recreate EndpointSlice when AddressType changes from IPv4 to IPv6", func() {
		Expect(targetClient.Create(ctx, &discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: corev1.NamespaceDefault,
				Name:      "kubernetes",
				Labels:    map[string]string{discoveryv1.LabelServiceName: "kubernetes"},
			},
			AddressType: discoveryv1.AddressTypeIPv4,
			Endpoints: []discoveryv1.Endpoint{{
				Addresses:  []string{"240.168.102.23"},
				Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
			}},
		})).To(Succeed())

		createKubeAPIServerPod("kube-apiserver-1", true, false, "--advertise-address=64:ff9b:1::10.0.0.1", "--endpoint-reconciler-type=none")

		_, err := reconciler.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())

		endpointSlice := &discoveryv1.EndpointSlice{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpointSlice)).To(Succeed())
		Expect(endpointSlice.AddressType).To(Equal(discoveryv1.AddressTypeIPv6))
		Expect(endpointSlice.Endpoints).To(Equal([]discoveryv1.Endpoint{{
			Addresses:  []string{"64:ff9b:1::a00:1"},
			Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
		}}))
	})

	It("should return an error and not clear endpoints if ready pods have no valid --advertise-address", func() {
		Expect(targetClient.Create(ctx, &discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: corev1.NamespaceDefault,
				Name:      "kubernetes",
				Labels:    map[string]string{discoveryv1.LabelServiceName: "kubernetes"},
			},
			AddressType: discoveryv1.AddressTypeIPv4,
			Endpoints: []discoveryv1.Endpoint{{
				Addresses:  []string{"240.168.102.23"},
				Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
			}},
		})).To(Succeed())

		createKubeAPIServerPod("kube-apiserver-1", true, false, "--endpoint-reconciler-type=none", "--secure-port=443")

		_, err := reconciler.Reconcile(ctx, req)
		Expect(err).To(MatchError(ContainSubstring("none has a valid --advertise-address flag")))

		endpointSlice := &discoveryv1.EndpointSlice{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpointSlice)).To(Succeed())
		Expect(endpointSlice.Endpoints).To(HaveLen(1))
	})

	It("should skip reconciliation when ready kube-apiserver pods do not have --endpoint-reconciler-type=none", func() {
		createKubeAPIServerPod("kube-apiserver-1", true, false, "--advertise-address=240.168.102.23", "--secure-port=443")

		_, err := reconciler.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())

		endpoints := &corev1.Endpoints{}
		Expect(apierrors.IsNotFound(targetClient.Get(ctx, req.NamespacedName, endpoints))).To(BeTrue())

		endpointSlice := &discoveryv1.EndpointSlice{}
		Expect(apierrors.IsNotFound(targetClient.Get(ctx, req.NamespacedName, endpointSlice))).To(BeTrue())
	})

	It("should reconcile endpoints during upgrade when at least one ready pod has --endpoint-reconciler-type=none", func() {
		createKubeAPIServerPod("kube-apiserver-old", true, false, "--advertise-address=240.168.102.23")
		createKubeAPIServerPod("kube-apiserver-new", true, false, "--advertise-address=240.168.102.23", "--endpoint-reconciler-type=none")

		_, err := reconciler.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())

		endpointSlice := &discoveryv1.EndpointSlice{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpointSlice)).To(Succeed())
		Expect(endpointSlice.Endpoints).To(HaveLen(1))
		Expect(endpointSlice.Endpoints[0].Addresses).To(Equal([]string{"240.168.102.23"}))
	})

	It("should use the last occurrence of repeated flags (mirroring pflag semantics)", func() {
		createKubeAPIServerPod("kube-apiserver-1", true, false,
			"--advertise-address=240.0.0.1",
			"--advertise-address=240.168.102.23",
			"--endpoint-reconciler-type=lease",
			"--endpoint-reconciler-type", "none",
			"--secure-port=443",
			"--secure-port=6443",
			"--",
			"--advertise-address=240.9.9.9",
		)

		_, err := reconciler.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())

		endpointSlice := &discoveryv1.EndpointSlice{}
		Expect(targetClient.Get(ctx, req.NamespacedName, endpointSlice)).To(Succeed())
		Expect(endpointSlice.Endpoints).To(Equal([]discoveryv1.Endpoint{{
			Addresses:  []string{"240.168.102.23"},
			Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
		}}))
		Expect(endpointSlice.Ports).To(Equal([]discoveryv1.EndpointPort{{
			Name:     new("https"),
			Port:     new(int32(6443)),
			Protocol: new(corev1.ProtocolTCP),
		}}))
	})

	It("should return an error when SourceNamespace is empty", func() {
		reconciler.SourceNamespace = ""

		_, err := reconciler.Reconcile(ctx, req)
		Expect(err).To(MatchError("source namespace must be configured"))
	})
})
