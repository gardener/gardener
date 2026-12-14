// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package customverbauthorizer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/gardener/gardener/pkg/api/core/helper"
	"github.com/gardener/gardener/pkg/apis/core"
	admissioninitializer "github.com/gardener/gardener/pkg/apiserver/admission/initializer"
	gardencoreinformers "github.com/gardener/gardener/pkg/client/core/informers/externalversions"
	plugin "github.com/gardener/gardener/plugin/pkg"
)

const (
	// CustomVerbModifyProjectTolerationsWhitelist is a constant for the custom verb that allows modifying the
	// `.spec.tolerations.whitelist` field in `Project` resources.
	CustomVerbModifyProjectTolerationsWhitelist = "modify-spec-tolerations-whitelist"
	// CustomVerbProjectManageMembers is a constant for the custom verb that allows to manage human users or
	// groups subjects in the `.spec.members` field in `Project` resources.
	CustomVerbProjectManageMembers = "manage-members"

	// CustomVerbProjectSelfModify is a constant for the custom verb that allows changing roles assigned to the requesting user,
	// their groups, or their ServiceAccount in .spec.members, or making them owner via .spec.owner.
	// Other authorization checks still apply, especially manage-members.
	CustomVerbProjectSelfModify = "modify-self"

	// CustomVerbNamespacedCloudProfileModifyKubernetes is a constant for the custom verb that allows modifying the
	// `.spec.kubernetes` field in `NamespacedCloudProfile` resources.
	CustomVerbNamespacedCloudProfileModifyKubernetes = "modify-spec-kubernetes"
	// CustomVerbNamespacedCloudProfileModifyMachineImages is a constant for the custom verb that allows modifying the
	// `.spec.machineImages` field in `NamespacedCloudProfile` resources.
	CustomVerbNamespacedCloudProfileModifyMachineImages = "modify-spec-machineimages"
	// CustomVerbNamespacedCloudProfileModifyProviderConfig is a constant for the custom verb that allows modifying the
	// `.spec.providerConfig` field in `NamespacedCloudProfile` resources.
	CustomVerbNamespacedCloudProfileModifyProviderConfig = "modify-spec-providerconfig"

	// CustomVerbShootMarkSelfHosted is a constant for the custom verb that allows setting the
	// `.spec.provider.workers[].controlPlane` field in the `Shoot` spec which marks it as 'self-hosted shoot cluster'.
	CustomVerbShootMarkSelfHosted = "mark-self-hosted"
)

// Register registers a plugin.
func Register(plugins *admission.Plugins) {
	plugins.Register(plugin.PluginNameCustomVerbAuthorizer, NewFactory)
}

// NewFactory creates a new PluginFactory.
func NewFactory(_ io.Reader) (admission.Interface, error) {
	return New(), nil
}

// CustomVerbAuthorizer contains an admission handler and listers.
type CustomVerbAuthorizer struct {
	*admission.Handler

	authorizer authorizer.Authorizer
	readyFunc  admission.ReadyFunc
}

var (
	_          = admissioninitializer.WantsAuthorizer(&CustomVerbAuthorizer{})
	_          = admissioninitializer.WantsCoreInformerFactory(&CustomVerbAuthorizer{})
	readyFuncs []admission.ReadyFunc
)

// New creates a new CustomVerbAuthorizer admission plugin.
func New() *CustomVerbAuthorizer {
	return &CustomVerbAuthorizer{
		Handler: admission.NewHandler(admission.Create, admission.Update, admission.Delete),
	}
}

// AssignReadyFunc assigns the ready function to the admission handler.
func (c *CustomVerbAuthorizer) AssignReadyFunc(f admission.ReadyFunc) {
	c.readyFunc = f
	c.SetReadyFunc(f)
}

