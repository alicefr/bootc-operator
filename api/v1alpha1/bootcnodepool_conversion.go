// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"sigs.k8s.io/controller-runtime/pkg/conversion"

	"github.com/bootc-dev/bootc-operator/api/v1alpha2"
)

var _ conversion.Convertible = &BootcNodePool{}

// ConvertTo converts this BootcNodePool to the v1alpha2 hub version.
func (obj *BootcNodePool) ConvertTo(dstRaw conversion.Hub) error {
	dst, err := hubAs[*v1alpha2.BootcNodePool](dstRaw, obj)
	if err != nil {
		return err
	}
	obj.ObjectMeta.DeepCopyInto(&dst.ObjectMeta)
	if err := convertSection(&obj.Spec, &dst.Spec); err != nil {
		return err
	}
	return convertSection(&obj.Status, &dst.Status)
}

// ConvertFrom converts the v1alpha2 hub version of BootcNodePool to this version.
func (obj *BootcNodePool) ConvertFrom(srcRaw conversion.Hub) error {
	src, err := hubAs[*v1alpha2.BootcNodePool](srcRaw, obj)
	if err != nil {
		return err
	}
	src.ObjectMeta.DeepCopyInto(&obj.ObjectMeta)
	if err := convertSection(&src.Spec, &obj.Spec); err != nil {
		return err
	}
	return convertSection(&src.Status, &obj.Status)
}
