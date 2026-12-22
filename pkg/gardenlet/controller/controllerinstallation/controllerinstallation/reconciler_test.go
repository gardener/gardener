// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package controllerinstallation_test

import (
	"context"
	"fmt"
	"math"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	. "github.com/gardener/gardener/pkg/gardenlet/controller/controllerinstallation/controllerinstallation"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Reconciler", func() {
	var (
		reconciler *Reconciler
	)

	BeforeEach(func() {
		reconciler = &Reconciler{}
	})

	Describe("#MutateSpecForSelfHostedShootExtensions", func() {
		var (
			pod         *corev1.Pod
			deployment  *appsv1.Deployment
			statefulSet *appsv1.StatefulSet
			daemonSet   *appsv1.DaemonSet
			job         *batchv1.Job
			cronJob     *batchv1.CronJob
		)

		BeforeEach(func() {
			podSpec := corev1.PodSpec{
				InitContainers: []corev1.Container{{}},
				Containers:     []corev1.Container{{}},
			}

			pod = &corev1.Pod{Spec: podSpec}
			deployment = &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: podSpec}}}
			statefulSet = &appsv1.StatefulSet{Spec: appsv1.StatefulSetSpec{Template: corev1.PodTemplateSpec{Spec: podSpec}}}
			daemonSet = &appsv1.DaemonSet{Spec: appsv1.DaemonSetSpec{Template: corev1.PodTemplateSpec{Spec: podSpec}}}
			job = &batchv1.Job{Spec: batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: podSpec}}}
			cronJob = &batchv1.CronJob{Spec: batchv1.CronJobSpec{JobTemplate: batchv1.JobTemplateSpec{Spec: batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: podSpec}}}}}
		})

		It("should not change objects if not responsible for self-hosted shoots", func() {
			p := pod.DeepCopy()
			Expect(reconciler.MutateSpecForSelfHostedShootExtensions(p)).To(Succeed())
			Expect(p).To(Equal(pod))

			d := deployment.DeepCopy()
			Expect(reconciler.MutateSpecForSelfHostedShootExtensions(d)).To(Succeed())
			Expect(d).To(Equal(deployment))

			s := statefulSet.DeepCopy()
			Expect(reconciler.MutateSpecForSelfHostedShootExtensions(s)).To(Succeed())
			Expect(s).To(Equal(statefulSet))

			ds := daemonSet.DeepCopy()
			Expect(reconciler.MutateSpecForSelfHostedShootExtensions(ds)).To(Succeed())
			Expect(ds).To(Equal(daemonSet))

			j := job.DeepCopy()
			Expect(reconciler.MutateSpecForSelfHostedShootExtensions(j)).To(Succeed())
			Expect(j).To(Equal(job))

			c := cronJob.DeepCopy()
			Expect(reconciler.MutateSpecForSelfHostedShootExtensions(c)).To(Succeed())
			Expect(c).To(Equal(cronJob))
		})

		When("responsible for self-hosted shoots", func() {
			var (
				checkPodSpec = func(podSpec *corev1.PodSpec, bootstrapControlPlaneNode bool) {
					GinkgoHelper()

					if bootstrapControlPlaneNode {
						Expect(podSpec.HostNetwork).To(BeTrue())

						for _, container := range podSpec.InitContainers {
							Expect(container.Env).To(ContainElement(corev1.EnvVar{Name: "KUBERNETES_SERVICE_HOST", Value: "localhost"}), fmt.Sprintf("init container %s should have KUBERNETES_SERVICE_HOST env var", container.Name))
						}
						for _, container := range podSpec.Containers {
							Expect(container.Env).To(ContainElement(corev1.EnvVar{Name: "KUBERNETES_SERVICE_HOST", Value: "localhost"}), fmt.Sprintf("container %s should have KUBERNETES_SERVICE_HOST env var", container.Name))
						}

						Expect(podSpec.Tolerations).To(ContainElement(corev1.Toleration{Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule}))
						Expect(podSpec.NodeSelector).To(HaveKeyWithValue("node-role.kubernetes.io/control-plane", ""))
					} else {
						Expect(podSpec.NodeSelector).NotTo(HaveKey("node-role.kubernetes.io/control-plane"))
					}

					Expect(podSpec.Tolerations).To(ContainElement(corev1.Toleration{Key: "node-role.kubernetes.io/control-plane", Operator: corev1.TolerationOpExists}))
				}

				assert = func(bootstrapControlPlaneNode bool) {
					for _, obj := range []struct {
						object    runtime.Object
						checkFunc func()
					}{
						{pod, func() {
							checkPodSpec(&pod.Spec, bootstrapControlPlaneNode)
						}},
						{deployment, func() {
							if bootstrapControlPlaneNode {
								Expect(deployment.Spec.Replicas).To(Equal(new(int32(1))))
								Expect(deployment.Spec.Strategy.Type).To(Equal(appsv1.RecreateDeploymentStrategyType))
								Expect(deployment.Spec.Strategy.RollingUpdate).To(BeNil())
							}
							checkPodSpec(&deployment.Spec.Template.Spec, bootstrapControlPlaneNode)
						}},
						{statefulSet, func() {
							checkPodSpec(&statefulSet.Spec.Template.Spec, bootstrapControlPlaneNode)
						}},
						{daemonSet, func() {
							checkPodSpec(&daemonSet.Spec.Template.Spec, bootstrapControlPlaneNode)
						}},
						{job, func() {
							checkPodSpec(&job.Spec.Template.Spec, bootstrapControlPlaneNode)
						}},
						{cronJob, func() {
							checkPodSpec(&cronJob.Spec.JobTemplate.Spec.Template.Spec, bootstrapControlPlaneNode)
						}},
					} {
						Expect(reconciler.MutateSpecForSelfHostedShootExtensions(obj.object)).To(Succeed(), "for %T", obj.object)
						obj.checkFunc()
					}
				}
			)

			BeforeEach(func() {
				reconciler.SelfHostedShootMeta = &types.NamespacedName{Namespace: "garden-my-project", Name: "my-shoot"}
			})

			When("BootstrapControlPlaneNode is true", func() {
				BeforeEach(func() {
					reconciler.BootstrapControlPlaneNode = true
				})

				It("should mutate the objects", func() {
					assert(reconciler.BootstrapControlPlaneNode)
				})
			})

			When("BootstrapControlPlaneNode is false", func() {
				BeforeEach(func() {
					reconciler.BootstrapControlPlaneNode = false
				})

				It("should mutate the objects", func() {
					assert(reconciler.BootstrapControlPlaneNode)
				})
			})
		})
	})

	Describe("#CalculateUsablePorts", func() {
		It("should calculate usable ports range", func() {
			ports, err := reconciler.CalculateUsablePorts()
			Expect(err).To(Succeed())
			Expect(ports).To(HaveLen(5))
			allocatedPorts := map[int]struct{}{}
			for _, p := range ports {
				Expect(p).To(BeNumerically(">", 0))
				Expect(p).To(BeNumerically("<", math.MaxUint16+1))
				Expect(allocatedPorts).NotTo(HaveKey(p))
				allocatedPorts[p] = struct{}{}
			}
		})

		It("should not have any overlap between two calls", func() {
			ports, err := reconciler.CalculateUsablePorts()
			Expect(err).To(Succeed())
			allocatedPorts := map[int]struct{}{}
			for _, p := range ports {
				Expect(allocatedPorts).NotTo(HaveKey(p))
				allocatedPorts[p] = struct{}{}
			}
			ports, err = reconciler.CalculateUsablePorts()
			Expect(err).To(Succeed())
			for _, p := range ports {
				Expect(allocatedPorts).NotTo(HaveKey(p))
			}
		})
	})

	Describe("#MutateCustomPermissionGardenAccessSecret", func() {
		var (
			controllerInstallation *gardencorev1beta1.ControllerInstallation

			gardenAccessSecret = func(serviceAccountName, serviceAccountLabels string) string {
				return fmt.Sprintf(`apiVersion: v1
kind: Secret
metadata:
  name: garden-access-custom
  namespace: extension-provider-aws-abc12
  labels:
    resources.gardener.cloud/purpose: token-requestor
    resources.gardener.cloud/class: garden
  annotations:
    serviceaccount.resources.gardener.cloud/name: %s
    serviceaccount.resources.gardener.cloud/labels: '%s'
`, serviceAccountName, serviceAccountLabels)
			}

			annotationsInSecretData = func(secretData map[string][]byte) map[string]string {
				GinkgoHelper()

				objects, err := gardenerutils.ObjectsInSecretData(secretData)
				Expect(err).NotTo(HaveOccurred())
				Expect(objects).To(HaveLen(1))
				return objects[0].(client.Object).GetAnnotations()
			}

			mutate = func(secretData map[string][]byte) error {
				return gardenerutils.MutateObjectsInSecretData(
					secretData,
					"extension-provider-aws-abc12",
					[]string{corev1.GroupName},
					reconciler.MutateCustomPermissionGardenAccessSecret(controllerInstallation),
				)
			}
		)

		BeforeEach(func() {
			reconciler = &Reconciler{}
			controllerInstallation = &gardencorev1beta1.ControllerInstallation{
				ObjectMeta: metav1.ObjectMeta{Name: "provider-aws-abc12"},
				Spec:       gardencorev1beta1.ControllerInstallationSpec{RegistrationRef: corev1.ObjectReference{Name: "provider-aws"}},
			}
		})

		It("should suffix the ServiceAccount name and add the ControllerRegistration label", func() {
			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("my-custom-component", `{"foo":"bar"}`))}

			Expect(mutate(secretData)).To(Succeed())
			Expect(annotationsInSecretData(secretData)).To(And(
				HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", "my-custom-component--extension-provider-aws-abc12"),
				HaveKeyWithValue("serviceaccount.resources.gardener.cloud/labels", `{"controllerregistration.core.gardener.cloud/name":"provider-aws","foo":"bar"}`),
			))
		})

		It("should add the ControllerRegistration label when no labels are configured", func() {
			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("my-custom-component", ""))}

			Expect(mutate(secretData)).To(Succeed())
			Expect(annotationsInSecretData(secretData)).To(HaveKeyWithValue("serviceaccount.resources.gardener.cloud/labels", `{"controllerregistration.core.gardener.cloud/name":"provider-aws"}`))
		})

		It("should overwrite a configured ControllerRegistration label", func() {
			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("my-custom-component", `{"controllerregistration.core.gardener.cloud/name":"provider-azure"}`))}

			Expect(mutate(secretData)).To(Succeed())
			Expect(annotationsInSecretData(secretData)).To(HaveKeyWithValue("serviceaccount.resources.gardener.cloud/labels", `{"controllerregistration.core.gardener.cloud/name":"provider-aws"}`))
		})

		It("should not touch a garden access secret whose ServiceAccount name is prefixed with extension-", func() {
			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("extension-provider-aws-abc12", `{"foo":"bar"}`))}

			Expect(mutate(secretData)).To(Succeed())
			Expect(annotationsInSecretData(secretData)).To(And(
				HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", "extension-provider-aws-abc12"),
				HaveKeyWithValue("serviceaccount.resources.gardener.cloud/labels", `{"foo":"bar"}`),
			))
		})

		It("should be idempotent for a ServiceAccount name already suffixed with the ControllerInstallation name", func() {
			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("my-custom-component--extension-provider-aws-abc12", `{"foo":"bar"}`))}

			Expect(mutate(secretData)).To(Succeed())
			Expect(annotationsInSecretData(secretData)).To(HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", "my-custom-component--extension-provider-aws-abc12"))
		})

		It("should suffix a ServiceAccount name already suffixed with another ControllerInstallation name", func() {
			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("my-custom-component--extension-provider-azure-def34", `{"foo":"bar"}`))}

			Expect(mutate(secretData)).To(Succeed())
			Expect(annotationsInSecretData(secretData)).To(HaveKeyWithValue("serviceaccount.resources.gardener.cloud/name", "my-custom-component--extension-provider-azure-def34--extension-provider-aws-abc12"))
		})

		It("should fail when the configured labels cannot be parsed", func() {
			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("my-custom-component", `{"foo":"bar}`))}

			Expect(mutate(secretData)).To(MatchError(ContainSubstring("failed unmarshalling ServiceAccount labels")))
		})
	})

	Describe("#DeleteStaleCustomPermissionGardenServiceAccounts", func() {
		var (
			ctx          = context.Background()
			gardenClient client.Client

			controllerInstallation *gardencorev1beta1.ControllerInstallation
			seed                   *gardencorev1beta1.Seed

			gardenAccessSecret = func(serviceAccountName, serviceAccountNamespace string) string {
				return fmt.Sprintf(`apiVersion: v1
kind: Secret
metadata:
  name: garden-access-custom
  namespace: extension-provider-aws-abc12
  labels:
    resources.gardener.cloud/purpose: token-requestor
    resources.gardener.cloud/class: garden
  annotations:
    serviceaccount.resources.gardener.cloud/name: %s
    serviceaccount.resources.gardener.cloud/namespace: %s
`, serviceAccountName, serviceAccountNamespace)
			}
		)

		BeforeEach(func() {
			gardenClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).Build()
			reconciler = &Reconciler{GardenClient: gardenClient}

			controllerInstallation = &gardencorev1beta1.ControllerInstallation{ObjectMeta: metav1.ObjectMeta{Name: "provider-aws-abc12"}}
			seed = &gardencorev1beta1.Seed{ObjectMeta: metav1.ObjectMeta{Name: "my-seed"}}
		})

		It("should delete the stale unsuffixed ServiceAccount", func() {
			Expect(gardenClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "my-custom-component", Namespace: "seed-my-seed"}})).To(Succeed())

			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("my-custom-component--extension-provider-aws-abc12", "seed-my-seed"))}

			Expect(reconciler.DeleteStaleCustomPermissionGardenServiceAccounts(ctx, logr.Discard(), controllerInstallation, seed, secretData)).To(Succeed())

			staleServiceAccount := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "my-custom-component", Namespace: "seed-my-seed"}}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(staleServiceAccount), staleServiceAccount)).To(BeNotFoundError())
		})

		It("should default the ServiceAccount namespace to the seed namespace when the annotation is absent", func() {
			Expect(gardenClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "my-custom-component", Namespace: "seed-my-seed"}})).To(Succeed())

			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("my-custom-component--extension-provider-aws-abc12", ""))}

			Expect(reconciler.DeleteStaleCustomPermissionGardenServiceAccounts(ctx, logr.Discard(), controllerInstallation, seed, secretData)).To(Succeed())

			staleServiceAccount := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "my-custom-component", Namespace: "seed-my-seed"}}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(staleServiceAccount), staleServiceAccount)).To(BeNotFoundError())
		})

		It("should not delete anything for a ServiceAccount name that is not suffixed", func() {
			Expect(gardenClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "my-custom-component", Namespace: "seed-my-seed"}})).To(Succeed())

			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("my-custom-component", "seed-my-seed"))}

			Expect(reconciler.DeleteStaleCustomPermissionGardenServiceAccounts(ctx, logr.Discard(), controllerInstallation, seed, secretData)).To(Succeed())

			serviceAccount := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "my-custom-component", Namespace: "seed-my-seed"}}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(serviceAccount), serviceAccount)).To(Succeed())
		})

		It("should not delete anything for a ServiceAccount name prefixed with extension-", func() {
			Expect(gardenClient.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "extension-provider-azure-def34", Namespace: "seed-my-seed"}})).To(Succeed())

			secretData := map[string][]byte{"secret.yaml": []byte(gardenAccessSecret("extension-provider-azure-def34--extension-provider-aws-abc12", "seed-my-seed"))}

			Expect(reconciler.DeleteStaleCustomPermissionGardenServiceAccounts(ctx, logr.Discard(), controllerInstallation, seed, secretData)).To(Succeed())

			serviceAccount := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "extension-provider-azure-def34", Namespace: "seed-my-seed"}}
			Expect(gardenClient.Get(ctx, client.ObjectKeyFromObject(serviceAccount), serviceAccount)).To(Succeed())
		})
	})
})
