// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package shootstate

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1beta1helper "github.com/gardener/gardener/pkg/api/core/v1beta1/helper"
	apiextensions "github.com/gardener/gardener/pkg/api/extensions"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	v1beta1constants "github.com/gardener/gardener/pkg/apis/core/v1beta1/constants"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
)

// computeExtensionSpecs returns the specs of the extension resources in the given namespace whose specs are required for
// restoring them, but cannot be computed from the Shoot: the values of DNSRecords (e.g., the IP addresses of load
// balancers) and the endpoints of SelfHostedShootExposures (the control plane nodes).
func computeExtensionSpecs(ctx context.Context, seedClient client.Client, namespace string) ([]gardencorev1beta1.GardenerResourceData, error) {
	var data []gardencorev1beta1.GardenerResourceData

	for _, extension := range []struct {
		objKind           string
		newObjectListFunc func() client.ObjectList
		specFunc          func(runtime.Object) any
	}{
		{
			extensionsv1alpha1.DNSRecordResource,
			func() client.ObjectList { return &extensionsv1alpha1.DNSRecordList{} },
			func(obj runtime.Object) any { return &obj.(*extensionsv1alpha1.DNSRecord).Spec },
		},
		{
			extensionsv1alpha1.SelfHostedShootExposureResource,
			func() client.ObjectList { return &extensionsv1alpha1.SelfHostedShootExposureList{} },
			func(obj runtime.Object) any { return &obj.(*extensionsv1alpha1.SelfHostedShootExposure).Spec },
		},
	} {
		objList := extension.newObjectListFunc()
		if err := seedClient.List(ctx, objList, client.InNamespace(namespace)); err != nil {
			return nil, fmt.Errorf("failed to list extension resources of kind %s: %w", extension.objKind, err)
		}

		if err := meta.EachListItem(objList, func(obj runtime.Object) error {
			extensionObj, err := apiextensions.Accessor(obj)
			if err != nil {
				return fmt.Errorf("failed accessing extension object: %w", err)
			}
			if extensionObj.GetDeletionTimestamp() != nil {
				return nil
			}

			// Like the referenced resources, the spec is converted to unstructured first, so that its JSON representation
			// doesn't change when the ShootState is decoded and encoded again (e.g., by the API server).
			spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(extension.specFunc(obj))
			if err != nil {
				return fmt.Errorf("failed converting spec of %s %s to unstructured: %w", extension.objKind, extensionObj.GetName(), err)
			}
			raw, err := json.Marshal(spec)
			if err != nil {
				return fmt.Errorf("failed marshalling spec of %s %s: %w", extension.objKind, extensionObj.GetName(), err)
			}

			data = append(data, gardencorev1beta1.GardenerResourceData{
				Name: ExtensionSpecDataName(extension.objKind, extensionObj.GetName()),
				Type: v1beta1constants.DataTypeExtensionSpec,
				Data: runtime.RawExtension{Raw: raw},
			})
			return nil
		}); err != nil {
			return nil, err
		}
	}

	return data, nil
}

// ExtensionSpecDataName returns the name of the entry in the gardener data of the ShootState that contains the spec of
// the extension resource with the given kind and name.
func ExtensionSpecDataName(kind, name string) string {
	return strings.ToLower(kind) + "-" + name
}

// GetExtensionSpec reads the spec of the extension resource with the given kind and name from the gardener data of the
// given ShootState into the given spec. It returns false if the ShootState doesn't contain it.
func GetExtensionSpec(shootState *gardencorev1beta1.ShootState, kind, name string, spec any) (bool, error) {
	gardenerData := v1beta1helper.GardenerResourceDataList(shootState.Spec.Gardener)
	data := gardenerData.Get(ExtensionSpecDataName(kind, name))
	if data == nil || data.Type != v1beta1constants.DataTypeExtensionSpec {
		return false, nil
	}

	if err := json.Unmarshal(data.Data.Raw, spec); err != nil {
		return false, fmt.Errorf("failed unmarshalling spec of %s %s: %w", kind, name, err)
	}
	return true, nil
}
