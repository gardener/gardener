// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package serviceaccountexternalidentity

import (
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	operatorv1alpha1 "github.com/gardener/gardener/pkg/apis/operator/v1alpha1"
)

const (
	// HandlerName is the name of this admission webhook handler.
	HandlerName = "serviceaccountexternalidentity-validator"
	// WebhookPath is the HTTP handler path for this admission webhook handler.
	WebhookPath = "/webhooks/validate-operator-gardener-cloud-v1alpha1-serviceaccountexternalidentity"
)

// AddToManager adds Handler to the given manager.
func (h *Handler) AddToManager(mgr manager.Manager) error {
	if h.APIReader == nil {
		h.APIReader = mgr.GetAPIReader()
	}

	webhook := admission.
		WithCustomValidator(mgr.GetScheme(), &operatorv1alpha1.ServiceAccountExternalIdentity{}, h).
		WithRecoverPanic(true)

	mgr.GetWebhookServer().Register(WebhookPath, webhook)
	return nil
}