// SetCoreInformerFactory gets Lister from SharedInformerFactory.
func (c *CustomVerbAuthorizer) SetCoreInformerFactory(f gardencoreinformers.SharedInformerFactory) {
	cloudProfileInformer := f.Core().V1beta1().CloudProfiles()

	readyFuncs = append(readyFuncs, cloudProfileInformer.Informer().HasSynced)
}

// SetAuthorizer gets the authorizer.
func (c *CustomVerbAuthorizer) SetAuthorizer(authorizer authorizer.Authorizer) {
	c.authorizer = authorizer
}

// ValidateInitialization checks whether the plugin was correctly initialized.
func (c *CustomVerbAuthorizer) ValidateInitialization() error {
	return nil
}

var _ admission.ValidationInterface = (*CustomVerbAuthorizer)(nil)

// Validate makes admissions decisions based on custom verbs.
func (c *CustomVerbAuthorizer) Validate(ctx context.Context, a admission.Attributes, _ admission.ObjectInterfaces) error {
	// Wait until the caches have been synced
	if c.readyFunc == nil {
		c.AssignReadyFunc(func() bool {
			for _, readyFunc := range readyFuncs {
				if !readyFunc() {
					return false
				}
			}
			return true
		})
	}
	if !c.WaitForReady() {
		return admission.NewForbidden(a, errors.New("not yet ready to handle request"))
	}

	if a.GetOperation() == admission.Delete {
		// Without this check, project admins could become owner by deleting and recreating the project.
		if a.GetKind().GroupKind() == core.Kind("Project") && a.GetSubresource() == "" {
			return c.authorize(ctx, a, CustomVerbProjectManageMembers, "delete the project (requires permission to manage members)")
		}
		return nil
	}
	switch a.GetKind().GroupKind() {
	case core.Kind("NamespacedCloudProfile"):
		return c.admitNamespacedCloudProfiles(ctx, a)
	case core.Kind("Project"):
		return c.admitProjects(ctx, a)
	case core.Kind("Shoot"):
		return c.admitShoots(ctx, a)
	}

	return nil
}

func (c *CustomVerbAuthorizer) admitProjects(ctx context.Context, a admission.Attributes) error {
	// Ignore updates to status or other subresources
	if a.GetSubresource() != "" {
		return nil
	}

	var (
		oldObjRef               = &core.Project{}
		oldObj                  = &core.Project{}
		obj                     *core.Project
		ok                      bool
		manageMembersAuthorized = false
	)

	obj, ok = a.GetObject().(*core.Project)
	if !ok {
		return apierrors.NewBadRequest("could not convert resource into Project object")
	}

	if a.GetOperation() == admission.Update {
		oldObjRef, ok = a.GetOldObject().(*core.Project)
		if !ok {
			return apierrors.NewBadRequest("could not convert old resource into Project object")
		}
		oldObj = oldObjRef.DeepCopy()
		// TODO(jan-meis): remove this normalization once the project controller has ensured the owner invariant for all existing projects (see ensureOwner)
		helper.NormalizeProjectOwner(oldObj)
	}

	if mustCheckProjectTolerationsWhitelist(oldObj.Spec.Tolerations, obj.Spec.Tolerations) {
		if err := c.authorize(ctx, a, CustomVerbModifyProjectTolerationsWhitelist, "modify .spec.tolerations.whitelist"); err != nil {
			return err
		}
	}

	if a.GetOperation() == admission.Create {
		return nil
	}

	if mustCheckProjectOwner(oldObj.Spec.Owner, obj.Spec.Owner) {
		if err := c.authorize(ctx, a, CustomVerbProjectManageMembers, "manage owner in .spec.owner"); err != nil {
			return err
		}
		manageMembersAuthorized = true
	}

	if !manageMembersAuthorized && mustCheckProjectMembers(oldObj.Spec.Members, obj.Spec.Members) {
		if err := c.authorize(ctx, a, CustomVerbProjectManageMembers, "manage human users or groups in .spec.members"); err != nil {
			return err
		}
		manageMembersAuthorized = true
	}

	if !manageMembersAuthorized && mustCheckAddedRoles(oldObj.Spec.Members, obj.Spec.Members, a.GetUserInfo()) {
		if err := c.authorize(ctx, a, CustomVerbProjectManageMembers, "add roles beyond their own assigned ones in .spec.members"); err != nil {
			return err
		}
	}

	if mustCheckOwnRoleChange(oldObj.Spec.Members, obj.Spec.Members, oldObj.Spec.Owner, obj.Spec.Owner, a.GetUserInfo()) {
		if err := c.authorize(ctx, a, CustomVerbProjectSelfModify, "change their own roles"); err != nil {
			return err
		}
	}

	return nil
}

