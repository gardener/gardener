// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package seedserver

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	monitoringv1alpha1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1alpha1"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
	istioapiannotation "istio.io/api/annotation"
	istionetworkingv1beta1 "istio.io/api/networking/v1beta1"
	networkingv1alpha3 "istio.io/client-go/pkg/apis/networking/v1alpha3"
	networkingv1beta1 "istio.io/client-go/pkg/apis/networking/v1beta1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	vpaautoscalingv1 "k8s.io/autoscaler/vertical-pod-autoscaler/pkg/apis/autoscaling.k8s.io/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/component"
	kubeapiserverconstants "github.com/gardener/gardener/pkg/component/kubernetes/apiserver/constants"
	"github.com/gardener/gardener/pkg/component/networking/vpn/envoy"
	"github.com/gardener/gardener/pkg/component/observability/monitoring/prometheus/shoot"
	monitoringutils "github.com/gardener/gardener/pkg/component/observability/monitoring/utils"
	"github.com/gardener/gardener/pkg/controllerutils"
	"github.com/gardener/gardener/pkg/resourcemanager/controller/garbagecollector/references"
	"github.com/gardener/gardener/pkg/utils"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	istioutils "github.com/gardener/gardener/pkg/utils/istio"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
	netutils "github.com/gardener/gardener/pkg/utils/net"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
	secretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager"
)

const (
	// GatewayPort is the port exposed by the istio ingress gateway
	// TODO(hown3d): Drop with RemoveHTTPProxyLegacyPort feature gate
	GatewayPort = 8132
	// HTTPProxyGatewayPort is the port exposed by the istio ingress gateway to accept HTTP Connect proxy requests
	HTTPProxyGatewayPort = 8443
	// SecretNameTLSAuth is the name of seed server tlsauth Secret.
	SecretNameTLSAuth = "vpn-seed-server-tlsauth" // #nosec G101 -- No credential.
	deploymentName    = v1beta1constants.DeploymentNameVPNSeedServer
	// ServiceName is the name of the vpn seed server service running internally on the control plane in seed.
	ServiceName = deploymentName
	// EnvoyPort is the port exposed by the envoy proxy on which it receives http proxy/connect requests.
	EnvoyPort = 9443
	// OpenVPNPort is the port exposed by the vpn seed server for tcp tunneling.
	OpenVPNPort = 1194
	// HighAvailabilityReplicaCount is the replica count used when highly available VPN is configured.
	HighAvailabilityReplicaCount = 2
	metricsPortName              = "metrics"
	// MetricsPort is the port on which the openvpn exporter serves /metrics for the vpn-seed-server (HA only).
	MetricsPort = 15000

	envoyProxyContainerName      = "envoy-proxy"
	openVPNExporterContainerName = "openvpn-exporter"

	fileNameEnvoyConfig = "envoy.yaml"
	fileNameCABundle    = "ca.crt"

	volumeMountPathDevNetTun = "/dev/net/tun"
	volumeMountPathCerts     = "/srv/secrets/vpn-server"
	volumeMountPathTLSAuth   = "/srv/secrets/tlsauth"
	volumeMountPathStatusDir = "/srv/status"

	volumeNameDevNetTun   = "dev-net-tun"
	volumeNameCerts       = "certs"
	volumeNameTLSAuth     = "tlsauth"
	volumeNameEnvoyConfig = "envoy-config"
	volumeNameStatusDir   = "openvpn-status"
)

// Interface contains functions for a vpn-seed-server deployer.
type Interface interface {
	component.DeployWaiter

	SetNodeNetworkCIDRs(nodes []net.IPNet)
	SetServiceNetworkCIDRs(services []net.IPNet)
	SetPodNetworkCIDRs(pods []net.IPNet)

	// GetValues returns the current configuration values of the deployer.
	GetValues() Values
}

// NetworkValues contains the configuration values for the network.
type NetworkValues struct {
	// PodCIDRs are the CIDRs of the pod network.
	PodCIDRs []net.IPNet
	// ServiceCIDR are the CIDRs of the service network.
	ServiceCIDRs []net.IPNet
	// NodeCIDRs are the CIDRs of the node network.
	NodeCIDRs []net.IPNet
	// IPFamilies are the IPFamilies of the shoot
	IPFamilies []gardencorev1beta1.IPFamily
}

