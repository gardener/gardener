// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package extensionclusterrole

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/controllerutils"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
)

func isExtensionServiceAccount(name, namespace string) bool {
	if strings.HasPrefix(namespace, gardenerutils.SeedNamespaceNamePrefix) {
		return true
	}

	if namespace != v1beta1constants.GardenNamespace && !strings.HasPrefix(namespace, gardenerutils.ProjectNamespacePrefix) {
		return false
	}

	// In the garden and project namespaces, only extension ServiceAccounts of self-hosted shoot clusters are relevant:
	// default ones carry the `extension-shoot--` prefix, custom permission ones the `--extension-<name>` suffix.
	if strings.HasPrefix(name, v1beta1constants.ExtensionShootServiceAccountPrefix) {
		return true
	}
	_, _, ok := gardenerutils.ParseCustomPermissionGardenServiceAccountName(name)
	return ok
}

// Reconciler reconciles ClusterRoles for additional extension permissions and creates ClusterRoleBindings for binding
// extension service accounts to such ClusterRoles.
type Reconciler struct {
	Client client.Client
}

// Reconcile reconciles ClusterRoles. It creates related ClusterRoleBindings or updates their subjects to match
// ServiceAccounts selected by the ClusterRoles via 'authorization.gardener.cloud/extensions-serviceaccount-selector'
// annotation.
func (r *Reconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	clusterRole := &metav1.PartialObjectMetadata{}
	clusterRole.SetGroupVersionKind(rbacv1.SchemeGroupVersion.WithKind("ClusterRole"))
	if err := r.Client.Get(ctx, request.NamespacedName, clusterRole); err != nil {
		if apierrors.IsNotFound(err) {
			log.V(1).Info("Object is gone, stop reconciling")
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, fmt.Errorf("error retrieving object from store: %w", err)
	}

	if clusterRole.DeletionTimestamp != nil {
		return reconcile.Result{}, nil
	}

	subjects, err := r.computeSubjects(ctx, log, clusterRole)
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("failed computing subjects for ClusterRoleBinding: %w", err)
	}

	clusterRoleBinding := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: clusterRole.Name}}
	_, err = controllerutils.GetAndCreateOrMergePatch(ctx, r.Client, clusterRoleBinding, func() error {
		ownerReference := metav1.NewControllerRef(clusterRole, rbacv1.SchemeGroupVersion.WithKind("ClusterRole"))
		ownerReference.BlockOwnerDeletion = new(false)
		clusterRoleBinding.OwnerReferences = []metav1.OwnerReference{*ownerReference}

		clusterRoleBinding.RoleRef = rbacv1.RoleRef{
			APIGroup: rbacv1.SchemeGroupVersion.Group,
			Kind:     "ClusterRole",
			Name:     clusterRole.Name,
		}
		clusterRoleBinding.Subjects = subjects
		return nil
	})
	return reconcile.Result{}, err
}

func (r *Reconciler) computeSubjects(ctx context.Context, log logr.Logger, clusterRole *metav1.PartialObjectMetadata) ([]rbacv1.Subject, error) {
	labelSelector, err := clusterRoleServiceAccountLabelSelectorToSelector(clusterRole.Annotations)
	if err != nil {
		return nil, fmt.Errorf("failed parsing label selector: %w", err)
	}

	serviceAccountList := &metav1.PartialObjectMetadataList{}
	serviceAccountList.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("ServiceAccountList"))
	if err := r.Client.List(ctx, serviceAccountList, client.MatchingLabelsSelector{Selector: labelSelector}); err != nil {
		return nil, fmt.Errorf("failed listing ServiceAccounts with label selector %s: %w", labelSelector.String(), err)
	}

	var subjects []rbacv1.Subject
	for _, serviceAccount := range serviceAccountList.Items {
		if !isExtensionServiceAccount(serviceAccount.Name, serviceAccount.Namespace) {
			continue
		}

		matches, err := r.serviceAccountMatchesControllerInstallation(ctx, serviceAccount.Name, serviceAccount.Namespace, labelSelector)
		if err != nil {
			return nil, err
		}
		if !matches {
			log.Info("Not binding ServiceAccount because it is not backed by a matching ControllerInstallation", "serviceAccount", client.ObjectKeyFromObject(&serviceAccount))
			continue
		}

		subjects = append(subjects, rbacv1.Subject{
			Kind:      rbacv1.ServiceAccountKind,
			Name:      serviceAccount.Name,
			Namespace: serviceAccount.Namespace,
		})
	}

	// ensure stable order of subjects
	sort.Slice(subjects, func(i, j int) bool {
		if subjects[i].Namespace != subjects[j].Namespace {
			return subjects[i].Namespace < subjects[j].Namespace
		}
		return subjects[i].Name < subjects[j].Name
	})

	return subjects, nil
}

