// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package seed

import (
	"context"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	extensionsv1alpha1helper "github.com/gardener/gardener/pkg/api/extensions/v1alpha1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/component"
	"github.com/gardener/gardener/pkg/component/extensions/dnsrecord"
	seedpkg "github.com/gardener/gardener/pkg/gardenlet/operation/seed"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
)

func (r *Reconciler) newIngressDNSRecord(ctx context.Context, log logr.Logger, seed *seedpkg.Seed, loadBalancerAddress string) (component.DeployMigrateWaiter, error) {
	credentialsDeployer, err := getDNSProviderCredentialsDeployer(ctx, r.GardenClient, seed.GetInfo())
	if err != nil {
		return nil, err
	}

	values := &dnsrecord.Values{
		Name:                         "seed-ingress",
		SecretName:                   "seed-ingress",
		Namespace:                    r.GardenNamespace,
		DNSName:                      seed.GetIngressFQDN("*"),
		RecordType:                   extensionsv1alpha1helper.GetDNSRecordType(loadBalancerAddress),
		ReconcileOnlyOnChangeOrError: true,
		IPStack:                      gardenerutils.GetIPStackForSeed(seed.GetInfo()),
	}

	if provider := seed.GetInfo().Spec.DNS.Provider; provider != nil {
		values.Type = provider.Type
	}

	if loadBalancerAddress != "" {
		values.Values = []string{loadBalancerAddress}
	}

	return dnsrecord.New(
		log,
		r.SeedClientSet.Client(),
		values,
		dnsrecord.DefaultInterval,
		dnsrecord.DefaultSevereThreshold,
		dnsrecord.DefaultTimeout,
		credentialsDeployer,
	), nil
}

func getDNSProviderCredentialsDeployer(ctx context.Context, gardenClient client.Reader, seed *gardencorev1beta1.Seed) (dnsrecord.CredentialsDeployFunc, error) {
	if dnsConfig := seed.Spec.DNS; dnsConfig.Provider != nil {
		credentials, err := kubernetesutils.GetCredentialsByObjectReference(ctx, gardenClient, *dnsConfig.Provider.CredentialsRef)
		if err != nil {
			return nil, err
		}
		return dnsrecord.CredentialsDeployerFromCredentials(credentials, seed), nil
	}
	return nil, nil
}
