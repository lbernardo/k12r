package api

import (
	"net/http"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/controller"
	"github.com/lbernardo/k12r/internal/rbac"
)

// handlePreview computes, without saving, what a RolePermission would grant:
// the stored one with the same name is replaced by the request body.
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	var rp v1alpha1.RolePermission
	if !readJSON(w, r, &rp) {
		return
	}
	if rp.Name == "" {
		rp.Name = "preview"
	}
	if (len(rp.Spec.Rules) == 0) == (rp.Spec.ClusterRoleRef == "") {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "exactly one of spec.rules or spec.clusterRoleRef must be set")
		return
	}
	if len(rp.Spec.Namespaces) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "spec.namespaces must not be empty")
		return
	}
	in, err := controller.LoadInputs(r.Context(), s.cfg.Client, s.cfg.Now())
	if err != nil {
		s.kubeError(w, err, "rolepermissions", rp.Name)
		return
	}
	others := in.RolePermissions[:0]
	for i := range in.RolePermissions {
		if in.RolePermissions[i].Name != rp.Name {
			others = append(others, in.RolePermissions[i])
		}
	}
	in.RolePermissions = append(others, rp)

	matched, err := rbac.MatchClusters(&rp, in.Clusters)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	var grants []rbac.Grant
	for _, g := range rbac.ComputeGrants(in) {
		if g.RolePermission == rp.Name {
			grants = append(grants, g)
		}
	}
	out := apitypes.RolePermissionPreview{
		MatchedClusters: orEmpty(matched), Grants: []apitypes.PreviewGrant{}, Objects: map[string][]any{},
	}
	for _, g := range grants {
		out.Grants = append(out.Grants, apitypes.PreviewGrant{User: g.User, Cluster: g.Cluster, Source: g.Source, ExpiresAt: g.ExpiresAt})
	}
	for _, c := range matched {
		items := []any{}
		for _, o := range rbac.DesiredRBAC(c, []v1alpha1.RolePermission{rp}, grants) {
			items = append(items, o)
		}
		out.Objects[c] = items
	}
	writeJSON(w, http.StatusOK, out)
}
