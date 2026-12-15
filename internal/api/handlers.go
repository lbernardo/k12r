package api

import (
	"errors"
	"net/http"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *Server) handleCA(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/x-pem-file")
	_, _ = w.Write(s.cfg.CA.CertPEM)
}

func (s *Server) handleMe(w http.ResponseWriter, _ *http.Request, id *auth.Identity) {
	u := id.User
	roles := make([]string, 0, len(u.Spec.Roles))
	for _, role := range u.Spec.Roles {
		roles = append(roles, string(role))
	}
	me := apitypes.Me{
		Username: u.Name, Email: u.Spec.Email, DisplayName: u.Spec.DisplayName,
		AuthProvider: string(auth.ProviderOf(u)), AuthMethod: string(id.Method),
		Roles: roles, Groups: orEmpty(u.Status.Groups),
		Clusters:   orEmpty(auth.AccessibleClusters(u, s.cfg.Now())),
		MFAEnabled: u.Status.MFAEnabled, MFARequired: s.mfaRequired(u),
	}
	if id.Method == auth.MethodSession {
		me.CSRFToken = auth.CSRFToken(id.SessionToken)
	}
	writeJSON(w, http.StatusOK, me)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if id.Method == auth.MethodSession {
		if err := s.cfg.Sessions.Delete(r.Context(), id.SessionToken); err != nil {
			s.cfg.Log.Error(err, "Failed to delete session", "user", id.User.Name)
		}
		s.clearSessionCookie(w)
	}
	s.record(r, audit.TypeLogout, id.User.Name, http.StatusNoContent, map[string]any{detailMethod: string(id.Method)})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	name := r.PathValue("name")
	self := id.User.Name == name
	if !self && !auth.HasRole(id.User, v1alpha1.RoleAdmin) {
		writeError(w, http.StatusForbidden, "forbidden", "only admins can set another user's password")
		return
	}
	var body apitypes.PasswordChange
	if !readJSON(w, r, &body) {
		return
	}
	target, err := auth.LoadUser(r.Context(), s.cfg.Client, name)
	switch {
	case errors.Is(err, auth.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "not_found", "user not found")
		return
	case err != nil && !errors.Is(err, auth.ErrUserDisabled):
		s.cfg.Log.Error(err, "Failed to load User", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not load user")
		return
	}
	if auth.ProviderOf(target) != v1alpha1.AuthProviderLocal {
		writeError(w, http.StatusBadRequest, "not_local_user", "the user signs in with OIDC and has no local password")
		return
	}
	if self {
		if err := s.cfg.Credentials.Verify(r.Context(), name, body.CurrentPassword); err != nil {
			writeError(w, http.StatusForbidden, "invalid_credentials", "the current password is incorrect")
			return
		}
	}
	if err := s.cfg.Credentials.SetPassword(r.Context(), target, body.Password); err != nil {
		if errors.Is(err, auth.ErrWeakPassword) {
			writeError(w, http.StatusBadRequest, "weak_password", err.Error())
			return
		}
		s.cfg.Log.Error(err, "Failed to store password", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not store the password")
		return
	}
	if !self {
		s.revokeSessions(r, id.User.Name, name)
	}
	s.record(r, audit.TypePasswordChanged, id.User.Name, http.StatusNoContent, map[string]any{detailTarget: name})
	w.WriteHeader(http.StatusNoContent)
}
