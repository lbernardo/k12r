package api

import (
	"errors"
	"net/http"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

func requireSession(w http.ResponseWriter, id *auth.Identity) bool {
	if id.Method != auth.MethodSession {
		writeError(w, http.StatusForbidden, "session_required", "this is only available from a browser session")
		return false
	}
	return true
}

func requireLocal(w http.ResponseWriter, u *v1alpha1.User) bool {
	if auth.ProviderOf(u) != v1alpha1.AuthProviderLocal {
		writeError(w, http.StatusBadRequest, "not_local_user", "the user signs in with OIDC; MFA is managed by the identity provider")
		return false
	}
	return true
}

func (s *Server) handleMFAStart(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !requireSession(w, id) || !requireLocal(w, id.User) {
		return
	}
	has, err := s.cfg.Credentials.HasTOTP(r.Context(), id.User.Name)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to read credentials", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not read the credentials")
		return
	}
	if has {
		writeError(w, http.StatusConflict, "mfa_already_enabled", "two-factor authentication is already enabled")
		return
	}
	secret, err := auth.NewTOTPSecret()
	if err == nil {
		err = s.setMFACookie(w, mfaChallenge{User: id.User.Name, Mode: mfaSelfEnroll, Secret: secret})
	}
	if err != nil {
		s.cfg.Log.Error(err, "Failed to start MFA enrollment", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not start the enrollment")
		return
	}
	writeJSON(w, http.StatusOK, s.enrollment(id.User.Name, secret))
}

func (s *Server) handleMFAConfirm(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	var body apitypes.MFACode
	if !readJSON(w, r, &body) {
		return
	}
	ch, err := s.readMFACookie(r)
	if err != nil || ch.Mode != mfaSelfEnroll || ch.User != id.User.Name {
		writeError(w, http.StatusConflict, "mfa_expired", "the enrollment expired; start it again")
		return
	}
	if err := s.enableTOTP(r, id.User, ch.Secret, body.Code); err != nil {
		if errors.Is(err, auth.ErrInvalidTOTP) {
			writeError(w, http.StatusBadRequest, "invalid_code", "the authentication code is invalid")
			return
		}
		s.cfg.Log.Error(err, "Failed to enable TOTP", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not enable two-factor authentication")
		return
	}
	s.clearMFACookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMFADisable(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !requireSession(w, id) || !requireLocal(w, id.User) {
		return
	}
	var body apitypes.MFADisable
	if !readJSON(w, r, &body) {
		return
	}
	ctx, name, now, ip := r.Context(), id.User.Name, s.cfg.Now(), audit.SourceIP(r)
	f, err := s.cfg.Credentials.Factors(ctx, name)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to read credentials", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not read the credentials")
		return
	}
	if s.mfaRequired(id.User) && f.SecurityKeys == 0 {
		writeError(w, http.StatusConflict, "mfa_required", "admins must keep a second factor; add a security key first")
		return
	}
	if s.rateLimited(name, ip, now) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "too many failed attempts, try again in a few minutes")
		return
	}
	if err := s.cfg.Credentials.Verify(ctx, name, body.Password); err != nil {
		s.loginFailed(name, ip, now)
		writeError(w, http.StatusForbidden, "invalid_credentials", "the password is incorrect")
		return
	}
	if err := s.cfg.Credentials.VerifyTOTP(ctx, name, body.Code, now); err != nil {
		if errors.Is(err, auth.ErrInvalidTOTP) {
			s.loginFailed(name, ip, now)
			writeError(w, http.StatusForbidden, "invalid_code", "the authentication code is invalid")
			return
		}
		s.cfg.Log.Error(err, "Failed to verify TOTP", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not verify the code")
		return
	}
	if err := s.cfg.Credentials.DisableTOTP(ctx, id.User); err != nil {
		s.cfg.Log.Error(err, "Failed to disable TOTP", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not disable two-factor authentication")
		return
	}
	s.record(r, audit.TypeMFADisabled, name, http.StatusNoContent, map[string]any{detailTarget: name, detailMethod: apitypes.MFAMethodTOTP})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMySessions(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	list, err := s.cfg.Sessions.List(r.Context(), id.User.Name)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to list sessions", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not list sessions")
		return
	}
	current := ""
	if id.Method == auth.MethodSession {
		current = auth.SessionID(id.SessionToken)
	}
	out := apitypes.SessionList{Items: make([]apitypes.Session, 0, len(list))}
	for i := range list {
		si := &list[i]
		out.Items = append(out.Items, apitypes.Session{
			ID: si.ID, CreatedAt: si.CreatedAt, ExpiresAt: si.ExpiresAt, LastSeenAt: si.LastSeenAt,
			SourceIP: si.SourceIP, UserAgent: si.UserAgent, Current: si.ID == current,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRevokeMySession(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	ok, err := s.cfg.Sessions.DeleteByID(r.Context(), id.User.Name, r.PathValue("id"))
	if err != nil {
		s.cfg.Log.Error(err, "Failed to delete session", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not delete the session")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "session not found")
		return
	}
	s.record(r, audit.TypeSessionsRevoked, id.User.Name, http.StatusNoContent, map[string]any{detailTarget: id.User.Name, "count": 1})
	w.WriteHeader(http.StatusNoContent)
}

// loadUserParam loads the User named in the path, disabled or not; on failure
// it writes the response and returns false.
func (s *Server) loadUserParam(w http.ResponseWriter, r *http.Request) (*v1alpha1.User, bool) {
	name := r.PathValue("name")
	u, err := auth.LoadUser(r.Context(), s.cfg.Client, name)
	switch {
	case errors.Is(err, auth.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "not_found", "user not found")
		return nil, false
	case err != nil && !errors.Is(err, auth.ErrUserDisabled):
		s.cfg.Log.Error(err, "Failed to load User", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not load the user")
		return nil, false
	}
	return u, true
}

func (s *Server) handleResetUserMFA(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	target, ok := s.loadUserParam(w, r)
	if !ok || !requireLocal(w, target) {
		return
	}
	if err := s.cfg.Credentials.ResetMFA(r.Context(), target); err != nil {
		s.cfg.Log.Error(err, "Failed to reset second factors", "user", target.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not reset two-factor authentication")
		return
	}
	s.record(r, audit.TypeMFADisabled, id.User.Name, http.StatusNoContent, map[string]any{detailTarget: target.Name, "reset": true})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRevokeUserSessions(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	name := r.PathValue("name")
	n, err := s.cfg.Sessions.DeleteUser(r.Context(), name)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to revoke sessions", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not revoke the sessions")
		return
	}
	s.record(r, audit.TypeSessionsRevoked, id.User.Name, http.StatusNoContent, map[string]any{detailTarget: name, "count": n})
	w.WriteHeader(http.StatusNoContent)
}

// revokeSessions ends every session of a user as a side effect of another
// change (disable, delete, password reset); failures are logged, not returned.
func (s *Server) revokeSessions(r *http.Request, actor, username string) {
	n, err := s.cfg.Sessions.DeleteUser(r.Context(), username)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to revoke sessions", "user", username)
		return
	}
	if n > 0 {
		s.record(r, audit.TypeSessionsRevoked, actor, http.StatusOK, map[string]any{detailTarget: username, "count": n})
	}
}
