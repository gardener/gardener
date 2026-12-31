// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package workloadidentity

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/utils/clock"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	securityv1alpha1constants "github.com/gardener/gardener/pkg/apis/security/v1alpha1/constants"
	securityclientset "github.com/gardener/gardener/pkg/client/security/clientset/versioned"
	"github.com/gardener/gardener/pkg/controllerutils"
)

// ControllerName is the name of the controller.
const ControllerName = "token-requestor-workload-identity"

// AddToManager adds Reconciler to the given manager.
func (r *Reconciler) AddToManager(mgr manager.Manager, sourceCluster, targetCluster cluster.Cluster) error {
	if r.SeedClient == nil {
		r.SeedClient = sourceCluster.GetClient()
	}
	if r.GardenClient == nil {
		r.GardenClient = targetCluster.GetClient()
	}
	if r.Clock == nil {
		r.Clock = clock.RealClock{}
	}
	if r.JitterFunc == nil {
		r.JitterFunc = wait.Jitter
	}
	if r.GardenNamespace == "" {
		r.GardenNamespace = v1beta1constants.GardenNamespace
	}

	if r.GardenSecurityClient == nil {
		var err error

		r.GardenSecurityClient, err = securityclientset.NewForConfig(targetCluster.GetConfig())
		if err != nil {
			return fmt.Errorf("could not create securityV1Alpha1Client: %w", err)
		}
	}

	return builder.
		ControllerManagedBy(mgr).
		Named(ControllerName).
		For(&corev1.Secret{}, builder.WithPredicates(r.SecretPredicate())).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: int(ptr.Deref(r.Config.ConcurrentSyncs, 0)),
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
	if r.IsResponsibleForNamespace != nil && !r.IsResponsibleForNamespace(secret.Namespace) {
		return false
	}
	// Secrets of ServiceAccountExternalIdentities carry the same purpose label for compatibility with extensions, but
	// their tokens are maintained by gardener-operator, e.g., when the garden runtime cluster is also a seed cluster.
	return secret.Labels[securityv1alpha1constants.LabelPurpose] == securityv1alpha1constants.LabelPurposeWorkloadIdentityTokenRequestor &&
		secret.Labels[operatorv1alpha1.LabelKeyPurpose] != operatorv1alpha1.LabelPurposeServiceAccountExternalIdentityTokenRequestor
}

func (r *Reconciler) isRelevantSecretUpdate(oldObj, newObj client.Object) bool {
	return r.isRelevantSecret(newObj) || r.isRelevantSecret(oldObj)
}