// serviceAccountMatchesControllerInstallation verifies that a selected ServiceAccount is genuinely backed by a
// ControllerInstallation before binding it. This prevents a client which may create such ServiceAccounts (a self-hosted
// shoot gardenlet in its project namespace, or a seed gardenlet in its seed namespace) from inheriting the ClusterRole's
// permissions by setting forged labels.
//
// A ServiceAccount is backed by a ControllerInstallation if its name encodes one. Default extension ServiceAccounts
// encode it via their `extension-shoot--<shootName>--<controllerInstallationName>` or
// `extension-<controllerInstallationName>` prefix, custom permission ServiceAccounts via their
// `<name>--extension-<controllerInstallationName>` suffix (both set by gardenlet). The ControllerInstallation must exist
// and its (immutable) shoot or seed reference must own the ServiceAccount's namespace, so that a gardenlet cannot
// reference a ControllerInstallation of another shoot or seed.
//
// For default extension ServiceAccounts, the selector is additionally re-evaluated against the labels derived from the
// ControllerInstallation rather than the ServiceAccount's own (forgeable) labels. Custom permission ServiceAccounts are
// matched by their own labels (the whole point of the feature), which is safe because their name - and thus the backing
// ControllerInstallation - is set by gardenlet, not by the operator.
func (r *Reconciler) serviceAccountMatchesControllerInstallation(ctx context.Context, name, namespace string, labelSelector labels.Selector) (bool, error) {
	var (
		controllerInstallationName string
		expectedShootName          string
		customPermission           bool
	)

	if shootName, parsedControllerInstallationName, ok := gardenerutils.ParseExtensionShootServiceAccountName(name); ok {
		controllerInstallationName = parsedControllerInstallationName
		expectedShootName = shootName
	} else if parsedControllerInstallationName, ok := gardenerutils.ParseExtensionGardenServiceAccountName(name); ok {
		controllerInstallationName = parsedControllerInstallationName
	} else if _, parsedControllerInstallationName, ok := gardenerutils.ParseCustomPermissionGardenServiceAccountName(name); ok {
		controllerInstallationName = parsedControllerInstallationName
		customPermission = true
	} else {
		return false, nil
	}

	controllerInstallation := &gardencorev1beta1.ControllerInstallation{ObjectMeta: metav1.ObjectMeta{Name: controllerInstallationName}}
	if err := r.Client.Get(ctx, client.ObjectKeyFromObject(controllerInstallation), controllerInstallation); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("failed getting ControllerInstallation %q for ServiceAccount %s/%s: %w", controllerInstallationName, namespace, name, err)
	}

	switch {
	case expectedShootName != "":
		// This is a self-hosted shoot extension ServiceAccount in a project namespace. Verify that the
		// ControllerInstallation belongs to the shoot owning the namespace. Both the ServiceAccount name (the shoot
		// name) and namespace are forgeable by the shoot's gardenlet, but a gardenlet may only create ServiceAccounts in
		// its own project namespace and only for its own shoot. Checking the (immutable) shoot reference thus ensures
		// one shoot cannot reference another shoot's (or a plain seed's) ControllerInstallation.
		if !shootRefOwnsNamespace(controllerInstallation, expectedShootName, namespace) {
			return false, nil
		}
	case customPermission:
		// This is a custom permission ServiceAccount. It may be backed by a self-hosted shoot or a seed
		// ControllerInstallation (the name does not reveal which), so verify ownership against whichever reference the
		// ControllerInstallation carries.
		if controllerInstallation.Spec.ShootRef != nil {
			if controllerInstallation.Spec.ShootRef.Namespace != namespace {
				return false, nil
			}
		} else if !seedRefOwnsNamespace(controllerInstallation, namespace) {
			return false, nil
		}
	default:
		// This is a seed extension ServiceAccount in a `seed-<seedName>` namespace. A shoot-ownership check as above does
		// not apply here (these ServiceAccounts are not scoped to a shoot). However, a seed gardenlet may name its
		// ServiceAccount after any ControllerInstallation, so verify that the (immutable) seed reference points to the
		// seed owning the namespace. This ensures a gardenlet cannot reference a ControllerInstallation installed on
		// another seed.
		if !seedRefOwnsNamespace(controllerInstallation, namespace) {
			return false, nil
		}
	}

	if customPermission {
		return true, nil
	}

	return labelSelector.Matches(labels.Set{v1beta1constants.LabelControllerRegistrationName: controllerInstallation.Spec.RegistrationRef.Name}), nil
}

func shootRefOwnsNamespace(controllerInstallation *gardencorev1beta1.ControllerInstallation, shootName, namespace string) bool {
	return controllerInstallation.Spec.ShootRef != nil &&
		controllerInstallation.Spec.ShootRef.Name == shootName &&
		controllerInstallation.Spec.ShootRef.Namespace == namespace
}

func seedRefOwnsNamespace(controllerInstallation *gardencorev1beta1.ControllerInstallation, namespace string) bool {
	return controllerInstallation.Spec.SeedRef != nil &&
		controllerInstallation.Spec.SeedRef.Name == gardenerutils.ComputeSeedName(namespace)
}
