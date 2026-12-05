// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/gardener/gardener/cmd/internal/migration"
)

func runMigrations(ctx context.Context, c client.Client, log logr.Logger) manager.RunnableFunc {
	return func(context.Context) error {
		// TODO(DobromirNPeev): Remove this migration after Gardener v1.159 has been released.
		if err := migration.RemoveVPAInPlaceUpdatesMutatedLabel(ctx, c, log); err != nil {
			return err
		}

		return nil
	}
}