// Values is a set of configuration values for the VPNSeedServer component.
type Values struct {
	// ImageAPIServerProxy is the image name of the apiserver-proxy.
	ImageAPIServerProxy string
	// ImageVPNSeedServer is the image name of the vpn-seed-server.
	ImageVPNSeedServer string
	// KubeAPIServerHost is the FQDN of the kube-apiserver.
	KubeAPIServerHost *string
	// Network contains the configuration values for the network.
	Network NetworkValues
	// SeedPodNetwork is the pod network of the seed.
	SeedPodNetwork string
	// Replicas is the number of deployment replicas.
	Replicas int32
	// HighAvailabilityEnabled marks whether HA is enabled for VPN.
	HighAvailabilityEnabled bool
	// HighAvailabilityNumberOfSeedServers is the number of VPN seed servers used for HA.
	HighAvailabilityNumberOfSeedServers int
	// HighAvailabilityNumberOfShootClients is the number of VPN shoot clients used for HA.
	HighAvailabilityNumberOfShootClients int
	// VPAUpdateDisabled indicates whether the vertical pod autoscaler update should be disabled.
	VPAUpdateDisabled bool
	// AutoMTU enables automatic MTU configuration for the VPN connection.
	// When nil, the OPENVPN_AUTO_MTU environment variable is not set.
	AutoMTU *bool
}

// New creates a new instance of DeployWaiter for the vpn-seed-server.
func New(
	client client.Client,
	namespace string,
	secretsManager secretsmanager.Interface,
	istioNamespaceFunc func() string,
	values Values,
) Interface {
	return &vpnSeedServer{
		client:             client,
		namespace:          namespace,
		secretsManager:     secretsManager,
		values:             values,
		istioNamespaceFunc: istioNamespaceFunc,
	}
}

type vpnSeedServer struct {
	client             client.Client
	namespace          string
	secretsManager     secretsmanager.Interface
	values             Values
	istioNamespaceFunc func() string
}

func (v *vpnSeedServer) GetValues() Values {
	return v.values
}

func (v *vpnSeedServer) Deploy(ctx context.Context) error {
	allowedDestinationCIDRs := slices.Concat(v.values.Network.NodeCIDRs, v.values.Network.PodCIDRs, v.values.Network.ServiceCIDRs)

	envoyConfig, err := envoy.GetEnvoyConfig(allowedDestinationCIDRs)
	if err != nil {
		return err
	}
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "vpn-seed-server-envoy-config",
			Namespace: v.namespace,
		},
		Data: map[string]string{
			fileNameEnvoyConfig: envoyConfig,
		},
	}

	utilruntime.Must(kubernetesutils.MakeUnique(configMap))

	secretCAVPN, found := v.secretsManager.Get(v1beta1constants.SecretNameCAVPN)
	if !found {
		return fmt.Errorf("secret %q not found", v1beta1constants.SecretNameCAVPN)
	}

	secretServer, err := v.secretsManager.Generate(ctx, &secretsutils.CertificateSecretConfig{
		Name:                        "vpn-seed-server",
		CommonName:                  "vpn-seed-server",
		DNSNames:                    kubernetesutils.DNSNamesForService(ServiceName, v.namespace),
		CertType:                    secretsutils.ServerCert,
		SkipPublishingCACertificate: true,
	}, secretsmanager.SignedByCA(v1beta1constants.SecretNameCAVPN), secretsmanager.Rotate(secretsmanager.InPlace))
	if err != nil {
		return err
	}

	secretTLSAuth, err := v.secretsManager.Generate(ctx, &secretsutils.VPNTLSAuthConfig{
		Name: SecretNameTLSAuth,
	}, secretsmanager.Rotate(secretsmanager.InPlace))
	if err != nil {
		return err
	}

	if err := v.client.Create(ctx, configMap); client.IgnoreAlreadyExists(err) != nil {
		return err
	}

	podTemplate := v.podTemplate(configMap, secretCAVPN, secretServer, secretTLSAuth)
	labels := getLabels()

	if v.values.HighAvailabilityEnabled {
		if err := v.deployStatefulSet(ctx, labels, podTemplate); err != nil {
			return err
		}

		for i := 0; i < int(v.values.Replicas); i++ {
			if err := v.deployService(ctx, &i); err != nil {
				return err
			}
			if err := v.deployDestinationRule(ctx, &i); err != nil {
				return err
			}
		}
		if err := kubernetesutils.DeleteObjects(ctx, v.client,
			v.emptyDeployment(),
			v.emptyService(nil),
			v.emptyDestinationRule(nil),
		); err != nil {
			return err
		}
	} else {
		if err := v.deployDeployment(ctx, labels, podTemplate); err != nil {
			return err
		}
		if err := v.deployService(ctx, nil); err != nil {
			return err
		}
		if err := v.deployDestinationRule(ctx, nil); err != nil {
			return err
		}

		objects := []client.Object{v.emptyStatefulSet()}
		for i := 0; i < v.values.HighAvailabilityNumberOfSeedServers; i++ {
			objects = append(objects, v.emptyService(&i), v.emptyDestinationRule(&i))
		}
		if err := kubernetesutils.DeleteObjects(ctx, v.client, objects...); err != nil {
			return err
		}
	}

	if err := v.deployScrapeConfig(ctx); err != nil {
		return err
	}

	return v.deployVPA(ctx)
}

