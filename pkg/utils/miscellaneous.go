// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/elliotchance/orderedmap/v3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilnet "k8s.io/apimachinery/pkg/util/net"
)

// MergeMaps takes two maps <a>, <b> and merges them. If <b> defines a value with a key
// already existing in the <a> map, the <a> value for that key will be overwritten.
func MergeMaps(a, b map[string]any) map[string]any {
	var values = make(map[string]any, len(b))

	for i, v := range b {
		existing, ok := a[i]
		values[i] = v

		switch elem := v.(type) {
		case map[string]any:
			if ok {
				if extMap, ok := existing.(map[string]any); ok {
					values[i] = MergeMaps(extMap, elem)
				}
			}
		default:
			values[i] = v
		}
	}

	for i, v := range a {
		if _, ok := values[i]; !ok {
			values[i] = v
		}
	}

	return values
}

// MergeStringMaps merges the content of the newMaps with the oldMap. If a key already exists then
// it gets overwritten by the last value with the same key.
func MergeStringMaps[T any](oldMap map[string]T, newMaps ...map[string]T) map[string]T {
	var out map[string]T

	if oldMap != nil {
		out = make(map[string]T, len(oldMap))
	}
	maps.Copy(out, oldMap)

	for _, newMap := range newMaps {
		if newMap != nil && out == nil {
			out = make(map[string]T)
		}

		maps.Copy(out, newMap)
	}

	return out
}

// CreateMapFromSlice converts the values of an array to a map using a key function.
func CreateMapFromSlice[K comparable, T any](arr []T, keyFunc func(T) K) map[K]T {
	return maps.Collect(CreateOrderedMapFromSlice(arr, keyFunc).AllFromFront())
}

// CreateOrderedMapFromSlice converts the values of an array to an ordered map using a key function.
func CreateOrderedMapFromSlice[K comparable, T any](arr []T, keyFunc func(T) K) *orderedmap.OrderedMap[K, T] {
	mapped := orderedmap.NewOrderedMapWithCapacity[K, T](len(arr))
	if keyFunc == nil {
		return mapped
	}
	for _, value := range arr {
		mapped.Set(keyFunc(value), value)
	}
	return mapped
}

// HasTimeElapsed takes a <timestamp> and a <duration> checks whether the elapsed time until now is less than the <duration>.
// If yes, it returns false (i.e. the <duration> has not elapsed yet), otherwise it returns true (i.e. the <duration> has elapsed).
func HasTimeElapsed(timestamp *metav1.Time, duration time.Duration) bool {
	if timestamp == nil {
		return true
	}

	var (
		end = metav1.NewTime(timestamp.Time.UTC().Add(duration))
		now = metav1.NewTime(time.Now().UTC())
	)
	return !now.Before(&end)
}

// FindFreePort finds a free port on the host machine and returns it.
func FindFreePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}

	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// emailVerifyRegex is used to verify the validity of an email.
var emailVerifyRegex = regexp.MustCompile(`^[^@]+@(?:[a-zA-Z-0-9]+\.)+[a-zA-Z]{2,}$`)

// TestEmail validates the provided <email> against a regular expression and returns whether it matches.
func TestEmail(email string) bool {
	return emailVerifyRegex.MatchString(email)
}

// IDForKeyWithOptionalValue returns an identifier for the given key + optional value.
func IDForKeyWithOptionalValue(key string, value *string) string {
	v := ""
	if value != nil {
		v = "=" + *value
	}
	return key + v
}

// Indent indents the given string with the given number of spaces.
func Indent(str string, spaces int) string {
	return strings.ReplaceAll(str, "\n", "\n"+strings.Repeat(" ", spaces))
}

// ShallowCopyMapStringInterface creates a shallow copy of the given map.
func ShallowCopyMapStringInterface(values map[string]any) map[string]any {
	copiedValues := make(map[string]any, len(values))
	maps.Copy(copiedValues, values)
	return copiedValues
}

// IifString returns onTrue if the condition is true, and onFalse otherwise.
// It is similar to the ternary operator (?:) and the IIF function (see https://en.wikipedia.org/wiki/IIf) in other languages.
func IifString(condition bool, onTrue, onFalse string) string {
	if condition {
		return onTrue
	}
	return onFalse
}

