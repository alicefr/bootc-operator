// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/conversion"

	bootcv1alpha1 "github.com/bootc-dev/bootc-operator/api/v1alpha1"
	bootcv1alpha2 "github.com/bootc-dev/bootc-operator/api/v1alpha2"
)

// ConvertPath is the path the CRDs name in their conversion config.
const ConvertPath = "/convert"

// Server serves the CRD conversion webhook.
//
// It is not the manager's own webhook server. That one fails to start when
// the certificate files are missing, which they are until the first rotation
// has written the Secret and the kubelet has mounted it, so Server waits for
// Ready before it starts listening.
type Server struct {
	// Options holds the address and certificate directory to serve with.
	Options webhook.Options

	// Ready is closed once the certificate files exist.
	Ready <-chan struct{}

	server atomic.Pointer[webhook.Server]
}

// StartedChecker returns a check that fails until the server is listening,
// and so also until the certificate files exist.
func (s *Server) StartedChecker() healthz.Checker {
	return func(req *http.Request) error {
		server := s.server.Load()
		if server == nil {
			return errors.New("conversion server has not started yet")
		}
		return (*server).StartedChecker()(req)
	}
}

// NeedLeaderElection reports false: every replica converts, not only the
// leader, as the API server may call any of them.
func (*Server) NeedLeaderElection() bool { return false }

// Start serves conversions until ctx is done.
func (s *Server) Start(ctx context.Context) error {
	select {
	case <-s.Ready:
	case <-ctx.Done():
		return nil
	}

	opts := s.Options
	opts.TLSOpts = append(opts.TLSOpts, func(c *tls.Config) {
		c.MinVersion = tls.VersionTLS12
		// Avoid HTTP/2: the API server does not need it, and it carries
		// avoidable denial of service exposure.
		c.NextProtos = []string{"http/1.1"}
	})
	server := webhook.NewServer(opts)
	handler, err := NewConversionHandler()
	if err != nil {
		return err
	}
	server.Register(ConvertPath, handler)
	s.server.Store(&server)
	return server.Start(ctx)
}

// NewConversionHandler returns the handler that converts between every
// served version of the API. It has its own scheme, so the types it needs
// to see do not have to be registered in the scheme the manager's clients
// use.
func NewConversionHandler() (http.Handler, error) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		bootcv1alpha1.AddToScheme,
		bootcv1alpha2.AddToScheme,
	} {
		if err := add(scheme); err != nil {
			return nil, fmt.Errorf("building conversion scheme: %w", err)
		}
	}
	return conversion.NewWebhookHandler(scheme, conversion.NewRegistry()), nil
}
