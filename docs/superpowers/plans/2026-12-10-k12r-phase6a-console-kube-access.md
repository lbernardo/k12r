# k12r Phase 6a — Console Kubernetes Access Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the web console read a cluster's resources, stream pod logs and open `pods/exec` terminals using the browser session, with the same permissions, impersonation and audit as `kubectl`.

**Architecture:** `/k8s/<cluster>/...` stays certificate-only. A new session-authenticated route `GET /api/v1/clusters/{name}/kube/{path...}` authenticates the cookie session in the API server and hands the request to the existing proxy pipeline through `proxy.Handler.ServeConsole`. The proxy pipeline is refactored once so both entry points share one code path (access check, fail-closed audit, tunnel lookup, impersonation, session and watch audit). The console route is read-only and has a policy: no Secrets, no `proxy` subresources, upgrades only for `pods/exec`, and WebSocket upgrades need a same-origin `Origin` (cookies are sent automatically, and a WebSocket cannot carry a CSRF header). The kube API server speaks WebSocket (`v4.channel.k8s.io`) for exec natively, so the manager only proxies the upgrade; it needs no WebSocket library.

**Tech Stack:** Go 1.26, `net/http/httputil.ReverseProxy`, controller-runtime fake client for tests.

**Spec:** `docs/superpowers/specs/2026-12-08-k12r-design.md` (section 4 "Web terminal e browser de recursos", section 5 pages "Cluster → Recursos" and "Cluster → Terminal"). The SPA is plan 6b.

## Global Constraints

- Go 1.26. Commit messages in English ending with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`.
- Decisions of this phase (already agreed with the user): the console route is **read-only (GET)**; **Secrets never go through the console**, even when the cluster RBAC would allow them; the console uses the user's browser session, never a certificate.
- The `/k8s/` kubectl behaviour and its audit events must not change: the whole existing `internal/proxy` test suite must pass unchanged after the refactor.
- Audit: console requests produce the same event types as kubectl (`kube.request`, `kube.watch.open|close`, `kube.session.start|end`) with `details.via = "console"`. Refusals by the console policy are audited with `statusCode 403` and `details.reason`.
- Errors from the console route that come from the proxy are `metav1.Status` JSON (what `writeStatus` writes today); errors from API-level checks use the API error format (`writeError`).
- Logging style: capital first letter, no trailing period, past tense.
- Do not run `make lint-fix`. `go test ./internal/proxy/... ./internal/api/... -count=1` needs no extra setup. The integration test needs Docker and `KUBEBUILDER_ASSETS=$(pwd)/bin/k8s/1.36.2-darwin-arm64`.
- Out of scope: session recording, idle or maximum duration of terminals (the API server's own streaming idle timeout applies), port-forward, attach, editing resources, writes through the console.

## Behaviour summary

| Request | Result |
|---|---|
| `GET /api/v1/clusters/dev/kube/api/v1/namespaces/a/pods` with a session | forwarded as the user (impersonation), audited, `details.via=console` |
| same without a session | 401 `unauthenticated` (API error format) |
| any non-GET method | 405 from the mux |
| path with resource `secrets` (any group, any verb, including watch) | 403 Status, audited |
| subresource `proxy` (`pods/proxy`, `services/proxy`, `nodes/proxy`) | 403 Status, audited |
| `Upgrade` request that is not `pods/exec` | 403 Status, audited |
| `Upgrade` request without an allowed `Origin` | 403 API error `bad_origin` |
| user without access to the cluster, or a cluster not connected | the proxy's usual 403 or 503 Status |
| `GET /api/v1/clusters/dev/kube/version` and `/api`, `/apis…` discovery | allowed |
| other non-resource paths (`/metrics`, `/logs/…`, `/healthz`) | 403 Status |

## File Structure

| File | Responsibility |
|---|---|
| `internal/proxy/proxy.go` | split `ServeHTTP` into authentication and `serve`; add `ServeConsole` |
| `internal/proxy/console.go` | `consoleRefusal(info)`, the console policy |
| `internal/proxy/console_test.go` | policy and `ServeConsole` tests |
| `internal/api/console.go` | `Console` interface, the route handler, Origin check |
| `internal/api/console_test.go` | handler tests |
| `internal/api/server.go` | `Config.Console`, route |
| `internal/api/spa.go` | CSP allows the console's own WebSocket origin |
| `internal/app/manager.go` | pass the proxy handler as `Console` |
| `internal/integration/console_test.go` | session → console route → tunnel → real API server |
| `README.md` | short section |

---

### Task 1: Share the proxy pipeline and add `ServeConsole`

**Files:**
- Modify: `internal/proxy/proxy.go`
- Create: `internal/proxy/console.go`, `internal/proxy/console_test.go`

**Interfaces:**
- Consumes: existing `Handler` fields, `ParseRequestInfo`, `auth.HasClusterAccess`, `writeStatus`, `sessionDetails`, `statusRecorder`, `agentapi.IsUpgrade`.
- Produces:
  - `func (h *Handler) ServeConsole(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, cluster, rest string)`; `rest` is the Kubernetes API path with a leading `/` (for example `/api/v1/namespaces/a/pods`).
  - `func consoleRefusal(info RequestInfo, upgrade bool, rest string) string` (empty means allowed).
  - `ServeHTTP` behaviour unchanged.

- [ ] **Step 1: Write the failing tests** — create `internal/proxy/console_test.go` (same package as the other tests, `proxy_test`; reuse `newFixture`, `now`, `recorder`, `status`):

```go
package proxy_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/audit"
)

