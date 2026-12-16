// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shootstate_test

import (
	"context"
	"time"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/testing"
	"k8s.io/utils/clock"
	testclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	"github.com/gardener/gardener/pkg/api/extensions"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	. "github.com/gardener/gardener/pkg/utils/gardener/shootstate"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
)

var _ = Describe("ShootState", func() {

	var (
		ctx                   = context.TODO()
		controlPlaneNamespace = "shoot--my-project--my-shoot"

		fakeGardenClient client.Client
		fakeSeedClient   client.Client
		fakeClock        clock.Clock

		shoot      *gardencorev1beta1.Shoot
		shootState *gardencorev1beta1.ShootState
	)

	BeforeEach(func() {
		fakeGardenClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.GardenScheme).Build()
		// Starting with controller-runtime v0.22.0, the default object tracker does not work with resources which include
		// structs directly as pointer, e.g. *MachineConfiguration in Machine resource. Hence, use the old one instead.
		objectTracker := testing.NewObjectTracker(kubernetes.SeedScheme, scheme.Codecs.UniversalDecoder())
		fakeSeedClient = fakeclient.NewClientBuilder().WithScheme(kubernetes.SeedScheme).WithObjectTracker(objectTracker).Build()
		fakeClock = testclock.NewFakeClock(time.Now())

		shoot = &gardencorev1beta1.Shoot{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "my-shoot",
				Namespace: "garden-my-project",
			},
		}
		shootState = &gardencorev1beta1.ShootState{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "my-shoot",
				Namespace: "garden-my-project",
			},
		}
	})

	Describe("#Deploy", func() {
		It("should deploy an empty ShootState when there is nothing to persist", func() {
			Expect(Deploy(ctx, fakeClock, fakeGardenClient, fakeSeedClient, shoot, controlPlaneNamespace, true)).To(Succeed())
			Expect(fakeGardenClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
			Expect(shootState.Spec).To(Equal(gardencorev1beta1.ShootStateSpec{}))
			Expect(shootState.Annotations).To(HaveKeyWithValue("gardener.cloud/timestamp", fakeClock.Now().UTC().Format(time.RFC3339)))
		})

		Context("with data to backup", func() {
			var (
				existingGardenerData      = []gardencorev1beta1.GardenerResourceData{{Name: "some-data"}}
				existingExtensionsData    = []gardencorev1beta1.ExtensionResourceState{{Name: new("some-data")}}
				existingResourcesData     = []gardencorev1beta1.ResourceData{{Data: runtime.RawExtension{Raw: []byte("{}")}}}
				expectedSpec              gardencorev1beta1.ShootStateSpec
				cleanupMachineObjectsFunc func(ctx context.Context)
			)

			BeforeEach(func() {
				By("Create ShootState with some data")
				shootState.Spec.Gardener = append(shootState.Spec.Gardener, existingGardenerData...)
				shootState.Spec.Extensions = append(shootState.Spec.Extensions, existingExtensionsData...)
				shootState.Spec.Resources = append(shootState.Spec.Resources, existingResourcesData...)
				Expect(fakeGardenClient.Create(ctx, shootState)).To(Succeed())

				By("Creating Gardener data")
				Expect(fakeSeedClient.Create(ctx, newSecret("secret1", controlPlaneNamespace, true, true))).To(Succeed())
				Expect(fakeSeedClient.Create(ctx, newSecret("secret2", controlPlaneNamespace, false, true))).To(Succeed())
				Expect(fakeSeedClient.Create(ctx, newSecret("secret3", controlPlaneNamespace, true, false))).To(Succeed())
				Expect(fakeSeedClient.Create(ctx, newSecret("secret4", controlPlaneNamespace, true, false, func(s *corev1.Secret) {
					s.Immutable = new(true)
				}))).To(Succeed())
				Expect(fakeSeedClient.Create(ctx, newSecret("secret5", controlPlaneNamespace, true, false, func(s *corev1.Secret) {
					s.Type = corev1.SecretTypeTLS
				}))).To(Succeed())
				Expect(fakeSeedClient.Create(ctx, newSecret("secret6", controlPlaneNamespace, true, false, func(s *corev1.Secret) {
					s.Immutable = new(true)
					s.Type = corev1.SecretTypeTLS
				}))).To(Succeed())

				By("Creating extensions data")
				createExtensionObject(ctx, fakeSeedClient, "backupentry", controlPlaneNamespace, &extensionsv1alpha1.BackupEntry{}, &runtime.RawExtension{Raw: []byte(`{"name":"backupentry"}`)})
				createExtensionObject(ctx, fakeSeedClient, "containerruntime", controlPlaneNamespace, &extensionsv1alpha1.ContainerRuntime{}, &runtime.RawExtension{Raw: []byte(`{"name":"containerruntime"}`)})
				createExtensionObject(ctx, fakeSeedClient, "controlplane", controlPlaneNamespace, &extensionsv1alpha1.ControlPlane{Spec: extensionsv1alpha1.ControlPlaneSpec{}}, &runtime.RawExtension{Raw: []byte(`{"name":"controlplane"}`)})
				dnsRecordSpec := extensionsv1alpha1.DNSRecordSpec{Name: "api.example.com", RecordType: extensionsv1alpha1.DNSRecordTypeA, Values: []string{"1.2.3.4"}}
				createExtensionObject(ctx, fakeSeedClient, "dnsrecord", controlPlaneNamespace, &extensionsv1alpha1.DNSRecord{Spec: dnsRecordSpec}, &runtime.RawExtension{Raw: []byte(`{"name":"dnsrecord"}`)})
				createExtensionObject(ctx, fakeSeedClient, "extension", controlPlaneNamespace, &extensionsv1alpha1.Extension{}, &runtime.RawExtension{Raw: []byte(`{"name":"extension"}`)}, gardencorev1beta1.NamedResourceReference{Name: "resource-ref1", ResourceRef: autoscalingv1.CrossVersionObjectReference{Kind: "ConfigMap", APIVersion: "v1", Name: "extension-configmap"}})
				Expect(fakeSeedClient.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "extension-configmap", Namespace: controlPlaneNamespace}, Data: map[string]string{"some-data": "for-extension"}})).To(Succeed())
				createExtensionObject(ctx, fakeSeedClient, "infrastructure", controlPlaneNamespace, &extensionsv1alpha1.Infrastructure{}, &runtime.RawExtension{Raw: []byte(`{"name":"infrastructure"}`)})
				createExtensionObject(ctx, fakeSeedClient, "network", controlPlaneNamespace, &extensionsv1alpha1.Network{}, &runtime.RawExtension{Raw: []byte(`{"name":"network"}`)})
				createExtensionObject(ctx, fakeSeedClient, "osc", controlPlaneNamespace, &extensionsv1alpha1.OperatingSystemConfig{}, &runtime.RawExtension{Raw: []byte(`{"name":"osc"}`)})
				exposureSpec := extensionsv1alpha1.SelfHostedShootExposureSpec{Endpoints: []extensionsv1alpha1.ControlPlaneEndpoint{{
					NodeName:  "node-1",
					Addresses: []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: "10.0.0.1"}},
				}}}
				createExtensionObject(ctx, fakeSeedClient, "selfhostedshootexposure", controlPlaneNamespace, &extensionsv1alpha1.SelfHostedShootExposure{Spec: exposureSpec}, &runtime.RawExtension{Raw: []byte(`{"name":"selfhostedshootexposure"}`)})
				// DNSRecords and SelfHostedShootExposures being deleted are not persisted in the ShootState.
				deletingDNSRecord := &extensionsv1alpha1.DNSRecord{ObjectMeta: metav1.ObjectMeta{Name: "deleting", Namespace: controlPlaneNamespace, Finalizers: []string{"foo"}}}
				Expect(fakeSeedClient.Create(ctx, deletingDNSRecord)).To(Succeed())
				Expect(fakeSeedClient.Delete(ctx, deletingDNSRecord)).To(Succeed())

				dnsRecordSpecJSON := []byte(`{"name":"api.example.com","recordType":"A","secretRef":{},"type":"","values":["1.2.3.4"]}`)
				exposureSpecJSON := []byte(`{"endpoints":[{"addresses":[{"address":"10.0.0.1","type":"InternalIP"}],"nodeName":"node-1"}],"port":0,"type":""}`)
				createExtensionObject(ctx, fakeSeedClient, "worker", controlPlaneNamespace, &extensionsv1alpha1.Worker{}, &runtime.RawExtension{Raw: []byte(`{"name":"worker"}`)})
				// this extension object has no state, hence it should not be persisted in the ShootState
				createExtensionObject(ctx, fakeSeedClient, "osc2", controlPlaneNamespace, &extensionsv1alpha1.OperatingSystemConfig{}, nil)

				By("Creating machine data")
				cleanupMachineObjectsFunc = createMachineObjects(ctx, fakeSeedClient, controlPlaneNamespace)

				expectedSpec = gardencorev1beta1.ShootStateSpec{
					Gardener: []gardencorev1beta1.GardenerResourceData{
						{
							Name:   "secret1",
							Type:   "secret",
							Data:   runtime.RawExtension{Raw: []byte(`{"data":{"secret1":"c29tZS1kYXRh"},"type":"Opaque"}`)},
							Labels: map[string]string{"managed-by": "secrets-manager", "persist": "true"},
						},
						{
							Name:   "secret3",
							Type:   "secret",
							Data:   runtime.RawExtension{Raw: []byte(`{"data":{"secret3":"c29tZS1kYXRh"},"type":"Opaque"}`)},
							Labels: map[string]string{"persist": "true"},
						},
						{
							Name:   "secret4",
							Type:   "secret",
							Data:   runtime.RawExtension{Raw: []byte(`{"data":{"secret4":"c29tZS1kYXRh"},"immutable":true,"type":"Opaque"}`)},
							Labels: map[string]string{"persist": "true"},
						},
						{
							Name:   "secret5",
							Type:   "secret",
							Data:   runtime.RawExtension{Raw: []byte(`{"data":{"secret5":"c29tZS1kYXRh"},"type":"kubernetes.io/tls"}`)},
							Labels: map[string]string{"persist": "true"},
						},
						{
							Name:   "secret6",
							Type:   "secret",
							Data:   runtime.RawExtension{Raw: []byte(`{"data":{"secret6":"c29tZS1kYXRh"},"immutable":true,"type":"kubernetes.io/tls"}`)},
							Labels: map[string]string{"persist": "true"},
						},
						{
							Name: "machine-state",
							Type: "machine-state",
							Data: runtime.RawExtension{Raw: reencodeMachineState(`{"state":"H4sIAAAAAAAC/+yUPWv7MBDGv8vN8mAn/8XrP0unDkmnkuEqHcRFb0iXQgj67kWynaS0kJcWUtJ4sXR6Tjz80D1bMChXnaUZee02hixHaLegyrbOy0BedxIjtBMxqueUZc9bMMSokDELLRqCdmytInENolSjR5mP4so5riqzqXxwryT7damCALTWMXLnbLEQXbluX4WUBERPMp8ORv5rjFmdBDAZr5GpnO5tHfTIvdg6RYtjDSl/AiIjr4sljZEfPYXezlB48gqZFl12a9da555jYJqzwGh8IR0/3wTplqAtd6/rlKfVVIP4SigPsPjg3jpF4WEG7W5TdQpOJ3Y+LwFyHQJZnn9ovOQx1iPK+lKUTmV5/pXbv8HyNwBbJjHgaS7PvyaTndzz72sw058Y2uaP5l9PcBzaf9dBeRv510/piHJ6z78+/1J6DwAA//+Ak3pfGAoAAA=="}`)},
						},
						{
							Name: "dnsrecord-dnsrecord",
							Type: "extension-spec",
							Data: runtime.RawExtension{Raw: dnsRecordSpecJSON},
						},
						{
							Name: "selfhostedshootexposure-selfhostedshootexposure",
							Type: "extension-spec",
							Data: runtime.RawExtension{Raw: exposureSpecJSON},
						},
					},
					Extensions: []gardencorev1beta1.ExtensionResourceState{
						{
							Kind:  "BackupEntry",
							Name:  new("backupentry"),
							State: &runtime.RawExtension{Raw: []byte(`{"name":"backupentry"}`)},
						},
						{
							Kind:  "ContainerRuntime",
							Name:  new("containerruntime"),
							State: &runtime.RawExtension{Raw: []byte(`{"name":"containerruntime"}`)},
						},
						{
							Kind:  "ControlPlane",
							Name:  new("controlplane"),
							State: &runtime.RawExtension{Raw: []byte(`{"name":"controlplane"}`)},
						},
						{
							Kind:  "DNSRecord",
							Name:  new("dnsrecord"),
							State: &runtime.RawExtension{Raw: []byte(`{"name":"dnsrecord"}`)},
						},
						{
							Kind:  "Extension",
							Name:  new("extension"),
							State: &runtime.RawExtension{Raw: []byte(`{"name":"extension"}`)},
							Resources: []gardencorev1beta1.NamedResourceReference{{
								Name: "resource-ref1",
								ResourceRef: autoscalingv1.CrossVersionObjectReference{
									APIVersion: "v1",
									Kind:       "ConfigMap",
									Name:       "extension-configmap",
								},
							}},
						},
						{
							Kind:  "Infrastructure",
							Name:  new("infrastructure"),
							State: &runtime.RawExtension{Raw: []byte(`{"name":"infrastructure"}`)},
						},
						{
							Kind:  "Network",
							Name:  new("network"),
							State: &runtime.RawExtension{Raw: []byte(`{"name":"network"}`)},
						},
						{
							Kind:    "OperatingSystemConfig",
							Name:    new("osc"),
							Purpose: new(""),
							State:   &runtime.RawExtension{Raw: []byte(`{"name":"osc"}`)},
						},
						{
							Kind:  "SelfHostedShootExposure",
							Name:  new("selfhostedshootexposure"),
							State: &runtime.RawExtension{Raw: []byte(`{"name":"selfhostedshootexposure"}`)},
						},
						{
							Kind:  "Worker",
							Name:  new("worker"),
							State: &runtime.RawExtension{Raw: []byte(`{"name":"worker"}`)},
						},
					},
					Resources: []gardencorev1beta1.ResourceData{{
						CrossVersionObjectReference: autoscalingv1.CrossVersionObjectReference{
							APIVersion: "v1",
							Kind:       "ConfigMap",
							Name:       "extension-configmap",
						},
						Data: runtime.RawExtension{Raw: []byte(`{"apiVersion":"v1","data":{"some-data":"for-extension"},"kind":"ConfigMap","metadata":{"name":"extension-configmap","namespace":"shoot--my-project--my-shoot"}}`)},
					}},
				}
			})

			It("should compute the ShootState", func() {
				computed, err := Compute(ctx, fakeSeedClient, shoot, controlPlaneNamespace)
				Expect(err).NotTo(HaveOccurred())
				Expect(client.ObjectKeyFromObject(computed)).To(Equal(client.ObjectKeyFromObject(shoot)))
				Expect(computed.Spec).To(Equal(expectedSpec))
			})

			It("should compute the expected spec for both gardener and extensions data and overwrite the spec", func() {
				Expect(Deploy(ctx, fakeClock, fakeGardenClient, fakeSeedClient, shoot, controlPlaneNamespace, true)).To(Succeed())
				Expect(fakeGardenClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())
				Expect(shootState.Spec).To(Equal(expectedSpec))
			})

			It("should compute expected spec for both gardener and extension data and overwrite the spec with no longer existing machine resources", func() {
				Expect(Deploy(ctx, fakeClock, fakeGardenClient, fakeSeedClient, shoot, controlPlaneNamespace, true)).To(Succeed())

				cleanupMachineObjectsFunc(ctx)
				Expect(Deploy(ctx, fakeClock, fakeGardenClient, fakeSeedClient, shoot, controlPlaneNamespace, true)).To(Succeed())
				Expect(fakeGardenClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())

				gardenerResourceData := v1beta1helper.GardenerResourceDataList(shootState.Spec.Gardener)
				gardenerResourceData.Delete("machine-state")
				expectedSpec.Gardener = gardenerResourceData

				Expect(shootState.Spec).To(Equal(expectedSpec))
			})

			It("should compute the expected spec for both gardener and extensions data and keep existing data in the spec", func() {
				Expect(Deploy(ctx, fakeClock, fakeGardenClient, fakeSeedClient, shoot, controlPlaneNamespace, false)).To(Succeed())
				Expect(fakeGardenClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())

				expectedSpec.Gardener = append(existingGardenerData, expectedSpec.Gardener...)
				expectedSpec.Extensions = append(existingExtensionsData, expectedSpec.Extensions...)
				expectedSpec.Resources = append(existingResourcesData, expectedSpec.Resources...)
				Expect(shootState.Spec).To(Equal(expectedSpec))
			})

			It("should compute the expected spec for both gardener and extension data and keep existing data in the spec if machine resources were deleted", func() {
				Expect(Deploy(ctx, fakeClock, fakeGardenClient, fakeSeedClient, shoot, controlPlaneNamespace, false)).To(Succeed())

				cleanupMachineObjectsFunc(ctx)
				Expect(Deploy(ctx, fakeClock, fakeGardenClient, fakeSeedClient, shoot, controlPlaneNamespace, false)).To(Succeed())
				Expect(fakeGardenClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(Succeed())

				expectedSpec.Gardener = append(existingGardenerData, expectedSpec.Gardener...)
				expectedSpec.Extensions = append(existingExtensionsData, expectedSpec.Extensions...)
				expectedSpec.Resources = append(existingResourcesData, expectedSpec.Resources...)
				Expect(shootState.Spec).To(Equal(expectedSpec))
			})
		})
	})

	Describe("#Delete", func() {
		It("should do nothing when the shoot state does not exist", func() {
			Expect(Delete(ctx, fakeGardenClient, shoot)).To(Succeed())
		})

		It("should delete the shoot state", func() {
			Expect(fakeGardenClient.Create(ctx, shootState)).To(Succeed())
			Expect(Delete(ctx, fakeGardenClient, shoot)).To(Succeed())
			Expect(fakeGardenClient.Get(ctx, client.ObjectKeyFromObject(shootState), shootState)).To(BeNotFoundError())
		})
	})
})

