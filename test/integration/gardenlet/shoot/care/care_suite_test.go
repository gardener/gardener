// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package care_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	druidcorev1alpha1 "github.com/gardener/etcd-druid/api/core/v1alpha1"
	druidcorecrds "github.com/gardener/etcd-druid/api/core/v1alpha1/crds"
	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/client-go/rest"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	controllerconfig "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/gardener/gardener/pkg/api/indexer"
	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	apiserverfeatures "github.com/gardener/gardener/pkg/apiserver/features"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/client/kubernetes/clientmap"
	fakeclientmap "github.com/gardener/gardener/pkg/client/kubernetes/clientmap/fake"
	"github.com/gardener/gardener/pkg/client/kubernetes/clientmap/keys"
	"github.com/gardener/gardener/pkg/gardenlet/controller/shoot/care"
	"github.com/gardener/gardener/pkg/gardenlet/features"
	"github.com/gardener/gardener/pkg/logger"
	"github.com/gardener/gardener/pkg/utils"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
	gardenerenvtest "github.com/gardener/gardener/test/envtest"
	"github.com/gardener/gardener/test/utils/namespacefinalizer"
)

func TestCare(t *testing.T) {
	apiserverfeatures.RegisterFeatureGates()
	RegisterFailHandler(Fail)
	RunSpecs(t, "Test Integration Gardenlet Shoot Care Suite")
}

const testID = "shoot-care-controller-test"

var (
	ctx       = context.Background()
	log       logr.Logger
	fakeClock *testclock.FakeClock

	restConfig     *rest.Config
	testEnv        *gardenerenvtest.GardenerTestEnvironment
	testClient     client.Client
	testClientSet  kubernetes.Interface
	shootClientMap clientmap.ClientMap
	mgrClient      client.Client

	project               *gardencorev1beta1.Project
	seed                  *gardencorev1beta1.Seed
	testNamespace         *corev1.Namespace
	gardenNamespace       *corev1.Namespace
	selfHostedCPNamespace *corev1.Namespace
	testRunID             string
	projectName           string
	selfHostedProjectName string
	seedName              string
	shootName             string
)

