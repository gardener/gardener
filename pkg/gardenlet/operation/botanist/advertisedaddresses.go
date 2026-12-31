// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	istionetworkingv1beta1 "istio.io/client-go/pkg/apis/networking/v1beta1"
	networkingv1 "k8s.io/api/networking/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
)

// UpdateAdvertisedAddresses updates the shoot.status.advertisedAddresses with the list of
// addresses on which the API server of the shoot is accessible.
func (b *Botanist) UpdateAdvertisedAddresses(ctx context.Context) error {
	return b.Shoot.UpdateInfoStatus(ctx, b.GardenClient, false, false, func(shoot *gardencorev1beta1.Shoot) error {
		addresses, err := b.ToAdvertisedAddresses(ctx)
		if err != nil {
			return err
		}
		shoot.Status.AdvertisedAddresses = addresses
		return nil
	})
}

// ToAdvertisedAddresses returns a list of advertised addresses for a Shoot cluster.
func (b *Botanist) ToAdvertisedAddresses(ctx context.Context) ([]gardencorev1beta1.ShootAdvertisedAddress, error) {
	var addresses []gardencorev1beta1.ShootAdvertisedAddress

	if b.Shoot == nil {
		return addresses, nil
	}

	if b.Shoot.ExternalClusterDomain != nil {
		addresses = append(addresses, gardencorev1beta1.ShootAdvertisedAddress{
			Name: v1beta1constants.AdvertisedAddressExternal,
			URL:  "https://" + v1beta1helper.GetAPIServerDomain(*b.Shoot.ExternalClusterDomain),
		})
	}

	if b.Shoot.PriorExternalClusterDomain != nil {
		addresses = append(addresses, gardencorev1beta1.ShootAdvertisedAddress{
			Name: v1beta1constants.AdvertisedAddressPriorExternal,
			URL:  "https://" + v1beta1helper.GetAPIServerDomain(*b.Shoot.PriorExternalClusterDomain),
		})
	}

	if b.ControlPlaneWildcardCert != nil {
		addresses = append(addresses, gardencorev1beta1.ShootAdvertisedAddress{
			Name: v1beta1constants.AdvertisedAddressWildcardTLSSeedBound,
			URL:  "https://" + b.ComputeKubeAPIServerHost(),
		})
	}

	if b.Shoot.InternalClusterDomain != nil {
		addresses = append(addresses, gardencorev1beta1.ShootAdvertisedAddress{
			Name: v1beta1constants.AdvertisedAddressInternal,
			URL:  "https://" + v1beta1helper.GetAPIServerDomain(*b.Shoot.InternalClusterDomain),
		})
	}

	if len(b.APIServerAddress) > 0 && len(addresses) == 0 {
		addresses = append(addresses, gardencorev1beta1.ShootAdvertisedAddress{
			Name: v1beta1constants.AdvertisedAddressUnmanaged,
			URL:  "https://" + b.APIServerAddress,
		})
	}

	hasCustomIssuer := func(shoot *gardencorev1beta1.Shoot) bool {
		return shoot != nil &&
			shoot.Spec.Kubernetes.KubeAPIServer != nil &&
			shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig != nil &&
			shoot.Spec.Kubernetes.KubeAPIServer.ServiceAccountConfig.Issuer != nil
	}

	if b.Shoot.InternalClusterDomain != nil ||
		hasCustomIssuer(b.Shoot.GetInfo()) ||
		v1beta1helper.HasManagedIssuer(b.Shoot.GetInfo()) {
		externalHostname := b.Shoot.ComputeOutOfClusterAPIServerAddress(true)
		serviceAccountConfig, err := b.computeKubeAPIServerServiceAccountConfig(externalHostname)
		if err != nil {
			return nil, err
		}
		addresses = append(addresses, gardencorev1beta1.ShootAdvertisedAddress{
			Name: v1beta1constants.AdvertisedAddressServiceAccountIssuer,
			URL:  serviceAccountConfig.Issuer,
		})
	}

	ingressItems, err := b.GetIngressAdvertisedEndpoints(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get ingress advertised endpoints: %w", err)
	}
	addresses = append(addresses, ingressItems...)

	virtualServiceItems, err := b.GetVirtualServiceAdvertisedEndpoints(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get virtual service advertised endpoints: %w", err)
	}
	addresses = append(addresses, virtualServiceItems...)

	return addresses, nil
}

