package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	k12rv1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/app"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/backup"
	"github.com/lbernardo/k12r/internal/controller"
	"github.com/lbernardo/k12r/internal/store"
)

type managerOptions struct {
	metricsAddr           string
	probeAddr             string
	secureMetrics         bool
	enableLeaderElection  bool
	namespace             string
	databaseURL           string
	tunnelAddr            string
	tunnelHostnames       []string
	listenAddr            string
	externalURL           string
	serverHostnames       []string
	tlsCertFile           string
	tlsKeyFile            string
	certTTL               time.Duration
	sessionTTL            time.Duration
	auditRetention        time.Duration
	auditFailClosed       bool
	tunnelExternalAddress string
	requireMFAForAdmins   bool
	webauthnOrigins       []string
	oidcIssuerURL         string
	oidcClientID          string
	oidcGroupsClaim       string
	oidcAutoProvision     bool
	oidcScopes            []string
	backupEnabled         bool
	backupSchedule        string
	backupRetention       int
	backupS3              backup.S3Config
	zap                   zap.Options
}

// devConsoleOrigins are the console's Vite dev and preview servers (see
// web/vite.config.ts), which proxy the API to a local manager.
const localhost = "localhost"

var devConsoleOrigins = []string{"http://localhost:5173", "http://localhost:4173"}

// splitEnv reads a comma-separated list from the environment; nil when unset.
func splitEnv(key string) []string {
	v := os.Getenv(key)
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := newCommand().Execute(); err != nil {
		os.Exit(1)
	}
}

