package proxy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/rbac"
)

// statusClientClosedRequest is what the audit log records for a request its
// client abandoned before the cluster answered (nginx's non-standard 499).
const statusClientClosedRequest = 499

const (
	PathPrefix      = "/k8s/"
	RequestIDHeader = "X-K12r-Request-Id"
)

// Tunnels gives access to connected clusters (*tunnel.Registry).
type Tunnels interface {
	Transport(cluster string) (http.RoundTripper, bool)
}

// Handler serves /k8s/<cluster>/... for kubectl.
type Handler struct {
	Auth    *auth.Authenticator
	Tunnels Tunnels
	Audit   audit.Recorder
	// AuditHealthy, when set, makes the proxy fail closed: requests are refused
	// while it returns false.
	AuditHealthy func() bool
	Now          func() time.Time
	Log          logr.Logger
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Handler) log() logr.Logger {
	if h.Log.GetSink() == nil {
		return logr.Discard()
	}
	return h.Log
}

func splitClusterPath(p string) (cluster, rest string, ok bool) {
	trimmed, found := strings.CutPrefix(p, PathPrefix)
	if !found {
		return "", "", false
	}
	cluster, rest, _ = strings.Cut(trimmed, "/")
	if cluster == "" {
		return "", "", false
	}
	return cluster, "/" + rest, true
}

// newEvent starts the audit event of a request to a cluster.
func (h *Handler) newEvent(r *http.Request, start time.Time, cluster, rest string) (audit.Event, RequestInfo) {
	info := ParseRequestInfo(r.Method, rest, r.URL.Query())
	ev := audit.Event{
		Time: start, Type: audit.TypeKubeRequest, Username: certUsername(r),
		Cluster: cluster, Verb: info.Verb, Resource: info.Resource, Subresource: info.Subresource,
		Namespace: info.Namespace, Name: info.Name, SourceIP: audit.SourceIP(r),
		UserAgent: r.UserAgent(), RequestID: newRequestID(),
	}
	if !info.IsResourceRequest {
		ev.Details = map[string]any{"path": rest}
	}
	return ev, info
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := h.now()
	cluster, rest, ok := splitClusterPath(r.URL.Path)
	if !ok {
		writeStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "expected /k8s/<cluster>/<kubernetes API path>")
		return
	}
	ev, info := h.newEvent(r, start, cluster, rest)
	w.Header().Set(RequestIDHeader, ev.RequestID)

	// Refused authentications are audited too, under the name the client
	// certificate claims (empty without one).
	refuse := func(code int, reason metav1.StatusReason, auditReason, message string) {
		ev.StatusCode = code
		if ev.Details == nil {
			ev.Details = map[string]any{}
		}
		ev.Details["reason"] = auditReason
		h.Audit.Record(ev)
		writeStatus(w, code, reason, message)
	}
	const needCert = "a valid k12r client certificate is required: run `k12r login`"
	id, err := h.Auth.Authenticate(r)
	switch {
	case errors.Is(err, auth.ErrUserDisabled):
		refuse(http.StatusForbidden, metav1.StatusReasonForbidden, "user_disabled", "user is disabled")
		return
	case errors.Is(err, auth.ErrUserNotFound):
		refuse(http.StatusUnauthorized, metav1.StatusReasonUnauthorized, "unknown_user", needCert)
		return
	case errors.Is(err, auth.ErrUnauthenticated):
		refuse(http.StatusUnauthorized, metav1.StatusReasonUnauthorized, "no_client_certificate", needCert)
		return
	case err != nil:
		h.log().Error(err, "Failed to authenticate kube request", "cluster", cluster)
		refuse(http.StatusUnauthorized, metav1.StatusReasonUnauthorized, "authentication_error", needCert)
		return
	case id.Method != auth.MethodCertificate:
		ev.Username = id.User.Name
		refuse(http.StatusUnauthorized, metav1.StatusReasonUnauthorized, "no_client_certificate", needCert)
		return
	}
	h.serve(w, r, ev, info, id.User, cluster, rest, nil)
}

// ServeConsole serves a request of the web console: the API server already
// authenticated the user's browser session. Console requests are read-only and
// pass the console policy before they enter the same pipeline as kubectl's.
func (h *Handler) ServeConsole(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, cluster, rest string) {
	start := h.now()
	ev, info := h.newEvent(r, start, cluster, rest)
	ev.Username, ev.Groups = user.Name, user.Status.Groups
	w.Header().Set(RequestIDHeader, ev.RequestID)
	extra := map[string]any{"via": "console"}
	if reason := consoleRefusal(info, agentapi.IsUpgrade(r.Header), rest); reason != "" {
		ev.StatusCode = http.StatusForbidden
		ev.Details = mergeDetails(ev.Details, extra)
		ev.Details["reason"] = reason
		h.Audit.Record(ev)
		writeStatus(w, http.StatusForbidden, metav1.StatusReasonForbidden, consoleMessages[reason])
		return
	}
	h.serve(w, r, ev, info, user, cluster, rest, extra)
}

