// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package rolebindingrestriction

import (
	"context"
	"fmt"
	"net/http"

	"github.com/go-logr/logr"
	admissionv1 "k8s.io/api/admission/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"
	clientauthorizationv1 "k8s.io/client-go/kubernetes/typed/authorization/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/gardener/gardener/pkg/apis/core"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	resourcesv1alpha1 "github.com/gardener/gardener/pkg/apis/resources/v1alpha1"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
)

// Handler restricts RBAC changes to human users or groups to users with manage-members permissions in the project
type Handler struct {
	APIReader             client.Reader
	Logger                logr.Logger
	Decoder               admission.Decoder
	SubjectAccessReviewer clientauthorizationv1.SubjectAccessReviewInterface
}

// Handle checks if a Role or RoleBinding references a human subject and if yes, checks manage-members permissions
func (h *Handler) Handle(ctx context.Context, req admission.Request) admission.Response {
	if req.Operation == admissionv1.Delete &&
		(serviceaccount.MatchesUsername(metav1.NamespaceSystem, "namespace-controller", req.UserInfo.Username) ||
			serviceaccount.MatchesUsername(metav1.NamespaceSystem, "generic-garbage-collector", req.UserInfo.Username)) {
		return admission.Allowed("Allowing Kubernetes controller cleanup.")
	}

	log := h.Logger.WithValues(
		"requestUID", req.UID,
		"operation", req.Operation,
		"resource", req.Resource.Resource,
		"namespace", req.Namespace,
		"name", req.Name,
		"user", req.UserInfo.Username,
		"groups", req.UserInfo.Groups,
	)

	requestResource := schema.GroupResource{
		Group:    req.Resource.Group,
		Resource: req.Resource.Resource,
	}
	switch requestResource {
	case rbacv1.Resource("roles"):
		return h.handleRole(ctx, req, log)
	case rbacv1.Resource("rolebindings"):
		return h.handleRoleBinding(ctx, req, log)
	default:
		return admission.Errored(http.StatusBadRequest, fmt.Errorf("unsupported resource"))
	}
}

func lifecycleRelevantMetadataChanged(oldObj, newObj metav1.Object) bool {
	ownerReferencesChanged := !apiequality.Semantic.DeepEqual(oldObj.GetOwnerReferences(), newObj.GetOwnerReferences())

	finalizersChanged := !apiequality.Semantic.DeepEqual(oldObj.GetFinalizers(), newObj.GetFinalizers())

	oldRole, oldRoleFound := oldObj.GetLabels()[v1beta1constants.GardenRole]
	newRole, newRoleFound := newObj.GetLabels()[v1beta1constants.GardenRole]
	roleLabelChanged := oldRoleFound != newRoleFound || oldRole != newRole

	oldName, oldNameFound := oldObj.GetLabels()[v1beta1constants.ProjectName]
	newName, newNameFound := newObj.GetLabels()[v1beta1constants.ProjectName]
	nameLabelChanged := oldNameFound != newNameFound || oldName != newName

	oldKeepObject, oldKeepObjectFound := oldObj.GetAnnotations()[resourcesv1alpha1.KeepObject]
	newKeepObject, newKeepObjectFound := newObj.GetAnnotations()[resourcesv1alpha1.KeepObject]
	keepObjectChanged := oldKeepObjectFound != newKeepObjectFound || oldKeepObject != newKeepObject

	oldDeleteOnInvalidUpdate, oldDeleteOnInvalidUpdateFound := oldObj.GetAnnotations()[resourcesv1alpha1.DeleteOnInvalidUpdate]
	newDeleteOnInvalidUpdate, newDeleteOnInvalidUpdateFound := newObj.GetAnnotations()[resourcesv1alpha1.DeleteOnInvalidUpdate]
	deleteOnInvalidUpdateChanged := oldDeleteOnInvalidUpdateFound != newDeleteOnInvalidUpdateFound || oldDeleteOnInvalidUpdate != newDeleteOnInvalidUpdate

	oldDeletionPropagationOnInvalidUpdate, oldDeletionPropagationOnInvalidUpdateFound := oldObj.GetAnnotations()[resourcesv1alpha1.DeletionPropagationOnInvalidUpdate]
	newDeletionPropagationOnInvalidUpdate, newDeletionPropagationOnInvalidUpdateFound := newObj.GetAnnotations()[resourcesv1alpha1.DeletionPropagationOnInvalidUpdate]
	deletionPropagationOnInvalidUpdateChanged := oldDeletionPropagationOnInvalidUpdateFound != newDeletionPropagationOnInvalidUpdateFound || oldDeletionPropagationOnInvalidUpdate != newDeletionPropagationOnInvalidUpdate

	oldFinalizeDeletionAfter, oldFinalizeDeletionAfterFound := oldObj.GetAnnotations()[resourcesv1alpha1.FinalizeDeletionAfter]
	newFinalizeDeletionAfter, newFinalizeDeletionAfterFound := newObj.GetAnnotations()[resourcesv1alpha1.FinalizeDeletionAfter]
	finalizeDeletionAfterChanged := oldFinalizeDeletionAfterFound != newFinalizeDeletionAfterFound || oldFinalizeDeletionAfter != newFinalizeDeletionAfter

	return ownerReferencesChanged || roleLabelChanged || nameLabelChanged || finalizersChanged || keepObjectChanged || deleteOnInvalidUpdateChanged || deletionPropagationOnInvalidUpdateChanged || finalizeDeletionAfterChanged
}

