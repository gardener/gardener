// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package destroy

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/utils/gardener/shootstate"
)

const (
	// shootStateSecretName is the name of the secret in the control plane namespace of the bootstrap cluster that stores
	// the ShootState used by `gardenadm destroy`.
	shootStateSecretName = "gardenadm-destroy" // #nosec G101 -- Secret name, not a credential.
	// shootStateSecretDataKey is the data key of the ShootState in the secret.
	shootStateSecretDataKey = "shootstate"
	// dataTypeExtensionSpec is the type of the entries in the gardener data of the ShootState that contain the spec of an
	// extension resource. It is used for the DNSRecords and the SelfHostedShootExposure, whose specs are required for
	// restoring them, but are not part of the ShootState.
	dataTypeExtensionSpec = "extension-spec"
)

// shootStateStore stores the ShootState used by `gardenadm destroy` in the bootstrap cluster. The ShootState is stored
// before any object is restored, and the entries of the deleted objects are removed from it. Hence, it always contains
// what still needs to be destroyed, and a re-run (e.g., after a failure) continues where the previous run stopped.
// Otherwise, a re-run would restore and recreate the objects (e.g., machines) that the previous run already deleted, and
// it couldn't compute the ShootState from the shoot cluster anymore once its machines are gone.
// It is safe for concurrent use by the flow tasks.
type shootStateStore struct {
	client    client.Client
	namespace string

	lock       sync.Mutex
	shootState *gardencorev1beta1.ShootState
}

// load reads the ShootState from the bootstrap cluster. It returns nil if no ShootState is stored.
func (s *shootStateStore) load(ctx context.Context) (*gardencorev1beta1.ShootState, error) {
	secret := &corev1.Secret{}
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: s.namespace, Name: shootStateSecretName}, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed reading ShootState of a previous run from secret %s/%s: %w", s.namespace, shootStateSecretName, err)
	}

	shootState := &gardencorev1beta1.ShootState{}
	if err := json.Unmarshal(secret.Data[shootStateSecretDataKey], shootState); err != nil {
		return nil, fmt.Errorf("failed decoding ShootState of a previous run from secret %s/%s: %w", s.namespace, shootStateSecretName, err)
	}

	return shootState, nil
}

// save stores the ShootState in the bootstrap cluster.
func (s *shootStateStore) save(ctx context.Context) error {
	s.lock.Lock()
	defer s.lock.Unlock()

	return s.saveLocked(ctx)
}

func (s *shootStateStore) saveLocked(ctx context.Context) error {
	data, err := json.Marshal(s.shootState)
	if err != nil {
		return fmt.Errorf("failed encoding ShootState: %w", err)
	}

	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: s.namespace, Name: shootStateSecretName}}
	if err := s.client.Get(ctx, client.ObjectKeyFromObject(secret), secret); err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("failed reading secret %s: %w", client.ObjectKeyFromObject(secret), err)
		}

		secret.Type = corev1.SecretTypeOpaque
		secret.Data = map[string][]byte{shootStateSecretDataKey: data}
		if err := s.client.Create(ctx, secret); err != nil {
			return fmt.Errorf("failed storing ShootState in secret %s: %w", client.ObjectKeyFromObject(secret), err)
		}
		return nil
	}

	patch := client.MergeFrom(secret.DeepCopy())
	secret.Data = map[string][]byte{shootStateSecretDataKey: data}
	if err := s.client.Patch(ctx, secret, patch); err != nil {
		return fmt.Errorf("failed storing ShootState in secret %s: %w", client.ObjectKeyFromObject(secret), err)
	}
	return nil
}

// contains returns true if the extension resource with the given kind and name still needs to be destroyed.
func (s *shootStateStore) contains(kind, name string) bool {
	s.lock.Lock()
	defer s.lock.Unlock()

	return hasExtension(s.shootState, kind, name)
}

// remove removes the extension resource with the given kind and name from the stored ShootState after it has been
// deleted.
func (s *shootStateStore) remove(ctx context.Context, kind, name string) error {
	s.lock.Lock()
	defer s.lock.Unlock()

	removeExtension(s.shootState, kind, name)
	return s.saveLocked(ctx)
}

// hasExtension returns true if the ShootState contains an entry for the extension resource with the given kind and name.
func hasExtension(shootState *gardencorev1beta1.ShootState, kind, name string) bool {
	return slices.ContainsFunc(shootState.Spec.Extensions, func(e gardencorev1beta1.ExtensionResourceState) bool {
		return e.Kind == kind && ptr.Deref(e.Name, "") == name
	})
}

// addExtension adds an entry without state for the extension resource with the given kind and name to the ShootState,
// unless it already contains one. The ShootState only contains the extension resources with a state or resources, but
// `gardenadm destroy` requires an entry for each extension resource it destroys, so that a missing entry means that it
// has already been deleted.
func addExtension(shootState *gardencorev1beta1.ShootState, kind, name string) {
	if !hasExtension(shootState, kind, name) {
		shootState.Spec.Extensions = append(shootState.Spec.Extensions, gardencorev1beta1.ExtensionResourceState{Kind: kind, Name: &name})
	}
}

