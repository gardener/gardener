// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shoot

import (
	"bytes"
	"flag"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"time"

	"github.com/Masterminds/sprig/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/provider-local/controller/infrastructure"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	"github.com/gardener/gardener/pkg/utils/kubernetes/health"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
	. "github.com/gardener/gardener/test/e2e/gardener"
	"github.com/gardener/gardener/test/utils/access"
	shootoperation "github.com/gardener/gardener/test/utils/shoots/operation"
)

// This file contains common shoot-related test steps (`It`s) used by multiple test cases (ordered containers).
// Each It should represent a single atomic step in the test execution, e.g., shoot creation is a separate step from
// waiting for it to be created. This allows for flexible reuse in different test cases ("mix and match"). E.g., one
// test case might need to wait for the shoot to be created, while another one expects that the shoot creation fails.
// Also, each It should accept a SpecContext parameter to implement suitable step-specific timeouts using the
// SpecTimeout decorator.
// Ideally, all there are no raw Expect statements. Instead, all network-related operations like API calls are wrapped
// in an Eventually statement to implement retries for making e2e less susceptible for intermittent failures.

var (
	templatesDir      = filepath.Join("..", "..", "framework", "resources", "templates")
	projectNamespace  string
	existingShootName string
)

// RegisterShootFlags defines and registers flags used by this test package
func RegisterShootFlags() {
	flag.StringVar(&projectNamespace, "project-namespace", "", "specify the gardener project namespace to run tests")
	flag.StringVar(&existingShootName, "existing-shoot-name", "", "specify an existing shoot to run tests against")
}