func (h *Handler) handleRoleBinding(ctx context.Context, req admission.Request, log logr.Logger) admission.Response {
	oldRoleBinding := &rbacv1.RoleBinding{}
	newRoleBinding := &rbacv1.RoleBinding{}
	if err := h.decodeObjects(req, oldRoleBinding, newRoleBinding); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}

	if isGarbageCollectorUpdate(req, oldRoleBinding, newRoleBinding) {
		return admission.Allowed("Garbage collector is allowed to update certain fields of RoleBindings.")
	}

	oldSubjects := sets.New(oldRoleBinding.Subjects...)
	newSubjects := sets.New(newRoleBinding.Subjects...)
	subjectsDiff := oldSubjects.SymmetricDifference(newSubjects).UnsortedList()

	if !allSubjectsAreServiceAccounts(subjectsDiff) || (!allSubjectsAreServiceAccounts(oldRoleBinding.Subjects) && lifecycleRelevantMetadataChanged(oldRoleBinding, newRoleBinding)) {
		return h.authorizeManageMembers(ctx, req)
	}

	log.V(1).Info("Allowing request", "reason", "RoleBinding change does not affect human subjects")
	return admission.Allowed("RoleBinding change does not affect human subjects.")
}

func (h *Handler) handleRole(ctx context.Context, req admission.Request, log logr.Logger) admission.Response {
	oldRole := &rbacv1.Role{}
	newRole := &rbacv1.Role{}
	if err := h.decodeObjects(req, oldRole, newRole); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}

	if isGarbageCollectorUpdate(req, oldRole, newRole) {
		return admission.Allowed("Garbage collector is allowed to update certain fields of Roles.")
	}

	if req.Operation == admissionv1.Update && apiequality.Semantic.DeepEqual(oldRole.Rules, newRole.Rules) && !lifecycleRelevantMetadataChanged(oldRole, newRole) {
		return admission.Allowed("No rules were updated.")
	}

	// Doing this first so we don't always have to request every single RoleBinding
	manageMembersDecision := h.authorizeManageMembers(ctx, req)
	if manageMembersDecision.Allowed || manageMembersDecision.Result.Code != http.StatusForbidden {
		return manageMembersDecision
	}

	bindings := &rbacv1.RoleBindingList{}
	if err := h.APIReader.List(ctx, bindings, client.InNamespace(req.Namespace)); err != nil {
		return admission.Errored(http.StatusInternalServerError, fmt.Errorf("failed to list RoleBindings: %w", err))
	}

	// The request name is empty for DELETECOLLECTION requests and for CREATE requests using generateName.
	roleName := req.Name
	if roleName == "" {
		roleName = oldRole.Name
	}
	if roleName == "" {
		roleName = newRole.Name
	}

	for _, binding := range bindings.Items {
		if binding.RoleRef.APIGroup != rbacv1.GroupName || binding.RoleRef.Kind != "Role" || binding.RoleRef.Name != roleName {
			continue
		}
		if !allSubjectsAreServiceAccounts(binding.Subjects) {
			return manageMembersDecision
		}
	}

	log.V(1).Info("Allowing request", "reason", "Role change does not affect human subjects")
	return admission.Allowed("Role change does not affect human subjects.")
}

