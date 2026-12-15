package api

import (
	"net/http"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/auth"
)

func (s *Server) settingsView(r *http.Request) apitypes.Settings {
	st := s.cfg.Settings
	st.ExternalURL = s.cfg.ExternalURL.String()
	st.TunnelAddress = s.cfg.TunnelAddress
	st.CertTTL = s.certTTL(r.Context()).String()
	st.CertTTLDefault = s.cfg.CertTTL.String()
	st.CertTTLEditable = s.cfg.SettingsStore != nil
	st.RequireAdminMFA = s.cfg.RequireAdminMFA
	st.OIDC = s.oidcSettings()
	return st
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	writeJSON(w, http.StatusOK, s.settingsView(r))
}
