// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package destroy

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	machinev1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"github.com/gardener/gardener/pkg/utils/gardener/shootstate"
)

const (
	// stateSecretName is the name of the secret in the control plane namespace of the bootstrap cluster that stores the
	// state of `gardenadm destroy`.
	stateSecretName = "gardenadm-destroy" // #nosec G101 -- Secret name, not a credential.
	// stateSecretDataKey is the data key of the state in the secret.
	stateSecretDataKey = "state"
)

// state is the state of `gardenadm destroy`. It is stored in the bootstrap cluster before any object is restored, so
// that a re-run continues where a previous run stopped. Otherwise, a re-run would restore and recreate the objects (e.g.,
// machines) that the previous run already deleted, and it couldn't compute the ShootState from the shoot cluster anymore
// once its machines are gone.
type state struct {
	// Shoot is the effective Shoot, i.e., the Shoot from the config directory with the spec of the running shoot cluster
	// if it was computed from the shoot cluster.
	Shoot *gardencorev1beta1.Shoot `json:"shoot"`
	// ShootState is the ShootState used for restoring the objects.
	ShootState *gardencorev1beta1.ShootState `json:"shootState"`
	// FromShootCluster is true if the state was read from the running shoot cluster (--shoot-kubeconfig).
	FromShootCluster bool `json:"fromShootCluster,omitempty"`
	// DNSRecords contains the record types and values of the DNSRecords in the shoot cluster by name.
	DNSRecords map[string]dnsRecordValues `json:"dnsRecords,omitempty"`
	// SelfHostedShootExposureEndpoints contains the endpoints of the SelfHostedShootExposure in the shoot cluster. It is
	// nil if the shoot cluster has no SelfHostedShootExposure.
	SelfHostedShootExposureEndpoints []extensionsv1alpha1.ControlPlaneEndpoint `json:"selfHostedShootExposureEndpoints,omitempty"`
	// Deleted contains the keys of the objects that have already been deleted (see objectKey).
	Deleted []string `json:"deleted,omitempty"`
}

type dnsRecordValues struct {
	RecordType extensionsv1alpha1.DNSRecordType `json:"recordType"`
	Values     []string                         `json:"values"`
}

// objectKey returns the key of the given extension object in state.Deleted.
func objectKey(kind, name string) string {
	return kind + "/" + name
}

// stateStore loads and saves the state in the bootstrap cluster. It is safe for concurrent use by the flow tasks.
type stateStore struct {
	client    client.Client
	namespace string

	lock  sync.Mutex
	state *state
}

// load reads the state from the bootstrap cluster. It returns nil if no state is stored.
func (s *stateStore) load(ctx context.Context) (*state, error) {
	secret := &corev1.Secret{}
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: s.namespace, Name: stateSecretName}, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed reading state of a previous run from secret %s/%s: %w", s.namespace, stateSecretName, err)
	}

	st := &state{}
	if err := json.Unmarshal(secret.Data[stateSecretDataKey], st); err != nil {
		return nil, fmt.Errorf("failed decoding state of a previous run from secret %s/%s: %w", s.namespace, stateSecretName, err)
	}
	if st.Shoot == nil || st.ShootState == nil {
		return nil, fmt.Errorf("state of a previous run in secret %s/%s is incomplete, delete the secret to start over", s.namespace, stateSecretName)
	}

	return st, nil
}

// save stores the current state in the bootstrap cluster.
func (s *stateStore) save(ctx context.Context) error {
	s.lock.Lock()
	defer s.lock.Unlock()

	return s.saveLocked(ctx)
}

func (s *stateStore) saveLocked(ctx context.Context) error {
	data, err := json.Marshal(s.state)
	if err != nil {
		return fmt.Errorf("failed encoding state: %w", err)
	}

	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: s.namespace, Name: stateSecretName}}
	if err := s.client.Get(ctx, client.ObjectKeyFromObject(secret), secret); err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("failed reading secret %s: %w", client.ObjectKeyFromObject(secret), err)
		}

		secret.Type = corev1.SecretTypeOpaque
		secret.Data = map[string][]byte{stateSecretDataKey: data}
		if err := s.client.Create(ctx, secret); err != nil {
			return fmt.Errorf("failed storing state in secret %s: %w", client.ObjectKeyFromObject(secret), err)
		}
		return nil
	}

	patch := client.MergeFrom(secret.DeepCopy())
	secret.Data = map[string][]byte{stateSecretDataKey: data}
	if err := s.client.Patch(ctx, secret, patch); err != nil {
		return fmt.Errorf("failed storing state in secret %s: %w", client.ObjectKeyFromObject(secret), err)
	}
	return nil
}

// isDeleted returns true if the object with the given key has already been deleted.
func (s *stateStore) isDeleted(key string) bool {
	s.lock.Lock()
	defer s.lock.Unlock()

	return slices.Contains(s.state.Deleted, key)
}

// markDeleted records that the object with the given key has been deleted.
func (s *stateStore) markDeleted(ctx context.Context, key string) error {
	s.lock.Lock()
	defer s.lock.Unlock()

	if slices.Contains(s.state.Deleted, key) {
		return nil
	}
	s.state.Deleted = append(s.state.Deleted, key)

	return s.saveLocked(ctx)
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
