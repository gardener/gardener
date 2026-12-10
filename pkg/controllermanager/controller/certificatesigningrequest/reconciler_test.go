// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package certificatesigningrequest_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509/pkix"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	authorizationv1 "k8s.io/api/authorization/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	fakeclientset "k8s.io/client-go/kubernetes/fake"
	certificatesclientv1 "k8s.io/client-go/kubernetes/typed/certificates/v1"
	certutil "k8s.io/client-go/util/cert"
	bootstraptokenapi "k8s.io/cluster-bootstrap/token/api"
	bootstraptokenutil "k8s.io/cluster-bootstrap/token/util"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	. "github.com/gardener/gardener/pkg/controllermanager/controller/certificatesigningrequest"
	"github.com/gardener/gardener/pkg/utils/kubernetes/bootstraptoken"
	secretsutils "github.com/gardener/gardener/pkg/utils/secrets"
)

var _ = Describe("Reconciler", func() {
	var (
		ctx                    = context.TODO()
		c                      client.Client
		fakeCertificatesClient certificatesclientv1.CertificateSigningRequestInterface

		csr                *certificatesv1.CertificateSigningRequest
		reconciler         reconcile.Reconciler
		privateKey         *rsa.PrivateKey
		certificateSubject *pkix.Name
	)

	BeforeEach(func() {
		fakeClientset := fakeclientset.NewSimpleClientset()
		fakeCertificatesClient = fakeClientset.CertificatesV1().CertificateSigningRequests()

		privateKey, _ = secretsutils.FakeGenerateKey(rand.Reader, 4096)
		csr = &certificatesv1.CertificateSigningRequest{
			TypeMeta: metav1.TypeMeta{Kind: "CertificateSigningRequest"},
			ObjectMeta: metav1.ObjectMeta{
				Name: "test-csr",
			},
			Spec: certificatesv1.CertificateSigningRequestSpec{
				Usages: []certificatesv1.KeyUsage{
					certificatesv1.UsageDigitalSignature,
					certificatesv1.UsageKeyEncipherment,
					certificatesv1.UsageClientAuth,
				},
				SignerName: certificatesv1.KubeAPIServerClientSignerName,
			},
		}

		c = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).Build()
		reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}
	})

	It("should return nil because object not found", func() {
		result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
		Expect(result).To(Equal(reconcile.Result{}))
		Expect(err).NotTo(HaveOccurred())
	})

	Context("when csr is in final state", func() {
		It("should ignore it because certificate is present in the status field", func() {
			csr.Status.Certificate = []byte("test-certificate")
			Expect(c.Create(ctx, csr.DeepCopy())).To(Succeed())

			result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
			Expect(result).To(Equal(reconcile.Result{}))
			Expect(err).NotTo(HaveOccurred())
		})

		It("should ignore it because csr is Approved", func() {
			csr.Status.Conditions = append(csr.Status.Conditions, certificatesv1.CertificateSigningRequestCondition{
				Type: certificatesv1.CertificateApproved,
			})
			Expect(c.Create(ctx, csr.DeepCopy())).To(Succeed())

			result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
			Expect(result).To(Equal(reconcile.Result{}))
			Expect(err).NotTo(HaveOccurred())
		})
	})

	Context("non seedclient csr", func() {
		BeforeEach(func() {
			certificateSubject = &pkix.Name{
				Organization: []string{"foo"},
			}
			csrData, err := certutil.MakeCSR(privateKey, certificateSubject, nil, nil)
			Expect(err).NotTo(HaveOccurred())
			csr.Spec.Request = csrData

			Expect(c.Create(ctx, csr.DeepCopy())).To(Succeed())
		})

		It("should ignore the csr because csr does not match the requirements for a client certificate for a seed", func() {
			result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
			Expect(result).To(Equal(reconcile.Result{}))
			Expect(err).NotTo(HaveOccurred())
		})
	})

	Context("seedclient csr", func() {
		var (
			seedName           = "my-seed"
			seedUsername       = v1beta1constants.SeedUserNamePrefix + seedName
			bootstrapTokenID   = "abcdef"
			bootstrapTokenName = bootstraptokenutil.BootstrapTokenSecretName(bootstrapTokenID)
			bootstrapUsername  = bootstraptokenapi.BootstrapUserPrefix + bootstrapTokenID
		)

		BeforeEach(func() {
			certificateSubject = &pkix.Name{
				Organization: []string{v1beta1constants.SeedsGroup},
				CommonName:   seedUsername,
			}
			csrData, err := certutil.MakeCSR(privateKey, certificateSubject, nil, nil)
			Expect(err).NotTo(HaveOccurred())
			csr.Spec.Request = csrData
		})

		buildClientWithSAR := func(allowedUser string) client.Client {
			return fakeclient.NewClientBuilder().
				WithScheme(kubernetes.GardenScheme).
				WithInterceptorFuncs(interceptor.Funcs{
					Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
						if sar, ok := obj.(*authorizationv1.SubjectAccessReview); ok {
							sar.Status = authorizationv1.SubjectAccessReviewStatus{Allowed: sar.Spec.User == allowedUser}
							return nil
						}
						return cl.Create(ctx, obj, opts...)
					},
				}).
				Build()
		}

		bootstrapTokenSecretWithDescription := func(description string) *corev1.Secret {
			return &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      bootstrapTokenName,
					Namespace: metav1.NamespaceSystem,
				},
				Data: map[string][]byte{
					bootstraptokenapi.BootstrapTokenDescriptionKey: []byte(description),
				},
			}
		}

		When("CSR is requested by the seed itself (certificate renewal)", func() {
			It("should approve the csr when the user has authorization for the seedclient subresource", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = seedUsername
				csrObj.Spec.Groups = []string{v1beta1constants.SeedsGroup, "system:authenticated"}

				c = buildClientWithSAR(seedUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateApproved))
			})

			It("should result an error when the user does not have authorization for the seedclient subresource", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = seedUsername
				csrObj.Spec.Groups = []string{v1beta1constants.SeedsGroup}

				c = buildClientWithSAR("someone-else")
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).To(MatchError(ContainSubstring("SubjectAccessReview was not allowed")))

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(BeEmpty())
			})

			It("should deny the csr when the requester is not in the seeds group", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = seedUsername
				csrObj.Spec.Groups = []string{"system:authenticated"}

				c = buildClientWithSAR(seedUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})
		})

		When("CSR is requested via a bootstrap token", func() {
			It("should approve the csr when the token description names the same seed (Gardenlet resource)", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())
				Expect(c.Create(ctx, bootstrapTokenSecretWithDescription("A bootstrap token for the Gardenlet for seedmanagement.gardener.cloud/v1alpha1.Gardenlet resource garden/my-seed."))).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateApproved))
			})

			It("should approve the csr when the token description names the same seed (ManagedSeed resource)", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())
				Expect(c.Create(ctx, bootstrapTokenSecretWithDescription("A bootstrap token for the Gardenlet for seedmanagement.gardener.cloud/v1alpha1.ManagedSeed resource garden/my-seed."))).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateApproved))
			})

			It("should deny the csr when the token description names a different seed", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())
				Expect(c.Create(ctx, bootstrapTokenSecretWithDescription("A bootstrap token for the Gardenlet for seedmanagement.gardener.cloud/v1alpha1.Gardenlet resource garden/other-seed."))).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})

			It("should deny the csr when the token description does not name a seed", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())
				Expect(c.Create(ctx, bootstrapTokenSecretWithDescription("Some freeform description."))).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})

			It("should deny the csr when the bootstrap token secret does not exist", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})
		})

		When("CSR is neither a renewal nor requested via a bootstrap token", func() {
			It("should deny the csr", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = "regular-user"
				csrObj.Spec.Groups = []string{"system:authenticated"}

				c = buildClientWithSAR("regular-user")
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})
		})
	})

	Context("shootclient csr", func() {
		var (
			shootNamespace     = "test-namespace"
			shootName          = "test-shoot"
			bootstrapTokenID   = "abcdef"
			bootstrapTokenName = bootstraptokenutil.BootstrapTokenSecretName(bootstrapTokenID)
			bootstrapUsername  = bootstraptokenapi.BootstrapUserPrefix + bootstrapTokenID
		)

		BeforeEach(func() {
			certificateSubject = &pkix.Name{
				Organization: []string{v1beta1constants.ShootsGroup},
				CommonName:   v1beta1constants.ShootUserNamePrefix + shootNamespace + ":" + shootName,
			}
			csrData, err := certutil.MakeCSR(privateKey, certificateSubject, nil, nil)
			Expect(err).NotTo(HaveOccurred())
			csr.Spec.Request = csrData
		})

		buildClientWithSAR := func(bootstrapUser string) client.Client {
			cl := fakeclient.NewClientBuilder().
				WithScheme(kubernetes.GardenScheme).
				WithInterceptorFuncs(interceptor.Funcs{
					Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
						if sar, ok := obj.(*authorizationv1.SubjectAccessReview); ok {
							if sar.Spec.User == bootstrapUser {
								sar.Status = authorizationv1.SubjectAccessReviewStatus{Allowed: true}
							} else {
								sar.Status = authorizationv1.SubjectAccessReviewStatus{Allowed: false}
							}
							return nil
						}
						return cl.Create(ctx, obj, opts...)
					},
				}).
				Build()

			return cl
		}

		When("CSR is not requested via bootstrap token", func() {
			It("should result an error when username does not have bootstrap token prefix", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = "regular-user"
				csrObj.Spec.Groups = []string{"system:authenticated"}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				// Verify the CSR was denied
				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})

			It("should result an error when groups do not contain bootstrap default group", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{"system:authenticated"}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				// Verify the CSR was denied
				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})
		})

		When("bootstrap token secret does not exist", func() {
			It("should lead to denial of the CSR", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}

				// No bootstrap token secret created
				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				// Verify the CSR was denied
				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})
		})

		When("bootstrap token secret has invalid description", func() {
			It("should lead to denial of the CSR when description does not have self-hosted shoot prefix", func() {
				bootstrapTokenSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      bootstrapTokenName,
						Namespace: metav1.NamespaceSystem,
					},
					Data: map[string][]byte{
						bootstraptokenapi.BootstrapTokenDescriptionKey: []byte("Invalid description"),
					},
				}

				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())
				Expect(c.Create(ctx, bootstrapTokenSecret)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				// Verify the CSR was denied
				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})

			It("should lead to denial of the CSR when description has invalid shoot metadata format", func() {
				bootstrapTokenSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      bootstrapTokenName,
						Namespace: metav1.NamespaceSystem,
					},
					Data: map[string][]byte{
						bootstraptokenapi.BootstrapTokenDescriptionKey: []byte(bootstraptoken.SelfHostedShootBootstrapTokenSecretDescriptionPrefix + "invalid-format"),
					},
				}

				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())
				Expect(c.Create(ctx, bootstrapTokenSecret)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				// Verify the CSR was denied
				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})
		})

		When("CSR subject does not match bootstrap token description", func() {
			It("should lead to denial of the CSR when common name does not match expected format", func() {
				// Create CSR with mismatched subject
				wrongCertificateSubject := &pkix.Name{
					Organization: []string{v1beta1constants.ShootsGroup},
					CommonName:   v1beta1constants.ShootUserNamePrefix + "wrong-namespace:wrong-shoot",
				}
				wrongCSRData, err := certutil.MakeCSR(privateKey, wrongCertificateSubject, nil, nil)
				Expect(err).NotTo(HaveOccurred())

				_, err = fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				bootstrapTokenSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      bootstrapTokenName,
						Namespace: metav1.NamespaceSystem,
					},
					Data: map[string][]byte{
						bootstraptokenapi.BootstrapTokenDescriptionKey: []byte(bootstraptoken.SelfHostedShootBootstrapTokenSecretDescriptionPrefix + shootNamespace + "/" + shootName),
					},
				}

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}
				csrObj.Spec.Request = wrongCSRData

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())
				Expect(c.Create(ctx, bootstrapTokenSecret)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				// Verify the CSR was denied
				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})
		})

		When("user does not have authorization for shootclient subresource", func() {
			It("should lead to denial of the CSR when sar.Status.Allowed is false", func() {
				bootstrapTokenSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      bootstrapTokenName,
						Namespace: metav1.NamespaceSystem,
					},
					Data: map[string][]byte{
						bootstraptokenapi.BootstrapTokenDescriptionKey: []byte(bootstraptoken.SelfHostedShootBootstrapTokenSecretDescriptionPrefix + shootNamespace + "/" + shootName),
					},
				}

				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = "unauthorized-user"
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())
				Expect(c.Create(ctx, bootstrapTokenSecret)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				// Verify the CSR was denied
				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})
		})

		When("all requirements are met", func() {
			It("should approve the csr when user has authorization for shootclient subresource", func() {
				bootstrapTokenSecret := &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      bootstrapTokenName,
						Namespace: metav1.NamespaceSystem,
					},
					Data: map[string][]byte{
						bootstraptokenapi.BootstrapTokenDescriptionKey: []byte(bootstraptoken.SelfHostedShootBootstrapTokenSecretDescriptionPrefix + shootNamespace + "/" + shootName),
					},
				}

				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = bootstrapUsername
				csrObj.Spec.Groups = []string{bootstraptokenapi.BootstrapDefaultGroup}

				c = buildClientWithSAR(bootstrapUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())
				Expect(c.Create(ctx, bootstrapTokenSecret)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				// Verify the CSR was approved
				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateApproved))
				Expect(updatedCSR.Status.Conditions[0].Reason).To(Equal("AutoApproved"))
			})
		})

		When("CSR is requested by the self-hosted shoot itself (certificate renewal)", func() {
			var shootUsername string

			BeforeEach(func() {
				shootUsername = v1beta1constants.ShootUserNamePrefix + shootNamespace + ":" + shootName
			})

			It("should approve the csr when user has authorization for shootclient subresource", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = shootUsername
				csrObj.Spec.Groups = []string{v1beta1constants.ShootsGroup, "system:authenticated"}

				c = buildClientWithSAR(shootUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateApproved))
			})

			It("should result an error when user does not have authorization for shootclient subresource", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = shootUsername
				csrObj.Spec.Groups = []string{v1beta1constants.ShootsGroup}

				c = buildClientWithSAR("someone-else")
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).To(MatchError(ContainSubstring("SubjectAccessReview was not allowed")))

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(BeEmpty())
			})

			It("should deny the csr when it is requested by another shoot", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				otherShootUsername := v1beta1constants.ShootUserNamePrefix + shootNamespace + ":other-shoot"
				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = otherShootUsername
				csrObj.Spec.Groups = []string{v1beta1constants.ShootsGroup}

				c = buildClientWithSAR(otherShootUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})

			It("should deny the csr when the requester is not in the shoots group", func() {
				_, err := fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = shootUsername
				csrObj.Spec.Groups = []string{"system:authenticated"}

				c = buildClientWithSAR(shootUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})

			It("should deny a gardenadm client csr even if requested with the same identity", func() {
				gardenadmUsername := v1beta1constants.GardenadmUserNamePrefix + shootNamespace + ":" + shootName
				csrData, err := certutil.MakeCSR(privateKey, &pkix.Name{
					Organization: []string{v1beta1constants.ShootsGroup},
					CommonName:   gardenadmUsername,
				}, nil, nil)
				Expect(err).NotTo(HaveOccurred())
				csr.Spec.Request = csrData

				_, err = fakeCertificatesClient.Create(ctx, csr, metav1.CreateOptions{})
				Expect(err).NotTo(HaveOccurred())

				csrObj := csr.DeepCopy()
				csrObj.Spec.Username = gardenadmUsername
				csrObj.Spec.Groups = []string{v1beta1constants.ShootsGroup}

				c = buildClientWithSAR(gardenadmUsername)
				Expect(c.Create(ctx, csrObj)).To(Succeed())

				reconciler = &Reconciler{Client: c, CertificatesClient: fakeCertificatesClient}

				result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: csr.Name}})
				Expect(result).To(Equal(reconcile.Result{}))
				Expect(err).NotTo(HaveOccurred())

				updatedCSR, err := fakeCertificatesClient.Get(ctx, csr.Name, metav1.GetOptions{})
				Expect(err).NotTo(HaveOccurred())
				Expect(updatedCSR.Status.Conditions).To(HaveLen(1))
				Expect(updatedCSR.Status.Conditions[0].Type).To(Equal(certificatesv1.CertificateDenied))
			})
		})
	})
})
