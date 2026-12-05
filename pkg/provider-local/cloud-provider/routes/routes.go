// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	dockerclient "github.com/docker/docker/client"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	cloudprovider "k8s.io/cloud-provider"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/provider-local/cloud-provider/helper"
)

var (
	// ClusterCIDR is the pod CIDR used for the cluster running the route controller
	ClusterCIDR netip.Prefix
)

// NewProvider creates a new route provider.
func NewProvider(runtimeClient client.Client, dockerClient dockerclient.APIClient, podExecutor kubernetes.PodExecutor, tableID, namespace string) *Provider {
	containerExec := newContainerExecutor(dockerClient)
	vxlanDeviceName := "vxlan" + tableID
	return &Provider{
		RuntimeClient: runtimeClient,
		containerIPRouter: &realIPRouter{
			exec: containerExec,
		},
		podIPRouter: &realIPRouter{
			exec: newPodExecutor(namespace, podExecutor),
		},
		namespace: namespace,
		vxlanEnsurer: &containerVxlanEnsurer{
			containerExecutor: containerExec,
			deviceName:        vxlanDeviceName,
		},
		vxlanDeviceName: vxlanDeviceName,
		tableID:         tableID,
	}
}

// Provider implements the cloudprovider.Routes interface for the cloud-provider-local.
type Provider struct {
	// RuntimeClient is a Kubernetes client for the runtime cluster (seed) of the shoot cluster, i.e., the kind cluster
	// where the shoot machine pods run. This is only set if the cloud-controller-manager-local is running for a shoot
	// cluster, not for the kind cluster itself.
	RuntimeClient client.Client

	vxlanEnsurer      vxlanEnsurer
	vxlanDeviceName   string
	namespace         string
	containerIPRouter iprouter
	podIPRouter       iprouter
	tableID           string
}

// CreateRoute implements [cloudprovider.Routes].
func (p *Provider) CreateRoute(ctx context.Context, _ string, _ string, route *cloudprovider.Route) error {
	return p.createRoute(ctx, route)
}

// DeleteRoute implements [cloudprovider.Routes].
func (p *Provider) DeleteRoute(ctx context.Context, _ string, route *cloudprovider.Route) error {
	return p.deleteRoute(ctx, route)
}

// ListRoutes implements [cloudprovider.Routes].
func (p *Provider) ListRoutes(ctx context.Context, _ string) ([]*cloudprovider.Route, error) {
	log := klog.FromContext(ctx).V(1)
	machinePods, err := p.machinePodMap(ctx)
	if err != nil {
		return nil, err
	}

	type route struct {
		Node string
		Cidr string
		IP   string
	}

	// will act as our universe, holding all observed routes
	routeSet := sets.New[route]()
	orphanedRoutes := sets.New[route]()
	nodeRoutes := map[netip.Addr][]route{}

	for machinePodIP, machinePodName := range machinePods {
		ipRoutes, err := p.podIPRouter.ListIPRoutes(ctx, machinePodName)
		if err != nil {
			return nil, fmt.Errorf("list ip routes of pod %s: %w", machinePodName, err)
		}

		nodeRouteSet := sets.New[route]()
		for _, iproute := range ipRoutes {
			if iproute.Dest == "" || iproute.Gateway == "" {
				continue
			}
			destPrefix, err := netip.ParsePrefix(iproute.Dest)
			if err != nil {
				continue
			}
			if !ClusterCIDR.Overlaps(destPrefix) {
				log.Info("Route dest does not match cluster pod cidr, skipping")
				continue
			}

			gateway, err := netip.ParseAddr(iproute.Gateway)
			if err != nil {
				return nil, err
			}

			r := route{
				IP:   iproute.Gateway,
				Cidr: iproute.Dest,
			}
			targetMachinePod, ok := machinePods[gateway]
			if !ok {
				log.Info("Gateway is not a live node, reporting stale route for deletion")
				orphanedRoutes = orphanedRoutes.Insert(r)
				continue
			}
			r.Node = targetMachinePod
			nodeRouteSet = nodeRouteSet.Insert(r)
		}

		// ensures that we only report routes that are present on all nodes.
		// Otherwise reconcile must recreate the route, so that every node has the route in it's table.
		routeSet = routeSet.Union(nodeRouteSet)
		nodeRoutes[machinePodIP] = nodeRouteSet.UnsortedList()

		log.Info("New route set after union",
			"routeSet", routeSet.UnsortedList(),
			"nodeRouteSet", nodeRouteSet.UnsortedList(),
			"node", machinePodName)
	}

	// pods do not have a route to themselves
	expectedSeen := len(machinePods) - 1
	validRoutes := sets.Set[route]{}
	// expect each collected route to be present on the machine pod, but not if the route is for the machine pod itself
	for _, route := range routeSet.UnsortedList() {
		var seen int
		for machinePodIP, nodeRoutes := range nodeRoutes {
			if machinePodIP.String() == route.IP {
				continue
			}
			if slices.Contains(nodeRoutes, route) {
				seen++
			}
		}
		// only if we saw the route on all machine pods other than the one the route is for, we can report it as present
		if seen == expectedSeen {
			validRoutes = validRoutes.Insert(route)
		}
	}

	routeList := validRoutes.Union(orphanedRoutes).UnsortedList()
	cloudproviderRoutes := make([]*cloudprovider.Route, 0, len(routeList))
	for _, r := range routeList {
		cloudproviderRoutes = append(cloudproviderRoutes, &cloudprovider.Route{
			TargetNode: types.NodeName(r.Node),
			TargetNodeAddresses: []corev1.NodeAddress{
				{
					Type:    corev1.NodeInternalIP,
					Address: r.IP,
				},
				{
					Type:    corev1.NodeHostName,
					Address: r.Node,
				},
			},
			EnableNodeAddresses: true,
			DestinationCIDR:     r.Cidr,
		})
	}

	return cloudproviderRoutes, nil
}

