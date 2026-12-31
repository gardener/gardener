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
// If a whole peer would be excluded by one or multiple combined exceptions, it is removed altogether.
func GetNetworkPolicyPeersWithExceptions(peers []netip.Prefix, exceptions []netip.Prefix) []networkingv1.NetworkPolicyPeer {
	var result []networkingv1.NetworkPolicyPeer

	peers = collapsePrefixes(peers)
	exceptions = collapsePrefixes(exceptions)

	for _, peer := range peers {
		exceptionsForPeer, peerFullyExcluded := getExceptionsForPeer(peer, exceptions)
		if peerFullyExcluded {
			continue
		}

		result = append(result, networkingv1.NetworkPolicyPeer{
			IPBlock: &networkingv1.IPBlock{
				CIDR:   peer.String(),
				Except: exceptionsForPeer,
			},
		})
	}
	return result
}

// collapsePrefixes masks and unmaps each Prefix, sorts them and then combines them as much as possible.
// This results in the shortest possible list of Prefixes that contain all IPs of the input.
func collapsePrefixes(prefixes []netip.Prefix) []netip.Prefix {
	if len(prefixes) == 0 {
		return prefixes
	}

	// Mask, unmap and sort the prefixes
	prefixes = slices.SortedFunc(apisutils.TransformElements(prefixes, maskAndUnmapPrefix), netip.Prefix.Compare)

	mergedPrefixes := prefixes[:1]
	for _, prefix := range prefixes[1:] {
		// Do not use prefixes that are already contained in the list.
		// As the list is sorted, the previous prefix always either fully contains the next
		// or there is no overlap at all.
		if n := len(mergedPrefixes); mergedPrefixes[n-1].Contains(prefix.Addr()) {
			continue
		}

		// Merge the prefix with the previous one as long as possible.
		// As each merge results in a larger prefix, there may be another merge possible afterward.
		for len(mergedPrefixes) > 0 && canBeMerged(mergedPrefixes[len(mergedPrefixes)-1], prefix) {
			prefix = netip.PrefixFrom(mergedPrefixes[len(mergedPrefixes)-1].Addr(), prefix.Bits()-1).Masked()
			mergedPrefixes = mergedPrefixes[:len(mergedPrefixes)-1]
		}
		mergedPrefixes = append(mergedPrefixes, prefix)
	}
	return mergedPrefixes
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

// canBeMerged checks if two prefixes can be merged into a single one with a Netmask of one bit smaller that still contains all Addresses.
func canBeMerged(net1, net2 netip.Prefix) bool {
	// Two prefixes can only be merged if they have the same Netmask.
	if net1.Bits() != net2.Bits() ||
		net1.Bits() == 0 {
		return false
	}
	// They also need to contain all Addresses from both Prefixes as they may be neighbors but still cannot be merged,
	// e.g. 10.1.0.0/16 and 10.2.0.0/16
	merged := netip.PrefixFrom(net1.Addr(), net1.Bits()-1).Masked()
	return merged.Contains(net2.Addr())
}

// getExceptionsForPeer returns all exceptions that are located within a peer and whether the whole peer is excluded.
func getExceptionsForPeer(peer netip.Prefix, exceptions []netip.Prefix) (exceptionsForPeer []string, peerFullyExcluded bool) {
	for _, exception := range exceptions {
		// Only add exceptions that are within the peer and which have a larger Netmask.
		if peer.Overlaps(exception) {
			if peer.Bits() >= exception.Bits() {
				// The peer is fully excluded by an exception
				return nil, true
			}
			exceptionsForPeer = append(exceptionsForPeer, exception.String())
		}
	}
	return exceptionsForPeer, false
}
