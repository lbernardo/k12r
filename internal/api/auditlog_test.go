package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
)

type fakeAuditLog struct {
	mu     sync.Mutex
	last   audit.Filter
	events []audit.StoredEvent
}

func (f *fakeAuditLog) Query(_ context.Context, flt audit.Filter) (audit.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.last = flt
	if flt.Cursor == "bad" {
		return audit.Page{}, audit.ErrBadCursor
	}
	return audit.Page{Events: f.events, Next: "n1"}, nil
}

func (f *fakeAuditLog) Get(_ context.Context, id int64) (audit.StoredEvent, error) {
	for _, e := range f.events {
		if e.ID == id {
			return e, nil
		}
	}
	return audit.StoredEvent{}, audit.ErrEventNotFound
}

func TestAuditQuery(t *testing.T) {
	log := &fakeAuditLog{events: []audit.StoredEvent{
		{ID: 7, Event: audit.Event{Time: now, Type: audit.TypeLogin, Username: "alice", Latency: 3 * time.Millisecond}},
		{ID: 8, Event: audit.Event{Time: now, Type: audit.TypeLogin, Username: "root"}},
	}}
	e := newEnv(t, func(c *api.Config) { c.AuditLog = log })
	get := func(user, path string) *httptest.ResponseRecorder {
		return e.do(asCert(httptest.NewRequest("GET", path, nil), user))
	}

	rec := get("vera", "/api/v1/audit?user=root&cluster=dev&type=kube.request&verb=delete&resource=pods&namespace=a&status=4xx&since=2026-12-01T00:00:00Z&until=2026-12-09T00:00:00Z&limit=10&cursor=c1")
	page := decode[apitypes.AuditPage](t, rec)
	if rec.Code != http.StatusOK || len(page.Items) != 2 || page.Next != "n1" || page.Items[0].ID != 7 ||
		page.Items[0].LatencyMs != 3 || page.Items[0].Groups == nil || page.Items[0].Details == nil {
		t.Fatalf("page: %d %+v", rec.Code, page)
	}
	want := audit.Filter{
		Username: "root", Cluster: "dev", Type: "kube.request", Verb: "delete", Resource: "pods", Namespace: "a",
		StatusMin: 400, StatusMax: 499, Since: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Until: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), Limit: 10, Cursor: "c1",
	}
	if diff := cmp.Diff(want, log.last); diff != "" {
		t.Fatalf("filter (-want +got):\n%s", diff)
	}
	if get("vera", "/api/v1/audit?status=403"); log.last.StatusMin != 403 || log.last.StatusMax != 403 {
		t.Fatalf("exact status: %+v", log.last)
	}

	if get("alice", "/api/v1/audit?user=root"); log.last.Username != "alice" {
		t.Fatalf("a user without role must only query their own events: %+v", log.last)
	}
	for _, q := range []string{"status=4x", "status=700", "since=yesterday", "limit=0", "limit=500", "cursor=bad"} {
		if rec := get("vera", "/api/v1/audit?"+q); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}

	if rec := get("alice", "/api/v1/audit/7"); rec.Code != http.StatusOK || decode[apitypes.AuditEvent](t, rec).Username != "alice" {
		t.Fatalf("own event: %d", rec.Code)
	}
	if rec := get("alice", "/api/v1/audit/8"); rec.Code != http.StatusNotFound {
		t.Fatalf("someone else's event: %d", rec.Code)
	}
	if rec := get("vera", "/api/v1/audit/8"); rec.Code != http.StatusOK {
		t.Fatalf("viewer: %d", rec.Code)
	}
	if rec := get("vera", "/api/v1/audit/99"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", rec.Code)
	}
	if rec := get("vera", "/api/v1/audit/abc"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", rec.Code)
	}
}

func TestAuditQueryUnavailable(t *testing.T) {
	e := newEnv(t)
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/audit", nil), "vera")); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no querier: %d", rec.Code)
	}
}
