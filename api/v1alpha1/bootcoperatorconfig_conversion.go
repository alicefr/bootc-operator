// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"sigs.k8s.io/controller-runtime/pkg/conversion"

	"github.com/bootc-dev/bootc-operator/api/v1alpha2"
)

var _ conversion.Convertible = &BootcOperatorConfig{}

// ConvertTo converts this BootcOperatorConfig to the v1alpha2 hub version.
func (obj *BootcOperatorConfig) ConvertTo(dstRaw conversion.Hub) error {
	dst, err := hubAs[*v1alpha2.BootcOperatorConfig](dstRaw, obj)
	if err != nil {
		return err
	}
	obj.ObjectMeta.DeepCopyInto(&dst.ObjectMeta)
	return convertSection(&obj.Spec, &dst.Spec)
}

// ConvertFrom converts the v1alpha2 hub version of BootcOperatorConfig to this version.
func (obj *BootcOperatorConfig) ConvertFrom(srcRaw conversion.Hub) error {
	src, err := hubAs[*v1alpha2.BootcOperatorConfig](srcRaw, obj)
	if err != nil {
		return err
	}
	src.ObjectMeta.DeepCopyInto(&obj.ObjectMeta)
	return convertSection(&src.Spec, &obj.Spec)
}
