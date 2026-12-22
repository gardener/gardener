// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardener

import (
	corev1 "k8s.io/api/core/v1"
)

// ReconcileTopologyAwareRoutingSettings adds or removes the required annotation, label and spec field to make a Service topology-aware.
func ReconcileTopologyAwareRoutingSettings(service *corev1.Service, topologyAwareRoutingEnabled bool) {
	service.Spec.TrafficDistribution = nil

	if !topologyAwareRoutingEnabled {
		return
	}
	service.Spec.TrafficDistribution = new(corev1.ServiceTrafficDistributionPreferSameZone)
}
