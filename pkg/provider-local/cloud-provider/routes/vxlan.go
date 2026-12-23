// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"

	corev1 "k8s.io/api/core/v1"
)

var (
	vtepMACBase  net.HardwareAddr
	vtepIPPrefix = netip.MustParsePrefix("10.254.0.0/24")
)

// vxlanMTUSize is the MTU used for routes in the machine pod that are routed to another machine pod running on a different kind node.
// The current base MTU is 1480 and we subtract 50 bytes for the VXLAN header
const vxlanMTUSize = 1430

func init() {
	var err error
	vtepMACBase, err = net.ParseMAC("02:42:0a:fe:64:00")
	if err != nil {
		panic(err)
	}
}

type tunnelInfo struct {
	nodeIP   netip.Addr
	tunnelIP netip.Addr
	mac      net.HardwareAddr
}

func (p *Provider) ensureVXLANDevices(ctx context.Context, nodes []corev1.Node) (map[string]tunnelInfo, error) {
	m := make(map[string]tunnelInfo, len(nodes))
	vni, err := strconv.Atoi(p.tableID)
	if err != nil {
		return nil, fmt.Errorf("parsing table id to vni: %w", err)
	}
	for i, node := range nodes {
		vxlanTunnelIP, vxlanMAC, err := p.vxlanEnsurer.EnsureDevice(ctx, node.Name, vni, i+1)
		if err != nil {
			return nil, fmt.Errorf("ensuring vxlan device: %w", err)
		}
		nodeIP, err := getNodeInternalIP(node.Status.Addresses)
		if err != nil {
			return nil, err
		}
		m[node.Name] = tunnelInfo{
			tunnelIP: vxlanTunnelIP,
			mac:      vxlanMAC,
			nodeIP:   nodeIP,
		}
	}
	return m, nil
}

// ensureVXLANEndpoints ensures for all nodes in the runtime cluster to have vxlan endpoints to other nodes
func (p *Provider) ensureVXLANEndpoints(ctx context.Context, nodeTunnelInfos map[string]tunnelInfo, nodes []corev1.Node) error {
	for _, node := range nodes {
		for otherNode, info := range nodeTunnelInfos {
			if otherNode == node.Name {
				continue
			}
			if err := p.vxlanEnsurer.EnsureEndpoint(ctx, node.Name, info.mac, info.nodeIP, info.tunnelIP); err != nil {
				return err
			}
		}
	}
	return nil
}

type vxlanEnsurer interface {
	EnsureDevice(ctx context.Context, nodeName string, vni int, index int) (netip.Addr, net.HardwareAddr, error)
	EnsureEndpoint(ctx context.Context, nodeName string, mac net.HardwareAddr, nodeIP netip.Addr, tunnelIP netip.Addr) error
}

type containerVxlanEnsurer struct {
	containerExecutor executor
	deviceName        string
}

func (e *containerVxlanEnsurer) EnsureDevice(ctx context.Context, nodeName string, vni int, index int) (netip.Addr, net.HardwareAddr, error) {
	cmd := []string{"ip", "link", "add", e.deviceName, "type", "vxlan", "id", strconv.Itoa(vni), "dev", "eth0", "dstport", "4789", "nolearning"}
	_, _, err := e.containerExecutor.Execute(ctx, nodeName, cmd)
	if err != nil {
		if !isFileAlreadyExists(err) {
			return netip.Addr{}, net.HardwareAddr{}, fmt.Errorf("creating vxlan device: %w", err)
		}
	}

	// #nosec G115 -- nodeIndex will never be bigger than 255
	vtepMac, err := allocateVtepMac(uint8(index))
	if err != nil {
		return netip.Addr{}, vtepMac, fmt.Errorf("allocating vtep mac: %w", err)
	}
	_, _, err = e.containerExecutor.Execute(ctx, nodeName, []string{"ip", "link", "set", e.deviceName, "address", vtepMac.String()})
	if err != nil {
		if !isFileAlreadyExists(err) {
			return netip.Addr{}, vtepMac, fmt.Errorf("set mac address for vxlan device: %w", err)
		}
	}

	vtepIP, err := allocateVtepIP(index)
	if err != nil {
		return vtepIP, vtepMac, fmt.Errorf("allocating vtep IP: %w", err)
	}
	_, _, err = e.containerExecutor.Execute(ctx, nodeName, []string{"ip", "addr", "add", netip.PrefixFrom(vtepIP, 32).String(), "dev", "lo"})
	if err != nil {
		if !isAddressAlreadyAssigned(err) {
			return vtepIP, vtepMac, fmt.Errorf("setting ip %s on loopback device %s: %w", vtepIP, e.deviceName, err)
		}
	}

	_, _, err = e.containerExecutor.Execute(ctx, nodeName, []string{"ip", "link", "set", e.deviceName, "up"})
	if err != nil {
		return vtepIP, vtepMac, fmt.Errorf("setting vxlan device up: %w", err)
	}

	_, _, err = e.containerExecutor.Execute(ctx, nodeName, []string{"sysctl", "-w", fmt.Sprintf("net.ipv4.conf.%s.rp_filter=0", e.deviceName)})
	if err != nil {
		return vtepIP, vtepMac, fmt.Errorf("disable rpfilter on vxlan device: %w", err)
	}

	return vtepIP, vtepMac, nil
}

func (e *containerVxlanEnsurer) EnsureEndpoint(ctx context.Context, nodeName string, mac net.HardwareAddr, nodeIP, tunnelIP netip.Addr) error {
	_, _, err := e.containerExecutor.Execute(ctx, nodeName, []string{
		"bridge", "fdb", "append", mac.String(), "dev", e.deviceName, "dst", nodeIP.String(),
	})
	if err != nil {
		return fmt.Errorf("appending to bridge: %w", err)
	}

	_, _, err = e.containerExecutor.Execute(ctx, nodeName, []string{
		"ip", "neigh", "add", tunnelIP.String(), "lladdr", mac.String(), "dev", e.deviceName, "nud", "permanent",
	})
	if err != nil {
		if !isFileAlreadyExists(err) {
			return fmt.Errorf("setting neighbor for tunnel ip: %w", err)
		}
	}
	return nil
}

func allocateVtepIP(nodeIndex int) (netip.Addr, error) {
	vtepIP := vtepIPPrefix.Addr()
	for range nodeIndex {
		vtepIP = vtepIP.Next()
	}
	if !vtepIP.IsValid() {
		return netip.Addr{}, fmt.Errorf("getting vtep IP, allocation failed")
	}
	return vtepIP, nil
}

func allocateVtepMac(nodeIndex uint8) (net.HardwareAddr, error) {
	if len(vtepMACBase) != 6 {
		return net.HardwareAddr{}, fmt.Errorf("malformed base mac %s", vtepMACBase)
	}
	base := [6]byte(vtepMACBase)
	base[5] = nodeIndex
	return net.HardwareAddr(base[:]), nil
}
