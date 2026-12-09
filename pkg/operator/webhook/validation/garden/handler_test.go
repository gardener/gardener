// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package garden_test

import (
	"context"
	"fmt"
	"net/http"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	operatorclient "github.com/gardener/gardener/pkg/operator/client"
	. "github.com/gardener/gardener/pkg/operator/webhook/validation/garden"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("Handler", func() {
	var (
		ctx = context.Background()
		log = logr.Discard()

		fakeClient client.Client
		handler    *Handler
		garden     *operatorv1alpha1.Garden
	)

	BeforeEach(func() {
		fakeClient = fakeclient.NewClientBuilder().WithScheme(operatorclient.RuntimeScheme).Build()
		handler = &Handler{Logger: log, RuntimeClient: fakeClient}
		garden = &operatorv1alpha1.Garden{
			Spec: operatorv1alpha1.GardenSpec{
				RuntimeCluster: operatorv1alpha1.RuntimeCluster{
					Ingress: operatorv1alpha1.Ingress{
						Domains: []operatorv1alpha1.DNSDomain{{Name: "ingress.bar.com"}},
					},
					Networking: operatorv1alpha1.RuntimeNetworking{
						Pods:     []string{"10.1.0.0/16"},
						Services: []string{"10.2.0.0/16"},
					},
				},
				VirtualCluster: operatorv1alpha1.VirtualCluster{
					DNS: operatorv1alpha1.DNS{
						Domains: []operatorv1alpha1.DNSDomain{{Name: "virtual-garden.local.gardener.cloud"}},
					},
					Kubernetes: operatorv1alpha1.Kubernetes{
						Version: "1.33.3",
					},
					Networking: operatorv1alpha1.Networking{
						Services: []string{"100.64.0.0/13"},
					},
				},
			},
		}
	})

	Describe("#ValidateCreate", func() {
		It("should return success if there are no errors", func() {
			warning, err := handler.ValidateCreate(ctx, garden)
			Expect(warning).To(BeNil())
			Expect(err).To(Succeed())
		})

		It("should return an error if there are validation errors", func() {
			metav1.SetMetaDataAnnotation(&garden.ObjectMeta, "gardener.cloud/operation", "rotate-credentials-complete")

			warnings, err := handler.ValidateCreate(ctx, garden)
			Expect(warnings).To(BeNil())

			statusError, ok := err.(*apierrors.StatusError)
			Expect(ok).To(BeTrue())
			Expect(statusError.Status().Code).To(Equal(int32(http.StatusUnprocessableEntity)))
			Expect(statusError.Status().Reason).To(Equal(metav1.StatusReasonInvalid))
		})

		It("should return an error if there is already another Garden resource", func() {
			garden2 := garden.DeepCopy()
			garden2.SetName("garden2")
			Expect(fakeClient.Create(ctx, garden2)).To(Succeed())

			warnings, err := handler.ValidateCreate(ctx, garden)
			Expect(warnings).To(BeNil())

			statusError, ok := err.(*apierrors.StatusError)
			Expect(ok).To(BeTrue())
			Expect(statusError.Status().Code).To(Equal(int32(http.StatusBadRequest)))
			Expect(statusError.Status().Message).To(ContainSubstring("there can be only one operator.gardener.cloud/v1alpha1.Garden resource in the system at a time"))
		})

		Context("forbidden finalizers", func() {
			test := func(finalizer string) {
				It("should return error", func() {
					garden.Finalizers = append([]string{"some-finalizer", "random"}, finalizer)

					warnings, err := handler.ValidateCreate(ctx, garden)
					Expect(warnings).To(BeNil())

					statusError, ok := err.(*apierrors.StatusError)
					Expect(ok).To(BeTrue())
					Expect(statusError.Status().Code).To(Equal(int32(http.StatusBadRequest)))
					Expect(statusError.Status().Message).To(Equal(fmt.Sprintf(`finalizer "%s" cannot be added on creation`, finalizer)))
				})
			}

			Context("reference-protection", func() {
				test("gardener.cloud/reference-protection")
			})

			Context("operator", func() {
				test("gardener.cloud/operator")
			})
		})
	})

	Describe("#ValidateUpdate", func() {
		It("should return success if there are no errors", func() {
			warnings, err := handler.ValidateUpdate(ctx, garden, garden)
			Expect(warnings).To(BeNil())
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return an error if there are validation errors", func() {
			oldGarden := garden.DeepCopy()
			metav1.SetMetaDataAnnotation(&garden.ObjectMeta, "gardener.cloud/operation", "rotate-credentials-complete")

			warnings, err := handler.ValidateUpdate(ctx, oldGarden, garden)
			Expect(warnings).To(BeNil())

			statusError, ok := err.(*apierrors.StatusError)
			Expect(ok).To(BeTrue())
			Expect(statusError.Status().Code).To(Equal(int32(http.StatusUnprocessableEntity)))
			Expect(statusError.Status().Reason).To(Equal(metav1.StatusReasonInvalid))
		})

		It("should not be possible to remove the high availability setting once set", func() {
			oldGarden := garden.DeepCopy()
			oldGarden.Spec.VirtualCluster.ControlPlane = &operatorv1alpha1.ControlPlane{HighAvailability: &operatorv1alpha1.HighAvailability{}}

			warnings, err := handler.ValidateUpdate(ctx, oldGarden, garden)
			Expect(warnings).To(BeNil())

			statusError, ok := err.(*apierrors.StatusError)
			Expect(ok).To(BeTrue())
			Expect(statusError.Status().Code).To(Equal(int32(http.StatusUnprocessableEntity)))
			Expect(statusError.Status().Reason).To(Equal(metav1.StatusReasonInvalid))
		})
	})

	Describe("backup credentials", func() {
		BeforeEach(func() {
			garden.Spec.VirtualCluster.ETCD = &operatorv1alpha1.ETCD{Main: &operatorv1alpha1.ETCDMain{Backup: &operatorv1alpha1.Backup{
				Provider:       "gcp",
				CredentialsRef: &autoscalingv1.CrossVersionObjectReference{APIVersion: "operator.gardener.cloud/v1alpha1", Kind: "ServiceAccountExternalIdentity", Name: "backup"},
			}}}
		})

		createServiceAccountExternalIdentity := func(targetSystemType string) {
			Expect(fakeClient.Create(ctx, &operatorv1alpha1.ServiceAccountExternalIdentity{
				ObjectMeta: metav1.ObjectMeta{Name: "backup", Namespace: "garden"},
				Spec: operatorv1alpha1.ServiceAccountExternalIdentitySpec{
					Audiences:    []string{"audience"},
					TargetSystem: securityv1alpha1.TargetSystem{Type: targetSystemType},
				},
			})).To(Succeed())
		}

		It("should allow a ServiceAccountExternalIdentity of the same type", func() {
			createServiceAccountExternalIdentity("gcp")

			Expect(handler.ValidateCreate(ctx, garden)).Error().NotTo(HaveOccurred())
		})

		It("should forbid a ServiceAccountExternalIdentity of a different type", func() {
			createServiceAccountExternalIdentity("aws")

			_, err := handler.ValidateCreate(ctx, garden)
			Expect(err).To(BeForbiddenError())
			Expect(err).To(MatchError(ContainSubstring(`backup of type "gcp" cannot use ServiceAccountExternalIdentity of type "aws"`)))
		})

		It("should allow a ServiceAccountExternalIdentity which does not exist yet", func() {
			Expect(handler.ValidateCreate(ctx, garden)).Error().NotTo(HaveOccurred())
		})

		It("should not check Secrets", func() {
			garden.Spec.VirtualCluster.ETCD.Main.Backup.CredentialsRef = &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "backup"}

			Expect(handler.ValidateCreate(ctx, garden)).Error().NotTo(HaveOccurred())
		})

		It("should forbid updating to a ServiceAccountExternalIdentity of a different type", func() {
			createServiceAccountExternalIdentity("aws")
			oldGarden := garden.DeepCopy()
			oldGarden.Spec.VirtualCluster.ETCD.Main.Backup.CredentialsRef = &autoscalingv1.CrossVersionObjectReference{APIVersion: "v1", Kind: "Secret", Name: "backup"}

			_, err := handler.ValidateUpdate(ctx, oldGarden, garden)
			Expect(err).To(BeForbiddenError())
		})
	})

	Describe("#ValidateDelete", func() {
		It("should prevent deletion if it was not confirmed", func() {
			warning, err := handler.ValidateDelete(ctx, garden)
			Expect(warning).To(BeNil())
			Expect(err).To(MatchError(ContainSubstring(`must have a "confirmation.gardener.cloud/deletion" annotation to delete`)))
		})

		It("should allow deletion if it was confirmed", func() {
			metav1.SetMetaDataAnnotation(&garden.ObjectMeta, "confirmation.gardener.cloud/deletion", "true")

			warning, err := handler.ValidateDelete(ctx, garden)
			Expect(warning).To(BeNil())
			Expect(err).To(Succeed())
		})
	})
})
