// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package serviceaccountexternalidentity

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/utils/clock"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	"github.com/gardener/gardener/pkg/controllerutils"
)

// ControllerName is the name of this controller.
const ControllerName = "token-requestor-service-account-external-identity"

// AddToManager adds Reconciler to the given manager.
func (r *Reconciler) AddToManager(mgr manager.Manager) error {
	if r.Client == nil {
		r.Client = mgr.GetClient()
	}
	if r.Clock == nil {
		r.Clock = clock.RealClock{}
	}
	if r.JitterFunc == nil {
		r.JitterFunc = wait.Jitter
	}

	return builder.
		ControllerManagedBy(mgr).
		Named(ControllerName).
		For(&operatorv1alpha1.ServiceAccountExternalIdentity{}).
		Owns(&corev1.ServiceAccount{}).
		Owns(&corev1.Secret{}).
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(MapSecretToServiceAccountExternalIdentity), builder.WithPredicates(predicate.NewPredicateFuncs(func(obj client.Object) bool {
			return obj.GetLabels()[operatorv1alpha1.LabelKeyPurpose] == operatorv1alpha1.LabelPurposeServiceAccountExternalIdentityTokenRequestor
		}))).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: int(ptr.Deref(r.Config.ConcurrentSyncs, 0)),
			ReconciliationTimeout:   controllerutils.DefaultReconciliationTimeout,
		}).
		Complete(r)
}

// MapSecretToServiceAccountExternalIdentity maps Secrets referencing a ServiceAccountExternalIdentity to it.
func MapSecretToServiceAccountExternalIdentity(_ context.Context, obj client.Object) []reconcile.Request {
	name, namespace := obj.GetAnnotations()[operatorv1alpha1.AnnotationServiceAccountExternalIdentityName], obj.GetAnnotations()[operatorv1alpha1.AnnotationServiceAccountExternalIdentityNamespace]
	if name == "" || namespace != obj.GetNamespace() {
		return nil
	}

	return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: name, Namespace: namespace}}}
}