func memberSliceToMap(members []core.ProjectMember) map[rbacv1.Subject]sets.Set[string] {
	membersMap := make(map[rbacv1.Subject]sets.Set[string], len(members))
	for _, member := range members {
		membersMap[helper.CanonicalizeSubject(member.Subject)] = sets.New(member.Roles...)
	}
	return membersMap
}

func mustCheckAddedRoles(oldMembers, newMembers []core.ProjectMember, userInfo user.Info) bool {
	if apiequality.Semantic.DeepEqual(oldMembers, newMembers) {
		return false
	}

	oldMembersMap := memberSliceToMap(oldMembers)
	newMembersMap := memberSliceToMap(newMembers)
	requesterRoles := sets.New[string]()
	for oldMemberKey, oldMemberRoles := range oldMembersMap {
		if subjectMatchesUser(oldMemberKey, userInfo) {
			requesterRoles = requesterRoles.Union(oldMemberRoles)
		}
	}

	// admins are allowed to assign viewer to ServiceAccounts
	if requesterRoles.Has(core.ProjectMemberAdmin) {
		requesterRoles.Insert(core.ProjectMemberViewer)
	}

	for oldMemberKey, oldMemberRoles := range oldMembersMap {
		newMemberRoles, found := newMembersMap[oldMemberKey]
		if !found {
			continue
		}
		addedRolesWhichTheRequesterDoesNotHave := newMemberRoles.Difference(oldMemberRoles).Difference(requesterRoles)
		if len(addedRolesWhichTheRequesterDoesNotHave) > 0 {
			return true
		}
	}

	for newMemberKey, newMemberRoles := range newMembersMap {
		_, found := oldMembersMap[newMemberKey]
		if found {
			continue
		}
		addedRolesWhichTheRequesterDoesNotHave := newMemberRoles.Difference(requesterRoles)
		if len(addedRolesWhichTheRequesterDoesNotHave) > 0 {
			return true
		}
	}

	return false
}

func mustCheckOwnRoleChange(oldMembers, newMembers []core.ProjectMember, oldOwner, newOwner *rbacv1.Subject, userInfo user.Info) bool {
	if newOwner != nil && (oldOwner == nil || !helper.SubjectsEqual(*oldOwner, *newOwner)) && subjectMatchesUser(*newOwner, userInfo) {
		return true
	}

	if apiequality.Semantic.DeepEqual(oldMembers, newMembers) {
		return false
	}

	oldMembersMap := memberSliceToMap(oldMembers)
	newMembersMap := memberSliceToMap(newMembers)

	for oldMemberKey, oldMemberRoles := range oldMembersMap {
		var changedRoles sets.Set[string]
		newMemberRoles, found := newMembersMap[oldMemberKey]
		if !found {
			changedRoles = oldMemberRoles
		} else {
			changedRoles = oldMemberRoles.SymmetricDifference(newMemberRoles)
		}
		if len(changedRoles) > 0 {
			if subjectMatchesUser(oldMemberKey, userInfo) {
				return true
			}
		}
	}

	for newMemberKey, newMemberRoles := range newMembersMap {
		_, found := oldMembersMap[newMemberKey]
		if found || len(newMemberRoles) == 0 {
			continue
		}
		if subjectMatchesUser(newMemberKey, userInfo) {
			return true
		}
	}

	return false
}

