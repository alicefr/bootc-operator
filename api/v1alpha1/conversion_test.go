// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	. "github.com/onsi/gomega"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/conversion"
	"sigs.k8s.io/randfill"

	"github.com/bootc-dev/bootc-operator/api/v1alpha2"
)

// roundTripIterations is how many random objects each round trip checks.
const roundTripIterations = 200

// newFuzzer returns a filler that only produces values the JSON encoding
// of the API types can carry: whole-second times and IntOrStrings with a
// valid type.
func newFuzzer(seed int64) *randfill.Filler {
	return randfill.NewWithSeed(seed).NilChance(0.3).NumElements(0, 3).Funcs(
		func(t *metav1.Time, c randfill.Continue) {
			*t = metav1.NewTime(time.Unix(c.Int63n(1<<32), 0).UTC())
		},
		func(v *intstr.IntOrString, c randfill.Continue) {
			if c.Bool() {
				*v = intstr.FromInt32(c.Int31n(100))
				return
			}
			*v = intstr.FromString(fmt.Sprintf("%d%%", c.Intn(100)))
		},
	)
}

type kind struct {
	name     string
	newSpoke func() conversion.Convertible
	newHub   func() conversion.Hub
}

var kinds = []kind{
	{
		name:     "BootcNode",
		newSpoke: func() conversion.Convertible { return &BootcNode{} },
		newHub:   func() conversion.Hub { return &v1alpha2.BootcNode{} },
	},
	{
		name:     "BootcNodePool",
		newSpoke: func() conversion.Convertible { return &BootcNodePool{} },
		newHub:   func() conversion.Hub { return &v1alpha2.BootcNodePool{} },
	},
	{
		name:     "BootcOperatorConfig",
		newSpoke: func() conversion.Convertible { return &BootcOperatorConfig{} },
		newHub:   func() conversion.Hub { return &v1alpha2.BootcOperatorConfig{} },
	},
}

// fill sets every field of obj, metadata included, to a random value
// derived from seed. The type metadata is cleared because the webhook,
// not the conversion, sets it.
func fill(seed int64, obj runtime.Object) {
	newFuzzer(seed).Fill(obj)
	obj.GetObjectKind().SetGroupVersionKind(schema.GroupVersionKind{})
}

// TestConversionRoundTrip checks that no field is lost in either
// direction: an object written through one version must read back the
// same through the other.
func TestConversionRoundTrip(t *testing.T) {
	for _, k := range kinds {
		t.Run(k.name+"/spoke-hub-spoke", func(t *testing.T) {
			g := NewWithT(t)
			for i := range roundTripIterations {
				spoke := k.newSpoke()
				fill(int64(i), spoke)

				hub := k.newHub()
				g.Expect(spoke.ConvertTo(hub)).To(Succeed())
				back := k.newSpoke()
				g.Expect(back.ConvertFrom(hub)).To(Succeed())

				g.Expect(apiequality.Semantic.DeepEqual(spoke, back)).To(BeTrue(),
					"seed %d: %s", i, cmp.Diff(spoke, back))
			}
		})
		t.Run(k.name+"/hub-spoke-hub", func(t *testing.T) {
			g := NewWithT(t)
			for i := range roundTripIterations {
				hub := k.newHub()
				fill(int64(i), hub)

				spoke := k.newSpoke()
				g.Expect(spoke.ConvertFrom(hub)).To(Succeed())
				back := k.newHub()
				g.Expect(spoke.ConvertTo(back)).To(Succeed())

				g.Expect(apiequality.Semantic.DeepEqual(hub, back)).To(BeTrue(),
					"seed %d: %s", i, cmp.Diff(hub, back))
			}
		})
	}
}

// TestConversionKeepsMetadata checks that the metadata is copied, not
// shared, so changing the converted object cannot alter the source.
func TestConversionKeepsMetadata(t *testing.T) {
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			g := NewWithT(t)
			spoke := k.newSpoke()
			spokeMeta, err := meta.Accessor(spoke)
			g.Expect(err).NotTo(HaveOccurred())
			spokeMeta.SetName("obj")
			spokeMeta.SetLabels(map[string]string{"a": "b"})

			hub := k.newHub()
			g.Expect(spoke.ConvertTo(hub)).To(Succeed())
			hubMeta, err := meta.Accessor(hub)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(hubMeta.GetName()).To(Equal("obj"))
			g.Expect(hubMeta.GetLabels()).To(Equal(map[string]string{"a": "b"}))

			hubMeta.GetLabels()["a"] = "changed"
			g.Expect(spokeMeta.GetLabels()).To(HaveKeyWithValue("a", "b"))
		})
	}
}

// TestConversionRejectsForeignHub checks that a type other than the
// version's own hub is an error rather than a panic.
func TestConversionRejectsForeignHub(t *testing.T) {
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			g := NewWithT(t)
			spoke := k.newSpoke()
			var wrong conversion.Hub = &v1alpha2.BootcNodePool{}
			if k.name == "BootcNodePool" {
				wrong = &v1alpha2.BootcNode{}
			}
			g.Expect(spoke.ConvertTo(wrong)).To(MatchError(ContainSubstring("cannot convert")))
			g.Expect(spoke.ConvertFrom(wrong)).To(MatchError(ContainSubstring("cannot convert")))
		})
	}
}
