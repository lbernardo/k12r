package proxy_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/audit"
)

// A client that goes away mid-request (a page navigated away, kubectl hit
// Ctrl-C) is not a failure of the cluster: it must not be audited as a 502.
func TestProxyAuditsAClientThatCancelsAsCancelled(t *testing.T) {
	f := newFixture(t)
	started := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	t.Cleanup(slow.Close)
	u, _ := url.Parse(slow.URL)
	f.handler.Tunnels = tunnels{"dev": u}

	ctx, cancel := context.WithCancel(context.Background())
	r := asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/namespaces/team-a/pods/web", nil).WithContext(ctx), "alice")
	done := make(chan *httptest.ResponseRecorder)
	go func() { done <- f.serve(r) }()
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the proxy did not return after the client cancelled")
	}

	events := f.audit.all()
	ev := events[len(events)-1]
	if ev.Type != audit.TypeKubeRequest || ev.Verb != "get" {
		t.Fatalf("last event = %+v", ev)
	}
	if ev.StatusCode != 499 {
		t.Fatalf("a cancelled request is audited with status %d, want 499", ev.StatusCode)
	}
}
