package api

import (
	"net/http"

	"github.com/lbernardo/k12r/internal/auth"
)

func (s *Server) handleSettings(w http.ResponseWriter, _ *http.Request, _ *auth.Identity) {
	st := s.cfg.Settings
	st.ExternalURL = s.cfg.ExternalURL.String()
	st.TunnelAddress = s.cfg.TunnelAddress
	st.CertTTL = s.cfg.CertTTL.String()
	st.RequireAdminMFA = s.cfg.RequireAdminMFA
	st.OIDC.Enabled = s.cfg.OIDC != nil
	writeJSON(w, http.StatusOK, st)
}
