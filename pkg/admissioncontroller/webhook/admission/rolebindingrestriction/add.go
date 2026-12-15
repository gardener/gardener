// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package rolebindingrestriction

import (
	"fmt"

	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

const (
	// HandlerName is the name of this admission webhook handler.
	HandlerName = "rolebinding_restriction"
	// WebhookPath is the HTTP handler path for this admission webhook handler.
	WebhookPath = "/webhooks/rolebinding-restriction"
)

// AddToManager adds Handler to the given manager.
func AddToManager(mgr manager.Manager) error {
	kubeClient, err := kubernetes.NewForConfig(mgr.GetConfig())
	if err != nil {
		return fmt.Errorf("failed to create kubernetes client: %w", err)
	}

	webhook := &admission.Webhook{
		Handler: &Handler{
			APIReader:             mgr.GetAPIReader(),
			Logger:                mgr.GetLogger().WithName("webhook").WithName(HandlerName),
			Decoder:               admission.NewDecoder(mgr.GetScheme()),
			SubjectAccessReviewer: kubeClient.AuthorizationV1().SubjectAccessReviews(),
		},
		RecoverPanic: new(true),
	}

	mgr.GetWebhookServer().Register(WebhookPath, webhook)
	return nil
}