func (v *vpnSeedServer) podTemplate(configMap *corev1.ConfigMap, secretCAVPN, secretServer, secretTLSAuth *corev1.Secret) *corev1.PodTemplateSpec {
	hostPathCharDev := corev1.HostPathCharDev
	var ipFamilies []string

	for _, v := range v.values.Network.IPFamilies {
		ipFamilies = append(ipFamilies, string(v))
	}

	template := &corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{
			Labels: utils.MergeStringMaps(getLabels(), map[string]string{
				v1beta1constants.LabelNetworkPolicyToDNS:                                                                    v1beta1constants.LabelNetworkPolicyAllowed,
				v1beta1constants.LabelNetworkPolicyToPrivateNetworks:                                                        v1beta1constants.LabelNetworkPolicyAllowed,
				gardenerutils.NetworkPolicyLabel(v1beta1constants.DeploymentNameKubeAPIServer, kubeapiserverconstants.Port): v1beta1constants.LabelNetworkPolicyAllowed,
			}),
		},
		Spec: corev1.PodSpec{
			AutomountServiceAccountToken: new(false),
			PriorityClassName:            v1beta1constants.PriorityClassNameShootControlPlane300,
			DNSPolicy:                    corev1.DNSDefault, // make sure to not use the coredns for DNS resolution.
			InitContainers: []corev1.Container{
				{
					Name:            "setup",
					Image:           v.values.ImageVPNSeedServer,
					ImagePullPolicy: corev1.PullIfNotPresent,
					Command: []string{
						"/bin/vpn-server",
						"setup",
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
			Containers: []corev1.Container{
				{
					Name:            deploymentName,
					Image:           v.values.ImageVPNSeedServer,
					ImagePullPolicy: corev1.PullIfNotPresent,
					Ports: []corev1.ContainerPort{
						{
							Name:          "tcp-tunnel",
							ContainerPort: OpenVPNPort,
							Protocol:      corev1.ProtocolTCP,
						},
					},
					Env: []corev1.EnvVar{
						{
							Name:  "IP_FAMILIES",
							Value: strings.Join(ipFamilies, ","),
						},
						{
							Name:  "SHOOT_SERVICE_NETWORKS",
							Value: netutils.JoinByComma(v.values.Network.ServiceCIDRs),
						},
						{
							Name:  "SHOOT_POD_NETWORKS",
							Value: netutils.JoinByComma(v.values.Network.PodCIDRs),
						},
						{
							Name:  "SHOOT_NODE_NETWORKS",
							Value: netutils.JoinByComma(v.values.Network.NodeCIDRs),
						},
						{
							Name:  "SEED_POD_NETWORK",
							Value: v.values.SeedPodNetwork,
						},
						{
							Name: "LOCAL_NODE_IP",
							ValueFrom: &corev1.EnvVarSource{
								FieldRef: &corev1.ObjectFieldSelector{
									FieldPath: "status.hostIP",
								},
							},
						},
						{
							Name:  "OPENVPN_STATUS_PATH",
							Value: filepath.Join(volumeMountPathStatusDir, "openvpn.status"),
						},
					},
					ReadinessProbe: &corev1.Probe{
						ProbeHandler: corev1.ProbeHandler{
							Exec: &corev1.ExecAction{
								Command: []string{
									"/bin/vpn-server",
									"readiness",
								},
							},
						},
						InitialDelaySeconds: 15,
					},
					LivenessProbe: &corev1.Probe{
						ProbeHandler: corev1.ProbeHandler{
							Exec: &corev1.ExecAction{
								Command: []string{
									"/bin/vpn-server",
									"liveness",
								},
							},
						},
						InitialDelaySeconds: 5,
					},
					Resources: corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("10m"),
							corev1.ResourceMemory: resource.MustParse("7.5M"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						AllowPrivilegeEscalation: new(false),
						Capabilities: &corev1.Capabilities{
							Add: []corev1.Capability{
								"NET_ADMIN",
								"NET_RAW",
							},
						},
					},
					VolumeMounts: []corev1.VolumeMount{
						{
							Name:      volumeNameDevNetTun,
							MountPath: volumeMountPathDevNetTun,
						},
						{
							Name:      volumeNameCerts,
							MountPath: volumeMountPathCerts,
						},
						{
							Name:      volumeNameTLSAuth,
							MountPath: volumeMountPathTLSAuth,
						},
						{
							Name:      volumeNameStatusDir,
							MountPath: volumeMountPathStatusDir,
						},
					},
				},
			},
			TerminationGracePeriodSeconds: new(int64(30)),
			Volumes: []corev1.Volume{
				{
					Name: volumeNameDevNetTun,
					VolumeSource: corev1.VolumeSource{
						HostPath: &corev1.HostPathVolumeSource{
							Path: volumeMountPathDevNetTun,
							Type: &hostPathCharDev,
						},
					},
				},
				{
					Name: volumeNameCerts,
					VolumeSource: corev1.VolumeSource{
						Projected: &corev1.ProjectedVolumeSource{
							DefaultMode: new(int32(420)),
							Sources: []corev1.VolumeProjection{
								{
									Secret: &corev1.SecretProjection{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: secretCAVPN.Name,
										},
										Items: []corev1.KeyToPath{{
											Key:  secretsutils.DataKeyCertificateBundle,
											Path: fileNameCABundle,
										}},
									},
								},
								{
									Secret: &corev1.SecretProjection{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: secretServer.Name,
										},
										Items: []corev1.KeyToPath{
											{
												Key:  secretsutils.DataKeyCertificate,
												Path: secretsutils.DataKeyCertificate,
											},
											{
												Key:  secretsutils.DataKeyPrivateKey,
												Path: secretsutils.DataKeyPrivateKey,
											},
										},
									},
								},
							},
						},
					},
				},
				{
					Name: volumeNameTLSAuth,
					VolumeSource: corev1.VolumeSource{
						Secret: &corev1.SecretVolumeSource{
							SecretName:  secretTLSAuth.Name,
							DefaultMode: new(int32(0400)),
						},
					},
				},
				{
					Name: volumeNameStatusDir,
					VolumeSource: corev1.VolumeSource{
						EmptyDir: &corev1.EmptyDirVolumeSource{},
					},
				},
			},
		},
	}

	if !v.values.HighAvailabilityEnabled {
		template.Spec.Containers = append(template.Spec.Containers, *envoy.GetEnvoyProxyContainer(v.values.ImageAPIServerProxy))
		template.Spec.Volumes = append(template.Spec.Volumes, corev1.Volume{
			Name: volumeNameEnvoyConfig,
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{
						Name: configMap.Name,
					},
				},
			},
		})
	} else {
		template.Spec.Containers[0].Env = append(
			template.Spec.Containers[0].Env,
			[]corev1.EnvVar{
				{
					Name: "POD_NAME",
					ValueFrom: &corev1.EnvVarSource{
						FieldRef: &corev1.ObjectFieldSelector{
							FieldPath: "metadata.name",
						},
					},
				},
				{
					Name:  "IS_HA",
					Value: "true",
				},
				{
					Name:  "HA_VPN_CLIENTS",
					Value: strconv.Itoa(v.values.HighAvailabilityNumberOfShootClients),
				},
			}...)

		exporterContainer := corev1.Container{
			Name:            openVPNExporterContainerName,
			Image:           v.values.ImageVPNSeedServer,
			ImagePullPolicy: corev1.PullIfNotPresent,
			Command: []string{
				"/bin/vpn-server",
				"exporter",
			},
			Env: []corev1.EnvVar{
				{
					Name:  "OPENVPN_STATUS_PATH",
					Value: filepath.Join(volumeMountPathStatusDir, "openvpn.status"),
				},
			},
			Ports: []corev1.ContainerPort{
				{
					Name:          metricsPortName,
					ContainerPort: MetricsPort,
					Protocol:      corev1.ProtocolTCP,
				},
			},
			ReadinessProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					TCPSocket: &corev1.TCPSocketAction{
						Port: intstr.FromInt32(MetricsPort),
					},
				},
			},
			LivenessProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					TCPSocket: &corev1.TCPSocketAction{
						Port: intstr.FromInt32(MetricsPort),
					},
				},
			},
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("20M"),
				},
			},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: new(false),
				Capabilities: &corev1.Capabilities{
					Drop: []corev1.Capability{
						"all",
					},
				},
			},
			VolumeMounts: []corev1.VolumeMount{
				{
					Name:      volumeNameStatusDir,
					MountPath: volumeMountPathStatusDir,
				},
			},
		}

		template.Spec.Containers = append(template.Spec.Containers, exporterContainer)
	}

	if v.values.AutoMTU != nil {
		template.Spec.Containers[0].Env = append(template.Spec.Containers[0].Env, corev1.EnvVar{
			Name:  "OPENVPN_AUTO_MTU",
			Value: strconv.FormatBool(*v.values.AutoMTU),
		})
	}

	return template
}

