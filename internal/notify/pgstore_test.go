package notify

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/store/storetest"
)

func TestPGStoreRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("requires Docker")
	}
	ctx := context.Background()
	db, stop, err := storetest.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	s := PGStore{Pool: db.Pool}

	c := Channel{ID: "ch_1", Name: "mail", Kind: KindEmail, Enabled: true, Events: []EventType{EventCreated, EventExpired},
		Config: Config{Host: "smtp.acme.com", Port: 587, TLS: TLSStartTLS, From: "k12r@acme.com", To: []string{"a@acme.com"}}, Sealed: []byte{1, 2, 3}}
	if err := s.Create(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Create(ctx, Channel{ID: "ch_2", Name: "mail", Kind: KindSlack, Events: []EventType{EventCreated}}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("duplicate name: %v", err)
	}
	got, err := s.Get(ctx, "ch_1")
	if err != nil || got.Config.Host != "smtp.acme.com" || len(got.Events) != 2 || string(got.Sealed) != "\x01\x02\x03" || got.Status.LastOK != nil {
		t.Fatalf("got %+v err=%v", got, err)
	}
	now, ok := time.Now().UTC(), false
	if err := s.SetStatus(ctx, "ch_1", Status{LastAttemptAt: &now, LastOK: &ok, LastError: "boom", LastEvent: "request.created"}); err != nil {
		t.Fatal(err)
	}
	c.Name, c.Enabled = "mail2", false
	if err := s.Update(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(ctx, "ch_1")
	if got.Name != "mail2" || got.Enabled || got.Status.LastError != "boom" || got.Status.LastOK == nil || *got.Status.LastOK {
		t.Fatalf("after update %+v", got)
	}
	if list, _ := s.List(ctx); len(list) != 1 {
		t.Fatalf("list = %d", len(list))
	}
	if err := s.Delete(ctx, "ch_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "ch_1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}
