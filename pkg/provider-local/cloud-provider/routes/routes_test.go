// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"context"
	"net/netip"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	cloudprovider "k8s.io/cloud-provider"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/gardener/gardener/pkg/client/kubernetes"
)

const tableID = "1"

var _ = Describe("Provider", func() {
	klog.SetOutput(GinkgoWriter)
	const namespace = "infra-shoot--foo--bar"

	var (
		fakeClient client.Client
		provider   *Provider

		kindNode1 *corev1.Node
		kindNode2 *corev1.Node
	)

	BeforeEach(func() {
		kindNode1 = &corev1.Node{
			Name: "kind1",
			Status: corev1.NodeStatus{
				Addresses: []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: "172.18.0.1"}},
			},
		}
		kindNode2 = &corev1.Node{
			Name: "kind2",
			Status: corev1.NodeStatus{
				Addresses: []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: "172.18.0.2"}},
			},
		}

		fakeClient = fakeclient.NewClientBuilder().
			WithScheme(kubernetes.SeedScheme).
			WithObjects(kindNode1, kindNode2).
			Build()
		provider = &Provider{
			RuntimeClient:   fakeClient,
			namespace:       namespace,
			vxlanDeviceName: "vxlan1",
			tableID:         tableID,
			vxlanEnsurer:    &fakeVxlanEnsurer{},
		}
	})

	Context("machine pods run on same node", func() {
		var (
			machinePod1 *corev1.Pod
			machinePod2 *corev1.Pod
			machinePod3 *corev1.Pod
		)
		BeforeEach(func(ctx context.Context) {
			machinePod1 = &corev1.Pod{
				Name:      "machine-shoot--foo--bar-worker-z1-1",
				Namespace: namespace,
				Labels: map[string]string{
					"app":              "machine",
					"machine-provider": "local",
				},
				Spec: corev1.PodSpec{
					NodeName: kindNode1.Name,
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodRunning,
					PodIP: "10.0.1.1",
				},
			}

			machinePod2 = machinePod1.DeepCopy()
			machinePod2.Name = "machine-shoot--foo--bar-worker-z2-1"
			machinePod2.Status.PodIP = "10.0.1.2"

			machinePod3 = machinePod1.DeepCopy()
			machinePod3.Name = "machine-shoot--foo--bar-worker-z3-1"
			machinePod3.Status.PodIP = "10.0.1.3"

			for _, pod := range []*corev1.Pod{machinePod1, machinePod2, machinePod3} {
				Expect(fakeClient.Create(ctx, pod)).To(Succeed())
			}
		})

		Describe("#CreateRoute", func() {
			It("should create the correct rules/routes on each machine pod and kind node", func(ctx SpecContext) {
				route := &cloudprovider.Route{
					TargetNode: types.NodeName(machinePod1.Name),
					TargetNodeAddresses: []corev1.NodeAddress{
						{
							Type:    corev1.NodeInternalIP,
							Address: machinePod1.Status.PodIP,
						},
					},
					DestinationCIDR: "10.3.0.0/24",
				}

				containerRouter := &fakeIPRouter{
					Routes: map[string]routingTable{},
					Links: map[string][]ipLink{
						kindNode1.Name: {
							{
								IfIndex: 101,
								IfName:  "veth-machine1",
							},
							{
								IfIndex: 102,
								IfName:  "veth-machine2",
							},
							{
								IfIndex: 103,
								IfName:  "veth-machine3",
							},
						},
					},
					Rules: map[string][]ipRule{},
				}

				podRouter := &fakeIPRouter{
					Routes: map[string]routingTable{},
					Links: map[string][]ipLink{
						machinePod1.Name: {
							{
								IfName:    "eth0",
								LinkIndex: 101,
							},
						},
						machinePod2.Name: {
							{
								IfName:    "eth0",
								LinkIndex: 102,
							},
						},
						machinePod3.Name: {
							{
								IfName:    "eth0",
								LinkIndex: 103,
							},
						},
					},
					Rules: map[string][]ipRule{},
				}
				provider.containerIPRouter = containerRouter
				provider.podIPRouter = podRouter

				Expect(provider.createRoute(ctx, route)).To(Succeed())

				By("checking pod routes")
				// expect a route on other machines (2 & 3) to route machine 1 pod CIDR via machine pod IP
				for _, pod := range []string{machinePod3.Name, machinePod2.Name} {
					rts, ok := podRouter.Routes[pod]
					Expect(ok).To(BeTrue())
					// pods do not use routing tables
					routes, ok := rts[""]
					Expect(ok).To(BeTrue())
					Expect(routes).To(ConsistOf(ipRoute{
						Dest:    "10.3.0.0/24",
						Gateway: machinePod1.Status.PodIP,
						Device:  "eth0",
						Onlink:  true,
					}))

				}

				By("checking kind node routes")
				// expect a route on kind node to route machine 1 pod CIDR to veth device of machine 1
				rts, ok := containerRouter.Routes[kindNode1.Name]
				Expect(ok).To(BeTrue())
				routes, ok := rts[tableID]
				Expect(ok).To(BeTrue())
				Expect(routes).To(ConsistOf(ipRoute{
					Dest:    "10.3.0.0/24",
					Gateway: machinePod1.Status.PodIP,
				}))

				By("checking kind node rules")
				Expect(containerRouter.Rules).To(HaveKey(kindNode1.Name))
				rules := containerRouter.Rules[kindNode1.Name]
				Expect(rules).To(ConsistOf(
					ipRule{
						IIF:   "veth-machine1",
						Table: tableID,
					},
					ipRule{
						IIF:   "veth-machine2",
						Table: tableID,
					},
					ipRule{
						IIF:   "veth-machine3",
						Table: tableID,
					},
				))

				Expect(containerRouter.Rules).NotTo(HaveKey(kindNode2.Name))
			})
		})
	})

	Context("machine pods run on different nodes", func() {
		var (
			machinePod1 *corev1.Pod
			machinePod2 *corev1.Pod
			machinePod3 *corev1.Pod
		)
		BeforeEach(func(ctx context.Context) {
			machinePod1 = &corev1.Pod{
				Name:      "machine-shoot--foo--bar-worker-z1-1",
				Namespace: namespace,
				Labels: map[string]string{
					"app":              "machine",
					"machine-provider": "local",
				},
				Spec: corev1.PodSpec{
					NodeName: kindNode1.Name,
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodRunning,
					PodIP: "10.0.1.1",
				},
			}

			machinePod2 = machinePod1.DeepCopy()
			machinePod2.Spec.NodeName = kindNode2.Name
			machinePod2.Name = "machine-shoot--foo--bar-worker-z2-1"
			machinePod2.Status.PodIP = "10.0.1.2"

			machinePod3 = machinePod1.DeepCopy()
			machinePod3.Name = "machine-shoot--foo--bar-worker-z3-1"
			machinePod3.Spec.NodeName = kindNode2.Name
			machinePod3.Status.PodIP = "10.0.1.3"

			for _, pod := range []*corev1.Pod{machinePod1, machinePod2, machinePod3} {
				Expect(fakeClient.Create(ctx, pod)).To(Succeed())
			}
		})

		Describe("#CreateRoute", func() {
			It("should create the correct rules/routes on each machine pod and kind node", func(ctx SpecContext) {
				route := &cloudprovider.Route{
					TargetNode: types.NodeName(machinePod1.Name),
					TargetNodeAddresses: []corev1.NodeAddress{
						{
							Type:    corev1.NodeInternalIP,
							Address: machinePod1.Status.PodIP,
						},
					},
					DestinationCIDR: "10.3.0.0/24",
				}

				containerRouter := &fakeIPRouter{
					Routes: map[string]routingTable{},
					Links: map[string][]ipLink{
						kindNode1.Name: {
							{
								IfIndex: 101,
								IfName:  "veth-machine1",
							},
						},
						kindNode2.Name: {
							{
								IfIndex: 102,
								IfName:  "veth-machine2",
							},
							{
								IfIndex: 103,
								IfName:  "veth-machine3",
							},
						},
					},
					Rules: map[string][]ipRule{},
				}

				podRouter := &fakeIPRouter{
					Routes: map[string]routingTable{},
					Links: map[string][]ipLink{
						machinePod1.Name: {
							{
								IfName:    "eth0",
								LinkIndex: 101,
							},
						},
						machinePod2.Name: {
							{
								IfName:    "eth0",
								LinkIndex: 102,
							},
						},
						machinePod3.Name: {
							{
								IfName:    "eth0",
								LinkIndex: 103,
							},
						},
					},
					Rules: map[string][]ipRule{},
				}
				provider.containerIPRouter = containerRouter
				provider.podIPRouter = podRouter

				Expect(provider.createRoute(ctx, route)).To(Succeed())

				By("checking pod routes")
				// expect a route on other machines (2 & 3) to route machine 1 pod CIDR via machine pod IP but using vxlan MTU
				for _, pod := range []string{machinePod3.Name, machinePod2.Name} {
					rts, ok := podRouter.Routes[pod]
					Expect(ok).To(BeTrue())
					// pods do not use routing tables
					routes, ok := rts[""]
					Expect(ok).To(BeTrue())
					Expect(routes).To(ConsistOf(ipRoute{
						Dest:    "10.3.0.0/24",
						Gateway: machinePod1.Status.PodIP,
						Device:  "eth0",
						MTU:     vxlanMTUSize,
						Onlink:  true,
					}))

				}

				By("checking kind node routes")
				// expect a route on kind node to route machine 1 pod CIDR to veth device of machine 1
				rtsNode1, ok := containerRouter.Routes[kindNode1.Name]
				Expect(ok).To(BeTrue())
				routes, ok := rtsNode1[tableID]
				Expect(ok).To(BeTrue())
				Expect(routes).To(ConsistOf(ipRoute{
					Dest:    "10.3.0.0/24",
					Gateway: machinePod1.Status.PodIP,
				}))

				rtsNode2, ok := containerRouter.Routes[kindNode2.Name]
				Expect(ok).To(BeTrue())
				routes, ok = rtsNode2[tableID]
				Expect(ok).To(BeTrue())
				Expect(routes).To(ConsistOf(
					// shoot pod ips route
					ipRoute{
						Dest:    "10.3.0.0/24",
						Gateway: fakeTunnelIP.String(),
						Device:  provider.vxlanDeviceName,
						MTU:     0,
						Onlink:  true,
					},
					// shoot node IP route
					ipRoute{
						Dest:    machinePod1.Status.PodIP,
						Gateway: fakeTunnelIP.String(),
						Device:  provider.vxlanDeviceName,
						MTU:     0,
						Onlink:  true,
					},
				))

				By("checking kind node rules")
				Expect(containerRouter.Rules).To(HaveKey(kindNode1.Name))
				rulesNode1 := containerRouter.Rules[kindNode1.Name]
				Expect(rulesNode1).To(ConsistOf(
					ipRule{
						IIF:   "veth-machine1",
						Table: tableID,
					},
				))

				Expect(containerRouter.Rules).To(HaveKey(kindNode2.Name))
				rulesNode2 := containerRouter.Rules[kindNode2.Name]
				Expect(rulesNode2).To(ConsistOf(
					ipRule{
						IIF:   provider.vxlanDeviceName,
						Table: tableID,
					},
				))
			})
		})
	})

	Describe("#ListRoutes", func() {
		var (
			machinePod1 *corev1.Pod
			machinePod2 *corev1.Pod
			machinePod3 *corev1.Pod
		)
		BeforeEach(func(ctx context.Context) {
			machinePod1 = &corev1.Pod{
				Name:      "machine-shoot--foo--bar-worker-z1-1",
				Namespace: namespace,
				Labels: map[string]string{
					"app":              "machine",
					"machine-provider": "local",
				},
				Spec: corev1.PodSpec{
					NodeName: kindNode1.Name,
				},
				Status: corev1.PodStatus{
					Phase: corev1.PodRunning,
					PodIP: "10.0.1.1",
				},
			}

			machinePod2 = machinePod1.DeepCopy()
			machinePod2.Spec.NodeName = kindNode2.Name
			machinePod2.Name = "machine-shoot--foo--bar-worker-z2-1"
			machinePod2.Status.PodIP = "10.0.1.2"

			machinePod3 = machinePod1.DeepCopy()
			machinePod3.Name = "machine-shoot--foo--bar-worker-z3-1"
			machinePod3.Spec.NodeName = kindNode2.Name
			machinePod3.Status.PodIP = "10.0.1.3"

			for _, pod := range []*corev1.Pod{machinePod1, machinePod2, machinePod3} {
				Expect(fakeClient.Create(ctx, pod)).To(Succeed())
			}
			ClusterCIDR = netip.MustParsePrefix("10.3.0.0/16")
		})

		AfterEach(func() {
			ClusterCIDR = netip.Prefix{}
		})

		It("should list no routes if machine pods do not have any routes", func(ctx context.Context) {
			containerRouter := &fakeIPRouter{
				Routes: map[string]routingTable{},
				Links:  map[string][]ipLink{},
				Rules:  map[string][]ipRule{},
			}

			podRouter := &fakeIPRouter{
				Routes: map[string]routingTable{},
				Links:  map[string][]ipLink{},
				Rules:  map[string][]ipRule{},
			}
			provider.containerIPRouter = containerRouter
			provider.podIPRouter = podRouter

			routes, err := provider.ListRoutes(ctx, "")
			Expect(err).NotTo(HaveOccurred())
			Expect(routes).To(BeEmpty())
		})

		It("should not list route present if not all machine pods have the route", func(ctx context.Context) {
			containerRouter := &fakeIPRouter{
				Routes: map[string]routingTable{},
				Links:  map[string][]ipLink{},
				Rules:  map[string][]ipRule{},
			}

			podRouter := &fakeIPRouter{
				Routes: map[string]routingTable{
					// only machine pod 2 has the route, not machine pod 3.
					machinePod2.Name: {
						"": {
							{
								Dest:    "10.3.0.0/24",
								Gateway: machinePod1.Status.PodIP,
								Device:  "eth0",
							},
						},
					},
				},
				Links: map[string][]ipLink{},
				Rules: map[string][]ipRule{},
			}
			provider.containerIPRouter = containerRouter
			provider.podIPRouter = podRouter

			routes, err := provider.ListRoutes(ctx, "")
			Expect(err).NotTo(HaveOccurred())
			Expect(routes).To(BeEmpty())
		})

		It("should list route if all machine pods have the route", func(ctx context.Context) {
			containerRouter := &fakeIPRouter{
				Routes: map[string]routingTable{},
				Links:  map[string][]ipLink{},
				Rules:  map[string][]ipRule{},
			}

			podRouter := &fakeIPRouter{
				Routes: map[string]routingTable{
					machinePod2.Name: {
						"": {
							{
								Dest:    "10.3.0.0/24",
								Gateway: machinePod1.Status.PodIP,
								Device:  "eth0",
							},
							{
								Dest:    "10.3.1.0/24",
								Gateway: machinePod3.Status.PodIP,
								Device:  "eth0",
							},
						},
					},
					machinePod3.Name: {
						"": {
							{
								Dest:    "10.3.0.0/24",
								Gateway: machinePod1.Status.PodIP,
								Device:  "eth0",
							},
						},
					},
					machinePod1.Name: {
						"": {
							{
								Dest:    "10.3.1.0/24",
								Gateway: machinePod3.Status.PodIP,
								Device:  "eth0",
							},
						},
					},
				},
				Links: map[string][]ipLink{},
				Rules: map[string][]ipRule{},
			}
			provider.containerIPRouter = containerRouter
			provider.podIPRouter = podRouter

			routes, err := provider.ListRoutes(ctx, "")
			Expect(err).NotTo(HaveOccurred())
			Expect(routes).To(HaveLen(2))
			Expect(routes).To(ConsistOf(
				HaveValue(Equal(cloudprovider.Route{
					DestinationCIDR:     "10.3.0.0/24",
					TargetNode:          types.NodeName(machinePod1.Name),
					EnableNodeAddresses: true,
					TargetNodeAddresses: []corev1.NodeAddress{
						{
							Type:    corev1.NodeInternalIP,
							Address: machinePod1.Status.PodIP,
						},
						{
							Type:    corev1.NodeHostName,
							Address: machinePod1.Name,
						},
					},
				})),
				HaveValue(Equal(cloudprovider.Route{
					DestinationCIDR:     "10.3.1.0/24",
					TargetNode:          types.NodeName(machinePod3.Name),
					EnableNodeAddresses: true,
					TargetNodeAddresses: []corev1.NodeAddress{
						{
							Type:    corev1.NodeInternalIP,
							Address: machinePod3.Status.PodIP,
						},
						{
							Type:    corev1.NodeHostName,
							Address: machinePod3.Name,
						},
					},
				})),
			))
		})

		It("should not list routes not relevant for pod cidrs", func(ctx context.Context) {
			containerRouter := &fakeIPRouter{
				Routes: map[string]routingTable{},
				Links:  map[string][]ipLink{},
				Rules:  map[string][]ipRule{},
			}

			podRouter := &fakeIPRouter{
				Routes: map[string]routingTable{
					machinePod2.Name: {
						"": {
							{
								Dest:    "10.3.0.0/24",
								Gateway: machinePod1.Status.PodIP,
								Device:  "eth0",
							},
							{
								Dest:   "169.254.1.1",
								Device: "eth0",
							},
						},
					},
					machinePod3.Name: {
						"": {
							{
								Dest:    "10.3.0.0/24",
								Gateway: machinePod1.Status.PodIP,
								Device:  "eth0",
							},
							{
								Dest:    "169.254.1.1",
								Gateway: "1.1.1.1",
								Device:  "eth0",
							},
						},
					},
				},
				Links: map[string][]ipLink{},
				Rules: map[string][]ipRule{},
			}
			provider.containerIPRouter = containerRouter
			provider.podIPRouter = podRouter

			routes, err := provider.ListRoutes(ctx, "")
			Expect(err).NotTo(HaveOccurred())
			Expect(routes).To(HaveLen(1))
			r := routes[0]
			Expect(r).To(HaveValue(Equal(cloudprovider.Route{
				DestinationCIDR:     "10.3.0.0/24",
				TargetNode:          types.NodeName(machinePod1.Name),
				EnableNodeAddresses: true,
				TargetNodeAddresses: []corev1.NodeAddress{
					{
						Type:    corev1.NodeInternalIP,
						Address: machinePod1.Status.PodIP,
					},
					{
						Type:    corev1.NodeHostName,
						Address: machinePod1.Name,
					},
				},
			})))
		})

		It("should list orphaned routes", func(ctx context.Context) {
			containerRouter := &fakeIPRouter{
				Routes: map[string]routingTable{},
				Links:  map[string][]ipLink{},
				Rules:  map[string][]ipRule{},
			}

			podRouter := &fakeIPRouter{
				Routes: map[string]routingTable{
					machinePod2.Name: {
						"": {
							{
								Dest:    "10.3.0.0/24",
								Gateway: machinePod1.Status.PodIP,
								Device:  "eth0",
							},
							{
								Dest:    "10.3.2.0/24",
								Gateway: "1.2.3.4",
								Device:  "eth0",
							},
						},
					},
					machinePod3.Name: {
						"": {
							{
								Dest:    "10.3.0.0/24",
								Gateway: machinePod1.Status.PodIP,
								Device:  "eth0",
							},
						},
					},
				},
				Links: map[string][]ipLink{},
				Rules: map[string][]ipRule{},
			}
			provider.containerIPRouter = containerRouter
			provider.podIPRouter = podRouter

			routes, err := provider.ListRoutes(ctx, "")
			Expect(err).NotTo(HaveOccurred())
			Expect(routes).To(HaveLen(2))
			Expect(routes).To(ConsistOf(
				HaveValue(Equal(cloudprovider.Route{
					DestinationCIDR:     "10.3.0.0/24",
					TargetNode:          types.NodeName(machinePod1.Name),
					EnableNodeAddresses: true,
					TargetNodeAddresses: []corev1.NodeAddress{
						{
							Type:    corev1.NodeInternalIP,
							Address: machinePod1.Status.PodIP,
						},
						{
							Type:    corev1.NodeHostName,
							Address: machinePod1.Name,
						},
					},
				})),
				HaveValue(Equal(cloudprovider.Route{
					DestinationCIDR:     "10.3.2.0/24",
					TargetNode:          "",
					EnableNodeAddresses: true,
					TargetNodeAddresses: []corev1.NodeAddress{
						{
							Type:    corev1.NodeInternalIP,
							Address: "1.2.3.4",
						},
						{
							Type:    corev1.NodeHostName,
							Address: "",
						},
					},
				})),
			))
		})
	})
})
