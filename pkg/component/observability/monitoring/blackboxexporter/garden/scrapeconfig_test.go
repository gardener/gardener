// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package garden_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	monitoringv1alpha1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	. "github.com/gardener/gardener/pkg/component/observability/monitoring/blackboxexporter/garden"
)

var _ = Describe("ScrapeConfig", func() {
	Describe("#ScrapeConfig", func() {
		var (
			namespace = "namespace"
			params    Params
		)

		BeforeEach(func() {
			params = Params{
				KubeAPIServerTargets:        []monitoringv1alpha1.Target{"target1", "target2"},
				DashboardTarget:             monitoringv1alpha1.Target("target3"),
				DiscoveryServerPublicTarget: monitoringv1alpha1.Target("target4"),
			}
		})

		It("should compute the scrape configs when discovery server is disabled", func() {
			Expect(ScrapeConfig(namespace, params)).To(ConsistOf(
				&monitoringv1alpha1.ScrapeConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "garden-blackbox-gardener-apiserver",
						Namespace: namespace,
						Labels:    map[string]string{"prometheus": "garden"},
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						Params:      map[string][]string{"module": {"http_gardener_apiserver"}},
						MetricsPath: new("/probe"),
						StaticConfigs: []monitoringv1alpha1.StaticConfig{{
							Targets: []monitoringv1alpha1.Target{"https://gardener-apiserver.garden.svc/healthz"},
							Labels:  map[string]string{"purpose": "availability"},
						}},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								SourceLabels: []monitoringv1.LabelName{"__address__"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "__param_target",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__param_target"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "instance",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								Separator:   new(";"),
								Regex:       new(`(.*)`),
								TargetLabel: "__address__",
								Replacement: new("blackbox-exporter:9115"),
								Action:      "replace",
							},
							{
								Action:      "replace",
								Replacement: new("blackbox-gardener-apiserver"),
								TargetLabel: "job",
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{{
							SourceLabels: []monitoringv1.LabelName{"__name__"},
							Action:       "keep",
							Regex:        new(`^(probe_success|probe_http_status_code|probe_http_duration_seconds)$`),
						}},
					},
				},
				&monitoringv1alpha1.ScrapeConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "garden-blackbox-apiserver",
						Namespace: namespace,
						Labels:    map[string]string{"prometheus": "garden"},
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						Params:      map[string][]string{"module": {"http_kube_apiserver"}},
						MetricsPath: new("/probe"),
						StaticConfigs: []monitoringv1alpha1.StaticConfig{{
							Targets: []monitoringv1alpha1.Target{"target1", "target2"},
							Labels:  map[string]string{"purpose": "availability"},
						}},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								SourceLabels: []monitoringv1.LabelName{"__address__"},
								Separator:    new(";"),
								Regex:        new(`https://api\..*`),
								TargetLabel:  "__param_module",
								Replacement:  new("http_kube_apiserver_root_cas"),
								Action:       "replace",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__address__"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "__param_target",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__param_target"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "instance",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								Separator:   new(";"),
								Regex:       new(`(.*)`),
								TargetLabel: "__address__",
								Replacement: new("blackbox-exporter:9115"),
								Action:      "replace",
							},
							{
								Action:      "replace",
								Replacement: new("blackbox-apiserver"),
								TargetLabel: "job",
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{{
							SourceLabels: []monitoringv1.LabelName{"__name__"},
							Action:       "keep",
							Regex:        new(`^(probe_success|probe_http_status_code|probe_http_duration_seconds)$`),
						}},
					},
				},
				&monitoringv1alpha1.ScrapeConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "garden-blackbox-dashboard",
						Namespace: namespace,
						Labels:    map[string]string{"prometheus": "garden"},
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						Params:      map[string][]string{"module": {"http_gardener_dashboard"}},
						MetricsPath: new("/probe"),
						StaticConfigs: []monitoringv1alpha1.StaticConfig{{
							Targets: []monitoringv1alpha1.Target{monitoringv1alpha1.Target("target3")},
							Labels:  map[string]string{"purpose": "availability"},
						}},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								SourceLabels: []monitoringv1.LabelName{"__address__"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "__param_target",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__param_target"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "instance",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								Separator:   new(";"),
								Regex:       new(`(.*)`),
								TargetLabel: "__address__",
								Replacement: new("blackbox-exporter:9115"),
								Action:      "replace",
							},
							{
								Action:      "replace",
								Replacement: new("blackbox-dashboard"),
								TargetLabel: "job",
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{{
							SourceLabels: []monitoringv1.LabelName{"__name__"},
							Action:       "keep",
							Regex:        new(`^(probe_success|probe_http_status_code|probe_http_duration_seconds)$`),
						}},
					},
				},
			))
		})

		It("should compute the scrape configs when discovery server is enabled", func() {
			params.DiscoveryServerEnabled = true
			scrapeConfigs := ScrapeConfig(namespace, params)
			Expect(scrapeConfigs).To(HaveLen(4))
			Expect(scrapeConfigs).To(ContainElements(
				&monitoringv1alpha1.ScrapeConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "garden-blackbox-gardener-apiserver",
						Namespace: namespace,
						Labels:    map[string]string{"prometheus": "garden"},
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						Params:      map[string][]string{"module": {"http_gardener_apiserver"}},
						MetricsPath: new("/probe"),
						StaticConfigs: []monitoringv1alpha1.StaticConfig{{
							Targets: []monitoringv1alpha1.Target{"https://gardener-apiserver.garden.svc/healthz"},
							Labels:  map[string]string{"purpose": "availability"},
						}},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								SourceLabels: []monitoringv1.LabelName{"__address__"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "__param_target",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__param_target"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "instance",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								Separator:   new(";"),
								Regex:       new(`(.*)`),
								TargetLabel: "__address__",
								Replacement: new("blackbox-exporter:9115"),
								Action:      "replace",
							},
							{
								Action:      "replace",
								Replacement: new("blackbox-gardener-apiserver"),
								TargetLabel: "job",
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{{
							SourceLabels: []monitoringv1.LabelName{"__name__"},
							Action:       "keep",
							Regex:        new(`^(probe_success|probe_http_status_code|probe_http_duration_seconds)$`),
						}},
					},
				},
				&monitoringv1alpha1.ScrapeConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "garden-blackbox-apiserver",
						Namespace: namespace,
						Labels:    map[string]string{"prometheus": "garden"},
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						Params:      map[string][]string{"module": {"http_kube_apiserver"}},
						MetricsPath: new("/probe"),
						StaticConfigs: []monitoringv1alpha1.StaticConfig{{
							Targets: []monitoringv1alpha1.Target{"target1", "target2"},
							Labels:  map[string]string{"purpose": "availability"},
						}},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								SourceLabels: []monitoringv1.LabelName{"__address__"},
								Separator:    new(";"),
								Regex:        new(`https://api\..*`),
								TargetLabel:  "__param_module",
								Replacement:  new("http_kube_apiserver_root_cas"),
								Action:       "replace",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__address__"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "__param_target",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__param_target"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "instance",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								Separator:   new(";"),
								Regex:       new(`(.*)`),
								TargetLabel: "__address__",
								Replacement: new("blackbox-exporter:9115"),
								Action:      "replace",
							},
							{
								Action:      "replace",
								Replacement: new("blackbox-apiserver"),
								TargetLabel: "job",
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{{
							SourceLabels: []monitoringv1.LabelName{"__name__"},
							Action:       "keep",
							Regex:        new(`^(probe_success|probe_http_status_code|probe_http_duration_seconds)$`),
						}},
					},
				},
				&monitoringv1alpha1.ScrapeConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "garden-blackbox-dashboard",
						Namespace: namespace,
						Labels:    map[string]string{"prometheus": "garden"},
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						Params:      map[string][]string{"module": {"http_gardener_dashboard"}},
						MetricsPath: new("/probe"),
						StaticConfigs: []monitoringv1alpha1.StaticConfig{{
							Targets: []monitoringv1alpha1.Target{monitoringv1alpha1.Target("target3")},
							Labels:  map[string]string{"purpose": "availability"},
						}},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								SourceLabels: []monitoringv1.LabelName{"__address__"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "__param_target",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__param_target"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "instance",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								Separator:   new(";"),
								Regex:       new(`(.*)`),
								TargetLabel: "__address__",
								Replacement: new("blackbox-exporter:9115"),
								Action:      "replace",
							},
							{
								Action:      "replace",
								Replacement: new("blackbox-dashboard"),
								TargetLabel: "job",
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{{
							SourceLabels: []monitoringv1.LabelName{"__name__"},
							Action:       "keep",
							Regex:        new(`^(probe_success|probe_http_status_code|probe_http_duration_seconds)$`),
						}},
					},
				},
				&monitoringv1alpha1.ScrapeConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "garden-blackbox-discovery-server",
						Namespace: namespace,
						Labels:    map[string]string{"prometheus": "garden"},
					},
					Spec: monitoringv1alpha1.ScrapeConfigSpec{
						Params:      map[string][]string{"module": {"http_gardener_discovery_server"}},
						MetricsPath: new("/probe"),
						StaticConfigs: []monitoringv1alpha1.StaticConfig{{
							Targets: []monitoringv1alpha1.Target{
								"http://gardener-discovery-server.garden.svc.cluster.local:8081/healthz",
								monitoringv1alpha1.Target("target4"),
							},
							Labels: map[string]string{"purpose": "availability"},
						}},
						RelabelConfigs: []monitoringv1.RelabelConfig{
							{
								SourceLabels: []monitoringv1.LabelName{"__address__"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "__param_target",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								SourceLabels: []monitoringv1.LabelName{"__param_target"},
								Separator:    new(";"),
								Regex:        new(`(.*)`),
								TargetLabel:  "instance",
								Replacement:  new(`$1`),
								Action:       "replace",
							},
							{
								Separator:   new(";"),
								Regex:       new(`(.*)`),
								TargetLabel: "__address__",
								Replacement: new("blackbox-exporter:9115"),
								Action:      "replace",
							},
							{
								Action:      "replace",
								Replacement: new("blackbox-discovery-server"),
								TargetLabel: "job",
							},
						},
						MetricRelabelConfigs: []monitoringv1.RelabelConfig{{
							SourceLabels: []monitoringv1.LabelName{"__name__"},
							Action:       "keep",
							Regex:        new(`^(probe_success|probe_http_status_code|probe_http_duration_seconds)$`),
						}},
					},
				},
			))
		})
	})
})
