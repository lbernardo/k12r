// Package api serves the k12r HTTP endpoints: login pages, the REST API under
// /api/v1 and, mounted from package proxy, the kube proxy under /k8s/.
package api

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/k12r/k12r/internal/audit"
	"github.com/k12r/k12r/internal/auth"
	"github.com/k12r/k12r/internal/pki"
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
	Audit       audit.Recorder
	Proxy       http.Handler // mounted on /k8s/
	Now         func() time.Time
	Log         logr.Logger
}

// Server is the manager's HTTP handler.
type Server struct {
	cfg  Config
	auth *auth.Authenticator
	mux  *http.ServeMux

	flowKey []byte
	codes   *codeStore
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
	s := &Server{
		cfg:   cfg,
		auth:  &auth.Authenticator{Reader: cfg.Client, Sessions: cfg.Sessions},
		mux:   http.NewServeMux(),
		codes: newCodeStore(),
	}
	s.flowKey = make([]byte, 32)
	if _, err := rand.Read(s.flowKey); err != nil {
		return nil, fmt.Errorf("generate OIDC state key: %w", err)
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
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.authenticated(s.handleLogout))
	s.mux.HandleFunc("PUT /api/v1/users/{name}/password", s.authenticated(s.handlePassword))
	s.mux.HandleFunc("GET /{$}", s.handleHome)
	s.mux.HandleFunc("GET /login", s.handleLoginPage)
	s.mux.HandleFunc("POST /login", s.handleLogin)
	s.mux.HandleFunc("POST /logout", s.handleLogoutForm)
	s.mux.HandleFunc("GET /auth/oidc/start", s.handleOIDCStart)
	s.mux.HandleFunc("GET /auth/oidc/callback", s.handleOIDCCallback)
	s.mux.HandleFunc("GET /cli/login", s.handleCLILogin)
	s.mux.HandleFunc("POST /api/v1/cli/exchange", s.handleCLIExchange)
	s.mux.HandleFunc("POST /api/v1/certificates", s.authenticated(s.handleCertificate))
	if s.cfg.Proxy != nil {
		s.mux.Handle("/k8s/", s.cfg.Proxy)
	}
}
