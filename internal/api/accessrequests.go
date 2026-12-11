package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/notify"
	"github.com/lbernardo/k12r/internal/rbac"
)

// +kubebuilder:rbac:groups=k12r.io,resources=accessrequests,verbs=get;list;watch;create

// maxCommentLen bounds reasons and review comments.
const maxCommentLen = 500

// isReviewer reports whether u may approve, deny or revoke requests for rp:
// admins, users listed in rp.spec.approvers.users and members of its
// approvers.groups. A nil rp (the permission was deleted) leaves only admins.
func isReviewer(u *v1alpha1.User, rp *v1alpha1.RolePermission) bool {
	if auth.HasRole(u, v1alpha1.RoleAdmin) {
		return true
	}
	if rp == nil {
		return false
	}
	a := rp.Spec.Approvers
	if slices.Contains(a.Users, u.Name) {
		return true
	}
	return slices.ContainsFunc(u.Status.Groups, func(g string) bool { return slices.Contains(a.Groups, g) })
}

// requestPrefix is the metadata.generateName of a request: "<user>-<permission>-",
// cut so the generated name stays short.
func requestPrefix(user, rp string) string {
	base := user + "-" + rp
	if len(base) > 40 {
		base = base[:40]
	}
	return strings.TrimRight(base, "-.") + "-"
}

// requestView answers the questions every access request handler asks about
// the caller. It loads the RolePermissions and Clusters once per HTTP request.
type requestView struct {
	me       *v1alpha1.User
	now      time.Time
	rps      map[string]*v1alpha1.RolePermission
	clusters []v1alpha1.Cluster
}

func (s *Server) newRequestView(ctx context.Context, me *v1alpha1.User) (*requestView, error) {
	var rps v1alpha1.RolePermissionList
	if err := s.cfg.Client.List(ctx, &rps); err != nil {
		return nil, err
	}
	var clusters v1alpha1.ClusterList
	if err := s.cfg.Client.List(ctx, &clusters); err != nil {
		return nil, err
	}
	v := &requestView{me: me, now: s.cfg.Now(), rps: make(map[string]*v1alpha1.RolePermission, len(rps.Items)), clusters: clusters.Items}
	for i := range rps.Items {
		v.rps[rps.Items[i].Name] = &rps.Items[i]
	}
	return v, nil
}

func (v *requestView) mine(ar *v1alpha1.AccessRequest) bool { return ar.Spec.User == v.me.Name }

func (v *requestView) reviewer(ar *v1alpha1.AccessRequest) bool {
	return isReviewer(v.me, v.rps[ar.Spec.RolePermission])
}

// visible: requesters, reviewers and platform readers see a request; for
// everyone else it does not exist.
func (v *requestView) visible(ar *v1alpha1.AccessRequest) bool {
	return v.mine(ar) || v.reviewer(ar) || canRead(v.me)
}

func (v *requestView) active(ar *v1alpha1.AccessRequest) bool { return rbac.RequestActive(ar, v.now) }

func (v *requestView) state(ar *v1alpha1.AccessRequest) string {
	switch {
	case ar.Status.State == "":
		return string(v1alpha1.AccessRequestPending)
	case ar.Status.State == v1alpha1.AccessRequestApproved && !v.active(ar):
		return string(v1alpha1.AccessRequestExpired)
	default:
		return string(ar.Status.State)
	}
}

func timePtr(t *metav1.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := t.Time
	return &v
}