// reencodeMachineState decompresses the given (gzip-compressed and base64-encoded) machine state and recompresses it with
// the current Go toolchain. The exact output of compress/gzip is not stable across Go versions (e.g. the flate encoder
// changed with Go 1.27), so the compressed bytes cannot be hardcoded without making the test toolchain-dependent.
// Re-encoding keeps the logical machine state pinned while producing bytes that match what Deploy computes at runtime.
func reencodeMachineState(state string) []byte {
	machineState, err := UnmarshalMachineState([]byte(state))
	ExpectWithOffset(1, err).NotTo(HaveOccurred())

	reencoded, err := MarshalMachineState(machineState)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())

	return reencoded
}

func newSecret(name, namespace string, withPersistLabel bool, withManagedByLabel bool, opts ...func(*corev1.Secret)) *corev1.Secret {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    map[string]string{},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{name: []byte("some-data")},
	}

	if withManagedByLabel {
		metav1.SetMetaDataLabel(&secret.ObjectMeta, "managed-by", "secrets-manager")
	}
	if withPersistLabel {
		metav1.SetMetaDataLabel(&secret.ObjectMeta, "persist", "true")
	}

	for _, opt := range opts {
		opt(secret)
	}

	return secret
}

func createExtensionObject(
	ctx context.Context,
	fakeSeedClient client.Client,
	name, namespace string,
	obj client.Object,
	state *runtime.RawExtension,
	namedResourceReferences ...gardencorev1beta1.NamedResourceReference,
) {
	acc, err := extensions.Accessor(obj)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())

	acc.SetName(name)
	acc.SetNamespace(namespace)
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, obj)).To(Succeed())

	patch := client.MergeFrom(obj.DeepCopyObject().(client.Object))
	acc.GetExtensionStatus().SetState(state)
	acc.GetExtensionStatus().SetResources(namedResourceReferences)
	ExpectWithOffset(1, fakeSeedClient.Patch(ctx, obj, patch)).To(Succeed())
}