func (f *fixture) console(t *testing.T, user, method, cluster, rest string, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	var u v1alpha1.User
	if err := f.users.Get(context.Background(), client.ObjectKey{Name: user}, &u); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, "/api/v1/clusters/"+cluster+"/kube"+rest, nil)
	for _, m := range mutate {
		m(r)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeConsole(rec, r, &u, cluster, rest)
	return rec
}

func TestConsoleForwardsAsTheUserAndAuditsTheSource(t *testing.T) {
	f := newFixture(t)
	rec := f.console(t, "alice", "GET", "dev", "/api/v1/namespaces/a/pods")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	last := f.upstream.last
	if last.URL.Path != "/kube/api/v1/namespaces/a/pods" || last.Header.Get("Impersonate-User") != "k12r:alice" ||
		last.Header.Get("Cookie") != "" {
		t.Fatalf("upstream saw %s %v", last.URL.Path, last.Header)
	}
	events := f.audit.all()
	ev := events[len(events)-1]
	if ev.Type != audit.TypeKubeRequest || ev.Username != "alice" || ev.Cluster != "dev" || ev.Verb != "list" ||
		ev.Resource != "pods" || ev.Namespace != "a" || ev.StatusCode != http.StatusOK || ev.Details["via"] != "console" {
		t.Fatalf("event = %+v", ev)
	}
}

func TestConsoleRefusals(t *testing.T) {
	f := newFixture(t)
	upgrade := func(r *http.Request) {
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Upgrade", "websocket")
	}
	cases := []struct {
		name, rest string
		mutate     []func(*http.Request)
		reason     string
	}{
		{"list secrets", "/api/v1/namespaces/a/secrets", nil, "secrets_hidden"},
		{"one secret", "/api/v1/namespaces/a/secrets/token", nil, "secrets_hidden"},
		{"all secrets", "/api/v1/secrets", nil, "secrets_hidden"},
		{"watch secrets", "/api/v1/namespaces/a/secrets?watch=true", nil, "secrets_hidden"},
		{"secrets of a group", "/apis/example.com/v1/namespaces/a/secrets", nil, "secrets_hidden"},
		{"pod proxy", "/api/v1/namespaces/a/pods/p/proxy/", nil, "proxy_denied"},
		{"service proxy", "/api/v1/namespaces/a/services/s/proxy", nil, "proxy_denied"},
		{"node proxy", "/api/v1/nodes/n/proxy/metrics", nil, "proxy_denied"},
		{"upgrade on logs", "/api/v1/namespaces/a/pods/p/log", []func(*http.Request){upgrade}, "upgrade_denied"},
		{"attach", "/api/v1/namespaces/a/pods/p/attach", []func(*http.Request){upgrade}, "upgrade_denied"},
		{"portforward", "/api/v1/namespaces/a/pods/p/portforward", []func(*http.Request){upgrade}, "upgrade_denied"},
		{"metrics endpoint", "/metrics", nil, "path_denied"},
		{"logs endpoint", "/logs/kube-apiserver.log", nil, "path_denied"},
	}
	for _, c := range cases {
		before := len(f.audit.all())
		hits := f.upstream.hits
		rec := f.console(t, "alice", "GET", "dev", c.rest, c.mutate...)
		if rec.Code != http.StatusForbidden || status(t, rec).Reason != "Forbidden" {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body)
			continue
		}
		events := f.audit.all()
		if len(events) != before+1 || events[before].StatusCode != http.StatusForbidden ||
			events[before].Details["reason"] != c.reason || events[before].Details["via"] != "console" {
			t.Errorf("%s: audit = %+v", c.name, events[before:])
		}
		if f.upstream.hits != hits {
			t.Errorf("%s: the request reached the cluster", c.name)
		}
	}
}

