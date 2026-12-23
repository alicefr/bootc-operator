// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	. "github.com/onsi/gomega"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
)

const (
	apiGroup = "node.bootc.dev"
	v1alpha1 = apiGroup + "/v1alpha1"
	v1alpha2 = apiGroup + "/v1alpha2"
)

// specs holds a valid spec for each kind.
var specs = map[string]map[string]any{
	"BootcNodePool": {
		"nodeSelector": map[string]any{"matchLabels": map[string]any{"pool": "a"}},
		"image":        map[string]any{"ref": "quay.io/example/os:1"},
		"rollout":      map[string]any{"maxUnavailable": int64(2), "paused": true},
	},
	"BootcNode": {
		"desiredImage":      "quay.io/example/os@sha256:0123",
		"desiredImageState": "Staged",
		"rebootPolicy":      "AllowSoftReboot",
	},
	"BootcOperatorConfig": {
		"controller": map[string]any{"allowInsecureRegistry": true},
		"daemon":     map[string]any{},
	},
}

func newObject(apiVersion, kind, name string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"spec": runtime.DeepCopyJSON(specs[kind]),
	}}
	obj.SetAPIVersion(apiVersion)
	obj.SetKind(kind)
	obj.SetName(name)
	return obj
}

func convertRequest(
	t *testing.T,
	desired string,
	objs ...*unstructured.Unstructured,
) *apiextensionsv1.ConversionReview {
	t.Helper()
	g := NewWithT(t)
	review := apiextensionsv1.ConversionReview{
		TypeMeta: metav1.TypeMeta{APIVersion: "apiextensions.k8s.io/v1", Kind: "ConversionReview"},
		Request: &apiextensionsv1.ConversionRequest{
			UID:               types.UID("uid"),
			DesiredAPIVersion: desired,
		},
	}
	for _, o := range objs {
		review.Request.Objects = append(review.Request.Objects, runtime.RawExtension{Object: o})
	}
	body, err := json.Marshal(review)
	g.Expect(err).NotTo(HaveOccurred())

	handler, err := NewConversionHandler()
	g.Expect(err).NotTo(HaveOccurred())
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, ConvertPath, bytes.NewReader(body)))
	g.Expect(rec.Code).To(Equal(http.StatusOK))

	var out apiextensionsv1.ConversionReview
	g.Expect(json.Unmarshal(rec.Body.Bytes(), &out)).To(Succeed())
	g.Expect(out.Response).NotTo(BeNil())
	return &out
}

func TestConversionHandler(t *testing.T) {
	tests := []struct {
		name, from, to string
	}{
		{"up", v1alpha1, v1alpha2},
		{"down", v1alpha2, v1alpha1},
	}
	for _, tt := range tests {
		for kind := range specs {
			t.Run(tt.name+"/"+kind, func(t *testing.T) {
				g := NewWithT(t)
				out := convertRequest(t, tt.to, newObject(tt.from, kind, "obj"))

				g.Expect(out.Response.UID).To(Equal(types.UID("uid")))
				g.Expect(out.Response.Result.Status).
					To(Equal(metav1.StatusSuccess), out.Response.Result.Message)
				g.Expect(out.Response.ConvertedObjects).To(HaveLen(1))

				var got unstructured.Unstructured
				g.Expect(got.UnmarshalJSON(out.Response.ConvertedObjects[0].Raw)).To(Succeed())
				g.Expect(got.GetAPIVersion()).To(Equal(tt.to))
				g.Expect(got.GetKind()).To(Equal(kind))
				g.Expect(got.GetName()).To(Equal("obj"))
				g.Expect(got.Object["spec"]).To(Equal(specs[kind]))
			})
		}
	}
}

func TestConversionHandlerRejectsUnknown(t *testing.T) {
	g := NewWithT(t)
	bad := newObject(v1alpha1, "BootcNodePool", "obj")
	bad.SetKind("Unknown")

	out := convertRequest(t, v1alpha2, bad)
	g.Expect(out.Response.Result.Status).To(Equal(metav1.StatusFailure))
	g.Expect(out.Response.ConvertedObjects).To(BeEmpty())
}
