// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	crwebhook "sigs.k8s.io/controller-runtime/pkg/webhook"

	bootcv1alpha1 "github.com/bootc-dev/bootc-operator/api/v1alpha1"
	bootcv1alpha2 "github.com/bootc-dev/bootc-operator/api/v1alpha2"
)

var (
	restConfig *rest.Config
	k8sClient  client.Client
)

func TestMain(m *testing.M) {
	ctrl.SetLogger(zap.New(zap.UseDevMode(true)))

	for _, add := range []func(*runtime.Scheme) error{
		apiextensionsv1.AddToScheme,
		bootcv1alpha1.AddToScheme,
		bootcv1alpha2.AddToScheme,
	} {
		if err := add(scheme.Scheme); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to add scheme: %v\n", err)
			os.Exit(1)
		}
	}

	// With WebhookInstallOptions set, envtest points the conversion config of
	// every CRD whose types are convertible in Scheme at a local webhook.
	testEnv := &envtest.Environment{
		Scheme:                scheme.Scheme,
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
		WebhookInstallOptions: envtest.WebhookInstallOptions{},
	}
	cfg, err := testEnv.Start()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to start envtest: %v\n", err)
		os.Exit(1)
	}
	restConfig = cfg

	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create client: %v\n", err)
		os.Exit(1)
	}

	webhookOpts := testEnv.WebhookInstallOptions
	ready := make(chan struct{})
	close(ready)
	ctx, cancel := context.WithCancel(context.Background())
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		server := &Server{
			Options: crwebhook.Options{
				Host:    webhookOpts.LocalServingHost,
				Port:    webhookOpts.LocalServingPort,
				CertDir: webhookOpts.LocalServingCertDir,
			},
			Ready: ready,
		}
		if err := server.Start(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "Conversion server exited with error: %v\n", err)
			os.Exit(1)
		}
	}()
	addr := net.JoinHostPort(
		webhookOpts.LocalServingHost,
		strconv.Itoa(webhookOpts.LocalServingPort),
	)
	if err := waitForPort(addr, time.Minute); err != nil {
		fmt.Fprintf(os.Stderr, "Conversion server not reachable: %v\n", err)
		os.Exit(1)
	}

	code := m.Run()

	cancel()
	<-serverDone
	if err := testEnv.Stop(); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to stop envtest: %v\n", err)
	}
	os.Exit(code)
}

func waitForPort(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			return conn.Close()
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}
