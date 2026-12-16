// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package destroy_test

import (
	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	. "github.com/gardener/gardener/pkg/gardenadm/cmd/destroy"
	"github.com/gardener/gardener/pkg/utils/gardener/shootstate"
)

var _ = Describe("Shoot", func() {
	Describe("#RemoveNodeLabelsFromMachineState", func() {
		It("should remove the node label from the machines", func() {
			raw, err := shootstate.MarshalMachineState(&shootstate.MachineState{
				MachineDeployments: map[string]*shootstate.MachineDeploymentState{
					"worker": {
						Replicas: 1,
						Machines: []machinev1alpha1.Machine{{ObjectMeta: metav1.ObjectMeta{
							Name:   "machine",
							Labels: map[string]string{"node": "machine", "name": "worker"},
						}}},
					},
				},
			})
			Expect(err).NotTo(HaveOccurred())

			shootState := &gardencorev1beta1.ShootState{Spec: gardencorev1beta1.ShootStateSpec{Gardener: []gardencorev1beta1.GardenerResourceData{
				{Name: "secret", Type: "secret", Data: runtime.RawExtension{Raw: []byte(`{"foo":"bar"}`)}},
				{Name: "machine-state", Type: "machine-state", Data: runtime.RawExtension{Raw: raw}},
			}}}

			Expect(RemoveNodeLabelsFromMachineState(shootState)).To(Succeed())

			Expect(shootState.Spec.Gardener[0].Data.Raw).To(Equal([]byte(`{"foo":"bar"}`)))
			machineState, err := shootstate.UnmarshalMachineState(shootState.Spec.Gardener[1].Data.Raw)
			Expect(err).NotTo(HaveOccurred())
			Expect(machineState.MachineDeployments["worker"].Machines).To(ConsistOf(
				HaveField("ObjectMeta.Labels", Equal(map[string]string{"name": "worker"})),
			))
		})

		It("should succeed without machine state", func() {
			Expect(RemoveNodeLabelsFromMachineState(&gardencorev1beta1.ShootState{})).To(Succeed())
		})
	})

	Describe("#CurrentShootFromCluster", func() {
		var (
			fakeShootClient client.Client
			shoot           *gardencorev1beta1.Shoot
		)

		BeforeEach(func(ctx SpecContext) {
			fakeShootClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
			shoot = &gardencorev1beta1.Shoot{
				ObjectMeta: metav1.ObjectMeta{Name: "root", Namespace: "garden", Labels: map[string]string{"foo": "bar"}},
				Spec:       gardencorev1beta1.ShootSpec{Kubernetes: gardencorev1beta1.Kubernetes{Version: "1.33.0"}},
				Status:     gardencorev1beta1.ShootStatus{TechnicalID: "shoot--garden--root"},
			}

			Expect(fakeShootClient.Create(ctx, &extensionsv1alpha1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: "kube-system"},
				Spec: extensionsv1alpha1.ClusterSpec{Shoot: runtime.RawExtension{Raw: []byte(`{
"apiVersion":"core.gardener.cloud/v1beta1","kind":"Shoot",
"metadata":{"name":"root","namespace":"garden-other"},
"spec":{"kubernetes":{"version":"1.34.1"}},
"status":{"technicalID":"other","credentials":{"rotation":{"certificateAuthorities":{"phase":"Completed"}}}}
}`)}},
			})).To(Succeed())
		})

		It("should return the Shoot with the spec and the credentials rotation status of the Cluster", func(ctx SpecContext) {
			current, err := CurrentShootFromCluster(ctx, fakeShootClient, "kube-system", shoot)
			Expect(err).NotTo(HaveOccurred())

			Expect(current.ObjectMeta).To(Equal(shoot.ObjectMeta))
			Expect(current.Spec.Kubernetes.Version).To(Equal("1.34.1"))
			Expect(current.Status.TechnicalID).To(Equal("shoot--garden--root"))
			Expect(current.Status.Credentials.Rotation.CertificateAuthorities.Phase).To(Equal(gardencorev1beta1.RotationCompleted))
			// The given Shoot is not changed.
			Expect(shoot.Spec.Kubernetes.Version).To(Equal("1.33.0"))
		})

		It("should fail if the Cluster belongs to another Shoot", func(ctx SpecContext) {
			shoot.Name = "other"
			_, err := CurrentShootFromCluster(ctx, fakeShootClient, "kube-system", shoot)
			Expect(err).To(MatchError(ContainSubstring(`cluster "kube-system" belongs to Shoot "root", but the config directory contains Shoot "other"`)))
		})

		It("should fail if the Cluster doesn't exist", func(ctx SpecContext) {
			_, err := CurrentShootFromCluster(ctx, fakeShootClient, "shoot--garden--root", shoot)
			Expect(err).To(MatchError(ContainSubstring(`failed reading Cluster "shoot--garden--root"`)))
		})
	})

	Describe("#ReadDNSRecordsAndExposure", func() {
		var (
			fakeShootClient client.Client
			shoot           *gardencorev1beta1.Shoot
			shootState      *gardencorev1beta1.ShootState
		)

		BeforeEach(func() {
			fakeShootClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
			shoot = &gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Name: "root", Namespace: "garden"}}
			shootState = &gardencorev1beta1.ShootState{}
		})

		It("should not change the ShootState if the objects don't exist", func(ctx SpecContext) {
			Expect(ReadDNSRecordsAndExposure(ctx, fakeShootClient, shoot, shootState)).To(Succeed())
			Expect(shootState).To(Equal(&gardencorev1beta1.ShootState{}))
		})

		It("should add the DNSRecords and the exposure with their specs to the ShootState", func(ctx SpecContext) {
			Expect(fakeShootClient.Create(ctx, &extensionsv1alpha1.DNSRecord{
				ObjectMeta: metav1.ObjectMeta{Name: "root-external", Namespace: "kube-system"},
				Spec:       extensionsv1alpha1.DNSRecordSpec{RecordType: extensionsv1alpha1.DNSRecordTypeA, Values: []string{"1.2.3.4"}},
			})).To(Succeed())
			Expect(fakeShootClient.Create(ctx, &extensionsv1alpha1.DNSRecord{
				ObjectMeta: metav1.ObjectMeta{Name: "root-internal", Namespace: "kube-system"},
				Spec:       extensionsv1alpha1.DNSRecordSpec{RecordType: extensionsv1alpha1.DNSRecordTypeA, Values: []string{"10.0.0.1"}},
			})).To(Succeed())
			Expect(fakeShootClient.Create(ctx, &extensionsv1alpha1.SelfHostedShootExposure{
				ObjectMeta: metav1.ObjectMeta{Name: "root", Namespace: "kube-system"},
				Spec:       extensionsv1alpha1.SelfHostedShootExposureSpec{Endpoints: []extensionsv1alpha1.ControlPlaneEndpoint{{NodeName: "node-1"}}},
			})).To(Succeed())

			Expect(ReadDNSRecordsAndExposure(ctx, fakeShootClient, shoot, shootState)).To(Succeed())

			Expect(HasExtension(shootState, "DNSRecord", "root-external")).To(BeTrue())
			Expect(HasExtension(shootState, "DNSRecord", "root-internal")).To(BeTrue())
			Expect(HasExtension(shootState, "SelfHostedShootExposure", "root")).To(BeTrue())

			dnsRecordSpec := &extensionsv1alpha1.DNSRecordSpec{}
			Expect(GetExtensionSpec(shootState, "DNSRecord", "root-external", dnsRecordSpec)).To(BeTrue())
			Expect(dnsRecordSpec.RecordType).To(Equal(extensionsv1alpha1.DNSRecordTypeA))
			Expect(dnsRecordSpec.Values).To(Equal([]string{"1.2.3.4"}))
			Expect(GetExtensionSpec(shootState, "DNSRecord", "root-internal", dnsRecordSpec)).To(BeTrue())
			Expect(dnsRecordSpec.Values).To(Equal([]string{"10.0.0.1"}))

			exposureSpec := &extensionsv1alpha1.SelfHostedShootExposureSpec{}
			Expect(GetExtensionSpec(shootState, "SelfHostedShootExposure", "root", exposureSpec)).To(BeTrue())
			Expect(exposureSpec.Endpoints).To(Equal([]extensionsv1alpha1.ControlPlaneEndpoint{{NodeName: "node-1"}}))
		})
	})
})
