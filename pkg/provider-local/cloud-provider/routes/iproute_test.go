// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"context"
	"net/netip"
	"slices"
	"sync"
)

type routingTable map[string][]ipRoute

type fakeIPRouter struct {
	mu sync.Mutex

	Links  map[string][]ipLink
	Routes map[string]routingTable
	Rules  map[string][]ipRule
}

// CreateIPRoute implements [iprouter].
func (f *fakeIPRouter) CreateIPRoute(_ context.Context, name string, destinationCIDR string, device string, tableID string, gatewayIP netip.Addr, onlink bool, mtu int) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	r := ipRoute{
		Dest:    destinationCIDR,
		Gateway: gatewayIP.String(),
		Device:  device,
		Onlink:  onlink,
		MTU:     mtu,
	}

	routingTables, ok := f.Routes[name]
	var routes []ipRoute
	if ok {
		// name entry exists
		routes, ok = routingTables[tableID]
		if ok {
			if slices.Contains(routes, r) {
				// already exists, nothing to do
				return nil
			}
		}
	} else {
		f.Routes[name] = routingTable{}
	}
	routes = append(routes, r)
	f.Routes[name][tableID] = routes
	return nil
}

// CreateIPRule implements [iprouter].
func (f *fakeIPRouter) CreateIPRule(_ context.Context, name string, rule ipRule) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	rules, ok := f.Rules[name]
	if ok {
		if slices.ContainsFunc(rules, func(r ipRule) bool {
			return r.IIF == rule.IIF && r.Table == rule.Table
		}) {
			// already exists, nothing to do
			return nil
		}
	}
	rules = append(rules, rule)
	f.Rules[name] = rules
	return nil
}

// DeleteIPRoute implements [iprouter].
func (f *fakeIPRouter) DeleteIPRoute(_ context.Context, name string, destinationCIDR string, tableID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	routes, ok := f.Routes[name]
	if !ok {
		return nil
	}
	rt, ok := routes[tableID]
	if !ok {
		return nil
	}
	rt = slices.DeleteFunc(rt, func(route ipRoute) bool {
		return route.Dest == destinationCIDR
	})
	f.Routes[name][tableID] = rt
	return nil
}

// DeleteIPRule implements [iprouter].
func (f *fakeIPRouter) DeleteIPRule(_ context.Context, name string, rule ipRule) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	rules, ok := f.Rules[name]
	if !ok {
		return nil
	}
	rules = slices.DeleteFunc(rules, func(r ipRule) bool {
		return rule.IIF == r.IIF && rule.Table == r.Table
	})
	f.Rules[name] = rules

	return nil
}

// ListIPLinks implements [iprouter].
func (f *fakeIPRouter) ListIPLinks(_ context.Context, name string, deviceFilter string) ([]ipLink, error) {
	links, ok := f.Links[name]
	if !ok {
		return []ipLink{}, nil
	}
	// create a copy so we do not modify our state
	links = slices.Clone(links)
	if deviceFilter != "" {
		links = slices.DeleteFunc(links, func(l ipLink) bool {
			return l.IfName != deviceFilter
		})
	}
	return links, nil
}

// ListIPRoutes implements [iprouter].
func (f *fakeIPRouter) ListIPRoutes(_ context.Context, name string) ([]ipRoute, error) {
	rt, ok := f.Routes[name]
	if !ok {
		return []ipRoute{}, nil
	}
	var allRoutes []ipRoute
	// we do not care about table ids in this case
	for _, routes := range rt {
		allRoutes = append(allRoutes, routes...)
	}
	return allRoutes, nil
}

// ListIPRules implements [iprouter].
func (f *fakeIPRouter) ListIPRules(_ context.Context, name string, ifaceFilter string, tableFilter string) ([]ipRule, error) {
	rules, ok := f.Rules[name]
	if !ok {
		return []ipRule{}, nil
	}
	// create a copy so we do not modify our state
	rules = slices.Clone(rules)
	if ifaceFilter != "" {
		rules = slices.DeleteFunc(rules, func(r ipRule) bool {
			return r.IIF != ifaceFilter
		})
	}
	if tableFilter != "" {
		rules = slices.DeleteFunc(rules, func(r ipRule) bool {
			return r.Table != tableFilter
		})
	}
	return rules, nil
}

var _ iprouter = (*fakeIPRouter)(nil)
