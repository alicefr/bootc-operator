// SPDX-License-Identifier: Apache-2.0

// Package webhook serves the CRD conversion webhook and keeps its serving
// certificate valid.
package webhook

import (
	"fmt"

	"github.com/open-policy-agent/cert-controller/pkg/rotator"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	crwebhook "sigs.k8s.io/controller-runtime/pkg/webhook"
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

	// Port is the port the webhook server listens on.
	Port = 9443

	caName         = "bootc-operator-webhook-ca"
	caOrganization = "bootc-operator"
)

// CRDNames lists the CRDs that name the webhook for conversion and so need
// its CA in their conversion config.
var CRDNames = []string{
	"bootcnodepools.node.bootc.dev",
	"bootcnodes.node.bootc.dev",
	"bootcoperatorconfigs.node.bootc.dev",
}

// The resource name in this rule must match CertSecretName.
// +kubebuilder:rbac:groups="",namespace=system,resources=secrets,resourceNames=bootc-operator-webhook-cert,verbs=update

// Watching cannot be restricted by name, but updating can; the names in the
// second rule must match CRDNames.
// +kubebuilder:rbac:groups=apiextensions.k8s.io,resources=customresourcedefinitions,verbs=get;list;watch
// +kubebuilder:rbac:groups=apiextensions.k8s.io,resources=customresourcedefinitions,resourceNames=bootcnodepools.node.bootc.dev;bootcnodes.node.bootc.dev;bootcoperatorconfigs.node.bootc.dev,verbs=update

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

	// Port is the port the conversion server listens on.
	Port int

	// HealthProbeAddress is where to serve the liveness and readiness
	// probes of the pod, or empty or "0" for none. The probes belong here
	// because the pod must be ready, and so in the Service, for the
	// operator's own manager to start: see NewManager.
	HealthProbeAddress string

	// CRDNames are the CRDs that name the webhook for conversion and need
	// its CA in their conversion config.
	CRDNames []string
}

// NewManager returns a manager that only keeps the webhook certificate valid
// and serves conversions, and answers the pod's probes: it is ready once the
// server is listening. The returned channel is closed once the certificate
// files are present in the cert directory and the CA is published to the
// CRDs.
//
// It must be started before the operator's own manager and not be part of
// it. Once the CRDs convert through the webhook, the operator's caches
// cannot sync while any object is stored in an older version unless some
// webhook answers, and a manager starts the rotation and the server only
// after its caches have synced. Run in the same manager, the replicas of a
// fresh upgrade would wait for each other forever.
//
// The probes are the webhook manager's, not the operator's, for the same
// reason: a pod gets into the Service only once it is ready, and the
// operator's manager cannot start before conversions work.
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
	webhooks := make([]rotator.WebhookInfo, 0, len(o.CRDNames))
	for _, name := range o.CRDNames {
		webhooks = append(webhooks, rotator.WebhookInfo{Name: name, Type: rotator.CRDConversion})
	}
	err = rotator.AddRotator(mgr, &rotator.CertRotator{
		SecretKey:      types.NamespacedName{Namespace: o.Namespace, Name: CertSecretName},
		CertDir:        o.CertDir,
		CAName:         caName,
		CAOrganization: caOrganization,
		DNSName:        names[0],
		ExtraDNSNames:  names[1:],
		IsReady:        ready,
		Webhooks:       webhooks,
		// The server watches the files, so a refreshed certificate needs no
		// restart.
		RestartOnSecretRefresh: false,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("adding certificate rotator: %w", err)
	}

	server := &Server{
		Options: crwebhook.Options{Port: o.Port, CertDir: o.CertDir},
		Ready:   ready,
	}
	if err := mgr.Add(server); err != nil {
		return nil, nil, fmt.Errorf("adding conversion server: %w", err)
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return nil, nil, fmt.Errorf("adding health check: %w", err)
	}
	if err := mgr.AddReadyzCheck("conversion-server", server.StartedChecker()); err != nil {
		return nil, nil, fmt.Errorf("adding ready check: %w", err)
	}
	return mgr, ready, nil
}
