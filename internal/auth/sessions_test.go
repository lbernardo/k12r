package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/authtest"
)

func TestPGSessions(t *testing.T) {
	ctx := context.Background()
	clock := now
	s := &auth.PGSessions{Pool: db.Pool, TTL: time.Hour, Now: func() time.Time { return clock }}

	token, sess, err := s.Create(ctx, "alice", "10.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Username != "alice" || !sess.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("session = %+v", sess)
	}
	var stored string
	if err := db.Pool.QueryRow(ctx, `SELECT id FROM sessions WHERE username = 'alice'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == token {
		t.Fatal("the raw token must not be stored")
	}

	got, err := s.Lookup(ctx, token)
	if err != nil || got.Username != "alice" {
		t.Fatalf("Lookup = %+v, %v", got, err)
	}
	if _, err := s.Lookup(ctx, "unknown"); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("unknown token: %v", err)
	}

	clock = now.Add(2 * time.Hour)
	if _, err := s.Lookup(ctx, token); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("expired session must not be found: %v", err)
	}
	if n, err := s.DeleteExpired(ctx); err != nil || n != 1 {
		t.Fatalf("DeleteExpired = %d, %v", n, err)
	}

	clock = now
	token2, _, err := s.Create(ctx, "bob", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, token2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, token2); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("deleted session still found: %v", err)
	}
}

// testSessionListing runs the same checks against every SessionStore.
func testSessionListing(t *testing.T, s auth.SessionStore, setClock func(time.Time), prefix string) {
	t.Helper()
	ctx := context.Background()
	alice, bob := prefix+"alice", prefix+"bob"

	setClock(now)
	t1, _, err := s.Create(ctx, alice, "10.0.0.1", "browser-1")
	if err != nil {
		t.Fatal(err)
	}
	setClock(now.Add(time.Minute))
	t2, _, _ := s.Create(ctx, alice, "10.0.0.2", "browser-2")
	tb, _, _ := s.Create(ctx, bob, "10.0.0.3", "browser-3")

	list, err := s.List(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != auth.SessionID(t2) || list[1].ID != auth.SessionID(t1) {
		t.Fatalf("List = %+v, want t2 then t1", list)
	}
	if l := list[1]; l.Username != alice || l.SourceIP != "10.0.0.1" || l.UserAgent != "browser-1" ||
		!l.CreatedAt.Equal(now) || !l.ExpiresAt.After(now) {
		t.Fatalf("session info = %+v", l)
	}

	if ok, err := s.DeleteByID(ctx, alice, auth.SessionID(tb)); err != nil || ok {
		t.Fatalf("deleting another user's session = %v, %v", ok, err)
	}
	if ok, err := s.DeleteByID(ctx, alice, auth.SessionID(t1)); err != nil || !ok {
		t.Fatalf("DeleteByID = %v, %v", ok, err)
	}
	if _, err := s.Lookup(ctx, t1); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("deleted session still valid: %v", err)
	}

	if n, err := s.DeleteUser(ctx, alice); err != nil || n != 1 {
		t.Fatalf("DeleteUser = %d, %v", n, err)
	}
	if _, err := s.Lookup(ctx, t2); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("revoked session still valid: %v", err)
	}
	if _, err := s.Lookup(ctx, tb); err != nil {
		t.Fatalf("other users' sessions must survive: %v", err)
	}

	setClock(now.Add(48 * time.Hour))
	if list, _ := s.List(ctx, bob); len(list) != 0 {
		t.Fatalf("expired sessions listed: %+v", list)
	}
}

func TestPGSessionsListAndRevoke(t *testing.T) {
	clock := now
	s := &auth.PGSessions{Pool: db.Pool, TTL: time.Hour, Now: func() time.Time { return clock }}
	testSessionListing(t, s, func(t time.Time) { clock = t }, "list-")
}

func TestMemorySessionsListAndRevoke(t *testing.T) {
	m := authtest.NewMemorySessions()
	clock := now
	m.Now = func() time.Time { return clock }
	testSessionListing(t, m, func(t time.Time) { clock = t }, "")

	token, _, _ := m.Create(context.Background(), "carol", "", "")
	if got, err := m.Lookup(context.Background(), token); err != nil || got.Username != "carol" {
		t.Fatalf("Lookup = %+v, %v", got, err)
	}
}

func TestCSRFTokenIsBoundToSession(t *testing.T) {
	a, b := auth.CSRFToken("token-a"), auth.CSRFToken("token-b")
	if a == "" || a == b || a == auth.CSRFToken("token-b") || a != auth.CSRFToken("token-a") {
		t.Fatal("CSRF tokens must be deterministic per session and differ between sessions")
	}
}
