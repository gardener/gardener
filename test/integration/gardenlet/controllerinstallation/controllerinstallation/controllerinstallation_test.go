// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package controllerinstallation_test

import (
	"encoding/base64"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/yaml"

	"github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1 "github.com/gardener/gardener/pkg/apis/core/v1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/features"
	"github.com/gardener/gardener/pkg/gardenlet/controller/controllerinstallation/controllerinstallation"
	gardenletfeatures "github.com/gardener/gardener/pkg/gardenlet/features"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("ControllerInstallation controller tests", func() {
	var (
		controllerRegistration *gardencorev1beta1.ControllerRegistration
		controllerDeployment   *gardencorev1.ControllerDeployment
		controllerInstallation *gardencorev1beta1.ControllerInstallation

		chartWithGardenKubeconfig    []byte
		chartWithoutGardenKubeconfig []byte
	)

	BeforeEach(func() {
		controllerRegistration = &gardencorev1beta1.ControllerRegistration{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "registration-",
				Labels:       map[string]string{testID: testRunID},
			},
		}

		// created via the following commands in the ./testdata/chart-* directories:
		//   helm package . --version 0.1.0 --app-version 0.1.0 --destination /tmp/chart
		//   cat /tmp/chart/test-0.1.0.tgz | base64 | tr -d '\n'
		var err error
		chartWithGardenKubeconfig, err = base64.StdEncoding.DecodeString(`H4sIFAAAAAAA/ywAcnIoAGFIUjBjSE02THk5NWIzVjBkUzVpWlM5Nk9WVjZNV2xqYW5keVRRbz1IZWxtAOyX32+bQAzHeb6/wspLn4A7AmHitXvdJm1TpT26h9ugwt31fESK0v7vEw10atat3dZfmrAfEhzZBuX78ZlAHNLjNfqQbLFro+cwKaVc5Xkk93b4KVVeRqrIykIWZZkVkVSZKlUEcirwnNZzQB/Jf+518FBT+K0buuaEPDfWVLBRAp27vZSJSqSoibVvXLgJfSUOYm07qmAdguMqTS/ecdLYdE1tJwwOvwySEpu7VaZ2s70xG/6sNFDnWgzEqbbmrDl/4lHwEP9ZJg/4z5er5cz/K/B/0Zi6guMbFXxAJzoKWGPASgDs6d4rZLxkh5oq2O0g+UwtIVPycQrD9bWYUjfY9sQVXIndDoL9hl0LyclNEK6gMTWZAPmQMd3XzP/r8N9zsF3syHcND6qIz9HXZGLUmpj/bjA8xH9RriJVLFWW5ypbriKZqaWa+X89/r+Q9hTugf+OGOKfxPLIqQDQ4im1PEwGAE9se6+Jk3118olubV+nrvfO8rBQ2AsysafLnjhY//ss3SLzdKcCAI2xAYf1ZezH5DeNJtTa9iYkvyy0H3fdNta2c9aQCX+UPj4iHO0WZ9YuqsUp+sX1kQhbRxV8cnjZk3hz/NfkWrvtyDzl68CD53+hDs7/Yimzmf+X5h+d4/R2CLy/lcI9g+CHTh7JPDvSA3+T1EYWx+jwXVsTsDHkR04B4rHZcEbNi8ELLwazzz77f+/fBwDniUO+ABQAAA==`)
		Expect(err).NotTo(HaveOccurred())
		chartWithoutGardenKubeconfig, err = base64.StdEncoding.DecodeString(`H4sIFAAAAAAA/ykAK2FIUjBjSE02THk5NWIzVjBkUzVpWlM5Nk9WVjZNV2xqYW5keVRRbz1IZWxtAOyWQW+cMBCFOftXjHJfYxYKFdf02h6qKlKPE5hk3TXGYmZXjTb57xVQtilqlUpNdluF72L5IY+x9d7IQizx5QY70XfYuOglMMaYPMuG0RgzH02SFVGSFfna5GlSFJFJ1kleRGBe5G9m7Fiwi8xf7zU/3H8CBntFHdvWl7BPFIZwnBqdaKNq4qqzQQbpE7GoTdtQCRuRwGUcb9+ytm28Idcoj/2X3lJq/3OVcx9z4TcM+RdqgkMhjqvW39jbZ24FT+V/vTaz/Gdpniz5PwWz/G+tr0u4HFzwHoNqSLBGwVIBjOkeHfJ9ygErKuFwAP2RHCGT/jDJ8PCgpqV7dDviEu7V4QDSfsbGgb4aRLgH62vyAlm/4tz38dqY5b+m4Nq7hvxzPgeeyn+ap7P8v0lNtuT/FDzOP4bA8bEJvDta4Rdd4IdP/rATADi8Jsd9CQD6KuT7TVnfYleTp05Xrt3VsfVfqJLVqK62u2saG04JFzfomC4UB6r6KpNpx4qT2lO1XtB66nhSVvDoaXLuK19YWFj4J/gWAAD//1y8BI4AEAAA`)
		Expect(err).NotTo(HaveOccurred())

		controllerDeployment = &gardencorev1.ControllerDeployment{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "deploy-",
				Labels:       map[string]string{testID: testRunID},
			},
			Helm: &gardencorev1.HelmControllerDeployment{
				RawChart: chartWithGardenKubeconfig,
			},
			InjectGardenKubeconfig: new(true),
		}
		controllerInstallation = &gardencorev1beta1.ControllerInstallation{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "installation-",
				Labels:       map[string]string{testID: testRunID},
				Annotations:  map[string]string{"security.gardener.cloud/pod-security-enforce": "privileged"},
			},
		}
	})

	JustBeforeEach(func() {
		By("Create ControllerRegistration")
		Expect(testClient.Create(ctx, controllerRegistration)).To(Succeed())
		log.Info("Created ControllerRegistration", "controllerRegistration", client.ObjectKeyFromObject(controllerRegistration))

		By("Wait until manager has observed ControllerRegistration")
		Eventually(func() error {
			return mgrClient.Get(ctx, client.ObjectKeyFromObject(controllerRegistration), controllerRegistration)
		}).Should(Succeed())

		By("Create ControllerDeployment")
		Expect(testClient.Create(ctx, controllerDeployment)).To(Succeed())
		log.Info("Created ControllerDeployment", "controllerDeployment", client.ObjectKeyFromObject(controllerDeployment))

		By("Wait until manager has observed ControllerDeployment")
		Eventually(func() error {
			return mgrClient.Get(ctx, client.ObjectKeyFromObject(controllerDeployment), controllerDeployment)
		}).Should(Succeed())

		By("Create ControllerInstallation")
		if controllerInstallation.Spec.SeedRef == nil {
			controllerInstallation.Spec.SeedRef = &corev1.ObjectReference{Name: seed.Name}
		}
		controllerInstallation.Spec.RegistrationRef = corev1.ObjectReference{Name: controllerRegistration.Name}
		controllerInstallation.Spec.DeploymentRef = &corev1.ObjectReference{Name: controllerDeployment.Name}
		Expect(testClient.Create(ctx, controllerInstallation)).To(Succeed())
		log.Info("Created ControllerInstallation", "controllerInstallation", client.ObjectKeyFromObject(controllerInstallation))

		By("Wait until manager has observed ControllerInstallation")
		Eventually(func() error {
			return mgrClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)
		}).Should(Succeed())

		DeferCleanup(func() {
			By("Delete ControllerInstallation")
			Expect(client.IgnoreNotFound(testClient.Delete(ctx, controllerInstallation))).To(Succeed())

			By("Wait for ControllerInstallation to be gone")
			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)
			}).Should(BeNotFoundError())

			By("Delete ControllerDeployment")
			Expect(client.IgnoreNotFound(testClient.Delete(ctx, controllerDeployment))).To(Succeed())

			By("Delete ControllerRegistration")
			Expect(client.IgnoreNotFound(testClient.Delete(ctx, controllerRegistration))).To(Succeed())

			By("Wait for ControllerDeployment to be gone")
			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(controllerDeployment), controllerDeployment)
			}).Should(BeNotFoundError())

			By("Wait for ControllerRegistration to be gone")
			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(controllerRegistration), controllerRegistration)
			}).Should(BeNotFoundError())
		})
	})

	Context("not responsible", func() {
		BeforeEach(func() {
			controllerDeployment.Helm = nil
			metav1.SetMetaDataAnnotation(&controllerDeployment.ObjectMeta, gardencorev1.MigrationControllerDeploymentType, "not-responsible")
		})

		It("should not reconcile", func() {
			Consistently(func(g Gomega) []gardencorev1beta1.Condition {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
				return controllerInstallation.Status.Conditions
			}).ShouldNot(ContainCondition(OfType(gardencorev1beta1.ControllerInstallationInstalled)))
		})
	})

	Context("responsible with OCI", func() {
		BeforeEach(func() {
			DeferCleanup(test.WithVar(&controllerinstallation.RequeueDurationWhenResourceDeletionStillPresent, 500*time.Millisecond))

			oci := &gardencorev1.OCIRepository{
				Repository: new("test"),
				Tag:        new("0.1.0"),
			}
			controllerDeployment.Helm = &gardencorev1.HelmControllerDeployment{
				OCIRepository: oci,
			}
			fakeRegistry.AddArtifact(oci, chartWithGardenKubeconfig)
		})

		It("should deploy the chart", func() {
			By("Ensure chart was deployed correctly")
			values := make(map[string]any)
			Eventually(func(g Gomega) {
				managedResource := &resourcesv1alpha1.ManagedResource{}
				g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: "garden", Name: controllerInstallation.Name}, managedResource)).To(Succeed())

				secret := &corev1.Secret{}
				g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: managedResource.Namespace, Name: managedResource.Spec.SecretRefs[0].Name}, secret)).To(Succeed())

				configMap := &corev1.ConfigMap{}
				g.Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_config.yaml"], configMap)).To(Succeed())
				g.Expect(yaml.Unmarshal([]byte(configMap.Data["values"]), &values)).To(Succeed())

				deployment := &appsv1.Deployment{}
				g.Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_deployment.yaml"], deployment)).To(Succeed())
				g.Expect(deployment.Spec.Template.Spec.Containers[0].Name).To(Equal("test"))
			}).Should(Succeed())

			By("Ensure conditions are maintained correctly")
			Eventually(func(g Gomega) []gardencorev1beta1.Condition {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
				return controllerInstallation.Status.Conditions
			}).Should(And(
				ContainCondition(OfType(gardencorev1beta1.ControllerInstallationValid), WithStatus(gardencorev1beta1.ConditionTrue), WithReason("RegistrationValid")),
				ContainCondition(OfType(gardencorev1beta1.ControllerInstallationInstalled), WithStatus(gardencorev1beta1.ConditionFalse), WithReason("InstallationPending")),
			))
		})
	})

	Context("responsible", func() {
		BeforeEach(func() {
			DeferCleanup(test.WithVar(&controllerinstallation.RequeueDurationWhenResourceDeletionStillPresent, 500*time.Millisecond))
			DeferCleanup(test.WithFeatureGate(features.DefaultFeatureGate, features.InPlaceNodeUpdates, true))
		})

		JustBeforeEach(func() {
			By("Ensure finalizer got added")
			Eventually(func(g Gomega) []string {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
				return controllerInstallation.Finalizers
			}).Should(ConsistOf("core.gardener.cloud/controllerinstallation"))
		})

		It("should create a namespace and deploy the chart", func() {
			By("Ensure namespace was created")
			namespace := &corev1.Namespace{}
			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKey{Name: "extension-" + controllerInstallation.Name}, namespace)).To(Succeed())
				g.Expect(namespace.Labels).To(And(
					HaveKeyWithValue("gardener.cloud/role", "extension"),
					HaveKeyWithValue("controllerregistration.core.gardener.cloud/name", controllerRegistration.Name),
					HaveKeyWithValue("pod-security.kubernetes.io/enforce", "privileged"),
					HaveKeyWithValue("high-availability-config.resources.gardener.cloud/consider", "true"),
				))
				g.Expect(namespace.Annotations).To(And(
					HaveKeyWithValue("high-availability-config.resources.gardener.cloud/zones", "a,b,c"),
				))
			}).Should(Succeed())

			By("Ensure generic garden kubeconfig was created")
			var genericKubeconfigSecret *corev1.Secret
			Eventually(func(g Gomega) {
				secretList := &corev1.SecretList{}
				g.Expect(testClient.List(ctx, secretList, client.InNamespace(namespace.Name))).To(Succeed())

				for _, secret := range secretList.Items {
					if strings.HasPrefix(secret.Name, "generic-garden-kubeconfig-") {
						genericKubeconfigSecret = secret.DeepCopy()
						break
					}
				}
				g.Expect(genericKubeconfigSecret).NotTo(BeNil())
				g.Expect(genericKubeconfigSecret.Data).To(HaveKeyWithValue("kubeconfig", Not(BeEmpty())))
			}).Should(Succeed())

			By("Ensure garden access secret was created")
			Eventually(func(g Gomega) {
				secret := &corev1.Secret{}
				g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: namespace.Name, Name: "garden-access-extension"}, secret)).To(Succeed())
				g.Expect(secret.Labels).To(And(
					HaveKeyWithValue("resources.gardener.cloud/class", "garden"),
					HaveKeyWithValue("resources.gardener.cloud/purpose", "token-requestor"),
				))
				g.Expect(secret.Annotations).To(
					HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", "extension-"+controllerInstallation.Name),
				)
			}).Should(Succeed())

			By("Ensure chart was deployed correctly")
			values := make(map[string]any)
			Eventually(func(g Gomega) {
				managedResource := &resourcesv1alpha1.ManagedResource{}
				g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: "garden", Name: controllerInstallation.Name}, managedResource)).To(Succeed())

				secret := &corev1.Secret{}
				g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: managedResource.Namespace, Name: managedResource.Spec.SecretRefs[0].Name}, secret)).To(Succeed())

				configMap := &corev1.ConfigMap{}
				g.Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_config.yaml"], configMap)).To(Succeed())
				g.Expect(yaml.Unmarshal([]byte(configMap.Data["values"]), &values)).To(Succeed())

				deployment := &appsv1.Deployment{}
				g.Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_deployment.yaml"], deployment)).To(Succeed())
				g.Expect(deployment.Spec.Template.Spec.Containers[0].Name).To(Equal("test"))
				g.Expect(deployment.Spec.Template.Spec.Containers[0].Env).To(HaveExactElements(
					corev1.EnvVar{Name: "GARDEN_KUBECONFIG", Value: "/var/run/secrets/gardener.cloud/garden/generic-kubeconfig/kubeconfig"},
					corev1.EnvVar{Name: "SEED_NAME", Value: seed.Name},
				))

				customPermissionSecret := &corev1.Secret{}
				g.Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_custom-permission-garden-access.yaml"], customPermissionSecret)).To(Succeed())
				g.Expect(customPermissionSecret.Annotations).To(And(
					HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", "my-component--extension-"+controllerInstallation.Name),
					HaveKeyWithValue("serviceaccount.resources.gardener.cloud/labels", `{"controllerregistration.core.gardener.cloud/name":"`+controllerRegistration.Name+`","foo":"bar"}`),
				))
			}).Should(Succeed())

			// Our envtest setup starts gardener-apiserver in-process which adds its own feature gates as well as the default
			// Kubernetes features gates to the same map that is reused in the tested gardenlet controller:
			// `features.DefaultFeatureGate` is the same as `utilfeature.DefaultMutableFeatureGate`
			// Hence, these feature gates are also mixed into the helm values.
			// Here we assert that all known gardenlet features are correctly passed to the helm values but ignore the rest.
			gardenletValues := (values["gardener"].(map[string]any))["gardenlet"].(map[string]any)
			for _, feature := range gardenletfeatures.GetFeatures() {
				Expect(gardenletValues["featureGates"]).To(HaveKeyWithValue(string(feature), features.DefaultFeatureGate.Enabled(feature)))
			}

			delete(gardenletValues, "featureGates")
			(values["gardener"].(map[string]any))["gardenlet"] = gardenletValues

			valuesBytes, err := yaml.Marshal(values)
			Expect(err).NotTo(HaveOccurred())

			Expect(string(valuesBytes)).To(Equal(`gardener:
  clusterTypes:
    gardenRuntimeCluster: false
    seedCluster: true
    selfHostedShootCluster: false
    shootCluster: false
  garden:
    clusterIdentity: ` + gardenClusterIdentity + `
    genericKubeconfigSecretName: ` + genericKubeconfigSecret.Name + `
  gardenlet: {}
  seed:
    annotations: null
    blockCIDRs: null
    clusterIdentity: ` + seedClusterIdentity + `
    ingressDomain: ` + seed.Spec.Ingress.Domain + `
    labels:
      ` + testID + `: ` + testRunID + `
      dnsrecord.extensions.gardener.cloud/` + seed.Spec.DNS.Provider.Type + `: "true"
      name.seed.gardener.cloud/` + seed.Name + `: "true"
      provider.extensions.gardener.cloud/` + seed.Spec.Provider.Type + `: "true"
      seed.gardener.cloud/provider: ` + seed.Spec.Provider.Type + `
      seed.gardener.cloud/region: ` + seed.Spec.Provider.Region + `
    name: ` + seed.Name + `
    networks:
      ipFamilies:
      - IPv4
      nodes: ` + *seed.Spec.Networks.Nodes + `
      pods: ` + seed.Spec.Networks.Pods + `
      services: ` + seed.Spec.Networks.Services + `
    protected: false
    provider: ` + seed.Spec.Provider.Type + `
    region: ` + seed.Spec.Provider.Region + `
    spec:
      dns:
        internal:
          credentialsRef:
            apiVersion: v1
            kind: Secret
            name: ` + seed.Spec.DNS.Internal.CredentialsRef.Name + `
            namespace: ` + seed.Spec.DNS.Internal.CredentialsRef.Namespace + `
          domain: ` + seed.Spec.DNS.Internal.Domain + `
          type: ` + seed.Spec.DNS.Internal.Type + `
        provider:
          credentialsRef:
            apiVersion: v1
            kind: Secret
            name: ` + seed.Spec.DNS.Provider.CredentialsRef.Name + `
            namespace: ` + seed.Spec.DNS.Provider.CredentialsRef.Namespace + `
          type: ` + seed.Spec.DNS.Provider.Type + `
      ingress:
        domain: ` + seed.Spec.Ingress.Domain + `
      networks:
        ipFamilies:
        - IPv4
        nodes: ` + *seed.Spec.Networks.Nodes + `
        pods: ` + seed.Spec.Networks.Pods + `
        services: ` + seed.Spec.Networks.Services + `
      provider:
        region: ` + seed.Spec.Provider.Region + `
        type: ` + seed.Spec.Provider.Type + `
        zones:
        - a
        - b
        - c
      settings:
        dependencyWatchdog:
          prober:
            enabled: true
          weeder:
            enabled: true
        excessCapacityReservation:
          configs:
          - resources:
              cpu: "2"
              memory: 6Gi
        loadBalancerServices:
          zonalIngress:
            enabled: true
        persistentVolumeClaimAutoscaler:
          enabled: false
        scheduling:
          visible: true
        topologyAwareRouting:
          enabled: false
        verticalPodAutoscaler:
          enabled: true
    taints: null
    visible: true
    volumeProvider: ""
    volumeProviders: null
  version: 1.2.3
`))

			By("Ensure conditions are maintained correctly")
			Eventually(func(g Gomega) []gardencorev1beta1.Condition {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
				return controllerInstallation.Status.Conditions
			}).Should(And(
				ContainCondition(OfType(gardencorev1beta1.ControllerInstallationValid), WithStatus(gardencorev1beta1.ConditionTrue), WithReason("RegistrationValid")),
				ContainCondition(OfType(gardencorev1beta1.ControllerInstallationInstalled), WithStatus(gardencorev1beta1.ConditionFalse), WithReason("InstallationPending")),
			))
		})

		When("garden kubeconfig injection is undesired", func() {
			var namespace *corev1.Namespace

			JustBeforeEach(func() {
				By("Ensure namespace was created")
				namespace = &corev1.Namespace{}
				Eventually(func(g Gomega) {
					g.Expect(testClient.Get(ctx, client.ObjectKey{Name: "extension-" + controllerInstallation.Name}, namespace)).To(Succeed())
					g.Expect(namespace.Labels).To(And(
						HaveKeyWithValue("gardener.cloud/role", "extension"),
						HaveKeyWithValue("controllerregistration.core.gardener.cloud/name", controllerRegistration.Name),
						HaveKeyWithValue("pod-security.kubernetes.io/enforce", "privileged"),
						HaveKeyWithValue("high-availability-config.resources.gardener.cloud/consider", "true"),
					))
					g.Expect(namespace.Annotations).To(And(
						HaveKeyWithValue("high-availability-config.resources.gardener.cloud/zones", "a,b,c"),
					))
				}).Should(Succeed())

				By("Ensure generic garden kubeconfig was created")
				var genericKubeconfigSecret *corev1.Secret
				Eventually(func(g Gomega) {
					secretList := &corev1.SecretList{}
					g.Expect(testClient.List(ctx, secretList, client.InNamespace(namespace.Name))).To(Succeed())

					for _, secret := range secretList.Items {
						if strings.HasPrefix(secret.Name, "generic-garden-kubeconfig-") {
							genericKubeconfigSecret = secret.DeepCopy()
							break
						}
					}
					g.Expect(genericKubeconfigSecret).NotTo(BeNil())
					g.Expect(genericKubeconfigSecret.Data).To(HaveKeyWithValue("kubeconfig", Not(BeEmpty())))
				}).Should(Succeed())

				By("Ensure garden access secret was created")
				Eventually(func(g Gomega) {
					secret := &corev1.Secret{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: namespace.Name, Name: "garden-access-extension"}, secret)).To(Succeed())
					g.Expect(secret.Labels).To(And(
						HaveKeyWithValue("resources.gardener.cloud/class", "garden"),
						HaveKeyWithValue("resources.gardener.cloud/purpose", "token-requestor"),
					))
					g.Expect(secret.Annotations).To(
						HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", "extension-"+controllerInstallation.Name),
					)
				}).Should(Succeed())

				By("Ensure chart was deployed correctly")
				values := make(map[string]any)
				Eventually(func(g Gomega) {
					managedResource := &resourcesv1alpha1.ManagedResource{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: "garden", Name: controllerInstallation.Name}, managedResource)).To(Succeed())

					secret := &corev1.Secret{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: managedResource.Namespace, Name: managedResource.Spec.SecretRefs[0].Name}, secret)).To(Succeed())

					configMap := &corev1.ConfigMap{}
					Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_config.yaml"], configMap)).To(Succeed())
					Expect(yaml.Unmarshal([]byte(configMap.Data["values"]), &values)).To(Succeed())

					deployment := &appsv1.Deployment{}
					Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_deployment.yaml"], deployment)).To(Succeed())
					Expect(deployment.Spec.Template.Spec.Containers[0].Name).To(Equal("test"))
					Expect(deployment.Spec.Template.Spec.Containers[0].Env).To(HaveExactElements(
						corev1.EnvVar{Name: "GARDEN_KUBECONFIG", Value: "/var/run/secrets/gardener.cloud/garden/generic-kubeconfig/kubeconfig"},
						corev1.EnvVar{Name: "SEED_NAME", Value: seed.Name},
					))
				}).Should(Succeed())

				By("Ensure conditions are maintained correctly")
				Eventually(func(g Gomega) []gardencorev1beta1.Condition {
					g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
					return controllerInstallation.Status.Conditions
				}).Should(And(
					ContainCondition(OfType(gardencorev1beta1.ControllerInstallationValid), WithStatus(gardencorev1beta1.ConditionTrue), WithReason("RegistrationValid")),
					ContainCondition(OfType(gardencorev1beta1.ControllerInstallationInstalled), WithStatus(gardencorev1beta1.ConditionFalse), WithReason("InstallationPending")),
				))
			})

			test := func() {
				By("Retrigger reconciliation")
				patch := client.MergeFrom(controllerInstallation.DeepCopy())
				controllerInstallation.Spec.DeploymentRef.ResourceVersion = "reconcile-again-please"
				Expect(testClient.Patch(ctx, controllerInstallation, patch)).To(Succeed())

				By("Ensure garden access secret was deleted")
				Eventually(func() error {
					return testClient.Get(ctx, client.ObjectKey{Namespace: namespace.Name, Name: "garden-access-extension"}, &corev1.Secret{})
				}).Should(BeNotFoundError())

				By("Ensure chart was redeployed without kubeconfig injection")
				Eventually(func(g Gomega) {
					managedResource := &resourcesv1alpha1.ManagedResource{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: "garden", Name: controllerInstallation.Name}, managedResource)).To(Succeed())

					secret := &corev1.Secret{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: managedResource.Namespace, Name: managedResource.Spec.SecretRefs[0].Name}, secret)).To(Succeed())

					deployment := &appsv1.Deployment{}
					g.Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_deployment.yaml"], deployment)).To(Succeed())
					g.Expect(deployment.Spec.Template.Spec.Containers[0].Name).To(Equal("test"))
					g.Expect(deployment.Spec.Template.Spec.Containers[0].Env).To(HaveExactElements(
						corev1.EnvVar{Name: "SEED_NAME", Value: seed.Name},
					))
				}).Should(Succeed())

				By("Ensure conditions are maintained correctly")
				Eventually(func(g Gomega) []gardencorev1beta1.Condition {
					g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
					return controllerInstallation.Status.Conditions
				}).Should(And(
					ContainCondition(OfType(gardencorev1beta1.ControllerInstallationValid), WithStatus(gardencorev1beta1.ConditionTrue), WithReason("RegistrationValid")),
					ContainCondition(OfType(gardencorev1beta1.ControllerInstallationInstalled), WithStatus(gardencorev1beta1.ConditionFalse), WithReason("InstallationPending")),
				))
			}

			It("should remove the garden access secret and kubeconfig injection when disabled via ControllerDeployment", func() {
				By("Disable garden kubeconfig injection")
				controllerDeployment.InjectGardenKubeconfig = new(false)
				Expect(testClient.Update(ctx, controllerDeployment)).To(Succeed())

				test()
			})

			It("should remove the garden access secret and kubeconfig injection when disabled via label", func() {
				By("Disable garden kubeconfig injection")
				controllerDeployment.Helm.RawChart = chartWithoutGardenKubeconfig
				Expect(testClient.Update(ctx, controllerDeployment)).To(Succeed())

				test()
			})
		})

		When("resource references are configured", func() {
			var (
				referencedSecret    *corev1.Secret
				referencedConfigMap *corev1.ConfigMap
			)

			BeforeEach(func() {
				referencedSecret = &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "ref-secret-",
						Namespace:    gardenNamespace.Name,
						Labels: map[string]string{
							testID:                      testRunID,
							v1beta1constants.GardenRole: v1beta1constants.GardenRoleResourceReference,
						},
					},
					Data: map[string][]byte{
						"token": []byte("s3cret-t0ken"),
					},
				}
				Expect(testClient.Create(ctx, referencedSecret)).To(Succeed())
				DeferCleanup(func() {
					Expect(client.IgnoreNotFound(testClient.Delete(ctx, referencedSecret))).To(Succeed())
				})

				referencedConfigMap = &corev1.ConfigMap{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "ref-config-",
						Namespace:    gardenNamespace.Name,
						Labels: map[string]string{
							testID:                      testRunID,
							v1beta1constants.GardenRole: v1beta1constants.GardenRoleResourceReference,
						},
					},
					Data: map[string]string{
						"endpoint": "https://example.com",
					},
				}
				Expect(testClient.Create(ctx, referencedConfigMap)).To(Succeed())
				DeferCleanup(func() {
					Expect(client.IgnoreNotFound(testClient.Delete(ctx, referencedConfigMap))).To(Succeed())
				})

				controllerDeployment.Helm.Values = &apiextensionsv1.JSON{
					Raw: []byte(`{"auth":{"token":"{{ .resources.creds.data.token }}"},"endpoint":"{{ .resources.cfg.data.endpoint }}"}`),
				}
				controllerDeployment.Resources = []gardencorev1.NamedResourceReference{
					{
						Name: "creds",
						ResourceRef: autoscalingv1.CrossVersionObjectReference{
							APIVersion: "v1",
							Kind:       "Secret",
							Name:       referencedSecret.Name,
						},
					},
					{
						Name: "cfg",
						ResourceRef: autoscalingv1.CrossVersionObjectReference{
							APIVersion: "v1",
							Kind:       "ConfigMap",
							Name:       referencedConfigMap.Name,
						},
					},
				}
			})

			It("should resolve resource references and substitute the templates in the chart values", func() {
				By("Ensure references were resolved and substituted")
				values := make(map[string]any)
				Eventually(func(g Gomega) {
					managedResource := &resourcesv1alpha1.ManagedResource{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: "garden", Name: controllerInstallation.Name}, managedResource)).To(Succeed())

					secret := &corev1.Secret{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: managedResource.Namespace, Name: managedResource.Spec.SecretRefs[0].Name}, secret)).To(Succeed())

					configMap := &corev1.ConfigMap{}
					g.Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_config.yaml"], configMap)).To(Succeed())
					g.Expect(yaml.Unmarshal([]byte(configMap.Data["values"]), &values)).To(Succeed())

					g.Expect(values).To(HaveKeyWithValue("auth", HaveKeyWithValue("token", "s3cret-t0ken")))
					g.Expect(values).To(HaveKeyWithValue("endpoint", "https://example.com"))
				}).Should(Succeed())

				By("Ensure conditions are maintained correctly")
				Eventually(func(g Gomega) []gardencorev1beta1.Condition {
					g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
					return controllerInstallation.Status.Conditions
				}).Should(
					ContainCondition(OfType(gardencorev1beta1.ControllerInstallationValid), WithStatus(gardencorev1beta1.ConditionTrue), WithReason("RegistrationValid")),
				)
			})

			It("should fail reconciliation when a referenced resource does not exist", func() {
				By("Delete referenced Secret to make resolution fail")
				Expect(testClient.Delete(ctx, referencedSecret)).To(Succeed())

				By("Retrigger reconciliation")
				Eventually(func() error {
					patch := client.MergeFrom(controllerInstallation.DeepCopy())
					controllerInstallation.Spec.DeploymentRef.ResourceVersion = "reconcile-again"
					return testClient.Patch(ctx, controllerInstallation, patch)
				}).Should(Succeed())

				By("Ensure Valid condition reports invalid resource references")
				Eventually(func(g Gomega) []gardencorev1beta1.Condition {
					g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
					return controllerInstallation.Status.Conditions
				}).Should(
					ContainCondition(OfType(gardencorev1beta1.ControllerInstallationValid), WithStatus(gardencorev1beta1.ConditionFalse), WithReason("RenderingHelmValuesFailed")),
				)
			})

			It("should fail reconciliation when a referenced resource is missing the resource-reference label", func() {
				By("Remove the resource-reference label from the referenced Secret")
				delete(referencedSecret.Labels, v1beta1constants.GardenRole)
				Expect(testClient.Update(ctx, referencedSecret)).To(Succeed())

				By("Retrigger reconciliation")
				Eventually(func() error {
					patch := client.MergeFrom(controllerInstallation.DeepCopy())
					controllerInstallation.Spec.DeploymentRef.ResourceVersion = "reconcile-again"
					return testClient.Patch(ctx, controllerInstallation, patch)
				}).Should(Succeed())

				By("Ensure Valid condition reports invalid resource references")
				Eventually(func(g Gomega) []gardencorev1beta1.Condition {
					g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
					return controllerInstallation.Status.Conditions
				}).Should(
					ContainCondition(OfType(gardencorev1beta1.ControllerInstallationValid), WithStatus(gardencorev1beta1.ConditionFalse), WithReason("RenderingHelmValuesFailed")),
				)
			})

			It("should fail reconciliation when the Helm values template references a non-existent data key", func() {
				By("Update ControllerDeployment values to reference a non-existent data key")
				Eventually(func() error {
					patch := client.MergeFrom(controllerDeployment.DeepCopy())
					controllerDeployment.Helm.Values = &apiextensionsv1.JSON{
						Raw: []byte(`{"auth":{"token":"{{ .resources.creds.data.missing }}"}}`),
					}
					return testClient.Patch(ctx, controllerDeployment, patch)
				}).Should(Succeed())

				By("Retrigger reconciliation")
				Eventually(func() error {
					patch := client.MergeFrom(controllerInstallation.DeepCopy())
					controllerInstallation.Spec.DeploymentRef.ResourceVersion = "reconcile-again"
					return testClient.Patch(ctx, controllerInstallation, patch)
				}).Should(Succeed())

				By("Ensure Valid condition reports invalid resource references")
				Eventually(func(g Gomega) []gardencorev1beta1.Condition {
					g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
					return controllerInstallation.Status.Conditions
				}).Should(
					ContainCondition(OfType(gardencorev1beta1.ControllerInstallationValid), WithStatus(gardencorev1beta1.ConditionFalse), WithReason("RenderingHelmValuesFailed")),
				)
			})
		})

		When("reconciler is configured for a self-hosted shoot with `ShootRef`-based `ControllerInstallation`", func() {
			var (
				selfHostedShoot                *gardencorev1beta1.Shoot
				selfHostedControllerDeployment *gardencorev1.ControllerDeployment
				selfHostedControllerInstall    *gardencorev1beta1.ControllerInstallation
				selfHostedShootName            = "my-shoot"
				r                              *controllerinstallation.Reconciler
			)

			BeforeEach(func() {
				selfHostedShoot = &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{
						Name:      selfHostedShootName,
						Namespace: gardenNamespace.Name,
					},
					Spec: gardencorev1beta1.ShootSpec{
						CloudProfileName: new("test-cloudprofile"),
						Region:           "foo-region",
						Provider: gardencorev1beta1.Provider{
							Type: "foo-provider",
							Workers: []gardencorev1beta1.Worker{
								{
									Name:    "control-plane",
									Minimum: 1,
									Maximum: 1,
									Machine: gardencorev1beta1.Machine{
										Type:  "large",
										Image: &gardencorev1beta1.ShootMachineImage{Name: "gardenlinux", Version: new("1.0.0")},
									},
									Zones:        []string{"zone-a"},
									ControlPlane: &gardencorev1beta1.WorkerControlPlane{},
								},
								{
									Name:    "worker",
									Minimum: 1,
									Maximum: 1,
									Machine: gardencorev1beta1.Machine{
										Type:  "large",
										Image: &gardencorev1beta1.ShootMachineImage{Name: "gardenlinux", Version: new("1.0.0")},
									},
									Zones: []string{"zone-a"},
								},
							},
						},
						Kubernetes: gardencorev1beta1.Kubernetes{Version: "1.31.1"},
						Networking: &gardencorev1beta1.Networking{Type: new("foo-networking")},
					},
				}
				Expect(testClient.Create(ctx, selfHostedShoot)).To(Succeed())
				DeferCleanup(func() {
					Expect(client.IgnoreNotFound(testClient.Delete(ctx, selfHostedShoot))).To(Succeed())
				})

				selfHostedControllerDeployment = &gardencorev1.ControllerDeployment{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "deploy-sh-",
					},
					Helm: &gardencorev1.HelmControllerDeployment{
						RawChart: chartWithGardenKubeconfig,
					},
					InjectGardenKubeconfig: new(true),
				}
				Expect(testClient.Create(ctx, selfHostedControllerDeployment)).To(Succeed())
				DeferCleanup(func() {
					Expect(client.IgnoreNotFound(testClient.Delete(ctx, selfHostedControllerDeployment))).To(Succeed())
				})

				selfHostedControllerInstall = &gardencorev1beta1.ControllerInstallation{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "install-sh-",
					},
				}

				r = &controllerinstallation.Reconciler{
					GardenClient:          testClient,
					GardenConfig:          restConfig,
					SeedClientSet:         testClientSet,
					HelmRegistry:          fakeRegistry,
					Clock:                 clock.RealClock{},
					Config:                gardenletconfigv1alpha1.GardenletConfiguration{Controllers: &gardenletconfigv1alpha1.GardenletControllerConfiguration{ControllerInstallation: &gardenletconfigv1alpha1.ControllerInstallationControllerConfiguration{ConcurrentSyncs: new(int32(5))}}},
					Identity:              identity,
					GardenClusterIdentity: gardenClusterIdentity,
					GardenNamespace:       "garden",
					SelfHostedShootMeta: &types.NamespacedName{
						Name:      selfHostedShootName,
						Namespace: gardenNamespace.Name,
					},
				}
			})

			JustBeforeEach(func() {
				selfHostedControllerInstall.Spec.ShootRef = &corev1.ObjectReference{Name: selfHostedShootName, Namespace: gardenNamespace.Name}
				selfHostedControllerInstall.Spec.RegistrationRef = corev1.ObjectReference{Name: controllerRegistration.Name}
				selfHostedControllerInstall.Spec.DeploymentRef = &corev1.ObjectReference{Name: selfHostedControllerDeployment.Name}
				Expect(testClient.Create(ctx, selfHostedControllerInstall)).To(Succeed())
				log.Info("Created self-hosted ControllerInstallation with ShootRef", "controllerInstallation", client.ObjectKeyFromObject(selfHostedControllerInstall))

				DeferCleanup(func() {
					By("Remove finalizer from self-hosted ControllerInstallation to allow deletion")
					patch := client.MergeFrom(selfHostedControllerInstall.DeepCopy())
					selfHostedControllerInstall.Finalizers = nil
					Expect(client.IgnoreNotFound(testClient.Patch(ctx, selfHostedControllerInstall, patch))).To(Succeed())

					By("Delete self-hosted ControllerInstallation")
					Expect(client.IgnoreNotFound(testClient.Delete(ctx, selfHostedControllerInstall))).To(Succeed())
				})
			})

			It("should deploy with correct namespace, ManagedResource name, Helm values, and garden access secret", func() {
				By("Reconcile the self-hosted ControllerInstallation")
				_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: selfHostedControllerInstall.Name}})
				Expect(err).NotTo(HaveOccurred())

				extensionNamespace := "extension-" + controllerRegistration.Name

				By("Ensure namespace uses the registration name")
				namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: extensionNamespace}}
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(namespace), namespace)).To(Succeed())
				Expect(namespace.Labels).To(And(
					HaveKeyWithValue("gardener.cloud/role", "extension"),
					HaveKeyWithValue("controllerregistration.core.gardener.cloud/name", controllerRegistration.Name),
					HaveKeyWithValue("high-availability-config.resources.gardener.cloud/consider", "true"),
				))
				Expect(namespace.Annotations).To(HaveKeyWithValue("high-availability-config.resources.gardener.cloud/zones", "zone-a"))

				By("Ensure garden access secret has self-hosted shoot SA name and namespace annotation")
				secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "garden-access-extension", Namespace: extensionNamespace}}
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
				Expect(secret.Annotations).To(And(
					HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", v1beta1constants.ExtensionShootServiceAccountPrefix+selfHostedShootName+"--"+selfHostedControllerInstall.Name),
					HaveKeyWithValue("serviceaccount.resources.gardener.cloud/namespace", gardenNamespace.Name),
				))

				By("Ensure ManagedResource uses the registration name")
				managedResource := &resourcesv1alpha1.ManagedResource{ObjectMeta: metav1.ObjectMeta{Name: controllerRegistration.Name, Namespace: "garden"}}
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(Succeed())

				By("Ensure chart was deployed with correct Helm values")
				mrSecret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: managedResource.Spec.SecretRefs[0].Name, Namespace: managedResource.Namespace}}
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(mrSecret), mrSecret)).To(Succeed())

				values := make(map[string]any)
				configMap := &corev1.ConfigMap{}
				Expect(runtime.DecodeInto(newCodec(), mrSecret.Data["test_templates_config.yaml"], configMap)).To(Succeed())
				Expect(yaml.Unmarshal([]byte(configMap.Data["values"]), &values)).To(Succeed())

				gardenerValues := values["gardener"].(map[string]any)
				Expect(gardenerValues).To(HaveKeyWithValue("version", "1.2.3"))
				Expect(gardenerValues).NotTo(HaveKey("seed"))
				Expect(gardenerValues).To(HaveKey("shoot"))
				clusterTypes, ok := gardenerValues["clusterTypes"].(map[string]any)
				Expect(ok).To(BeTrue())
				Expect(clusterTypes).To(HaveKeyWithValue("selfHostedShootCluster", true))

				By("Ensure deployment has SHOOT_NAME and SHOOT_NAMESPACE env vars but no SEED_NAME")
				deployment := &appsv1.Deployment{}
				Expect(runtime.DecodeInto(newCodec(), mrSecret.Data["test_templates_deployment.yaml"], deployment)).To(Succeed())
				Expect(deployment.Spec.Template.Spec.Containers[0].Env).To(HaveExactElements(
					corev1.EnvVar{Name: "GARDEN_KUBECONFIG", Value: "/var/run/secrets/gardener.cloud/garden/generic-kubeconfig/kubeconfig"},
					corev1.EnvVar{Name: "SHOOT_NAME", Value: selfHostedShootName},
					corev1.EnvVar{Name: "SHOOT_NAMESPACE", Value: gardenNamespace.Name},
				))

				By("Ensure conditions are maintained correctly")
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(selfHostedControllerInstall), selfHostedControllerInstall)).To(Succeed())
				Expect(selfHostedControllerInstall.Status.Conditions).To(And(
					ContainCondition(OfType(gardencorev1beta1.ControllerInstallationValid), WithStatus(gardencorev1beta1.ConditionTrue), WithReason("RegistrationValid")),
					ContainCondition(OfType(gardencorev1beta1.ControllerInstallationInstalled), WithStatus(gardencorev1beta1.ConditionFalse), WithReason("InstallationPending")),
				))
			})

			It("should properly clean up on deletion", func() {
				By("Reconcile the self-hosted ControllerInstallation")
				_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: selfHostedControllerInstall.Name}})
				Expect(err).NotTo(HaveOccurred())

				extensionNamespace := "extension-" + controllerRegistration.Name

				By("Ensure resources were created")
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: extensionNamespace}}), &corev1.Namespace{})).To(Succeed())
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(&resourcesv1alpha1.ManagedResource{ObjectMeta: metav1.ObjectMeta{Name: controllerRegistration.Name, Namespace: "garden"}}), &resourcesv1alpha1.ManagedResource{})).To(Succeed())

				By("Create ServiceAccount for garden access secret")
				gardenClusterServiceAccount := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
					Name:      v1beta1constants.ExtensionShootServiceAccountPrefix + selfHostedShootName + "--" + selfHostedControllerInstall.Name,
					Namespace: gardenNamespace.Name,
				}}
				Expect(testClient.Create(ctx, gardenClusterServiceAccount)).To(Succeed())

				By("Delete the self-hosted ControllerInstallation")
				Expect(testClient.Delete(ctx, selfHostedControllerInstall)).To(Succeed())

				By("Reconcile the deletion")
				Eventually(func(g Gomega) {
					result, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: selfHostedControllerInstall.Name}})
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(result).To(Equal(reconcile.Result{}))
				}).Should(Succeed())

				By("Verify controller artefacts were removed")
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: extensionNamespace}}), &corev1.Namespace{})).To(BeNotFoundError())
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(&resourcesv1alpha1.ManagedResource{ObjectMeta: metav1.ObjectMeta{Name: controllerRegistration.Name, Namespace: "garden"}}), &resourcesv1alpha1.ManagedResource{})).To(BeNotFoundError())
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(gardenClusterServiceAccount), gardenClusterServiceAccount)).To(BeNotFoundError())
			})
		})

		When("reconciler is configured for a self-hosted shoot", func() {
			var (
				projectNamespace               *corev1.Namespace
				selfHostedShoot                *gardencorev1beta1.Shoot
				selfHostedControllerDeployment *gardencorev1.ControllerDeployment
				selfHostedControllerInstall    *gardencorev1beta1.ControllerInstallation
			)

			BeforeEach(func() {
				projectNamespace = &corev1.Namespace{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "garden-",
					},
				}
				Expect(testClient.Create(ctx, projectNamespace)).To(Succeed())
				DeferCleanup(func() {
					Expect(client.IgnoreNotFound(testClient.Delete(ctx, projectNamespace))).To(Succeed())
				})

				selfHostedShoot = &gardencorev1beta1.Shoot{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "my-shoot",
						Namespace: projectNamespace.Name,
					},
					Spec: gardencorev1beta1.ShootSpec{
						CloudProfileName: new("test-cloudprofile"),
						Region:           "foo-region",
						Provider:         gardencorev1beta1.Provider{Type: "foo-provider"},
						Kubernetes:       gardencorev1beta1.Kubernetes{Version: "1.31.1"},
					},
				}
				Expect(testClient.Create(ctx, selfHostedShoot)).To(Succeed())
				DeferCleanup(func() {
					Expect(client.IgnoreNotFound(testClient.Delete(ctx, selfHostedShoot))).To(Succeed())
				})

				selfHostedControllerDeployment = &gardencorev1.ControllerDeployment{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "deploy-sh-",
						// Intentionally no testID label so the test manager does not watch this object.
					},
					Helm: &gardencorev1.HelmControllerDeployment{
						RawChart: chartWithGardenKubeconfig,
					},
					InjectGardenKubeconfig: new(true),
				}
				Expect(testClient.Create(ctx, selfHostedControllerDeployment)).To(Succeed())
				DeferCleanup(func() {
					Expect(client.IgnoreNotFound(testClient.Delete(ctx, selfHostedControllerDeployment))).To(Succeed())
				})

				selfHostedControllerInstall = &gardencorev1beta1.ControllerInstallation{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "install-sh-",
						// Intentionally no testID label so the test manager does not watch this object.
					},
				}
			})

			JustBeforeEach(func() {
				selfHostedControllerInstall.Spec.SeedRef = &corev1.ObjectReference{Name: seed.Name}
				selfHostedControllerInstall.Spec.RegistrationRef = corev1.ObjectReference{Name: controllerRegistration.Name}
				selfHostedControllerInstall.Spec.DeploymentRef = &corev1.ObjectReference{Name: selfHostedControllerDeployment.Name}
				Expect(testClient.Create(ctx, selfHostedControllerInstall)).To(Succeed())
				log.Info("Created self-hosted ControllerInstallation", "controllerInstallation", client.ObjectKeyFromObject(selfHostedControllerInstall))

				DeferCleanup(func() {
					By("Remove finalizer from self-hosted ControllerInstallation to allow deletion")
					patch := client.MergeFrom(selfHostedControllerInstall.DeepCopy())
					selfHostedControllerInstall.Finalizers = nil
					Expect(client.IgnoreNotFound(testClient.Patch(ctx, selfHostedControllerInstall, patch))).To(Succeed())

					By("Delete self-hosted ControllerInstallation")
					Expect(client.IgnoreNotFound(testClient.Delete(ctx, selfHostedControllerInstall))).To(Succeed())
				})
			})

			It("should create the garden access secret with the self-hosted shoot SA name and namespace annotation", func() {
				r := &controllerinstallation.Reconciler{
					GardenClient:          testClient,
					GardenConfig:          restConfig,
					SeedClientSet:         testClientSet,
					HelmRegistry:          fakeRegistry,
					Clock:                 clock.RealClock{},
					Config:                gardenletconfigv1alpha1.GardenletConfiguration{Controllers: &gardenletconfigv1alpha1.GardenletControllerConfiguration{ControllerInstallation: &gardenletconfigv1alpha1.ControllerInstallationControllerConfiguration{ConcurrentSyncs: new(int32(5))}}},
					Identity:              identity,
					GardenClusterIdentity: gardenClusterIdentity,
					GardenNamespace:       v1beta1constants.GardenNamespace,
					SelfHostedShootMeta: &types.NamespacedName{
						Name:      "my-shoot",
						Namespace: projectNamespace.Name,
					},
				}

				By("Reconcile the self-hosted ControllerInstallation")
				_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: selfHostedControllerInstall.Name}})
				Expect(err).NotTo(HaveOccurred())

				By("Ensure garden access secret has self-hosted shoot SA name and namespace annotation")
				secret := &corev1.Secret{}
				extensionNamespace := "extension-" + selfHostedControllerInstall.Name
				Expect(testClient.Get(ctx, client.ObjectKey{Namespace: extensionNamespace, Name: "garden-access-extension"}, secret)).To(Succeed())
				Expect(secret.Annotations).To(And(
					HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", v1beta1constants.ExtensionShootServiceAccountPrefix+"my-shoot--"+selfHostedControllerInstall.Name),
					HaveKeyWithValue("serviceaccount.resources.gardener.cloud/namespace", projectNamespace.Name),
				))

				By("Ensure custom permission garden access secret was not mutated")
				managedResource := &resourcesv1alpha1.ManagedResource{ObjectMeta: metav1.ObjectMeta{Name: selfHostedControllerInstall.Name, Namespace: "garden"}}
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(Succeed())
				managedResourceSecret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: managedResource.Spec.SecretRefs[0].Name, Namespace: managedResource.Namespace}}
				Expect(testClient.Get(ctx, client.ObjectKeyFromObject(managedResourceSecret), managedResourceSecret)).To(Succeed())
				customPermissionSecret := &corev1.Secret{}
				Expect(runtime.DecodeInto(newCodec(), managedResourceSecret.Data["test_templates_custom-permission-garden-access.yaml"], customPermissionSecret)).To(Succeed())
				Expect(customPermissionSecret.Annotations).To(And(
					HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", "my-component"),
					HaveKeyWithValue("serviceaccount.resources.gardener.cloud/labels", `{"foo":"bar"}`),
				))
			})
		})

		It("should properly clean up on ControllerInstallation deletion", func() {
			var (
				namespace       = &corev1.Namespace{}
				managedResource = &resourcesv1alpha1.ManagedResource{}
				secret          = &corev1.Secret{}
			)

			Eventually(func(g Gomega) {
				g.Expect(testClient.Get(ctx, client.ObjectKey{Name: "extension-" + controllerInstallation.Name}, namespace)).To(Succeed())
				g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: "garden", Name: controllerInstallation.Name}, managedResource)).To(Succeed())
				g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: managedResource.Namespace, Name: managedResource.Spec.SecretRefs[0].Name}, secret)).To(Succeed())
			}).Should(Succeed())

			By("Create ServiceAccount for garden access secret")
			// This ServiceAccount is typically created by the token-requestor controller which does not run in this
			// integration test, so let's fake it here.
			gardenClusterServiceAccount := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
				Name:      "extension-" + controllerInstallation.Name,
				Namespace: seedNamespace.Name,
			}}
			Expect(testClient.Create(ctx, gardenClusterServiceAccount)).To(Succeed())

			By("Delete ControllerInstallation")
			Expect(testClient.Delete(ctx, controllerInstallation)).To(Succeed())

			By("Wait for ControllerInstallation to be gone")
			Eventually(func() error {
				return testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)
			}).Should(BeNotFoundError())

			By("Verify controller artefacts were removed")
			Expect(testClient.Get(ctx, client.ObjectKeyFromObject(namespace), namespace)).To(BeNotFoundError())
			Expect(testClient.Get(ctx, client.ObjectKeyFromObject(managedResource), managedResource)).To(BeNotFoundError())
			Expect(testClient.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(BeNotFoundError())
			Expect(testClient.Get(ctx, client.ObjectKeyFromObject(gardenClusterServiceAccount), gardenClusterServiceAccount)).To(BeNotFoundError())
		})

		It("should not overwrite the Installed condition when it is not 'Unknown'", func() {
			By("Wait for condition to be maintained initially")
			Eventually(func(g Gomega) []gardencorev1beta1.Condition {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
				return controllerInstallation.Status.Conditions
			}).Should(ContainCondition(OfType(gardencorev1beta1.ControllerInstallationInstalled), WithStatus(gardencorev1beta1.ConditionFalse), WithReason("InstallationPending")))

			By("Overwrite condition with status 'True'")
			patch := client.StrategicMergeFrom(controllerInstallation.DeepCopy())
			controllerInstallation.Status.Conditions = helper.MergeConditions(controllerInstallation.Status.Conditions, gardencorev1beta1.Condition{Type: gardencorev1beta1.ControllerInstallationInstalled, Status: gardencorev1beta1.ConditionTrue})
			Expect(testClient.Status().Patch(ctx, controllerInstallation, patch)).To(Succeed())

			By("Ensure condition is not overwritten")
			Consistently(func(g Gomega) []gardencorev1beta1.Condition {
				g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation)).To(Succeed())
				return controllerInstallation.Status.Conditions
			}).Should(ContainCondition(OfType(gardencorev1beta1.ControllerInstallationInstalled), WithStatus(gardencorev1beta1.ConditionTrue)))
		})

		When("seed is garden at the same time", func() {
			BeforeEach(func() {
				garden := &operatorv1alpha1.Garden{
					ObjectMeta: metav1.ObjectMeta{GenerateName: "garden-"},
					Spec: operatorv1alpha1.GardenSpec{
						RuntimeCluster: operatorv1alpha1.RuntimeCluster{
							Networking: operatorv1alpha1.RuntimeNetworking{
								Pods:     []string{"10.1.0.0/16"},
								Services: []string{"10.2.0.0/16"},
							},
							Ingress: operatorv1alpha1.Ingress{
								Domains: []operatorv1alpha1.DNSDomain{{Name: "ingress.dev.seed.example.com"}},
							},
						},
						VirtualCluster: operatorv1alpha1.VirtualCluster{
							DNS: operatorv1alpha1.DNS{
								Domains: []operatorv1alpha1.DNSDomain{{Name: "virtual-garden.local.gardener.cloud"}},
							},
							Gardener: operatorv1alpha1.Gardener{
								ClusterIdentity: "test",
							},
							Kubernetes: operatorv1alpha1.Kubernetes{
								Version: "1.31.1",
							},
							Maintenance: operatorv1alpha1.Maintenance{
								TimeWindow: gardencorev1beta1.MaintenanceTimeWindow{
									Begin: "220000+0100",
									End:   "230000+0100",
								},
							},
							Networking: operatorv1alpha1.Networking{
								Services: []string{"100.64.0.0/13"},
							},
						},
					},
				}
				Expect(testClient.Create(ctx, garden)).To(Succeed())
				DeferCleanup(func() { Expect(testClient.Delete(ctx, garden)).To(Succeed()) })
			})

			It("should properly label the namespace with the network policy label", func() {
				By("Ensure namespace was created and labeled correctly")
				Eventually(func(g Gomega) {
					namespace := &corev1.Namespace{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Name: "extension-" + controllerInstallation.Name}, namespace)).To(Succeed())
					g.Expect(namespace.Labels).To(HaveKeyWithValue("networking.gardener.cloud/access-target-apiserver", "allowed"))
				}).Should(Succeed())
			})

			It("should set gardener.garden.runtimeCluster.enabled=true in Helm values", func() {
				By("Ensure chart was deployed with runtimeCluster enabled")
				Eventually(func(g Gomega) {
					managedResource := &resourcesv1alpha1.ManagedResource{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: "garden", Name: controllerInstallation.Name}, managedResource)).To(Succeed())

					secret := &corev1.Secret{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: managedResource.Namespace, Name: managedResource.Spec.SecretRefs[0].Name}, secret)).To(Succeed())

					configMap := &corev1.ConfigMap{}
					g.Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_config.yaml"], configMap)).To(Succeed())

					values := make(map[string]any)
					g.Expect(yaml.Unmarshal([]byte(configMap.Data["values"]), &values)).To(Succeed())

					gardenerValues, ok := values["gardener"].(map[string]any)
					g.Expect(ok).To(BeTrue())
					clusterTypes, ok := gardenerValues["clusterTypes"].(map[string]any)
					g.Expect(ok).To(BeTrue())
					g.Expect(clusterTypes).To(HaveKeyWithValue("gardenRuntimeCluster", true))
				}).Should(Succeed())
			})
		})

		Context("when seed is a shoot cluster at the same time", func() {
			BeforeEach(func() {
				shootInfoConfigMap := &corev1.ConfigMap{
					ObjectMeta: metav1.ObjectMeta{
						Name:      v1beta1constants.ConfigMapNameShootInfo,
						Namespace: metav1.NamespaceSystem,
					},
				}
				Expect(testClient.Create(ctx, shootInfoConfigMap)).To(Succeed())
				DeferCleanup(func() { Expect(testClient.Delete(ctx, shootInfoConfigMap)).To(Succeed()) })
			})

			It("should set shootCluster=true in Helm values", func() {
				By("Ensure chart was deployed with shootCluster enabled")
				Eventually(func(g Gomega) {
					managedResource := &resourcesv1alpha1.ManagedResource{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: "garden", Name: controllerInstallation.Name}, managedResource)).To(Succeed())

					secret := &corev1.Secret{}
					g.Expect(testClient.Get(ctx, client.ObjectKey{Namespace: managedResource.Namespace, Name: managedResource.Spec.SecretRefs[0].Name}, secret)).To(Succeed())

					configMap := &corev1.ConfigMap{}
					g.Expect(runtime.DecodeInto(newCodec(), secret.Data["test_templates_config.yaml"], configMap)).To(Succeed())

					values := make(map[string]any)
					g.Expect(yaml.Unmarshal([]byte(configMap.Data["values"]), &values)).To(Succeed())

					gardenerValues, ok := values["gardener"].(map[string]any)
					g.Expect(ok).To(BeTrue())
					clusterTypes, ok := gardenerValues["clusterTypes"].(map[string]any)
					g.Expect(ok).To(BeTrue())
					g.Expect(clusterTypes).To(HaveKeyWithValue("shootCluster", true))
				}).Should(Succeed())
			})
		})
	})
})

func newCodec() runtime.Codec {
	var groupVersions []schema.GroupVersion
	for k := range kubernetes.SeedScheme.AllKnownTypes() {
		groupVersions = append(groupVersions, k.GroupVersion())
	}
	return kubernetes.SeedCodec.CodecForVersions(kubernetes.SeedSerializer, kubernetes.SeedSerializer, schema.GroupVersions(groupVersions), schema.GroupVersions(groupVersions))
}
