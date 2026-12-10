// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and Gardener contributors
//
// SPDX-License-Identifier: Apache-2.0

package botanist

import (
	"context"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	extensionsv1alpha1helper "github.com/gardener/gardener/pkg/api/extensions/v1alpha1/helper"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsdnsrecord "github.com/gardener/gardener/pkg/component/extensions/dnsrecord"
	vpnshoot "github.com/gardener/gardener/pkg/component/networking/vpn/shoot"
	"github.com/gardener/gardener/pkg/component/shared"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
)

const dnsRecordLiveMigrationVPNName = "vpn-shoot-temp"

// LiveMigrationTemporaryVPNDNSName returns the hostname for the temporary VPN DNS record created during live
// control plane migration.
func LiveMigrationTemporaryVPNDNSName(clusterDomain string) string {
	return "vpn-migration." + clusterDomain
}

// temporaryVPNDomain returns the DNS domain (provider/zone/credentials) and the cluster domain used for the temporary
// VPN record during live control plane migration.
func (b *Botanist) temporaryVPNDomain() (*gardenerutils.Domain, string) {
	if b.Shoot.InternalClusterDomain != nil && (b.Shoot.ExternalClusterDomain == nil || v1beta1helper.ShootUsesUnmanagedDNS(b.Shoot.GetInfo())) {
		return b.Garden.InternalDomain, *b.Shoot.InternalClusterDomain
	}

	return b.Shoot.ExternalDomain, *b.Shoot.ExternalClusterDomain
}

// DefaultLiveMigrationVPNDNSRecord returns a DNSRecord deployer for the temporary VPN endpoint
// (vpn-migration.<clusterDomain>). It is built analogously to DefaultInternalDNSRecord but prefers the internal domain and
// falls back to the external domain when no managed internal domain is available.
func (b *Botanist) DefaultLiveMigrationVPNDNSRecord() extensionsdnsrecord.Interface {
	if b.Shoot.IsWorkerless || b.Shoot.IsSelfHosted() {
		return nil
	}

	domain, clusterDomain := b.temporaryVPNDomain()

	values := &extensionsdnsrecord.Values{
		Name:              b.Shoot.GetInfo().Name + "-" + dnsRecordLiveMigrationVPNName,
		SecretName:        DNSRecordSecretPrefix + "-" + b.Shoot.GetInfo().Name + "-" + dnsRecordLiveMigrationVPNName,
		Namespace:         b.Shoot.ControlPlaneNamespace,
		DNSName:           LiveMigrationTemporaryVPNDNSName(clusterDomain),
		Type:              domain.Provider,
		TTL:               b.dnsRecordTTLSeconds(),
		AnnotateOperation: true,
		IPStack:           gardenerutils.GetIPStackForShoot(b.Shoot.GetInfo()),
		Labels: map[string]string{
			v1beta1constants.LabelRole:  dnsRecordLiveMigrationVPNName,
			v1beta1constants.GardenRole: v1beta1constants.GardenRoleControlPlane,
		},
	}
	if domain.Zone != "" {
		values.Zone = &domain.Zone
	}

	return extensionsdnsrecord.New(
		b.Logger,
		b.SeedClientSet.Client(),
		values,
		extensionsdnsrecord.DefaultInterval,
		extensionsdnsrecord.DefaultSevereThreshold,
		extensionsdnsrecord.DefaultTimeout,
		extensionsdnsrecord.CredentialsDeployerFromCredentials(domain.Credentials, b.Shoot.GetInfo()),
	)
}

// DeployLiveMigrationVPNDNSRecord sets the record type and value from the destination seed's Istio LB address
// (b.APIServerAddress) and deploys the DNS record.
func (b *Botanist) DeployLiveMigrationVPNDNSRecord(ctx context.Context) error {
	b.Shoot.Components.Extensions.LiveMigrationVPNDNSRecord.SetRecordType(extensionsv1alpha1helper.GetDNSRecordType(b.APIServerAddress))
	b.Shoot.Components.Extensions.LiveMigrationVPNDNSRecord.SetValues([]string{b.APIServerAddress})
	return b.Shoot.Components.Extensions.LiveMigrationVPNDNSRecord.Deploy(ctx)
}

// DestroyLiveMigrationVPNDNSRecord destroys the vpn-migration DNS record and waits for cleanup.
func (b *Botanist) DestroyLiveMigrationVPNDNSRecord(ctx context.Context) error {
	if err := b.Shoot.Components.Extensions.LiveMigrationVPNDNSRecord.Destroy(ctx); err != nil {
		return err
	}
	return b.Shoot.Components.Extensions.LiveMigrationVPNDNSRecord.WaitCleanup(ctx)
}

// DefaultTemporaryVPNShoot returns the vpn-shoot-temp component deployed on the destination seed during live
// migration. It tunnels to the destination via the dedicated vpn-migration.<clusterDomain> endpoint (internal domain
// preferred, external domain as fallback), giving the new kube-apiserver a path into the shoot network before DNS is
// cut over.
func (b *Botanist) DefaultTemporaryVPNShoot() (vpnshoot.Interface, error) {
	if b.Shoot.IsWorkerless || b.Shoot.IsSelfHosted() {
		return nil, nil
	}

	_, clusterDomain := b.temporaryVPNDomain()
	endpoint := LiveMigrationTemporaryVPNDNSName(clusterDomain)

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
			ReversedVPN: vpnshoot.ReversedVPNValues{
				Endpoint: endpoint + ".",
			},
			// Offset the temporary clients' bonding indices to N..2N-1 so they don't collide with the permanent
			// vpn-shoot's 0..N-1 on the shared destination vpn-seed-server.
			ClientIndexOffset: b.Shoot.VPNHighAvailabilityNumberOfShootClients,
			NameSuffix:        "temp",
		},
	)
}

// DeployTemporaryVPNShoot deploys the temporary vpn-shoot.
func (b *Botanist) DeployTemporaryVPNShoot(ctx context.Context) error {
	b.Shoot.Components.SystemComponents.TemporaryVPNShoot.SetPodNetworkCIDRs(b.Shoot.Networks.Pods)
	b.Shoot.Components.SystemComponents.TemporaryVPNShoot.SetServiceNetworkCIDRs(b.Shoot.Networks.Services)
	b.Shoot.Components.SystemComponents.TemporaryVPNShoot.SetNodeNetworkCIDRs(b.Shoot.Networks.Nodes)
	return b.Shoot.Components.SystemComponents.TemporaryVPNShoot.Deploy(ctx)
}

// DestroyTemporaryVPNShoot deletes the temporary vpn-shoot.
func (b *Botanist) DestroyTemporaryVPNShoot(ctx context.Context) error {
	return b.Shoot.Components.SystemComponents.TemporaryVPNShoot.Destroy(ctx)
}
