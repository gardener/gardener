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

	Describe("stateStore", func() {
		var (
			shoot      *gardencorev1beta1.Shoot
			shootState *gardencorev1beta1.ShootState
		)

		BeforeEach(func() {
			shoot = &gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Name: "root", Namespace: "garden"}}
			shootState = &gardencorev1beta1.ShootState{ObjectMeta: metav1.ObjectMeta{Name: "root", Namespace: "garden"}}
		})

		It("should report no state if the secret doesn't exist", func(ctx SpecContext) {
			deleted, found, err := NewStateStore(fakeClient, namespace, nil, nil).Load(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeFalse())
			Expect(deleted).To(BeEmpty())
		})

		It("should save and load the state including the deleted objects", func(ctx SpecContext) {
			store := NewStateStore(fakeClient, namespace, shoot, shootState)
			Expect(store.Save(ctx)).To(Succeed())
			Expect(store.IsDeleted("Worker/root")).To(BeFalse())

			Expect(store.MarkDeleted(ctx, "Worker/root")).To(Succeed())
			Expect(store.MarkDeleted(ctx, "Worker/root")).To(Succeed())
			Expect(store.MarkDeleted(ctx, "Infrastructure/root")).To(Succeed())
			Expect(store.IsDeleted("Worker/root")).To(BeTrue())

			deleted, found, err := NewStateStore(fakeClient, namespace, nil, nil).Load(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(deleted).To(Equal([]string{"Worker/root", "Infrastructure/root"}))

			secret := &corev1.Secret{}
			Expect(fakeClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: StateSecretName}, secret)).To(Succeed())
			Expect(secret.Type).To(Equal(corev1.SecretTypeOpaque))
		})

		It("should keep the machine state of the ShootState", func(ctx SpecContext) {
			raw, err := shootstate.MarshalMachineState(&shootstate.MachineState{MachineDeployments: map[string]*shootstate.MachineDeploymentState{
				"worker": {Replicas: 1},
			}})
			Expect(err).NotTo(HaveOccurred())
			shootState.Spec.Gardener = []gardencorev1beta1.GardenerResourceData{{Name: "machine-state", Type: "machine-state", Data: runtime.RawExtension{Raw: raw}}}

			Expect(NewStateStore(fakeClient, namespace, shoot, shootState).Save(ctx)).To(Succeed())

			_, found, err := NewStateStore(fakeClient, namespace, nil, nil).Load(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
		})

		It("should fail if the stored state is incomplete", func(ctx SpecContext) {
			Expect(fakeClient.Create(ctx, &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: StateSecretName},
				Data:       map[string][]byte{"state": []byte(`{}`)},
			})).To(Succeed())

			_, _, err := NewStateStore(fakeClient, namespace, nil, nil).Load(ctx)
			Expect(err).To(MatchError(ContainSubstring("is incomplete")))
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
