// Package api serves the k12r HTTP endpoints: the web console, the REST API under
// /api/v1 and, mounted from package proxy, the kube proxy under /k8s/.
package api

import (
	"crypto/cipher"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-webauthn/webauthn/webauthn"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/notify"
	"github.com/lbernardo/k12r/internal/pki"
	"github.com/lbernardo/k12r/internal/settings"
	webui "github.com/lbernardo/k12r/web"
)

// Config wires the HTTP server.
type Config struct {
	Client      client.Client
	Credentials *auth.Credentials
	Sessions    auth.SessionStore
	CA          *pki.CA
	// ServerCA verifies the manager's TLS certificate; it goes into kubeconfigs.
	// Empty when the server certificate is publicly trusted.
	ServerCA    []byte
	ExternalURL *url.URL
	CertTTL     time.Duration // default 8h
	OIDC        *auth.OIDC    // nil disables single sign-on
	// OIDCManager, when set, replaces OIDC: it holds the client that can be
	// reconfigured at runtime and serves /api/v1/settings/oidc.
	OIDCManager *auth.OIDCManager
	// RequireAdminMFA makes local admins enroll and use a second factor.
	RequireAdminMFA bool
	// WebAuthnOrigins are origins besides ExternalURL that security keys may
	// be used from, such as the console's dev server behind a proxy. Their
	// host must be the ExternalURL host or a subdomain of it.
	WebAuthnOrigins []string
	// Web is the built web console; nil uses the one embedded in the binary.
	Web fs.FS
	// Namespace holds the platform Secrets (agent tokens); default Credentials.Namespace.
	Namespace string
	// TunnelAddress is where agents reach the tunnel (host:port), shown in install info.
	TunnelAddress string
	Audit         audit.Recorder
	// AuditLog answers audit queries; nil makes them return 503.
	AuditLog audit.Querier
	// Settings holds the values GET /api/v1/settings reports that the API
	// does not know by itself (session TTL, retention, OIDC details).
	Settings apitypes.Settings
	// SettingsStore keeps runtime settings edited from the console (see
	// package settings); nil disables them.
	SettingsStore *settings.Store
	// Notifier delivers access request events to the configured channels; nil
	// disables notifications and their API answers 503.
	Notifier *notify.Notifier
	// Backup serves the Settings → Backup endpoints; nil answers 503.
	Backup BackupService
	Proxy  http.Handler // mounted on /k8s/
	// Console serves the web console's requests to clusters; nil disables them.
	Console Console
	Now     func() time.Time
	Log     logr.Logger
}

// Server is the manager's HTTP handler.
type Server struct {
	cfg  Config
	auth *auth.Authenticator
	mux  *http.ServeMux

	aead     cipher.AEAD
	codes    *codeStore
	webauthn *webauthn.WebAuthn // nil when security keys are unavailable

	userLimiter *auth.Limiter
	ipLimiter   *auth.Limiter
}