func (v *vpnSeedServer) deployStatefulSet(ctx context.Context, labels map[string]string, template *corev1.PodTemplateSpec) error {
	sts := v.emptyStatefulSet()
	podLabels := map[string]string{
		v1beta1constants.LabelApp: deploymentName,
	}
	_, err := controllerutils.GetAndCreateOrMergePatch(ctx, v.client, sts, func() error {
		sts.Labels = labels
		sts.Spec = appsv1.StatefulSetSpec{
			PodManagementPolicy:  appsv1.ParallelPodManagement,
			Replicas:             new(v.values.Replicas),
			RevisionHistoryLimit: new(int32(1)),
			Selector:             &metav1.LabelSelector{MatchLabels: podLabels},
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{
				Type: appsv1.RollingUpdateStatefulSetStrategyType,
			},
			Template: *template,
		}
		utilruntime.Must(references.InjectAnnotations(sts))
		return nil
	})
	if err != nil {
		return err
	}
	return v.deployPodDisruptionBudget(ctx, podLabels)
}

func (v *vpnSeedServer) deployPodDisruptionBudget(ctx context.Context, podLabels map[string]string) error {
	pdb := v.emptyPodDisruptionBudget()

	_, err := controllerutils.GetAndCreateOrMergePatch(ctx, v.client, pdb, func() error {
		pdb.Labels = podLabels
		pdb.Spec = policyv1.PodDisruptionBudgetSpec{
			MaxUnavailable:             new(intstr.FromInt32(1)),
			Selector:                   &metav1.LabelSelector{MatchLabels: podLabels},
			UnhealthyPodEvictionPolicy: new(policyv1.AlwaysAllow),
		}

		return nil
	})

	return err
}

