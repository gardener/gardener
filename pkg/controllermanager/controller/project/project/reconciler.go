// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package project

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/gardener/gardener/pkg/api"
	gardencorehelper "github.com/gardener/gardener/pkg/api/core/helper"
	controllermanagerconfigv1alpha1 "github.com/gardener/gardener/pkg/apis/config/controllermanager/v1alpha1"
	gardencore "github.com/gardener/gardener/pkg/apis/core"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	"github.com/gardener/gardener/pkg/client/kubernetes"
	"github.com/gardener/gardener/pkg/component/garden/projectrbac"
	"github.com/gardener/gardener/pkg/controllerutils"
	"github.com/gardener/gardener/pkg/utils"
	gardenerutils "github.com/gardener/gardener/pkg/utils/gardener"
	kubernetesutils "github.com/gardener/gardener/pkg/utils/kubernetes"
)

// Reconciler reconciles Projects.
type Reconciler struct {
	Client   client.Client
	Config   controllermanagerconfigv1alpha1.ProjectControllerConfiguration
	Recorder events.EventRecorder

	// RateLimiter allows limiting exponential backoff for testing purposes
	RateLimiter workqueue.TypedRateLimiter[reconcile.Request]
}

// Reconcile reconciles Projects.
func (r *Reconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)

	project := &gardencorev1beta1.Project{}
	if err := r.Client.Get(ctx, request.NamespacedName, project); err != nil {
		if apierrors.IsNotFound(err) {
			log.V(1).Info("Object is gone, stop reconciling")
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, fmt.Errorf("error retrieving object from store: %w", err)
	}

	// This must happen before the deletion handling, so that updates (e.g. finalizer removal) will keep working once
	// the allowInvalidOwner backwards-compatibility exception is removed in validation.
	if err := ensureOwner(ctx, log, r.Client, project); err != nil {
		if !apierrors.IsConflict(err) {
			reason, action := gardencorev1beta1.ProjectEventNamespaceReconcileFailed, gardencorev1beta1.EventActionReconcile
			if project.DeletionTimestamp != nil {
				reason, action = gardencorev1beta1.ProjectEventNamespaceDeletionFailed, gardencorev1beta1.EventActionDelete
			}
			r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, reason, action, "Error while ensuring project owner: %v", err)
			if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectFailed); err != nil {
				log.Error(err, "Failed to update Project status")
			}
		}
		return reconcile.Result{}, fmt.Errorf("failed to ensure project owner: %w", err)
	}

	if project.DeletionTimestamp != nil {
		log.Info("Deleting project")
		return r.delete(ctx, log, project)
	}

	log.Info("Reconciling project")
	return reconcile.Result{}, r.reconcile(ctx, log, project)
}

func patchProjectPhase(ctx context.Context, c client.Client, project *gardencorev1beta1.Project, phase gardencorev1beta1.ProjectPhase) error {
	patch := client.StrategicMergeFrom(project.DeepCopy())
	project.Status.ObservedGeneration = project.Generation
	project.Status.Phase = phase
	return c.Status().Patch(ctx, project, patch)
}