// GetIngressAdvertisedEndpoints returns a list of
// [gardencorev1beta1.ShootAdvertisedAddress] items, which have been derived
// from any existing [networkingv1.Ingress] resources labeled with
// [v1beta1constants.LabelShootEndpointAdvertise].
func (b *Botanist) GetIngressAdvertisedEndpoints(ctx context.Context) ([]gardencorev1beta1.ShootAdvertisedAddress, error) {
	var (
		result      = make([]gardencorev1beta1.ShootAdvertisedAddress, 0)
		priorities  = make(map[string]int32)
		ingressList networkingv1.IngressList
	)

	if err := b.SeedClientSet.Client().List(
		ctx,
		&ingressList,
		client.InNamespace(b.Shoot.ControlPlaneNamespace),
		client.MatchingLabels(map[string]string{
			v1beta1constants.LabelShootEndpointAdvertise: "true",
		}),
	); err != nil {
		return nil, fmt.Errorf("failed to list ingress resources: %w", err)
	}

	// Only the TLS items are processed, since
	// [gardencorev1beta1.ShootAdvertisedAddress] is constrained to https://
	// endpoints only.
	for _, ingress := range ingressList.Items {
		var application *string
		if v, ok := ingress.Labels[v1beta1constants.LabelShootEndpointApplication]; ok && v != "" {
			application = &v
		}
		priority := priorityFromLabels(ingress.Labels)
		for tlsIdx, tlsItem := range ingress.Spec.TLS {
			for hostIdx, hostItem := range tlsItem.Hosts {
				if strings.Contains(hostItem, "*") {
					continue
				}

				name := fmt.Sprintf("ingress/%s/%d/%d", ingress.Name, tlsIdx, hostIdx)
				priorities[name] = priority
				result = append(result, gardencorev1beta1.ShootAdvertisedAddress{
					Name:        name,
					URL:         fmt.Sprintf("https://%s", hostItem),
					Application: application,
				})
			}
		}
	}

	sortByPriorityThenName(result, priorities)

	return result, nil
}

// GetVirtualServiceAdvertisedEndpoints returns a list of
// [gardencorev1beta1.ShootAdvertisedAddress] items, which have been derived
// from any existing [istionetworkingv1beta1.VirtualService] resources labeled with
// [v1beta1constants.LabelShootEndpointAdvertise].
func (b *Botanist) GetVirtualServiceAdvertisedEndpoints(ctx context.Context) ([]gardencorev1beta1.ShootAdvertisedAddress, error) {
	var (
		result             = make([]gardencorev1beta1.ShootAdvertisedAddress, 0)
		priorities         = make(map[string]int32)
		virtualServiceList istionetworkingv1beta1.VirtualServiceList
	)

	if err := b.SeedClientSet.Client().List(
		ctx,
		&virtualServiceList,
		client.InNamespace(b.Shoot.ControlPlaneNamespace),
		client.MatchingLabels(map[string]string{
			v1beta1constants.LabelShootEndpointAdvertise: "true",
		}),
	); err != nil {
		return nil, fmt.Errorf("failed to list virtual service resources: %w", err)
	}

	for _, virtualService := range virtualServiceList.Items {
		var application *string
		if v, ok := virtualService.Labels[v1beta1constants.LabelShootEndpointApplication]; ok && v != "" {
			application = &v
		}
		priority := priorityFromLabels(virtualService.Labels)
		for hostIdx, hostItem := range virtualService.Spec.Hosts {
			if strings.Contains(hostItem, "*") {
				continue
			}

			name := fmt.Sprintf("virtualservice/%s/%d", virtualService.Name, hostIdx)
			priorities[name] = priority
			result = append(result, gardencorev1beta1.ShootAdvertisedAddress{
				Name:        name,
				URL:         fmt.Sprintf("https://%s", hostItem),
				Application: application,
			})
		}
	}

	sortByPriorityThenName(result, priorities)

	return result, nil
}

// priorityFromLabels returns the value of the priority label. Resources with a missing, non-numeric or out-of-range
// (larger than the maximum int32) priority get -1 and hence rank last.
func priorityFromLabels(labels map[string]string) int32 {
	priority, err := strconv.ParseUint(labels[v1beta1constants.LabelShootEndpointPriority], 10, 31)
	if err != nil {
		return -1
	}

	return int32(priority)
}

// sortByPriorityThenName sorts the addresses by descending priority, equal priorities by name.
func sortByPriorityThenName(addresses []gardencorev1beta1.ShootAdvertisedAddress, priorities map[string]int32) {
	slices.SortStableFunc(addresses, func(a, b gardencorev1beta1.ShootAdvertisedAddress) int {
		return cmp.Or(cmp.Compare(priorities[b.Name], priorities[a.Name]), strings.Compare(a.Name, b.Name))
	})
}
