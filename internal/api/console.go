package api

import (
	"net/http"
	"net/url"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/auth"
)

// Console serves a signed-in user's read-only requests to a cluster
// (*proxy.Handler).
type Console interface {
	ServeConsole(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, cluster, rest string)
}

// handleConsoleKube is GET /api/v1/clusters/{name}/kube/{path...}. The proxy
// applies the console policy, the cluster access check and the audit.
func (s *Server) handleConsoleKube(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !requireSession(w, id) {
		return
	}
	if s.cfg.Console == nil {
		writeError(w, http.StatusServiceUnavailable, "console_unavailable", "the console cannot reach clusters on this server")
		return
	}
	// A WebSocket handshake carries the session cookie but no CSRF header, so
	// only pages we served may open one.
	if agentapi.IsUpgrade(r.Header) && !s.allowedOrigin(r.Header.Get("Origin")) {
		writeError(w, http.StatusForbidden, "bad_origin", "terminals can only be opened from the k12r console")
		return
	}
	s.cfg.Console.ServeConsole(w, r, id.User, r.PathValue("name"), "/"+r.PathValue("path"))
}

// allowedOrigin: our own origin, or one of the extra origins the console is
// served from (the development server).
func (s *Server) allowedOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	if origin == originOf(s.cfg.ExternalURL) {
		return true
	}
	for _, raw := range s.cfg.WebAuthnOrigins {
		if u, err := url.Parse(raw); err == nil && origin == originOf(u) {
			return true
		}
	}
	return false
}

func originOf(u *url.URL) string { return u.Scheme + "://" + u.Host }