func (v *requestView) dto(ar *v1alpha1.AccessRequest) apitypes.AccessRequest {
	clusters := []string{}
	if rp := v.rps[ar.Spec.RolePermission]; rp != nil {
		if matched, err := rbac.MatchClusters(rp, v.clusters); err == nil && matched != nil {
			clusters = matched
		}
	}
	pending := ar.Status.State == v1alpha1.AccessRequestPending
	reviewer, mine := v.reviewer(ar), v.mine(ar)
	return apitypes.AccessRequest{
		Name: ar.Name, User: ar.Spec.User, RolePermission: ar.Spec.RolePermission, Clusters: clusters,
		Duration: ar.Spec.Duration.Duration.String(), Reason: ar.Spec.Reason,
		State: v.state(ar), Message: ar.Status.Message, CreatedAt: ar.CreationTimestamp.Time,
		ReviewedBy: ar.Status.ReviewedBy, ReviewComment: ar.Status.ReviewComment,
		ReviewedAt: timePtr(ar.Status.ReviewedAt), ExpiresAt: timePtr(ar.Status.ExpiresAt),
		CanReview: pending && reviewer && !mine,
		CanRevoke: (pending && (reviewer || mine)) || (v.active(ar) && reviewer),
	}
}

// recordRequest audits an access request event. details may be nil.
func (s *Server) recordRequest(r *http.Request, id *auth.Identity, typ string, status int, ar *v1alpha1.AccessRequest, details map[string]any) {
	d := map[string]any{"method": string(id.Method), "user": ar.Spec.User, "rolePermission": ar.Spec.RolePermission}
	for k, v := range details {
		d[k] = v
	}
	s.cfg.Audit.Record(audit.Event{
		Time: s.cfg.Now(), Type: typ, Username: id.User.Name, Resource: "accessrequests", Name: ar.Name,
		StatusCode: status, SourceIP: audit.SourceIP(r), UserAgent: r.UserAgent(), Details: d,
	})
}

func (s *Server) handleListAccessRequests(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	scope := cmp.Or(r.URL.Query().Get("scope"), "mine")
	switch scope {
	case "mine", "review":
	case "all":
		if !canRead(id.User) {
			writeError(w, http.StatusForbidden, "forbidden", "this requires the admin or viewer role")
			return
		}
	default:
		writeError(w, http.StatusUnprocessableEntity, "invalid", "scope must be mine, review or all")
		return
	}
	var list v1alpha1.AccessRequestList
	if err := s.cfg.Client.List(r.Context(), &list); err != nil {
		s.kubeError(w, err, "accessrequests", "")
		return
	}
	v, err := s.newRequestView(r.Context(), id.User)
	if err != nil {
		s.kubeError(w, err, "rolepermissions", "")
		return
	}
	state := r.URL.Query().Get("state")
	out := apitypes.AccessRequestList{Items: []apitypes.AccessRequest{}}
	for i := range list.Items {
		ar := &list.Items[i]
		switch scope {
		case "mine":
			if !v.mine(ar) {
				continue
			}
		case "review":
			if v.mine(ar) || !v.reviewer(ar) {
				continue
			}
		}
		if dto := v.dto(ar); state == "" || dto.State == state {
			out.Items = append(out.Items, dto)
		}
	}
	slices.SortFunc(out.Items, func(a, b apitypes.AccessRequest) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.Name, b.Name))
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetAccessRequest(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	name := r.PathValue("name")
	var ar v1alpha1.AccessRequest
	if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: name}, &ar); err != nil {
		s.kubeError(w, err, "accessrequests", name)
		return
	}
	v, err := s.newRequestView(r.Context(), id.User)
	if err != nil {
		s.kubeError(w, err, "rolepermissions", "")
		return
	}
	if !v.visible(&ar) {
		writeError(w, http.StatusNotFound, "not_found", "accessrequests "+name+" not found")
		return
	}
	writeJSON(w, http.StatusOK, v.dto(&ar))
}