func (p *Provider) deleteRoute(ctx context.Context, route *cloudprovider.Route) error {
	// targetNode will be empty, as we do not know the target node name anymore since the node object is gone and also the pod is gone
	if err := p.deleteRouteInMachinePods(ctx, route); err != nil {
		return fmt.Errorf("deleting route in machine pods: %w", err)
	}
	if err := p.deleteRouteInKindNodes(ctx, route); err != nil {
		return fmt.Errorf("delete route in kind nodes: %w", err)
	}
	return nil
}

func (p *Provider) deleteRouteInKindNodes(ctx context.Context, route *cloudprovider.Route) error {
	nodeList := &corev1.NodeList{}
	if err := p.RuntimeClient.List(ctx, nodeList); err != nil {
		return err
	}

	for _, node := range nodeList.Items {
		if err := p.deleteRuleInKindNode(ctx, node.Name); err != nil {
			return fmt.Errorf("delete rule in kind node %s: %w", node.Name, err)
		}

		if err := p.containerIPRouter.DeleteIPRoute(ctx, node.Name, route.DestinationCIDR, p.tableID); err != nil {
			return fmt.Errorf("deleting ip route on kind node %s: %w", node.Name, err)
		}
	}
	return nil
}

func (p *Provider) deleteRuleInKindNode(ctx context.Context, nodeName string) error {
	rules, err := p.containerIPRouter.ListIPRules(ctx, nodeName, "", p.tableID)
	if err != nil {
		return err
	}

	for _, r := range rules {
		if !r.IsIIFDetached() {
			continue
		}
		if err := p.containerIPRouter.DeleteIPRule(ctx, nodeName, r); err != nil {
			return fmt.Errorf("deleting orphaned ip rule: %w", err)
		}
	}
	return nil
}

func (p *Provider) deleteRouteInMachinePods(ctx context.Context, route *cloudprovider.Route) error {
	machinePodList, err := helper.GetMachinePods(ctx, p.RuntimeClient, p.namespace)
	if err != nil {
		return err
	}

	for _, machine := range machinePodList.Items {
		if err := p.podIPRouter.DeleteIPRoute(ctx, machine.Name, route.DestinationCIDR, ""); err != nil {
			return fmt.Errorf("deleting route in machine %s: %w", machine.Name, err)
		}
	}

	return err
}

