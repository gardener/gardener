// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist

import (
	"context"
	"fmt"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	vpnseedserver "github.com/gardener/gardener/pkg/component/networking/vpn/seedserver"
	vpnshoot "github.com/gardener/gardener/pkg/component/networking/vpn/shoot"
	"github.com/gardener/gardener/pkg/component/shared"
)

// DefaultVPNShoot returns a deployer for the VPNShoot
func (b *Botanist) DefaultVPNShoot() (vpnshoot.Interface, error) {
	if b.Shoot.IsWorkerless || b.Shoot.IsSelfHosted() {
		return nil, nil
	}

	return shared.NewVPNShoot(
		b.SeedClientSet.Client(),
		b.Shoot.ControlPlaneNamespace,
		b.SecretsManager,
		b.ShootVersion(),
		b.Shoot.GetInfo().Spec.Networking.IPFamilies,
		b.Shoot.VPNHighAvailabilityEnabled,
		b.Shoot.VPNHighAvailabilityNumberOfSeedServers,
		b.Shoot.VPNHighAvailabilityNumberOfShootClients,
		b.Seed.GetInfo().Spec.Networks.Pods,
		vpnshoot.Values{
			VPAEnabled:        b.Shoot.WantsVerticalPodAutoscaler,
			VPAUpdateDisabled: b.Shoot.VPNVPAUpdateDisabled,
			ReversedVPN: vpnshoot.ReversedVPNValues{
				Endpoint: b.outOfClusterAPIServerFQDN(),
			},
			AutoMTU: b.Shoot.VPNAutoMTU,
		},
	)
}

// DeployVPNShoot deploys the vpn-shoot.
func (b *Botanist) DeployVPNShoot(ctx context.Context) error {
	b.Shoot.Components.SystemComponents.VPNShoot.SetPodNetworkCIDRs(b.Shoot.Networks.Pods)
	b.Shoot.Components.SystemComponents.VPNShoot.SetServiceNetworkCIDRs(b.Shoot.Networks.Services)
	b.Shoot.Components.SystemComponents.VPNShoot.SetNodeNetworkCIDRs(b.Shoot.Networks.Nodes)

	if err := b.Shoot.Components.SystemComponents.VPNShoot.Deploy(ctx); err != nil {
		return err
	}

	return b.Shoot.UpdateInfoStatus(ctx, b.GardenClient, true, false, func(shoot *gardencorev1beta1.Shoot) error {
		condition := v1beta1helper.GetOrInitConditionWithClock(b.Clock, shoot.Status.Constraints, gardencorev1beta1.ShootUsesUnifiedHTTPProxyPort)
		condition = v1beta1helper.UpdatedConditionWithClock(b.Clock, condition, gardencorev1beta1.ConditionTrue, "ShootUsesUnifiedHTTPProxyPort", fmt.Sprintf("Shoot uses http-proxy port %d for VPN", vpnseedserver.HTTPProxyGatewayPort))
		shoot.Status.Constraints = v1beta1helper.MergeConditions(shoot.Status.Constraints, condition)
		return nil
	})
}
