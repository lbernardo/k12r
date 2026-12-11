package settings_test

import (
	"context"
	"strings"
	"testing"

	"github.com/lbernardo/k12r/internal/settings"
	"github.com/lbernardo/k12r/internal/store/storetest"
)

type doc struct {
	Name   string `json:"name"`
	Secret string `json:"secret"`
}

func newStore(t *testing.T, b settings.Backend, secret string) *settings.Store {
	t.Helper()
	key, err := settings.DeriveKey([]byte(secret), "test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := settings.New(b, key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func exerciseBackend(t *testing.T, b settings.Backend) {
	t.Helper()
	ctx := context.Background()
	s := newStore(t, b, "ca-key")
	var d doc
	if found, err := s.Get(ctx, "x", &d); err != nil || found {
		t.Fatalf("missing key: found=%v err=%v", found, err)
	}
	if err := s.Put(ctx, "x", doc{Name: "one"}, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "x", doc{Name: "two"}, "bob"); err != nil {
		t.Fatal(err)
	}
	found, err := s.Get(ctx, "x", &d)
	if err != nil || !found || d.Name != "two" {
		t.Fatalf("get: %v %v %+v", found, err, d)
	}
	e, _, _ := s.Entry(ctx, "x")
	if e.UpdatedBy != "bob" || e.UpdatedAt.IsZero() {
		t.Fatalf("entry metadata: %+v", e)
	}
	if err := s.Delete(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "x"); err != nil {
		t.Fatalf("deleting twice: %v", err)
	}
	if found, _ := s.Get(ctx, "x", &d); found {
		t.Fatal("still there after delete")
	}
}

func TestMemoryBackend(t *testing.T) { exerciseBackend(t, &settings.MemoryBackend{}) }

func TestPGBackend(t *testing.T) {
	if testing.Short() {
		t.Skip("requires Docker")
	}
	db, stop, err := storetest.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	exerciseBackend(t, settings.PGBackend{Pool: db.Pool})
}

func TestSealRoundTrip(t *testing.T) {
	s := newStore(t, &settings.MemoryBackend{}, "ca-key")
	a, err := s.Seal("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.Seal("hunter2")
	if a == b || strings.Contains(a, "hunter2") {
		t.Fatalf("sealed values must be randomized and opaque: %q %q", a, b)
	}
	if got, err := s.Open(a); err != nil || got != "hunter2" {
		t.Fatalf("open: %q %v", got, err)
	}
}

func TestOpenRejectsOtherKeyAndGarbage(t *testing.T) {
	a := newStore(t, &settings.MemoryBackend{}, "key-a")
	b := newStore(t, &settings.MemoryBackend{}, "key-b")
	sealed, _ := a.Seal("v")
	if _, err := b.Open(sealed); err == nil {
		t.Fatal("a different key must not open the value")
	}
	for _, bad := range []string{"", "plain", "enc:v1:!!!", "enc:v1:AAAA"} {
		if _, err := a.Open(bad); err == nil {
			t.Errorf("Open(%q) succeeded", bad)
		}
	}
}

func TestNoKey(t *testing.T) {
	s, err := settings.New(&settings.MemoryBackend{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Seal("v"); err != settings.ErrNoKey {
		t.Fatalf("seal without key: %v", err)
	}
	if _, err := settings.DeriveKey(nil, "x"); err == nil {
		t.Fatal("empty secret must be refused")
	}
}
