// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

//go:generate ../../hack/generate-crds.sh -p 10-crd- --allow-dangerous-types operator.gardener.cloud monitoring.coreos.com_v1 monitoring.coreos.com_v1beta1 monitoring.coreos.com_v1alpha1
//go:generate cp 10-crd-operator.gardener.cloud_gardens.yaml ../../charts/gardener/operator/files/crd-gardens.yaml
//go:generate cp 10-crd-operator.gardener.cloud_extensions.yaml ../../charts/gardener/operator/files/crd-extensions.yaml
//go:generate cp 10-crd-operator.gardener.cloud_serviceaccountexternalidentities.yaml ../../charts/gardener/operator/files/crd-serviceaccountexternalidentities.yaml

// Package operator contains example manifests for working on operator.
package operator
