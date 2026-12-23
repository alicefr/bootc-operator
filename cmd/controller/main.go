// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	bootcv1alpha2 "github.com/bootc-dev/bootc-operator/api/v1alpha2"
	"github.com/bootc-dev/bootc-operator/internal/config"
	"github.com/bootc-dev/bootc-operator/internal/controller"
	"github.com/bootc-dev/bootc-operator/internal/pullsecret"
	"github.com/bootc-dev/bootc-operator/internal/registry"
	"github.com/bootc-dev/bootc-operator/internal/version"
	"github.com/bootc-dev/bootc-operator/internal/webhook"
)

const (
	configRetryInterval = 2 * time.Second
	configRetryTimeout  = time.Minute
)

const namespacePath = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func detectNamespace() string {
	if ns := os.Getenv("POD_NAMESPACE"); ns != "" {
		return ns
	}
	if data, err := os.ReadFile(namespacePath); err == nil {
		return strings.TrimSpace(string(data))
	}
	return ""
}

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(bootcv1alpha2.AddToScheme(scheme))
}

func main() {
	var enableLeaderElection bool
	var showVersion bool
	var probeAddr string
	var tagResolutionInterval time.Duration
	var allowInsecureRegistry bool
	var pullSecretNamespacesFlag string
	var webhookCertDir string
	flag.StringVar(
		&probeAddr,
		"health-probe-bind-address",
		":8081",
		"The address the probe endpoint binds to.",
	)
	flag.DurationVar(
		&tagResolutionInterval,
		config.TagResolutionIntervalFlag,
		time.Duration(bootcv1alpha2.DefaultTagResolutionPeriodSeconds)*time.Second,
		"How often to re-resolve tag-based image refs.",
	)
	flag.BoolVar(
		&allowInsecureRegistry,
		config.AllowInsecureRegistryFlag,
		false,
		"Allow falling back to HTTP when resolving tag-based image refs against registries that do not serve TLS.",
	)
	flag.StringVar(
		&pullSecretNamespacesFlag,
		config.PullSecretNamespacesFlag,
		"",
		"Comma-separated extra namespaces that pools may reference pull secrets from. "+
			"The operator namespace is always allowed.",
	)
	flag.StringVar(
		&webhookCertDir,
		"webhook-cert-dir",
		webhook.DefaultCertDir,
		"Directory where the webhook certificate Secret is mounted.",
	)
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.BoolVar(&showVersion, "version", false, "Print version and exit.")
	opts := zap.Options{
		Development: true,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()
	if showVersion {
		fmt.Println(version.String())
		return
	}
	explicit := config.ExplicitFlags(flag.CommandLine)

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	setupLog.Info(
		"starting",
		"component",
		"controller",
		"version",
		version.Version,
		"commit",
		version.GitCommit,
	)

	ctx := ctrl.SetupSignalHandler()
	restConfig := ctrl.GetConfigOrDie()
	operatorNamespace := detectNamespace()
	if operatorNamespace == "" {
		setupLog.Error(nil, "Operator namespace unknown; set POD_NAMESPACE")
		os.Exit(1)
	}

	// The webhook must be up before anything lists objects that may need
	// converting, which includes loading the configuration below.
	webhookReady, stopWebhook := startWebhook(
		ctx,
		restConfig,
		operatorNamespace,
		webhookCertDir,
		probeAddr,
	)

	operatorConfig, err := loadConfig(ctx, restConfig, webhookReady)
	if err != nil {
		setupLog.Error(err, "Failed to load operator configuration")
		os.Exit(1)
	}
	if err := config.ApplyToFlags(flag.CommandLine, operatorConfig); err != nil {
		setupLog.Error(err, "Failed to apply operator configuration")
		os.Exit(1)
	}
	pullSecretNamespaces, err := controller.ParsePullSecretNamespaces(
		pullSecretNamespacesFlag,
		operatorNamespace,
	)
	if err != nil {
		setupLog.Error(err, "Invalid pull secret namespace configuration")
		os.Exit(1)
	}
	setupLog.Info("Pull secret namespaces", "namespaces", pullSecretNamespaces)

	config.LogSource(
		setupLog,
		operatorConfig,
		explicit,
		config.AllowInsecureRegistryFlag,
		config.TagResolutionIntervalFlag,
		config.PullSecretNamespacesFlag,
	)

	mgr, err := ctrl.NewManager(restConfig, ctrl.Options{
		Scheme: scheme,
		// The probes are served by the webhook manager.
		HealthProbeBindAddress: "0",
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "bootc-operator.bootc.dev",
		Cache: cache.Options{
			ByObject: controller.SecretCacheByObject(pullSecretNamespaces),
		},
	})
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		os.Exit(1)
	}

	if err := pullsecret.IndexPoolPullSecretRef(
		context.Background(),
		mgr.GetFieldIndexer(),
	); err != nil {
		setupLog.Error(err, "Failed to index pools by pull secret")
		os.Exit(1)
	}

	kubeClient, err := kubernetes.NewForConfig(mgr.GetConfig())
	if err != nil {
		setupLog.Error(err, "Failed to create Kubernetes clientset")
		os.Exit(1)
	}

	if err := (&controller.BootcNodePoolReconciler{
		Client:                mgr.GetClient(),
		Scheme:                mgr.GetScheme(),
		KubeClient:            kubeClient,
		EventNamespace:        operatorNamespace,
		TagResolver:           &registry.GGCRResolver{AllowInsecure: allowInsecureRegistry},
		TagResolutionInterval: tagResolutionInterval,
		PullSecretNamespaces:  pullSecretNamespaces,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "bootcnodepool")
		os.Exit(1)
	}

	if err := (&pullsecret.PullSecretAggregator{
		Client:               mgr.GetClient(),
		Namespace:            operatorNamespace,
		PullSecretNamespaces: pullSecretNamespaces,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "pullsecretaggregator")
		os.Exit(1)
	}

	// +kubebuilder:scaffold:builder

	setupLog.Info("Starting manager")
	err = mgr.Start(ctx)
	stopWebhook()
	if err != nil {
		setupLog.Error(err, "Failed to run manager")
		os.Exit(1)
	}
}