func (v *vpnSeedServer) deployDeployment(ctx context.Context, labels map[string]string, template *corev1.PodTemplateSpec) error {
	deployment := v.emptyDeployment()
	_, err := controllerutils.GetAndCreateOrMergePatch(ctx, v.client, deployment, func() error {
		maxSurge := intstr.FromInt32(100)
		maxUnavailable := intstr.FromInt32(0)
		deployment.Labels = utils.MergeStringMaps(labels, map[string]string{
			v1beta1constants.LabelExtensionProviderMutatedByControlplaneWebhook: "true",
		})
		deployment.Spec = appsv1.DeploymentSpec{
			Replicas:             new(v.values.Replicas),
			RevisionHistoryLimit: new(int32(2)),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{
				v1beta1constants.LabelApp: deploymentName,
			}},
			Strategy: appsv1.DeploymentStrategy{
				RollingUpdate: &appsv1.RollingUpdateDeployment{
					MaxUnavailable: &maxUnavailable,
					MaxSurge:       &maxSurge,
				},
				Type: appsv1.RollingUpdateDeploymentStrategyType,
			},
			Template: *template,
		}
		utilruntime.Must(references.InjectAnnotations(deployment))
		return nil
	})
	return err
}

func (v *vpnSeedServer) deployService(ctx context.Context, idx *int) error {
	service := v.emptyService(idx)

	_, err := controllerutils.GetAndCreateOrMergePatch(ctx, v.client, service, func() error {
		metav1.SetMetaDataAnnotation(&service.ObjectMeta, istioapiannotation.NetworkingExportTo.Name, v.istioNamespaceFunc())

		metav1.SetMetaDataAnnotation(&service.ObjectMeta, resourcesv1alpha1.NetworkingPodLabelSelectorNamespaceAlias, v1beta1constants.LabelNetworkPolicyShootNamespaceAlias)
		utilruntime.Must(gardenerutils.InjectNetworkPolicyNamespaceSelectors(service,
			metav1.LabelSelector{MatchLabels: map[string]string{v1beta1constants.GardenRole: v1beta1constants.GardenRoleIstioIngress}},
			metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: v1beta1constants.LabelExposureClassHandlerName, Operator: metav1.LabelSelectorOpExists}}},
			metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: v1beta1constants.GardenNamespace}}))
		utilruntime.Must(gardenerutils.InjectNetworkPolicyAnnotationsForScrapeTargets(service, networkingv1.NetworkPolicyPort{Port: new(intstr.FromInt32(MetricsPort)), Protocol: new(corev1.ProtocolTCP)}))
		// gardenlet scrapes the exporter directly to verify that the expected VPN clients are connected.
		utilruntime.Must(gardenerutils.InjectNetworkPolicyAnnotationsForGardenlet(service, networkingv1.NetworkPolicyPort{Port: new(intstr.FromInt32(MetricsPort)), Protocol: new(corev1.ProtocolTCP)}))

		service.Spec.Type = corev1.ServiceTypeClusterIP
		service.Spec.Ports = []corev1.ServicePort{
			{
				Name:       deploymentName,
				Port:       OpenVPNPort,
				TargetPort: intstr.FromInt32(OpenVPNPort),
			},
			{
				Name:       "http-proxy",
				Port:       EnvoyPort,
				TargetPort: intstr.FromInt32(EnvoyPort),
			},
			{
				Name:       metricsPortName,
				Port:       MetricsPort,
				TargetPort: intstr.FromInt32(MetricsPort),
			},
		}

		if idx == nil {
			service.Spec.Selector = map[string]string{
				v1beta1constants.LabelApp: deploymentName,
			}
		} else {
			utilruntime.Must(gardenerutils.InjectNetworkPolicyPodSelector(service, metav1.LabelSelector{MatchLabels: map[string]string{
				v1beta1constants.LabelApp: deploymentName,
			}}))
			service.Spec.Selector = map[string]string{
				"statefulset.kubernetes.io/pod-name": v.indexedName(idx),
			}
		}

		// We need to publish the service even if no pod is ready yet to allow vpn clients to connect before regular traffic.
		// The readiness check of the vpn server container only passes once vpn clients have connected and traffic can flow.
		service.Spec.PublishNotReadyAddresses = true

		return nil
	})
	return err
}