var _ = BeforeSuite(func() {
	logf.SetLogger(logger.MustNewZapLogger(logger.DebugLevel, logger.FormatJSON, zap.WriteTo(GinkgoWriter)))
	log = logf.Log.WithName(testID)

	features.RegisterFeatureGates()

	var err error
	By("Fetch Etcd CRD")
	k8sVersion, err := gardenerenvtest.GetK8SVersion()
	Expect(err).NotTo(HaveOccurred())
	etcdCRDs, err := druidcorecrds.GetAll(k8sVersion.String())
	Expect(err).NotTo(HaveOccurred())
	etcdCRDYAML, ok := etcdCRDs[druidcorecrds.ResourceNameEtcd]
	Expect(ok).To(BeTrue())
	etcdCRD, err := kubernetesutils.DecodeCRD(etcdCRDYAML)
	Expect(err).NotTo(HaveOccurred())

	By("Start test environment")
	testEnv = &gardenerenvtest.GardenerTestEnvironment{
		Environment: &envtest.Environment{
			CRDInstallOptions: envtest.CRDInstallOptions{
				Paths: []string{
					filepath.Join("..", "..", "..", "..", "..", "example", "resource-manager", "10-crd-resources.gardener.cloud_managedresources.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-extensions.gardener.cloud_backupentries.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-extensions.gardener.cloud_clusters.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-extensions.gardener.cloud_containerruntimes.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-extensions.gardener.cloud_controlplanes.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-extensions.gardener.cloud_dnsrecords.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-extensions.gardener.cloud_extensions.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-extensions.gardener.cloud_infrastructures.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-extensions.gardener.cloud_networks.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-extensions.gardener.cloud_operatingsystemconfigs.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-extensions.gardener.cloud_workers.yaml"),
					filepath.Join("..", "..", "..", "..", "..", "example", "seed-crds", "10-crd-monitoring.coreos.com_prometheuses.yaml"),
				},
				CRDs: []*apiextensionsv1.CustomResourceDefinition{etcdCRD},
			},
			ErrorIfCRDPathMissing: true,
		},
		GardenerAPIServer: &gardenerenvtest.GardenerAPIServer{
			Args: []string{"--disable-admission-plugins=DeletionConfirmation,ResourceReferenceManager,ExtensionLabels,ExtensionValidator,SeedValidator,ShootDNS,ShootQuotaValidator,ShootTolerationRestriction,ShootValidator,ShootMutator"},
		},
	}

	restConfig, err = testEnv.Start()
	Expect(err).NotTo(HaveOccurred())
	Expect(restConfig).NotTo(BeNil())

	DeferCleanup(func() {
		By("Stop test environment")
		Expect(testEnv.Stop()).To(Succeed())
	})

	testSchemeBuilder := runtime.NewSchemeBuilder(
		kubernetes.AddGardenSchemeToScheme,
		extensionsv1alpha1.AddToScheme,
		resourcesv1alpha1.AddToScheme,
		druidcorev1alpha1.AddToScheme,
		monitoringv1.AddToScheme,
	)
	testScheme := runtime.NewScheme()
	Expect(testSchemeBuilder.AddToScheme(testScheme)).To(Succeed())

	By("Create test client")
	testClient, err = client.New(restConfig, client.Options{Scheme: testScheme})
	Expect(err).NotTo(HaveOccurred())

	testRunID = utils.ComputeSHA256Hex([]byte(uuid.NewUUID()))[:8]
	projectName = "p-" + testRunID
	selfHostedProjectName = "p-" + utils.ComputeSHA256Hex([]byte(uuid.NewUUID()))[:8]
	seedName = "seed-" + testRunID
	shootName = "shoot-" + testRunID

	By("Create test Namespace")
	testNamespace = &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: "garden-" + testRunID,
			Labels: map[string]string{
				testID:                       testRunID,
				v1beta1constants.ProjectName: projectName,
			},
		},
	}
	Expect(testClient.Create(ctx, testNamespace)).To(Succeed())
	log.Info("Created Namespace for test", "namespaceName", testNamespace.Name)

	DeferCleanup(func() {
		By("Delete test Namespace")
		Expect(testClient.Delete(ctx, testNamespace)).To(Or(Succeed(), BeNotFoundError()))
	})

	// Self-hosted shoots must be in the "garden" namespace.
	// The namespace must also carry a ProjectName label so the operation builder can resolve it to a Project.
	By("Create garden Namespace")
	gardenNamespace = &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: v1beta1constants.GardenNamespace,
			Labels: map[string]string{
				testID:                       testRunID,
				v1beta1constants.ProjectName: selfHostedProjectName,
			},
		},
	}
	// The garden namespace may already exist in the envtest environment; ignore AlreadyExists.
	if err := testClient.Create(ctx, gardenNamespace); client.IgnoreAlreadyExists(err) != nil {
		Expect(err).NotTo(HaveOccurred())
	}
	// Ensure the labels are present for cache selector and project lookup.
	Eventually(func(g Gomega) {
		g.Expect(testClient.Get(ctx, client.ObjectKeyFromObject(gardenNamespace), gardenNamespace)).To(Succeed())
		patch := client.MergeFrom(gardenNamespace.DeepCopy())
		if gardenNamespace.Labels == nil {
			gardenNamespace.Labels = map[string]string{}
		}
		gardenNamespace.Labels[testID] = testRunID
		gardenNamespace.Labels[v1beta1constants.ProjectName] = selfHostedProjectName
		g.Expect(testClient.Patch(ctx, gardenNamespace, patch)).To(Succeed())
	}).Should(Succeed())

	gardenNamespaceName := gardenNamespace.Name
	By("Create self-hosted Project")
	selfHostedProject := &gardencorev1beta1.Project{
		ObjectMeta: metav1.ObjectMeta{
			Name:   selfHostedProjectName,
			Labels: map[string]string{testID: testRunID},
		},
		Spec: gardencorev1beta1.ProjectSpec{
			Namespace: &gardenNamespaceName,
		},
	}
	Expect(testClient.Create(ctx, selfHostedProject)).To(Succeed())
	log.Info("Created self-hosted Project for test", "project", selfHostedProject.Name)

	DeferCleanup(func() {
		By("Delete self-hosted Project")
		Expect(client.IgnoreNotFound(testClient.Delete(ctx, selfHostedProject))).To(Succeed())
	})

	selfHostedCPNamespaceName := "cp-" + testRunID
	By("Create self-hosted control plane Namespace")
	selfHostedCPNamespace = &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   selfHostedCPNamespaceName,
			Labels: map[string]string{testID: testRunID},
		},
	}
	Expect(testClient.Create(ctx, selfHostedCPNamespace)).To(Succeed())
	log.Info("Created self-hosted control plane Namespace for test", "namespaceName", selfHostedCPNamespace.Name)

	DeferCleanup(func() {
		By("Delete self-hosted control plane Namespace")
		Expect(testClient.Delete(ctx, selfHostedCPNamespace)).To(Or(Succeed(), BeNotFoundError()))
	})

	project = &gardencorev1beta1.Project{
		ObjectMeta: metav1.ObjectMeta{
			Name:   projectName,
			Labels: map[string]string{testID: testRunID},
		},
		Spec: gardencorev1beta1.ProjectSpec{
			Namespace: &testNamespace.Name,
		},
	}

	By("Create Project")
	Expect(testClient.Create(ctx, project)).To(Succeed())
	log.Info("Created Project for test", "project", project.Name)

	DeferCleanup(func() {
		By("Delete Project")
		Expect(client.IgnoreNotFound(testClient.Delete(ctx, project))).To(Succeed())
	})

	By("Create Internal Domain Secret")
	internalDomainSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "internal-domain-secret",
			Namespace: testNamespace.Name,
			Labels: map[string]string{
				testID: testRunID,
			},
		},
	}
	Expect(testClient.Create(ctx, internalDomainSecret)).To(Succeed())
	log.Info("Created Internal Domain Secret for test", "secret", client.ObjectKeyFromObject(internalDomainSecret))

	DeferCleanup(func() {
		By("Delete Internal Domain Secret")
		Expect(client.IgnoreNotFound(testClient.Delete(ctx, internalDomainSecret))).To(Or(Succeed(), BeNotFoundError()))
	})

	seed = &gardencorev1beta1.Seed{
		ObjectMeta: metav1.ObjectMeta{
			Name:   seedName,
			Labels: map[string]string{testID: testRunID},
		},
		Spec: gardencorev1beta1.SeedSpec{
			Provider: gardencorev1beta1.SeedProvider{
				Region: "region",
				Type:   "providerType",
				Zones:  []string{"a", "b", "c"},
			},
			Ingress: &gardencorev1beta1.Ingress{
				Domain: "seed.example.com",
				Controller: gardencorev1beta1.IngressController{
					Kind: "nginx",
				},
			},
			DNS: gardencorev1beta1.SeedDNS{
				Provider: &gardencorev1beta1.SeedDNSProvider{
					Type: "providerType",
					CredentialsRef: &corev1.ObjectReference{
						APIVersion: "v1",
						Kind:       "Secret",
						Name:       "some-secret",
						Namespace:  "some-namespace",
					},
				},
				Internal: &gardencorev1beta1.SeedDNSProviderConfig{
					Type:   "providerType",
					Domain: "internal.example.com",
					CredentialsRef: corev1.ObjectReference{
						APIVersion: "v1",
						Kind:       "Secret",
						Name:       "internal-domain-secret",
						Namespace:  testNamespace.Name,
					},
				},
			},
			Networks: gardencorev1beta1.SeedNetworks{
				Pods:     "10.0.0.0/16",
				Services: "10.1.0.0/16",
				Nodes:    new("10.2.0.0/16"),
			},
		},
	}

	By("Create Seed")
	Expect(testClient.Create(ctx, seed)).To(Succeed())
	log.Info("Created Seed for test", "seed", seed.Name)

	DeferCleanup(func() {
		By("Delete Project")
		Expect(client.IgnoreNotFound(testClient.Delete(ctx, seed))).To(Succeed())
	})

	By("Setup manager")
	mgr, err := manager.New(restConfig, manager.Options{
		Scheme:  testScheme,
		Metrics: metricsserver.Options{BindAddress: "0"},
		Cache: cache.Options{
			DefaultLabelSelector: labels.SelectorFromSet(labels.Set{testID: testRunID}),
		},
		Controller: controllerconfig.Controller{
			SkipNameValidation: new(true),
		},
	})
	Expect(err).NotTo(HaveOccurred())
	mgrClient = mgr.GetClient()

	// We create the seed namespace in the garden and delete it after every test, so let's ensure it gets finalized.
	Expect((&namespacefinalizer.Reconciler{}).AddToManager(mgr)).To(Succeed())

	By("Setup field indexes")
	Expect(indexer.AddManagedSeedShootName(ctx, mgr.GetFieldIndexer())).To(Succeed())
	Expect(indexer.AddControllerInstallationSeedRefName(ctx, mgr.GetFieldIndexer())).To(Succeed())
	Expect(indexer.AddControllerInstallationShootRefName(ctx, mgr.GetFieldIndexer())).To(Succeed())

	By("Create test clientset")
	testClientSet, err = kubernetes.NewWithConfig(
		kubernetes.WithRESTConfig(mgr.GetConfig()),
		kubernetes.WithRuntimeAPIReader(mgr.GetAPIReader()),
		kubernetes.WithRuntimeClient(mgr.GetClient()),
		kubernetes.WithRuntimeCache(mgr.GetCache()),
	)
	Expect(err).NotTo(HaveOccurred())

	shootClientMap = fakeclientmap.NewClientMapBuilder().
		WithClientSetForKey(keys.ForShoot(&gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Name: shootName, Namespace: testNamespace.Name}}), testClientSet).
		WithClientSetForKey(keys.ForShoot(&gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Name: shootName, Namespace: v1beta1constants.GardenNamespace}}), testClientSet).
		Build()
	fakeClock = testclock.NewFakeClock(time.Now().Round(time.Second))

	By("Register controller")
	Expect((&care.Reconciler{
		SeedClientSet:  testClientSet,
		ShootClientMap: shootClientMap,
		Config: gardenletconfigv1alpha1.GardenletConfiguration{
			Controllers: &gardenletconfigv1alpha1.GardenletControllerConfiguration{
				ShootCare: &gardenletconfigv1alpha1.ShootCareControllerConfiguration{
					SyncPeriod: &metav1.Duration{Duration: 500 * time.Millisecond},
				},
			},
			SeedConfig: &gardenletconfigv1alpha1.SeedConfig{
				SeedTemplate: gardencorev1beta1.SeedTemplate{
					ObjectMeta: metav1.ObjectMeta{
						Name: seedName,
					},
				},
			},
		},
		Clock:    fakeClock,
		SeedName: seedName,
	}).AddToManager(mgr, mgr)).To(Succeed())

	By("Start manager")
	mgrContext, mgrCancel := context.WithCancel(ctx)

	go func() {
		defer GinkgoRecover()
		Expect(mgr.Start(mgrContext)).To(Succeed())
	}()

	DeferCleanup(func() {
		By("Stop manager")
		mgrCancel()
	})
})
