// SPDX-License-Identifier: Apache-2.0

package v1alpha2

import "sigs.k8s.io/controller-runtime/pkg/conversion"

var (
	_ conversion.Hub = &BootcNode{}
	_ conversion.Hub = &BootcNodePool{}
	_ conversion.Hub = &BootcOperatorConfig{}
)

// Hub marks BootcNode as the hub version for conversion. Every other
// version converts to and from this one.
func (*BootcNode) Hub() {}

// Hub marks BootcNodePool as the hub version for conversion.
func (*BootcNodePool) Hub() {}

// Hub marks BootcOperatorConfig as the hub version for conversion.
func (*BootcOperatorConfig) Hub() {}
