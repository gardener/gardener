// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and Gardener contributors
//
// SPDX-License-Identifier: Apache-2.0

package shared

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gardener/gardener/imagevector"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	vpnseedserver "github.com/gardener/gardener/pkg/component/networking/vpn/seedserver"
	vpnshoot "github.com/gardener/gardener/pkg/component/networking/vpn/shoot"
	imagevectorutils "github.com/gardener/gardener/pkg/utils/imagevector"
	secretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager"
)

// NewVPNShoot instantiates a new vpn-shoot component.
func NewVPNShoot(
	cl client.Client,
	namespace string,
	sm secretsmanager.Interface,
	shootVersion string,
	ipFamilies []gardencorev1beta1.IPFamily,
	haEnabled bool,
	haNumSeedServers int,
	haNumShootClients int,
	seedPodNetwork string,
	values vpnshoot.Values,
) (vpnshoot.Interface, error) {
	image, err := imagevector.Containers().FindImage(
		imagevector.ContainerImageNameVpnClient,
		imagevectorutils.RuntimeVersion(shootVersion),
		imagevectorutils.TargetVersion(shootVersion),
	)
	if err != nil {
		return nil, err
	}

	values.Image = image.String()
	values.ReversedVPN.Header = "outbound|1194||" + vpnseedserver.ServiceName + "." + namespace + ".svc.cluster.local"
	values.ReversedVPN.IPFamilies = ipFamilies
	values.HighAvailabilityEnabled = haEnabled
	values.HighAvailabilityNumberOfSeedServers = haNumSeedServers
	values.HighAvailabilityNumberOfShootClients = haNumShootClients
	values.SeedPodNetwork = seedPodNetwork

	return vpnshoot.New(cl, namespace, sm, values), nil
}
