// Package app assembles the k12r manager from its parts.
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/controller"
	"github.com/lbernardo/k12r/internal/fleet"
	"github.com/lbernardo/k12r/internal/notify"
	"github.com/lbernardo/k12r/internal/pki"
	"github.com/lbernardo/k12r/internal/proxy"
	"github.com/lbernardo/k12r/internal/store"
	"github.com/lbernardo/k12r/internal/tunnel"
)

// Options configures the manager's components.
type Options struct {
	Namespace string

	TunnelAddr      string
	TunnelListener  net.Listener // optional, overrides TunnelAddr
	TunnelHostnames []string

	ListenAddr      string
	Listener        net.Listener // optional, overrides ListenAddr
	ExternalURL     *url.URL
	ServerHostnames []string
	// TunnelExternalAddress is where agents reach the tunnel (host:port);
	// default: the host of ExternalURL with the tunnel listener's port.
	TunnelExternalAddress string
	// TLSCert, when set, replaces the CA-issued server certificate; it is
	// assumed to be publicly trusted, so no server CA goes into kubeconfigs.
	TLSCert *tls.Certificate

	CertTTL         time.Duration
	SessionTTL      time.Duration
	AuditRetention  time.Duration
	AuditFailClosed bool
	RequireAdminMFA bool
	// WebAuthnOrigins are origins besides ExternalURL that security keys may
	// be used from, such as the console's dev server.
	WebAuthnOrigins []string
	OIDC            *auth.OIDCConfig // nil disables single sign-on

	Log logr.Logger
}

// Components exposes what tests need to reach.
type Components struct {
	CA       *pki.CA
	Registry *tunnel.Registry
	Audit    *audit.Writer
}

