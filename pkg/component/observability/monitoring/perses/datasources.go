// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package perses

import (
	"fmt"
	"net/http"
	"net/url"

	persesv1alpha2 "github.com/perses/perses-operator/api/v1alpha2"
	persescommon "github.com/perses/spec/go/common"
	"github.com/perses/spec/go/datasource"
	persesproxyhttp "github.com/perses/spec/go/datasource/proxy/http"
	persesplugin "github.com/perses/spec/go/plugin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gardener/gardener/pkg/component"
	victorialogsconstants "github.com/gardener/gardener/pkg/component/observability/logging/victorialogs/constants"
	"github.com/gardener/gardener/pkg/utils/secrets"
)

const (
	pluginKindPrometheus   = "PrometheusDatasource"
	pluginKindVictoriaLogs = "VictoriaLogsDatasource"
)

var (
	// The Prometheus plugin queries via GET and POST (POST is used for large requests).
	prometheusAllowedEndpoints = newAllowedEndpoints(
		[]string{
			"/api/v1/query",
			"/api/v1/query_range",
			"/api/v1/labels",
			"/api/v1/label/[a-zA-Z0-9_]+/values",
			"/api/v1/series",
			"/api/v1/metadata",
			"/api/v1/parse_query",
		},
		http.MethodGet, http.MethodPost,
	)
	// The VictoriaLogs plugin queries exclusively via POST.
	victoriaLogsAllowedEndpoints = newAllowedEndpoints(
		[]string{
			"/select/logsql/query",
			"/select/logsql/stats_query_range",
			"/select/logsql/field_names",
			"/select/logsql/field_values",
		},
		http.MethodPost,
	)
)

// datasourceConfig contains the configuration of a PersesDatasource.
type datasourceConfig struct {
	name       string
	pluginKind string
	url        string
	isDefault  bool
	// allowedEndpoints are the read-only upstream endpoints the datasource proxy is allowed to forward requests to.
	allowedEndpoints []persesproxyhttp.AllowedEndpoint
	// secretName is the name of the Perses Secret that is referenced by the datasource proxy.
	secretName string
	// client is the optional client configuration used by Perses to connect to the datasource, e.g. to verify its TLS
	// certificate.
	client *persesv1alpha2.Client
}

func (p *perses) datasources() ([]client.Object, error) {
	var configs []datasourceConfig

	if p.values.IsGardenCluster {
		configs = append(configs,
			datasourceConfig{name: "prometheus-garden", pluginKind: pluginKindPrometheus, allowedEndpoints: prometheusAllowedEndpoints, url: "http://prometheus-garden:80", isDefault: true},
			datasourceConfig{name: "prometheus-longterm", pluginKind: pluginKindPrometheus, allowedEndpoints: prometheusAllowedEndpoints, url: "http://prometheus-longterm:81"},
		)
	} else if p.values.ClusterType == component.ClusterTypeSeed {
		configs = append(configs,
			datasourceConfig{name: "prometheus-aggregate", pluginKind: pluginKindPrometheus, allowedEndpoints: prometheusAllowedEndpoints, url: "http://prometheus-aggregate:80", isDefault: !p.values.OnlyDeployDatasourcesAndDashboards},
			datasourceConfig{name: "prometheus-seed", pluginKind: pluginKindPrometheus, allowedEndpoints: prometheusAllowedEndpoints, url: "http://prometheus-seed:80"},
		)
	}

	if p.values.VictoriaLogsEnabled && !p.values.OnlyDeployDatasourcesAndDashboards {
		caBundle, found := p.secretsManager.Get(p.values.SecretNameServerCA)
		if !found {
			return nil, fmt.Errorf("the CA trust bundle for %q was not found", p.values.SecretNameServerCA)
		}

		configs = append(configs, datasourceConfig{
			name:             "victorialogs",
			pluginKind:       pluginKindVictoriaLogs,
			allowedEndpoints: victoriaLogsAllowedEndpoints,
			url:              fmt.Sprintf("https://%s.%s.svc:%d", victorialogsconstants.ServiceName, p.namespace, victorialogsconstants.VictoriaLogsPort),
			// The operator names the Perses Secret after the datasource and appends "-secret".
			secretName: "victorialogs-secret",
			client: &persesv1alpha2.Client{
				TLS: &persesv1alpha2.TLS{
					Enable: new(true),
					CaCert: &persesv1alpha2.Certificate{
						SecretSource: persesv1alpha2.SecretSource{
							Type:      persesv1alpha2.SecretSourceTypeSecret,
							Name:      &caBundle.Name,
							Namespace: &caBundle.Namespace,
						},
						CertPath: secrets.DataKeyCertificateBundle,
					},
				},
			},
		})
	}

	datasources := make([]client.Object, 0, len(configs))
	for _, cfg := range configs {
		ds, err := p.newDatasource(cfg)
		if err != nil {
			return nil, fmt.Errorf("failed to create datasource %q: %w", cfg.name, err)
		}
		datasources = append(datasources, ds)
	}

	return datasources, nil
}

// newDatasource returns a project-scoped PersesDatasource. The perses-operator maps the resource's namespace to a
// Perses project of the same name, so the datasource is explorable within that project.
func (p *perses) newDatasource(cfg datasourceConfig) (*persesv1alpha2.PersesDatasource, error) {
	datasourceURL, err := url.Parse(cfg.url)
	if err != nil {
		return nil, fmt.Errorf("failed to parse datasource URL %q: %w", cfg.url, err)
	}

	return &persesv1alpha2.PersesDatasource{
		ObjectMeta: metav1.ObjectMeta{
			Name:      cfg.name,
			Namespace: p.namespace,
			Labels:    p.getLabels(),
		},
		Spec: persesv1alpha2.DatasourceSpec{
			Config: persesv1alpha2.Datasource{
				Spec: datasource.Spec{
					Display: &persescommon.Display{
						Name: cfg.name,
					},
					Default: cfg.isDefault,
					Plugin: persesplugin.Plugin{
						Kind: cfg.pluginKind,
						Spec: &datasource.HTTPDatasourceSpec{
							Proxy: &persesproxyhttp.Proxy{
								Kind: "HTTPProxy",
								Spec: persesproxyhttp.Config{
									URL: &persescommon.URL{URL: datasourceURL},
									// Restrict what can be proxied to the datasource. The Perses proxy forwards any
									// request under the datasource path (with any method, and attaching the
									// datasource's stored credentials) to the upstream. Without an allow-list, a user
									// reaching the un-authenticated Perses API could use the proxy to send writes
									// (e.g. Prometheus remote-write) or reach other upstream endpoints. The allow-list
									// is limited to the read-only query endpoints the corresponding Perses plugin uses.
									AllowedEndpoints: cfg.allowedEndpoints,
									Secret:           cfg.secretName,
								},
							},
						},
					},
				},
			},
			Client:           cfg.client,
			InstanceSelector: p.instanceSelector(),
		},
	}, nil
}

// newAllowedEndpoints returns an allowed endpoint for each combination of the given patterns and methods.
// It panics if a pattern is not a valid regular expression.
func newAllowedEndpoints(patterns []string, methods ...string) []persesproxyhttp.AllowedEndpoint {
	endpoints := make([]persesproxyhttp.AllowedEndpoint, 0, len(patterns)*len(methods))
	for _, pattern := range patterns {
		anchored := persescommon.MustNewRegexp("^" + pattern + "$")
		for _, method := range methods {
			endpoints = append(endpoints, persesproxyhttp.AllowedEndpoint{EndpointPattern: anchored, Method: method})
		}
	}
	return endpoints
}
