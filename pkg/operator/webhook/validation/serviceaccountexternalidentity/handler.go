// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package serviceaccountexternalidentity

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/gardener/gardener/pkg/api/operator/v1alpha1/validation"
	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
)

// Handler performs validation.
type Handler struct {
	APIReader client.Reader
}

// ValidateCreate performs the validation.
func (h *Handler) ValidateCreate(ctx context.Context, obj runtime.Object) (admission.Warnings, error) {
	serviceAccountExternalIdentity, ok := obj.(*operatorv1alpha1.ServiceAccountExternalIdentity)
	if !ok {
		return nil, fmt.Errorf("expected *operatorv1alpha1.ServiceAccountExternalIdentity but got %T", obj)
	}

	if errs := validation.ValidateServiceAccountExternalIdentity(serviceAccountExternalIdentity); len(errs) > 0 {
		return nil, apierrors.NewInvalid(operatorv1alpha1.Kind("ServiceAccountExternalIdentity"), serviceAccountExternalIdentity.Name, errs)
	}

	// The controller refuses to take over objects it does not control. This check only provides early feedback, i.e.,
	// objects created after admission are still detected by the controller.
	name := operatorv1alpha1.ServiceAccountExternalIdentityNamePrefix + serviceAccountExternalIdentity.Name
	for _, kind := range []string{"ServiceAccount", "Secret"} {
		object := &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: serviceAccountExternalIdentity.Namespace}}
		object.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind(kind))

		if err := h.APIReader.Get(ctx, client.ObjectKeyFromObject(object), object); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, fmt.Errorf("failed checking whether %s %s already exists: %w", kind, client.ObjectKeyFromObject(object), err)
		}

		return nil, apierrors.NewForbidden(operatorv1alpha1.Resource("serviceaccountexternalidentities"), serviceAccountExternalIdentity.Name, fmt.Errorf("%s %s already exists", kind, client.ObjectKeyFromObject(object)))
	}

	return nil, nil
}

// ValidateUpdate performs the validation.
func (h *Handler) ValidateUpdate(_ context.Context, oldObj, newObj runtime.Object) (admission.Warnings, error) {
	oldServiceAccountExternalIdentity, ok := oldObj.(*operatorv1alpha1.ServiceAccountExternalIdentity)
	if !ok {
		return nil, fmt.Errorf("expected *operatorv1alpha1.ServiceAccountExternalIdentity but got %T", oldObj)
	}
	newServiceAccountExternalIdentity, ok := newObj.(*operatorv1alpha1.ServiceAccountExternalIdentity)
	if !ok {
		return nil, fmt.Errorf("expected *operatorv1alpha1.ServiceAccountExternalIdentity but got %T", newObj)
	}

	if errs := validation.ValidateServiceAccountExternalIdentityUpdate(oldServiceAccountExternalIdentity, newServiceAccountExternalIdentity); len(errs) > 0 {
		return nil, apierrors.NewInvalid(operatorv1alpha1.Kind("ServiceAccountExternalIdentity"), newServiceAccountExternalIdentity.Name, errs)
	}

	return nil, nil
}

// ValidateDelete performs the validation.
func (h *Handler) ValidateDelete(_ context.Context, _ runtime.Object) (admission.Warnings, error) {
	return nil, nil
}
