package backup_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/backup"
	"github.com/lbernardo/k12r/internal/store/storetest"
)

func TestDatabaseRoundTrip(t *testing.T) {
	ctx := context.Background()
	db, stop, err := storetest.Start(ctx)
	if err != nil {
		t.Skipf("PostgreSQL is not available: %v", err)
	}
	defer stop()

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO audit_events (type, username, groups, details) VALUES
		('auth.login', 'alice', '{devs,"ops team"}', '{"a": "x,\"y\"\nz"}'), ('crd.create', 'bob', '{}', '{}')`)
	exec(`INSERT INTO sessions (id, username, expires_at) VALUES ('s1', 'alice', now() + interval '1 hour')`)
	exec(`INSERT INTO tunnel_routes (cluster, replica) VALUES ('prod', 'r1')`)

	var buf bytes.Buffer
	m, err := backup.Build(ctx, backup.Source{DB: db.Pool, Reader: seededClient(t), Namespace: ns}, "", time.Now(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	// Every table is backed up, including the ones other features add (settings,
	// notification channels), except the per-replica tunnel routes.
	have := map[string]bool{}
	for _, tb := range m.Tables {
		have[tb] = true
	}
	if !have["audit_events"] || !have["sessions"] || have["tunnel_routes"] || m.Schema == 0 {
		t.Fatalf("unexpected tables in %+v", m)
	}

	// Disaster: the data changes after the backup.
	exec(`DELETE FROM audit_events`)
	exec(`INSERT INTO audit_events (type, username) VALUES ('later', 'mallory')`)
	exec(`DELETE FROM sessions`)

	a, err := backup.Open(&buf, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	if err := backup.Restore(ctx, a, backup.RestoreOptions{DB: db.Pool}); err != nil {
		t.Fatal(err)
	}
	var n int
	var groups []string
	var details string
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audit_events has %d rows (%v), want 2", n, err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT groups, details::text FROM audit_events WHERE username = 'alice'`).Scan(&groups, &details); err != nil ||
		len(groups) != 2 || groups[1] != "ops team" {
		t.Fatalf("row not restored faithfully: %v %v", groups, err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE id = 's1'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("session not restored: %d %v", n, err)
	}
	// The sequence continues after the restored rows.
	exec(`INSERT INTO audit_events (type, username) VALUES ('after', 'carol')`)
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("insert after restore failed: %d %v", n, err)
	}

	// A different schema version is refused unless forced.
	a.Manifest.Schema++
	if err := backup.Restore(ctx, a, backup.RestoreOptions{DB: db.Pool}); err == nil {
		t.Fatal("restore across schema versions must need --force")
	}
	if err := backup.Restore(ctx, a, backup.RestoreOptions{DB: db.Pool, Force: true}); err != nil {
		t.Fatal(err)
	}
}
