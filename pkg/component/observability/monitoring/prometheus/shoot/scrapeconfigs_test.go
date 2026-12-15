// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shoot_test

import (
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	monitoringv1alpha1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	kubeapiserverconstants "github.com/gardener/gardener/pkg/component/kubernetes/apiserver/constants"
	"github.com/gardener/gardener/pkg/component/observability/monitoring/prometheus"
	"github.com/gardener/gardener/pkg/component/observability/monitoring/prometheus/shoot"
	"github.com/gardener/gardener/pkg/features"
	testutils "github.com/gardener/gardener/pkg/utils/test"
)

var _ = Describe("ScrapeConfigs", func() {
	Describe("#CentralScrapeConfigs", func() {
		var (
			namespace           = "shoot--foo--bar"
			clusterCASecretName = "ca-bundle-f23sa"

			workerlessScrapeConfigs = []*monitoringv1alpha1.ScrapeConfig{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name: "kube-kubelet-seed",
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						HonorTimestamps: new(false),
						MetricsPath:     new("/federate"),
						KubernetesSDConfigs: []monitoringv1alpha1.KubernetesSDConfig{{
							Role:       monitoringv1alpha1.KubernetesRoleService,
							Namespaces: &monitoringv1alpha1.NamespaceDiscovery{Names: []string{v1beta1constants.GardenNamespace}},
						}},
						Params: map[string][]string{
							"match[]": {
								`{__name__=~"metering:.+",namespace="` + namespace + `"}`,
								`{__name__=~"container_.+",job="cadvisor",namespace="` + namespace + `"}`,
								`{__name__=~"kube_.+",job="kube-state-metrics",namespace="` + namespace + `"}`,
								`{__name__=~"etcddruid_.+",job="etcd-druid",etcd_namespace="` + namespace + `"}`,
							},
						},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								SourceLabels: []monitoringv1.LabelName{
									"__meta_kubernetes_service_name",
									"__meta_kubernetes_service_port_name",
								},
								Regex:  new("prometheus-cache;" + prometheus.ServicePorts().Web.Name),
								Action: "keep",
							},
							{
								Action:      "replace",
								Replacement: new("kube-kubelet-seed"),
								TargetLabel: "job",
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{{
							Replacement: new("shoot-control-plane"),
							TargetLabel: "namespace",
						}},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Name: "annotated-seed-service-endpoints",
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						HonorLabels: new(false),
						KubernetesSDConfigs: []monitoringv1alpha1.KubernetesSDConfig{{
							Role:       "Endpoints",
							Namespaces: &monitoringv1alpha1.NamespaceDiscovery{Names: []string{namespace}},
						}},
						SampleLimit: new(int64(500)),
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								Action:      "replace",
								Replacement: new("annotated-seed-service-endpoints"),
								TargetLabel: "job",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_service_annotation_prometheus_io_scrape"},
								Action:       "keep",
								Regex:        new(`true`),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_service_annotation_prometheus_io_scheme"},
								Action:       "replace",
								Regex:        new(`(https?)`),
								TargetLabel:  "__scheme__",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_service_annotation_prometheus_io_path"},
								Action:       "replace",
								Regex:        new(`(.+)`),
								TargetLabel:  "__metrics_path__",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__address__", "__meta_kubernetes_service_annotation_prometheus_io_port"},
								Action:       "replace",
								Regex:        new(`([^:]+)(?::\d+)?;(\d+)`),
								Replacement:  new("$1:$2"),
								TargetLabel:  "__address__",
							},
							{
								Action: "labelmap",
								Regex:  new(`__meta_kubernetes_service_label_(.+)`),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_service_name"},
								Action:       "replace",
								TargetLabel:  "job",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_service_annotation_prometheus_io_name"},
								Action:       "replace",
								Regex:        new(`(.+)`),
								TargetLabel:  "job",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_pod_name"},
								TargetLabel:  "pod",
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{{
							SourceLabels: []monitoringv1.LabelName{"__name__"},
							Action:       "drop",
							Regex:        new(`^rest_client_request_latency_seconds.+$`),
						}},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Name: "prometheus-shoot",
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						HonorLabels: new(false),
						StaticConfigs: []monitoringv1alpha1.StaticConfig{{
							Targets: []monitoringv1alpha1.Target{"localhost:9090"},
						}},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								Action:      "replace",
								Replacement: new("prometheus-shoot"),
								TargetLabel: "job",
							},
							{
								Action: "labelmap",
								Regex:  new(`__meta_kubernetes_service_label_(.+)`),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_pod_name"},
								TargetLabel:  "pod",
							},
						},
					},
				},
			}

			nonWorkerlessScrapeConfigs = append(
				workerlessScrapeConfigs,
				&monitoringv1alpha1.ScrapeConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name: "cadvisor",
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						HonorLabels:     new(false),
						HonorTimestamps: new(false),
						Scheme:          new(monitoringv1.SchemeHTTPS),
						Authorization: &monitoringv1.SafeAuthorization{Credentials: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{Name: "shoot-access-prometheus-shoot"},
							Key:                  "token",
						}},
						TLSConfig: &monitoringv1.SafeTLSConfig{CA: monitoringv1.SecretOrConfigMap{Secret: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{Name: clusterCASecretName},
							Key:                  "bundle.crt",
						}}},
						KubernetesSDConfigs: []monitoringv1alpha1.KubernetesSDConfig{{
							Role:            "Node",
							APIServer:       new("https://kube-apiserver:443"),
							Namespaces:      &monitoringv1alpha1.NamespaceDiscovery{Names: []string{"kube-system"}},
							FollowRedirects: new(false),
							Authorization: &monitoringv1.SafeAuthorization{Credentials: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{Name: "shoot-access-prometheus-shoot"},
								Key:                  "token",
							}},
							TLSConfig: &monitoringv1.SafeTLSConfig{CA: monitoringv1.SecretOrConfigMap{Secret: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{Name: clusterCASecretName},
								Key:                  "bundle.crt",
							}}},
						}},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								Action:      "replace",
								Replacement: new("cadvisor"),
								TargetLabel: "job",
							},
							{
								Action: "labelmap",
								Regex:  new(`__meta_kubernetes_node_label_(.+)`),
							},
							{
								TargetLabel: "__address__",
								Replacement: new(v1beta1constants.DeploymentNameKubeAPIServer + ":" + strconv.Itoa(kubeapiserverconstants.Port)),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_node_name"},
								Regex:        new(`(.+)`),
								Replacement:  new(`/api/v1/nodes/${1}/proxy/metrics/cadvisor`),
								TargetLabel:  "__metrics_path__",
							},
							{
								TargetLabel: "type",
								Replacement: new("shoot"),
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{
							{
								SourceLabels: []monitoringv1.LabelName{"id"},
								Action:       "replace",
								Regex:        new(`^/system\.slice/(.+)\.service$`),
								TargetLabel:  "systemd_service_name",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"id"},
								Action:       "replace",
								Regex:        new(`^/system\.slice/(.+)\.service$`),
								Replacement:  new(`$1`),
								TargetLabel:  "container",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__name__"},
								Action:       "keep",
								Regex:        new(`^(container_cpu_cfs_periods_total|container_cpu_cfs_throttled_seconds_total|container_cpu_cfs_throttled_periods_total|container_cpu_usage_seconds_total|container_fs_inodes_total|container_fs_limit_bytes|container_fs_usage_bytes|container_fs_reads_total|container_fs_writes_total|container_last_seen|container_memory_working_set_bytes|container_network_receive_bytes_total|container_network_transmit_bytes_total)$`),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"namespace"},
								Action:       "keep",
								Regex:        new(`(^$|^kube-system$)`),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"container", "__name__"},
								Action:       "drop",
								Regex:        new(`POD;(container_cpu_cfs_periods_total|container_cpu_cfs_throttled_seconds_total|container_cpu_cfs_throttled_periods_total|container_cpu_usage_seconds_total|container_fs_inodes_total|container_fs_limit_bytes|container_fs_usage_bytes|container_last_seen|container_memory_working_set_bytes)`),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__name__", "container", "interface", "id"},
								Action:       "keep",
								Regex:        new(`container_network.+;;(eth0;/.+|(en.+|tunl0|eth0);/)|.+;.+;.*;.*`),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__name__", "container", "interface"},
								Action:       "drop",
								Regex:        new(`container_network.+;POD;(.{5,}|tun0|en.+)`),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__name__", "id"},
								Regex:        new(`container_network.+;/`),
								Replacement:  new("true"),
								TargetLabel:  "host_network",
							},
							{
								Regex:  new(`^id$`),
								Action: "labeldrop",
							},
						},
					},
				},
				&monitoringv1alpha1.ScrapeConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name: "kube-kubelet",
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						HonorLabels: new(false),
						Scheme:      new(monitoringv1.SchemeHTTPS),
						Authorization: &monitoringv1.SafeAuthorization{Credentials: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{Name: "shoot-access-prometheus-shoot"},
							Key:                  "token",
						}},
						TLSConfig: &monitoringv1.SafeTLSConfig{CA: monitoringv1.SecretOrConfigMap{Secret: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{Name: clusterCASecretName},
							Key:                  "bundle.crt",
						}}},
						KubernetesSDConfigs: []monitoringv1alpha1.KubernetesSDConfig{{
							Role:            "Node",
							APIServer:       new("https://kube-apiserver"),
							FollowRedirects: new(true),
							Namespaces:      &monitoringv1alpha1.NamespaceDiscovery{Names: []string{"kube-system"}},
							Authorization: &monitoringv1.SafeAuthorization{Credentials: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{Name: "shoot-access-prometheus-shoot"},
								Key:                  "token",
							}},
							TLSConfig: &monitoringv1.SafeTLSConfig{CA: monitoringv1.SecretOrConfigMap{Secret: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{Name: clusterCASecretName},
								Key:                  "bundle.crt",
							}}},
						}},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								Action:      "replace",
								Replacement: new("kube-kubelet"),
								TargetLabel: "job",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_node_address_InternalIP"},
								TargetLabel:  "instance",
							},
							{
								Action: "labelmap",
								Regex:  new(`__meta_kubernetes_node_label_(.+)`),
							},
							{
								TargetLabel: "__address__",
								Replacement: new("kube-apiserver:443"),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_node_name"},
								Regex:        new(`(.+)`),
								Replacement:  new(`/api/v1/nodes/${1}/proxy/metrics`),
								TargetLabel:  "__metrics_path__",
							},
							{
								TargetLabel: "type",
								Replacement: new("shoot"),
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{
							{
								SourceLabels: []monitoringv1.LabelName{"__name__"},
								Action:       "keep",
								Regex:        new(`^(kubelet_running_pods|process_max_fds|process_open_fds|kubelet_volume_stats_available_bytes|kubelet_volume_stats_capacity_bytes|kubelet_volume_stats_used_bytes|kubelet_image_pull_duration_seconds_bucket|kubelet_image_pull_duration_seconds_sum|kubelet_image_pull_duration_seconds_count)$`),
							},
							{
								SourceLabels: []monitoringv1.LabelName{"namespace"},
								Action:       "keep",
								Regex:        new(`(^$|^kube-system$)`),
							},
						},
					},
				},
			)
		)

		BeforeEach(func() {
			DeferCleanup(testutils.WithFeatureGate(features.DefaultFeatureGate, features.OpenTelemetryCollector, false))
		})

		When("cluster is workerless", func() {
			It("should return the expected objects even when the OTel feature is enabled", func() {
				Expect(shoot.CentralScrapeConfigs(namespace, clusterCASecretName, true, false)).To(HaveExactElements(workerlessScrapeConfigs))

				DeferCleanup(testutils.WithFeatureGate(features.DefaultFeatureGate, features.OpenTelemetryCollector, true))
				Expect(shoot.CentralScrapeConfigs(namespace, clusterCASecretName, true, true)).To(HaveExactElements(workerlessScrapeConfigs))
			})
		})

		When("cluster is not workerless", func() {
			It("should return expected scrape configs with OTel feature disabled", func() {
				Expect(shoot.CentralScrapeConfigs(namespace, clusterCASecretName, false, false)).To(HaveExactElements(nonWorkerlessScrapeConfigs))
			})

			It("should not return the OTel scrape config when shoot node logging is disabled", func() {
				DeferCleanup(testutils.WithFeatureGate(features.DefaultFeatureGate, features.OpenTelemetryCollector, true))
				Expect(shoot.CentralScrapeConfigs(namespace, clusterCASecretName, false, false)).To(HaveExactElements(nonWorkerlessScrapeConfigs))
			})

			It("should return expected scrape configs with OTel feature enabled", func() {
				DeferCleanup(testutils.WithFeatureGate(features.DefaultFeatureGate, features.OpenTelemetryCollector, true))
				items := append(
					nonWorkerlessScrapeConfigs,
					&monitoringv1alpha1.ScrapeConfig{
						ObjectMeta: metav1.ObjectMeta{
							Name: "opentelemetry-collector-nodes",
						},
						Spec: monitoringv1alpha1.ScrapeConfigSpec{
							HonorLabels: new(false),
							Scheme:      new(monitoringv1.SchemeHTTPS),
							Authorization: &monitoringv1.SafeAuthorization{Credentials: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{Name: "shoot-access-prometheus-shoot"},
								Key:                  "token",
							}},
							TLSConfig: &monitoringv1.SafeTLSConfig{CA: monitoringv1.SecretOrConfigMap{Secret: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{Name: clusterCASecretName},
								Key:                  "bundle.crt",
							}}},
							KubernetesSDConfigs: []monitoringv1alpha1.KubernetesSDConfig{{
								Role:            "Node",
								APIServer:       new("https://kube-apiserver"),
								FollowRedirects: new(true),
								Namespaces:      &monitoringv1alpha1.NamespaceDiscovery{Names: []string{"kube-system"}},
								Authorization: &monitoringv1.SafeAuthorization{Credentials: &corev1.SecretKeySelector{
									LocalObjectReference: corev1.LocalObjectReference{Name: "shoot-access-prometheus-shoot"},
									Key:                  "token",
								}},
								TLSConfig: &monitoringv1.SafeTLSConfig{CA: monitoringv1.SecretOrConfigMap{Secret: &corev1.SecretKeySelector{
									LocalObjectReference: corev1.LocalObjectReference{Name: clusterCASecretName},
									Key:                  "bundle.crt",
								}}},
							}},
							RelabelConfigs: []monitoringv1.RelabelConfig{
								{
									Action:      "replace",
									Replacement: new("opentelemetry-collector-nodes"),
									TargetLabel: "job",
								},
								{
									SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_node_name"},
									TargetLabel:  "instance",
								},
								{
									Action: "labelmap",
									Regex:  new(`__meta_kubernetes_node_label_(.+)`),
								},
								{
									TargetLabel: "__address__",
									Replacement: new("kube-apiserver:443"),
								},
								{
									SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_node_name"},
									Regex:        new(`(.+)`),
									Replacement:  new(`/api/v1/nodes/${1}:18888/proxy/metrics`),
									TargetLabel:  "__metrics_path__",
								},
								{
									TargetLabel: "type",
									Replacement: new("shoot"),
								},
							},
							MetricRelabelConfigs: []monitoringv1.RelabelConfig{
								{
									SourceLabels: []monitoringv1.LabelName{"__name__"},
									Action:       "keep",
									Regex:        new(`^(otelcol_exporter_.*|otelcol_process_.*|otelcol_receiver_.*|otelcol_scraper_.*|otelcol_processor_*)$`),
								},
								{
									Action: "keep",
								},
							},
						},
					},
				)
				Expect(shoot.CentralScrapeConfigs(namespace, clusterCASecretName, false, true)).To(HaveExactElements(items))
			})
		})
	})
})