func (r *Reconciler) reconcile(ctx context.Context, log logr.Logger, project *gardencorev1beta1.Project) error {
	if !controllerutil.ContainsFinalizer(project, gardencorev1beta1.GardenerName) {
		log.Info("Adding finalizer")
		if err := controllerutils.AddFinalizers(ctx, r.Client, project, gardencorev1beta1.GardenerName); err != nil {
			return fmt.Errorf("could not add finalizer: %w", err)
		}
	}

	// If the project has no phase yet then we update it to be 'pending'.
	if len(project.Status.Phase) == 0 {
		if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectPending); err != nil {
			return err
		}
	}

	ownerReference := metav1.NewControllerRef(project, gardencorev1beta1.SchemeGroupVersion.WithKind("Project"))

	// reconcile the namespace for the project:
	// - if the .spec.namespace is set, try to adopt it
	// - if it is not set, determine the namespace name based on project UID and create it
	namespace, err := r.reconcileNamespaceForProject(ctx, log, project, ownerReference)
	if err != nil {
		r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, gardencorev1beta1.ProjectEventNamespaceReconcileFailed, gardencorev1beta1.EventActionReconcile, err.Error())
		if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectFailed); err != nil {
			log.Error(err, "Failed to update Project status")
		}
		return err
	}
	r.Recorder.Eventf(project, nil, corev1.EventTypeNormal, gardencorev1beta1.ProjectEventNamespaceReconcileSuccessful, gardencorev1beta1.EventActionReconcile, "Successfully reconciled namespace %q for project", namespace.Name)

	// set the created namespace in spec.namespace
	if project.Spec.Namespace == nil {
		project.Spec.Namespace = new(namespace.Name)
		if err := r.Client.Update(ctx, project); err != nil {
			r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, gardencorev1beta1.ProjectEventNamespaceReconcileFailed, gardencorev1beta1.EventActionReconcile, err.Error())
			if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectFailed); err != nil {
				log.Error(err, "Failed to update Project status")
			}
			return err
		}
	}

	// Create ResourceQuota for project if configured.
	quotaConfig, err := quotaConfigurationForProject(r.Config, project)
	if err != nil {
		r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, gardencorev1beta1.ProjectEventNamespaceReconcileFailed, gardencorev1beta1.EventActionReconcile, "Error while setting up ResourceQuota: %+v", err)
		if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectFailed); err != nil {
			log.Error(err, "Failed to update Project status")
		}
		return err
	}

	if quotaConfig != nil {
		if err := createOrUpdateResourceQuota(ctx, r.Client, namespace.Name, ownerReference, *quotaConfig); err != nil {
			r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, gardencorev1beta1.ProjectEventNamespaceReconcileFailed, gardencorev1beta1.EventActionReconcile, "Error while setting up ResourceQuota: %+v", err)
			if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectFailed); err != nil {
				log.Error(err, "Failed to update Project status")
			}
			return err
		}
	}

	// Create RBAC rules to allow project members to interact with it.
	rbac, err := projectrbac.New(r.Client, project)
	if err != nil {
		r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, gardencorev1beta1.ProjectEventNamespaceReconcileFailed, gardencorev1beta1.EventActionReconcile, "Error while preparing for reconciling RBAC resources for namespace %q: %+v", namespace.Name, err)
		if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectFailed); err != nil {
			log.Error(err, "Failed to update Project status")
		}
		return err
	}

	if err := rbac.Deploy(ctx); err != nil {
		r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, gardencorev1beta1.ProjectEventNamespaceReconcileFailed, gardencorev1beta1.EventActionReconcile, "Error while reconciling RBAC resources for namespace %q: %+v", namespace.Name, err)
		if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectFailed); err != nil {
			log.Error(err, "Failed to update Project status")
		}
		return err
	}

	if err := rbac.DeleteStaleExtensionRolesResources(ctx); err != nil {
		r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, gardencorev1beta1.ProjectEventNamespaceReconcileFailed, gardencorev1beta1.EventActionReconcile, "Error while deleting stale RBAC rules for extension roles: %+v", err)
		if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectFailed); err != nil {
			log.Error(err, "Failed to update Project status")
		}
		return err
	}

	// Update the project status to mark it as 'ready'.
	if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectReady); err != nil {
		r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, gardencorev1beta1.ProjectEventNamespaceReconcileFailed, gardencorev1beta1.EventActionReconcile, "Error while trying to mark project as ready: %+v", err)
		return err
	}

	return nil
}