func (p *Provider) createRoute(ctx context.Context, route *cloudprovider.Route) error {
	targetNodeInternalIP, err := getNodeInternalIP(route.TargetNodeAddresses)
	if err != nil {
		return err
	}

	machinePodList, err := helper.GetMachinePods(ctx, p.RuntimeClient, p.namespace)
	if err != nil {
		return err
	}

	nodeList := &corev1.NodeList{}
	if err := p.RuntimeClient.List(ctx, nodeList); err != nil {
		return err
	}

	slices.SortFunc(nodeList.Items, func(a, b corev1.Node) int {
		return strings.Compare(a.Name, b.Name)
	})

	nodeTunnelInfos, err := p.ensureVXLANDevices(ctx, nodeList.Items)
	if err != nil {
		return fmt.Errorf("getting vxlan tunnel infos from nodes: %w", err)
	}

	if err := p.ensureVXLANEndpoints(ctx, nodeTunnelInfos, nodeList.Items); err != nil {
		return fmt.Errorf("ensuring vxlan endpoints: %w", err)
	}

	type podInfo struct {
		NodeName string
		Name     string
	}

	// key = podIP
	podIPToInfo := map[string]podInfo{}

	var routeErr error
	for _, pod := range machinePodList.Items {
		if pod.Spec.NodeName == "" {
			return fmt.Errorf("machine pod %s is not yet scheduled", pod.Name)
		}
		podIPToInfo[pod.Status.PodIP] = podInfo{
			NodeName: pod.Spec.NodeName,
			Name:     pod.Name,
		}
	}
	destinationInfo := podIPToInfo[targetNodeInternalIP.String()]

	for podIP, info := range podIPToInfo {
		log := klog.FromContext(ctx).WithValues("targetNode", route.TargetNode).V(1)

		machinePodName := info.Name
		nodeName := info.NodeName
		podIP, err := netip.ParseAddr(podIP)
		if err != nil {
			return err
		}

		if destinationInfo.NodeName == nodeName {
			log.Info("Destination machine pod is on the same node")
			if err := p.ensureRouteTargetMachineOnSameKindNode(ctx, machinePodName, nodeName, route.DestinationCIDR, targetNodeInternalIP); err != nil {
				return fmt.Errorf("ensuring route on same kind node: %w", err)
			}
		} else {
			log.Info("Destination machine pod is on another node")
			if destinationInfo.NodeName == "" {
				return fmt.Errorf("no machine pod known for target node internal IP %s (route %s)", targetNodeInternalIP, route.DestinationCIDR)
			}
			tunnelInfo, ok := nodeTunnelInfos[destinationInfo.NodeName]
			if !ok {
				return fmt.Errorf("tunnel map doesn't contain entry for destination node %s", destinationInfo.NodeName)
			}
			if err := p.ensureRouteTargetMachineOnOtherKindNode(ctx, nodeName, route.DestinationCIDR, tunnelInfo.tunnelIP, targetNodeInternalIP); err != nil {
				return fmt.Errorf("ensuring route to other kind node: %w", err)
			}
		}

		// skip route if target node is the pod itself
		if podIP.Compare(targetNodeInternalIP) != 0 {
			var mtu int
			if destinationInfo.NodeName != nodeName {
				mtu = vxlanMTUSize
			}
			if err := p.podIPRouter.CreateIPRoute(ctx, machinePodName, route.DestinationCIDR, "eth0", "", targetNodeInternalIP, true, mtu); err != nil {
				return fmt.Errorf("create route in machine pod %s: %w", machinePodName, err)
			}
		}
	}

	return routeErr
}

// ensureRouteToOtherKindNode sets up a route for destinationCIDR to the machine pods veth device
func (p *Provider) ensureRouteTargetMachineOnSameKindNode(ctx context.Context, machinePodName, kindNode, destinationCIDR string, targetNodeIP netip.Addr) error {
	podLinkIndex, err := p.machinePodLinkIndex(ctx, machinePodName)
	if err != nil {
		return fmt.Errorf("getting machine pod link index: %w", err)
	}

	machinePodifName, err := p.machinePodLinkName(ctx, kindNode, podLinkIndex)
	if err != nil {
		return fmt.Errorf("getting machine pod link name: %w", err)
	}

	if err := p.ensureIPRuleOnKindNode(ctx, kindNode, machinePodifName); err != nil {
		return fmt.Errorf("ensuring ip rule: %w", err)
	}
	// no need to set the device here, kernel will infer it
	if err := p.ensureIPRouteOnKindNode(ctx, kindNode, destinationCIDR, targetNodeIP, "", false); err != nil {
		return fmt.Errorf("ensuring ip route: %w", err)
	}
	return nil
}

