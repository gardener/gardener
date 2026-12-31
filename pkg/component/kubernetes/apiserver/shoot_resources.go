// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"context"
	"fmt"
	"net/netip"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	kubeapiserverconstants "github.com/gardener/gardener/pkg/component/kubernetes/apiserver/constants"
	"github.com/gardener/gardener/pkg/utils/managedresources"
)

// ManagedResourceName is the name of the ManagedResource containing the resource specifications.
const ManagedResourceName = "shoot-core-kube-apiserver"

func (k *kubeAPIServer) emptyManagedResource() *resourcesv1alpha1.ManagedResource {
	return &resourcesv1alpha1.ManagedResource{ObjectMeta: metav1.ObjectMeta{Name: ManagedResourceName, Namespace: k.namespace}}
}

func (k *kubeAPIServer) computeShootResourcesData() (map[string][]byte, error) {
	var (
		registry = managedresources.NewRegistry(kubernetes.ShootScheme, kubernetes.ShootCodec, kubernetes.ShootSerializer)

		clusterRole = &rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{
				Name: "system:apiserver:kubelet",
			},
			Rules: []rbacv1.PolicyRule{
				{
					APIGroups: []string{""},
					Resources: []string{
						"nodes/proxy",
						"nodes/stats",
						"nodes/log",
						"nodes/spec",
						"nodes/metrics",
					},
					Verbs: []string{"create", "get", "update", "patch", "delete"},
				},
				{
					NonResourceURLs: []string{"*"},
					Verbs:           []string{"create", "get", "update", "patch", "delete"},
				},
			},
		}

		clusterRoleBinding = &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "system:apiserver:kubelet",
				Annotations: map[string]string{resourcesv1alpha1.DeleteOnInvalidUpdate: "true"},
			},
			RoleRef: rbacv1.RoleRef{
				APIGroup: rbacv1.GroupName,
				Kind:     "ClusterRole",
				Name:     clusterRole.Name,
			},
			Subjects: []rbacv1.Subject{{
				Kind: rbacv1.UserKind,
				Name: userName,
			}},
		}
	)

	return registry.AddAllAndSerialize(
		clusterRole,
		clusterRoleBinding,
	)
}

// ManagedResourceNameEndpoints is the name of the ManagedResource containing the default/kubernetes
// Endpoints and EndpointSlice resources for the shoot cluster.
const ManagedResourceNameEndpoints = "shoot-core-kube-apiserver-endpoints"

func (k *kubeAPIServer) emptyEndpointsManagedResource() *resourcesv1alpha1.ManagedResource {
	return &resourcesv1alpha1.ManagedResource{ObjectMeta: metav1.ObjectMeta{Name: ManagedResourceNameEndpoints, Namespace: k.namespace}}
}

// DeployEndpoints deploys the default/kubernetes Endpoints and EndpointSlice resources in the Shoot cluster
// via a dedicated ManagedResource when the kube-apiserver's built-in endpoint reconciler is disabled.
// If the built-in endpoint reconciler is not disabled, the ManagedResource is deleted (with keepObjects=true,
// existing Endpoints and EndpointSlice in the Shoot are preserved so kube-apiserver's endpoint reconciler
// can take over).
func (k *kubeAPIServer) DeployEndpoints(ctx context.Context) error {
	if !k.values.EndpointReconcilerDisabled {
		return managedresources.DeleteForShoot(ctx, k.client.Client(), k.namespace, ManagedResourceNameEndpoints)
	}

	data, err := k.computeEndpointsShootResourcesData()
	if err != nil {
		return err
	}

	return managedresources.CreateForShoot(ctx, k.client.Client(), k.namespace, ManagedResourceNameEndpoints, managedresources.LabelValueGardener, true, data)
}

func (k *kubeAPIServer) computeEndpointsShootResourcesData() (map[string][]byte, error) {
	ip, err := netip.ParseAddr(k.values.SNI.AdvertiseAddress)
	if err != nil {
		return nil, fmt.Errorf("failed parsing kube-apiserver advertise address %q: %w", k.values.SNI.AdvertiseAddress, err)
	}
	ip = ip.Unmap()

	addressType := discoveryv1.AddressTypeIPv6
	if ip.Is4() {
		addressType = discoveryv1.AddressTypeIPv4
	}

	const (
		kubernetesServiceName = "kubernetes"
		httpsPortName         = "https"
	)

	var (
		ipStr    = ip.String()
		registry = managedresources.NewRegistry(kubernetes.ShootScheme, kubernetes.ShootCodec, kubernetes.ShootSerializer)

		endpoints = &corev1.Endpoints{
			ObjectMeta: metav1.ObjectMeta{
				Name:      kubernetesServiceName,
				Namespace: metav1.NamespaceDefault,
				Labels: map[string]string{
					// Prevent kube-controller-manager's endpointslicemirroring-controller from mirroring this Endpoints
					// object into a duplicate EndpointSlice.
					discoveryv1.LabelSkipMirror: "true",
				},
			},
			Subsets: []corev1.EndpointSubset{{
				Addresses: []corev1.EndpointAddress{{
					IP: ipStr,
				}},
				Ports: []corev1.EndpointPort{{
					Name:     httpsPortName,
					Port:     kubeapiserverconstants.Port,
					Protocol: corev1.ProtocolTCP,
				}},
			}},
		}

		endpointSlice = &discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{
				Name:      kubernetesServiceName,
				Namespace: metav1.NamespaceDefault,
				Labels: map[string]string{
					discoveryv1.LabelServiceName: kubernetesServiceName,
				},
				Annotations: map[string]string{
					// EndpointSlice.AddressType is immutable; DeleteOnInvalidUpdate allows recreation on IP family changes or shoot control-plane migration.
					resourcesv1alpha1.DeleteOnInvalidUpdate: "true",
				},
			},
			AddressType: addressType,
			Endpoints: []discoveryv1.Endpoint{{
				Addresses: []string{ipStr},
				Conditions: discoveryv1.EndpointConditions{
					Ready: new(true),
				},
			}},
			Ports: []discoveryv1.EndpointPort{{
				Name:     new(httpsPortName),
				Port:     new(int32(kubeapiserverconstants.Port)),
				Protocol: new(corev1.ProtocolTCP),
			}},
		}
	)

	return registry.AddAllAndSerialize(endpoints, endpointSlice)
}
