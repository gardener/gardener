// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package etcd_test

import (
	"context"
	"time"

	druidcorev1alpha1 "github.com/gardener/etcd-druid/api/core/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/types"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	batchv1 "k8s.io/api/batch/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	vpaautoscalingv1 "k8s.io/autoscaler/vertical-pod-autoscaler/pkg/apis/autoscaling.k8s.io/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/component"
	. "github.com/gardener/gardener/pkg/component/etcd/etcd"
	"github.com/gardener/gardener/pkg/resourcemanager/controller/garbagecollector/references"
	"github.com/gardener/gardener/pkg/utils/retry"
	retryfake "github.com/gardener/gardener/pkg/utils/retry/fake"
	secretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager"
	fakesecretsmanager "github.com/gardener/gardener/pkg/utils/secrets/manager/fake"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Etcd", func() {
	var (
		c            client.Client
		sm           secretsmanager.Interface
		bootstrapper component.DeployWaiter
		etcdConfig   *gardenletconfigv1alpha1.ETCDConfig
		consistOf    func(...client.Object) types.GomegaMatcher

		ctx                      = context.Background()
		namespace                = "shoot--foo--bar"
		etcdDruidImage           = "etcd/druid:1.2.3"
		imageVectorOverwrite     *string
		imageVectorOverwriteFull = new("some overwrite")
		secretNameCA             = "ca"

		priorityClassName = "some-priority-class"

		featureGates      map[string]bool
		isSelfHostedShoot bool
		nodeCIDRs         []string

		managedResourceSecret *corev1.Secret
		managedResource       *resourcesv1alpha1.ManagedResource

		managedResourceName       = "etcd-druid"
		managedResourceSecretName = "managedresource-" + managedResourceName

		etcdOperatorConfigMountPath = "/operator_config/config.yaml"
		etcdOperatorConfigYAML      = new(`apiVersion: config.druid.gardener.cloud/v1alpha1
clientConnection:
  acceptContentTypes: ""
  burst: 150
  contentType: ""
  qps: 100
controllers:
  compaction:
    activeDeadlineDuration: 3h0m0s
    concurrentSyncs: 3
    enabled: true
    eventsThreshold: 1000000
    metricsScrapeWaitDuration: 1m0s
    triggerFullSnapshotThreshold: 3000000
  disableLeaseCache: false
  etcd:
    concurrentSyncs: 25
    disableEtcdServiceAccountAutomount: true
    enableEtcdSpecAutoReconcile: false
    etcdMember:
      notReadyThreshold: 5m0s
      unknownThreshold: 1m0s
    etcdStatusSyncPeriod: 15s
  etcdCopyBackupsTask:
    concurrentSyncs: 3
    enabled: true
  etcdOpsTask:
    concurrentSyncs: 3
    requeueInterval: 15s
  secret:
    concurrentSyncs: 10
kind: OperatorConfiguration
leaderElection:
  enabled: true
  leaseDuration: 15s
  renewDeadline: 10s
  resourceLock: leases
  resourceName: druid-leader-election
  retryPeriod: 2s
logging:
  logFormat: json
  logLevel: info
server:
  metrics:
    bindAddress: ""
    port: 8080
  webhooks:
    bindAddress: ""
    port: 10250
    serverCertDir: /etc/webhook-server-tls
webhooks:
  etcdComponentProtection:
    enabled: true
    exemptServiceAccounts:
    - system:serviceaccount:kube-system:generic-garbage-collector
    serviceAccountInfo:
      name: etcd-druid
      namespace: ` + namespace + `
`)
	)

	BeforeEach(func() {
		isSelfHostedShoot = false
		nodeCIDRs = nil
	})

	JustBeforeEach(func() {
		etcdConfig = &gardenletconfigv1alpha1.ETCDConfig{
			ETCDController: &gardenletconfigv1alpha1.ETCDController{
				Workers: new(int64(25)),
			},
			CustodianController: &gardenletconfigv1alpha1.CustodianController{
				Workers: new(int64(3)),
			},
			BackupCompactionController: &gardenletconfigv1alpha1.BackupCompactionController{
				Workers:                   new(int64(3)),
				EnableBackupCompaction:    new(true),
				EventsThreshold:           new(int64(1000000)),
				MetricsScrapeWaitDuration: &metav1.Duration{Duration: time.Second * 60},
				ActiveDeadlineDuration:    &metav1.Duration{Duration: time.Hour * 3},
			},
			FeatureGates: featureGates,
		}

		c = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
		consistOf = NewManagedResourceConsistOfObjectsMatcher(c)
		sm = fakesecretsmanager.New(c, namespace)

		// Create CA secret for etcd-components webhook handler
		Expect(c.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secretNameCA, Namespace: namespace}})).To(Succeed())

		bootstrapper = NewBootstrapper(c, namespace, etcdConfig, etcdDruidImage, imageVectorOverwrite, sm, secretNameCA, priorityClassName, false, isSelfHostedShoot, nodeCIDRs)

		managedResourceSecret = &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      managedResourceSecretName,
				Namespace: namespace,
			},
		}
		managedResource = &resourcesv1alpha1.ManagedResource{
			ObjectMeta: metav1.ObjectMeta{
				Name:      managedResourceName,
				Namespace: namespace,
			},
		}
	})

	Describe("#Deploy", func() {
		var (
			expectedResources []client.Object

			imageVectorConfigMapName    = "etcd-druid-imagevector-overwrite-4475dd36"
			operatorConfigConfigMapName = "etcd-druid-operator-config-735336e3"

			serviceAccount = &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "etcd-druid",
					Namespace: namespace,
					Labels: map[string]string{
						"gardener.cloud/role": "etcd-druid",
					},
				},
				AutomountServiceAccountToken: new(bool),
			}

			clusterRole = &rbacv1.ClusterRole{
				ObjectMeta: metav1.ObjectMeta{
					Name: "gardener.cloud:system:etcd-druid",
					Labels: map[string]string{
						"gardener.cloud/role": "etcd-druid",
					},
				},
				Rules: []rbacv1.PolicyRule{
					{
						APIGroups: []string{corev1.GroupName},
						Resources: []string{"pods"},
						Verbs:     []string{"get", "list", "watch", "delete", "deletecollection"},
					},
					{
						APIGroups: []string{corev1.GroupName},
						Resources: []string{"secrets", "endpoints"},
						Verbs:     []string{"get", "list", "patch", "update", "watch"},
					},
					{
						APIGroups: []string{corev1.GroupName},
						Resources: []string{"events"},
						Verbs:     []string{"create", "get", "list", "watch", "patch", "update"},
					},
					{
						APIGroups: []string{corev1.GroupName},
						Resources: []string{"serviceaccounts"},
						Verbs:     []string{"get", "list", "watch", "create", "update", "patch", "delete"},
					},
					{
						APIGroups: []string{rbacv1.GroupName},
						Resources: []string{"roles", "rolebindings"},
						Verbs:     []string{"get", "list", "watch", "create", "update", "patch", "delete"},
					},
					{
						APIGroups: []string{corev1.GroupName},
						Resources: []string{"services", "configmaps"},
						Verbs:     []string{"get", "list", "patch", "update", "watch", "create", "delete"},
					},
					{
						APIGroups: []string{appsv1.GroupName},
						Resources: []string{"statefulsets"},
						Verbs:     []string{"get", "list", "patch", "update", "watch", "create", "delete"},
					},
					{
						APIGroups: []string{batchv1.GroupName},
						Resources: []string{"jobs"},
						Verbs:     []string{"get", "list", "watch", "create", "update", "patch", "delete"},
					},
					{
						APIGroups: []string{druidcorev1alpha1.GroupName},
						Resources: []string{"etcds", "etcdcopybackupstasks", "etcdopstasks"},
						Verbs:     []string{"get", "list", "watch", "create", "update", "patch", "delete"},
					},
					{
						APIGroups: []string{druidcorev1alpha1.GroupName},
						Resources: []string{"etcds/status", "etcds/finalizers", "etcdcopybackupstasks/status", "etcdcopybackupstasks/finalizers", "etcdopstasks/status", "etcdopstasks/finalizers"},
						Verbs:     []string{"get", "update", "patch", "create"},
					},
					{
						APIGroups: []string{coordinationv1.GroupName},
						Resources: []string{"leases"},
						Verbs:     []string{"get", "list", "watch", "create", "update", "patch", "delete", "deletecollection"},
					},
					{
						APIGroups: []string{corev1.GroupName},
						Resources: []string{"persistentvolumeclaims"},
						Verbs:     []string{"get", "list", "watch"},
					},
					{
						APIGroups: []string{policyv1.GroupName},
						Resources: []string{"poddisruptionbudgets"},
						Verbs:     []string{"get", "list", "watch", "create", "update", "patch", "delete"},
					},
				},
			}

			clusterRoleBinding = &rbacv1.ClusterRoleBinding{
				ObjectMeta: metav1.ObjectMeta{
					Name: "gardener.cloud:system:etcd-druid",
					Labels: map[string]string{
						"gardener.cloud/role": "etcd-druid",
					},
				},
				RoleRef: rbacv1.RoleRef{
					APIGroup: "rbac.authorization.k8s.io",
					Kind:     "ClusterRole",
					Name:     "gardener.cloud:system:etcd-druid",
				},
				Subjects: []rbacv1.Subject{
					{
						Kind:      "ServiceAccount",
						Name:      "etcd-druid",
						Namespace: namespace,
					},
				},
			}

			vpa = &vpaautoscalingv1.VerticalPodAutoscaler{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "etcd-druid-vpa",
					Namespace: namespace,
					Labels: map[string]string{
						"gardener.cloud/role": "etcd-druid",
					},
				},
				Spec: vpaautoscalingv1.VerticalPodAutoscalerSpec{
					ResourcePolicy: &vpaautoscalingv1.PodResourcePolicy{
						ContainerPolicies: []vpaautoscalingv1.ContainerResourcePolicy{
							{
								ContainerName: "etcd-druid",
								MinAllowed: corev1.ResourceList{
									corev1.ResourceMemory: resource.MustParse("100M"),
								},
								ControlledValues: new(vpaautoscalingv1.ContainerControlledValuesRequestsOnly),
							},
							{
								ContainerName: "*",
								Mode:          new(vpaautoscalingv1.ContainerScalingModeOff),
							},
						},
					},
					TargetRef: &autoscalingv1.CrossVersionObjectReference{
						APIVersion: "apps/v1",
						Kind:       "Deployment",
						Name:       "etcd-druid",
					},
					UpdatePolicy: &vpaautoscalingv1.PodUpdatePolicy{
						UpdateMode: new(vpaautoscalingv1.UpdateModeInPlaceOrRecreate),
					},
				},
			}

			configMapImageVectorOverwrite = &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      imageVectorConfigMapName,
					Namespace: namespace,
					Labels: map[string]string{
						"gardener.cloud/role": "etcd-druid",
						"resources.gardener.cloud/garbage-collectable-reference": "true",
					},
				},
				Data: map[string]string{
					"images_overwrite.yaml": *imageVectorOverwriteFull,
				},
				Immutable: new(true),
			}

			configMapOperatorConfig = &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      operatorConfigConfigMapName,
					Namespace: namespace,
					Labels: map[string]string{
						"gardener.cloud/role": "etcd-druid",
						"resources.gardener.cloud/garbage-collectable-reference": "true",
					},
				},
				Data: map[string]string{
					"config.yaml": *etcdOperatorConfigYAML,
				},
				Immutable: new(true),
			}

			deploymentWithoutImageVectorOverwriteFor = &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "etcd-druid",
					Namespace: namespace,
					Labels: map[string]string{
						"gardener.cloud/role": "etcd-druid",
						"high-availability-config.resources.gardener.cloud/type": "controller",
					},
					Annotations: map[string]string{
						references.AnnotationKey(references.KindConfigMap, operatorConfigConfigMapName): operatorConfigConfigMapName,
						references.AnnotationKey(references.KindSecret, "etcd-druid-webhook"):           "etcd-druid-webhook",
					},
				},
				Spec: appsv1.DeploymentSpec{
					Replicas:             new(int32(1)),
					RevisionHistoryLimit: new(int32(1)),
					Selector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"gardener.cloud/role": "etcd-druid",
						},
					},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{
							Labels: map[string]string{
								"gardener.cloud/role":                                                         "etcd-druid",
								"networking.gardener.cloud/to-dns":                                            "allowed",
								"networking.gardener.cloud/to-runtime-apiserver":                              "allowed",
								"networking.resources.gardener.cloud/to-all-shoots-etcd-main-client-tcp-8080": "allowed",
								"networking.gardener.cloud/to-private-networks":                               "allowed",
								"networking.resources.gardener.cloud/to-all-shoots-etcd-main-client-tcp-2379": "allowed",
							},
							Annotations: map[string]string{
								references.AnnotationKey(references.KindConfigMap, operatorConfigConfigMapName): operatorConfigConfigMapName,
								references.AnnotationKey(references.KindSecret, "etcd-druid-webhook"):           "etcd-druid-webhook",
							},
						},
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{
								{
									Args: []string{
										"--config=" + etcdOperatorConfigMountPath,
									},
									Image:           etcdDruidImage,
									ImagePullPolicy: corev1.PullIfNotPresent,
									Name:            "etcd-druid",
									Ports: []corev1.ContainerPort{
										{
											ContainerPort: 8080,
										},
									},
									Resources: corev1.ResourceRequirements{
										Requests: corev1.ResourceList{
											corev1.ResourceCPU:    resource.MustParse("50m"),
											corev1.ResourceMemory: resource.MustParse("128Mi"),
										},
									},
									SecurityContext: &corev1.SecurityContext{
										AllowPrivilegeEscalation: new(false),
									},
									VolumeMounts: []corev1.VolumeMount{
										{
											MountPath: "/etc/webhook-server-tls",
											Name:      "webhook-server-tls-cert",
											ReadOnly:  true,
										},
										{
											MountPath: "/operator_config",
											Name:      "operator-config",
											ReadOnly:  true,
										},
									},
								},
							},
							Tolerations:        []corev1.Toleration{{Key: "node-role.kubernetes.io/control-plane", Operator: "Exists"}},
							PriorityClassName:  priorityClassName,
							ServiceAccountName: "etcd-druid",
							Volumes: []corev1.Volume{
								{
									Name: "webhook-server-tls-cert",
									VolumeSource: corev1.VolumeSource{
										Secret: &corev1.SecretVolumeSource{
											SecretName:  "etcd-druid-webhook",
											DefaultMode: new(int32(420)),
										},
									},
								},
								{
									Name: "operator-config",
									VolumeSource: corev1.VolumeSource{
										ConfigMap: &corev1.ConfigMapVolumeSource{
											LocalObjectReference: corev1.LocalObjectReference{
												Name: operatorConfigConfigMapName,
											},
										},
									},
								},
							},
						},
					},
				},
			}

			deploymentWithImageVectorOverwrite = &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "etcd-druid",
					Namespace: namespace,
					Labels: map[string]string{
						"gardener.cloud/role": "etcd-druid",
						"high-availability-config.resources.gardener.cloud/type": "controller",
					},
					Annotations: map[string]string{
						references.AnnotationKey(references.KindConfigMap, imageVectorConfigMapName):    imageVectorConfigMapName,
						references.AnnotationKey(references.KindConfigMap, operatorConfigConfigMapName): operatorConfigConfigMapName,
						references.AnnotationKey(references.KindSecret, "etcd-druid-webhook"):           "etcd-druid-webhook",
					},
				},
				Spec: appsv1.DeploymentSpec{
					Replicas:             new(int32(1)),
					RevisionHistoryLimit: new(int32(1)),
					Selector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"gardener.cloud/role": "etcd-druid",
						},
					},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{
							Labels: map[string]string{
								"gardener.cloud/role":                                                         "etcd-druid",
								"networking.gardener.cloud/to-dns":                                            "allowed",
								"networking.gardener.cloud/to-runtime-apiserver":                              "allowed",
								"networking.gardener.cloud/to-private-networks":                               "allowed",
								"networking.resources.gardener.cloud/to-all-shoots-etcd-main-client-tcp-8080": "allowed",
								"networking.resources.gardener.cloud/to-all-shoots-etcd-main-client-tcp-2379": "allowed",
							},
							Annotations: map[string]string{
								references.AnnotationKey(references.KindConfigMap, imageVectorConfigMapName):    imageVectorConfigMapName,
								references.AnnotationKey(references.KindConfigMap, operatorConfigConfigMapName): operatorConfigConfigMapName,
								references.AnnotationKey(references.KindSecret, "etcd-druid-webhook"):           "etcd-druid-webhook",
							},
						},
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{
								{
									Args: []string{
										"--config=" + etcdOperatorConfigMountPath,
									},
									Env: []corev1.EnvVar{
										{
											Name:  "IMAGEVECTOR_OVERWRITE",
											Value: "/imagevector_overwrite/images_overwrite.yaml",
										},
									},
									Image:           etcdDruidImage,
									ImagePullPolicy: corev1.PullIfNotPresent,
									Name:            "etcd-druid",
									Ports: []corev1.ContainerPort{
										{
											ContainerPort: 8080,
										},
									},
									Resources: corev1.ResourceRequirements{
										Requests: corev1.ResourceList{
											corev1.ResourceCPU:    resource.MustParse("50m"),
											corev1.ResourceMemory: resource.MustParse("128Mi"),
										},
									},
									SecurityContext: &corev1.SecurityContext{
										AllowPrivilegeEscalation: new(false),
									},
									VolumeMounts: []corev1.VolumeMount{
										{
											MountPath: "/etc/webhook-server-tls",
											Name:      "webhook-server-tls-cert",
											ReadOnly:  true,
										},
										{
											MountPath: "/operator_config",
											Name:      "operator-config",
											ReadOnly:  true,
										},
										{
											MountPath: "/imagevector_overwrite",
											Name:      "imagevector-overwrite",
											ReadOnly:  true,
										},
									},
								},
							},
							Tolerations:        []corev1.Toleration{{Key: "node-role.kubernetes.io/control-plane", Operator: "Exists"}},
							PriorityClassName:  priorityClassName,
							ServiceAccountName: "etcd-druid",
							Volumes: []corev1.Volume{
								{
									Name: "webhook-server-tls-cert",
									VolumeSource: corev1.VolumeSource{
										Secret: &corev1.SecretVolumeSource{
											SecretName:  "etcd-druid-webhook",
											DefaultMode: new(int32(420)),
										},
									},
								},
								{
									Name: "operator-config",
									VolumeSource: corev1.VolumeSource{
										ConfigMap: &corev1.ConfigMapVolumeSource{
											LocalObjectReference: corev1.LocalObjectReference{
												Name: operatorConfigConfigMapName,
											},
										},
									},
								},
								{
									Name: "imagevector-overwrite",
									VolumeSource: corev1.VolumeSource{
										ConfigMap: &corev1.ConfigMapVolumeSource{
											LocalObjectReference: corev1.LocalObjectReference{
												Name: imageVectorConfigMapName,
											},
										},
									},
								},
							},
						},
					},
				},
			}

			service = &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "etcd-druid",
					Namespace: namespace,
					Labels: map[string]string{
						"gardener.cloud/role": "etcd-druid",
						"high-availability-config.resources.gardener.cloud/type": "controller",
					},
					Annotations: map[string]string{
						"networking.resources.gardener.cloud/from-all-seed-scrape-targets-allowed-ports": `[{"protocol":"TCP","port":8080}]`,
						"networking.resources.gardener.cloud/from-world-to-ports":                        `[{"protocol":"TCP","port":10250}]`,
					},
				},
				Spec: corev1.ServiceSpec{
					Ports: []corev1.ServicePort{
						{
							Name:       "metrics",
							Port:       8080,
							Protocol:   corev1.ProtocolTCP,
							TargetPort: intstr.FromInt32(8080),
						},
						{
							Name:       "webhooks",
							Port:       443,
							Protocol:   corev1.ProtocolTCP,
							TargetPort: intstr.FromInt32(10250),
						},
					},
					Selector: map[string]string{
						"gardener.cloud/role": "etcd-druid",
					},
					Type: corev1.ServiceTypeClusterIP,
				},
			}

			validatingWebhookConfiguration = &admissionregistrationv1.ValidatingWebhookConfiguration{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "etcd-druid",
					Namespace: namespace,
					Labels:    map[string]string{"gardener.cloud/role": "etcd-druid"},
				},
				Webhooks: []admissionregistrationv1.ValidatingWebhook{
					{
						Name: "etcdcomponents.webhooks.druid.gardener.cloud",
						ClientConfig: admissionregistrationv1.WebhookClientConfig{
							Service: &admissionregistrationv1.ServiceReference{
								Name:      "etcd-druid",
								Namespace: namespace,
								Path:      new("/webhooks/etcdcomponents"),
								Port:      new(int32(443)),
							},
							CABundle: nil,
						},
						FailurePolicy:           new(admissionregistrationv1.Fail),
						MatchPolicy:             new(admissionregistrationv1.Exact),
						SideEffects:             new(admissionregistrationv1.SideEffectClassNone),
						TimeoutSeconds:          new(int32(10)),
						AdmissionReviewVersions: []string{"v1", "v1beta1"},
						ObjectSelector:          &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/managed-by": "etcd-druid"}},
						Rules: []admissionregistrationv1.RuleWithOperations{
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{corev1.GroupName},
									APIVersions: []string{"v1"},
									Resources:   []string{"serviceaccounts", "services", "configmaps"},
									Scope:       new(admissionregistrationv1.AllScopes),
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Update, admissionregistrationv1.Delete},
							},
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{corev1.GroupName},
									APIVersions: []string{"v1"},
									Resources:   []string{"persistentvolumeclaims"},
									Scope:       new(admissionregistrationv1.AllScopes),
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Delete},
							},
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{rbacv1.GroupName},
									APIVersions: []string{"v1"},
									Resources:   []string{"roles", "rolebindings"},
									Scope:       new(admissionregistrationv1.AllScopes),
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Update, admissionregistrationv1.Delete},
							},
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{appsv1.GroupName},
									APIVersions: []string{"v1"},
									Resources:   []string{"statefulsets"},
									Scope:       new(admissionregistrationv1.AllScopes),
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Update, admissionregistrationv1.Delete},
							},
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{policyv1.GroupName},
									APIVersions: []string{"v1"},
									Resources:   []string{"poddisruptionbudgets"},
									Scope:       new(admissionregistrationv1.AllScopes),
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Update, admissionregistrationv1.Delete},
							},
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{batchv1.GroupName},
									APIVersions: []string{"v1"},
									Resources:   []string{"jobs"},
									Scope:       new(admissionregistrationv1.AllScopes),
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Update, admissionregistrationv1.Delete},
							},
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{coordinationv1.GroupName},
									APIVersions: []string{"v1"},
									Resources:   []string{"leases"},
									Scope:       new(admissionregistrationv1.AllScopes),
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Delete},
							},
						},
					},
					{
						Name: "stsscale.etcdcomponents.webhooks.druid.gardener.cloud",
						ClientConfig: admissionregistrationv1.WebhookClientConfig{
							Service: &admissionregistrationv1.ServiceReference{
								Name:      "etcd-druid",
								Namespace: namespace,
								Path:      new("/webhooks/etcdcomponents"),
								Port:      new(int32(443)),
							},
							CABundle: nil,
						},
						FailurePolicy:           new(admissionregistrationv1.Fail),
						MatchPolicy:             new(admissionregistrationv1.Exact),
						SideEffects:             new(admissionregistrationv1.SideEffectClassNone),
						TimeoutSeconds:          new(int32(10)),
						AdmissionReviewVersions: []string{"v1", "v1beta1"},
						Rules: []admissionregistrationv1.RuleWithOperations{
							{
								Rule: admissionregistrationv1.Rule{
									APIGroups:   []string{appsv1.GroupName},
									APIVersions: []string{"v1"},
									Resources:   []string{"statefulsets/scale"},
									Scope:       new(admissionregistrationv1.AllScopes),
								},
								Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Update, admissionregistrationv1.Delete},
							},
						},
					},
				},
			}

			podDisruption = &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "etcd-druid",
					Namespace: namespace,
					Labels: map[string]string{
						"gardener.cloud/role": "etcd-druid",
					},
				},
				Spec: policyv1.PodDisruptionBudgetSpec{
					MaxUnavailable: new(intstr.FromInt32(1)),
					Selector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"gardener.cloud/role": "etcd-druid",
						},
					},
					UnhealthyPodEvictionPolicy: new(policyv1.AlwaysAllow),
				},
				Status: policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     0,
					DesiredHealthy:     0,
					DisruptionsAllowed: 0,
					ExpectedPods:       0,
				},
			}

			serviceMonitor = &monitoringv1.ServiceMonitor{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "cache-etcd-druid",
					Namespace: namespace,
					Labels: map[string]string{
						"prometheus": "cache",
					},
				},
				Spec: monitoringv1.ServiceMonitorSpec{
					Endpoints: []monitoringv1.Endpoint{
						{
							Port: "metrics",
							MetricRelabelConfigs: []monitoringv1.RelabelConfig{
								{
									Action: "keep",
									Regex:  new("^(etcddruid_compaction_jobs_total|etcddruid_compaction_full_snapshot_triggered_total|etcddruid_compaction_jobs_current|etcddruid_compaction_job_duration_seconds_bucket|etcddruid_compaction_job_duration_seconds_sum|etcddruid_compaction_job_duration_seconds_count|etcddruid_compaction_num_delta_events)$"),
									SourceLabels: []monitoringv1.LabelName{
										"__name__",
									},
								},
							},
						},
					},
					NamespaceSelector: monitoringv1.NamespaceSelector{},
					Selector: metav1.LabelSelector{
						MatchLabels: map[string]string{
							"gardener.cloud/role": "etcd-druid",
						},
					},
				},
			}

			networkPolicyForSelfHostedShoot = &networkingv1.NetworkPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "egress-from-etcd-druid-to-static-etcd",
					Namespace: namespace,
					Labels:    map[string]string{"gardener.cloud/role": "etcd-druid"},
				},
				Spec: networkingv1.NetworkPolicySpec{
					PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"gardener.cloud/role": "etcd-druid"}},
					PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
					Egress: []networkingv1.NetworkPolicyEgressRule{{
						To: []networkingv1.NetworkPolicyPeer{
							{IPBlock: &networkingv1.IPBlock{CIDR: "172.18.0.0/24"}},
							{IPBlock: &networkingv1.IPBlock{CIDR: "fd00:10::/64"}},
						},
						Ports: []networkingv1.NetworkPolicyPort{
							{Protocol: new(corev1.ProtocolTCP), Port: new(intstr.FromInt32(2379))},
							{Protocol: new(corev1.ProtocolTCP), Port: new(intstr.FromInt32(2382))},
						},
					}},
				},
			}
		)

		BeforeEach(func() {
			imageVectorOverwrite = nil
			featureGates = nil
		})

		JustBeforeEach(func() {
			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(BeNotFoundError())

			Expect(bootstrapper.Deploy(ctx)).To(Succeed())

			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(Succeed())
			expectedMr := &resourcesv1alpha1.ManagedResource{
				ObjectMeta: metav1.ObjectMeta{
					Name:            managedResourceName,
					Namespace:       namespace,
					ResourceVersion: "1",
				},
				Spec: resourcesv1alpha1.ManagedResourceSpec{
					Class: new("seed"),
					SecretRefs: []corev1.LocalObjectReference{{
						Name: managedResource.Spec.SecretRefs[0].Name,
					}},
					KeepObjects: new(false),
				},
			}
			utilruntime.Must(references.InjectAnnotations(expectedMr))
			Expect(managedResource).To(DeepEqual(expectedMr))

			expectedResources = []client.Object{
				configMapOperatorConfig,
				serviceAccount,
				clusterRole,
				clusterRoleBinding,
				podDisruption,
				vpa,
				service,
				validatingWebhookConfiguration,
				serviceMonitor,
			}

			managedResourceSecret.Name = managedResource.Spec.SecretRefs[0].Name
			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResourceSecret), managedResourceSecret)).To(Succeed())
			Expect(managedResourceSecret.Type).To(Equal(corev1.SecretTypeOpaque))
			Expect(managedResourceSecret.Immutable).To(Equal(new(true)))
			Expect(managedResourceSecret.Labels["resources.gardener.cloud/garbage-collectable-reference"]).To(Equal("true"))

			manifests, err := test.BrotliDecompression(managedResourceSecret.Data["data.yaml.br"])
			Expect(err).NotTo(HaveOccurred())
			Expect(manifests).ToNot(BeEmpty())
		})

		AfterEach(func() {
			Expect(managedResource).To(consistOf(expectedResources...))
		})

		Context("w/o image vector overwrite", func() {
			It("should successfully deploy all the resources (w/o image vector overwrite)", func() {
				expectedResources = append(expectedResources, deploymentWithoutImageVectorOverwriteFor)
			})
		})

		Context("w/ image vector overwrite", func() {
			BeforeEach(func() {
				imageVectorOverwrite = imageVectorOverwriteFull
			})

			It("should successfully deploy all the resources (w/ image vector overwrite)", func() {
				bootstrapper = NewBootstrapper(c, namespace, etcdConfig, etcdDruidImage, imageVectorOverwriteFull, sm, secretNameCA, priorityClassName, false, isSelfHostedShoot, nodeCIDRs)

				expectedResources = append(expectedResources,
					deploymentWithImageVectorOverwrite,
					configMapImageVectorOverwrite,
				)
			})
		})

		Context("managed by self-hosted shoot", func() {
			BeforeEach(func() {
				isSelfHostedShoot = true
				nodeCIDRs = []string{"172.18.0.0/24", "fd00:10::/64"}
			})

			It("should successfully deploy all the resources with node selector and egress to static etcd client ports", func() {
				deploymentForSelfHostedShoot := deploymentWithoutImageVectorOverwriteFor.DeepCopy()
				deploymentForSelfHostedShoot.Spec.Template.Spec.NodeSelector = map[string]string{v1beta1constants.LabelWorkerPoolSystemComponents: "true"}

				expectedResources = append(expectedResources, deploymentForSelfHostedShoot, networkPolicyForSelfHostedShoot)
			})
		})
	})

	Context("self-hosted shoot without node CIDRs", func() {
		BeforeEach(func() {
			isSelfHostedShoot = true
		})

		It("should reject deployment instead of allowing egress to every IP", func() {
			Expect(bootstrapper.Deploy(ctx)).To(MatchError("node CIDRs are required for the etcd-druid network policy in self-hosted shoot clusters"))
			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(BeNotFoundError())
		})
	})

	Describe("#Destroy", func() {
		It("should successfully destroy all resources", func() {
			Expect(c.Create(ctx, managedResource)).To(Succeed())
			Expect(c.Create(ctx, managedResourceSecret)).To(Succeed())

			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(Succeed())
			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResourceSecret), managedResourceSecret)).To(Succeed())

			Expect(bootstrapper.Destroy(ctx)).To(Succeed())

			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(BeNotFoundError())
			Expect(c.Get(ctx, client.ObjectKeyFromObject(managedResourceSecret), managedResourceSecret)).To(BeNotFoundError())
		})
	})

	Context("waiting functions", func() {
		var (
			fakeOps   *retryfake.Ops
			resetVars func()
		)

		BeforeEach(func() {
			fakeOps = &retryfake.Ops{MaxAttempts: 1}
			resetVars = test.WithVars(
				&retry.Until, fakeOps.Until,
				&retry.UntilTimeout, fakeOps.UntilTimeout,
			)
		})

		AfterEach(func() {
			resetVars()
		})

		Describe("#Wait", func() {
			It("should fail because reading the ManagedResource fails", func() {
				Expect(bootstrapper.Wait(ctx)).To(MatchError(ContainSubstring("not found")))
			})

			It("should fail because the runtime ManagedResource is unhealthy", func() {
				Expect(c.Create(ctx, &resourcesv1alpha1.ManagedResource{
					ObjectMeta: metav1.ObjectMeta{
						Name:       managedResourceName,
						Namespace:  namespace,
						Generation: 1,
					},
					Status: resourcesv1alpha1.ManagedResourceStatus{
						ObservedGeneration: 1,
						Conditions: []gardencorev1beta1.Condition{
							{
								Type:   resourcesv1alpha1.ResourcesApplied,
								Status: gardencorev1beta1.ConditionFalse,
							},
							{
								Type:   resourcesv1alpha1.ResourcesHealthy,
								Status: gardencorev1beta1.ConditionFalse,
							},
							{
								Type:   resourcesv1alpha1.ResourcesProgressing,
								Status: gardencorev1beta1.ConditionTrue,
							},
						},
					},
				})).To(Succeed())

				Expect(bootstrapper.Wait(ctx)).To(MatchError(ContainSubstring("is not healthy")))
			})

			It("should fail because the runtime ManagedResource is still progressing", func() {
				Expect(c.Create(ctx, &resourcesv1alpha1.ManagedResource{
					ObjectMeta: metav1.ObjectMeta{
						Name:       managedResourceName,
						Namespace:  namespace,
						Generation: 1,
					},
					Status: resourcesv1alpha1.ManagedResourceStatus{
						ObservedGeneration: 1,
						Conditions: []gardencorev1beta1.Condition{
							{
								Type:   resourcesv1alpha1.ResourcesApplied,
								Status: gardencorev1beta1.ConditionTrue,
							},
							{
								Type:   resourcesv1alpha1.ResourcesHealthy,
								Status: gardencorev1beta1.ConditionTrue,
							},
							{
								Type:   resourcesv1alpha1.ResourcesProgressing,
								Status: gardencorev1beta1.ConditionTrue,
							},
						},
					},
				})).To(Succeed())

				Expect(bootstrapper.Wait(ctx)).To(MatchError(ContainSubstring("still progressing")))
			})

			It("should succeed because the ManagedResource is healthy and progressed", func() {
				Expect(c.Create(ctx, &resourcesv1alpha1.ManagedResource{
					ObjectMeta: metav1.ObjectMeta{
						Name:       managedResourceName,
						Namespace:  namespace,
						Generation: 1,
					},
					Status: resourcesv1alpha1.ManagedResourceStatus{
						ObservedGeneration: 1,
						Conditions: []gardencorev1beta1.Condition{
							{
								Type:   resourcesv1alpha1.ResourcesApplied,
								Status: gardencorev1beta1.ConditionTrue,
							},
							{
								Type:   resourcesv1alpha1.ResourcesHealthy,
								Status: gardencorev1beta1.ConditionTrue,
							},
							{
								Type:   resourcesv1alpha1.ResourcesProgressing,
								Status: gardencorev1beta1.ConditionFalse,
							},
						},
					},
				})).To(Succeed())

				Expect(bootstrapper.Wait(ctx)).To(Succeed())
			})
		})

		Describe("#WaitCleanup", func() {
			It("should fail when the wait for the managed resource deletion times out", func() {
				fakeOps.MaxAttempts = 2

				Expect(c.Create(ctx, managedResource)).To(Succeed())

				Expect(bootstrapper.WaitCleanup(ctx)).To(MatchError(ContainSubstring("still exists")))
			})

			It("should not return an error when it's already removed", func() {
				Expect(bootstrapper.WaitCleanup(ctx)).To(Succeed())
			})
		})
	})
})