func subjectMatchesUser(subject rbacv1.Subject, userInfo user.Info) bool {
	switch subject.Kind {
	case rbacv1.UserKind:
		return subject.Name == userInfo.GetName()
	case rbacv1.GroupKind:
		return sets.New(userInfo.GetGroups()...).Has(subject.Name)
	case rbacv1.ServiceAccountKind:
		return serviceaccount.MatchesUsername(subject.Namespace, subject.Name, userInfo.GetName())
	default:
		return false
	}
}

func (c *CustomVerbAuthorizer) admitNamespacedCloudProfiles(ctx context.Context, a admission.Attributes) error {
	var (
		oldObj = &core.NamespacedCloudProfile{}
		obj    *core.NamespacedCloudProfile
		ok     bool
	)

	obj, ok = a.GetObject().(*core.NamespacedCloudProfile)
	if !ok {
		return apierrors.NewBadRequest("could not convert resource into NamespacedCloudProfile object")
	}

	if a.GetOperation() == admission.Update {
		oldObj, ok = a.GetOldObject().(*core.NamespacedCloudProfile)
		if !ok {
			return apierrors.NewBadRequest("could not convert old resource into NamespacedCloudProfile object")
		}
	}

	if mustCheckKubernetes(oldObj.Spec.Kubernetes, obj.Spec.Kubernetes) {
		err := c.authorize(ctx, a, CustomVerbNamespacedCloudProfileModifyKubernetes, "modify .spec.kubernetes")
		if err != nil {
			return err
		}
	}

	if mustCheckMachineImages(oldObj.Spec.MachineImages, obj.Spec.MachineImages) {
		err := c.authorize(ctx, a, CustomVerbNamespacedCloudProfileModifyMachineImages, "modify .spec.machineImages")
		if err != nil {
			return err
		}
	}

	if mustCheckProviderConfig(oldObj.Spec.ProviderConfig, obj.Spec.ProviderConfig) {
		err := c.authorize(ctx, a, CustomVerbNamespacedCloudProfileModifyProviderConfig, "modify .spec.providerConfig")
		if err != nil {
			return err
		}
	}

	return nil
}

func (c *CustomVerbAuthorizer) admitShoots(ctx context.Context, a admission.Attributes) error {
	var (
		oldObj = &core.Shoot{}
		obj    *core.Shoot
		ok     bool
	)

	obj, ok = a.GetObject().(*core.Shoot)
	if !ok {
		return apierrors.NewBadRequest("could not convert resource into Shoot object")
	}

	if a.GetOperation() == admission.Update {
		oldObj, ok = a.GetOldObject().(*core.Shoot)
		if !ok {
			return apierrors.NewBadRequest("could not convert old resource into Shoot object")
		}
	}

	if mustCheckIfShootIsSelfHosted(oldObj, obj) {
		return c.authorize(ctx, a, CustomVerbShootMarkSelfHosted, "modify .spec.provider.workers[].controlPlane")
	}

	return nil
}

func (c *CustomVerbAuthorizer) authorize(ctx context.Context, a admission.Attributes, verb, operation string) error {
	var (
		userInfo  = a.GetUserInfo()
		resource  = a.GetResource()
		namespace = a.GetNamespace()
		name      = a.GetName()
	)

	decision, _, err := c.authorizer.Authorize(ctx, authorizer.AttributesRecord{
		User:            userInfo,
		APIGroup:        resource.Group,
		Resource:        resource.Resource,
		Namespace:       namespace,
		Name:            name,
		Verb:            verb,
		ResourceRequest: true,
	})
	if err != nil {
		return err
	}
	if decision != authorizer.DecisionAllow {
		return admission.NewForbidden(a, fmt.Errorf("user %q is not allowed to %s for %q", userInfo.GetName(), operation, resource.Resource))
	}

	return nil
}

