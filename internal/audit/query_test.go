package audit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/audit"
)

func TestPGQuerierFiltersAndPages(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	var events []audit.Event
	for i := range 5 {
		events = append(events, audit.Event{
			Time: base.Add(time.Duration(i) * time.Minute), Type: audit.TypeKubeRequest,
			Username: "q-alice", Cluster: "q-dev", Verb: "get", StatusCode: 200,
		})
	}
	events = append(events, audit.Event{
		Time: base, Type: audit.TypeKubeRequest, Username: "q-bob", Groups: []string{"ops"}, Cluster: "q-prod",
		Verb: "delete", Resource: "pods", StatusCode: 403, Latency: 7 * time.Millisecond, Details: map[string]any{"path": "/x"},
	})
	if err := (audit.PGSink{Pool: db.Pool}).Insert(ctx, events); err != nil {
		t.Fatal(err)
	}
	q := audit.PGQuerier{Pool: db.Pool}

	var seen []time.Time
	cursor := ""
	for page := 0; ; page++ {
		p, err := q.Query(ctx, audit.Filter{Username: "q-alice", Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Events) > 2 || page > 3 {
			t.Fatalf("page %d has %d events", page, len(p.Events))
		}
		for _, e := range p.Events {
			seen = append(seen, e.Time)
		}
		if p.Next == "" {
			break
		}
		cursor = p.Next
	}
	if len(seen) != 5 || !seen[0].Equal(base.Add(4*time.Minute)) || !seen[4].Equal(base) {
		t.Fatalf("pages returned %v", seen)
	}

	p, err := q.Query(ctx, audit.Filter{Cluster: "q-prod", StatusMin: 400, StatusMax: 499})
	if err != nil || len(p.Events) != 1 || p.Next != "" {
		t.Fatalf("status filter = %+v, %v", p, err)
	}
	bob := p.Events[0]
	if bob.Username != "q-bob" || bob.Groups[0] != "ops" || bob.Latency != 7*time.Millisecond || bob.Details["path"] != "/x" {
		t.Fatalf("event = %+v", bob)
	}
	if p, _ := q.Query(ctx, audit.Filter{Username: "q-alice", Since: base.Add(3 * time.Minute)}); len(p.Events) != 2 {
		t.Fatalf("since filter: %d events", len(p.Events))
	}
	if p, _ := q.Query(ctx, audit.Filter{Username: "q-alice", Until: base.Add(time.Minute)}); len(p.Events) != 1 {
		t.Fatalf("until filter: %d events", len(p.Events))
	}

	got, err := q.Get(ctx, bob.ID)
	if err != nil || got.Resource != "pods" || got.Verb != "delete" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := q.Get(ctx, -1); !errors.Is(err, audit.ErrEventNotFound) {
		t.Fatalf("Get(-1): %v", err)
	}
	if _, err := q.Query(ctx, audit.Filter{Cursor: "%%%"}); !errors.Is(err, audit.ErrBadCursor) {
		t.Fatalf("bad cursor: %v", err)
	}
}
