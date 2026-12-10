package api

import (
	"crypto/subtle"
	"errors"
	"net/http"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

type identityHandler func(http.ResponseWriter, *http.Request, *auth.Identity)

// authenticated requires a certificate or a session; mutating requests made
// with a session must carry the CSRF header.
func (s *Server) authenticated(h identityHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := s.auth.Authenticate(r)
		switch {
		case err == nil:
		case errors.Is(err, auth.ErrUserDisabled):
			writeError(w, http.StatusForbidden, "user_disabled", "the user is disabled")
			return
		case errors.Is(err, auth.ErrUnauthenticated), errors.Is(err, auth.ErrUserNotFound):
			writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
			return
		default:
			s.cfg.Log.Error(err, "Failed to authenticate request")
			writeError(w, http.StatusInternalServerError, "internal", "authentication failed")
			return
		}
		if id.Method == auth.MethodSession && !safeMethod(r.Method) &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get(apitypes.CSRFHeader)), []byte(auth.CSRFToken(id.SessionToken))) != 1 {
			writeError(w, http.StatusForbidden, "csrf", "missing or invalid CSRF token")
			return
		}
		h(w, r, id)
	}
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// record writes a platform audit event.
func (s *Server) record(r *http.Request, typ, username string, status int, details map[string]any) {
	s.cfg.Audit.Record(audit.Event{
		Time: s.cfg.Now(), Type: typ, Username: username, StatusCode: status,
		SourceIP: audit.SourceIP(r), UserAgent: r.UserAgent(), Details: details,
	})
}
