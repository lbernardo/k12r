package api

import (
	"net/http"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
)

// canRead: admins and viewers read every platform object.
func canRead(u *v1alpha1.User) bool {
	return auth.HasRole(u, v1alpha1.RoleAdmin) || auth.HasRole(u, v1alpha1.RoleViewer)
}

// canWrite: only admins change platform objects.
func canWrite(u *v1alpha1.User) bool {
	return auth.HasRole(u, v1alpha1.RoleAdmin)
}

// reader authenticates and requires the admin or viewer role.
func (s *Server) reader(h identityHandler) http.HandlerFunc {
	return s.authenticated(func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		if !canRead(id.User) {
			writeError(w, http.StatusForbidden, "forbidden", "this requires the admin or viewer role")
			return
		}
		h(w, r, id)
	})
}

// admin authenticates and requires the admin role.
func (s *Server) admin(h identityHandler) http.HandlerFunc {
	return s.authenticated(func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		if !canWrite(id.User) {
			writeError(w, http.StatusForbidden, "forbidden", "this requires the admin role")
			return
		}
		h(w, r, id)
	})
}