// loadConfig loads the operator configuration once the webhook can convert,
// retrying for a while: the Service takes a moment to route to this pod after
// its readiness probe starts passing.
func loadConfig(
	ctx context.Context,
	restConfig *rest.Config,
	webhookReady <-chan struct{},
) (*bootcv1alpha2.BootcOperatorConfig, error) {
	select {
	case <-webhookReady:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var operatorConfig *bootcv1alpha2.BootcOperatorConfig
	var lastErr error
	err := wait.PollUntilContextTimeout(ctx, configRetryInterval, configRetryTimeout, true,
		func(ctx context.Context) (bool, error) {
			operatorConfig, lastErr = config.Load(ctx, restConfig, scheme)
			if lastErr != nil {
				setupLog.Info("Retrying to load operator configuration", "error", lastErr.Error())
			}
			return lastErr == nil, nil
		})
	if err != nil && lastErr != nil {
		return nil, lastErr
	}
	return operatorConfig, err
}

// startWebhook runs the manager that keeps the webhook certificate valid,
// serves conversions and answers the pod's probes. It returns a channel
// closed when the certificate is ready and a function that stops the manager
// and waits for it. A failure of the webhook exits the process.
//
// The webhook outlives ctx: it keeps converting until the operator's manager
// has stopped, as the Service still routes to this pod until it exits.
func startWebhook(
	ctx context.Context,
	restConfig *rest.Config,
	namespace, certDir, probeAddr string,
) (<-chan struct{}, func()) {
	mgr, ready, err := webhook.NewManager(restConfig, webhook.Options{
		Namespace:          namespace,
		CertDir:            certDir,
		Port:               webhook.Port,
		HealthProbeAddress: probeAddr,
		CRDNames:           webhook.CRDNames,
	})
	if err != nil {
		setupLog.Error(err, "Failed to set up the webhook")
		os.Exit(1)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := mgr.Start(ctx); err != nil {
			setupLog.Error(err, "Failed to run the webhook")
			os.Exit(1)
		}
	}()
	return ready, func() {
		cancel()
		<-stopped
	}
}
