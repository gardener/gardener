// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package networkpolicy

import (
	"fmt"
	"net/netip"
	"slices"

	networkingv1 "k8s.io/api/networking/v1"

	apisutils "github.com/gardener/gardener/pkg/apis/utils"
)

// PrivateNetworks returns a list of all private reserved network blocks.
func PrivateNetworks() []netip.Prefix {
	return []netip.Prefix{
		// IPv4
		netip.PrefixFrom(netip.AddrFrom4([4]byte{0: 10}), 8),           // "10.0.0.0/8"     (private network (RFC1918))
		netip.PrefixFrom(netip.AddrFrom4([4]byte{0: 100, 1: 64}), 10),  // "100.64.0.0/10"  (Carrier-grade NAT (RFC6598))
		netip.PrefixFrom(netip.AddrFrom4([4]byte{0: 172, 1: 16}), 12),  // "172.16.0.0/12"  (private network (RFC1918))
		netip.PrefixFrom(netip.AddrFrom4([4]byte{0: 192, 1: 168}), 16), // "192.168.0.0/16" (private network (RFC1918))
		// IPv6
		// See https://en.wikipedia.org/wiki/Reserved_IP_addresses#IPv6.
		netip.PrefixFrom(netip.AddrFrom16([16]byte{0: 0xfc}), 7),           // "fc00::/7"   (Unique Local (ULA))
		netip.PrefixFrom(netip.AddrFrom16([16]byte{0: 0xfe, 1: 0x80}), 10), // "fe80::/10"  (Link Local)
	}
}

// AllNetworks returns a list of all IPv4 and IPv6 networks CIDRs.
func AllNetworks() []netip.Prefix {
	return []netip.Prefix{
		// IPv4
		netip.PrefixFrom(netip.IPv4Unspecified(), 0), // "0.0.0.0/0"
		// IPv6
		netip.PrefixFrom(netip.IPv6Unspecified(), 0), // "::/0"
	}
}

// ParseCIDRStringsToPrefixes parses a slice of strings to a slice of netip.Prefixes.
func ParseCIDRStringsToPrefixes(cidrs []string) ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(cidrs))
	for _, cidr := range cidrs {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			return nil, fmt.Errorf("cannot parse CIDR %q: %w", cidr, err)
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}

// GetNetworkPolicyPeersWithExceptions returns a NetworkPolicyPeer slice which allows traffic to all peers while adding all applicable exceptions to each peer.
// If a whole peer would be excluded by an exception, this exception is NOT applied.
func GetNetworkPolicyPeersWithExceptions(peers []netip.Prefix, exceptions []netip.Prefix) []networkingv1.NetworkPolicyPeer {
	var result []networkingv1.NetworkPolicyPeer

	peers = getDistinctNetworks(peers)
	exceptions = getDistinctNetworks(exceptions)

	for _, peer := range peers {
		exceptionsForPeer := getExceptionsForPeer(peer, exceptions)

		result = append(result, networkingv1.NetworkPolicyPeer{
			IPBlock: &networkingv1.IPBlock{
				CIDR:   peer.String(),
				Except: exceptionsForPeer,
			},
		})
	}
	return result
}

// maskAndUnmapPrefix applies the netmask to a CIDR and unmaps IPv4-mapped IPv6 addresses to plain IPv4.
// Kubernetes will prevent IPv4-mapped IPv6 addresses starting with 1.36, see: https://github.com/kubernetes/kubernetes/pull/122550#issuecomment-2707417931
func maskAndUnmapPrefix(input netip.Prefix) netip.Prefix {
	// Unmasked CIDRs are rejected by Kubernetes.
	// Masking needs to be done first to prevent IPv4-mapped IPv6 addresses with a too small prefix from being treated as IPv4.
	masked := input.Masked()
	if !masked.Addr().Is4In6() {
		return masked
	}
	// Create a new Prefix by unmapping the address and subtracting the IPv4-in-IPv6 offset (96=128-32).
	return netip.PrefixFrom(masked.Addr().Unmap(), masked.Bits()-96)
}

// getDistinctNetworks returns the minimal set of input networks such that no network is a subset of another.
func getDistinctNetworks(networks []netip.Prefix) []netip.Prefix {
	if len(networks) == 0 {
		return networks
	}

	// Sort by address family, then masked prefix address, then prefix length, then unmasked address.
	networks = slices.SortedFunc(apisutils.TransformElements(networks, maskAndUnmapPrefix), netip.Prefix.Compare)

	distinctNetworks := []netip.Prefix{networks[0]}
	for _, net := range networks[1:] {
		// Since the networks are sorted, it is enough to check if the network is contained in the previous distinct network.
		if !distinctNetworks[len(distinctNetworks)-1].Contains(net.Addr()) {
			distinctNetworks = append(distinctNetworks, net)
		}
	}
	return distinctNetworks
}

func getExceptionsForPeer(peer netip.Prefix, exceptions []netip.Prefix) []string {
	var exceptionsForPeer []string

	for _, exception := range exceptions {
		// Only add exceptions that are within the peer and which have a larger Netmask.
		if peer.Overlaps(exception) && peer.Bits() < exception.Bits() {
			exceptionsForPeer = append(exceptionsForPeer, exception.String())
		}
	}
	return exceptionsForPeer
}
