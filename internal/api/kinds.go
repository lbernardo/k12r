package api

import (
	"context"
	"net/http"

	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
)

func groupKind() kind {
	return kind{
		resource:  "groups",
		newObject: func() client.Object { return &v1alpha1.Group{} },
		newList:   func() client.ObjectList { return &v1alpha1.GroupList{} },
		copySpec:  func(dst, src client.Object) { dst.(*v1alpha1.Group).Spec = src.(*v1alpha1.Group).Spec },
	}
}

func rolePermissionKind() kind {
	return kind{
		resource:  "rolepermissions",
		newObject: func() client.Object { return &v1alpha1.RolePermission{} },
		newList:   func() client.ObjectList { return &v1alpha1.RolePermissionList{} },
		copySpec: func(dst, src client.Object) {
			dst.(*v1alpha1.RolePermission).Spec = src.(*v1alpha1.RolePermission).Spec
		},
	}
}

func asUser(o client.Object) *v1alpha1.User {
	if o == nil {
		return nil
	}
	return o.(*v1alpha1.User)
}

func activeAdmin(u *v1alpha1.User) bool {
	return u != nil && !u.Spec.Disabled && auth.HasRole(u, v1alpha1.RoleAdmin)
}

func (s *Server) userKind() kind {
	return kind{
		resource:   "users",
		newObject:  func() client.Object { return &v1alpha1.User{} },
		newList:    func() client.ObjectList { return &v1alpha1.UserList{} },
		copySpec:   func(dst, src client.Object) { dst.(*v1alpha1.User).Spec = src.(*v1alpha1.User).Spec },
		check:      s.checkUserWrite,
		afterWrite: s.afterUserWrite,
	}
}

// checkUserWrite keeps the platform manageable: nobody locks themselves out
// and at least one enabled admin remains.
func (s *Server) checkUserWrite(ctx context.Context, id *auth.Identity, oldObj, updatedObj client.Object) *apiError {
	old, updated := asUser(oldObj), asUser(updatedObj)
	self := old != nil && old.Name == id.User.Name
	switch {
	case self && updated == nil:
		return &apiError{http.StatusBadRequest, "cannot_delete_self", "you cannot delete your own user"}
	case self && updated.Spec.Disabled:
		return &apiError{http.StatusBadRequest, "cannot_disable_self", "you cannot disable your own user"}
	case old != nil && updated != nil && auth.ProviderOf(old) != auth.ProviderOf(updated):
		return &apiError{http.StatusUnprocessableEntity, "immutable_field", "spec.authProvider cannot be changed"}
	}
	if !activeAdmin(old) || activeAdmin(updated) {
		return nil
	}
	var users v1alpha1.UserList
	if err := s.cfg.Client.List(ctx, &users); err != nil {
		s.cfg.Log.Error(err, "Failed to list Users")
		return &apiError{http.StatusInternalServerError, "internal", "could not list users"}
	}
	for i := range users.Items {
		if users.Items[i].Name != old.Name && activeAdmin(&users.Items[i]) {
			return nil
		}
	}
	return &apiError{http.StatusConflict, "last_admin", "at least one enabled admin must remain"}
}

// afterUserWrite ends the sessions of users that were disabled or deleted.
func (s *Server) afterUserWrite(r *http.Request, id *auth.Identity, oldObj, updatedObj client.Object) {
	old, updated := asUser(oldObj), asUser(updatedObj)
	if old != nil && (updated == nil || (!old.Spec.Disabled && updated.Spec.Disabled)) {
		s.revokeSessions(r, id.User.Name, old.Name)
	}
}

func clusterKind() kind {
	return kind{
		resource:  "clusters",
		newObject: func() client.Object { return &v1alpha1.Cluster{} },
		newList:   func() client.ObjectList { return &v1alpha1.ClusterList{} },
		copySpec:  func(dst, src client.Object) { dst.(*v1alpha1.Cluster).Spec = src.(*v1alpha1.Cluster).Spec },
	}
}
