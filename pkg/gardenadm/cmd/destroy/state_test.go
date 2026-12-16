// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package destroy_test

import (
	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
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

var _ = Describe("State", func() {
	const namespace = "shoot--garden--root"

	var fakeClient client.Client

	BeforeEach(func() {
		fakeClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).Build()
	})

	Describe("shootStateStore", func() {
		var shootState *gardencorev1beta1.ShootState

		BeforeEach(func() {
			raw, err := shootstate.MarshalMachineState(&shootstate.MachineState{MachineDeployments: map[string]*shootstate.MachineDeploymentState{
				"worker": {Replicas: 1},
			}})
			Expect(err).NotTo(HaveOccurred())

			shootState = &gardencorev1beta1.ShootState{
				// The TypeMeta is set when the ShootState is decoded.
				TypeMeta:   metav1.TypeMeta{APIVersion: "core.gardener.cloud/v1beta1", Kind: "ShootState"},
				ObjectMeta: metav1.ObjectMeta{Name: "root", Namespace: "garden"},
				Spec: gardencorev1beta1.ShootStateSpec{
					Gardener: []gardencorev1beta1.GardenerResourceData{{Name: "machine-state", Type: "machine-state", Data: runtime.RawExtension{Raw: raw}}},
				},
			}
			AddExtension(shootState, "Infrastructure", "root")
			AddExtension(shootState, "Worker", "root")
		})

		It("should return nil if the secret doesn't exist", func(ctx SpecContext) {
			Expect(NewShootStateStore(fakeClient, namespace, nil).Load(ctx)).To(BeNil())
		})

		It("should store the ShootState and remove the deleted objects from it", func(ctx SpecContext) {
			store := NewShootStateStore(fakeClient, namespace, shootState)
			Expect(store.Save(ctx)).To(Succeed())

			secret := &corev1.Secret{}
			Expect(fakeClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ShootStateSecretName}, secret)).To(Succeed())
			Expect(secret.Type).To(Equal(corev1.SecretTypeOpaque))
			Expect(string(secret.Data["shootstate.yaml"])).To(And(
				ContainSubstring("apiVersion: core.gardener.cloud/v1beta1\n"),
				ContainSubstring("kind: ShootState\n"),
			))

			loaded, err := NewShootStateStore(fakeClient, namespace, nil).Load(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded).To(Equal(shootState))

			Expect(store.Contains("Worker", "root")).To(BeTrue())
			Expect(store.Remove(ctx, "Worker", "root")).To(Succeed())
			Expect(store.Contains("Worker", "root")).To(BeFalse())
			Expect(store.Contains("Infrastructure", "root")).To(BeTrue())

			loaded, err = NewShootStateStore(fakeClient, namespace, nil).Load(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(HasExtension(loaded, "Worker", "root")).To(BeFalse())
			Expect(HasExtension(loaded, "Infrastructure", "root")).To(BeTrue())
			// The machine state is removed together with the Worker.
			Expect(loaded.Spec.Gardener).To(BeEmpty())
		})
	})

	Describe("extension entries", func() {
		var shootState *gardencorev1beta1.ShootState

		BeforeEach(func() {
			shootState = &gardencorev1beta1.ShootState{Spec: gardencorev1beta1.ShootStateSpec{
				Extensions: []gardencorev1beta1.ExtensionResourceState{{
					Kind:  "Infrastructure",
					Name:  new("root"),
					State: &runtime.RawExtension{Raw: []byte(`{"foo":"bar"}`)},
				}},
				Gardener: []gardencorev1beta1.GardenerResourceData{{Name: "secret", Type: "secret"}},
			}}
		})

		It("should add entries only for missing extension resources", func() {
			AddExtension(shootState, "Infrastructure", "root")
			AddExtension(shootState, "Worker", "root")

			Expect(shootState.Spec.Extensions).To(HaveLen(2))
			// The state of existing entries is kept.
			Expect(shootState.Spec.Extensions[0].State).NotTo(BeNil())
			Expect(shootState.Spec.Extensions[1].Kind).To(Equal("Worker"))
			Expect(shootState.Spec.Extensions[1].Name).To(HaveValue(Equal("root")))
			Expect(shootState.Spec.Extensions[1].State).To(BeNil())
		})

		It("should remove the entry and the spec of an extension resource", func() {
			shootState.Spec.Extensions = append(shootState.Spec.Extensions, gardencorev1beta1.ExtensionResourceState{Kind: "DNSRecord", Name: new("root-external")})
			shootState.Spec.Gardener = append(shootState.Spec.Gardener, gardencorev1beta1.GardenerResourceData{
				Name: shootstate.ExtensionSpecDataName("DNSRecord", "root-external"),
				Type: "extension-spec",
				Data: runtime.RawExtension{Raw: []byte(`{"recordType":"A","values":["1.2.3.4"]}`)},
			})

			spec := &extensionsv1alpha1.DNSRecordSpec{}
			Expect(shootstate.GetExtensionSpec(shootState, "DNSRecord", "root-external", spec)).To(BeTrue())

			RemoveExtension(shootState, "DNSRecord", "root-external")

			Expect(HasExtension(shootState, "DNSRecord", "root-external")).To(BeFalse())
			Expect(shootstate.GetExtensionSpec(shootState, "DNSRecord", "root-external", spec)).To(BeFalse())
			Expect(HasExtension(shootState, "Infrastructure", "root")).To(BeTrue())
			Expect(shootState.Spec.Gardener).To(ConsistOf(HaveField("Name", "secret")))
		})
	})

	Describe("#CheckMachineClasses", func() {
		var shootState *gardencorev1beta1.ShootState

		newMachineDeployment := func(name, class string) *machinev1alpha1.MachineDeployment {
			return &machinev1alpha1.MachineDeployment{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
				Spec: machinev1alpha1.MachineDeploymentSpec{Template: machinev1alpha1.MachineTemplateSpec{
					Spec: machinev1alpha1.MachineSpec{Class: machinev1alpha1.ClassSpec{Name: class}},
				}},
			}
		}

		BeforeEach(func() {
			raw, err := shootstate.MarshalMachineState(&shootstate.MachineState{MachineDeployments: map[string]*shootstate.MachineDeploymentState{
				"worker-z1": {
					Replicas: 1,
					MachineSets: []machinev1alpha1.MachineSet{{Spec: machinev1alpha1.MachineSetSpec{Template: machinev1alpha1.MachineTemplateSpec{
						Spec: machinev1alpha1.MachineSpec{Class: machinev1alpha1.ClassSpec{Name: "worker-z1-abc"}},
					}}}},
					Machines: []machinev1alpha1.Machine{{
						ObjectMeta: metav1.ObjectMeta{Name: "machine"},
						Spec:       machinev1alpha1.MachineSpec{Class: machinev1alpha1.ClassSpec{Name: "worker-z1-abc"}},
					}},
				},
				// MachineDeployments without machines are not checked.
				"empty-z1": {},
			}})
			Expect(err).NotTo(HaveOccurred())

			shootState = &gardencorev1beta1.ShootState{Spec: gardencorev1beta1.ShootStateSpec{Gardener: []gardencorev1beta1.GardenerResourceData{
				{Name: "machine-state", Type: "machine-state", Data: runtime.RawExtension{Raw: raw}},
			}}}
		})

		It("should succeed if the restored MachineDeployments reference the MachineClasses of the machines", func(ctx SpecContext) {
			Expect(fakeClient.Create(ctx, newMachineDeployment("worker-z1", "worker-z1-abc"))).To(Succeed())

			Expect(CheckMachineClasses(ctx, fakeClient, namespace, shootState)).To(Succeed())
		})

		It("should fail if a restored MachineDeployment references another MachineClass", func(ctx SpecContext) {
			Expect(fakeClient.Create(ctx, newMachineDeployment("worker-z1", "worker-z1-def"))).To(Succeed())

			Expect(CheckMachineClasses(ctx, fakeClient, namespace, shootState)).To(MatchError(And(
				ContainSubstring("restored MachineDeployment worker-z1 references MachineClass worker-z1-def, but its machines use [worker-z1-abc]"),
				ContainSubstring("would roll the machines"),
			)))
		})

		It("should fail if a MachineDeployment with machines was not restored", func(ctx SpecContext) {
			Expect(CheckMachineClasses(ctx, fakeClient, namespace, shootState)).To(MatchError(ContainSubstring("MachineDeployment worker-z1 with 1 machine(s) in the ShootState was not restored")))
		})

		It("should succeed without machine state", func(ctx SpecContext) {
			Expect(CheckMachineClasses(ctx, fakeClient, namespace, &gardencorev1beta1.ShootState{})).To(Succeed())
		})
	})
})
