// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package workloadidentity

import (
	"context"
	"strings"
	"uuid"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/storage/names"

	"github.com/gardener/gardener/pkg/api"
	"github.com/gardener/gardener/pkg/api/security/validation"
	"github.com/gardener/gardener/pkg/apis/security"
)

type workloadIdentityStrategy struct {
	runtime.ObjectTyper
	names.NameGenerator
}

// Strategy defines the storage strategy for WorkloadIdentity.
var Strategy = workloadIdentityStrategy{api.Scheme, names.SimpleNameGenerator}

func (workloadIdentityStrategy) NamespaceScoped() bool {
	return true
}

func (s workloadIdentityStrategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	// During creation, the resource name (when generateName is used) and UID are set after all mutating plugins,
	// also after defaulting. Because of this, it is not possible to set the `status.sub` field
	// neither with the static default, nor with admission plugin (built-in or dynamic webhook).
	// ref: https://github.com/kubernetes/kubernetes/issues/46107#issuecomment-537601110

	wi := obj.(*security.WorkloadIdentity)
	if string(wi.GetUID()) == "" {
		wi.SetUID(types.UID(uuid.New().String()))
	}

	if wi.GetName() == "" {
		wi.SetName(s.GenerateName(wi.GetGenerateName()))
	}

	p, d := validation.GetSubClaimPrefixAndDelimiterFunc()
	if wi.Status.Sub == "" {
		wi.Status.Sub = strings.Join([]string{p, wi.GetNamespace(), wi.GetName(), string(wi.GetUID())}, d)
	}
}

func (workloadIdentityStrategy) PrepareForUpdate(_ context.Context, _, _ runtime.Object) {

}

func (workloadIdentityStrategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	workloadidentity := obj.(*security.WorkloadIdentity)
	return validation.ValidateWorkloadIdentity(workloadidentity)
}

func (workloadIdentityStrategy) Canonicalize(_ runtime.Object) {
}

func (workloadIdentityStrategy) AllowCreateOnUpdate(_ context.Context) bool {
	return false
}

func (workloadIdentityStrategy) ValidateUpdate(_ context.Context, newObj, oldObj runtime.Object) field.ErrorList {
	newWorkloadIdentity := newObj.(*security.WorkloadIdentity)
	oldWorkloadIdentity := oldObj.(*security.WorkloadIdentity)
	return validation.ValidateWorkloadIdentityUpdate(newWorkloadIdentity, oldWorkloadIdentity)
}

func (workloadIdentityStrategy) AllowUnconditionalUpdate(_ context.Context) bool {
	return false
}

// WarningsOnCreate returns warnings to the client performing a create.
func (workloadIdentityStrategy) WarningsOnCreate(_ context.Context, _ runtime.Object) []string {
	return nil
}

// WarningsOnUpdate returns warnings to the client performing the update.
func (workloadIdentityStrategy) WarningsOnUpdate(_ context.Context, _, _ runtime.Object) []string {
	return nil
}
