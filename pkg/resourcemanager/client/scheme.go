// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package client

import (
	victoriametricsv1 "github.com/VictoriaMetrics/operator/api/operator/v1"
	certv1alpha1 "github.com/gardener/cert-management/pkg/apis/cert/v1alpha1"
	druidcorev1alpha1 "github.com/gardener/etcd-druid/api/core/v1alpha1"
	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	volumesnapshotv1 "github.com/kubernetes-csi/external-snapshotter/client/v4/apis/volumesnapshot/v1"
	otelv1beta1 "github.com/open-telemetry/opentelemetry-operator/apis/v1beta1"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	monitoringv1alpha1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1alpha1"
	monitoringv1beta1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1beta1"
	istionetworkingv1alpha3 "istio.io/client-go/pkg/apis/networking/v1alpha3"
	istionetworkingv1beta1 "istio.io/client-go/pkg/apis/networking/v1beta1"
	apiextensionsinstall "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/install"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	vpaautoscalingv1 "k8s.io/autoscaler/vertical-pod-autoscaler/pkg/apis/autoscaling.k8s.io/v1"
	kubernetesscheme "k8s.io/client-go/kubernetes/scheme"
	apiregistrationinstall "k8s.io/kube-aggregator/pkg/apis/apiregistration/install"

	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
)

var (
	// SourceScheme is the scheme used in the source cluster.
	SourceScheme = runtime.NewScheme()
	// TargetScheme is the scheme used in the target cluster.
	TargetScheme = runtime.NewScheme()
	// CombinedScheme is the scheme used when the source cluster is equal to the target cluster.
	CombinedScheme = runtime.NewScheme()
)

func init() {
	var (
		sourceSchemeBuilder = runtime.NewSchemeBuilder(
			kubernetesscheme.AddToScheme,
			resourcesv1alpha1.AddToScheme,
			machinev1alpha1.AddToScheme,
			extensionsv1alpha1.AddToScheme,
			druidcorev1alpha1.AddToScheme,
		)
		targetSchemeBuilder = runtime.NewSchemeBuilder(
			kubernetesscheme.AddToScheme,
			volumesnapshotv1.AddToScheme,
			monitoringv1alpha1.AddToScheme,
			monitoringv1beta1.AddToScheme,
			monitoringv1.AddToScheme,
			vpaautoscalingv1.AddToScheme,
			certv1alpha1.AddToScheme,
			istionetworkingv1alpha3.AddToScheme,
			istionetworkingv1beta1.AddToScheme,
			victoriametricsv1.AddToScheme,
			otelv1beta1.AddToScheme,
		)
	)

	utilruntime.Must(sourceSchemeBuilder.AddToScheme(SourceScheme))
	utilruntime.Must(sourceSchemeBuilder.AddToScheme(CombinedScheme))

	utilruntime.Must(targetSchemeBuilder.AddToScheme(TargetScheme))
	utilruntime.Must(targetSchemeBuilder.AddToScheme(CombinedScheme))

	apiextensionsinstall.Install(SourceScheme)
	apiextensionsinstall.Install(TargetScheme)
	apiregistrationinstall.Install(TargetScheme)
	apiextensionsinstall.Install(CombinedScheme)
	apiregistrationinstall.Install(CombinedScheme)
}
