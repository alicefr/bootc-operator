// SPDX-License-Identifier: Apache-2.0

// Package webhook keeps the serving certificate of the CRD conversion webhook
// valid.
package webhook

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/open-policy-agent/cert-controller/pkg/rotator"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

const (
	// ServiceName is the name of the Service in front of the webhook. The
	// CRDs name it in their conversion config and the CRDs may be installed
	// by a different Helm release than the operator, so it cannot depend on
	// the release name.
	ServiceName = "bootc-operator-webhook"

	// CertSecretName is the Secret that holds the CA and the serving
	// certificate. It must exist before the manager starts; the manager
	// only fills it.
	CertSecretName = "bootc-operator-webhook-cert"

	// DefaultCertDir is where the certificate Secret is mounted.
	DefaultCertDir = "/etc/bootc-operator/webhook-certs"

	caName         = "bootc-operator-webhook-ca"
	caOrganization = "bootc-operator"
)

// The resource name in this rule must match CertSecretName.
// +kubebuilder:rbac:groups="",namespace=system,resources=secrets,resourceNames=bootc-operator-webhook-cert,verbs=update

// DNSNames returns the names the API server may use to reach the webhook
// Service in the given namespace. The first is the name the API server
// dials; the second is the same name with the default cluster domain.
func DNSNames(namespace string) []string {
	return []string{
		fmt.Sprintf("%s.%s.svc", ServiceName, namespace),
		fmt.Sprintf("%s.%s.svc.cluster.local", ServiceName, namespace),
	}
}

// Options configures the webhook manager.
type Options struct {
	// Namespace is the operator's namespace, where the certificate Secret
	// and the Service are.
	Namespace string

	// CertDir is where the certificate Secret is mounted.
	CertDir string

	// HealthProbeAddress is where to serve the liveness and readiness
	// probes of the pod, or empty or "0" for none.
	HealthProbeAddress string
}

// NewManager returns a manager that only keeps the webhook certificate valid
// and answers the pod's probes: it is ready once the certificate files are in
// the cert directory, which is also when the returned channel is closed.
//
// It is a manager of its own, to be started before the operator's. A manager
// starts such runnables only after its caches have synced, and the operator's
// caches will need the webhook this certificate is for.
//
// Every replica runs it, not only the leader: each one needs the
// certificate files in its own mount before it can serve conversions.
func NewManager(cfg *rest.Config, o Options) (ctrl.Manager, <-chan struct{}, error) {
	managerScheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(managerScheme); err != nil {
		return nil, nil, fmt.Errorf("building webhook manager scheme: %w", err)
	}
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:                 managerScheme,
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: o.HealthProbeAddress,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("creating webhook manager: %w", err)
	}

	names := DNSNames(o.Namespace)
	ready := make(chan struct{})
	err = rotator.AddRotator(mgr, &rotator.CertRotator{
		SecretKey:      types.NamespacedName{Namespace: o.Namespace, Name: CertSecretName},
		CertDir:        o.CertDir,
		CAName:         caName,
		CAOrganization: caOrganization,
		DNSName:        names[0],
		ExtraDNSNames:  names[1:],
		IsReady:        ready,
		// The server watches the files, so a refreshed certificate needs no
		// restart.
		RestartOnSecretRefresh: false,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("adding certificate rotator: %w", err)
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return nil, nil, fmt.Errorf("adding health check: %w", err)
	}
	if err := mgr.AddReadyzCheck("webhook-certs", readyCheck(ready)); err != nil {
		return nil, nil, fmt.Errorf("adding ready check: %w", err)
	}
	return mgr, ready, nil
}

// readyCheck returns a check that fails until ready is closed.
func readyCheck(ready <-chan struct{}) healthz.Checker {
	return func(*http.Request) error {
		select {
		case <-ready:
			return nil
		default:
			return errors.New("webhook certificates are not ready")
		}
	}
}
