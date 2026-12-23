// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"sigs.k8s.io/controller-runtime/pkg/conversion"

	"github.com/bootc-dev/bootc-operator/api/v1alpha2"
)

var _ conversion.Convertible = &BootcNode{}

// ConvertTo converts this BootcNode to the v1alpha2 hub version.
func (obj *BootcNode) ConvertTo(dstRaw conversion.Hub) error {
	dst, err := hubAs[*v1alpha2.BootcNode](dstRaw, obj)
	if err != nil {
		return err
	}
	obj.ObjectMeta.DeepCopyInto(&dst.ObjectMeta)
	if err := convertSection(&obj.Spec, &dst.Spec); err != nil {
		return err
	}
	return convertSection(&obj.Status, &dst.Status)
}

// ConvertFrom converts the v1alpha2 hub version of BootcNode to this version.
func (obj *BootcNode) ConvertFrom(srcRaw conversion.Hub) error {
	src, err := hubAs[*v1alpha2.BootcNode](srcRaw, obj)
	if err != nil {
		return err
	}
	src.ObjectMeta.DeepCopyInto(&obj.ObjectMeta)
	if err := convertSection(&src.Spec, &obj.Spec); err != nil {
		return err
	}
	return convertSection(&src.Status, &obj.Status)
}
