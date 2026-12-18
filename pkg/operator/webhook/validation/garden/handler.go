// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package garden

import (
	"context"
	"fmt"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/gardener/gardener/pkg/api/operator/v1alpha1/helper"
	"github.com/gardener/gardener/pkg/api/operator/v1alpha1/validation"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
)

// Handler performs validation.
type Handler struct {
	Logger        logr.Logger
	RuntimeClient client.Client
}

// forbiddenFinalizersOnCreation is a list of finalizers which are forbidden to be specified on Garden creation.
var forbiddenFinalizersOnCreation = sets.New(
	operatorv1alpha1.FinalizerName,
	v1beta1constants.ReferenceProtectionFinalizerName,
)

// ValidateCreate performs the validation.
func (h *Handler) ValidateCreate(ctx context.Context, obj runtime.Object) (admission.Warnings, error) {
	otherGardensAlreadyExist, err := kubernetesutils.ResourcesExist(ctx, h.RuntimeClient, &operatorv1alpha1.GardenList{}, h.RuntimeClient.Scheme())
	if err != nil {
		return nil, apierrors.NewInternalError(err)
	}
	if otherGardensAlreadyExist {
		return nil, apierrors.NewBadRequest("there can be only one operator.gardener.cloud/v1alpha1.Garden resource in the system at a time")
	}

	garden, ok := obj.(*operatorv1alpha1.Garden)
	if !ok {
		return nil, fmt.Errorf("expected *operatorv1alpha1.Garden but got %T", obj)
	}

	warnings, err := GetWarnings(garden)
	if err != nil {
		return nil, apierrors.NewInternalError(fmt.Errorf("failed to get API warnings: %w", err))
	}

	for _, finalizer := range garden.Finalizers {
		if forbiddenFinalizersOnCreation.Has(finalizer) {
			return warnings, apierrors.NewBadRequest(fmt.Sprintf("finalizer %q cannot be added on creation", finalizer))
		}
	}

	extensionList := &operatorv1alpha1.ExtensionList{}
	if err := h.RuntimeClient.List(ctx, extensionList); err != nil {
		return warnings, apierrors.NewInternalError(err)
	}

	if errs := validation.ValidateGarden(garden, extensionList.Items); len(errs) > 0 {
		return warnings, apierrors.NewInvalid(operatorv1alpha1.Kind("Garden"), garden.Name, errs)
	}

	return warnings, h.validateBackupCredentials(ctx, garden)
}

// ValidateUpdate performs the validation.
func (h *Handler) ValidateUpdate(ctx context.Context, oldObj, newObj runtime.Object) (admission.Warnings, error) {
	oldGarden, ok := oldObj.(*operatorv1alpha1.Garden)
	if !ok {
		return nil, fmt.Errorf("expected *operatorv1alpha1.Garden but got %T", oldObj)
	}
	newGarden, ok := newObj.(*operatorv1alpha1.Garden)
	if !ok {
		return nil, fmt.Errorf("expected *operatorv1alpha1.Garden but got %T", newObj)
	}

	warnings, err := GetWarnings(newGarden)
	if err != nil {
		return nil, apierrors.NewInternalError(fmt.Errorf("failed to get API warnings: %w", err))
	}

	extensionList := &operatorv1alpha1.ExtensionList{}
	if err := h.RuntimeClient.List(ctx, extensionList); err != nil {
		return warnings, apierrors.NewInternalError(fmt.Errorf("failed retrieving extensions: %w", err))
	}

	if errs := validation.ValidateGardenUpdate(oldGarden, newGarden, extensionList.Items); len(errs) > 0 {
		return warnings, apierrors.NewInvalid(operatorv1alpha1.Kind("Garden"), newGarden.Name, errs)
	}

	return warnings, h.validateBackupCredentials(ctx, newGarden)
}

// validateBackupCredentials ensures that a ServiceAccountExternalIdentity referenced by the ETCD backup has the same
// type as the backup provider, similar to the validation for Seeds and WorkloadIdentities. DNS providers are not
// validated since their types differ from the types of infrastructure providers (e.g., `aws-route53` vs. `aws`).
func (h *Handler) validateBackupCredentials(ctx context.Context, garden *operatorv1alpha1.Garden) error {
	backup := helper.GetETCDMainBackup(garden)
	if backup == nil || backup.CredentialsRef == nil ||
		backup.CredentialsRef.APIVersion != operatorv1alpha1.SchemeGroupVersion.String() || backup.CredentialsRef.Kind != "ServiceAccountExternalIdentity" {
		return nil
	}

	serviceAccountExternalIdentity := &operatorv1alpha1.ServiceAccountExternalIdentity{ObjectMeta: metav1.ObjectMeta{Name: backup.CredentialsRef.Name, Namespace: v1beta1constants.GardenNamespace}}
	if err := h.RuntimeClient.Get(ctx, client.ObjectKeyFromObject(serviceAccountExternalIdentity), serviceAccountExternalIdentity); err != nil {
		// The ServiceAccountExternalIdentity might be created after the Garden, e.g., when both are applied at once.
		if apierrors.IsNotFound(err) {
			return nil
		}
		return apierrors.NewInternalError(fmt.Errorf("failed reading ServiceAccountExternalIdentity %s: %w", client.ObjectKeyFromObject(serviceAccountExternalIdentity), err))
	}

	if backupType, serviceAccountExternalIdentityType := backup.Provider, serviceAccountExternalIdentity.Spec.TargetSystem.Type; backupType != serviceAccountExternalIdentityType {
		return apierrors.NewForbidden(operatorv1alpha1.Resource("gardens"), garden.Name, fmt.Errorf("backup of type %q cannot use ServiceAccountExternalIdentity of type %q", backupType, serviceAccountExternalIdentityType))
	}

	return nil
}

// ValidateDelete performs the validation.
func (h *Handler) ValidateDelete(_ context.Context, obj runtime.Object) (admission.Warnings, error) {
	garden, ok := obj.(*operatorv1alpha1.Garden)
	if !ok {
		return nil, fmt.Errorf("expected *operatorv1alpha1.Garden but got %T", obj)
	}

	return nil, gardenerutils.CheckIfDeletionIsConfirmed(garden)
}