// decodeObjects decodes only the objects supplied for the requested operation.
func (h *Handler) decodeObjects(req admission.Request, oldObject, newObject runtime.Object) error {
	switch req.Operation {
	case admissionv1.Create:
		return h.Decoder.DecodeRaw(req.Object, newObject)
	case admissionv1.Update:
		if err := h.Decoder.DecodeRaw(req.OldObject, oldObject); err != nil {
			return err
		}
		return h.Decoder.DecodeRaw(req.Object, newObject)
	case admissionv1.Delete:
		return h.Decoder.DecodeRaw(req.OldObject, oldObject)
	default:
		return fmt.Errorf("unsupported operation: %q", req.Operation)
	}
}

func allSubjectsAreServiceAccounts(subjects []rbacv1.Subject) bool {
	for _, subject := range subjects {
		if !gardenerutils.IsServiceAccountSubject(subject) {
			return false
		}
	}
	return true
}

func (h *Handler) authorizeManageMembers(ctx context.Context, req admission.Request) admission.Response {
	namespace := &corev1.Namespace{}
	if err := h.APIReader.Get(ctx, client.ObjectKey{Name: req.Namespace}, namespace); err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}

	projectName := namespace.Labels[v1beta1constants.ProjectName]
	if projectName == "" {
		return admission.Errored(http.StatusInternalServerError,
			fmt.Errorf("namespace %q is not associated with a Project", req.Namespace))
	}

	extra := make(map[string]authorizationv1.ExtraValue, len(req.UserInfo.Extra))
	for key, value := range req.UserInfo.Extra {
		extra[key] = authorizationv1.ExtraValue(value)
	}

	review, err := h.SubjectAccessReviewer.Create(ctx, &authorizationv1.SubjectAccessReview{
		Spec: authorizationv1.SubjectAccessReviewSpec{
			User:   req.UserInfo.Username,
			UID:    req.UserInfo.UID,
			Groups: req.UserInfo.Groups,
			Extra:  extra,
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Group:    core.GroupName,
				Resource: "projects",
				Name:     projectName,
				Verb:     core.CustomVerbProjectManageMembers,
			},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	if review.Status.EvaluationError != "" {
		return admission.Errored(http.StatusInternalServerError,
			fmt.Errorf("authorization evaluation failed: %s", review.Status.EvaluationError))
	}
	if !review.Status.Allowed {
		return admission.Denied(fmt.Sprintf(
			"user %q cannot manage human access for Project %q",
			req.UserInfo.Username, projectName,
		))
	}

	return admission.Allowed("user is authorized to manage human access")
}

func isGarbageCollectorUpdate(req admission.Request, oldObject, newObject client.Object) bool {
	if req.Operation != admissionv1.Update || !serviceaccount.MatchesUsername(metav1.NamespaceSystem, "generic-garbage-collector", req.UserInfo.Username) {
		return false
	}

	if apiequality.Semantic.DeepEqual(oldObject.GetOwnerReferences(), newObject.GetOwnerReferences()) && apiequality.Semantic.DeepEqual(oldObject.GetFinalizers(), newObject.GetFinalizers()) {
		return false
	}

	oldCopy := oldObject.DeepCopyObject().(client.Object)
	newCopy := newObject.DeepCopyObject().(client.Object)

	oldCopy.SetOwnerReferences(nil)
	newCopy.SetOwnerReferences(nil)
	oldCopy.SetManagedFields(nil)
	newCopy.SetManagedFields(nil)
	oldCopy.SetFinalizers(nil)
	newCopy.SetFinalizers(nil)

	return apiequality.Semantic.DeepEqual(oldCopy, newCopy)
}
