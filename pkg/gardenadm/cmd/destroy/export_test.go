// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package destroy

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
)

var (
	// RemoveNodeLabelsFromMachineState is exported for testing.
	RemoveNodeLabelsFromMachineState = removeNodeLabelsFromMachineState
	// CheckMachineClasses is exported for testing.
	CheckMachineClasses = checkMachineClasses
	// CurrentShootFromCluster is exported for testing.
	CurrentShootFromCluster = currentShootFromCluster
	// ReadDNSRecordsAndExposure is exported for testing.
	ReadDNSRecordsAndExposure = readDNSRecordsAndExposure
	// HasExtension is exported for testing.
	HasExtension = hasExtension
	// AddExtension is exported for testing.
	AddExtension = addExtension
	// RemoveExtension is exported for testing.
	RemoveExtension = removeExtension
	// SetExtensionSpec is exported for testing.
	SetExtensionSpec = setExtensionSpec
	// GetExtensionSpec is exported for testing.
	GetExtensionSpec = getExtensionSpec
	// ShootStateSecretName is exported for testing.
	ShootStateSecretName = shootStateSecretName
)

// ShootStateStore is exported for testing.
type ShootStateStore = shootStateStore

// NewShootStateStore returns a shootStateStore for the given ShootState. Exported for testing.
func NewShootStateStore(c client.Client, namespace string, shootState *gardencorev1beta1.ShootState) *ShootStateStore {
	return &shootStateStore{client: c, namespace: namespace, shootState: shootState}
}

// Load is exported for testing.
func (s *shootStateStore) Load(ctx context.Context) (*gardencorev1beta1.ShootState, error) {
	return s.load(ctx)
}

// Save is exported for testing.
func (s *shootStateStore) Save(ctx context.Context) error { return s.save(ctx) }

// Contains is exported for testing.
func (s *shootStateStore) Contains(kind, name string) bool { return s.contains(kind, name) }

// Remove is exported for testing.
func (s *shootStateStore) Remove(ctx context.Context, kind, name string) error {
	return s.remove(ctx, kind, name)
}