func (v *vpnSeedServer) deployScrapeConfig(ctx context.Context) error {
	var (
		jobName, serviceNameRegexSuffix = "reversed-vpn-envoy-side-car", ""
		allowedMetrics                  = []string{
			"envoy_cluster_external_upstream_rq",
			"envoy_cluster_external_upstream_rq_completed",
			"envoy_cluster_external_upstream_rq_xx",
			"envoy_cluster_lb_healthy_panic",
			"envoy_cluster_original_dst_host_invalid",
			"envoy_cluster_upstream_cx_active",
			"envoy_cluster_upstream_cx_connect_attempts_exceeded",
			"envoy_cluster_upstream_cx_connect_fail",
			"envoy_cluster_upstream_cx_connect_timeout",
			"envoy_cluster_upstream_cx_max_requests",
			"envoy_cluster_upstream_cx_none_healthy",
			"envoy_cluster_upstream_cx_overflow",
			"envoy_cluster_upstream_cx_pool_overflow",
			"envoy_cluster_upstream_cx_protocol_error",
			"envoy_cluster_upstream_cx_rx_bytes_total",
			"envoy_cluster_upstream_cx_total",
			"envoy_cluster_upstream_cx_tx_bytes_total",
			"envoy_cluster_upstream_rq",
			"envoy_cluster_upstream_rq_completed",
			"envoy_cluster_upstream_rq_max_duration_reached",
			"envoy_cluster_upstream_rq_pending_overflow",
			"envoy_cluster_upstream_rq_per_try_timeout",
			"envoy_cluster_upstream_rq_retry",
			"envoy_cluster_upstream_rq_retry_limit_exceeded",
			"envoy_cluster_upstream_rq_retry_overflow",
			"envoy_cluster_upstream_rq_rx_reset",
			"envoy_cluster_upstream_rq_timeout",
			"envoy_cluster_upstream_rq_total",
			"envoy_cluster_upstream_rq_tx_reset",
			"envoy_cluster_upstream_rq_xx",
			"envoy_dns_cache_dynamic_forward_proxy_cache_config_dns_query_attempt",
			"envoy_dns_cache_dynamic_forward_proxy_cache_config_dns_query_failure",
			"envoy_dns_cache_dynamic_forward_proxy_cache_config_dns_query_success",
			"envoy_dns_cache_dynamic_forward_proxy_cache_config_host_overflow",
			"envoy_dns_cache_dynamic_forward_proxy_cache_config_num_hosts",
			"envoy_http_downstream_cx_rx_bytes_total",
			"envoy_http_downstream_cx_total",
			"envoy_http_downstream_cx_tx_bytes_total",
			"envoy_http_downstream_rq_xx",
			"envoy_http_no_route",
			"envoy_http_rq_total",
			"envoy_listener_http_downstream_rq_xx",
			"envoy_server_memory_allocated",
			"envoy_server_memory_heap_size",
			"envoy_server_memory_physical_size",
			"envoy_cluster_upstream_cx_connect_ms_bucket",
			"envoy_cluster_upstream_cx_connect_ms_sum",
			"envoy_cluster_upstream_cx_length_ms_bucket",
			"envoy_cluster_upstream_cx_length_ms_sum",
			"envoy_http_downstream_cx_length_ms_bucket",
			"envoy_http_downstream_cx_length_ms_sum",
		}
	)

	if v.values.HighAvailabilityEnabled {
		jobName, serviceNameRegexSuffix = "openvpn-server-exporter", "-[0-2]"
		allowedMetrics = []string{
			"openvpn_server_client_received_bytes_total",
			"openvpn_server_client_sent_bytes_total",
			"openvpn_server_route_last_reference_time_seconds",
			"openvpn_status_update_time_seconds",
			"openvpn_up",
			"openvpn_netstat_Tcp_OutSegs",
			"openvpn_netstat_Tcp_RetransSegs",
		}
	}

	scrapeConfig := v.emptyScrapeConfig()
	_, err := controllerutils.GetAndCreateOrMergePatch(ctx, v.client, scrapeConfig, func() error {
		metav1.SetMetaDataLabel(&scrapeConfig.ObjectMeta, "prometheus", shoot.Label)
		scrapeConfig.Spec = monitoringv1alpha1.ScrapeConfigSpec{
			KubernetesSDConfigs: []monitoringv1alpha1.KubernetesSDConfig{{
				Role:       monitoringv1alpha1.KubernetesRoleService,
				Namespaces: &monitoringv1alpha1.NamespaceDiscovery{Names: []string{v.namespace}},
			}},
			RelabelConfigs: []monitoringv1.RelabelConfig{
				{
					Action:      "replace",
					Replacement: new(jobName),
					TargetLabel: "job",
				},
				{
					SourceLabels: []monitoringv1.LabelName{"__meta_kubernetes_service_name", "__meta_kubernetes_service_port_name"},
					Action:       "keep",
					Regex:        ServiceName + serviceNameRegexSuffix + `;` + metricsPortName,
				},
			},
			MetricRelabelConfigs: monitoringutils.StandardMetricRelabelConfig(allowedMetrics...),
		}

		if v.values.HighAvailabilityEnabled {
			scrapeConfig.Spec.MetricRelabelConfigs = append(scrapeConfig.Spec.MetricRelabelConfigs,
				monitoringv1.RelabelConfig{
					SourceLabels: []monitoringv1.LabelName{"instance"},
					Action:       "replace",
					Regex:        `([^.]+).+`,
					TargetLabel:  "service",
				},
				monitoringv1.RelabelConfig{
					SourceLabels: []monitoringv1.LabelName{"real_address"},
					Action:       "replace",
					Regex:        `([^:]+).+`,
					TargetLabel:  "real_ip",
				},
				monitoringv1.RelabelConfig{
					Regex:  "username",
					Action: "labeldrop",
				},
			)
		}
		return nil
	})
	return err
}

