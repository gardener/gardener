// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package health_test

import (
	victoriametricsv1 "github.com/VictoriaMetrics/operator/api/operator/v1"
	victoriametricsv1beta1 "github.com/VictoriaMetrics/operator/api/operator/v1beta1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	otelv1beta1 "github.com/open-telemetry/opentelemetry-operator/apis/v1beta1"

	"github.com/gardener/gardener/pkg/utils/kubernetes/health"
)

var _ = Describe("Logging", func() {
	Describe("#CheckVLSingle", func() {
		var vlSingle *victoriametricsv1.VLSingle

		BeforeEach(func() {
			vlSingle = &victoriametricsv1.VLSingle{
				Status: victoriametricsv1.VLSingleStatus{
					StatusMetadata: victoriametricsv1beta1.StatusMetadata{
						UpdateStatus: victoriametricsv1beta1.UpdateStatusOperational,
					},
				},
			}
		})

		It("should return no error because VLSingle is operational", func() {
			Expect(health.CheckVLSingle(vlSingle)).To(Succeed())
		})

		It("should return an error including the reason because update status is failed", func() {
			vlSingle.Status.UpdateStatus = victoriametricsv1beta1.UpdateStatusFailed
			vlSingle.Status.Reason = "timeout waiting for pod"

			Expect(health.CheckVLSingle(vlSingle)).To(MatchError(`update status is "failed" ("operational" expected): timeout waiting for pod`))
		})

		It("should return an error because update status is expanding", func() {
			vlSingle.Status.UpdateStatus = victoriametricsv1beta1.UpdateStatusExpanding

			Expect(health.CheckVLSingle(vlSingle)).To(MatchError(`update status is "expanding" ("operational" expected)`))
		})

		It("should return an error because update status is not reported yet", func() {
			vlSingle.Status.UpdateStatus = ""

			Expect(health.CheckVLSingle(vlSingle)).To(MatchError(`update status is "" ("operational" expected)`))
		})
	})

	Describe("#CheckOpenTelemetryCollector", func() {
		var collector *otelv1beta1.OpenTelemetryCollector

		BeforeEach(func() {
			collector = &otelv1beta1.OpenTelemetryCollector{
				Status: otelv1beta1.OpenTelemetryCollectorStatus{
					Scale: otelv1beta1.ScaleSubresourceStatus{StatusReplicas: "1/1"},
				},
			}
		})

		It("should return no error because all replicas are ready", func() {
			Expect(health.CheckOpenTelemetryCollector(collector)).To(Succeed())
		})

		It("should return an error during a stuck rolling update because not all existing replicas are ready", func() {
			collector.Status.Scale.StatusReplicas = "1/2"

			Expect(health.CheckOpenTelemetryCollector(collector)).To(MatchError("not all replicas are ready (1/2)"))
		})

		It("should honor the desired replicas of the spec", func() {
			collector.Spec.Replicas = new(int32(2))

			Expect(health.CheckOpenTelemetryCollector(collector)).To(MatchError("not enough ready replicas (1/2)"))

			collector.Status.Scale.StatusReplicas = "2/2"
			Expect(health.CheckOpenTelemetryCollector(collector)).To(Succeed())
		})

		It("should return an error because no pod exists although one is desired", func() {
			collector.Status.Scale.StatusReplicas = "0/0"

			Expect(health.CheckOpenTelemetryCollector(collector)).To(MatchError("not enough ready replicas (0/1)"))
		})

		It("should return no error because no pod is desired (e.g. hibernated shoot) and none exists", func() {
			collector.Spec.Replicas = new(int32(0))
			collector.Status.Scale.StatusReplicas = "0/0"

			Expect(health.CheckOpenTelemetryCollector(collector)).To(Succeed())
		})

		It("should return an error because no replicas are ready", func() {
			collector.Status.Scale.StatusReplicas = "0/1"

			Expect(health.CheckOpenTelemetryCollector(collector)).To(MatchError("not enough ready replicas (0/1)"))
		})

		It("should return an error because status replicas are not reported yet", func() {
			collector.Status.Scale.StatusReplicas = ""

			Expect(health.CheckOpenTelemetryCollector(collector)).To(MatchError("status replicas have not been reported yet"))
		})

		It("should return an error because status replicas cannot be parsed", func() {
			collector.Status.Scale.StatusReplicas = "foo"

			Expect(health.CheckOpenTelemetryCollector(collector)).To(MatchError(ContainSubstring(`failed to parse status replicas "foo"`)))
		})
	})
})
