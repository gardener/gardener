// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package fluentcustomresources

import (
	"slices"
	"strings"

	fluentbitv1alpha2 "github.com/fluent/fluent-operator/v3/apis/fluentbit/v1alpha2"
	"github.com/fluent/fluent-operator/v3/apis/fluentbit/v1alpha2/plugins/custom"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/gardener/gardener/pkg/features"
)

const (
	// Output names
	outputNameJournald      = "journald-default"
	outputNameSystemd       = "systemd-default"
	outputNameVali          = "gardener-vali"
	outputNameOpenTelemetry = "opentelemetry"
	outputNameStaticVali    = "static-vali"
	outputNameStaticOTel    = "opentelemetry-static"

	// Plugin names
	pluginNameVali     = "gardenervali"
	pluginNameGardener = "gardener"

	// Endpoints
	endpointOTelCollector = "opentelemetry-collector-collector.garden.svc:4317"

	// Match patterns
	matchJournald   = "journald.*"
	matchSystemd    = "systemd.*"
	matchKubernetes = "kubernetes.*"

	// Origins
	originSeedJournald = "seed-journald"
	originSystemd      = "systemd"
	originSeed         = "seed"
	originGarden       = "garden"

	// DQue settings
	dqueDir         = "/var/fluentbit/dque"
	dqueNameSystemd = "systemd"
	dqueNameDynamic = "dynamic"
	dqueNameGarden  = "garden"
	dqueSync        = "normal"

	// Buffer settings for Vali
	bufferDirBase         = "/fluent-bit/buffers"
	bufferDirSeedDynamic  = bufferDirBase + "/seed"
	bufferDirGarden       = bufferDirBase + "/garden"
	queueNameSeedJournald = "seed-journald"
	queueNameSeedDynamic  = "seed-dynamic"
	queueNameStaticGarden = "gardener-operator-static"

	// TODO(nickytd): remove once vali is completely removed
	commonSettings = `LogLevel info
Url http://logging.garden.svc:3100/vali/api/v1/push
BatchWait 5s
BatchSize 2097152
MaxRetries 5
Timeout 10s
MinBackoff 10s
MaxBackoff 300s
LineFormat json
SortByTimestamp true
DropSingleKey false
AutoKubernetesLabels false
HostnameKeyValue nodename ${NODE_NAME}
Buffer true
BufferType dque
QueueSegmentSize 10000
QueueSync normal
NumberOfBatchIDs 5
`
	// TODO(nickytd): remove once vali is completely removed
	staticDynamicCommonSettings = `RemoveKeys kubernetes,stream,time,tag,gardenuser,job
LabelMapPath {"kubernetes": {"container_name":"container_name","container_id":"container_id","namespace_name":"namespace_name","pod_name":"pod_name"},"severity": "severity","job": "job"}
FallbackToTagWhenMetadataIsMissing true
TagKey tag
DropLogEntryWithoutK8sMetadata true
`
)

// GetDefaultClusterOutput returns the default ClusterOutput used by the Fluent Operator.
func GetDefaultClusterOutput(labels map[string]string, isValiRunning bool) *fluentbitv1alpha2.ClusterOutput {
	if slices.ContainsFunc(features.DefaultFeatureGate.KnownFeatures(), func(s string) bool {
		return strings.HasPrefix(s, string(features.OpenTelemetryCollector)+"=")
	}) && features.DefaultFeatureGate.Enabled(features.OpenTelemetryCollector) {
		return &fluentbitv1alpha2.ClusterOutput{
			ObjectMeta: metav1.ObjectMeta{
				Name:   outputNameSystemd,
				Labels: labels,
			},
			Spec: fluentbitv1alpha2.OutputSpec{
				CustomPlugin: &custom.CustomPlugin{
					Config: `Name ` + pluginNameGardener + `
Match                     ` + matchSystemd + `
Seed_Type                  otlp_grpc
Log_Level                  error
Endpoint                  ` + endpointOTelCollector + `
Insecure                  true
DQue_Dir                   ` + dqueDir + `
DQue_Name                  ` + dqueNameSystemd + `
Origin                    ` + originSystemd + `
Hostname_Value             ${NODE_NAME}
Fallback_To_Tag_When_Metadata_Is_Missing false`,
				},
			},
		}
	}

	if isValiRunning {
		return &fluentbitv1alpha2.ClusterOutput{
			ObjectMeta: metav1.ObjectMeta{
				Name:   outputNameJournald,
				Labels: labels,
			},
			Spec: fluentbitv1alpha2.OutputSpec{
				CustomPlugin: &custom.CustomPlugin{
					Config: `Name ` + pluginNameVali + `
Match ` + matchJournald + `
Labels {origin="` + originSeedJournald + `"}
RemoveKeys kubernetes,stream,hostname,unit
LabelMapPath {"hostname":"host_name","unit":"systemd_component"}
QueueDir ` + bufferDirBase + `
QueueName ` + queueNameSeedJournald + `
` + commonSettings,
				},
			},
		}
	}
	return nil
}