func (v *vpnSeedServer) deployDestinationRule(ctx context.Context, idx *int) error {
	destinationRule := v.emptyDestinationRule(idx)
	_, err := controllerutils.GetAndCreateOrMergePatch(ctx, v.client, destinationRule, func() error {
		destinationRule.Spec = istionetworkingv1beta1.DestinationRule{
			ExportTo: []string{v.istioNamespaceFunc()},
			Host:     fmt.Sprintf("%s.%s.svc.cluster.local", v.indexedName(idx), v.namespace),
			TrafficPolicy: &istionetworkingv1beta1.TrafficPolicy{
				ConnectionPool: &istionetworkingv1beta1.ConnectionPoolSettings{
					Tcp: &istionetworkingv1beta1.ConnectionPoolSettings_TCPSettings{
						MaxConnections: 5000,
						TcpKeepalive: &istionetworkingv1beta1.ConnectionPoolSettings_TCPSettings_TcpKeepalive{
							Interval: &durationpb.Duration{
								Seconds: istioutils.TCPKeepaliveInterval,
							},
							Time: &durationpb.Duration{
								Seconds: istioutils.TCPKeepaliveTime,
							},
							Probes: istioutils.TCPKeepaliveProbes,
						},
					},
				},
				LoadBalancer: &istionetworkingv1beta1.LoadBalancerSettings{
					LocalityLbSetting: &istionetworkingv1beta1.LocalityLoadBalancerSetting{
						Enabled:          &wrapperspb.BoolValue{Value: true},
						FailoverPriority: []string{corev1.LabelTopologyZone},
					},
				},
				// OutlierDetection is required for locality settings to take effect
				OutlierDetection: &istionetworkingv1beta1.OutlierDetection{
					MinHealthPercent: 0,
				},
				Tls: &istionetworkingv1beta1.ClientTLSSettings{
					Mode: istionetworkingv1beta1.ClientTLSSettings_DISABLE,
				},
			},
		}
		return nil
	})
	return err
}