func (r *Reconciler) reconcileNamespaceForProject(ctx context.Context, log logr.Logger, project *gardencorev1beta1.Project, ownerReference *metav1.OwnerReference) (*corev1.Namespace, error) {
	var (
		namespaceName = ptr.Deref(project.Spec.Namespace, "")

		projectLabels      = namespaceLabelsFromProject(project)
		projectAnnotations = namespaceAnnotationsFromProject(project)
	)

	if namespaceName == "" {
		// Use a deterministic namespace name per Project instance if not specified.
		// This is better than GenerateName, because we don't need to worry about saving the generated namespace name in the
		// Project spec to prevent creating orphaned Namespaces. If we fail to update the Project spec with this namespace
		// name though, we will yield the same name on the every reconciliation of the same Project instance.
		// Also, if the Project gets deleted before we could update spec.namespace, the garbage collector will take care of
		// cleaning up the created namespace.
		// In comparison to GenerateName, it might however happen, that the determined project namespace is already used by
		// a different Project. That's why we try to create the namespace first before updating spec.namespace.
		// If the namespace is already taken, the Project will stay in Failed state but the owner can update spec.namespace
		// to an arbitrary namespace to unblock their Project.
		namespaceName = fmt.Sprintf("%s%s-%s", gardenerutils.ProjectNamespacePrefix, project.Name, utils.ComputeSHA256Hex([]byte(project.UID))[:5])
	}

	namespace := &corev1.Namespace{}
	if err := r.Client.Get(ctx, client.ObjectKey{Name: namespaceName}, namespace); err != nil {
		if !apierrors.IsNotFound(err) {
			return nil, err
		}

		obj := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:            namespaceName,
				OwnerReferences: []metav1.OwnerReference{*ownerReference},
				Labels:          projectLabels,
				Annotations:     projectAnnotations,
			},
		}
		obj.Annotations[v1beta1constants.NamespaceCreatedByProjectController] = "true"

		log.Info("Creating Namespace for Project", "namespaceName", obj.Name)
		return obj, r.Client.Create(ctx, obj)
	}

	if !apiequality.Semantic.DeepDerivative(projectLabels, namespace.Labels) {
		return nil, fmt.Errorf("namespace cannot be used as it needs the project labels %#v", projectLabels)
	}

	if metav1.HasAnnotation(namespace.ObjectMeta, v1beta1constants.NamespaceProject) && !apiequality.Semantic.DeepDerivative(projectAnnotations, namespace.Annotations) {
		return nil, errors.New("namespace is already in-use by another project")
	}

	before := namespace.DeepCopy()

	namespace.OwnerReferences = kubernetesutils.MergeOwnerReferences(namespace.OwnerReferences, *ownerReference)
	namespace.Labels = utils.MergeStringMaps(namespace.Labels, projectLabels)
	namespace.Annotations = utils.MergeStringMaps(namespace.Annotations, projectAnnotations)

	// Add the "keep-after-project-deletion" annotation to the namespace only when we adopt it
	// (i.e. the namespace was not created by the project controller).
	if !metav1.HasAnnotation(namespace.ObjectMeta, v1beta1constants.NamespaceCreatedByProjectController) {
		namespace.Annotations[v1beta1constants.NamespaceKeepAfterProjectDeletion] = "true"
	}

	if apiequality.Semantic.DeepEqual(before, namespace) {
		return namespace, nil
	}

	log.Info("Adopting Namespace for Project", "namespaceName", namespace.Name)
	return namespace, r.Client.Update(ctx, namespace)
}

// quotaConfigurationForProject returns the first matching quota configuration if one is configured for the given project.
func quotaConfigurationForProject(config controllermanagerconfigv1alpha1.ProjectControllerConfiguration, project *gardencorev1beta1.Project) (*controllermanagerconfigv1alpha1.QuotaConfiguration, error) {
	for _, c := range config.Quotas {
		quotaConfig := c
		selector, err := metav1.LabelSelectorAsSelector(quotaConfig.ProjectSelector)
		if err != nil {
			return nil, err
		}

		if selector.Matches(labels.Set(project.GetLabels())) {
			return &quotaConfig, nil
		}
	}

	return nil, nil
}

// ResourceQuotaName is the name of the default ResourceQuota resource that is created by Gardener in the project namespace.
const ResourceQuotaName = "gardener"

func createOrUpdateResourceQuota(ctx context.Context, c client.Client, projectNamespace string, ownerReference *metav1.OwnerReference, config controllermanagerconfigv1alpha1.QuotaConfiguration) error {
	projectResourceQuota := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ResourceQuotaName,
			Namespace: projectNamespace,
		},
	}

	if _, err := controllerutils.GetAndCreateOrStrategicMergePatch(ctx, c, projectResourceQuota, func() error {
		projectResourceQuota.SetOwnerReferences(kubernetesutils.MergeOwnerReferences(projectResourceQuota.GetOwnerReferences(), *ownerReference))
		projectResourceQuota.Labels = utils.MergeStringMaps(projectResourceQuota.Labels, config.Config.Labels)
		projectResourceQuota.Annotations = utils.MergeStringMaps(projectResourceQuota.Annotations, config.Config.Annotations)
		quotas := make(map[corev1.ResourceName]resource.Quantity)
		for resourceName, quantity := range config.Config.Spec.Hard {
			if val, ok := projectResourceQuota.Spec.Hard[resourceName]; ok {
				// Do not overwrite already existing quotas.
				quotas[resourceName] = val
				continue
			}
			quotas[resourceName] = quantity
		}
		projectResourceQuota.Spec.Hard = quotas
		return nil
	}); err != nil {
		return err
	}

	return nil
}

