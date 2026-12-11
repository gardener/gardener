// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package kubeapiserverendpoints

import (
	"context"
	"maps"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/controllerutils"
	"github.com/gardener/gardener/pkg/utils/kubernetes/health"
)

// ControllerName is the name of the controller.
const ControllerName = "kube-apiserver-endpoints"

// KubeAPIServerPodLabels are the labels used to identify kube-apiserver pods in the source cluster.
var KubeAPIServerPodLabels = map[string]string{
	v1beta1constants.LabelApp:  v1beta1constants.LabelKubernetes,
	v1beta1constants.LabelRole: v1beta1constants.LabelAPIServer,
}

// AddToManager adds Reconciler to the given manager.
func (r *Reconciler) AddToManager(mgr manager.Manager, sourceCluster, targetCluster cluster.Cluster) error {
	if r.SourceClient == nil {
		r.SourceClient = sourceCluster.GetClient()
	}
	if r.TargetClient == nil {
		r.TargetClient = targetCluster.GetClient()
	}

	return builder.
		ControllerManagedBy(mgr).
		Named(ControllerName).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: 1,
			ReconciliationTimeout:   controllerutils.DefaultReconciliationTimeout,
		}).
		WatchesRawSource(source.Kind[client.Object](
			sourceCluster.GetCache(),
			&corev1.Pod{},
			handler.EnqueueRequestsFromMapFunc(r.MapObjectToKubernetesEndpoints),
			r.PodPredicate(),
		)).
		WatchesRawSource(source.Kind[client.Object](
			targetCluster.GetCache(),
			&corev1.Endpoints{},
			handler.EnqueueRequestsFromMapFunc(r.MapObjectToKubernetesEndpoints),
			r.EndpointsPredicate(),
		)).
		WatchesRawSource(source.Kind[client.Object](
			targetCluster.GetCache(),
			&discoveryv1.EndpointSlice{},
			handler.EnqueueRequestsFromMapFunc(r.MapObjectToKubernetesEndpoints),
			r.EndpointSlicePredicate(),
		)).
		Complete(r)
}

// MapObjectToKubernetesEndpoints maps any watched object event to the default/kubernetes reconcile request.
func (r *Reconciler) MapObjectToKubernetesEndpoints(_ context.Context, _ client.Object) []reconcile.Request {
	return []reconcile.Request{{NamespacedName: kubernetesObjectKey}}
}

// PodPredicate filters kube-apiserver Pod events in the source cluster.
func (r *Reconciler) PodPredicate() predicate.Predicate {
	matchesPod := func(obj client.Object) bool {
		if r.SourceNamespace != "" && obj.GetNamespace() != r.SourceNamespace {
			return false
		}
		podLabels := obj.GetLabels()
		for k, v := range KubeAPIServerPodLabels {
			if podLabels[k] != v {
				return false
			}
		}
		return true
	}

	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return matchesPod(e.Object)
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			if !matchesPod(e.ObjectNew) {
				return false
			}
			oldPod, okOld := e.ObjectOld.(*corev1.Pod)
			newPod, okNew := e.ObjectNew.(*corev1.Pod)
			if !okOld || !okNew {
				return false
			}
			return (oldPod.DeletionTimestamp == nil) != (newPod.DeletionTimestamp == nil) ||
				health.IsPodReady(oldPod) != health.IsPodReady(newPod)
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return matchesPod(e.Object)
		},
		GenericFunc: func(_ event.GenericEvent) bool {
			return false
		},
	}
}

// EndpointsPredicate filters default/kubernetes Endpoints events in the target cluster.
func (r *Reconciler) EndpointsPredicate() predicate.Predicate {
	matchesObject := func(obj client.Object) bool {
		return obj.GetNamespace() == corev1.NamespaceDefault && obj.GetName() == kubernetesServiceName
	}

	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return matchesObject(e.Object)
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			if !matchesObject(e.ObjectNew) {
				return false
			}
			oldObj, okOld := e.ObjectOld.(*corev1.Endpoints)
			newObj, okNew := e.ObjectNew.(*corev1.Endpoints)
			if !okOld || !okNew {
				return false
			}
			return !apiequality.Semantic.DeepEqual(oldObj.Subsets, newObj.Subsets) ||
				!maps.Equal(oldObj.Labels, newObj.Labels)
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return matchesObject(e.Object)
		},
		GenericFunc: func(_ event.GenericEvent) bool {
			return false
		},
	}
}

// EndpointSlicePredicate filters default/kubernetes EndpointSlice events in the target cluster.
func (r *Reconciler) EndpointSlicePredicate() predicate.Predicate {
	matchesObject := func(obj client.Object) bool {
		return obj.GetNamespace() == corev1.NamespaceDefault && obj.GetName() == kubernetesServiceName
	}

	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return matchesObject(e.Object)
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			if !matchesObject(e.ObjectNew) {
				return false
			}
			oldObj, okOld := e.ObjectOld.(*discoveryv1.EndpointSlice)
			newObj, okNew := e.ObjectNew.(*discoveryv1.EndpointSlice)
			if !okOld || !okNew {
				return false
			}
			return !apiequality.Semantic.DeepEqual(oldObj.Endpoints, newObj.Endpoints) ||
				!apiequality.Semantic.DeepEqual(oldObj.Ports, newObj.Ports) ||
				oldObj.AddressType != newObj.AddressType ||
				!maps.Equal(oldObj.Labels, newObj.Labels)
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return matchesObject(e.Object)
		},
		GenericFunc: func(_ event.GenericEvent) bool {
			return false
		},
	}
}

var kubernetesObjectKey = types.NamespacedName{
	Namespace: corev1.NamespaceDefault,
	Name:      kubernetesServiceName,
}