// removeExtension removes the entries of the extension resource with the given kind and name from the ShootState,
// including its stored spec and, for the Worker, the machine state.
func removeExtension(shootState *gardencorev1beta1.ShootState, kind, name string) {
	shootState.Spec.Extensions = slices.DeleteFunc(shootState.Spec.Extensions, func(e gardencorev1beta1.ExtensionResourceState) bool {
		return e.Kind == kind && ptr.Deref(e.Name, "") == name
	})

	gardenerData := v1beta1helper.GardenerResourceDataList(shootState.Spec.Gardener)
	gardenerData.Delete(extensionSpecDataName(kind, name))
	if kind == extensionsv1alpha1.WorkerResource {
		gardenerData.Delete(v1beta1constants.DataTypeMachineState)
	}
	shootState.Spec.Gardener = gardenerData
}

func extensionSpecDataName(kind, name string) string {
	return strings.ToLower(kind) + "-" + name
}

// setExtensionSpec stores the given spec of the extension resource with the given kind and name in the gardener data of
// the ShootState.
func setExtensionSpec(shootState *gardencorev1beta1.ShootState, kind, name string, spec any) error {
	raw, err := json.Marshal(spec)
	if err != nil {
		return fmt.Errorf("failed encoding spec of %s %s: %w", kind, name, err)
	}

	gardenerData := v1beta1helper.GardenerResourceDataList(shootState.Spec.Gardener)
	gardenerData.Upsert(&gardencorev1beta1.GardenerResourceData{
		Name: extensionSpecDataName(kind, name),
		Type: dataTypeExtensionSpec,
		Data: runtime.RawExtension{Raw: raw},
	})
	shootState.Spec.Gardener = gardenerData
	return nil
}

// getExtensionSpec reads the spec of the extension resource with the given kind and name from the gardener data of the
// ShootState into the given spec. It returns false if the ShootState doesn't contain it.
func getExtensionSpec(shootState *gardencorev1beta1.ShootState, kind, name string, spec any) (bool, error) {
	gardenerData := v1beta1helper.GardenerResourceDataList(shootState.Spec.Gardener)
	data := gardenerData.Get(extensionSpecDataName(kind, name))
	if data == nil {
		return false, nil
	}

	if err := json.Unmarshal(data.Data.Raw, spec); err != nil {
		return false, fmt.Errorf("failed decoding spec of %s %s: %w", kind, name, err)
	}
	return true, nil
}

// deletionStarted returns true if the given object exists in the bootstrap cluster and is being deleted, e.g., because a
// previous run failed while deleting it. Such objects must not be restored again, but only deleted.
func deletionStarted(ctx context.Context, c client.Client, obj client.Object) (bool, error) {
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return false, nil
		}
		return false, fmt.Errorf("failed reading %T %s: %w", obj, client.ObjectKeyFromObject(obj), err)
	}

	return obj.GetDeletionTimestamp() != nil, nil
}

// checkMachineClasses verifies that the MachineDeployments restored by the Worker extension reference the same
// MachineClasses as the machines in the machine state. Otherwise, machine-controller-manager would roll the
// MachineDeployments and create new machines before deleting them, e.g., when the Shoot in the config directory differs
// from the running shoot cluster (Kubernetes version, machine image, credentials rotation). It also verifies that all
// MachineDeployments with machines have been restored, as the machines of the others would not be deleted.
// The check runs before machine-controller-manager is deployed, so that no machine is created or deleted if it fails.
func checkMachineClasses(ctx context.Context, c client.Client, namespace string, shootState *gardencorev1beta1.ShootState) error {
	var machineState *shootstate.MachineState
	for _, data := range shootState.Spec.Gardener {
		if data.Type != v1beta1constants.DataTypeMachineState {
			continue
		}

		var err error
		if machineState, err = shootstate.UnmarshalMachineState(data.Data.Raw); err != nil {
			return fmt.Errorf("failed unmarshalling machine state: %w", err)
		}
	}
	if machineState == nil {
		return nil
	}

	machineDeploymentList := &machinev1alpha1.MachineDeploymentList{}
	if err := c.List(ctx, machineDeploymentList, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("failed listing MachineDeployments: %w", err)
	}

	for _, name := range sets.List(sets.KeySet(machineState.MachineDeployments)) {
		machineDeploymentState := machineState.MachineDeployments[name]
		if machineDeploymentState == nil || len(machineDeploymentState.Machines) == 0 {
			continue
		}

		idx := slices.IndexFunc(machineDeploymentList.Items, func(machineDeployment machinev1alpha1.MachineDeployment) bool {
			return machineDeployment.Name == name
		})
		if idx == -1 {
			return fmt.Errorf("MachineDeployment %s with %d machine(s) in the ShootState was not restored, so its machines "+
				"would not be deleted: the worker pools of the Shoot must match the running shoot cluster", name, len(machineDeploymentState.Machines))
		}

		wantedClasses := sets.New[string]()
		for _, machineSet := range machineDeploymentState.MachineSets {
			wantedClasses.Insert(machineSet.Spec.Template.Spec.Class.Name)
		}
		for _, machine := range machineDeploymentState.Machines {
			wantedClasses.Insert(machine.Spec.Class.Name)
		}
		wantedClasses.Delete("")

		if actual := machineDeploymentList.Items[idx].Spec.Template.Spec.Class.Name; wantedClasses.Len() > 0 && !wantedClasses.Has(actual) {
			return fmt.Errorf("restored MachineDeployment %s references MachineClass %s, but its machines use %v: "+
				"machine-controller-manager would roll the machines instead of only deleting them. The Shoot used by "+
				"`gardenadm destroy` doesn't match the running shoot cluster (e.g., Kubernetes version, machine image, or "+
				"credentials rotation), use --shoot-kubeconfig or update the manifests in the config directory",
				name, actual, sets.List(wantedClasses))
		}
	}

	return nil
}