func TestConsoleAllowsDiscoveryAndExec(t *testing.T) {
	f := newFixture(t)
	for _, rest := range []string{"/version", "/api", "/apis", "/api/v1", "/apis/apps/v1", "/api/v1/namespaces", "/api/v1/namespaces/a/pods/p/log"} {
		if rec := f.console(t, "alice", "GET", "dev", rest); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", rest, rec.Code, rec.Body)
		}
	}
}

func TestConsoleKeepsTheProxyChecks(t *testing.T) {
	f := newFixture(t)
	if rec := f.console(t, "bob", "GET", "dev", "/api/v1/namespaces"); rec.Code != http.StatusForbidden {
		t.Fatalf("user without access: %d", rec.Code)
	}
	if rec := f.console(t, "alice", "GET", "offline", "/api/v1/namespaces"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("cluster not connected: %d", rec.Code)
	}
}
```

The fixture needs the user client: in `newFixture` (in `proxy_test.go`) keep the built fake client in a new field `users client.Client` of `fixture` (`f.users = reader` where `reader := b.Build()` and `Auth.Reader` uses it). That is the only change to the existing test file.

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/proxy -count=1`
Expected: FAIL to compile (`f.handler.ServeConsole undefined`, `f.users undefined`).

- [ ] **Step 3: Implement.** In `internal/proxy/proxy.go` replace `ServeHTTP` with the three functions below. Everything not shown (`rewrite`, `sessionDetails` body, `certUsername`, `writeStatus`, `statusRecorder`) stays; only `sessionDetails` gains the `extra` parameter.

```go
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

	// [unchanged: the refuse closure and the whole authentication switch, ending with]
	//	user := id.User
	// [then:]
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
	// [unchanged from the old ServeHTTP, starting at "if !auth.HasClusterAccess(user, cluster, start) {"
	//  down to the final ReverseProxy call, with two edits:]
	//  - the Details assignments for long requests become
	//      open.Details = sessionDetails(r, rest, upgrade, extra)
	//    and, in the deferred function,
	//      ev.Details = sessionDetails(r, rest, upgrade, extra)
	//  - `info` is no longer parsed here (it is a parameter).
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
```

Change `sessionDetails` to `func sessionDetails(r *http.Request, rest string, upgrade bool, extra map[string]any) map[string]any` and end it with `return mergeDetails(d, extra)`.

Create `internal/proxy/console.go`:

```go
package proxy

import "strings"

// consoleMessages is what the browser is told for each refusal reason.
var consoleMessages = map[string]string{
	"secrets_hidden": "the console does not show Secrets; use kubectl for them",
	"proxy_denied":   "the console does not open proxy connections to pods, services or nodes",
	"upgrade_denied": "the console only opens terminals (pods/exec)",
	"path_denied":    "the console only reads the Kubernetes API (/api, /apis, /version)",
}

// consoleRefusal applies the console policy to a request and returns the
// reason it is refused, or "" when it may go through. The cluster's RBAC still
// decides what the user may do; this only narrows what a browser may ask for.
func consoleRefusal(info RequestInfo, upgrade bool, rest string) string {
	switch {
	case info.IsResourceRequest && info.Resource == "secrets":
		return "secrets_hidden"
	case info.IsResourceRequest && strings.HasPrefix(info.Subresource, "proxy"):
		return "proxy_denied"
	case upgrade && !(info.IsResourceRequest && info.Resource == "pods" && info.Subresource == "exec"):
		return "upgrade_denied"
	case !info.IsResourceRequest && !isDiscoveryPath(rest):
		return "path_denied"
	}
	return ""
}

// isDiscoveryPath: the API groups, versions and /version the console reads.
func isDiscoveryPath(rest string) bool {
	p := strings.TrimSuffix(rest, "/")
	return p == "/version" || p == "/api" || p == "/apis" || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/apis/")
}
```