func (s *Server) handleRequestablePermissions(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	v, err := s.newRequestView(r.Context(), id.User)
	if err != nil {
		s.kubeError(w, err, "rolepermissions", "")
		return
	}
	out := apitypes.RequestablePermissionList{Items: []apitypes.RequestablePermission{}}
	for _, rp := range v.rps {
		if !rp.Spec.Requestable {
			continue
		}
		clusters, err := rbac.MatchClusters(rp, v.clusters)
		if err != nil || clusters == nil {
			clusters = []string{}
		}
		approvers := slices.Clone(rp.Spec.Approvers.Users)
		for _, g := range rp.Spec.Approvers.Groups {
			approvers = append(approvers, "group:"+g)
		}
		maxDuration := ""
		if rp.Spec.MaxRequestDuration != nil {
			maxDuration = rp.Spec.MaxRequestDuration.Duration.String()
		}
		out.Items = append(out.Items, apitypes.RequestablePermission{
			Name: rp.Name, Description: rp.Spec.Description, Clusters: clusters,
			Namespaces: rp.Spec.Namespaces, MaxDuration: maxDuration, Approvers: approvers,
		})
	}
	slices.SortFunc(out.Items, func(a, b apitypes.RequestablePermission) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateAccessRequest(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	var in apitypes.AccessRequestCreate
	if !readJSON(w, r, &in) {
		return
	}
	reason := strings.TrimSpace(in.Reason)
	d, err := time.ParseDuration(in.Duration)
	switch {
	case in.RolePermission == "":
		writeError(w, http.StatusUnprocessableEntity, "invalid", "rolePermission is required")
		return
	case reason == "":
		writeError(w, http.StatusUnprocessableEntity, "invalid", "reason is required so approvers know why access is needed")
		return
	case len(reason) > maxCommentLen:
		writeError(w, http.StatusUnprocessableEntity, "invalid", "reason must have at most 500 characters")
		return
	case err != nil || d <= 0:
		writeError(w, http.StatusUnprocessableEntity, "invalid", "duration must be a positive duration such as 30m or 2h")
		return
	}
	var rp v1alpha1.RolePermission
	if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: in.RolePermission}, &rp); err != nil {
		s.kubeError(w, err, "rolepermissions", in.RolePermission)
		return
	}
	if !rp.Spec.Requestable {
		writeError(w, http.StatusUnprocessableEntity, "not_requestable", rp.Name+" cannot be requested")
		return
	}
	if limit := rp.Spec.MaxRequestDuration; limit != nil && d > limit.Duration {
		writeError(w, http.StatusUnprocessableEntity, "duration_too_long", "the longest request for "+rp.Name+" is "+limit.Duration.String())
		return
	}
	var existing v1alpha1.AccessRequestList
	if err := s.cfg.Client.List(r.Context(), &existing); err != nil {
		s.kubeError(w, err, "accessrequests", "")
		return
	}
	for i := range existing.Items {
		e := &existing.Items[i]
		open := e.Status.State == "" || e.Status.State == v1alpha1.AccessRequestPending
		if open && e.Spec.User == id.User.Name && e.Spec.RolePermission == rp.Name {
			writeError(w, http.StatusConflict, "duplicate_request", "you already have a pending request for "+rp.Name)
			return
		}
	}
	ar := &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{GenerateName: requestPrefix(id.User.Name, rp.Name)},
		Spec: v1alpha1.AccessRequestSpec{
			User: id.User.Name, RolePermission: rp.Name, Duration: metav1.Duration{Duration: d}, Reason: reason,
		},
	}
	if err := s.cfg.Client.Create(r.Context(), ar); err != nil {
		s.kubeError(w, err, "accessrequests", "")
		return
	}
	s.recordRequest(r, id, audit.TypeAccessRequestCreate, http.StatusCreated, ar,
		map[string]any{"duration": d.String(), "reason": reason})
	v, err := s.newRequestView(r.Context(), id.User)
	if err != nil {
		s.kubeError(w, err, "rolepermissions", "")
		return
	}
	writeJSON(w, http.StatusCreated, v.dto(ar))
}

// notifyEvent maps a decision verb to the notification it causes.
func notifyEvent(verb string) notify.EventType {
	switch verb {
	case verbApprove:
		return notify.EventApproved
	case verbDeny:
		return notify.EventDenied
	default:
		return notify.EventRevoked
	}
}