func namespaceLabelsFromProject(project *gardencorev1beta1.Project) map[string]string {
	return map[string]string{
		v1beta1constants.GardenRole:  v1beta1constants.GardenRoleProject,
		v1beta1constants.ProjectName: project.Name,
	}
}

func namespaceAnnotationsFromProject(project *gardencorev1beta1.Project) map[string]string {
	return map[string]string{
		v1beta1constants.NamespaceProject: string(project.UID),
	}
}

func (r *Reconciler) delete(ctx context.Context, log logr.Logger, project *gardencorev1beta1.Project) (reconcile.Result, error) {
	if !controllerutil.ContainsFinalizer(project, gardencorev1beta1.GardenerName) {
		return reconcile.Result{}, nil
	}

	if namespace := project.Spec.Namespace; namespace != nil {
		log = log.WithValues("namespaceName", *namespace)

		// The namespace of this project can be reused by a future project once it is released. Hence, remove any
		// ServiceAccount members residing in it from all other projects so that no stale memberships referencing
		// this namespace are left behind.
		if err := r.removeServiceAccountMembersReferencingNamespace(ctx, log, project, *namespace); err != nil {
			return reconcile.Result{}, fmt.Errorf("failed to remove ServiceAccount members referencing the project namespace from other projects: %w", err)
		}

		inUse, err := kubernetesutils.ResourcesExist(ctx, r.Client, &gardencorev1beta1.ShootList{}, r.Client.Scheme(), client.InNamespace(*namespace))
		if err != nil {
			return reconcile.Result{}, fmt.Errorf("failed to check if namespace is empty: %w", err)
		}

		if inUse {
			r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, gardencorev1beta1.ProjectEventNamespaceNotEmpty, gardencorev1beta1.EventActionDelete, "Cannot release namespace %q because it still contains Shoots", *namespace)
			log.Info("Cannot release Project Namespace because it still contains Shoots")
			return reconcile.Result{}, patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectTerminating)
		}

		released, err := r.releaseNamespace(ctx, log, project, *namespace)
		if err != nil {
			r.Recorder.Eventf(project, nil, corev1.EventTypeWarning, gardencorev1beta1.ProjectEventNamespaceDeletionFailed, gardencorev1beta1.EventActionDelete, "Failed to release project namespace %q: %v", *namespace, err)
			if err := patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectFailed); err != nil {
				log.Error(err, "Failed to update Project status")
			}
			return reconcile.Result{}, fmt.Errorf("failed to release project namespace: %w", err)
		}

		if !released {
			r.Recorder.Eventf(project, nil, corev1.EventTypeNormal, gardencorev1beta1.ProjectEventNamespaceMarkedForDeletion, gardencorev1beta1.EventActionDelete, "Successfully marked project namespace %q for deletion", *namespace)
			// Project will be enqueued again once project namespace is gone, but recheck every minute to be sure
			return reconcile.Result{RequeueAfter: time.Minute}, patchProjectPhase(ctx, r.Client, project, gardencorev1beta1.ProjectTerminating)
		}
	}

	log.Info("Removing finalizer")
	if err := controllerutils.RemoveFinalizers(ctx, r.Client, project, gardencorev1beta1.GardenerName); err != nil {
		return reconcile.Result{}, fmt.Errorf("failed to remove finalizer: %w", err)
	}

	return reconcile.Result{}, nil
}

