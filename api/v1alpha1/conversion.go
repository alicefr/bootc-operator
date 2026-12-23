// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"encoding/json"
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/conversion"
)

// convertSection copies src into dst through their JSON encoding. Both
// versions share the wire format of everything they have in common, so
// the field names and omission rules cannot drift between a hand-written
// copy of each type and the schema the API server serves. A field that
// exists in only one version is not carried by this copy; the conversion
// of that version has to preserve it another way.
func convertSection[S, D any](src *S, dst *D) error {
	data, err := json.Marshal(src)
	if err != nil {
		return fmt.Errorf("encoding %T: %w", src, err)
	}
	var out D
	if err := json.Unmarshal(data, &out); err != nil {
		return fmt.Errorf("decoding %T: %w", dst, err)
	}
	*dst = out
	return nil
}

// hubAs returns hub as the concrete hub type H, or an error naming both
// types when the webhook hands over something else.
func hubAs[H conversion.Hub](hub conversion.Hub, from any) (H, error) {
	h, ok := hub.(H)
	if !ok {
		var zero H
		return zero, fmt.Errorf("cannot convert %T to or from %T", from, hub)
	}
	return h, nil
}