func New(cfg Config) (*Server, error) {
	if cfg.Client == nil || cfg.Credentials == nil || cfg.Sessions == nil || cfg.CA == nil || cfg.ExternalURL == nil || cfg.Audit == nil {
		return nil, errors.New("api: Client, Credentials, Sessions, CA, ExternalURL and Audit are required")
	}
	if cfg.CertTTL <= 0 {
		cfg.CertTTL = 8 * time.Hour
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log.GetSink() == nil {
		cfg.Log = logr.Discard()
	}
	if cfg.Web == nil {
		cfg.Web = webui.Dist()
	}
	if cfg.Namespace == "" {
		cfg.Namespace = cfg.Credentials.Namespace
	}
	s := &Server{
		cfg:   cfg,
		auth:  &auth.Authenticator{Reader: cfg.Client, Sessions: cfg.Sessions},
		mux:   http.NewServeMux(),
		codes: newCodeStore(),

		userLimiter: auth.NewLimiter(5, 5*time.Minute),
		ipLimiter:   auth.NewLimiter(30, 5*time.Minute),
	}
	aead, err := newAEAD()
	if err != nil {
		return nil, fmt.Errorf("create state cipher: %w", err)
	}
	s.aead = aead
	if s.webauthn, err = newWebAuthn(cfg.ExternalURL, cfg.WebAuthnOrigins); err != nil {
		if !errors.Is(err, errWebAuthnOff) {
			return nil, err
		}
		s.webauthn = nil
		cfg.Log.Info("Security keys are off", "reason", err.Error())
	}
	s.routes()
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /ca.crt", s.handleCA)
	s.mux.HandleFunc("GET /api/v1/me", s.authenticated(s.handleMe))
	s.mux.HandleFunc("GET /api/v1/clusters", s.authenticated(s.handleClusters))
	s.mux.HandleFunc("GET /api/v1/clusters/{name}/kube/{path...}", s.authenticated(s.handleConsoleKube))
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.authenticated(s.handleLogout))
	s.mux.HandleFunc("GET /api/v1/auth/providers", s.handleProviders)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.jsonPost(s.handleAPILogin))
	s.mux.HandleFunc("POST /api/v1/auth/mfa", s.jsonPost(s.handleAPIMFA))
	s.mux.HandleFunc("POST /api/v1/auth/webauthn/options", s.jsonPost(s.handleAPIWebAuthnOptions))
	s.mux.HandleFunc("POST /api/v1/auth/webauthn", s.jsonPost(s.handleAPIWebAuthn))
	s.mux.HandleFunc("PUT /api/v1/users/{name}/password", s.authenticated(s.handlePassword))
	s.mux.HandleFunc("GET /api/v1/me/mfa", s.authenticated(s.handleMyMFA))
	s.mux.HandleFunc("POST /api/v1/me/mfa", s.authenticated(s.handleMFAStart))
	s.mux.HandleFunc("POST /api/v1/me/webauthn", s.authenticated(s.handleSecurityKeyStart))
	s.mux.HandleFunc("POST /api/v1/me/webauthn/confirm", s.authenticated(s.handleSecurityKeyConfirm))
	s.mux.HandleFunc("POST /api/v1/me/webauthn/{id}/remove", s.authenticated(s.handleSecurityKeyRemove))
	s.mux.HandleFunc("POST /api/v1/me/mfa/confirm", s.authenticated(s.handleMFAConfirm))
	s.mux.HandleFunc("POST /api/v1/me/mfa/disable", s.authenticated(s.handleMFADisable))
	s.mux.HandleFunc("GET /api/v1/me/sessions", s.authenticated(s.handleMySessions))
	s.mux.HandleFunc("DELETE /api/v1/me/sessions/{id}", s.authenticated(s.handleRevokeMySession))
	s.mux.HandleFunc("DELETE /api/v1/users/{name}/mfa", s.admin(s.handleResetUserMFA))
	s.mux.HandleFunc("DELETE /api/v1/users/{name}/sessions", s.admin(s.handleRevokeUserSessions))
	s.mux.HandleFunc("GET /auth/oidc/start", s.handleOIDCStart)
	s.mux.HandleFunc("GET /auth/oidc/callback", s.handleOIDCCallback)
	s.mux.HandleFunc("GET /cli/login", s.handleCLILogin)
	s.mux.HandleFunc("POST /api/v1/cli/exchange", s.handleCLIExchange)
	s.mux.HandleFunc("POST /api/v1/certificates", s.authenticated(s.handleCertificate))
	s.registerKind(groupKind(), true)
	s.registerKind(rolePermissionKind(), true)
	s.registerKind(s.userKind(), true)
	s.registerKind(clusterKind(), false)
	s.mux.HandleFunc("GET /api/v1/clusters/{name}/agent", s.admin(s.handleAgentInstall))
	s.mux.HandleFunc("GET /api/v1/clusters/{name}/access", s.reader(s.handleClusterAccess))
	s.mux.HandleFunc("POST /api/v1/rolepermissions/preview", s.reader(s.handlePreview))
	s.mux.HandleFunc("GET /api/v1/audit", s.authenticated(s.handleAuditQuery))
	s.mux.HandleFunc("GET /api/v1/audit/{id}", s.authenticated(s.handleAuditEvent))
	s.mux.HandleFunc("GET /api/v1/requestable-permissions", s.authenticated(s.handleRequestablePermissions))
	s.mux.HandleFunc("GET /api/v1/accessrequests", s.authenticated(s.handleListAccessRequests))
	s.mux.HandleFunc("POST /api/v1/accessrequests", s.authenticated(s.handleCreateAccessRequest))
	s.mux.HandleFunc("GET /api/v1/accessrequests/{name}", s.authenticated(s.handleGetAccessRequest))
	s.mux.HandleFunc("POST /api/v1/accessrequests/{name}/approve", s.authenticated(s.decide(verbApprove)))
	s.mux.HandleFunc("POST /api/v1/accessrequests/{name}/deny", s.authenticated(s.decide(verbDeny)))
	s.mux.HandleFunc("POST /api/v1/accessrequests/{name}/revoke", s.authenticated(s.decide(verbRevoke)))
	s.mux.HandleFunc("GET /api/v1/settings", s.admin(s.handleSettings))
	s.mux.HandleFunc("PUT /api/v1/settings/cert-ttl", s.admin(s.handlePutCertTTL))
	s.mux.HandleFunc("DELETE /api/v1/settings/cert-ttl", s.admin(s.handleDeleteCertTTL))
	s.mux.HandleFunc("GET /api/v1/settings/oidc", s.admin(s.handleGetOIDCSettings))
	s.mux.HandleFunc("PUT /api/v1/settings/oidc", s.admin(s.handlePutOIDCSettings))
	s.mux.HandleFunc("DELETE /api/v1/settings/oidc", s.admin(s.handleDeleteOIDCSettings))
	s.mux.HandleFunc("POST /api/v1/settings/oidc/test", s.admin(s.handleTestOIDCSettings))
	s.notifyRoutes()
	s.mux.HandleFunc("GET /api/v1/backup", s.admin(s.handleBackupGet))
	s.mux.HandleFunc("PUT /api/v1/backup", s.admin(s.handleBackupPut))
	s.mux.HandleFunc("POST /api/v1/backup/test", s.admin(s.handleBackupTest))
	s.mux.HandleFunc("POST /api/v1/backup/run", s.admin(s.handleBackupRun))
	s.mux.HandleFunc("GET /api/v1/backup/objects", s.admin(s.handleBackupList))
	if s.cfg.Proxy != nil {
		s.mux.Handle("/k8s/", s.cfg.Proxy)
	}
	// Everything else is the web console. "/" is the least specific pattern,
	// so every route above wins over it.
	s.mux.HandleFunc("/", s.handleConsole)
}