// removeServiceAccountMembersReferencingNamespace removes all ServiceAccount members residing in the given namespace
// from all projects other than the given project. It is used to clean up stale memberships when the namespace is
// released on project deletion and can be reused by a future project. If a project's owner resides in the namespace,
// the ownership is reassigned to the first remaining member, or to a placeholder owner if no members are left.
func (r *Reconciler) removeServiceAccountMembersReferencingNamespace(ctx context.Context, log logr.Logger, project *gardencorev1beta1.Project, namespaceName string) error {
	log.Info("Removing ServiceAccount members referencing the project namespace from all other projects")

	projectList := &gardencorev1beta1.ProjectList{}
	if err := r.Client.List(ctx, projectList); err != nil {
		return err
	}

	for _, otherProject := range projectList.Items {
		if otherProject.Name == project.Name {
			continue
		}

		patch := client.StrategicMergeFrom(otherProject.DeepCopy())

		originalMemberCount := len(otherProject.Spec.Members)
		otherProject.Spec.Members = slices.DeleteFunc(otherProject.Spec.Members, func(member gardencorev1beta1.ProjectMember) bool {
			return serviceAccountMemberNamespace(member.Subject) == namespaceName
		})

		ownerReassigned := false
		if owner := otherProject.Spec.Owner; owner != nil && serviceAccountMemberNamespace(*owner) == namespaceName {
			reassignOwner(&otherProject)
			ownerReassigned = true
		}

		if len(otherProject.Spec.Members) == originalMemberCount && !ownerReassigned {
			continue
		}

		log.Info("Removing ServiceAccount members referencing the project namespace from other project", "otherProject", client.ObjectKeyFromObject(&otherProject))
		if err := r.Client.Patch(ctx, &otherProject, patch); err != nil {
			return fmt.Errorf("failed to patch project %q: %w", otherProject.Name, err)
		}
	}

	return nil
}

// previousOwnerAnnotation is the key of an annotation on a Project resource that records the previous owner subject
// after its ownership was reassigned because the owner resided in a released project namespace.
const previousOwnerAnnotation = "project.gardener.cloud/previous-owner"

// placeholderOwner is assigned as owner to a project whose previous owner resided in a released project namespace and
// which has no members left to take over the ownership. It flags the project for manual intervention.
var placeholderOwner = rbacv1.Subject{
	APIGroup: rbacv1.GroupName,
	Kind:     rbacv1.UserKind,
	Name:     "system:gardener:project-owner-removed",
}

// reassignOwner reassigns the ownership of the given project to the first remaining member, or to the placeholder owner
// if no members are left. The previous owner is recorded in an annotation.
func reassignOwner(project *gardencorev1beta1.Project) {
	kubernetesutils.SetMetaDataAnnotation(&project.ObjectMeta, previousOwnerAnnotation, project.Spec.Owner.Name)

	if len(project.Spec.Members) > 0 {
		member := &project.Spec.Members[0]
		project.Spec.Owner = member.Subject.DeepCopy()
		if member.Role != gardencorev1beta1.ProjectMemberAdmin && !slices.Contains(member.Roles, gardencorev1beta1.ProjectMemberAdmin) {
			member.Roles = append(member.Roles, gardencorev1beta1.ProjectMemberAdmin)
		}
		if member.Role != gardencorev1beta1.ProjectMemberOwner && !slices.Contains(member.Roles, gardencorev1beta1.ProjectMemberOwner) {
			member.Roles = append(member.Roles, gardencorev1beta1.ProjectMemberOwner)
		}
		return
	}

	project.Spec.Owner = placeholderOwner.DeepCopy()
	project.Spec.Members = []gardencorev1beta1.ProjectMember{{
		Subject: *project.Spec.Owner,
		Roles: []string{
			gardencorev1beta1.ProjectMemberAdmin,
			gardencorev1beta1.ProjectMemberOwner,
		},
	}}
}

// ensureOwner ensures that the given project has an owner which is a member with the admin and owner roles. If no owner
// is set, the member with the owner role is used, or the placeholder owner if there is none.
func ensureOwner(ctx context.Context, log logr.Logger, c client.Client, project *gardencorev1beta1.Project) error {
	patch := client.MergeFromWithOptions(project.DeepCopy(), client.MergeFromWithOptimisticLock{})

	changed, err := setOwner(project)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}

	log.Info("Ensuring project owner", "owner", project.Spec.Owner)
	return c.Patch(ctx, project, patch)
}