func createMachineObjects(
	ctx context.Context,
	fakeSeedClient client.Client,
	namespace string,
) func(ctx context.Context) {
	machineDeployment1 := &machinev1alpha1.MachineDeployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "deploy1",
			Namespace: namespace,
		},
		Spec: machinev1alpha1.MachineDeploymentSpec{Replicas: 3},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machineDeployment1)).To(Succeed())

	machineSet1 := &machinev1alpha1.MachineSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "deploy1-set1",
			Namespace:       namespace,
			OwnerReferences: []metav1.OwnerReference{{Kind: "MachineDeployment", Name: machineDeployment1.Name}},
			Annotations:     map[string]string{"some": "annotation"},
		},
		Status: machinev1alpha1.MachineSetStatus{
			Replicas:      1234,
			ReadyReplicas: 5678,
		},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machineSet1)).To(Succeed())

	machineSet2 := &machinev1alpha1.MachineSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "deploy1-set2",
			Namespace:   namespace,
			Labels:      map[string]string{"name": machineDeployment1.Name},
			Annotations: map[string]string{"some": "annotation"},
		},
		Status: machinev1alpha1.MachineSetStatus{
			Replicas:      1234,
			ReadyReplicas: 5678,
		},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machineSet2)).To(Succeed())

	machine1 := &machinev1alpha1.Machine{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "deploy1-set1-machine1",
			Namespace:       namespace,
			OwnerReferences: []metav1.OwnerReference{{Kind: "MachineSet", Name: machineSet1.Name}},
			Labels:          map[string]string{"node": "nodename"},
			Annotations:     map[string]string{"some": "annotation"},
		},
		Status: machinev1alpha1.MachineStatus{
			CurrentStatus: machinev1alpha1.CurrentStatus{TimeoutActive: true},
		},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machine1)).To(Succeed())

	machine2 := &machinev1alpha1.Machine{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "deploy1-set2-machine2",
			Namespace:   namespace,
			Labels:      map[string]string{"name": machineDeployment1.Name},
			Annotations: map[string]string{"some": "annotation"},
		},
		Spec: machinev1alpha1.MachineSpec{ProviderID: "provider-id"},
		Status: machinev1alpha1.MachineStatus{
			CurrentStatus: machinev1alpha1.CurrentStatus{TimeoutActive: true},
		},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machine2)).To(Succeed())

	machine3 := &machinev1alpha1.Machine{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "deploy1-set2-machine3",
			Namespace:       namespace,
			OwnerReferences: []metav1.OwnerReference{{Kind: "MachineSet", Name: machineSet2.Name}},
		},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machine3)).To(Succeed())

	machineDeployment2 := &machinev1alpha1.MachineDeployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "deploy2",
			Namespace: namespace,
		},
		Spec: machinev1alpha1.MachineDeploymentSpec{Replicas: 3},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machineDeployment2)).To(Succeed())

	machineSet3 := &machinev1alpha1.MachineSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "deploy2-set3",
			Namespace:       namespace,
			OwnerReferences: []metav1.OwnerReference{{Kind: "MachineDeployment", Name: machineDeployment2.Name}},
			Annotations:     map[string]string{"some": "annotation"},
		},
		Status: machinev1alpha1.MachineSetStatus{
			Replicas:      1234,
			ReadyReplicas: 5678,
		},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machineSet3)).To(Succeed())

	machineSet4 := &machinev1alpha1.MachineSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "deploy2-set4",
			Namespace:   namespace,
			Labels:      map[string]string{"name": machineDeployment2.Name},
			Annotations: map[string]string{"some": "annotation"},
		},
		Status: machinev1alpha1.MachineSetStatus{
			Replicas:      1234,
			ReadyReplicas: 5678,
		},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machineSet4)).To(Succeed())

	machine4 := &machinev1alpha1.Machine{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "deploy2-set3-machine4",
			Namespace:       namespace,
			OwnerReferences: []metav1.OwnerReference{{Kind: "MachineSet", Name: machineSet3.Name}},
			Labels:          map[string]string{"node": "nodename"},
			Annotations:     map[string]string{"some": "annotation"},
		},
		Status: machinev1alpha1.MachineStatus{
			CurrentStatus: machinev1alpha1.CurrentStatus{TimeoutActive: true},
		},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machine4)).To(Succeed())

	machine5 := &machinev1alpha1.Machine{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "deploy2-set4-machine5",
			Namespace:   namespace,
			Labels:      map[string]string{"name": machineDeployment2.Name},
			Annotations: map[string]string{"some": "annotation"},
		},
		Spec: machinev1alpha1.MachineSpec{ProviderID: "provider-id"},
		Status: machinev1alpha1.MachineStatus{
			CurrentStatus: machinev1alpha1.CurrentStatus{TimeoutActive: true},
		},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machine5)).To(Succeed())

	machineDeployment3 := &machinev1alpha1.MachineDeployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "deploy3",
			Namespace: namespace,
		},
		Spec: machinev1alpha1.MachineDeploymentSpec{Replicas: 3},
	}
	ExpectWithOffset(1, fakeSeedClient.Create(ctx, machineDeployment3)).To(Succeed())

	objectsToDelete := []client.Object{
		machineDeployment1, machineDeployment2, machineDeployment3, machineSet1, machineSet2, machineSet3, machineSet4, machine1, machine2, machine3, machine4, machine5,
	}
	return func(ctx context.Context) {
		for _, obj := range objectsToDelete {
			ExpectWithOffset(1, fakeSeedClient.Delete(ctx, obj)).To(Succeed())
		}
	}
}
