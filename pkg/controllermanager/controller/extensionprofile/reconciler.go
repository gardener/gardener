// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package extensionprofile

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	controllermanagerconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/controllermanager/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
)

// Reconciler reconciles ExtensionProfiles and computes the classification of their versions.
type Reconciler struct {
	Client client.Client
	Config controllermanagerconfigv1alpha1.ExtensionProfileControllerConfiguration
	Clock  clock.Clock
}

// Reconcile performs the main reconciliation logic.
func (r *Reconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	extensionProfile := &gardencorev1beta1.ExtensionProfile{}
	if err := r.Client.Get(ctx, request.NamespacedName, extensionProfile); err != nil {
		if apierrors.IsNotFound(err) {
			log.V(1).Info("Object is gone, stop reconciling")
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, fmt.Errorf("error retrieving object from store: %w", err)
	}

	if extensionProfile.DeletionTimestamp != nil {
		return reconcile.Result{}, nil
	}

	if err := r.patchStatusVersions(ctx, extensionProfile); err != nil {
		return reconcile.Result{}, fmt.Errorf("failed to patch ExtensionProfile status versions: %w", err)
	}

	return reconcile.Result{
		RequeueAfter: v1beta1helper.DurationUntilNextExtensionVersionTransition(&extensionProfile.Spec, r.Clock.Now()),
	}, nil
}

// patchStatusVersions computes the status classification of all component versions from their lifecycle.
func (r *Reconciler) patchStatusVersions(ctx context.Context, extensionProfile *gardencorev1beta1.ExtensionProfile) error {
	extensionProfileBefore := extensionProfile.DeepCopy()
	extensionProfile.Status.Components = nil

	for _, component := range extensionProfile.Spec.Components {
		componentStatus := gardencorev1beta1.ExtensionProfileComponentStatus{
			Name:     component.Name,
			Versions: make([]gardencorev1beta1.ExpirableVersionStatus, 0, len(component.Versions)),
		}

		for _, version := range component.Versions {
			componentStatus.Versions = append(componentStatus.Versions, gardencorev1beta1.ExpirableVersionStatus{
				Version:        version.Version,
				Classification: v1beta1helper.CurrentLifecycleClassification(v1beta1helper.ExtensionVersionToExpirableVersion(version)),
			})
		}

		extensionProfile.Status.Components = append(extensionProfile.Status.Components, componentStatus)
	}

	if equality.Semantic.DeepEqual(extensionProfileBefore, extensionProfile) {
		return nil
	}
	return r.Client.Status().Patch(ctx, extensionProfile, client.MergeFrom(extensionProfileBefore))
}
