// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package tokenrequestor

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/controllerutils"
)

// ControllerName is the name of the controller.
const ControllerName = "token-requestor"

// AddToManager adds Reconciler to the given manager.
func (r *Reconciler) AddToManager(mgr manager.Manager, sourceCluster, targetCluster cluster.Cluster) error {
	if r.SourceClient == nil {
		r.SourceClient = sourceCluster.GetClient()
	}
	if r.TargetClient == nil {
		r.TargetClient = targetCluster.GetClient()
	}
	if len(r.CAData) == 0 {
		if caFile := targetCluster.GetConfig().CAFile; caFile != "" {
			// The target cluster's CA may be referenced via a file (e.g. the operator's virtual
			// garden client), in which case there is no inline CA data.
			r.CAFile = caFile
		} else {
			r.CAData = targetCluster.GetConfig().CAData
		}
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
		For(&corev1.Secret{}, builder.WithPredicates(r.SecretPredicate())).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: r.ConcurrentSyncs,
			ReconciliationTimeout:   controllerutils.DefaultReconciliationTimeout,
		}).
		Complete(r)
}

// SecretPredicate is the predicate for secrets.
func (r *Reconciler) SecretPredicate() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc:  func(e event.CreateEvent) bool { return r.isRelevantSecret(e.Object) },
		UpdateFunc:  func(e event.UpdateEvent) bool { return r.isRelevantSecretUpdate(e.ObjectOld, e.ObjectNew) },
		DeleteFunc:  func(e event.DeleteEvent) bool { return r.isRelevantSecret(e.Object) },
		GenericFunc: func(_ event.GenericEvent) bool { return false },
	}
}

func (r *Reconciler) isRelevantSecret(obj client.Object) bool {
	secret, ok := obj.(*corev1.Secret)
	if !ok {
		return false
	}
	if secret.Labels == nil || secret.Labels[resourcesv1alpha1.ResourceManagerPurpose] != resourcesv1alpha1.LabelPurposeTokenRequest {
		return false
	}
	if len(r.Classes) == 0 {
		return true
	}
	for _, class := range r.Classes {
		if secret.Labels[resourcesv1alpha1.ResourceManagerClass] == class {
			return true
		}
	}
	return false
}

func (r *Reconciler) isRelevantSecretUpdate(oldObj, newObj client.Object) bool {
	return r.isRelevantSecret(newObj) || r.isRelevantSecret(oldObj)
}
