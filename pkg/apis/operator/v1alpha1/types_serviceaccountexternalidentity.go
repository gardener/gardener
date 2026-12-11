// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
)

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
// +kubebuilder:resource:scope=Namespaced,shortName=saei
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Type",type=string,JSONPath=`.spec.targetSystem.type`,description="The type of the target system."
// +kubebuilder:printcolumn:name="Service Account",type=string,JSONPath=`.status.serviceAccountName`,description="The name of the ServiceAccount whose tokens are issued."
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`,description="creation timestamp"

// ServiceAccountExternalIdentity is an identity of a ServiceAccount in the runtime cluster which is presented to
// external systems (e.g., infrastructure providers) via tokens issued by the runtime cluster's kube-apiserver.
type ServiceAccountExternalIdentity struct {
	metav1.TypeMeta `json:",inline"`
	// Standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec contains the specification of this ServiceAccountExternalIdentity.
	// +required
	Spec ServiceAccountExternalIdentitySpec `json:"spec"`
	// Status contains the status of this ServiceAccountExternalIdentity.
	// +optional
	Status ServiceAccountExternalIdentityStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// ServiceAccountExternalIdentityList is a list of ServiceAccountExternalIdentity resources.
type ServiceAccountExternalIdentityList struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ListMeta `json:"metadata,omitempty"`

	// Items is the list of ServiceAccountExternalIdentity.
	Items []ServiceAccountExternalIdentity `json:"items"`
}

// ServiceAccountExternalIdentitySpec contains the specification of a ServiceAccountExternalIdentity.
type ServiceAccountExternalIdentitySpec struct {
	// Audiences specify the list of recipients that the issued tokens are intended for.
	// +kubebuilder:validation:MinItems=1
	// +required
	Audiences []string `json:"audiences"`
	// TargetSystem represents specific configurations for the system that will accept the issued tokens.
	// +required
	TargetSystem securityv1alpha1.TargetSystem `json:"targetSystem"`
}

// ServiceAccountExternalIdentityStatus contains the status of a ServiceAccountExternalIdentity.
type ServiceAccountExternalIdentityStatus struct {
	// ServiceAccountName is the name of the ServiceAccount in the same namespace whose tokens are issued for this
	// ServiceAccountExternalIdentity.
	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`
}
