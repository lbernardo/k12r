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
	f.handler.ServeConsole(rec, r, &u, cluster, r.URL.Path[len("/api/v1/clusters/"+cluster+"/kube"):])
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
		{"legacy watch path", "/api/v1/watch/namespaces/a/secrets", nil, "secrets_hidden"},
		{"legacy watch path of a group", "/apis/example.com/v1/watch/namespaces/a/secrets", nil, "secrets_hidden"},
		{"legacy watch all secrets", "/api/v1/watch/secrets", nil, "secrets_hidden"},
		{"legacy watch pod proxy", "/api/v1/watch/namespaces/a/pods/p/proxy", nil, "proxy_denied"},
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
	for _, rest := range []string{"/version", "/api", "/apis", "/api/v1", "/apis/apps/v1", "/api/v1/namespaces", "/api/v1/namespaces/a/pods/p/log", "/api/v1/watch/namespaces/a/pods"} {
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