Note the nodes proxy case: `/api/v1/nodes/n/proxy/metrics` parses to resource `nodes`, name `n`, subresource `proxy/metrics`, so `strings.HasPrefix(info.Subresource, "proxy")` catches it. The `ParseRequestInfo` watch-by-path form (`/api/v1/watch/...`) is not used by current clients; if a test shows `/api/v1/watch/namespaces/a/secrets` slipping through, add a `watch` prefix strip to `consoleRefusal` before checking the resource and add that case to the tests.

- [ ] **Step 4: Run them to see them pass**

Run: `go test ./internal/proxy/... -count=1 -race && go build ./...`
Expected: PASS, and every pre-existing proxy test still passes untouched.

- [ ] **Step 5: Commit**

```bash
git add internal/proxy
git commit -m "feat(proxy): serve console requests through the shared pipeline"
```

---

### Task 2: The session route in the API server

**Files:**
- Create: `internal/api/console.go`, `internal/api/console_test.go`
- Modify: `internal/api/server.go`, `internal/api/spa.go`, `internal/app/manager.go`
- Test: `internal/api/spa_test.go` (one added assertion)

**Interfaces:**
- Consumes: Task 1 `ServeConsole`; `s.authenticated`, `requireSession`, `writeError`, `s.cfg.ExternalURL`, `s.cfg.WebAuthnOrigins`, `agentapi.IsUpgrade`.
- Produces:
  - `type Console interface { ServeConsole(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, cluster, rest string) }` and `Config.Console Console` (nil makes the route answer 503 `console_unavailable`).
  - route `GET /api/v1/clusters/{name}/kube/{path...}`.
  - CSP `connect-src 'self' <ws|wss>://<external host>`.

- [ ] **Step 1: Write the failing tests** — `internal/api/console_test.go`:

```go
package api_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
)

// fakeConsole stands in for the proxy.
type fakeConsole struct {
	mu    sync.Mutex
	calls []consoleCall
}

type consoleCall struct{ user, cluster, rest string }

func (f *fakeConsole) ServeConsole(w http.ResponseWriter, _ *http.Request, u *v1alpha1.User, cluster, rest string) {
	f.mu.Lock()
	f.calls = append(f.calls, consoleCall{u.Name, cluster, rest})
	f.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func newConsoleEnv(t *testing.T) (*env, *fakeConsole) {
	t.Helper()
	fc := &fakeConsole{}
	return newEnv(t, func(c *api.Config) { c.Console = fc }), fc
}

func TestConsoleRouteNeedsABrowserSession(t *testing.T) {
	e, fc := newConsoleEnv(t)
	path := "/api/v1/clusters/dev/kube/api/v1/namespaces/a/pods"

	if rec := e.do(httptest.NewRequest("GET", path, nil)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", rec.Code)
	}
	// A client certificate is for the /k8s/ proxy, not for the console route.
	if rec := e.do(asCert(httptest.NewRequest("GET", path, nil), "alice")); rec.Code != http.StatusForbidden ||
		decode[apitypes.Error](t, rec).Code != "session_required" {
		t.Fatalf("certificate: %d %s", rec.Code, rec.Body)
	}
	if len(fc.calls) != 0 {
		t.Fatalf("calls = %+v", fc.calls)
	}

	rec := e.do(e.asSession(httptest.NewRequest("GET", path, nil), "alice"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("session: %d %s", rec.Code, rec.Body)
	}
	if got := fc.calls[0]; got != (consoleCall{"alice", "dev", "/api/v1/namespaces/a/pods"}) {
		t.Fatalf("call = %+v", got)
	}
}

func TestConsoleRouteKeepsTheQueryAndRejectsWrites(t *testing.T) {
	e, fc := newConsoleEnv(t)
	r := e.asSession(httptest.NewRequest("GET", "/api/v1/clusters/dev/kube/api/v1/namespaces/a/pods/p/log?follow=true&container=app", nil), "alice")
	if rec := e.do(r); rec.Code != http.StatusNoContent || fc.calls[0].rest != "/api/v1/namespaces/a/pods/p/log" {
		t.Fatalf("log: %d %+v", rec.Code, fc.calls)
	}
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		rec := e.do(e.asSession(httptest.NewRequest(m, "/api/v1/clusters/dev/kube/api/v1/namespaces/a/pods", nil), "alice"))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", m, rec.Code)
		}
	}
}

func TestConsoleWebSocketNeedsOurOrigin(t *testing.T) {
	e, fc := newConsoleEnv(t)
	exec := "/api/v1/clusters/dev/kube/api/v1/namespaces/a/pods/p/exec?command=sh&tty=true&stdin=true&stdout=true"
	upgrade := func(origin string) *http.Request {
		r := e.asSession(httptest.NewRequest("GET", exec, nil), "alice")
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Upgrade", "websocket")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		return r
	}
	for _, origin := range []string{"", "https://evil.example.com", "http://k12r.example.com", "https://k12r.example.com.evil.net"} {
		rec := e.do(upgrade(origin))
		if rec.Code != http.StatusForbidden || decode[apitypes.Error](t, rec).Code != "bad_origin" {
			t.Errorf("origin %q: %d %s", origin, rec.Code, rec.Body)
		}
	}
	if len(fc.calls) != 0 {
		t.Fatalf("a bad origin reached the proxy: %+v", fc.calls)
	}
	if rec := e.do(upgrade("https://k12r.example.com")); rec.Code != http.StatusNoContent {
		t.Fatalf("own origin: %d %s", rec.Code, rec.Body)
	}
}

func TestConsoleWithoutAProxyIsUnavailable(t *testing.T) {
	e := newEnv(t)
	rec := e.do(e.asSession(httptest.NewRequest("GET", "/api/v1/clusters/dev/kube/version", nil), "alice"))
	if rec.Code != http.StatusServiceUnavailable || decode[apitypes.Error](t, rec).Code != "console_unavailable" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
```