// setOwner sets the owner of the given project as described in ensureOwner. It returns whether the project was changed.
func setOwner(project *gardencorev1beta1.Project) (bool, error) {
	coreProject := &gardencore.Project{}
	if err := api.Scheme.Convert(project.Spec.DeepCopy(), &coreProject.Spec, nil); err != nil {
		return false, fmt.Errorf("failed to convert project spec to internal version: %w", err)
	}
	oldSpec := coreProject.Spec.DeepCopy()

	if coreProject.Spec.Owner == nil {
		coreProject.Spec.Owner = placeholderOwner.DeepCopy()
		for _, member := range coreProject.Spec.Members {
			if slices.Contains(member.Roles, gardencore.ProjectMemberOwner) {
				coreProject.Spec.Owner = member.Subject.DeepCopy()
				break
			}
		}
	}

	gardencorehelper.NormalizeProjectOwner(coreProject)

	if apiequality.Semantic.DeepEqual(oldSpec, &coreProject.Spec) {
		return false, nil
	}

	spec := gardencorev1beta1.ProjectSpec{}
	if err := api.Scheme.Convert(&coreProject.Spec, &spec, nil); err != nil {
		return false, fmt.Errorf("failed to convert project spec to v1beta1: %w", err)
	}
	project.Spec = spec

	return true, nil
}

// serviceAccountMemberNamespace returns the namespace of the ServiceAccount referenced by the given subject. It returns
// an empty string if the subject does not reference a ServiceAccount.
func serviceAccountMemberNamespace(subject rbacv1.Subject) string {
	if subject.Kind == rbacv1.ServiceAccountKind {
		return subject.Namespace
	}

	if subject.Kind == rbacv1.UserKind {
		if namespace, _, err := serviceaccount.SplitUsername(subject.Name); err == nil {
			return namespace
		}
	}

	return ""
}

func (r *Reconciler) releaseNamespace(ctx context.Context, log logr.Logger, project *gardencorev1beta1.Project, namespaceName string) (bool, error) {
	namespace := &corev1.Namespace{}
	if err := r.Client.Get(ctx, client.ObjectKey{Name: namespaceName}, namespace); err != nil {
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	}

	// If the namespace has been already marked for deletion we do not need to do it again.
	if namespace.DeletionTimestamp != nil {
		log.Info("Project Namespace is already marked for deletion, nothing to do for releasing it")
		return false, nil
	}

	// To prevent "stealing" namespaces by other projects we only delete the namespace if its labels match
	// the project labels.
	if !apiequality.Semantic.DeepDerivative(namespaceLabelsFromProject(project), namespace.Labels) {
		log.Info("Referenced Namespace does not belong to this Project, nothing to do for releasing it")
		return true, nil
	}

	// If the user wants to keep the namespace in the system even if the project gets deleted then we remove the related
	// labels, annotations, and owner references and only delete the project.
	var keepNamespace bool
	if val, ok := namespace.Annotations[v1beta1constants.NamespaceKeepAfterProjectDeletion]; ok {
		keepNamespace, _ = strconv.ParseBool(val)
	}

	if keepNamespace {
		delete(namespace.Annotations, v1beta1constants.NamespaceProject)
		delete(namespace.Annotations, v1beta1constants.NamespaceKeepAfterProjectDeletion)
		delete(namespace.Annotations, v1beta1constants.NamespaceCreatedByProjectController)
		delete(namespace.Labels, v1beta1constants.ProjectName)
		delete(namespace.Labels, v1beta1constants.GardenRole)
		for i, ownerRef := range slices.Backward(namespace.OwnerReferences) {
			if ownerRef.APIVersion == gardencorev1beta1.SchemeGroupVersion.String() &&
				ownerRef.Kind == "Project" &&
				ownerRef.Name == project.Name &&
				ownerRef.UID == project.UID {
				namespace.OwnerReferences = append(namespace.OwnerReferences[:i], namespace.OwnerReferences[i+1:]...)
			}
		}
		log.Info("Project Namespace should be kept, removing owner references")
		err := r.Client.Update(ctx, namespace)
		return true, err
	}

	log.Info("Deleting Project Namespace")
	err := r.Client.Delete(ctx, namespace, kubernetes.DefaultDeleteOptions...)
	return false, client.IgnoreNotFound(err)
}
