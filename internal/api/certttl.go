package api

import (
	"context"
	"net/http"
	"time"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

const (
	certTTLKey = "cert-ttl"
	// MinCertTTL is low enough to try out what happens when a certificate expires.
	MinCertTTL = time.Minute
	MaxCertTTL = 30 * 24 * time.Hour
)

type storedCertTTL struct {
	TTL string `json:"ttl"`
}

// certTTL is the lifetime of the next client certificate: the value an admin
// saved in the console, else the deployment's --cert-ttl. It is read on every
// issue, so a change applies to the next login with no restart, on every replica.
func (s *Server) certTTL(ctx context.Context) time.Duration {
	if s.cfg.SettingsStore == nil {
		return s.cfg.CertTTL
	}
	var v storedCertTTL
	found, err := s.cfg.SettingsStore.Get(ctx, certTTLKey, &v)
	if err != nil {
		s.cfg.Log.Error(err, "Could not read the certificate lifetime setting, using the default")
		return s.cfg.CertTTL
	}
	if !found {
		return s.cfg.CertTTL
	}
	d, err := time.ParseDuration(v.TTL)
	if err != nil || d < MinCertTTL || d > MaxCertTTL {
		s.cfg.Log.Info("Ignored an invalid stored certificate lifetime", "value", v.TTL)
		return s.cfg.CertTTL
	}
	return d
}

func (s *Server) handlePutCertTTL(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if s.cfg.SettingsStore == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "settings storage is not available")
		return
	}
	var body apitypes.CertTTLRequest
	if !readJSON(w, r, &body) {
		return
	}
	d, err := time.ParseDuration(body.TTL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_cert_ttl", `use a duration such as "8h" or "30m"`)
		return
	}
	if d < MinCertTTL || d > MaxCertTTL {
		writeError(w, http.StatusBadRequest, "invalid_cert_ttl", "the lifetime must be between "+MinCertTTL.String()+" and "+MaxCertTTL.String())
		return
	}
	before := s.certTTL(r.Context())
	if err := s.cfg.SettingsStore.Put(r.Context(), certTTLKey, storedCertTTL{TTL: d.String()}, id.User.Name); err != nil {
		s.cfg.Log.Error(err, "Failed to save the certificate lifetime")
		writeError(w, http.StatusInternalServerError, "internal", "could not save the certificate lifetime")
		return
	}
	s.record(r, audit.TypeConfigCertTTL, id.User.Name, http.StatusOK, map[string]any{
		"action": "updated", "previous": before.String(), "ttl": d.String(),
	})
	writeJSON(w, http.StatusOK, s.settingsView(r))
}

// handleDeleteCertTTL goes back to the deployment's value.
func (s *Server) handleDeleteCertTTL(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if s.cfg.SettingsStore == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "settings storage is not available")
		return
	}
	before := s.certTTL(r.Context())
	if err := s.cfg.SettingsStore.Delete(r.Context(), certTTLKey); err != nil {
		s.cfg.Log.Error(err, "Failed to reset the certificate lifetime")
		writeError(w, http.StatusInternalServerError, "internal", "could not reset the certificate lifetime")
		return
	}
	s.record(r, audit.TypeConfigCertTTL, id.User.Name, http.StatusOK, map[string]any{
		"action": "reset", "previous": before.String(), "ttl": s.cfg.CertTTL.String(),
	})
	writeJSON(w, http.StatusOK, s.settingsView(r))
}
