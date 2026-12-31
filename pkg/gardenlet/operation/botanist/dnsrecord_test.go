// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package botanist_test

import (
	"context"
	"errors"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/version"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardenletconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/gardenlet/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	"github.com/gardener/gardener/pkg/chartrenderer"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	fakekubernetes "github.com/gardener/gardener/pkg/client/kubernetes/fake"
	"github.com/gardener/gardener/pkg/component/extensions/dnsrecord"
	mockdnsrecord "github.com/gardener/gardener/pkg/component/extensions/dnsrecord/mock"
	"github.com/gardener/gardener/pkg/gardenlet/operation"
	. "github.com/gardener/gardener/pkg/gardenlet/operation/botanist"
	"github.com/gardener/gardener/pkg/gardenlet/operation/garden"
	"github.com/gardener/gardener/pkg/gardenlet/operation/seed"
	"github.com/gardener/gardener/pkg/gardenlet/operation/shoot"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	"github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

const (
	shootNamespace = "bar"

	externalDomain   = "foo.bar.external.example.com"
	externalProvider = "external-provider"
	externalZone     = "external-zone"

	priorExternalDomain   = "foo.bar.prior-external.example.com"
	priorExternalProvider = "prior-external-provider"
	priorExternalZone     = "prior-external-zone"

	internalDomain   = "foo.bar.internal.example.com"
	internalProvider = "internal-provider"
	internalZone     = "internal-zone"

	address       = "1.2.3.4"
	ttl     int64 = 300
)

var _ = Describe("dnsrecord", func() {
	var (
		shootName             string
		controlPlaneNamespace string
		ctrl                  *gomock.Controller

		scheme *runtime.Scheme
		c      client.Client

		externalDNSRecord      *mockdnsrecord.MockInterface
		priorExternalDNSRecord *mockdnsrecord.MockInterface
		internalDNSRecord      *mockdnsrecord.MockInterface

		b *Botanist

		ctx                 = context.TODO()
		now                 = time.Now()
		testErr             = errors.New("test")
		seedClusterIdentity = "seed1"

		cleanup func()
	)

	BeforeEach(func() {
		shootName = "foo"
		controlPlaneNamespace = "shoot--foo--bar"
		ctrl = gomock.NewController(GinkgoT())

		scheme = runtime.NewScheme()
		Expect(extensionsv1alpha1.AddToScheme(scheme)).NotTo(HaveOccurred())
		Expect(corev1.AddToScheme(scheme)).NotTo(HaveOccurred())
		c = fake.NewClientBuilder().WithScheme(scheme).Build()

		externalDNSRecord = mockdnsrecord.NewMockInterface(ctrl)
		priorExternalDNSRecord = mockdnsrecord.NewMockInterface(ctrl)
		internalDNSRecord = mockdnsrecord.NewMockInterface(ctrl)

		cleanup = test.WithVar(&dnsrecord.TimeNow, func() time.Time { return now })
	})

	JustBeforeEach(func() {
		b = &Botanist{
			Operation: &operation.Operation{
				Config: &gardenletconfigv1alpha1.GardenletConfiguration{
					Controllers: &gardenletconfigv1alpha1.GardenletControllerConfiguration{
						Shoot: &gardenletconfigv1alpha1.ShootControllerConfiguration{
							DNSEntryTTLSeconds: new(ttl),
						},
					},
				},
				Shoot: &shoot.Shoot{
					ControlPlaneNamespace: controlPlaneNamespace,
					ExternalClusterDomain: new(externalDomain),
					ExternalDomain: &gardenerutils.Domain{
						Domain:   externalDomain,
						Provider: externalProvider,
						Zone:     externalZone,
						Credentials: &corev1.Secret{
							Data: map[string][]byte{
								"external-foo": []byte("external-bar"),
							},
						},
					},
					InternalClusterDomain: new(internalDomain),
					Components: &shoot.Components{
						Extensions: &shoot.Extensions{
							ExternalDNSRecord:      externalDNSRecord,
							PriorExternalDNSRecord: priorExternalDNSRecord,
							InternalDNSRecord:      internalDNSRecord,
						},
					},
				},
				Garden: &garden.Garden{
					InternalDomain: &gardenerutils.Domain{
						Domain:   internalDomain,
						Provider: internalProvider,
						Zone:     internalZone,
						Credentials: &corev1.Secret{
							Data: map[string][]byte{
								"internal-foo": []byte("internal-bar"),
							},
						},
					},
				},
				Seed:   &seed.Seed{},
				Logger: logr.Discard(),
			},
		}
		b.Shoot.SetInfo(&gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{
				Name:      shootName,
				Namespace: shootNamespace,
			},
			Spec: gardencorev1beta1.ShootSpec{
				DNS: &gardencorev1beta1.DNS{
					Domain: new(externalDomain),
				},
			},
		})

		b.Seed.SetInfo(&gardencorev1beta1.Seed{
			Status: gardencorev1beta1.SeedStatus{
				ClusterIdentity: &seedClusterIdentity,
			},
		})

		renderer := chartrenderer.NewWithServerVersion(&version.Info{})
		chartApplier := kubernetes.NewChartApplier(renderer, kubernetes.NewApplier(c, meta.NewDefaultRESTMapper([]schema.GroupVersion{})))
		Expect(chartApplier).NotTo(BeNil(), "should return chart applier")
		b.SeedClientSet = fakekubernetes.NewClientSetBuilder().
			WithClient(c).
			WithChartApplier(chartApplier).
			Build()
	})

	AfterEach(func() {
		cleanup()
		ctrl.Finish()
	})

	Describe("#DefaultExternalDNSRecord", func() {
		It("should create a component with correct values", func() {
			r := b.DefaultExternalDNSRecord()
			r.SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
			r.SetValues([]string{address})

			actual := r.GetValues()
			Expect(actual).To(DeepEqual(&dnsrecord.Values{
				Name:              b.Shoot.GetInfo().Name + "-" + v1beta1constants.DNSRecordExternalName,
				SecretName:        DNSRecordSecretPrefix + "-" + b.Shoot.GetInfo().Name + "-" + v1beta1constants.DNSRecordExternalName,
				Namespace:         controlPlaneNamespace,
				TTL:               new(ttl),
				Type:              externalProvider,
				Zone:              new(externalZone),
				DNSName:           "api." + externalDomain,
				RecordType:        extensionsv1alpha1.DNSRecordTypeA,
				Values:            []string{address},
				AnnotateOperation: false,
				IPStack:           "ipv4",
				Labels: map[string]string{
					"role":                "external",
					"gardener.cloud/role": "controlplane",
				},
			}))
		})

		DescribeTable("should set AnnotateOperation value to true",
			func(mutateShootFn func()) {
				mutateShootFn()

				c := b.DefaultExternalDNSRecord()

				Expect(c.GetValues().AnnotateOperation).To(BeTrue())
			},

			Entry("task annotation present", func() {
				shoot := b.Shoot.GetInfo()
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "shoot.gardener.cloud/tasks", "deployDNSRecordExternal")
				b.Shoot.SetInfo(shoot)
			}),
			Entry("restore phase", func() {
				shoot := b.Shoot.GetInfo()
				shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeRestore}
				b.Shoot.SetInfo(shoot)
			}),
		)

		It("should create a component that creates the DNSRecord and its secret on Deploy with static credentials", func() {
			shoot := b.Shoot.GetInfo()
			metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "shoot.gardener.cloud/tasks", "deployDNSRecordExternal")
			b.Shoot.SetInfo(shoot)

			r := b.DefaultExternalDNSRecord()
			r.SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
			r.SetValues([]string{address})

			Expect(r.Deploy(ctx)).To(Succeed())

			dnsRecord := &extensionsv1alpha1.DNSRecord{}
			err := c.Get(ctx, types.NamespacedName{Name: shootName + "-" + v1beta1constants.DNSRecordExternalName, Namespace: controlPlaneNamespace}, dnsRecord)
			Expect(err).ToNot(HaveOccurred())
			Expect(dnsRecord).To(DeepDerivativeEqual(&extensionsv1alpha1.DNSRecord{
				ObjectMeta: metav1.ObjectMeta{
					Name:            shootName + "-" + v1beta1constants.DNSRecordExternalName,
					Namespace:       controlPlaneNamespace,
					ResourceVersion: "1",
					Annotations: map[string]string{
						v1beta1constants.GardenerOperation: v1beta1constants.GardenerOperationReconcile,
						v1beta1constants.GardenerTimestamp: now.UTC().Format(time.RFC3339Nano),
					},
					Labels: map[string]string{
						"role":                "external",
						"gardener.cloud/role": "controlplane",
					},
				},
				Spec: extensionsv1alpha1.DNSRecordSpec{
					DefaultSpec: extensionsv1alpha1.DefaultSpec{
						Type: externalProvider,
					},
					SecretRef: corev1.SecretReference{
						Name:      DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordExternalName,
						Namespace: controlPlaneNamespace,
					},
					Zone:       new(externalZone),
					Name:       "api." + externalDomain,
					RecordType: extensionsv1alpha1.DNSRecordTypeA,
					Values:     []string{address},
					TTL:        new(ttl),
				},
			}))

			secret := &corev1.Secret{}
			err = c.Get(ctx, types.NamespacedName{Name: DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordExternalName, Namespace: controlPlaneNamespace}, secret)
			Expect(err).ToNot(HaveOccurred())
			Expect(secret).To(DeepDerivativeEqual(&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:            DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordExternalName,
					Namespace:       controlPlaneNamespace,
					ResourceVersion: "1",
				},
				Type: corev1.SecretTypeOpaque,
				Data: map[string][]byte{
					"external-foo": []byte("external-bar"),
				},
			}))
		})

		It("should create a component that creates the DNSRecord and its secret on Deploy with WorkloadIdentity credentials", func() {
			shoot := b.Shoot.GetInfo()
			metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "shoot.gardener.cloud/tasks", "deployDNSRecordExternal")

			b.Shoot.ExternalDomain.Credentials = &securityv1alpha1.WorkloadIdentity{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "wi-dns-external",
					Namespace: "garden",
				},
				Spec: securityv1alpha1.WorkloadIdentitySpec{
					Audiences: []string{"dns"},
					TargetSystem: securityv1alpha1.TargetSystem{
						Type: "test",
						ProviderConfig: &runtime.RawExtension{
							Raw: []byte(`{"foo":"bar"}`),
						},
					},
				},
			}

			r := b.DefaultExternalDNSRecord()
			r.SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
			r.SetValues([]string{address})

			Expect(r.Deploy(ctx)).To(Succeed())

			dnsRecord := &extensionsv1alpha1.DNSRecord{}
			err := c.Get(ctx, types.NamespacedName{Name: shootName + "-" + v1beta1constants.DNSRecordExternalName, Namespace: controlPlaneNamespace}, dnsRecord)
			Expect(err).ToNot(HaveOccurred())
			Expect(dnsRecord).To(DeepDerivativeEqual(&extensionsv1alpha1.DNSRecord{
				ObjectMeta: metav1.ObjectMeta{
					Name:            shootName + "-" + v1beta1constants.DNSRecordExternalName,
					Namespace:       controlPlaneNamespace,
					ResourceVersion: "1",
					Annotations: map[string]string{
						v1beta1constants.GardenerOperation: v1beta1constants.GardenerOperationReconcile,
						v1beta1constants.GardenerTimestamp: now.UTC().Format(time.RFC3339Nano),
					},
					Labels: map[string]string{
						"role":                "external",
						"gardener.cloud/role": "controlplane",
					},
				},
				Spec: extensionsv1alpha1.DNSRecordSpec{
					DefaultSpec: extensionsv1alpha1.DefaultSpec{
						Type: externalProvider,
					},
					SecretRef: corev1.SecretReference{
						Name:      DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordExternalName,
						Namespace: controlPlaneNamespace,
					},
					Zone:       new(externalZone),
					Name:       "api." + externalDomain,
					RecordType: extensionsv1alpha1.DNSRecordTypeA,
					Values:     []string{address},
					TTL:        new(ttl),
				},
			}))

			secret := &corev1.Secret{}
			err = c.Get(ctx, types.NamespacedName{Name: DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordExternalName, Namespace: controlPlaneNamespace}, secret)
			Expect(err).ToNot(HaveOccurred())
			Expect(secret).To(DeepDerivativeEqual(&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:            DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordExternalName,
					Namespace:       controlPlaneNamespace,
					ResourceVersion: "1",
					Annotations: map[string]string{
						"workloadidentity.security.gardener.cloud/context-object": `{"kind":"Shoot","apiVersion":"core.gardener.cloud/v1beta1","name":"` + shootName + `","namespace":"` + shootNamespace + `","uid":""}`,
						"workloadidentity.security.gardener.cloud/name":           "wi-dns-external",
						"workloadidentity.security.gardener.cloud/namespace":      "garden",
					},
					Labels: map[string]string{
						"security.gardener.cloud/purpose":                   "workload-identity-token-requestor",
						"workloadidentity.security.gardener.cloud/provider": "test",
					},
				},
				Type: corev1.SecretTypeOpaque,
				Data: map[string][]byte{
					"config": []byte(`{"foo":"bar"}`),
				},
			}))
		})
	})

	Describe("#DefaultPriorExternalDNSRecord", func() {
		Context("domain migration in progress", func() {
			JustBeforeEach(func() {
				b.Shoot.PriorExternalClusterDomain = new(priorExternalDomain)
				b.Shoot.PriorExternalDomain = &gardenerutils.Domain{
					Domain:   priorExternalDomain,
					Provider: priorExternalProvider,
					Zone:     priorExternalZone,
					Credentials: &corev1.Secret{
						Data: map[string][]byte{
							"prior-external-foo": []byte("prior-external-bar"),
						},
					},
				}
			})

			It("should create a component with correct values", func() {
				r := b.DefaultPriorExternalDNSRecord()
				r.SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
				r.SetValues([]string{address})

				Expect(r.GetValues()).To(DeepEqual(&dnsrecord.Values{
					Name:              b.Shoot.GetInfo().Name + "-" + v1beta1constants.DNSRecordPriorExternalName,
					SecretName:        DNSRecordSecretPrefix + "-" + b.Shoot.GetInfo().Name + "-" + v1beta1constants.DNSRecordPriorExternalName,
					Namespace:         controlPlaneNamespace,
					TTL:               new(ttl),
					Type:              priorExternalProvider,
					Zone:              new(priorExternalZone),
					DNSName:           "api." + priorExternalDomain,
					RecordType:        extensionsv1alpha1.DNSRecordTypeA,
					Values:            []string{address},
					AnnotateOperation: false,
					IPStack:           "ipv4",
					Labels: map[string]string{
						"role":                "prior-external",
						"gardener.cloud/role": "controlplane",
					},
				}))
			})
		})

		Context("no domain migration", func() {
			It("should create a component without domain information", func() {
				values := b.DefaultPriorExternalDNSRecord().GetValues()

				Expect(values.DNSName).To(BeEmpty())
				Expect(values.Type).To(BeEmpty())
				Expect(values.Zone).To(BeNil())
			})
		})
	})

	Describe("#DefaultInternalDNSRecord", func() {
		It("should create a component with correct values", func() {
			c := b.DefaultInternalDNSRecord()
			c.SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
			c.SetValues([]string{address})

			actual := c.GetValues()
			Expect(actual).To(DeepEqual(&dnsrecord.Values{
				Name:              b.Shoot.GetInfo().Name + "-" + v1beta1constants.DNSRecordInternalName,
				SecretName:        DNSRecordSecretPrefix + "-" + b.Shoot.GetInfo().Name + "-" + v1beta1constants.DNSRecordInternalName,
				Namespace:         controlPlaneNamespace,
				TTL:               new(ttl),
				Type:              internalProvider,
				Zone:              new(internalZone),
				DNSName:           "api." + internalDomain,
				RecordType:        extensionsv1alpha1.DNSRecordTypeA,
				Values:            []string{address},
				AnnotateOperation: false,
				IPStack:           "ipv4",
				Labels: map[string]string{
					"role":                "internal",
					"gardener.cloud/role": "controlplane",
				},
			}))
		})

		DescribeTable("should set AnnotateOperation value to true",
			func(mutateShootFn func()) {
				mutateShootFn()

				c := b.DefaultInternalDNSRecord()

				Expect(c.GetValues().AnnotateOperation).To(BeTrue())
			},

			Entry("shoot deletion", func() {
				shoot := b.Shoot.GetInfo()
				shoot.DeletionTimestamp = &metav1.Time{}
				b.Shoot.SetInfo(shoot)
			}),
			Entry("task annotation present", func() {
				shoot := b.Shoot.GetInfo()
				metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "shoot.gardener.cloud/tasks", "deployDNSRecordInternal")
				b.Shoot.SetInfo(shoot)
			}),
			Entry("restore phase", func() {
				shoot := b.Shoot.GetInfo()
				shoot.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeRestore}
				b.Shoot.SetInfo(shoot)
			}),
		)

		It("should create a component that creates the DNSRecord and its secret on Deploy", func() {
			shoot := b.Shoot.GetInfo()
			metav1.SetMetaDataAnnotation(&shoot.ObjectMeta, "shoot.gardener.cloud/tasks", "deployDNSRecordInternal")
			b.Shoot.SetInfo(shoot)

			r := b.DefaultInternalDNSRecord()
			r.SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
			r.SetValues([]string{address})

			Expect(r.Deploy(ctx)).ToNot(HaveOccurred())

			dnsRecord := &extensionsv1alpha1.DNSRecord{}
			err := c.Get(ctx, types.NamespacedName{Name: shootName + "-" + v1beta1constants.DNSRecordInternalName, Namespace: controlPlaneNamespace}, dnsRecord)
			Expect(err).ToNot(HaveOccurred())
			Expect(dnsRecord).To(DeepDerivativeEqual(&extensionsv1alpha1.DNSRecord{
				ObjectMeta: metav1.ObjectMeta{
					Name:            shootName + "-" + v1beta1constants.DNSRecordInternalName,
					Namespace:       controlPlaneNamespace,
					ResourceVersion: "1",
					Annotations: map[string]string{
						v1beta1constants.GardenerOperation: v1beta1constants.GardenerOperationReconcile,
						v1beta1constants.GardenerTimestamp: now.UTC().Format(time.RFC3339Nano),
					},
					Labels: map[string]string{
						"role":                "internal",
						"gardener.cloud/role": "controlplane",
					},
				},
				Spec: extensionsv1alpha1.DNSRecordSpec{
					DefaultSpec: extensionsv1alpha1.DefaultSpec{
						Type: internalProvider,
					},
					SecretRef: corev1.SecretReference{
						Name:      DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordInternalName,
						Namespace: controlPlaneNamespace,
					},
					Zone:       new(internalZone),
					Name:       "api." + internalDomain,
					RecordType: extensionsv1alpha1.DNSRecordTypeA,
					Values:     []string{address},
					TTL:        new(ttl),
				},
			}))

			secret := &corev1.Secret{}
			err = c.Get(ctx, types.NamespacedName{Name: DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordInternalName, Namespace: controlPlaneNamespace}, secret)
			Expect(err).ToNot(HaveOccurred())
			Expect(secret).To(DeepDerivativeEqual(&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:            DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordInternalName,
					Namespace:       controlPlaneNamespace,
					ResourceVersion: "1",
				},
				Type: corev1.SecretTypeOpaque,
				Data: map[string][]byte{
					"internal-foo": []byte("internal-bar"),
				},
			}))
		})

		Context("self-hosted shoot", func() {
			var exposure *gardencorev1beta1.Exposure

			BeforeEach(func() {
				exposure = &gardencorev1beta1.Exposure{DNS: &gardencorev1beta1.DNSExposure{}}
			})

			JustBeforeEach(func() {
				b.Garden.InternalDomain = nil
				b.Shoot.InternalClusterDomain = nil

				shoot := b.Shoot.GetInfo()
				shoot.Spec.CredentialsBindingName = new("credentials")
				shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{
					Name:         "control-plane",
					ControlPlane: &gardencorev1beta1.WorkerControlPlane{Exposure: exposure},
				}}
				b.Shoot.SetInfo(shoot)
			})

			It("should use the external domain's provider and credentials if the control plane is exposed", func() {
				r := b.DefaultInternalDNSRecord()
				r.SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
				r.SetValues([]string{address})

				Expect(r.GetValues()).To(DeepEqual(&dnsrecord.Values{
					Name:              b.Shoot.GetInfo().Name + "-" + v1beta1constants.DNSRecordInternalName,
					SecretName:        DNSRecordSecretPrefix + "-" + b.Shoot.GetInfo().Name + "-" + v1beta1constants.DNSRecordInternalName,
					Namespace:         controlPlaneNamespace,
					TTL:               new(ttl),
					Type:              externalProvider,
					Zone:              new(externalZone),
					DNSName:           "api.internal." + externalDomain,
					RecordType:        extensionsv1alpha1.DNSRecordTypeA,
					Values:            []string{address},
					AnnotateOperation: false,
					IPStack:           "ipv4",
					Labels: map[string]string{
						"role":                "internal",
						"gardener.cloud/role": "controlplane",
					},
				}))

				Expect(r.Deploy(ctx)).To(Succeed())

				secret := &corev1.Secret{}
				Expect(c.Get(ctx, types.NamespacedName{Name: DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordInternalName, Namespace: controlPlaneNamespace}, secret)).To(Succeed())
				Expect(secret).To(DeepDerivativeEqual(&corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:            DNSRecordSecretPrefix + "-" + shootName + "-" + v1beta1constants.DNSRecordInternalName,
						Namespace:       controlPlaneNamespace,
						ResourceVersion: "1",
					},
					Type: corev1.SecretTypeOpaque,
					Data: map[string][]byte{
						"external-foo": []byte("external-bar"),
					},
				}))
			})

			When("the control plane is not exposed", func() {
				BeforeEach(func() {
					exposure = nil
				})

				It("should not configure the internal DNSRecord", func() {
					values := b.DefaultInternalDNSRecord().GetValues()
					Expect(values.Type).To(BeEmpty())
					Expect(values.DNSName).To(BeEmpty())
				})
			})
		})
	})

	Describe("#DeployOrDestroyExternalDNSRecord", func() {
		Context("domain migration in progress", func() {
			createExternalDNSRecord := func(name string) {
				Expect(c.Create(ctx, &extensionsv1alpha1.DNSRecord{
					ObjectMeta: metav1.ObjectMeta{Name: shootName + "-external", Namespace: controlPlaneNamespace},
					Spec: extensionsv1alpha1.DNSRecordSpec{
						Name:       name,
						RecordType: extensionsv1alpha1.DNSRecordTypeA,
						Values:     []string{address},
					},
				})).To(Succeed())
			}

			JustBeforeEach(func() {
				b.Shoot.PriorExternalClusterDomain = new(priorExternalDomain)
				b.Shoot.PriorExternalDomain = &gardenerutils.Domain{Domain: priorExternalDomain, Provider: priorExternalProvider}
			})

			It("should destroy the record of the old domain, keeping its DNS entry, before it deploys the record of the new domain", func() {
				createExternalDNSRecord("api." + priorExternalDomain)

				gomock.InOrder(
					externalDNSRecord.EXPECT().Migrate(ctx),
					externalDNSRecord.EXPECT().WaitMigrate(ctx),
					externalDNSRecord.EXPECT().Destroy(ctx),
					externalDNSRecord.EXPECT().WaitCleanup(ctx),
					externalDNSRecord.EXPECT().Deploy(ctx),
					externalDNSRecord.EXPECT().Wait(ctx),
				)

				Expect(b.DeployOrDestroyExternalDNSRecord(ctx)).To(Succeed())
			})

			It("should only deploy if the record already has the new domain", func() {
				createExternalDNSRecord("api." + externalDomain)

				externalDNSRecord.EXPECT().Deploy(ctx)
				externalDNSRecord.EXPECT().Wait(ctx)

				Expect(b.DeployOrDestroyExternalDNSRecord(ctx)).To(Succeed())
			})

			It("should only deploy if there is no record yet", func() {
				externalDNSRecord.EXPECT().Deploy(ctx)
				externalDNSRecord.EXPECT().Wait(ctx)

				Expect(b.DeployOrDestroyExternalDNSRecord(ctx)).To(Succeed())
			})

			It("should fail if the migration of the old record fails", func() {
				createExternalDNSRecord("api." + priorExternalDomain)

				externalDNSRecord.EXPECT().Migrate(ctx).Return(testErr)

				Expect(b.DeployOrDestroyExternalDNSRecord(ctx)).To(MatchError(testErr))
			})
		})

		Context("deploy", func() {
			It("should call Deploy and Wait and succeed if they succeeded", func() {
				externalDNSRecord.EXPECT().Deploy(ctx)
				externalDNSRecord.EXPECT().Wait(ctx)
				Expect(b.DeployOrDestroyExternalDNSRecord(ctx)).To(Succeed())
			})

			It("should call Deploy and fail if it failed", func() {
				externalDNSRecord.EXPECT().Deploy(ctx).Return(testErr)
				Expect(b.DeployOrDestroyExternalDNSRecord(ctx)).To(MatchError(testErr))
			})
		})

		Context("restore", func() {
			shootState := &gardencorev1beta1.ShootState{}

			JustBeforeEach(func() {
				b.Shoot.SetShootState(shootState)
				b.Shoot.GetInfo().Status = gardencorev1beta1.ShootStatus{
					LastOperation: &gardencorev1beta1.LastOperation{
						Type: gardencorev1beta1.LastOperationTypeRestore,
					},
				}
			})

			It("should call Restore and Wait and succeed if they succeeded", func() {
				externalDNSRecord.EXPECT().Restore(ctx, shootState)
				externalDNSRecord.EXPECT().Wait(ctx)
				Expect(b.DeployOrDestroyExternalDNSRecord(ctx)).To(Succeed())
			})

			It("should call Restore and fail if it failed", func() {
				externalDNSRecord.EXPECT().Restore(ctx, shootState).Return(testErr)
				Expect(b.DeployOrDestroyExternalDNSRecord(ctx)).To(MatchError(testErr))
			})
		})

		Context("destroy (Shoot DNS is set to nil)", func() {
			JustBeforeEach(func() {
				b.Shoot.SetInfo(&gardencorev1beta1.Shoot{
					Spec: gardencorev1beta1.ShootSpec{
						DNS: nil,
					},
				})
			})

			It("should call Destroy and WaitCleanup and succeed if they succeeded", func() {
				externalDNSRecord.EXPECT().Destroy(ctx)
				externalDNSRecord.EXPECT().WaitCleanup(ctx)
				Expect(b.DeployOrDestroyExternalDNSRecord(ctx)).To(Succeed())
			})

			It("should call Destroy and fail if it failed", func() {
				externalDNSRecord.EXPECT().Destroy(ctx).Return(testErr)
				Expect(b.DeployOrDestroyExternalDNSRecord(ctx)).To(MatchError(testErr))
			})
		})
	})

	Describe("#DeployOrDestroyInternalDNSRecord", func() {
		Context("deploy", func() {
			It("should call Deploy and Wait and succeed if they succeeded", func() {
				internalDNSRecord.EXPECT().Deploy(ctx)
				internalDNSRecord.EXPECT().Wait(ctx)
				Expect(b.DeployOrDestroyInternalDNSRecord(ctx)).To(Succeed())
			})

			It("should call Deploy and fail if it failed", func() {
				internalDNSRecord.EXPECT().Deploy(ctx).Return(testErr)
				Expect(b.DeployOrDestroyInternalDNSRecord(ctx)).To(MatchError(testErr))
			})
		})

		Context("restore", func() {
			shootState := &gardencorev1beta1.ShootState{}

			JustBeforeEach(func() {
				b.Shoot.SetShootState(shootState)
				b.Shoot.GetInfo().Status = gardencorev1beta1.ShootStatus{
					LastOperation: &gardencorev1beta1.LastOperation{
						Type: gardencorev1beta1.LastOperationTypeRestore,
					},
				}
			})

			It("should call Restore and Wait and succeed if they succeeded", func() {
				internalDNSRecord.EXPECT().Restore(ctx, shootState)
				internalDNSRecord.EXPECT().Wait(ctx)
				Expect(b.DeployOrDestroyInternalDNSRecord(ctx)).To(Succeed())
			})

			It("should call Restore and fail if it failed", func() {
				internalDNSRecord.EXPECT().Restore(ctx, shootState).Return(testErr)
				Expect(b.DeployOrDestroyInternalDNSRecord(ctx)).To(MatchError(testErr))
			})
		})

		Context("destroy (Garden InternalDomain is set to nil)", func() {
			JustBeforeEach(func() {
				b.Garden.InternalDomain = nil
			})

			It("should call Destroy and WaitCleanup and succeed if they succeeded", func() {
				internalDNSRecord.EXPECT().Destroy(ctx)
				internalDNSRecord.EXPECT().WaitCleanup(ctx)
				Expect(b.DeployOrDestroyInternalDNSRecord(ctx)).To(Succeed())
			})

			It("should call Destroy and fail if it failed", func() {
				internalDNSRecord.EXPECT().Destroy(ctx).Return(testErr)
				Expect(b.DeployOrDestroyInternalDNSRecord(ctx)).To(MatchError(testErr))
			})
		})
	})

	Describe("#DeployOrDestroyPriorExternalDNSRecord", func() {
		Context("deploy", func() {
			JustBeforeEach(func() {
				b.Shoot.PriorExternalClusterDomain = new(priorExternalDomain)
				b.Shoot.PriorExternalDomain = &gardenerutils.Domain{Domain: priorExternalDomain, Provider: priorExternalProvider}
			})

			It("should call Deploy and Wait and succeed if they succeeded", func() {
				priorExternalDNSRecord.EXPECT().Deploy(ctx)
				priorExternalDNSRecord.EXPECT().Wait(ctx)
				Expect(b.DeployOrDestroyPriorExternalDNSRecord(ctx)).To(Succeed())
			})

			It("should call Deploy and fail if it failed", func() {
				priorExternalDNSRecord.EXPECT().Deploy(ctx).Return(testErr)
				Expect(b.DeployOrDestroyPriorExternalDNSRecord(ctx)).To(MatchError(testErr))
			})
		})

		Context("destroy (no domain migration)", func() {
			It("should call Destroy and WaitCleanup and succeed if they succeeded", func() {
				priorExternalDNSRecord.EXPECT().Destroy(ctx)
				priorExternalDNSRecord.EXPECT().WaitCleanup(ctx)
				Expect(b.DeployOrDestroyPriorExternalDNSRecord(ctx)).To(Succeed())
			})

			It("should call Destroy and fail if it failed", func() {
				priorExternalDNSRecord.EXPECT().Destroy(ctx).Return(testErr)
				Expect(b.DeployOrDestroyPriorExternalDNSRecord(ctx)).To(MatchError(testErr))
			})
		})
	})

	Describe("#DestroyPriorExternalDNSRecord", func() {
		It("should call Destroy and WaitCleanup and succeed if they succeeded", func() {
			priorExternalDNSRecord.EXPECT().Destroy(ctx)
			priorExternalDNSRecord.EXPECT().WaitCleanup(ctx)
			Expect(b.DestroyPriorExternalDNSRecord(ctx)).To(Succeed())
		})

		It("should call Destroy and fail if it failed", func() {
			priorExternalDNSRecord.EXPECT().Destroy(ctx).Return(testErr)
			Expect(b.DestroyPriorExternalDNSRecord(ctx)).To(MatchError(testErr))
		})
	})

	Describe("#MigratePriorExternalDNSRecord", func() {
		It("should call Migrate and WaitMigrate and succeed if they succeeded", func() {
			priorExternalDNSRecord.EXPECT().Migrate(ctx)
			priorExternalDNSRecord.EXPECT().WaitMigrate(ctx)
			Expect(b.MigratePriorExternalDNSRecord(ctx)).To(Succeed())
		})

		It("should call Migrate and fail if it failed", func() {
			priorExternalDNSRecord.EXPECT().Migrate(ctx).Return(testErr)
			Expect(b.MigratePriorExternalDNSRecord(ctx)).To(MatchError(testErr))
		})
	})

	Describe("#DestroyExternalDNSRecord", func() {
		It("should call Destroy and WaitCleanup and succeed if they succeeded", func() {
			externalDNSRecord.EXPECT().Destroy(ctx)
			externalDNSRecord.EXPECT().WaitCleanup(ctx)
			Expect(b.DestroyExternalDNSRecord(ctx)).To(Succeed())
		})

		It("should call Destroy and fail if it failed", func() {
			externalDNSRecord.EXPECT().Destroy(ctx).Return(testErr)
			Expect(b.DestroyExternalDNSRecord(ctx)).To(MatchError(testErr))
		})
	})

	Describe("#DestroyInternalDNSRecord", func() {
		It("should call Destroy and WaitCleanup and succeed if they succeeded", func() {
			internalDNSRecord.EXPECT().Destroy(ctx)
			internalDNSRecord.EXPECT().WaitCleanup(ctx)
			Expect(b.DestroyInternalDNSRecord(ctx)).To(Succeed())
		})

		It("should call Destroy and fail if it failed", func() {
			internalDNSRecord.EXPECT().Destroy(ctx).Return(testErr)
			Expect(b.DestroyInternalDNSRecord(ctx)).To(MatchError(testErr))
		})
	})

	Describe("#MigrateExternalDNSRecord", func() {
		It("should call Migrate and WaitMigrate and succeed if they succeeded", func() {
			externalDNSRecord.EXPECT().Migrate(ctx)
			externalDNSRecord.EXPECT().WaitMigrate(ctx)
			Expect(b.MigrateExternalDNSRecord(ctx)).To(Succeed())
		})

		It("should call Migrate and fail if it failed", func() {
			externalDNSRecord.EXPECT().Migrate(ctx).Return(testErr)
			Expect(b.MigrateExternalDNSRecord(ctx)).To(MatchError(testErr))
		})
	})

	Describe("#MigrateInternalDNSRecord", func() {
		It("should call Migrate and WaitMigrate and succeed if they succeeded", func() {
			internalDNSRecord.EXPECT().Migrate(ctx)
			internalDNSRecord.EXPECT().WaitMigrate(ctx)
			Expect(b.MigrateInternalDNSRecord(ctx)).To(Succeed())
		})

		It("should call Migrate and fail if it failed", func() {
			internalDNSRecord.EXPECT().Migrate(ctx).Return(testErr)
			Expect(b.MigrateInternalDNSRecord(ctx)).To(MatchError(testErr))
		})
	})

	Describe("#WaitForLiveMigrationDNSCacheSync", func() {
		It("should return nil once the DNS cache sync wait duration has elapsed", func() {
			fakeClock := testclock.NewFakeClock(time.Now())
			botanist := &Botanist{Operation: &operation.Operation{Clock: fakeClock, Logger: logr.Discard()}}

			errCh := make(chan error, 1)
			go func() {
				defer GinkgoRecover()
				errCh <- botanist.WaitForLiveMigrationDNSCacheSync(ctx)
			}()

			Eventually(fakeClock.HasWaiters).Should(BeTrue())
			fakeClock.Step(2 * time.Minute)
			Eventually(errCh).Should(Receive(BeNil()))
		})

		It("should return ctx.Err() when the context is cancelled before the timer fires", func() {
			fakeClock := testclock.NewFakeClock(time.Now())
			botanist := &Botanist{Operation: &operation.Operation{Clock: fakeClock, Logger: logr.Discard()}}

			cancelCtx, cancel := context.WithCancel(ctx)
			cancel()
			Expect(botanist.WaitForLiveMigrationDNSCacheSync(cancelCtx)).To(MatchError(context.Canceled))
		})
	})

	Describe("#ReconcileExternalDNSRecordForSelfHostedShoot", func() {
		var (
			controlPlaneWorkerPoolName = "cp"
			healthyControlPlaneNode    = func(name string, addresses ...corev1.NodeAddress) *corev1.Node {
				return &corev1.Node{
					ObjectMeta: metav1.ObjectMeta{
						Name: name,
						Labels: map[string]string{
							v1beta1constants.LabelNodeRoleControlPlane: "",
							v1beta1constants.LabelWorkerPool:           controlPlaneWorkerPoolName,
						},
					},
					Status: corev1.NodeStatus{
						Conditions: []corev1.NodeCondition{{
							Type:   corev1.NodeReady,
							Status: corev1.ConditionTrue,
						}},
						Addresses: addresses,
					},
				}
			}
			setDNSExposure = func() {
				shoot := b.Shoot.GetInfo()
				shoot.Spec.Networking = &gardencorev1beta1.Networking{
					IPFamilies: []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv4},
				}
				shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{
					Name: controlPlaneWorkerPoolName,
					ControlPlane: &gardencorev1beta1.WorkerControlPlane{
						Exposure: &gardencorev1beta1.Exposure{
							DNS: &gardencorev1beta1.DNSExposure{},
						},
					},
				}}
				b.Shoot.SetInfo(shoot)
			}
			setExtensionExposure = func(extensionType string) {
				shoot := b.Shoot.GetInfo()
				shoot.Spec.Networking = &gardencorev1beta1.Networking{
					IPFamilies: []gardencorev1beta1.IPFamily{gardencorev1beta1.IPFamilyIPv4},
				}
				shoot.Spec.Provider.Workers = []gardencorev1beta1.Worker{{
					Name: controlPlaneWorkerPoolName,
					ControlPlane: &gardencorev1beta1.WorkerControlPlane{
						Exposure: &gardencorev1beta1.Exposure{
							Extension: &gardencorev1beta1.ExtensionExposure{
								Type: &extensionType,
							},
						},
					},
				}}
				b.Shoot.SetInfo(shoot)
			}
		)

		Context("when control plane is not exposed", func() {
			It("should destroy the external DNSRecord", func() {
				externalDNSRecord.EXPECT().Destroy(ctx)
				externalDNSRecord.EXPECT().WaitCleanup(ctx)

				Expect(b.ReconcileExternalDNSRecordForSelfHostedShoot(ctx)).To(Succeed())
			})
		})

		Context("when external DNS is not needed", func() {
			JustBeforeEach(func() {
				setDNSExposure()
				b.Shoot.ExternalDomain.Provider = "unmanaged"
			})

			It("should destroy the external DNSRecord", func() {
				externalDNSRecord.EXPECT().Destroy(ctx)
				externalDNSRecord.EXPECT().WaitCleanup(ctx)

				Expect(b.ReconcileExternalDNSRecordForSelfHostedShoot(ctx)).To(Succeed())
			})
		})

		Context("when control plane is exposed and external DNS is needed", func() {
			JustBeforeEach(func() {
				setDNSExposure()
			})

			Context("when DNSRecord already exists", func() {
				JustBeforeEach(func() {
					Expect(c.Create(ctx, &extensionsv1alpha1.DNSRecord{
						ObjectMeta: metav1.ObjectMeta{
							Name:      shootName + "-" + v1beta1constants.DNSRecordExternalName,
							Namespace: controlPlaneNamespace,
						},
						Spec: extensionsv1alpha1.DNSRecordSpec{
							RecordType: extensionsv1alpha1.DNSRecordTypeA,
							Values:     []string{"10.0.0.1", "10.0.0.2"},
						},
					})).To(Succeed())
				})

				It("should preserve existing dynamic values and record type", func() {
					externalDNSRecord.EXPECT().SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
					externalDNSRecord.EXPECT().SetValues([]string{"10.0.0.1", "10.0.0.2"})
					externalDNSRecord.EXPECT().Deploy(ctx)
					externalDNSRecord.EXPECT().Wait(ctx)

					Expect(b.ReconcileExternalDNSRecordForSelfHostedShoot(ctx)).To(Succeed())
				})

				It("should restore when in restore phase", func() {
					shootState := &gardencorev1beta1.ShootState{}
					b.Shoot.SetShootState(shootState)
					b.Shoot.GetInfo().Status = gardencorev1beta1.ShootStatus{
						LastOperation: &gardencorev1beta1.LastOperation{
							Type: gardencorev1beta1.LastOperationTypeRestore,
						},
					}

					externalDNSRecord.EXPECT().SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
					externalDNSRecord.EXPECT().SetValues([]string{"10.0.0.1", "10.0.0.2"})
					externalDNSRecord.EXPECT().Restore(ctx, shootState)
					externalDNSRecord.EXPECT().Wait(ctx)

					Expect(b.ReconcileExternalDNSRecordForSelfHostedShoot(ctx)).To(Succeed())
				})
			})

			Context("when DNSRecord does not exist (Day 2 creation)", func() {
				Context("with DNS exposure", func() {
					It("should fail if no control plane nodes found", func() {
						Expect(b.ReconcileExternalDNSRecordForSelfHostedShoot(ctx)).To(MatchError(ContainSubstring("no control plane nodes found")))
					})

					It("should compute initial values from nodes preferring external IP and deploy", func() {
						node1 := healthyControlPlaneNode(controlPlaneWorkerPoolName+"-1",
							corev1.NodeAddress{Type: corev1.NodeExternalIP, Address: "1.2.3.4"},
							corev1.NodeAddress{Type: corev1.NodeInternalIP, Address: "10.0.0.1"},
						)
						node2 := healthyControlPlaneNode(controlPlaneWorkerPoolName+"-2",
							corev1.NodeAddress{Type: corev1.NodeInternalIP, Address: "10.0.0.2"},
						)
						Expect(c.Create(ctx, node1)).To(Succeed())
						Expect(c.Create(ctx, node2)).To(Succeed())

						externalDNSRecord.EXPECT().SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
						externalDNSRecord.EXPECT().SetValues([]string{"1.2.3.4", "10.0.0.2"})
						externalDNSRecord.EXPECT().Deploy(ctx)
						externalDNSRecord.EXPECT().Wait(ctx)

						Expect(b.ReconcileExternalDNSRecordForSelfHostedShoot(ctx)).To(Succeed())
					})
				})

				Context("with extension exposure", func() {
					JustBeforeEach(func() {
						setExtensionExposure("local")
					})

					It("should fail if SelfHostedShootExposure does not exist", func() {
						Expect(b.ReconcileExternalDNSRecordForSelfHostedShoot(ctx)).To(MatchError(ContainSubstring("failed getting SelfHostedShootExposure")))
					})

					It("should compute values from SelfHostedShootExposure ingress and deploy", func() {
						Expect(c.Create(ctx, &extensionsv1alpha1.SelfHostedShootExposure{
							ObjectMeta: metav1.ObjectMeta{
								Name:      shootName,
								Namespace: controlPlaneNamespace,
							},
							Status: extensionsv1alpha1.SelfHostedShootExposureStatus{
								Ingress: []corev1.LoadBalancerIngress{
									{IP: "1.2.3.4"},
									{IP: "1.2.3.5"},
								},
							},
						})).To(Succeed())

						externalDNSRecord.EXPECT().SetRecordType(extensionsv1alpha1.DNSRecordTypeA)
						externalDNSRecord.EXPECT().SetValues([]string{"1.2.3.4", "1.2.3.5"})
						externalDNSRecord.EXPECT().Deploy(ctx)
						externalDNSRecord.EXPECT().Wait(ctx)

						Expect(b.ReconcileExternalDNSRecordForSelfHostedShoot(ctx)).To(Succeed())
					})
				})
			})
		})
	})
})
