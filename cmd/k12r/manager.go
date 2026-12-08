package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	k12rv1alpha1 "github.com/k12r/k12r/api/v1alpha1"
	"github.com/k12r/k12r/internal/controller"
	"github.com/k12r/k12r/internal/store"
)

type managerOptions struct {
	metricsAddr          string
	probeAddr            string
	secureMetrics        bool
	enableLeaderElection bool
	namespace            string
	databaseURL          string
	zap                  zap.Options
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func newManagerCommand() *cobra.Command {
	var o managerOptions
	cmd := &cobra.Command{
		Use:   "manager",
		Short: "Run the k12r cluster manager (controllers, API, proxy)",
		RunE: func(_ *cobra.Command, _ []string) error {
			return runManager(o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.metricsAddr, "metrics-bind-address", "0", "Metrics endpoint address (:8443 for HTTPS, :8080 for HTTP, 0 disables)")
	f.StringVar(&o.probeAddr, "health-probe-bind-address", ":8081", "Health probe endpoint address")
	f.BoolVar(&o.secureMetrics, "metrics-secure", true, "Serve metrics over HTTPS with authn/authz")
	f.BoolVar(&o.enableLeaderElection, "leader-elect", false, "Enable leader election for controllers")
	f.StringVar(&o.namespace, "namespace", envOr("POD_NAMESPACE", "k12r-system"), "Namespace holding k12r secrets")
	f.StringVar(&o.databaseURL, "database-url", os.Getenv("K12R_DATABASE_URL"), "PostgreSQL DSN (env K12R_DATABASE_URL)")
	gfs := flag.NewFlagSet("zap", flag.ExitOnError)
	o.zap.BindFlags(gfs)
	f.AddGoFlagSet(gfs)
	return cmd
}

func runManager(o managerOptions) error {
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&o.zap)))
	setupLog := ctrl.Log.WithName("setup")
	ctx := ctrl.SetupSignalHandler()

	if o.databaseURL == "" {
		return errors.New("--database-url (or K12R_DATABASE_URL) is required")
	}
	db, err := store.Open(ctx, o.databaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	setupLog.Info("database ready")

	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(k12rv1alpha1.AddToScheme(scheme))

	metricsOpts := metricsserver.Options{BindAddress: o.metricsAddr, SecureServing: o.secureMetrics}
	if o.secureMetrics {
		metricsOpts.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsOpts,
		HealthProbeBindAddress: o.probeAddr,
		LeaderElection:         o.enableLeaderElection,
		LeaderElectionID:       "k12r-manager.k12r.io",
		Cache:                  controller.CacheOptions(o.namespace),
	})
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}
	// Phase 1: desired RBAC is kept in memory; Phase 2 replaces this with the agent tunnel.
	if err := controller.Setup(mgr, controller.Options{Namespace: o.namespace, Publisher: controller.NewMemoryPublisher()}); err != nil {
		return err
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return fmt.Errorf("add healthz check: %w", err)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return fmt.Errorf("add readyz check: %w", err)
	}

	setupLog.Info("starting manager", "namespace", o.namespace)
	return mgr.Start(ctx)
}
