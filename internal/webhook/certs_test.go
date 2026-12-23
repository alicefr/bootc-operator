// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	testutil "github.com/bootc-dev/bootc-operator/test/util"
)

const (
	pollInterval = 200 * time.Millisecond
	pollTimeout  = 30 * time.Second
)

func TestDNSNames(t *testing.T) {
	NewWithT(t).Expect(DNSNames("ns")).To(Equal([]string{
		"bootc-operator-webhook.ns.svc",
		"bootc-operator-webhook.ns.svc.cluster.local",
	}))
}

// newTestCRD returns a CRD that names the webhook Service for conversion, as
// the real ones do, but with a group of its own so it cannot interfere with
// them.
func newTestCRD() *apiextensionsv1.CustomResourceDefinition {
	schema := &apiextensionsv1.JSONSchemaProps{Type: "object", XPreserveUnknownFields: new(true)}
	version := func(name string, storage bool) apiextensionsv1.CustomResourceDefinitionVersion {
		return apiextensionsv1.CustomResourceDefinitionVersion{
			Name:   name,
			Served: true, Storage: storage,
			Schema: &apiextensionsv1.CustomResourceValidation{OpenAPIV3Schema: schema},
		}
	}
	return &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "widgets.test.bootc.dev"},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: "test.bootc.dev",
			Scope: apiextensionsv1.ClusterScoped,
			Names: apiextensionsv1.CustomResourceDefinitionNames{
				Plural: "widgets", Singular: "widget", Kind: "Widget", ListKind: "WidgetList",
			},
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{
				version("v1", true), version("v2", false),
			},
			Conversion: &apiextensionsv1.CustomResourceConversion{
				Strategy: apiextensionsv1.WebhookConverter,
				Webhook: &apiextensionsv1.WebhookConversion{
					ConversionReviewVersions: []string{"v1"},
					ClientConfig: &apiextensionsv1.WebhookClientConfig{
						Service: &apiextensionsv1.ServiceReference{
							Name:      ServiceName,
							Namespace: testutil.OperatorNamespaceName,
							Path:      new(ConvertPath),
						},
					},
				},
			},
		},
	}
}

// TestManager runs the webhook manager against an API server, standing in for
// the kubelet by copying the Secret data into the cert directory. It checks
// that the certificate published is valid for every name of the Service, that
// its CA reaches the CRD, and that the server answers with that certificate
// once it is ready.
func TestManager(t *testing.T) {
	g := NewWithT(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testutil.OperatorNamespaceName}}
	g.Expect(k8sClient.Create(ctx, ns)).To(Succeed())
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Namespace: testutil.OperatorNamespaceName,
		Name:      CertSecretName,
	}}
	g.Expect(k8sClient.Create(ctx, secret)).To(Succeed())

	crd := newTestCRD()
	g.Expect(k8sClient.Create(ctx, crd)).To(Succeed())

	certDir := t.TempDir()
	port := freePort(t)
	probeAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort(t)))
	mgr, ready, err := NewManager(restConfig, Options{
		Namespace:          testutil.OperatorNamespaceName,
		CertDir:            certDir,
		Port:               port,
		HealthProbeAddress: probeAddr,
		CRDNames:           []string{crd.Name},
	})
	g.Expect(err).NotTo(HaveOccurred())

	done := make(chan error, 1)
	go func() { done <- mgr.Start(ctx) }()

	key := types.NamespacedName{Namespace: testutil.OperatorNamespaceName, Name: CertSecretName}
	g.Eventually(func(g Gomega) {
		g.Expect(k8sClient.Get(ctx, key, secret)).To(Succeed())
		g.Expect(secret.Data).To(HaveKey("ca.crt"))
		g.Expect(secret.Data).To(HaveKey("tls.crt"))
		g.Expect(secret.Data).To(HaveKey("tls.key"))
	}, pollTimeout, pollInterval).Should(Succeed())

	roots := x509.NewCertPool()
	g.Expect(roots.AppendCertsFromPEM(secret.Data["ca.crt"])).To(BeTrue())
	block, _ := pem.Decode(secret.Data["tls.crt"])
	g.Expect(block).NotTo(BeNil())
	cert, err := x509.ParseCertificate(block.Bytes)
	g.Expect(err).NotTo(HaveOccurred())
	for _, name := range DNSNames(testutil.OperatorNamespaceName) {
		_, err := cert.Verify(x509.VerifyOptions{DNSName: name, Roots: roots})
		g.Expect(err).NotTo(HaveOccurred(), "name %s", name)
	}

	g.Eventually(func(g Gomega) {
		g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: crd.Name}, crd)).To(Succeed())
		g.Expect(crd.Spec.Conversion.Webhook.ClientConfig.CABundle).To(Equal(secret.Data["ca.crt"]))
	}, pollTimeout, pollInterval).Should(Succeed())

	probe := func(path string) (int, error) {
		resp, err := http.Get("http://" + probeAddr + path)
		if err != nil {
			return 0, err
		}
		return resp.StatusCode, resp.Body.Close()
	}
	g.Eventually(func() (int, error) { return probe("/healthz") }, pollTimeout, pollInterval).
		Should(Equal(http.StatusOK))
	g.Expect(ready).NotTo(BeClosed(), "must not be ready before the certificate files are mounted")
	g.Expect(probe("/readyz")).To(Equal(http.StatusInternalServerError))
	for file, data := range map[string][]byte{
		"tls.crt": secret.Data["tls.crt"],
		"tls.key": secret.Data["tls.key"],
	} {
		g.Expect(os.WriteFile(filepath.Join(certDir, file), data, 0o600)).To(Succeed())
	}
	g.Eventually(ready, pollTimeout).Should(BeClosed())
	g.Eventually(func() (int, error) { return probe("/readyz") }, pollTimeout, pollInterval).
		Should(Equal(http.StatusOK))

	// The server answers a conversion request over TLS, verified with the CA
	// the CRDs get.
	httpClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		RootCAs:    roots,
		ServerName: DNSNames(testutil.OperatorNamespaceName)[0],
	}}}
	url := "https://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) + ConvertPath
	g.Eventually(func(g Gomega) {
		resp, err := httpClient.Post(url, "application/json", strings.NewReader(emptyReview))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(resp.Body.Close()).To(Succeed())
		g.Expect(resp.StatusCode).To(Equal(http.StatusOK))
	}, pollTimeout, pollInterval).Should(Succeed())

	cancel()
	g.Eventually(done, pollTimeout).Should(Receive(BeNil()))
}

const emptyReview = `{"apiVersion":"apiextensions.k8s.io/v1","kind":"ConversionReview",` +
	`"request":{"uid":"u","desiredAPIVersion":"node.bootc.dev/v1alpha2","objects":[]}}`

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}