func (v *vpnSeedServer) deployVPA(ctx context.Context) error {
	var (
		vpa           = v.emptyVPA()
		vpaUpdateMode = new(vpaautoscalingv1.UpdateModeInPlaceOrRecreate)
	)

	targetRefKind := "Deployment"
	if v.values.HighAvailabilityEnabled {
		targetRefKind = "StatefulSet"
	}

	if v.values.VPAUpdateDisabled || v.values.HighAvailabilityEnabled {
		vpaUpdateMode = new(vpaautoscalingv1.UpdateModeOff)
	}

	_, err := controllerutils.GetAndCreateOrMergePatch(ctx, v.client, vpa, func() error {
		vpa.Spec.TargetRef = &autoscalingv1.CrossVersionObjectReference{
			APIVersion: appsv1.SchemeGroupVersion.String(),
			Kind:       targetRefKind,
			Name:       deploymentName,
		}
		vpa.Spec.UpdatePolicy = &vpaautoscalingv1.PodUpdatePolicy{
			UpdateMode: vpaUpdateMode,
		}
		vpa.Spec.ResourcePolicy = &vpaautoscalingv1.PodResourcePolicy{
			ContainerPolicies: []vpaautoscalingv1.ContainerResourcePolicy{},
		}

		if !v.values.HighAvailabilityEnabled {
			vpa.Spec.ResourcePolicy.ContainerPolicies = append(vpa.Spec.ResourcePolicy.ContainerPolicies, vpaautoscalingv1.ContainerResourcePolicy{
				ContainerName:    envoyProxyContainerName,
				ControlledValues: new(vpaautoscalingv1.ContainerControlledValuesRequestsOnly),
			})
		}
		vpa.Spec.ResourcePolicy.ContainerPolicies = append(vpa.Spec.ResourcePolicy.ContainerPolicies, vpaautoscalingv1.ContainerResourcePolicy{
			ContainerName: vpaautoscalingv1.DefaultContainerResourcePolicy,
			Mode:          new(vpaautoscalingv1.ContainerScalingModeOff),
		})
		return nil
	})
	return err
}

func (v *vpnSeedServer) Destroy(ctx context.Context) error {
	objects := []client.Object{
		v.emptyScrapeConfig(),
		v.emptyDeployment(),
		v.emptyStatefulSet(),
		v.emptyDestinationRule(nil),
		v.emptyService(nil),
		v.emptyVPA(),
		v.emptyEnvoyFilter(),
		v.emptyPodDisruptionBudget(),
	}
	for i := 0; i < v.values.HighAvailabilityNumberOfSeedServers; i++ {
		objects = append(objects, v.emptyDestinationRule(&i), v.emptyService(&i))
	}
	return kubernetesutils.DeleteObjects(ctx, v.client, objects...)
}

func (v *vpnSeedServer) Wait(_ context.Context) error        { return nil }
func (v *vpnSeedServer) WaitCleanup(_ context.Context) error { return nil }

func (v *vpnSeedServer) SetNodeNetworkCIDRs(nodes []net.IPNet) {
	v.values.Network.NodeCIDRs = nodes
}

func (v *vpnSeedServer) SetServiceNetworkCIDRs(services []net.IPNet) {
	v.values.Network.ServiceCIDRs = services
}

func (v *vpnSeedServer) SetPodNetworkCIDRs(pods []net.IPNet) {
	v.values.Network.PodCIDRs = pods
}

func (v *vpnSeedServer) indexedName(idx *int) string {
	if idx == nil {
		return deploymentName
	}
	return fmt.Sprintf("%s-%d", deploymentName, *idx)
}

func (v *vpnSeedServer) emptyService(idx *int) *corev1.Service {
	return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: v.indexedName(idx), Namespace: v.namespace}}
}

func (v *vpnSeedServer) emptyScrapeConfig() *monitoringv1alpha1.ScrapeConfig {
	return &monitoringv1alpha1.ScrapeConfig{ObjectMeta: monitoringutils.ConfigObjectMeta(deploymentName, v.namespace, shoot.Label)}
}

func (v *vpnSeedServer) emptyDeployment() *appsv1.Deployment {
	return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: deploymentName, Namespace: v.namespace}}
}

func (v *vpnSeedServer) emptyStatefulSet() *appsv1.StatefulSet {
	return &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: deploymentName, Namespace: v.namespace}}
}

func (v *vpnSeedServer) emptyPodDisruptionBudget() *policyv1.PodDisruptionBudget {
	return &policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Name: deploymentName, Namespace: v.namespace}}
}

func (v *vpnSeedServer) emptyDestinationRule(idx *int) *networkingv1beta1.DestinationRule {
	return &networkingv1beta1.DestinationRule{ObjectMeta: metav1.ObjectMeta{Name: v.indexedName(idx), Namespace: v.namespace}}
}

func (v *vpnSeedServer) emptyVPA() *vpaautoscalingv1.VerticalPodAutoscaler {
	return &vpaautoscalingv1.VerticalPodAutoscaler{ObjectMeta: metav1.ObjectMeta{Name: deploymentName + "-vpa", Namespace: v.namespace}}
}

func (v *vpnSeedServer) emptyEnvoyFilter() *networkingv1alpha3.EnvoyFilter {
	return &networkingv1alpha3.EnvoyFilter{ObjectMeta: metav1.ObjectMeta{Name: v.namespace + "-vpn", Namespace: v.istioNamespaceFunc()}}
}

func getLabels() map[string]string {
	return map[string]string{
		v1beta1constants.GardenRole: v1beta1constants.GardenRoleControlPlane,
		v1beta1constants.LabelApp:   deploymentName,
	}
}