func mustCheckProjectTolerationsWhitelist(oldTolerations, tolerations *core.ProjectTolerations) bool {
	if apiequality.Semantic.DeepEqual(oldTolerations, tolerations) {
		return false
	}
	if oldTolerations == nil && tolerations != nil {
		return !apiequality.Semantic.DeepEqual(nil, tolerations.Whitelist)
	}
	if oldTolerations != nil && tolerations == nil {
		return !apiequality.Semantic.DeepEqual(oldTolerations.Whitelist, nil)
	}
	return !apiequality.Semantic.DeepEqual(oldTolerations.Whitelist, tolerations.Whitelist)
}

func mustCheckProjectOwner(oldOwner *rbacv1.Subject, owner *rbacv1.Subject) bool {
	return !apiequality.Semantic.DeepEqual(oldOwner, owner)
}

func mustCheckProjectMembers(oldMembers, members []core.ProjectMember) bool {
	if apiequality.Semantic.DeepEqual(oldMembers, members) {
		return false
	}

	return !findNonServiceAccountsWithRoles(oldMembers).Equal(findNonServiceAccountsWithRoles(members))
}

// membership is a data structure representing project member with one of its roles.
// Project members with multiple roles can create a membership for each role.
// Members with no roles associated, can create a membership with empty role.
type membership struct {
	member string
	role   string
}

func findNonServiceAccountsWithRoles(members []core.ProjectMember) sets.Set[membership] {
	result := sets.New[membership]()

	for _, member := range members {
		if !isServiceAccountSubject(member.Subject) {
			memberKey := memberSubjectKey(member.Subject)
			// Create a unique key that includes both subject and roles
			for _, role := range member.Roles {
				result.Insert(membership{member: memberKey, role: role})
			}
			// If no roles are specified, still create an entry with empty role
			if len(member.Roles) == 0 {
				result.Insert(membership{member: memberKey, role: ""})
			}
		}
	}

	return result
}

func isServiceAccountSubject(subject rbacv1.Subject) bool {
	// Service account groups, e.g. (subject.Kind == "Group" && strings.HasPrefix(subject.Name, serviceaccount.ServiceAccountGroupPrefix))
	// are not considered as service account subjects, otherwise it would allow project admins to manage also service account groups
	// which is not allowed (see docs/usage/project/projects.md#user-access-management).
	var (
		isServiceAccount              = subject.APIGroup == "" && subject.Kind == rbacv1.ServiceAccountKind
		isServiceAccountAsUserSubject = subject.APIGroup == rbacv1.GroupName && subject.Kind == rbacv1.UserKind &&
			strings.HasPrefix(subject.Name, serviceaccount.ServiceAccountUsernamePrefix)
	)

	return isServiceAccount || isServiceAccountAsUserSubject
}

func memberSubjectKey(subject rbacv1.Subject) string {
	return subject.Kind + subject.Name
}

func mustCheckKubernetes(oldKubernetes, kubernetes *core.KubernetesSettings) bool {
	return !apiequality.Semantic.DeepEqual(oldKubernetes, kubernetes)
}

func mustCheckMachineImages(oldMachineImages, machineImages []core.MachineImage) bool {
	return !apiequality.Semantic.DeepEqual(oldMachineImages, machineImages)
}

func mustCheckProviderConfig(oldProviderConfig, providerConfig *runtime.RawExtension) bool {
	return !apiequality.Semantic.DeepEqual(oldProviderConfig, providerConfig)
}

func mustCheckIfShootIsSelfHosted(oldShoot, shoot *core.Shoot) bool {
	return !apiequality.Semantic.DeepEqual(helper.ControlPlaneWorkerPoolForShoot(oldShoot.Spec.Provider.Workers), helper.ControlPlaneWorkerPoolForShoot(shoot.Spec.Provider.Workers))
}
