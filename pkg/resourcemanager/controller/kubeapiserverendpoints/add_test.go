// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package kubeapiserverendpoints_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	. "github.com/gardener/gardener/pkg/resourcemanager/controller/kubeapiserverendpoints"
)

var _ = Describe("Add", func() {
	var reconciler *Reconciler

	BeforeEach(func() {
		reconciler = &Reconciler{
			SourceNamespace: "shoot--foo--bar",
		}
	})

	Describe("#MapObjectToKubernetesEndpoints", func() {
		It("should always map to default/kubernetes", func() {
			Expect(reconciler.MapObjectToKubernetesEndpoints(context.Background(), &corev1.Pod{})).To(Equal([]reconcile.Request{{
				NamespacedName: types.NamespacedName{
					Namespace: corev1.NamespaceDefault,
					Name:      "kubernetes",
				},
			}}))
		})
	})

	Describe("#PodPredicate", func() {
		var (
			p   predicate.Predicate
			pod *corev1.Pod
		)

		BeforeEach(func() {
			p = reconciler.PodPredicate()
			pod = &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "shoot--foo--bar",
					Name:      "kube-apiserver-1",
					Labels: map[string]string{
						"app":  "kubernetes",
						"role": "apiserver",
					},
				},
			}
		})

		It("should match create and delete for kube-apiserver pods in source namespace", func() {
			Expect(p.Create(event.CreateEvent{Object: pod})).To(BeTrue())
			Expect(p.Delete(event.DeleteEvent{Object: pod})).To(BeTrue())
			Expect(p.Generic(event.GenericEvent{Object: pod})).To(BeFalse())
		})

		It("should ignore pods in other namespaces or without matching labels", func() {
			otherNsPod := pod.DeepCopy()
			otherNsPod.Namespace = "other-ns"
			Expect(p.Create(event.CreateEvent{Object: otherNsPod})).To(BeFalse())

			otherLabelPod := pod.DeepCopy()
			otherLabelPod.Labels = map[string]string{"app": "etcd"}
			Expect(p.Create(event.CreateEvent{Object: otherLabelPod})).To(BeFalse())
		})

		It("should trigger on update when readiness changes", func() {
			readyPod := pod.DeepCopy()
			readyPod.Status.Conditions = []corev1.PodCondition{{
				Type:   corev1.PodReady,
				Status: corev1.ConditionTrue,
			}}

			Expect(p.Update(event.UpdateEvent{ObjectOld: pod, ObjectNew: readyPod})).To(BeTrue())
			Expect(p.Update(event.UpdateEvent{ObjectOld: readyPod, ObjectNew: readyPod.DeepCopy()})).To(BeFalse())
		})

		It("should trigger on update when deletionTimestamp is set", func() {
			now := metav1.Now()
			terminatingPod := pod.DeepCopy()
			terminatingPod.DeletionTimestamp = &now

			Expect(p.Update(event.UpdateEvent{ObjectOld: pod, ObjectNew: terminatingPod})).To(BeTrue())
		})
	})

	Describe("#EndpointsPredicate", func() {
		var (
			p  predicate.Predicate
			ep *corev1.Endpoints
		)

		BeforeEach(func() {
			p = reconciler.EndpointsPredicate()
			ep = &corev1.Endpoints{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: corev1.NamespaceDefault,
					Name:      "kubernetes",
					Labels:    map[string]string{discoveryv1.LabelSkipMirror: "true"},
				},
				Subsets: []corev1.EndpointSubset{{
					Addresses: []corev1.EndpointAddress{{IP: "240.0.0.1"}},
				}},
			}
		})

		It("should match default/kubernetes only", func() {
			Expect(p.Create(event.CreateEvent{Object: ep})).To(BeTrue())
			Expect(p.Delete(event.DeleteEvent{Object: ep})).To(BeTrue())
			Expect(p.Generic(event.GenericEvent{Object: ep})).To(BeFalse())

			other := ep.DeepCopy()
			other.Name = "other"
			Expect(p.Create(event.CreateEvent{Object: other})).To(BeFalse())
		})

		It("should trigger on update only when subsets or labels change", func() {
			Expect(p.Update(event.UpdateEvent{ObjectOld: ep, ObjectNew: ep.DeepCopy()})).To(BeFalse())

			changedSubsets := ep.DeepCopy()
			changedSubsets.Subsets = nil
			Expect(p.Update(event.UpdateEvent{ObjectOld: ep, ObjectNew: changedSubsets})).To(BeTrue())

			changedLabels := ep.DeepCopy()
			changedLabels.Labels = nil
			Expect(p.Update(event.UpdateEvent{ObjectOld: ep, ObjectNew: changedLabels})).To(BeTrue())
		})
	})

	Describe("#EndpointSlicePredicate", func() {
		var (
			p     predicate.Predicate
			slice *discoveryv1.EndpointSlice
		)

		BeforeEach(func() {
			p = reconciler.EndpointSlicePredicate()
			slice = &discoveryv1.EndpointSlice{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: corev1.NamespaceDefault,
					Name:      "kubernetes",
					Labels: map[string]string{
						discoveryv1.LabelServiceName: "kubernetes",
						discoveryv1.LabelManagedBy:   "gardener-resource-manager.gardener.cloud",
					},
				},
				AddressType: discoveryv1.AddressTypeIPv4,
				Endpoints: []discoveryv1.Endpoint{{
					Addresses:  []string{"240.0.0.1"},
					Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
				}},
			}
		})

		It("should match default/kubernetes only", func() {
			Expect(p.Create(event.CreateEvent{Object: slice})).To(BeTrue())
			Expect(p.Delete(event.DeleteEvent{Object: slice})).To(BeTrue())
			Expect(p.Generic(event.GenericEvent{Object: slice})).To(BeFalse())

			other := slice.DeepCopy()
			other.Namespace = metav1.NamespaceSystem
			Expect(p.Create(event.CreateEvent{Object: other})).To(BeFalse())
		})

		It("should trigger on update only when endpoints, ports, addressType, or labels change", func() {
			Expect(p.Update(event.UpdateEvent{ObjectOld: slice, ObjectNew: slice.DeepCopy()})).To(BeFalse())

			changedEndpoints := slice.DeepCopy()
			changedEndpoints.Endpoints = nil
			Expect(p.Update(event.UpdateEvent{ObjectOld: slice, ObjectNew: changedEndpoints})).To(BeTrue())

			changedLabels := slice.DeepCopy()
			changedLabels.Labels = map[string]string{discoveryv1.LabelServiceName: "kubernetes"}
			Expect(p.Update(event.UpdateEvent{ObjectOld: slice, ObjectNew: changedLabels})).To(BeTrue())
		})
	})
})