// GetDynamicClusterOutput returns the dynamic fluent-bit-to-vali output used by the Fluent Operator.
// On the gardenlet path (a seed without a co-located garden) there is no static ClusterOutput, so
// the gardener-plugin's seedClient fallback is the route for non-`shoot-*` records (seed-system
// pods in the `garden` namespace). On the operator path (garden runtime, including the seedIsGarden
// scenario) this is the only ClusterOutput deployed for kubernetes.* records — the static
// ClusterOutput is intentionally skipped there to avoid log duplication, and the seedClient
// fallback ships garden-namespace records to the local OpenTelemetry Collector.
func GetDynamicClusterOutput(labels map[string]string, isValiRunning bool) *fluentbitv1alpha2.ClusterOutput {
	if features.DefaultFeatureGate.Enabled(features.OpenTelemetryCollector) {
		return &fluentbitv1alpha2.ClusterOutput{
			ObjectMeta: metav1.ObjectMeta{
				Name:   outputNameOpenTelemetry,
				Labels: labels,
			},
			Spec: fluentbitv1alpha2.OutputSpec{
				CustomPlugin: &custom.CustomPlugin{
					Config: `Name ` + pluginNameGardener + `
Match                     ` + matchKubernetes + `
Log_Level                  info
Retry_Limit               10
Seed_Type                  otlp_grpc
Shoot_Type                 otlp_grpc
Endpoint                  ` + endpointOTelCollector + `
Insecure                  true
Timeout                   15m

Dynamic_Host_Path           {"kubernetes": {"namespace_name": "namespace"}}
Dynamic_Host_Prefix         opentelemetry-collector-collector.
Dynamic_Host_Suffix         .svc.cluster.local:4317
Dynamic_Host_Regex          ^shoot-

DQue_Dir                   ` + dqueDir + `
DQue_Name                  ` + dqueNameDynamic + `
DQue_Sync                  ` + dqueSync + `

DQue_Batch_Processor_Max_Queue_Size    15000
DQue_Batch_Processor_Max_Batch_Size    500
DQue_Batch_Processor_Export_Interval  1s
DQue_Batch_Processor_Export_Timeout   15m
Retry_Enabled              true
Retry_Initial_Interval      1s
Retry_Max_Interval          5m
Retry_Max_Elapsed_Time       15m

Hostname_Value          ${NODE_NAME}
Origin                 ` + originSeed + `
Fallback_To_Tag_When_Metadata_Is_Missing true
Send_Logs_To_Seed_When_Shoot_Is_In_Hibernated_State false
Send_Logs_To_Shoot_When_Is_In_Deletion_State false
Tag_Key                    tag`,
				},
			},
		}
	}

	// Legacy vali variant (OpenTelemetryCollector feature gate off): the gardenervali plugin filters
	// records by the `gardener.cloud/role:shoot` namespace label before any seedClient fallback can
	// run.
	if isValiRunning {
		return &fluentbitv1alpha2.ClusterOutput{
			ObjectMeta: metav1.ObjectMeta{
				Name:   outputNameVali,
				Labels: labels,
			},
			Spec: fluentbitv1alpha2.OutputSpec{
				CustomPlugin: &custom.CustomPlugin{
					Config: `Name ` + pluginNameVali + `
Match ` + matchKubernetes + `
Labels {origin="` + originSeed + `"}
DropSingleKey false
LabelSelector gardener.cloud/role:shoot
DynamicHostPath {"kubernetes": {"namespace_name": "namespace"}}
DynamicHostPrefix http://logging.
DynamicHostSuffix .svc:3100/vali/api/v1/push
DynamicHostRegex ^shoot-
QueueDir ` + bufferDirSeedDynamic + `
QueueName ` + queueNameSeedDynamic + `
SendDeletedClustersLogsToDefaultClient true
CleanExpiredClientsPeriod 1h
ControllerSyncTimeout 120s
PreservedLabels origin,namespace_name,pod_name
` + commonSettings + staticDynamicCommonSettings,
				},
			},
		}
	}
	return nil
}

// GetStaticClusterOutput returns the static fluent-bit-to-vali output used by the Fluent Operator.
// This output is present on garden runtime cluster.
func GetStaticClusterOutput(labels map[string]string, isValiRunning bool) *fluentbitv1alpha2.ClusterOutput {
	if slices.ContainsFunc(features.DefaultFeatureGate.KnownFeatures(), func(s string) bool {
		return strings.HasPrefix(s, string(features.OpenTelemetryCollector)+"=")
	}) && features.DefaultFeatureGate.Enabled(features.OpenTelemetryCollector) {
		return &fluentbitv1alpha2.ClusterOutput{
			ObjectMeta: metav1.ObjectMeta{
				Name:   outputNameStaticOTel,
				Labels: labels,
			},
			Spec: fluentbitv1alpha2.OutputSpec{
				CustomPlugin: &custom.CustomPlugin{
					Config: `Name ` + pluginNameGardener + `
Match                     ` + matchKubernetes + `
Seed_Type                  otlp_grpc
Log_Level                  error
Endpoint                  ` + endpointOTelCollector + `
Insecure                  true
DQue_Dir                   ` + dqueDir + `
DQue_Name                  ` + dqueNameGarden + `
Origin                    ` + originGarden + `
Hostname_Value             ${NODE_NAME}
Fallback_To_Tag_When_Metadata_Is_Missing true`,
				},
			},
		}
	}
	if isValiRunning {
		return &fluentbitv1alpha2.ClusterOutput{
			ObjectMeta: metav1.ObjectMeta{
				Name:   outputNameStaticVali,
				Labels: labels,
			},
			Spec: fluentbitv1alpha2.OutputSpec{
				CustomPlugin: &custom.CustomPlugin{
					Config: `Name ` + pluginNameVali + `
Match ` + matchKubernetes + `
Labels {origin="` + originGarden + `"}
QueueDir ` + bufferDirGarden + `
QueueName ` + queueNameStaticGarden + `
` + commonSettings + staticDynamicCommonSettings,
				},
			},
		}
	}
	return nil
}
