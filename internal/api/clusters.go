package api

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/controller"
)

func (s *Server) handleClusters(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	var list v1alpha1.ClusterList
	if err := s.cfg.Client.List(r.Context(), &list); err != nil {
		s.kubeError(w, err, "clusters", "")
		return
	}
	now, all := s.cfg.Now(), canRead(id.User)
	out := apitypes.ClusterList{Items: []apitypes.Cluster{}}
	for i := range list.Items {
		c := &list.Items[i]
		accessible := auth.HasClusterAccess(id.User, c.Name, now)
		if !accessible && !all {
			continue
		}
		item := apitypes.Cluster{
			Name: c.Name, DisplayName: c.Spec.DisplayName, Description: c.Spec.Description, Labels: c.Labels,
			Phase: string(c.Status.Phase), Server: s.cfg.ExternalURL.JoinPath("k8s", c.Name).String(),
			Accessible: accessible, KubernetesVersion: c.Status.KubernetesVersion, AgentVersion: c.Status.AgentVersion,
		}
		if hb := c.Status.LastHeartbeat; hb != nil {
			t := hb.Time
			item.LastHeartbeat = &t
		}
		out.Items = append(out.Items, item)
	}
	slices.SortFunc(out.Items, func(a, b apitypes.Cluster) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAgentInstall(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	name := r.PathValue("name")
	var c v1alpha1.Cluster
	if err := s.cfg.Client.Get(r.Context(), types.NamespacedName{Name: name}, &c); err != nil {
		s.kubeError(w, err, "clusters", name)
		return
	}
	var token corev1.Secret
	err := s.cfg.Client.Get(r.Context(), types.NamespacedName{Namespace: s.cfg.Namespace, Name: controller.AgentTokenSecretName(&c)}, &token)
	if apierrors.IsNotFound(err) || (err == nil && len(token.Data["token"]) == 0) {
		writeError(w, http.StatusConflict, "token_pending", "the agent token has not been generated yet; retry in a few seconds")
		return
	}
	if err != nil {
		s.kubeError(w, err, "secrets", token.Name)
		return
	}
	s.cfg.Audit.Record(audit.Event{
		Time: s.cfg.Now(), Type: audit.TypeAgentTokenViewed, Username: id.User.Name, Cluster: c.Name,
		StatusCode: http.StatusOK, SourceIP: audit.SourceIP(r), UserAgent: r.UserAgent(),
	})
	writeJSON(w, http.StatusOK, apitypes.AgentInstall{
		Cluster: c.Name, Token: string(token.Data["token"]),
		TunnelAddress: s.cfg.TunnelAddress, CACert: string(s.cfg.CA.CertPEM),
	})
}

func (s *Server) handleClusterAccess(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	name := r.PathValue("name")
	var c v1alpha1.Cluster
	if err := s.cfg.Client.Get(r.Context(), types.NamespacedName{Name: name}, &c); err != nil {
		s.kubeError(w, err, "clusters", name)
		return
	}
	var users v1alpha1.UserList
	if err := s.cfg.Client.List(r.Context(), &users); err != nil {
		s.kubeError(w, err, "users", "")
		return
	}
	now := s.cfg.Now()
	out := apitypes.ClusterAccessList{Items: []apitypes.ClusterAccess{}}
	for i := range users.Items {
		u := &users.Items[i]
		if u.Spec.Disabled {
			continue
		}
		for _, p := range u.Status.EffectivePermissions {
			if p.Cluster != name || (p.ExpiresAt != nil && !p.ExpiresAt.After(now)) {
				continue
			}
			a := apitypes.ClusterAccess{User: u.Name, RolePermission: p.RolePermission, Source: p.Source}
			if p.ExpiresAt != nil {
				t := p.ExpiresAt.Time
				a.ExpiresAt = &t
			}
			out.Items = append(out.Items, a)
		}
	}
	slices.SortFunc(out.Items, func(a, b apitypes.ClusterAccess) int {
		return cmp.Or(strings.Compare(a.User, b.User), strings.Compare(a.RolePermission, b.RolePermission), strings.Compare(a.Source, b.Source))
	})
	writeJSON(w, http.StatusOK, out)
}