// InterfaceMapToStringMap translates map[string]any to map[string]string.
func InterfaceMapToStringMap(in map[string]any) map[string]string {
	m := make(map[string]string, len(in))
	for k, v := range in {
		m[k] = fmt.Sprint(v)
	}
	return m
}

// FilterEntriesByFilterFn returns a list of entries which passes the filter function.
func FilterEntriesByFilterFn(entries []string, filterFn func(entry string) bool) []string {
	var result []string
	for _, entry := range entries {
		if filterFn != nil && !filterFn(entry) {
			continue
		}

		result = append(result, entry)
	}
	return result
}

// ComputeOffsetIP parses the provided <subnet> and offsets with the value of <offset>.
// For example, <subnet> = 100.64.0.0/11 and <offset> = 10 the result would be 100.64.0.10
// IPv6 and IPv4 is supported.
func ComputeOffsetIP(subnet *net.IPNet, offset int64) (net.IP, error) {
	if subnet == nil {
		return nil, errors.New("subnet is nil")
	}

	isIPv6 := false

	bytes := subnet.IP.To4()
	if bytes == nil {
		isIPv6 = true
		bytes = subnet.IP.To16()
	}

	ip := net.IP(big.NewInt(0).Add(big.NewInt(0).SetBytes(bytes), big.NewInt(offset)).Bytes())

	if !subnet.Contains(ip) {
		return nil, fmt.Errorf("cannot compute IP with offset %d - subnet %q too small", offset, subnet)
	}

	// there is no broadcast address on IPv6
	if isIPv6 {
		return ip, nil
	}

	for i := range ip {
		// IP address is not the same, so it's not the broadcast ip.
		if ip[i] != ip[i]|^subnet.Mask[i] {
			return ip.To4(), nil
		}
	}

	return nil, fmt.Errorf("computed IPv4 address %q is broadcast for subnet %q", ip, subnet)
}

// SplitAndTrimString returns a new slice from a string separated by the given separator with all empty entries removed.
func SplitAndTrimString(s, sep string) []string {
	if len(s) == 0 {
		return nil
	}

	result := strings.Split(s, sep)
	for i := range result {
		result[i] = strings.TrimSpace(result[i])
	}

	return result
}

// PreferredIPAddress returns the IPv4 or IPv6 address for the given IP addresses. If no IP could be found, nil is returned.
func PreferredIPAddress(preferIPv6 bool, addrs ...net.IP) net.IP {
	var fallback net.IP

	for _, addr := range addrs {
		if isIPv6 := addr.To4() == nil; isIPv6 == preferIPv6 {
			return addr
		}
		if fallback == nil {
			fallback = addr
		}
	}

	return fallback
}

var (
	// LookupIP is an alias for net.LookupIP that can be overridden in tests.
	LookupIP = net.LookupIP
	// ResolveBindAddress is an alias for utilnet.ResolveBindAddress that can be overridden in tests.
	ResolveBindAddress = utilnet.ResolveBindAddress
)

// chooseHostIP resolves the host's IP address for the preferred IP family using the default route.
func chooseHostIP(preferIPv6 bool) (net.IP, error) {
	bindAddress := net.IPv4zero
	if preferIPv6 {
		bindAddress = net.IPv6unspecified
	}
	return ResolveBindAddress(bindAddress)
}

// MachineIP returns the IP address based on the given hostname. It prefers IPv6 addresses if indicated, yet falling
// back to any available address. If hostname lookup fails or yields no address, it falls back to resolving the host's
// IP address via the default route.
// Similar to https://github.com/kubernetes/kubernetes/blob/ec9f0d55360f74337f9ef40879434a063821ff5b/pkg/kubelet/nodestatus/setters.go#L162-L178
func MachineIP(hostName string, preferIPv6 bool) (net.IP, error) {
	if addrs, err := LookupIP(hostName); err == nil {
		if ip := PreferredIPAddress(preferIPv6, addrs...); ip != nil {
			return ip, nil
		}
	}

	ip, err := chooseHostIP(preferIPv6)
	if err != nil {
		return nil, fmt.Errorf("failed to determine IP address for machine %s from default route: %w", hostName, err)
	}

	return ip, nil
}