// ensureRouteTargetMachineOnOtherKindNode sets up a route for destinationCIDR through the vxlan device for nodeName using tunnelIP of the remote kind node
func (p *Provider) ensureRouteTargetMachineOnOtherKindNode(ctx context.Context, kindNodeName, destinationCIDR string, tunnelIP, remoteMachinePodIP netip.Addr) error {
	if err := p.ensureIPRuleOnKindNode(ctx, kindNodeName, p.vxlanDeviceName); err != nil {
		return fmt.Errorf("ensuring vxlan ip rule on kind node %s: %w", kindNodeName, err)
	}
	if err := p.ensureIPRouteOnKindNode(ctx, kindNodeName, destinationCIDR, tunnelIP, p.vxlanDeviceName, true); err != nil {
		return fmt.Errorf("ensuring vxlan ip route on kind node %s: %w", kindNodeName, err)
	}

	// create a route for the node IP (machine pod IP) to ensure requests from pods to the node IP are also encapsulated
	if err := p.containerIPRouter.CreateIPRoute(ctx, kindNodeName, remoteMachinePodIP.String(), p.vxlanDeviceName, p.tableID, tunnelIP, true, 0); err != nil {
		return fmt.Errorf("creating vxlan ip route to machine pod IP %s on kind node %s: %w", remoteMachinePodIP, kindNodeName, err)
	}

	if err := p.ensureIPRouteOnKindNode(ctx, kindNodeName, destinationCIDR, tunnelIP, p.vxlanDeviceName, true); err != nil {
		return fmt.Errorf("ensuring vxlan ip route on kind node %s: %w", kindNodeName, err)
	}
	return nil
}

// machinePodLinkIndex returns the link index of the machine pods veth pair
func (p *Provider) machinePodLinkIndex(ctx context.Context, podName string) (int, error) {
	ipLinks, err := p.podIPRouter.ListIPLinks(ctx, podName, "eth0")
	if err != nil {
		return 0, err
	}

	if len(ipLinks) != 1 {
		return 0, fmt.Errorf("no ip route found for eth0")
	}

	return ipLinks[0].LinkIndex, nil
}

// machinePodLinkName gets the link name of the machine's pod veth pair on the node.
// nodeContainerID is the id of the docker container running as node in the kind cluster.
func (p *Provider) machinePodLinkName(ctx context.Context, node string, podLinkIndex int) (string, error) {
	ipLinks, err := p.containerIPRouter.ListIPLinks(ctx, node, "")
	if err != nil {
		return "", err
	}
	var ifName string
	for _, link := range ipLinks {
		if link.IfIndex == podLinkIndex {
			ifName = link.IfName
			break
		}
	}

	if ifName == "" {
		return "", fmt.Errorf("ifname for link index %d not found", podLinkIndex)
	}
	return ifName, nil
}

// machinePodMap returns a map keyed by the machine's pod IP mapped to it's pod name
func (p *Provider) machinePodMap(ctx context.Context) (map[netip.Addr]string, error) {
	podList, err := helper.GetMachinePods(ctx, p.RuntimeClient, p.namespace)
	if err != nil {
		return nil, err
	}
	m := make(map[netip.Addr]string, len(podList.Items))

	for _, pod := range podList.Items {
		podIP, err := netip.ParseAddr(pod.Status.PodIP)
		if err != nil {
			return nil, err
		}
		m[podIP] = pod.Name
	}
	return m, nil
}

// ensureIPRoute ensures an ip rule in the outer node's container for each machine pod to lookup the correct routing table
func (p *Provider) ensureIPRuleOnKindNode(ctx context.Context, kindNode, ifname string) error {
	rules, err := p.containerIPRouter.ListIPRules(ctx, kindNode, ifname, p.tableID)
	if err != nil {
		return err
	}

	// TODO: validate table ID is correct
	if len(rules) != 0 {
		return nil
	}

	return p.containerIPRouter.CreateIPRule(ctx, kindNode, ipRule{IIF: ifname, Table: p.tableID})
}

// ensureIPRouteOnKindNode ensures an ip route in the outer node's container for each machine pod
func (p *Provider) ensureIPRouteOnKindNode(ctx context.Context, kindNode, destinationCIDR string, nodeIP netip.Addr, dev string, onlink bool) error {
	return p.containerIPRouter.CreateIPRoute(ctx, kindNode, destinationCIDR, dev, p.tableID, nodeIP, onlink, 0)
}

func getNodeInternalIP(nodeAddresses []corev1.NodeAddress) (netip.Addr, error) {
	for _, address := range nodeAddresses {
		if address.Type != corev1.NodeInternalIP {
			continue
		}
		return netip.ParseAddr(address.Address)
	}
	return netip.Addr{}, fmt.Errorf("no internal address found")
}
