package audit_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/store"
	"github.com/lbernardo/k12r/internal/store/storetest"
)

var db *store.Store

func TestMain(m *testing.M) {
	s, stop, err := storetest.Start(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	db = s
	code := m.Run()
	stop()
	os.Exit(code)
}

func TestPGSinkInsertsAndPruneJobDeletesOldEvents(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	err := audit.PGSink{Pool: db.Pool}.Insert(ctx, []audit.Event{
		{Time: now.Add(-100 * 24 * time.Hour), Type: audit.TypeKubeRequest, Username: "old"},
		{
			Time: now, Type: audit.TypeKubeRequest, Username: "alice", Groups: []string{"devs"},
			Cluster: "dev", Verb: "list", Resource: "pods", Namespace: "team-a", StatusCode: 200,
			Latency: 42 * time.Millisecond, SourceIP: "10.0.0.1", RequestID: "r1",
			Details: map[string]any{"path": "/api/v1/namespaces/team-a/pods"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var groups []string
	var latency int32
	var path string
	err = db.Pool.QueryRow(ctx,
		`SELECT groups, latency_ms, details->>'path' FROM audit_events WHERE request_id = 'r1'`).
		Scan(&groups, &latency, &path)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0] != "devs" || latency != 42 || path != "/api/v1/namespaces/team-a/pods" {
		t.Fatalf("stored row: groups=%v latency=%d path=%q", groups, latency, path)
	}

	deleted, err := audit.PruneJob(db.Pool, 90*24*time.Hour, func() time.Time { return now })(ctx)
	if err != nil || deleted != 1 {
		t.Fatalf("PruneJob deleted %d (err %v), want 1", deleted, err)
	}
}