// serve runs what both entry points share, for an authenticated user: the
// cluster access check, fail-closed audit, tunnel lookup, session and watch
// events, and the impersonating reverse proxy. extra is added to event details.
func (h *Handler) serve(w http.ResponseWriter, r *http.Request, ev audit.Event, info RequestInfo, user *v1alpha1.User, cluster, rest string, extra map[string]any) {
	start := ev.Time
	ev.Username, ev.Groups = user.Name, user.Status.Groups
	ev.Details = mergeDetails(ev.Details, extra)
	if len(ev.Details) == 0 {
		ev.Details = nil
	}

	if !auth.HasClusterAccess(user, cluster, start) {
		ev.StatusCode = http.StatusForbidden
		h.Audit.Record(ev)
		writeStatus(w, http.StatusForbidden, metav1.StatusReasonForbidden, fmt.Sprintf("user %q has no access to cluster %q", user.Name, cluster))
		return
	}
	if h.AuditHealthy != nil && !h.AuditHealthy() {
		writeStatus(w, http.StatusServiceUnavailable, metav1.StatusReasonServiceUnavailable, "the audit log is unavailable and k12r is configured to fail closed")
		return
	}
	rt, ok := h.Tunnels.Transport(cluster)
	if !ok {
		ev.StatusCode = http.StatusServiceUnavailable
		h.Audit.Record(ev)
		writeStatus(w, http.StatusServiceUnavailable, metav1.StatusReasonServiceUnavailable, fmt.Sprintf("cluster %q is not connected", cluster))
		return
	}

	upgrade := agentapi.IsUpgrade(r.Header)
	long := upgrade || info.Verb == "watch"
	if long {
		open := ev
		open.Type = audit.TypeKubeWatchOpen
		if upgrade {
			open.Type = audit.TypeKubeSessionStart
		}
		open.Details = sessionDetails(r, rest, upgrade, extra)
		h.Audit.Record(open)
	}

	rec := &statusRecorder{ResponseWriter: w}
	// ReverseProxy aborts with panic(http.ErrAbortHandler) when the client goes
	// away mid-stream (a stopped watch, an interrupted exec), so the final event
	// is recorded in a defer, which also runs while that panic unwinds.
	defer func() {
		ev.StatusCode = rec.code(upgrade)
		ev.Latency = h.now().Sub(start)
		if long {
			ev.Type = audit.TypeKubeWatchClose
			if upgrade {
				ev.Type = audit.TypeKubeSessionEnd
			}
			ev.Details = sessionDetails(r, rest, upgrade, extra)
		}
		h.Audit.Record(ev)
	}()
	(&httputil.ReverseProxy{
		Rewrite:       func(pr *httputil.ProxyRequest) { rewrite(pr, rest, user) },
		Transport:     rt,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(r.Context().Err(), context.Canceled) {
				// The client went away (a closed tab, Ctrl-C): nothing is wrong with
				// the cluster, and nobody is left to read an answer.
				w.WriteHeader(statusClientClosedRequest)
				return
			}
			h.log().Error(err, "Failed to reach cluster through the tunnel", "cluster", cluster)
			writeStatus(w, http.StatusBadGateway, metav1.StatusReasonServiceUnavailable, fmt.Sprintf("cluster %q did not answer: %v", cluster, err))
		},
	}).ServeHTTP(rec, r)
}

// rewrite targets the agent's kube endpoint and replaces any client-supplied
// identity with the authenticated user's impersonation headers.
func rewrite(pr *httputil.ProxyRequest, rest string, user *v1alpha1.User) {
	pr.Out.URL.Scheme = "http"
	pr.Out.URL.Host = "agent"
	pr.Out.URL.Path = agentapi.KubePathPrefix + rest
	pr.Out.URL.RawPath = ""
	pr.Out.URL.RawQuery = pr.In.URL.RawQuery
	pr.Out.Host = "agent"
	for key := range pr.Out.Header {
		if strings.HasPrefix(key, "Impersonate-") {
			pr.Out.Header.Del(key)
		}
	}
	pr.Out.Header.Del("Authorization")
	pr.Out.Header.Del("Cookie")
	pr.Out.Header.Del(apitypes.CSRFHeader)
	pr.Out.Header.Set("Impersonate-User", rbac.SubjectPrefix+user.Name)
	for _, g := range user.Status.Groups {
		pr.Out.Header.Add("Impersonate-Group", rbac.SubjectPrefix+g)
	}
}

func sessionDetails(r *http.Request, rest string, upgrade bool, extra map[string]any) map[string]any {
	d := map[string]any{"path": rest}
	if upgrade {
		q := r.URL.Query()
		if c := q.Get("container"); c != "" {
			d["container"] = c
		}
		if cmd := q["command"]; len(cmd) > 0 {
			d["command"] = cmd
		}
	}
	return mergeDetails(d, extra)
}

func mergeDetails(base, extra map[string]any) map[string]any {
	if base == nil {
		base = map[string]any{}
	}
	for k, v := range extra {
		base[k] = v
	}
	return base
}

// certUsername is the user named by a verified client certificate, if any.
func certUsername(r *http.Request) string {
	if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 && len(r.TLS.VerifiedChains[0]) > 0 {
		return r.TLS.VerifiedChains[0][0].Subject.CommonName
	}
	return ""
}

func newRequestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeStatus answers kubectl with a metav1.Status it can display.
func writeStatus(w http.ResponseWriter, code int, reason metav1.StatusReason, message string) {
	st := metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure, Message: message, Reason: reason, Code: int32(code), //nolint:gosec // HTTP status
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(st)
}

// statusRecorder captures the response status; Unwrap lets ReverseProxy hijack
// the connection for upgrades.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Flush() { _ = http.NewResponseController(s.ResponseWriter).Flush() }

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusRecorder) code(upgrade bool) int {
	switch {
	case s.status != 0:
		return s.status
	case upgrade:
		return http.StatusSwitchingProtocols // hijacked: the 101 was written on the raw connection
	default:
		return http.StatusOK
	}
}
