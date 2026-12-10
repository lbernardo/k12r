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
		// The mux has no route for writes, so the catch-all answers (404 for /api/).
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", m, rec.Code)
		}
	}
	if len(fc.calls) != 1 {
		t.Fatalf("a write reached the proxy: %+v", fc.calls)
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