Add to `internal/api/spa_test.go`, in the existing CSP test, an assertion that the header contains `connect-src 'self' wss://k12r.example.com` when the env's external URL is `https://k12r.example.com` (use the same helper that test already uses to build the server; if it builds the server without `ExternalURL` `https://k12r.example.com`, add a dedicated test that does).

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/api -run 'Console|CSP|SPA' -count=1`
Expected: FAIL to compile (`unknown field Console`).

- [ ] **Step 3: Implement.** `internal/api/console.go`:

```go
package api

import (
	"net/http"
	"net/url"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/agentapi"
	"github.com/lbernardo/k12r/internal/auth"
)

// Console serves a signed-in user's read-only requests to a cluster
// (*proxy.Handler).
type Console interface {
	ServeConsole(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, cluster, rest string)
}

// handleConsoleKube is GET /api/v1/clusters/{name}/kube/{path...}. The proxy
// applies the console policy, the cluster access check and the audit.
func (s *Server) handleConsoleKube(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !requireSession(w, id) {
		return
	}
	if s.cfg.Console == nil {
		writeError(w, http.StatusServiceUnavailable, "console_unavailable", "the console cannot reach clusters on this server")
		return
	}
	// A WebSocket handshake carries the session cookie but no CSRF header, so
	// only pages we served may open one.
	if agentapi.IsUpgrade(r.Header) && !s.allowedOrigin(r.Header.Get("Origin")) {
		writeError(w, http.StatusForbidden, "bad_origin", "terminals can only be opened from the k12r console")
		return
	}
	s.cfg.Console.ServeConsole(w, r, id.User, r.PathValue("name"), "/"+r.PathValue("path"))
}

// allowedOrigin: our own origin, or one of the extra origins the console is
// served from (the development server).
func (s *Server) allowedOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	if origin == originOf(s.cfg.ExternalURL) {
		return true
	}
	for _, raw := range s.cfg.WebAuthnOrigins {
		if u, err := url.Parse(raw); err == nil && origin == originOf(u) {
			return true
		}
	}
	return false
}

func originOf(u *url.URL) string { return u.Scheme + "://" + u.Host }
```

In `internal/api/server.go`: add to `Config`

```go
	// Console serves the web console's requests to clusters; nil disables them.
	Console Console
```

and the route next to the other cluster routes:

```go
	s.mux.HandleFunc("GET /api/v1/clusters/{name}/kube/{path...}", s.authenticated(s.handleConsoleKube))
