// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"strings"
	"testing"

	. "github.com/onsi/gomega"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// TestConversionThroughAPIServer checks the whole path: the API server stores
// objects as v1alpha2, calls the webhook to serve v1alpha1, and the webhook
// converts both ways.
func TestConversionThroughAPIServer(t *testing.T) {
	for kind, spec := range specs {
		t.Run(kind, func(t *testing.T) {
			g := NewWithT(t)
			ctx := t.Context()
			name := "through-api-" + strings.ToLower(kind)

			for _, version := range []string{v1alpha1, v1alpha2} {
				other := v1alpha1
				if version == v1alpha1 {
					other = v1alpha2
				}
				name := name + "-" + version[strings.Index(version, "/")+1:]

				obj := newObject(version, kind, name)
				g.Expect(k8sClient.Create(ctx, obj)).To(Succeed())

				got := &unstructured.Unstructured{}
				got.SetAPIVersion(other)
				got.SetKind(kind)
				g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, got)).To(Succeed())
				g.Expect(got.GetAPIVersion()).To(Equal(other))
				g.Expect(got.Object["spec"]).
					To(Equal(spec), "created as %s, read as %s", version, other)
			}
		})
	}
}

// TestCRDsUseWebhook checks that the API server converts through the webhook
// and that objects are stored as v1alpha2.
func TestCRDsUseWebhook(t *testing.T) {
	g := NewWithT(t)
	for _, name := range CRDNames {
		var crd apiextensionsv1.CustomResourceDefinition
		g.Expect(k8sClient.Get(t.Context(), types.NamespacedName{Name: name}, &crd)).To(Succeed())
		g.Expect(crd.Spec.Conversion).NotTo(BeNil(), name)
		g.Expect(crd.Spec.Conversion.Strategy).To(Equal(apiextensionsv1.WebhookConverter), name)
		g.Expect(crd.Status.StoredVersions).To(Equal([]string{"v1alpha2"}), name)
	}
}
