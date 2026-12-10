package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

// parseAuditFilter reads ?user=&cluster=&type=&verb=&resource=&namespace=
// &status=403|4xx&since=&until= (RFC 3339)&limit=&cursor=.
func parseAuditFilter(q url.Values) (audit.Filter, error) {
	f := audit.Filter{
		Username: q.Get("user"), Cluster: q.Get("cluster"), Type: q.Get("type"), Verb: q.Get("verb"),
		Resource: q.Get("resource"), Namespace: q.Get("namespace"), Cursor: q.Get("cursor"),
	}
	if v := q.Get("status"); v != "" {
		if len(v) == 3 && strings.HasSuffix(v, "xx") && v[0] >= '1' && v[0] <= '5' {
			class := int(v[0]-'0') * 100
			f.StatusMin, f.StatusMax = class, class+99
		} else if n, err := strconv.Atoi(v); err == nil && n >= 100 && n <= 599 {
			f.StatusMin, f.StatusMax = n, n
		} else {
			return f, errors.New("status must be a code such as 403 or a class such as 4xx")
		}
	}
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"since", &f.Since}, {"until", &f.Until}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return f, fmt.Errorf("%s must be an RFC 3339 time", p.name)
			}
			*p.dst = t
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > audit.MaxQueryLimit {
			return f, fmt.Errorf("limit must be between 1 and %d", audit.MaxQueryLimit)
		}
		f.Limit = n
	}
	return f, nil
}

func toAPIEvent(e *audit.StoredEvent) apitypes.AuditEvent {
	groups := e.Groups
	if groups == nil {
		groups = []string{}
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	return apitypes.AuditEvent{
		ID: e.ID, Time: e.Time, Type: e.Type, Username: e.Username, Groups: groups, Cluster: e.Cluster,
		Verb: e.Verb, Resource: e.Resource, Subresource: e.Subresource, Namespace: e.Namespace, Name: e.Name,
		StatusCode: e.StatusCode, LatencyMs: e.Latency.Milliseconds(), SourceIP: e.SourceIP,
		UserAgent: e.UserAgent, RequestID: e.RequestID, Details: details,
	}
}

func (s *Server) auditAvailable(w http.ResponseWriter) bool {
	if s.cfg.AuditLog == nil {
		writeError(w, http.StatusServiceUnavailable, "audit_unavailable", "the audit log cannot be queried")
		return false
	}
	return true
}

func (s *Server) handleAuditQuery(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !s.auditAvailable(w) {
		return
	}
	f, err := parseAuditFilter(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if !canRead(id.User) {
		f.Username = id.User.Name
	}
	page, err := s.cfg.AuditLog.Query(r.Context(), f)
	if errors.Is(err, audit.ErrBadCursor) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid cursor")
		return
	}
	if err != nil {
		s.cfg.Log.Error(err, "Failed to query audit events")
		writeError(w, http.StatusInternalServerError, "internal", "could not query the audit log")
		return
	}
	out := apitypes.AuditPage{Items: make([]apitypes.AuditEvent, 0, len(page.Events)), Next: page.Next}
	for i := range page.Events {
		out.Items = append(out.Items, toAPIEvent(&page.Events[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAuditEvent(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !s.auditAvailable(w) {
		return
	}
	n, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "the event id must be a number")
		return
	}
	e, err := s.cfg.AuditLog.Get(r.Context(), n)
	if errors.Is(err, audit.ErrEventNotFound) || (err == nil && !canRead(id.User) && e.Username != id.User.Name) {
		writeError(w, http.StatusNotFound, "not_found", "audit event not found")
		return
	}
	if err != nil {
		s.cfg.Log.Error(err, "Failed to read audit event", "id", n)
		writeError(w, http.StatusInternalServerError, "internal", "could not read the audit event")
		return
	}
	writeJSON(w, http.StatusOK, toAPIEvent(&e))
}