const (
	verbApprove = "approve"
	verbDeny    = "deny"
	verbRevoke  = "revoke"
)

// decide builds the handler of approve, deny or revoke.
func (s *Server) decide(verb string) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		name := r.PathValue("name")
		var in apitypes.AccessRequestDecision
		if !readJSON(w, r, &in) {
			return
		}
		comment := strings.TrimSpace(in.Comment)
		switch {
		case len(comment) > maxCommentLen:
			writeError(w, http.StatusUnprocessableEntity, "invalid", "comment must have at most 500 characters")
			return
		case verb == verbDeny && comment == "":
			writeError(w, http.StatusUnprocessableEntity, "invalid", "a comment is required to deny a request")
			return
		}
		var ar v1alpha1.AccessRequest
		if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: name}, &ar); err != nil {
			s.kubeError(w, err, "accessrequests", name)
			return
		}
		v, err := s.newRequestView(r.Context(), id.User)
		if err != nil {
			s.kubeError(w, err, "rolepermissions", "")
			return
		}
		if !v.visible(&ar) {
			writeError(w, http.StatusNotFound, "not_found", "accessrequests "+name+" not found")
			return
		}
		mine, reviewer := v.mine(&ar), v.reviewer(&ar)
		pending := ar.Status.State == v1alpha1.AccessRequestPending
		cancelled := false

		if verb == verbRevoke {
			if !pending && !v.active(&ar) {
				writeError(w, http.StatusConflict, "not_revocable", "only pending or active requests can be revoked; this one is "+strings.ToLower(v.state(&ar)))
				return
			}
			if !reviewer && !(mine && pending) {
				writeError(w, http.StatusForbidden, "forbidden", "only approvers and admins can revoke an approved request")
				return
			}
			cancelled = mine && pending
		} else {
			switch {
			case mine:
				writeError(w, http.StatusForbidden, "self_review", "you cannot approve or deny your own request")
				return
			case !reviewer:
				writeError(w, http.StatusForbidden, "forbidden", "only approvers of "+ar.Spec.RolePermission+" and admins can decide this request")
				return
			case !pending:
				writeError(w, http.StatusConflict, "not_pending", "this request is not waiting for a decision; it may still be validating, so try again in a moment")
				return
			}
		}

		orig := ar.DeepCopy()
		now := metav1.NewTime(s.cfg.Now())
		ar.Status.ReviewedBy = id.User.Name
		ar.Status.ReviewComment = comment
		ar.Status.ReviewedAt = &now
		ar.Status.Message = ""
		typ := audit.TypeAccessRequestRevoke
		details := map[string]any{}
		if comment != "" {
			details["comment"] = comment
		}
		switch verb {
		case verbApprove:
			exp := metav1.NewTime(now.Add(ar.Spec.Duration.Duration))
			ar.Status.State = v1alpha1.AccessRequestApproved
			ar.Status.ExpiresAt = &exp
			typ = audit.TypeAccessRequestApprove
		case verbDeny:
			ar.Status.State = v1alpha1.AccessRequestDenied
			typ = audit.TypeAccessRequestDeny
		case verbRevoke:
			ar.Status.State = v1alpha1.AccessRequestRevoked
			ar.Status.Message = "revoked by " + id.User.Name
			if cancelled {
				ar.Status.Message = "cancelled by requester"
				details["cancelled"] = true
			}
		}
		patch := client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{})
		if err := s.cfg.Client.Status().Patch(r.Context(), &ar, patch); err != nil {
			s.kubeError(w, err, "accessrequests", name)
			return
		}
		s.recordRequest(r, id, typ, http.StatusOK, &ar, details)
		s.cfg.Notifier.AccessRequest(notifyEvent(verb), &ar, id.User.Name)
		writeJSON(w, http.StatusOK, v.dto(&ar))
	}
}
