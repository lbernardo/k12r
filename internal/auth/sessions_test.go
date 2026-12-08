package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/k12r/k12r/internal/auth"
	"github.com/k12r/k12r/internal/auth/authtest"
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

func TestMemorySessionsMatchesContract(t *testing.T) {
	ctx := context.Background()
	m := authtest.NewMemorySessions()
	token, _, err := m.Create(ctx, "alice", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Lookup(ctx, token); err != nil || got.Username != "alice" {
		t.Fatalf("Lookup = %+v, %v", got, err)
	}
	_ = m.Delete(ctx, token)
	if _, err := m.Lookup(ctx, token); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("deleted: %v", err)
	}
}

func TestCSRFTokenIsBoundToSession(t *testing.T) {
	a, b := auth.CSRFToken("token-a"), auth.CSRFToken("token-b")
	if a == "" || a == b || a == auth.CSRFToken("token-b") || a != auth.CSRFToken("token-a") {
		t.Fatal("CSRF tokens must be deterministic per session and differ between sessions")
	}
}