func newCommand() *cobra.Command {
	var o managerOptions
	cmd := &cobra.Command{
		Use:          "k12r-manager",
		Short:        "Run the k12r manager: controllers, API, web console, kube proxy and agent tunnel",
		SilenceUsage: true,
		Version:      version,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runManager(o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.metricsAddr, "metrics-bind-address", "0",
		"Metrics endpoint address (:8443 for HTTPS, :8080 for HTTP, 0 disables)")
	f.StringVar(&o.probeAddr, "health-probe-bind-address", ":8081", "Health probe endpoint address")
	f.BoolVar(&o.secureMetrics, "metrics-secure", true, "Serve metrics over HTTPS with authn/authz")
	f.BoolVar(&o.enableLeaderElection, "leader-elect", false, "Enable leader election for controllers")
	f.StringVar(&o.namespace, "namespace", envOr("POD_NAMESPACE", "k12r-system"), "Namespace holding k12r secrets")
	f.StringVar(&o.databaseURL, "database-url", os.Getenv("K12R_DATABASE_URL"),
		"PostgreSQL DSN (env K12R_DATABASE_URL)")
	f.StringVar(&o.tunnelAddr, "tunnel-bind-address", ":7443", "Address where agents open their tunnels")
	f.StringSliceVar(&o.tunnelHostnames, "tunnel-hostnames", []string{"localhost", "127.0.0.1"},
		"DNS names / IPs placed in the tunnel server certificate")
	f.StringVar(&o.tunnelExternalAddress, "tunnel-external-address", "",
		"host:port agents use to reach the tunnel; default: host of --external-url with the --tunnel-bind-address port")
	f.StringVar(&o.listenAddr, "listen-address", ":8443", "HTTPS address for the web UI, API and kube proxy")
	f.StringVar(&o.externalURL, "external-url", envOr("K12R_EXTERNAL_URL", "https://localhost:8443"),
		"URL users reach k12r at (env K12R_EXTERNAL_URL)")
	f.StringSliceVar(&o.webauthnOrigins, "webauthn-origins", splitEnv("K12R_WEBAUTHN_ORIGINS"),
		"Origins besides --external-url where security keys may be used, e.g. a dev server behind a proxy "+
			"(env K12R_WEBAUTHN_ORIGINS); default with a localhost --external-url: the console dev servers "+
			"http://localhost:5173 and http://localhost:4173")
	f.StringSliceVar(&o.serverHostnames, "server-hostnames", []string{"localhost", "127.0.0.1"},
		"DNS names / IPs placed in the CA-issued HTTPS certificate")
	f.StringVar(&o.tlsCertFile, "tls-cert-file", "", "HTTPS certificate (PEM); default: issued by the k12r CA")
	f.StringVar(&o.tlsKeyFile, "tls-key-file", "", "Private key for --tls-cert-file")
	f.DurationVar(&o.certTTL, "cert-ttl", 8*time.Hour, "Lifetime of user client certificates")
	f.DurationVar(&o.sessionTTL, "session-ttl", 12*time.Hour, "Lifetime of browser sessions")
	f.DurationVar(&o.auditRetention, "audit-retention", 90*24*time.Hour, "How long audit events are kept")
	f.BoolVar(&o.auditFailClosed, "audit-fail-closed", false,
		"Refuse kube requests while audit events cannot be written")
	f.BoolVar(&o.requireMFAForAdmins, "require-mfa-for-admins", true,
		"Make local admins enroll and use TOTP at sign-in")
	f.StringVar(&o.oidcIssuerURL, "oidc-issuer-url", os.Getenv("K12R_OIDC_ISSUER_URL"),
		"OpenID Connect issuer; empty disables SSO (env K12R_OIDC_ISSUER_URL)")
	f.StringVar(&o.oidcClientID, "oidc-client-id", os.Getenv("K12R_OIDC_CLIENT_ID"),
		"OIDC client ID (env K12R_OIDC_CLIENT_ID); the secret comes from K12R_OIDC_CLIENT_SECRET")
	f.StringVar(&o.oidcGroupsClaim, "oidc-groups-claim", "groups", "ID token claim holding the user's groups")
	f.BoolVar(&o.oidcAutoProvision, "oidc-auto-provision", true, "Create a User on the first SSO login")
	f.StringSliceVar(&o.oidcScopes, "oidc-scopes", []string{"openid", "email", "profile"}, "OIDC scopes")
	f.BoolVar(&o.backupEnabled, "backup-enabled", false,
		"Back up to S3 on a schedule, configured by flags (read-only in the console); "+
			"credentials come from K12R_BACKUP_ACCESS_KEY_ID, K12R_BACKUP_SECRET_ACCESS_KEY and K12R_BACKUP_PASSPHRASE")
	f.StringVar(&o.backupSchedule, "backup-schedule", backup.DefaultSchedule, "Backup schedule: five-field cron expression, UTC")
	f.IntVar(&o.backupRetention, "backup-retention", backup.DefaultRetention, "Number of backups kept")
	addS3Flags(f, &o.backupS3, "backup-")
	cmd.AddCommand(newRestoreCommand())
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
	setupClient, err := client.New(mgr.GetConfig(), client.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("create setup client: %w", err)
	}
	ext, err := url.Parse(o.externalURL)
	if err != nil || ext.Scheme != "https" || ext.Host == "" {
		return fmt.Errorf("--external-url must be an https URL, got %q", o.externalURL)
	}
	if o.webauthnOrigins == nil && ext.Hostname() == localhost {
		o.webauthnOrigins = devConsoleOrigins
	}
	appOpts := app.Options{
		Namespace:             o.namespace,
		TunnelAddr:            o.tunnelAddr,
		TunnelHostnames:       o.tunnelHostnames,
		ListenAddr:            o.listenAddr,
		ExternalURL:           ext,
		ServerHostnames:       o.serverHostnames,
		CertTTL:               o.certTTL,
		SessionTTL:            o.sessionTTL,
		AuditRetention:        o.auditRetention,
		AuditFailClosed:       o.auditFailClosed,
		TunnelExternalAddress: o.tunnelExternalAddress,
		RequireAdminMFA:       o.requireMFAForAdmins,
		WebAuthnOrigins:       o.webauthnOrigins,
		Log:                   ctrl.Log,
	}
	if o.tlsCertFile != "" || o.tlsKeyFile != "" {
		cert, err := tls.LoadX509KeyPair(o.tlsCertFile, o.tlsKeyFile)
		if err != nil {
			return fmt.Errorf("load --tls-cert-file/--tls-key-file: %w", err)
		}
		appOpts.TLSCert = &cert
	}
	if o.oidcIssuerURL != "" {
		if o.oidcClientID == "" {
			return errors.New("--oidc-client-id is required with --oidc-issuer-url")
		}
		appOpts.OIDC = &auth.OIDCConfig{
			IssuerURL:     o.oidcIssuerURL,
			ClientID:      o.oidcClientID,
			ClientSecret:  os.Getenv("K12R_OIDC_CLIENT_SECRET"),
			Scopes:        o.oidcScopes,
			GroupsClaim:   o.oidcGroupsClaim,
			AutoProvision: o.oidcAutoProvision,
		}
	}
	if o.backupEnabled {
		st := backup.Settings{Enabled: true, Schedule: o.backupSchedule, Retention: o.backupRetention, S3: o.backupS3,
			Credentials: backupCredentialsFromEnv()}
		if err := st.Validate(); err != nil {
			return fmt.Errorf("--backup-enabled: %w", err)
		}
		appOpts.Backup = &st
	}
	if _, err := app.Setup(ctx, mgr, setupClient, db, appOpts); err != nil {
		return err
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return fmt.Errorf("add healthz check: %w", err)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return fmt.Errorf("add readyz check: %w", err)
	}

	setupLog.Info("Starting manager", "namespace", o.namespace, "externalURL", ext.String())
	return mgr.Start(ctx)
}