// Setup creates every component and adds it to mgr. setupClient must not be
// cache-backed: it is used before the manager starts.
func Setup(ctx context.Context, mgr manager.Manager, setupClient client.Client, db *store.Store, o Options) (*Components, error) {
	if o.ExternalURL == nil {
		return nil, errors.New("app: ExternalURL is required")
	}
	log := o.Log
	if log.GetSink() == nil {
		log = logr.Discard()
	}
	now := time.Now()

	ca, err := pki.EnsureCA(ctx, setupClient, o.Namespace, now)
	if err != nil {
		return nil, fmt.Errorf("ensure CA: %w", err)
	}

	// Tunnel and fleet (Phase 2).
	tunnelCert, err := ca.IssueServerCert(o.TunnelHostnames, 365*24*time.Hour, now)
	if err != nil {
		return nil, fmt.Errorf("issue tunnel certificate: %w", err)
	}
	registry := tunnel.NewRegistry()
	fl := fleet.New(mgr.GetClient(), registry, fleet.Options{Log: log.WithName("fleet")})
	registry.SetHooks(fl.OnConnect, fl.OnDisconnect)
	if err := mgr.Add(fl); err != nil {
		return nil, fmt.Errorf("add fleet: %w", err)
	}
	if err := mgr.Add(&tunnel.Server{
		Addr:     o.TunnelAddr,
		Listener: o.TunnelListener,
		TLS:      &tls.Config{Certificates: []tls.Certificate{tunnelCert}, MinVersion: tls.VersionTLS13},
		Auth:     fleet.SecretAuthenticator{Reader: mgr.GetClient(), Namespace: o.Namespace},
		Registry: registry,
		Log:      log.WithName("tunnel"),
	}); err != nil {
		return nil, fmt.Errorf("add tunnel server: %w", err)
	}
	// Audit and housekeeping.
	writer := audit.NewWriter(audit.PGSink{Pool: db.Pool}, audit.WriterOptions{Log: log.WithName("audit")})
	if err := mgr.Add(writer); err != nil {
		return nil, fmt.Errorf("add audit writer: %w", err)
	}

	// Notifications: channel secrets are sealed with a key derived from the CA key.
	secretsCipher, err := notify.NewCipher(ca.KeyPEM)
	if err != nil {
		return nil, fmt.Errorf("notification cipher: %w", err)
	}
	notifier, err := notify.New(notify.Options{
		Store: notify.PGStore{Pool: db.Pool}, Cipher: secretsCipher, Audit: writer,
		Resolver: notify.K8sResolver{Reader: mgr.GetClient()}, ExternalURL: o.ExternalURL, Log: log.WithName("notify"),
	})
	if err != nil {
		return nil, err
	}
	if err := mgr.Add(notifier); err != nil {
		return nil, fmt.Errorf("add notifier: %w", err)
	}
	if err := controller.Setup(mgr, controller.Options{Namespace: o.Namespace, Publisher: fl, Notifier: notifier}); err != nil {
		return nil, err
	}
	sessions := &auth.PGSessions{Pool: db.Pool, TTL: o.SessionTTL}
	if err := mgr.Add(&store.Janitor{
		Interval: time.Hour,
		Jobs: map[string]func(context.Context) (int64, error){
			"audit-retention":  audit.PruneJob(db.Pool, o.AuditRetention, time.Now),
			"expired-sessions": sessions.DeleteExpired,
		},
		Log: log.WithName("janitor"),
	}); err != nil {
		return nil, fmt.Errorf("add janitor: %w", err)
	}

	// Local accounts.
	created, err := auth.EnsureInitialAdmin(ctx, setupClient, &auth.Credentials{Client: setupClient, Namespace: o.Namespace}, o.Namespace)
	if err != nil {
		return nil, fmt.Errorf("initial admin: %w", err)
	}
	if created {
		log.Info("Created initial admin; its password is in a Secret", "user", auth.InitialAdminName, "secret", o.Namespace+"/"+auth.InitialAdminSecret)
	}

	var oidcClient *auth.OIDC
	if o.OIDC != nil {
		cfg := *o.OIDC
		cfg.RedirectURL = o.ExternalURL.JoinPath("auth/oidc/callback").String()
		if oidcClient, err = auth.NewOIDC(ctx, cfg); err != nil {
			return nil, fmt.Errorf("OIDC provider: %w", err)
		}
	}

	// HTTPS: login pages, API and kube proxy.
	serverCA := ca.CertPEM
	serverCert := o.TLSCert
	if serverCert == nil {
		issued, err := ca.IssueServerCert(o.ServerHostnames, 365*24*time.Hour, now)
		if err != nil {
			return nil, fmt.Errorf("issue server certificate: %w", err)
		}
		serverCert = &issued
	} else {
		serverCA = nil
	}
	var auditHealthy func() bool
	if o.AuditFailClosed {
		auditHealthy = writer.Healthy
	}
	kubeProxy := &proxy.Handler{
		Auth:         &auth.Authenticator{Reader: mgr.GetClient(), Sessions: sessions},
		Tunnels:      registry,
		Audit:        writer,
		AuditHealthy: auditHealthy,
		Log:          log.WithName("proxy"),
	}
	handler, err := api.New(api.Config{
		Client:          mgr.GetClient(),
		Credentials:     &auth.Credentials{Client: mgr.GetClient(), Namespace: o.Namespace},
		Sessions:        sessions,
		CA:              ca,
		ServerCA:        serverCA,
		ExternalURL:     o.ExternalURL,
		CertTTL:         o.CertTTL,
		OIDC:            oidcClient,
		Audit:           writer,
		Notifier:        notifier,
		Namespace:       o.Namespace,
		TunnelAddress:   tunnelExternalAddress(o),
		RequireAdminMFA: o.RequireAdminMFA,
		WebAuthnOrigins: o.WebAuthnOrigins,
		AuditLog:        audit.PGQuerier{Pool: db.Pool},
		Settings:        settings(o),
		Proxy:           kubeProxy,
		Console:         kubeProxy,
		Log:             log.WithName("api"),
	})
	if err != nil {
		return nil, err
	}
	if err := mgr.Add(&api.HTTPServer{
		Addr:     o.ListenAddr,
		Listener: o.Listener,
		Handler:  handler,
		TLS: &tls.Config{
			Certificates: []tls.Certificate{*serverCert},
			ClientCAs:    ca.CertPool(),
			ClientAuth:   tls.VerifyClientCertIfGiven,
			MinVersion:   tls.VersionTLS12,
			NextProtos:   []string{"h2", "http/1.1"},
		},
		Log: log.WithName("https"),
	}); err != nil {
		return nil, fmt.Errorf("add HTTPS server: %w", err)
	}
	return &Components{CA: ca, Registry: registry, Audit: writer}, nil
}

func tunnelExternalAddress(o Options) string {
	if o.TunnelExternalAddress != "" {
		return o.TunnelExternalAddress
	}
	addr := o.TunnelAddr
	if o.TunnelListener != nil {
		addr = o.TunnelListener.Addr().String()
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return net.JoinHostPort(o.ExternalURL.Hostname(), port)
}

func settings(o Options) apitypes.Settings {
	sessionTTL := o.SessionTTL
	if sessionTTL <= 0 {
		sessionTTL = auth.DefaultSessionTTL
	}
	st := apitypes.Settings{
		SessionTTL: sessionTTL.String(), AuditRetention: o.AuditRetention.String(), AuditFailClosed: o.AuditFailClosed,
	}
	if o.OIDC != nil {
		st.OIDC = apitypes.OIDCSettings{
			IssuerURL: o.OIDC.IssuerURL, ClientID: o.OIDC.ClientID, GroupsClaim: o.OIDC.GroupsClaim,
			Scopes: o.OIDC.Scopes, AutoProvision: o.OIDC.AutoProvision,
		}
	}
	return st
}
