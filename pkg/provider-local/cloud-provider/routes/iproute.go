// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strconv"

	"k8s.io/klog/v2"
)

type ipLink struct {
	IfIndex   int    `json:"ifindex"`
	LinkIndex int    `json:"link_index"`
	IfName    string `json:"ifname"`
	Address   string `json:"address"`
}

type ipRule struct {
	IIF         string          `json:"iif"`
	Table       string          `json:"table"`
	DetachedIIF json.RawMessage `json:"iif_detached"`
}

func (r ipRule) IsIIFDetached() bool {
	return r.DetachedIIF != nil
}

type ipRoute struct {
	Dest    string `json:"dst"`
	Gateway string `json:"gateway"`
	Device  string `json:"dev"`
	Onlink  bool
	MTU     int
}

func (r *ipRoute) UnmarshalJSON(data []byte) error {
	// Type alias avoids infinite recursion when calling json.Unmarshal
	type Alias ipRoute

	aux := &struct {
		*Alias

		Flags   []string `json:"flags"`
		Metrics []struct {
			MTU int `json:"mtu"`
		} `json:"metrics"`
	}{
		Alias: (*Alias)(r),
	}

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	r.Onlink = slices.Contains(aux.Flags, "onlink")

	for _, m := range aux.Metrics {
		if m.MTU != 0 {
			r.MTU = m.MTU
			break
		}
	}

	return nil
}

type iprouter interface {
	ListIPRoutes(ctx context.Context, name string) ([]ipRoute, error)
	DeleteIPRoute(ctx context.Context, name, destinationCIDR, tableID string) error
	CreateIPRoute(ctx context.Context, name, destinationCIDR, device, tableID string, gatewayIP netip.Addr, onlink bool, mtu int) error

	ListIPRules(ctx context.Context, name string, ifaceFilter string, tableFilter string) ([]ipRule, error)
	CreateIPRule(ctx context.Context, name string, rule ipRule) error
	DeleteIPRule(ctx context.Context, name string, rule ipRule) error

	ListIPLinks(ctx context.Context, name string, deviceFilter string) ([]ipLink, error)
}

var _ iprouter = (*realIPRouter)(nil)

type realIPRouter struct {
	exec executor
}

func (r *realIPRouter) DeleteIPRoute(ctx context.Context, name, destinationCIDR, tableID string) error {
	cmd := []string{"ip", "route", "delete", destinationCIDR}
	if tableID != "" {
		cmd = append(cmd, "table", tableID)
	}
	_, _, err := r.exec.Execute(ctx, name, cmd)
	if err != nil && !isNoSuchProcess(err) {
		return fmt.Errorf("deleting route: %w", err)
	}
	return nil
}

func (r *realIPRouter) ListIPRoutes(ctx context.Context, name string) ([]ipRoute, error) {
	cmd := []string{"ip", "--json", "route", "list"}
	stdout, _, err := r.exec.Execute(ctx, name, cmd)
	if err != nil {
		return nil, fmt.Errorf("get route list of container: %w", err)
	}
	buf := new(bytes.Buffer)
	stdout = io.TeeReader(stdout, buf)
	routes := []ipRoute{}
	if err := json.NewDecoder(stdout).Decode(&routes); err != nil {
		return nil, fmt.Errorf("decoding ip route list json output: %w", err)
	}
	klog.V(1).Infof("ip route output: %s", buf.String())
	return routes, nil
}

func (r *realIPRouter) CreateIPRoute(ctx context.Context, name, destinationCIDR, device, tableID string, gatewayIP netip.Addr, onlink bool, mtu int) error {
	cmd := []string{"ip", "route", "add", destinationCIDR, "via", gatewayIP.String()}
	if tableID != "" {
		cmd = append(cmd, "table", tableID)
	}
	if mtu != 0 {
		cmd = append(cmd, "mtu", strconv.Itoa(mtu))
	}
	if device != "" {
		cmd = append(cmd, "dev", device)
	}
	if onlink {
		cmd = append(cmd, "onlink")
	}
	_, _, err := r.exec.Execute(ctx, name, cmd)
	if err != nil && !isFileAlreadyExists(err) {
		return fmt.Errorf("adding route: %w", err)
	}
	return nil
}

func (r *realIPRouter) ListIPLinks(ctx context.Context, name, deviceFilter string) ([]ipLink, error) {
	cmd := []string{"ip", "--json", "link", "show"}
	if deviceFilter != "" {
		cmd = append(cmd, deviceFilter)
	}
	stdout, _, err := r.exec.Execute(ctx, name, cmd)
	if err != nil {
		return nil, err
	}
	ipLinks := []ipLink{}
	if err := json.NewDecoder(stdout).Decode(&ipLinks); err != nil {
		return nil, err
	}
	return ipLinks, err
}

func (r *realIPRouter) ListIPRules(ctx context.Context, name string, ifaceFilter string, tableFilter string) ([]ipRule, error) {
	cmd := []string{"ip", "--json", "rule", "show"}
	if ifaceFilter != "" {
		cmd = append(cmd, "iif", ifaceFilter)
	}
	if tableFilter != "" {
		cmd = append(cmd, "lookup", tableFilter)
	}
	stdout, _, err := r.exec.Execute(ctx, name, cmd)
	if err != nil {
		return nil, err
	}

	var rules []ipRule
	if err := json.NewDecoder(stdout).Decode(&rules); err != nil {
		return nil, err
	}
	return rules, nil
}

func (r *realIPRouter) CreateIPRule(ctx context.Context, name string, rule ipRule) error {
	_, _, err := r.exec.Execute(ctx, name, []string{"ip", "rule", "add", "iif", rule.IIF, "lookup", rule.Table})
	if err != nil && !isFileAlreadyExists(err) {
		return err
	}
	return nil
}

func (r *realIPRouter) DeleteIPRule(ctx context.Context, name string, rule ipRule) error {
	_, _, err := r.exec.Execute(ctx, name, []string{"ip", "rule", "delete", "iif", rule.IIF, "lookup", rule.Table})
	if err != nil && !isNoSuchProcess(err) {
		return err
	}
	return nil
}
