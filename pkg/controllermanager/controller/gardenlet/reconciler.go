// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package gardenlet

import (
	"context"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	controllermanagerconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/controllermanager/v1alpha1"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	seedmanagementv1alpha1 "github.com/gardener/gardener/pkg/apis/seedmanagement/v1alpha1"
	gardenletutils "github.com/gardener/gardener/pkg/utils/gardener/gardenlet"
)

// Reconciler sets the controlling owner reference on `Gardenlet` resources. A `Gardenlet` for a self-hosted shoot is
// owned by its `Shoot` (same namespace), every other `Gardenlet` is owned by its `Seed` (cluster-scoped).
type Reconciler struct {
	Client          client.Client
	Config          controllermanagerconfigv1alpha1.GardenletControllerConfiguration
	GardenNamespace string
}

// Reconcile sets the controlling owner reference on the `Gardenlet` resource.
func (r *Reconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	gardenlet := &seedmanagementv1alpha1.Gardenlet{}
	if err := r.Client.Get(ctx, request.NamespacedName, gardenlet); err != nil {
		if apierrors.IsNotFound(err) {
			log.V(1).Info("Object is gone, stop reconciling")
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, fmt.Errorf("error retrieving object from store: %w", err)
	}

	if gardenlet.DeletionTimestamp != nil {
		return reconcile.Result{}, nil
	}

	var (
		owner                 client.Object
		ownerGroupVersionKind schema.GroupVersionKind
	)

	// A `Gardenlet` for a self-hosted shoot carries the `self-hosted-shoot-` name prefix and lives in the `Shoot`'s
	// namespace. Every other `Gardenlet` (including those for managed seeds) is owned by its cluster-scoped `Seed`.
	if shootName, ok := strings.CutPrefix(gardenlet.Name, gardenletutils.ResourcePrefixSelfHostedShoot); ok {
		owner = &gardencorev1beta1.Shoot{ObjectMeta: metav1.ObjectMeta{Namespace: gardenlet.Namespace, Name: shootName}}
		ownerGroupVersionKind = gardencorev1beta1.SchemeGroupVersion.WithKind("Shoot")
	} else {
		owner = &gardencorev1beta1.Seed{ObjectMeta: metav1.ObjectMeta{Name: gardenlet.Name}}
		ownerGroupVersionKind = gardencorev1beta1.SchemeGroupVersion.WithKind("Seed")
	}

	if err := r.Client.Get(ctx, client.ObjectKeyFromObject(owner), owner); err != nil {
		if apierrors.IsNotFound(err) {
			// The owner does not exist (yet), e.g. because the Gardenlet was created before its Seed got registered.
			// A watch on the owner re-enqueues the Gardenlet once it appears.
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, fmt.Errorf("error retrieving owner from store: %w", err)
	}

	if metav1.IsControlledBy(gardenlet, owner) {
		return reconcile.Result{}, nil
	}

	log.Info("Setting controlling owner reference", "ownerGroupVersionKind", ownerGroupVersionKind, "owner", client.ObjectKeyFromObject(owner))
	patch := client.MergeFrom(gardenlet.DeepCopy())
	gardenlet.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(owner, ownerGroupVersionKind)}
	return reconcile.Result{}, r.Client.Patch(ctx, gardenlet, patch)
}
