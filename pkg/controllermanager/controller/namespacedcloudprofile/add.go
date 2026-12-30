// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package namespacedcloudprofile

import (
	"context"

	"github.com/go-logr/logr"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	"github.com/gardener/gardener/pkg/controllerutils"
	"github.com/gardener/gardener/pkg/controllerutils/mapper"
)

// ControllerName is the name of this controller.
const ControllerName = "namespacedcloudprofile"

// AddToManager adds Reconciler to the given manager.
func (r *Reconciler) AddToManager(mgr manager.Manager) error {
	if r.Client == nil {
		r.Client = mgr.GetClient()
	}
	if r.Recorder == nil {
		r.Recorder = mgr.GetEventRecorder(ControllerName + "-controller")
	}

	return builder.
		ControllerManagedBy(mgr).
		Named(ControllerName).
		For(&gardencorev1beta1.NamespacedCloudProfile{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: int(ptr.Deref(r.Config.ConcurrentSyncs, 0)),
			ReconciliationTimeout:   controllerutils.DefaultReconciliationTimeout,
		}).
		Watches(
			&gardencorev1beta1.CloudProfile{},
			handler.EnqueueRequestsFromMapFunc(r.MapCloudProfileToNamespacedCloudProfile(mgr.GetLogger().WithValues("controller", ControllerName))),
			builder.WithPredicates(r.CloudProfilePredicate()),
		).
		Complete(r)
}

// CloudProfilePredicate returns a predicate that triggers only when a CloudProfile's spec changes.
func (r *Reconciler) CloudProfilePredicate() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc:  func(_ event.CreateEvent) bool { return false },
		DeleteFunc:  func(_ event.DeleteEvent) bool { return false },
		GenericFunc: func(_ event.GenericEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			oldCloudProfile, ok := e.ObjectOld.(*gardencorev1beta1.CloudProfile)
			if !ok {
				return false
			}
			newCloudProfile, ok := e.ObjectNew.(*gardencorev1beta1.CloudProfile)
			if !ok {
				return false
			}
			return !apiequality.Semantic.DeepEqual(oldCloudProfile.Spec, newCloudProfile.Spec)
		},
	}
}

// MapCloudProfileToNamespacedCloudProfile is a handler.MapFunc for mapping a core.gardener.cloud/v1beta1.CloudProfile to core.gardener.cloud/v1beta1.NamespacedCloudProfile.
func (r *Reconciler) MapCloudProfileToNamespacedCloudProfile(log logr.Logger) handler.MapFunc {
	return func(ctx context.Context, obj client.Object) []reconcile.Request {
		cloudProfile, ok := obj.(*gardencorev1beta1.CloudProfile)
		if !ok {
			return nil
		}
		namespacedCloudProfileList, err := controllerutils.GetNamespacedCloudProfilesReferencingCloudProfile(ctx, r.Client, cloudProfile.Name)
		if err != nil {
			log.Error(err, "Failed to list NamespacedCloudProfiles referencing this CloudProfile", "cloudProfileName", cloudProfile.Name)
			return nil
		}
		return mapper.ObjectListToRequests(namespacedCloudProfileList)
	}
}
