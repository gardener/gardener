// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package destroy

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
)

var (
	// RemoveNodeLabelsFromMachineState is exported for testing.
	RemoveNodeLabelsFromMachineState = removeNodeLabelsFromMachineState
	// CheckMachineClasses is exported for testing.
	CheckMachineClasses = checkMachineClasses
	// CurrentShootFromCluster is exported for testing.
	CurrentShootFromCluster = currentShootFromCluster
	// StateSecretName is exported for testing.
	StateSecretName = stateSecretName
)

// DNSRecordValues is exported for testing.
type DNSRecordValues = dnsRecordValues

// ReadDNSRecordsAndExposure calls readDNSRecordsAndExposure and returns the read values. Exported for testing.
func ReadDNSRecordsAndExposure(ctx context.Context, c client.Reader, shoot *gardencorev1beta1.Shoot) (map[string]DNSRecordValues, []extensionsv1alpha1.ControlPlaneEndpoint, error) {
	st := &state{}
	err := readDNSRecordsAndExposure(ctx, c, shoot, st)
	return st.DNSRecords, st.SelfHostedShootExposureEndpoints, err
}

// StateStore is exported for testing.
type StateStore = stateStore

// NewStateStore returns a stateStore with a new state for the given Shoot and ShootState. Exported for testing.
func NewStateStore(c client.Client, namespace string, shoot *gardencorev1beta1.Shoot, shootState *gardencorev1beta1.ShootState) *StateStore {
	return &stateStore{client: c, namespace: namespace, state: &state{Shoot: shoot, ShootState: shootState}}
}

// Save is exported for testing.
func (s *stateStore) Save(ctx context.Context) error { return s.save(ctx) }

// MarkDeleted is exported for testing.
func (s *stateStore) MarkDeleted(ctx context.Context, key string) error {
	return s.markDeleted(ctx, key)
}

// IsDeleted is exported for testing.
func (s *stateStore) IsDeleted(key string) bool { return s.isDeleted(key) }

// Load loads the state and returns the deleted keys and whether a state was found. Exported for testing.
func (s *stateStore) Load(ctx context.Context) ([]string, bool, error) {
	st, err := s.load(ctx)
	if err != nil || st == nil {
		return nil, false, err
	}
	return st.Deleted, true, nil
}
