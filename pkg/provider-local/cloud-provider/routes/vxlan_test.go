// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"context"
	"net"
	"net/netip"
)

var (
	fakeTunnelIP = netip.MustParseAddr("10.1.1.1")
	fakeVtepMAC  net.HardwareAddr
)

func init() {
	var err error
	fakeVtepMAC, err = net.ParseMAC("02:42:0a:fe:64:ab")
	if err != nil {
		panic(err)
	}
}

type fakeVxlanEnsurer struct{}

// EnsureDevice implements [vxlanEnsurer].
func (f *fakeVxlanEnsurer) EnsureDevice(_ context.Context, _ string, _ int, _ int) (netip.Addr, net.HardwareAddr, error) {
	return fakeTunnelIP, fakeVtepMAC, nil
}

// EnsureEndpoint implements [vxlanEnsurer].
func (f *fakeVxlanEnsurer) EnsureEndpoint(_ context.Context, _ string, _ net.HardwareAddr, _ netip.Addr, _ netip.Addr) error {
	return nil
}