// ItShouldCreateShoot creates the shoot. If an existing shoot is specified, the step is skipped.
func ItShouldCreateShoot(tc *ShootContext) {
	GinkgoHelper()

	It("Create Shoot", func(ctx SpecContext) {
		if existingShootName != "" {
			tc.Shoot = &gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{
					Name:      existingShootName,
					Namespace: projectNamespace,
				},
			}
			tc.Log = tc.Log.WithValues("shoot", client.ObjectKeyFromObject(tc.Shoot))

			Eventually(tc.GardenKomega.Get(tc.Shoot)).Should(Succeed())
			tc.Log.Info("Using existing shoot")

			Skip("Using existing shoot instead of creating a new one")
		}

		tc.Log.Info("Creating Shoot")

		Eventually(ctx, func() error {
			if err := tc.GardenClient.Create(ctx, tc.Shoot); !apierrors.IsAlreadyExists(err) {
				return err
			}

			return StopTrying("shoot already exists")
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldUpdateShootToHighAvailability updates shoot to high availability configuration with the given failure
// tolerance type.
func ItShouldUpdateShootToHighAvailability(tc *ShootContext, failureToleranceType gardencorev1beta1.FailureToleranceType) {
	GinkgoHelper()

	It("Update Shoot to High Availability", func(ctx SpecContext) {
		Eventually(ctx, tc.GardenKomega.Update(tc.Shoot, func() {
			if tc.Shoot.Spec.ControlPlane == nil {
				tc.Shoot.Spec.ControlPlane = &gardencorev1beta1.ControlPlane{}
			}

			tc.Shoot.Spec.ControlPlane.HighAvailability = &gardencorev1beta1.HighAvailability{
				FailureTolerance: gardencorev1beta1.FailureTolerance{
					Type: failureToleranceType,
				},
			}
		})).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldHibernateShoot hibernates the shoot.
func ItShouldHibernateShoot(tc *ShootContext) {
	GinkgoHelper()

	It("Hibernate Shoot", func(ctx SpecContext) {
		Eventually(ctx, tc.GardenKomega.Update(tc.Shoot, func() {
			tc.Shoot.Spec.Hibernation = &gardencorev1beta1.Hibernation{
				Enabled: new(true),
			}
		})).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldWakeUpShoot wakes up the shoot.
func ItShouldWakeUpShoot(tc *ShootContext) {
	GinkgoHelper()

	It("Wake Up Shoot", func(ctx SpecContext) {
		Eventually(ctx, tc.GardenKomega.Update(tc.Shoot, func() {
			tc.Shoot.Spec.Hibernation = &gardencorev1beta1.Hibernation{
				Enabled: new(false),
			}
		})).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldDeleteShoot deletes the shoot. If an existing shoot is specified, the step is skipped.
func ItShouldDeleteShoot(tc *ShootContext) {
	GinkgoHelper()

	It("Delete Shoot", func(ctx SpecContext) {
		if existingShootName != "" {
			Skip("Skip deleting existing shoot")
		}

		tc.Log.Info("Deleting Shoot")

		Eventually(ctx, func(g Gomega) {
			g.Expect(gardenerutils.ConfirmDeletion(ctx, tc.GardenClient, tc.Shoot)).To(Succeed())
			g.Expect(tc.GardenClient.Delete(ctx, tc.Shoot)).To(Succeed())
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldWaitForShootToBeReconciledAndHealthy waits for the shoot to be reconciled successfully and healthy.
func ItShouldWaitForShootToBeReconciledAndHealthy(tc *ShootContext) {
	GinkgoHelper()

	It("Wait for Shoot to be reconciled", func(ctx SpecContext) {
		Eventually(ctx, func(g Gomega) bool {
			g.Expect(tc.GardenKomega.Get(tc.Shoot)()).To(Succeed())

			completed, reason := shootoperation.ReconciliationSuccessful(tc.Shoot)
			if !completed {
				tc.Log.Info("Waiting for reconciliation and healthiness", "lastOperation", tc.Shoot.Status.LastOperation, "reason", reason)
			}
			return completed
		}).WithPolling(30 * time.Second).Should(BeTrue())

		tc.Log.Info("Shoot has been reconciled and is healthy")
	}, SpecTimeout(30*time.Minute))
}

// ItShouldWaitForShootToBeDeleted waits for the shoot to be gone. If an existing shoot is specified, the step is
// skipped.
func ItShouldWaitForShootToBeDeleted(tc *ShootContext) {
	GinkgoHelper()

	It("Wait for Shoot to be deleted", func(ctx SpecContext) {
		if existingShootName != "" {
			Skip("Skip deleting existing shoot")
		}

		Eventually(ctx, func() error {
			err := tc.GardenKomega.Get(tc.Shoot)()
			if err == nil {
				tc.Log.Info("Waiting for deletion", "lastOperation", tc.Shoot.Status.LastOperation)
			}
			return err
		}).WithPolling(30 * time.Second).Should(BeNotFoundError())

		tc.Log.Info("Shoot has been deleted")
	}, SpecTimeout(20*time.Minute))
}

// ItShouldInitializeShootClient requests a kubeconfig for the shoot and initializes the context's shoot clients.
func ItShouldInitializeShootClient(tc *ShootContext) {
	GinkgoHelper()

	It("Initialize Shoot client", func(ctx SpecContext) {
		Eventually(ctx, func() error {
			clientSet, err := access.CreateShootClientFromAdminKubeconfig(ctx, tc.GardenClientSet, tc.Shoot)
			if err != nil {
				return err
			}

			tc.SetShootClientSet(clientSet)
			return nil
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldGetResponsibleSeed retrieves the Seed object responsible for the shoot and stores it in ShootContext.Seed.
func ItShouldGetResponsibleSeed(tc *ShootContext) {
	GinkgoHelper()

	It("Get the responsible Seed", func(ctx SpecContext) {
		tc.Seed = &gardencorev1beta1.Seed{}

		Eventually(ctx, func(g Gomega) {
			g.Expect(tc.GardenKomega.Get(tc.Shoot)()).To(Succeed())

			tc.Seed.Name = gardenerutils.GetResponsibleSeedName(gardenerutils.GetShootSeedNames(tc.Shoot))
			g.Expect(tc.Seed.Name).NotTo(BeEmpty())
			g.Expect(tc.GardenKomega.Get(tc.Seed)()).To(Succeed())
		}).Should(Succeed())

		// Update the SeedContext in place instead of replacing the pointer, because helper functions called during tree
		// construction (e.g., seed.ItShouldInitializeSeedClient(tc.SeedContext)) have already captured it.
		*tc.SeedContext = *tc.ForSeed(tc.Seed)
	}, SpecTimeout(time.Minute))
}

// ItShouldComputeControlPlaneNamespace computes the control plane namespace for the shoot and stores it in ShootContext.ControlPlaneNamespace.
// It's hard to determine what the namespace of the control-plane will be before shoot creation, thus to compute it we need to first create the Shoot.
func ItShouldComputeControlPlaneNamespace(tc *ShootContext) {
	GinkgoHelper()

	It("Compute Control Plane Namespace", func(_ SpecContext) {
		tc.SetControlPlaneNamespace(tc.Shoot.Status.TechnicalID)
	}, SpecTimeout(time.Minute))
}

// ItShouldAnnotateShoot sets the given annotation within the shoot metadata to the specified value and patches the shoot object
func ItShouldAnnotateShoot(tc *ShootContext, annotations map[string]string) {
	GinkgoHelper()

	It("Annotate Shoot", func(ctx SpecContext) {
		patch := client.MergeFrom(tc.Shoot.DeepCopy())

		for annotationKey, annotationValue := range annotations {
			tc.Log.Info("Setting annotation", "annotation", annotationKey, "value", annotationValue)
			metav1.SetMetaDataAnnotation(&tc.Shoot.ObjectMeta, annotationKey, annotationValue)
		}

		Eventually(ctx, func() error {
			return tc.GardenClient.Patch(ctx, tc.Shoot, patch)
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldAnnotateShootAndChangeDomain sets the given annotations and the given external domain within the same
// request. A domain change is only accepted together with the start of a certificate authorities rotation.
func ItShouldAnnotateShootAndChangeDomain(s *ShootContext, annotations map[string]string, domain string) {
	GinkgoHelper()

	It("Annotate Shoot and change its domain", func(ctx SpecContext) {
		patch := client.MergeFrom(s.Shoot.DeepCopy())

		for annotationKey, annotationValue := range annotations {
			s.Log.Info("Setting annotation", "annotation", annotationKey, "value", annotationValue)
			metav1.SetMetaDataAnnotation(&s.Shoot.ObjectMeta, annotationKey, annotationValue)
		}

		s.Log.Info("Setting external domain", "domain", domain)
		s.Shoot.Spec.DNS.Domain = &domain

		Eventually(ctx, func() error {
			return s.GardenClient.Patch(ctx, s.Shoot, patch)
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldFindAllMachinePodsBefore finds all machine pods before running the required tests and returns their names.
func ItShouldFindAllMachinePodsBefore(tc *ShootContext, clientFn func() client.Client) sets.Set[string] {
	GinkgoHelper()

	machinePodNamesBeforeTest := sets.New[string]()

	It("Find all machine pods to ensure later that they weren't rolled out", func(ctx SpecContext) {
		k8sClient := clientFn()
		beforeStartMachinePodList := &corev1.PodList{}
		Eventually(ctx, func() error {
			return k8sClient.List(ctx, beforeStartMachinePodList,
				client.InNamespace(infrastructure.NamespaceName(tc.Shoot.Status.TechnicalID)),
				client.MatchingLabels{
					"app":              "machine",
					"machine-provider": "local",
				},
			)
		}).Should(Succeed())

		for _, item := range beforeStartMachinePodList.Items {
			machinePodNamesBeforeTest.Insert(item.Name)
		}
	}, SpecTimeout(time.Minute))

	return machinePodNamesBeforeTest
}

// ItShouldCompareMachinePodNamesAfter compares the machine pod names before and after running the required tests.
func ItShouldCompareMachinePodNamesAfter(tc *ShootContext, clientFn func() client.Client, machinePodNamesBeforeTest sets.Set[string]) {
	GinkgoHelper()

	It("Compare machine pod names", func(ctx SpecContext) {
		k8sClient := clientFn()
		machinePodListAfterTest := &corev1.PodList{}
		Eventually(ctx, func() error {
			return k8sClient.List(ctx, machinePodListAfterTest,
				client.InNamespace(infrastructure.NamespaceName(tc.Shoot.Status.TechnicalID)),
				client.MatchingLabels{
					"app":              "machine",
					"machine-provider": "local",
				},
			)
		}).Should(Succeed())

		machinePodNamesAfterTest := sets.New[string]()
		for _, item := range machinePodListAfterTest.Items {
			machinePodNamesAfterTest.Insert(item.Name)
		}

		Expect(machinePodNamesAfterTest.UnsortedList()).To(ConsistOf(machinePodNamesBeforeTest.UnsortedList()))
	}, SpecTimeout(time.Minute))
}

// ItShouldCreatePrometheusRuleForShoot creates a PrometheusRule and makes sure it is created.
func ItShouldCreatePrometheusRuleForShoot(tc *ShootContext, rule *monitoringv1.PrometheusRule) {
	GinkgoHelper()

	It("Create PrometheusRule "+rule.Namespace+"/"+rule.Name, func(ctx SpecContext) {
		Eventually(ctx, func(g Gomega) {
			g.Expect(tc.ShootClient.Create(ctx, rule)).To(Succeed())
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldDeletePrometheusRuleForShoot deletes a PrometheusRule and makes sure it is deleted.
func ItShouldDeletePrometheusRuleForShoot(tc *ShootContext, rule *monitoringv1.PrometheusRule) {
	GinkgoHelper()

	It("Delete PrometheusRule "+rule.Namespace+"/"+rule.Name, func(ctx SpecContext) {
		Eventually(ctx, func(g Gomega) {
			g.Expect(tc.ShootClient.Delete(ctx, rule)).To(Succeed())
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldWaitForPodsInShootControlPlaneToBeReady waits for all pods matching the labels to be ready
// in the shoot's control-plane namespace on the seed.
func ItShouldWaitForPodsInShootControlPlaneToBeReady(tc *ShootContext, podLabels labels.Selector) {
	GinkgoHelper()

	It("should wait for pods in shoot control plane to be ready", func(ctx SpecContext) {
		Eventually(ctx, func() error {
			return verifyPodsAreReady(ctx, tc.SeedClientSet, podLabels, tc.ControlPlaneNamespace)
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldWaitForPodsInShootToBeReady waits for all pods matching the namespace and labels to be in a Ready state.
func ItShouldWaitForPodsInShootToBeReady(tc *ShootContext, namespace string, podLabels labels.Selector) {
	GinkgoHelper()

	It("should wait for pods in Shoot to be ready", func(ctx SpecContext) {
		Eventually(ctx, func() error {
			return verifyPodsAreReady(ctx, tc.ShootClientSet, podLabels, namespace)
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldRenderAndDeployTemplateToShootDataPlane renders a template with the given values
// and deploys its resources to the given namespace in the shoot.
func ItShouldRenderAndDeployTemplateToShootDataPlane(tc *ShootContext, namespace, templateName string, values map[string]any) {
	GinkgoHelper()

	It("should render and deploy template to shoot", func(ctx SpecContext) {
		values["HelmDeployNamespace"] = namespace

		Eventually(ctx, func() error {
			return applyManifest(ctx, tc.ShootClientSet, templateName, values)
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

// ItShouldRenderAndDeployTemplateToShootControlPlane renders a template and deploys its
// resources to the shoot's control-plane namespace on the seed.
func ItShouldRenderAndDeployTemplateToShootControlPlane(tc *ShootContext, templateName string, values map[string]any) {
	GinkgoHelper()

	It("should render and deploy template to shoot control plane", func(ctx SpecContext) {
		// Read the namespace during test execution, after the setup step has populated it.
		values["HelmDeployNamespace"] = tc.ControlPlaneNamespace

		Eventually(ctx, func() error {
			return applyManifest(ctx, tc.SeedClientSet, templateName, values)
		}).Should(Succeed())
	}, SpecTimeout(time.Minute))
}

func applyManifest(ctx SpecContext, clientSet kubernetes.Interface, templateName string, params map[string]any) error {
	templatesDirAbs, err := filepath.Abs(templatesDir)
	if err != nil {
		return err
	}

	templateFilepath := filepath.Join(templatesDirAbs, templateName)
	if _, err := os.Stat(templateFilepath); err != nil {
		return err
	}

	tpl, err := template.
		New(templateName).
		Funcs(sprig.HtmlFuncMap()).
		ParseFiles(templateFilepath)
	if err != nil {
		return err
	}

	var writer bytes.Buffer
	if err = tpl.Execute(&writer, params); err != nil {
		return err
	}

	manifestReader := kubernetes.NewManifestReader(writer.Bytes())
	return clientSet.Applier().ApplyManifest(ctx, manifestReader, kubernetes.DefaultMergeFuncs)
}

func verifyPodsAreReady(ctx SpecContext, clientSet kubernetes.Interface, podLabels labels.Selector, namespace string) error {
	podList := &corev1.PodList{}
	if err := clientSet.Client().List(ctx, podList,
		client.InNamespace(namespace),
		client.MatchingLabelsSelector{Selector: podLabels},
	); err != nil {
		return err
	}

	if len(podList.Items) == 0 {
		return fmt.Errorf("no pods found in %s with labels %s", namespace, podLabels)
	}

	for _, pod := range podList.Items {
		if !health.IsPodReady(&pod) {
			return fmt.Errorf("pod %s/%s is not running", pod.Namespace, pod.Name)
		}
	}
	return nil
}