```

In `internal/api/spa.go` the CSP is a constant `consoleCSP`; make it a function of the external URL. Replace the constant with

```go
// consoleCSP: scripts only from us; the one WebSocket target is the console's
// own host, because not every browser lets 'self' cover ws and wss.
func consoleCSP(external *url.URL) string {
	ws := "wss"
	if external.Scheme == "http" {
		ws = "ws"
	}
	return "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data:; font-src 'self'; connect-src 'self' " + ws + "://" + external.Host + "; " +
		"frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
}
```

keeping the other directives exactly as they are today (copy them from the existing constant, only `connect-src` changes), and set it with `h.Set("Content-Security-Policy", consoleCSP(s.cfg.ExternalURL))` at the existing use site (line 39).

In `internal/app/manager.go`, add `Console: kubeProxy,` to the `api.Config` literal.

- [ ] **Step 4: Run them to see them pass**

Run: `go test ./internal/api/... ./internal/proxy/... -count=1 && go build ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/api internal/app
git commit -m "feat(api): serve cluster reads and terminals to the console session"
```

---

### Task 3: End to end through the tunnel, and docs

**Files:**
- Create: `internal/integration/console_test.go`
- Modify: `README.md`

**Interfaces:**
- Consumes: `startManager`, `upsert`, `waitUntil`, `ns`, `s.web(t)`, `(*web).signIn/call`, and whatever `agent_tunnel_test.go` already does to connect an agent to a cluster: read `internal/integration/agent_tunnel_test.go` first and reuse its way of starting an agent against envtest.
- Produces: nothing for later tasks.

- [ ] **Step 1: Write the test.** In `internal/integration/console_test.go`, `TestConsoleKubeAccess`:
  1. Start the manager and an agent for a cluster the way `agent_tunnel_test.go` does (the agent talks to the same envtest API server).
  2. Create user `console-alice` with a password and a RolePermission that lets her `get,list` pods and `get,list` namespaces… use `clusterRoleRef: view` (envtest has the built-in `view` ClusterRole) on namespace `default`, directly assigned to her; wait until her `status.effectivePermissions` contains the cluster (as `management_test.go` does with `waitUntil`).
  3. Sign in through `s.web(t)` and `GET /api/v1/clusters/<cluster>/kube/api/v1/namespaces/default/pods` → expect 200 and a JSON `kind: PodList`.
  4. `GET …/kube/api/v1/namespaces/default/secrets` → expect 403 and `reason: Forbidden`.
  5. `GET …/kube/api/v1/namespaces/kube-system/pods` → expect 403 from the cluster (her RBAC is limited to `default`, which proves impersonation reaches the API server).
  6. Query the audit log as an admin (`GET /api/v1/audit?type=kube.request`) and check there is an event for `console-alice` with `details.via == "console"` for step 3 and one with `details.reason == "secrets_hidden"` for step 4. If the integration manager has no Postgres audit querier wired, assert through `startManager`'s audit recorder the way `access_test.go` does.

Use unique names (suffix from `time.Now().UnixNano()`) like `management_test.go`. If starting an agent in this test needs helper code that does not exist, build it from `agent_tunnel_test.go`; do not duplicate large blocks, extract a helper in that file if needed.

- [ ] **Step 2: Run it**

Run: `KUBEBUILDER_ASSETS=$(pwd)/bin/k8s/1.36.2-darwin-arm64 go test ./internal/integration -run TestConsoleKubeAccess -count=1 -v`
Expected: PASS.

- [ ] **Step 3: Document it.** In `README.md`, after the "Solicitações de acesso" section (Portuguese):

````markdown
### Acesso do console aos clusters

O console lê recursos, logs e abre terminais com a sessão do navegador, por
`GET /api/v1/clusters/<cluster>/kube/<caminho da API do Kubernetes>`. É a mesma
personificação, o mesmo RBAC e o mesmo audit do `kubectl` (eventos com
`details.via = "console"`). O que muda: só leitura (GET), nunca Secrets, nada de
`proxy`, e upgrades (WebSocket) só para `pods/exec` e só a partir do próprio
console (checagem de `Origin`). Para usar o dev server (`make web-dev`) como origem,
passe `--webauthn-origins http://localhost:5173` ao manager.
````

A flag é `--webauthn-origins` (ou `K12R_WEBAUTHN_ORIGINS`).

- [ ] **Step 4: Full check**

Run: `go build ./... && go vet ./internal/proxy/... ./internal/api/... ./internal/integration/... && go test ./internal/proxy/... ./internal/api/... -count=1`
Then `make test` once (envtest + Docker).
Expected: all PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/integration/console_test.go README.md
git commit -m "test(integration): read a cluster through the console route and document it"
```
