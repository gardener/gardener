// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package fluentcustomresources_test

import (
	fluentbitv1alpha2 "github.com/fluent/fluent-operator/v3/apis/fluentbit/v1alpha2"
	"github.com/fluent/fluent-operator/v3/apis/fluentbit/v1alpha2/plugins/custom"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	. "github.com/gardener/gardener/pkg/component/observability/logging/fluentcustomresources"
)

var _ = Describe("Logging", func() {
	Describe("#GetDefaultClusterOutputs", func() {
		var (
			labels = map[string]string{"some-key": "some-value"}
		)

		It("should return the expected DefaultClusterOutput custom resources", func() {
			fluentBitClusterOutputs := GetDefaultClusterOutput(labels)

			Expect(fluentBitClusterOutputs).To(Equal(
				&fluentbitv1alpha2.ClusterOutput{
					ObjectMeta: metav1.ObjectMeta{
						Name:   "systemd-default",
						Labels: labels,
					},
					Spec: fluentbitv1alpha2.OutputSpec{
						CustomPlugin: &custom.CustomPlugin{
							Config: `Name gardener
Match                     systemd.*
Seed_Type                  otlp_grpc
Log_Level                  error
Endpoint                  opentelemetry-collector-collector.garden.svc:4317
Insecure                  true
DQue_Dir                   /var/fluentbit/dque
DQue_Name                  systemd
Origin                    systemd
Hostname_Value             ${NODE_NAME}
Fallback_To_Tag_When_Metadata_Is_Missing false`,
						},
					},
				},
			))
		})
	})

	Describe("#GetDynamicClusterOutput", func() {
		var (
			labels = map[string]string{"some-key": "some-value"}
		)

		It("should return the expected DynamicClusterOutput custom resources", func() {
			fluentBitClusterOutputs := GetDynamicClusterOutput(labels)

			Expect(fluentBitClusterOutputs).To(Equal(
				&fluentbitv1alpha2.ClusterOutput{
					ObjectMeta: metav1.ObjectMeta{
						Name:   "opentelemetry",
						Labels: labels,
					},
					Spec: fluentbitv1alpha2.OutputSpec{
						CustomPlugin: &custom.CustomPlugin{
							Config: `Name gardener
Match                     kubernetes.*
Log_Level                  info
Retry_Limit               10
Seed_Type                  otlp_grpc
Shoot_Type                 otlp_grpc
Endpoint                  opentelemetry-collector-collector.garden.svc:4317
Insecure                  true
Timeout                   15m

Dynamic_Host_Path           {"kubernetes": {"namespace_name": "namespace"}}
Dynamic_Host_Prefix         opentelemetry-collector-collector.
Dynamic_Host_Suffix         .svc.cluster.local:4317
Dynamic_Host_Regex          ^shoot-

DQue_Dir                   /var/fluentbit/dque
DQue_Name                  dynamic
DQue_Sync                  normal

DQue_Batch_Processor_Max_Queue_Size    15000
DQue_Batch_Processor_Max_Batch_Size    500
DQue_Batch_Processor_Export_Interval  1s
DQue_Batch_Processor_Export_Timeout   15m
Retry_Enabled              true
Retry_Initial_Interval      1s
Retry_Max_Interval          5m
Retry_Max_Elapsed_Time       15m

Hostname_Value          ${NODE_NAME}
Origin                 seed
Fallback_To_Tag_When_Metadata_Is_Missing true
Send_Logs_To_Seed_When_Shoot_Is_In_Hibernated_State false
Send_Logs_To_Shoot_When_Is_In_Deletion_State false
Tag_Key                    tag`,
						},
					},
				},
			))
		})
	})

	Describe("#GetStaticClusterOutput", func() {
		var (
			labels = map[string]string{"some-key": "some-value"}
		)

		It("should return the expected DynamicClusterOutput custom resources", func() {
			fluentBitClusterOutputs := GetStaticClusterOutput(labels)

			Expect(fluentBitClusterOutputs).To(Equal(
				&fluentbitv1alpha2.ClusterOutput{
					ObjectMeta: metav1.ObjectMeta{
						Name:   "opentelemetry-static",
						Labels: labels,
					},
					Spec: fluentbitv1alpha2.OutputSpec{
						CustomPlugin: &custom.CustomPlugin{
							Config: `Name gardener
Match                     kubernetes.*
Seed_Type                  otlp_grpc
Log_Level                  error
Endpoint                  opentelemetry-collector-collector.garden.svc:4317
Insecure                  true
DQue_Dir                   /var/fluentbit/dque
DQue_Name                  garden
Origin                    garden
Hostname_Value             ${NODE_NAME}
Fallback_To_Tag_When_Metadata_Is_Missing true`,
						},
					},
				},
			))
		})
	})
})
