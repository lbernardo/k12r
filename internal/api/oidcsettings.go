package api

import (
	"errors"
	"net/http"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

// oidcSettings describes the active single sign-on configuration.
func (s *Server) oidcSettings() apitypes.OIDCSettings {
	m := s.cfg.OIDCManager
	if m == nil {
		out := s.cfg.Settings.OIDC
		out.Enabled = s.cfg.OIDC != nil
		return out
	}
	st := m.State()
	return apitypes.OIDCSettings{
		Enabled: m.Current() != nil, Source: st.Source, IssuerURL: st.IssuerURL, ClientID: st.ClientID,
		SecretSet: st.SecretSet, GroupsClaim: st.GroupsClaim, Scopes: st.Scopes, AutoProvision: st.AutoProvision,
		RedirectURL: s.cfg.ExternalURL.JoinPath("auth/oidc/callback").String(),
	}
}

func (s *Server) oidcManager(w http.ResponseWriter) *auth.OIDCManager {
	if s.cfg.OIDCManager == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "settings storage is not available")
	}
	return s.cfg.OIDCManager
}

// oidcFailure maps a manager error to a response.
func (s *Server) oidcFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrOIDCManagedByHelm):
		writeError(w, http.StatusConflict, "managed_by_deployment", err.Error())
	case errors.Is(err, auth.ErrOIDCInvalid):
		writeError(w, http.StatusBadRequest, "invalid_oidc", err.Error())
	default:
		s.cfg.Log.Error(err, "Failed to change single sign-on settings")
		writeError(w, http.StatusInternalServerError, "internal", "could not change single sign-on settings")
	}
}

func (s *Server) handleGetOIDCSettings(w http.ResponseWriter, _ *http.Request, _ *auth.Identity) {
	writeJSON(w, http.StatusOK, s.oidcSettings())
}

func toOIDCInput(b apitypes.OIDCConfigRequest) auth.OIDCInput {
	return auth.OIDCInput{
		IssuerURL: b.IssuerURL, ClientID: b.ClientID, ClientSecret: b.ClientSecret,
		Scopes: b.Scopes, GroupsClaim: b.GroupsClaim, AutoProvision: b.AutoProvision,
	}
}

func (s *Server) handlePutOIDCSettings(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	m := s.oidcManager(w)
	if m == nil {
		return
	}
	var body apitypes.OIDCConfigRequest
	if !readJSON(w, r, &body) {
		return
	}
	before := m.State()
	if err := m.Save(r.Context(), toOIDCInput(body), id.User.Name); err != nil {
		s.oidcFailure(w, err)
		return
	}
	after := m.State()
	// The secret is never part of the event, only whether it changed.
	s.record(r, audit.TypeConfigOIDCUpdated, id.User.Name, http.StatusOK, map[string]any{
		"action": "updated", "issuerURL": after.IssuerURL, "clientID": after.ClientID,
		"autoProvision": after.AutoProvision, "groupsClaim": after.GroupsClaim,
		"secretChanged": body.ClientSecret != "", "previousIssuerURL": before.IssuerURL,
	})
	writeJSON(w, http.StatusOK, s.oidcSettings())
}

func (s *Server) handleDeleteOIDCSettings(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	m := s.oidcManager(w)
	if m == nil {
		return
	}
	before := m.State()
	if err := m.Disable(r.Context()); err != nil {
		s.oidcFailure(w, err)
		return
	}
	s.record(r, audit.TypeConfigOIDCUpdated, id.User.Name, http.StatusNoContent, map[string]any{
		"action": "disabled", "previousIssuerURL": before.IssuerURL,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestOIDCSettings(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	m := s.oidcManager(w)
	if m == nil {
		return
	}
	var body apitypes.OIDCConfigRequest
	if !readJSON(w, r, &body) {
		return
	}
	res, err := m.Test(r.Context(), toOIDCInput(body))
	if err != nil {
		s.oidcFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apitypes.OIDCTestResult{
		Issuer: res.Issuer, AuthorizationEndpoint: res.AuthorizationEndpoint,
		TokenEndpoint: res.TokenEndpoint, Warnings: res.Warnings,
	})
}
