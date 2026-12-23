// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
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

// TestManager runs the webhook manager against an API server, standing in for
// the kubelet by copying the Secret data into the cert directory. It checks
// that the certificate published is valid for every name of the Service and
// that the pod is ready only once the certificate files are mounted.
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

	certDir := t.TempDir()
	probeAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort(t)))
	mgr, ready, err := NewManager(restConfig, Options{
		Namespace:          testutil.OperatorNamespaceName,
		CertDir:            certDir,
		HealthProbeAddress: probeAddr,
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

	cancel()
	g.Eventually(done, pollTimeout).Should(Receive(BeNil()))
}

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
