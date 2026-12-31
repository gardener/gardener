// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package networkpolicy_test

import (
	"net/netip"
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	networkingv1 "k8s.io/api/networking/v1"

	apisutils "github.com/gardener/gardener/pkg/apis/utils"
	"github.com/gardener/gardener/pkg/controller/networkpolicy"
)

func parseStrings(strings []string) []netip.Prefix {
	return slices.Collect(apisutils.TransformElements(strings, func(s string) netip.Prefix {
		return netip.MustParsePrefix(s)
	}))
}

var _ = Describe("peers", func() {
	DescribeTable("#ParseCIDRStringsToPrefixes",
		func(cidrs []string, expected []netip.Prefix, invalidCIDR string) {
			result, err := networkpolicy.ParseCIDRStringsToPrefixes(cidrs)
			if invalidCIDR != "" {
				Expect(err).To(MatchError(ContainSubstring("cannot parse CIDR %q", invalidCIDR)))
				Expect(result).To(BeNil())
			} else {
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(Equal(expected))
			}
		},
		Entry("empty input", []string{}, []netip.Prefix{}, ""),
		Entry("IPv4 and IPv6 prefixes preserve host bits and input order",
			[]string{"2001:db8::1/32", "10.1.2.3/8", "::ffff:10.0.0.0/105"},
			parseStrings([]string{"2001:db8::1/32", "10.1.2.3/8", "::ffff:10.0.0.0/105"}), ""),
		Entry("malformed IPv6 after valid input", []string{"10.0.0.0/8", "2001:db8::0::/32"}, nil, "2001:db8::0::/32"),
		Entry("invalid IPv4 prefix length", []string{"10.0.0.0/33"}, nil, "10.0.0.0/33"),
		Entry("invalid IPv6 prefix length", []string{"2001:db8::/129"}, nil, "2001:db8::/129"),
		Entry("missing prefix length", []string{"10.0.0.0"}, nil, "10.0.0.0"),
	)

	DescribeTable("#GetNetworkPolicyPeersWithExceptions",
		func(peers, exceptions []netip.Prefix, expectedNetworkPolicyPeers []networkingv1.NetworkPolicyPeer) {
			result := networkpolicy.GetNetworkPolicyPeersWithExceptions(peers, exceptions)
			Expect(result).To(Equal(expectedNetworkPolicyPeers))
		},
		Entry("empty exceptions",
			parseStrings([]string{"10.0.0.0/8", "2001:db8::/32"}),
			[]netip.Prefix{},
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8", Except: nil}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "2001:db8::/32", Except: nil}},
			},
		),
		Entry("empty peers",
			[]netip.Prefix{},
			parseStrings([]string{"10.0.0.0/8"}),
			nil,
		),
		Entry("all peers excluded",
			parseStrings([]string{"10.0.0.0/8", "2001:db8::/32"}),
			parseStrings([]string{"10.0.0.0/8", "2001:db8::/32"}),
			nil,
		),
		Entry("adjacent peers merge recursively regardless of input order",
			parseStrings([]string{"2001:db8:2::/47", "10.2.0.0/15", "10.1.0.0/16", "2001:db8:1::/48", "10.0.0.0/16", "2001:db8::/48"}),
			parseStrings([]string{"10.3.0.0/16", "2001:db8:3::/48"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/14", Except: []string{"10.3.0.0/16"}}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "2001:db8::/46", Except: []string{"2001:db8:3::/48"}}},
			},
		),
		Entry("neighboring peers that cannot be combined remain separate",
			parseStrings([]string{"10.1.0.0/16", "10.2.0.0/16", "2001:db8:1::/48", "2001:db8:2::/48"}),
			[]netip.Prefix{},
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.1.0.0/16", Except: nil}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.2.0.0/16", Except: nil}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "2001:db8:1::/48", Except: nil}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "2001:db8:2::/48", Except: nil}},
			},
		),
		Entry("IPv4-mapped IPv6 prefix shorter than 96 bits remains IPv6",
			parseStrings([]string{"::ffff:10.0.0.0/64"}),
			parseStrings([]string{"::ffff:10.0.0.0/105"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "::/64", Except: nil}},
			},
		),
		Entry("IPv4-mapped IPv6 prefix at the 95-bit boundary remains IPv6",
			parseStrings([]string{"::ffff:10.0.0.0/95"}),
			[]netip.Prefix{},
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "::fffe:0:0/95", Except: nil}},
			},
		),
		Entry("IPv4-mapped IPv6 prefix at the 96-bit boundary becomes all IPv4 networks",
			parseStrings([]string{"::ffff:10.0.0.0/96"}),
			parseStrings([]string{"10.0.0.0/8"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: []string{"10.0.0.0/8"}}},
			},
		),
		Entry("IPv4-mapped IPv6 host prefix becomes an IPv4 host prefix",
			parseStrings([]string{"::ffff:10.1.2.3/128"}),
			[]netip.Prefix{},
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.1.2.3/32", Except: nil}},
			},
		),
		Entry("normal CIDRs",
			parseStrings([]string{"10.0.0.0/8", "2001:db8::/32"}),
			parseStrings([]string{"10.0.0.0/9", "2001:db8::/33"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8", Except: []string{"10.0.0.0/9"}}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "2001:db8::/32", Except: []string{"2001:db8::/33"}}},
			},
		),
		Entry("non masked CIDRs",
			parseStrings([]string{"10.1.2.3/8", "2001:db8::/32"}),
			parseStrings([]string{"10.0.0.0/9", "2001:db8:1:ffff::/33"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8", Except: []string{"10.0.0.0/9"}}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "2001:db8::/32", Except: []string{"2001:db8::/33"}}},
			},
		),
		Entry("whole peer is excluded",
			parseStrings([]string{"10.0.0.0/8", "11.0.0.0/16", "12.0.0.0/8"}),
			parseStrings([]string{"10.0.0.0/8", "11.0.0.0/8", "12.0.0.0/9"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "12.0.0.0/8", Except: []string{"12.0.0.0/9"}}},
			},
		),
		Entry("whole peer is excluded by combined exceptions",
			parseStrings([]string{"10.0.0.0/8", "12.0.0.0/8", "2001:db8::/32"}),
			parseStrings([]string{"10.0.0.0/9", "10.128.0.0/9", "12.0.0.0/9", "2001:db8:8000::/34", "2001:db8:c000::/34", "2001:db8::/33"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "12.0.0.0/8", Except: []string{"12.0.0.0/9"}}},
			},
		),
		Entry("exceptions are neighbors but cannot be combined",
			parseStrings([]string{"10.0.0.0/8", "2001:db8::/32"}),
			parseStrings([]string{"10.1.0.0/16", "10.2.0.0/16", "2001:db8:1::/48", "2001:db8:2::/48"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8", Except: []string{"10.1.0.0/16", "10.2.0.0/16"}}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "2001:db8::/32", Except: []string{"2001:db8:1::/48", "2001:db8:2::/48"}}},
			},
		),
		Entry("IPv4-mapped IPv6 CIDR is added as exception",
			parseStrings([]string{"10.0.0.0/8"}),
			parseStrings([]string{"::ffff:10.0.0.0/105"}), // = 10.0.0.0/9
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8", Except: []string{"10.0.0.0/9"}}},
			},
		),
		Entry("exceptions outside peers",
			parseStrings([]string{"10.0.0.0/8", "2001:db8::/48"}),
			parseStrings([]string{"11.0.0.0/9", "2001:db8:1::/48"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8", Except: nil}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "2001:db8::/48", Except: nil}},
			},
		),
		Entry("overlapping exceptions",
			parseStrings([]string{"10.0.0.0/8", "2001:db8::/32"}),
			parseStrings([]string{"10.255.0.0/16", "10.0.0.0/9", "2001:db8:f000::/35", "10.0.0.0/9", "2001:db8:c000::/34", "10.0.0.0/10", "10.192.0.0/10", "2001:db8:c000::/34", "2001:db8::/33"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8", Except: []string{"10.0.0.0/9", "10.192.0.0/10"}}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "2001:db8::/32", Except: []string{"2001:db8::/33", "2001:db8:c000::/34"}}},
			},
		),
		Entry("allow-to-private-networks",
			networkpolicy.PrivateNetworks(),
			parseStrings([]string{"10.0.0.0/16", "10.1.0.0/16", "10.2.0.0/16", "10.3.0.0/16"}),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8", Except: []string{"10.0.0.0/14"}}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "100.64.0.0/10", Except: nil}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "172.16.0.0/12", Except: nil}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "192.168.0.0/16", Except: nil}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "fc00::/7", Except: nil}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "fe80::/10", Except: nil}},
			},
		),
		Entry("allow-to-public-networks",
			networkpolicy.AllNetworks(),
			append(networkpolicy.PrivateNetworks(), parseStrings([]string{"10.0.0.0/16", "10.1.0.0/16"})...),
			[]networkingv1.NetworkPolicyPeer{
				{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: []string{"10.0.0.0/8", "100.64.0.0/10", "172.16.0.0/12", "192.168.0.0/16"}}},
				{IPBlock: &networkingv1.IPBlock{CIDR: "::/0", Except: []string{"fc00::/7", "fe80::/10"}}},
			},
		),
	)
})
