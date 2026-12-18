// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package health

import (
	"errors"
	"fmt"

	victoriametricsv1 "github.com/VictoriaMetrics/operator/api/operator/v1"
	victoriametricsv1beta1 "github.com/VictoriaMetrics/operator/api/operator/v1beta1"
	otelv1beta1 "github.com/open-telemetry/opentelemetry-operator/apis/v1beta1"
	"k8s.io/utils/ptr"
)

// CheckVLSingle checks whether the given VLSingle is healthy.
// A VLSingle is considered healthy if the operator reports the update status 'operational'.
func CheckVLSingle(vlSingle *victoriametricsv1.VLSingle) error {
	if status := vlSingle.Status.UpdateStatus; status != victoriametricsv1beta1.UpdateStatusOperational {
		if vlSingle.Status.Reason != "" {
			return fmt.Errorf("update status is %q (%q expected): %s", status, victoriametricsv1beta1.UpdateStatusOperational, vlSingle.Status.Reason)
		}
		return fmt.Errorf("update status is %q (%q expected)", status, victoriametricsv1beta1.UpdateStatusOperational)
	}

	return nil
}

// CheckOpenTelemetryCollector checks whether the given OpenTelemetryCollector is healthy.
// The ready and total number of replicas are read from 'status.scale.statusReplicas' (<ready>/<total>), where
// total is the number of non-terminated pods that currently exist. An OpenTelemetryCollector is considered healthy if
//   - the number of ready replicas is not less than the desired number of replicas.
//   - all existing pods are ready.
func CheckOpenTelemetryCollector(collector *otelv1beta1.OpenTelemetryCollector) error {
	statusReplicas := collector.Status.Scale.StatusReplicas
	if statusReplicas == "" {
		return errors.New("status replicas have not been reported yet")
	}

	var ready, total int32
	if _, err := fmt.Sscanf(statusReplicas, "%d/%d", &ready, &total); err != nil {
		return fmt.Errorf("failed to parse status replicas %q (expected format \"<ready>/<total>\"): %s", statusReplicas, err.Error())
	}

	if desired := ptr.Deref(collector.Spec.Replicas, 1); ready < desired {
		return fmt.Errorf("not enough ready replicas (%d/%d)", ready, desired)
	}

	if ready < total {
		return fmt.Errorf("not all replicas are ready (%d/%d)", ready, total)
	}

	return nil
}
