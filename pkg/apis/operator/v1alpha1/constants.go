// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
)

const (
	// SecretManagerIdentityOperator is the identity for the secret manager used inside gardener-operator.
	SecretManagerIdentityOperator = "gardener-operator"

	// SecretNameCARuntime is a constant for the name of a secret containing the CA for the garden runtime cluster.
	SecretNameCARuntime = "ca-garden-runtime"
	// SecretNameCAGardener is a constant for the name of a Kubernetes secret object that contains the CA
	// certificate of the Gardener control plane.
	SecretNameCAGardener = "ca-gardener"
	// SecretNameWorkloadIdentityKey is a constant for the name of a Kubernetes secret object that contains a
	// PEM-encoded private RSA or ECDSA key used by the Gardener API Server to sign workload identity tokens.
	SecretNameWorkloadIdentityKey = "gardener-apiserver-workload-identity-signing-key"

	// LabelKeyGardenletAutoUpdates is a key for a label on seedmanagement.gardener.cloud/v1alpha1.Gardenlet resources.
	// If set to true, gardener-operator will automatically update the `.spec.deployment.helm.ociRepository.ref` field
	// to its own version after a successful operator.gardener.cloud/v1alpha1.Garden reconciliation.
	LabelKeyGardenletAutoUpdates = "operator.gardener.cloud/auto-update-gardenlet-helm-chart-ref"

	// LabelKeyPurpose is a key for a label describing the purpose of the respective object.
	LabelKeyPurpose = "operator.gardener.cloud/purpose"
	// LabelPurposeServiceAccountExternalIdentityTokenRequestor is a value for the `operator.gardener.cloud/purpose`
	// label on Secrets containing tokens for ServiceAccountExternalIdentities.
	LabelPurposeServiceAccountExternalIdentityTokenRequestor = "service-account-external-identity-token-requestor"
	// LabelKeyServiceAccountExternalIdentityProvider is a key for a label on Secrets containing tokens for
	// ServiceAccountExternalIdentities. Its value is the type of the target system the tokens are presented to.
	LabelKeyServiceAccountExternalIdentityProvider = "serviceaccountexternalidentity.operator.gardener.cloud/provider"
	// AnnotationServiceAccountExternalIdentityName is a key for an annotation on Secrets containing tokens for
	// ServiceAccountExternalIdentities. Its value is the name of the ServiceAccountExternalIdentity.
	AnnotationServiceAccountExternalIdentityName = "serviceaccountexternalidentity.operator.gardener.cloud/name"
	// AnnotationServiceAccountExternalIdentityNamespace is a key for an annotation on Secrets containing tokens for
	// ServiceAccountExternalIdentities. Its value is the namespace of the ServiceAccountExternalIdentity.
	AnnotationServiceAccountExternalIdentityNamespace = "serviceaccountexternalidentity.operator.gardener.cloud/namespace"
	// AnnotationServiceAccountExternalIdentityTokenRenewTimestamp is a key for an annotation on Secrets containing
	// tokens for ServiceAccountExternalIdentities. Its value is the time at which the token shall be renewed.
	AnnotationServiceAccountExternalIdentityTokenRenewTimestamp = "serviceaccountexternalidentity.operator.gardener.cloud/token-renew-timestamp"
	// ServiceAccountExternalIdentityNamePrefix is a constant for the prefix of the names of the ServiceAccount and the
	// Secret maintained for a ServiceAccountExternalIdentity.
	ServiceAccountExternalIdentityNamePrefix = "service-account-external-identity-"

	// OperationRotateWorkloadIdentityKeyStart is a constant for an annotation on a Garden indicating that the
	// rotation of the workload identity signing key shall be started.
	OperationRotateWorkloadIdentityKeyStart = "rotate-workload-identity-key-start"
	// OperationRotateWorkloadIdentityKeyComplete is a constant for an annotation on a Shoot indicating that the
	// rotation of the workload identity signing key shall be completed.
	OperationRotateWorkloadIdentityKeyComplete = "rotate-workload-identity-key-complete"

	// VirtualGardenNamePrefix is a constant to prefix various resource names for the virtual garden.
	VirtualGardenNamePrefix = "virtual-garden-"

	// DeploymentNameVirtualGardenKubeAPIServer is a constant for the name of a Kubernetes deployment object that contains the kube-apiserver pod of the virtual garden.
	DeploymentNameVirtualGardenKubeAPIServer = VirtualGardenNamePrefix + v1beta1constants.DeploymentNameKubeAPIServer
	// DeploymentNameVirtualGardenKubeControllerManager is a constant for the name of a Kubernetes deployment object that contains the kube-controller-manager pod of the virtual garden.
	DeploymentNameVirtualGardenKubeControllerManager = VirtualGardenNamePrefix + v1beta1constants.DeploymentNameKubeControllerManager
	// DeploymentNameVirtualGardenGardenerResourceManager is a constant for the name of a Kubernetes deployment object that contains the gardener-resource-manager pod of the virtual garden.
	DeploymentNameVirtualGardenGardenerResourceManager = VirtualGardenNamePrefix + v1beta1constants.DeploymentNameGardenerResourceManager

	// VirtualGardenETCDMain is a constant for the name of etcd-main Etcd object of the virtual garden.
	VirtualGardenETCDMain = VirtualGardenNamePrefix + v1beta1constants.ETCDMain
	// VirtualGardenETCDEvents is a constant for the name of etcd-events Etcd object of the virtual garden.
	VirtualGardenETCDEvents = VirtualGardenNamePrefix + v1beta1constants.ETCDEvents

	// VirtualGardenDefaultSNIIngressNamespace is the default sni ingress namespace of the virtual garden.
	VirtualGardenDefaultSNIIngressNamespace = VirtualGardenNamePrefix + v1beta1constants.DefaultSNIIngressNamespace

	// AdvertisedAddressVirtualGarden is a constant that represents the name of the virtual kube-apiserver address.
	AdvertisedAddressVirtualGarden = "virtual-garden"
)
