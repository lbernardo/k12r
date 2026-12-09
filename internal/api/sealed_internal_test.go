package api

import (
	"testing"
	"time"
)

func TestSealedValues(t *testing.T) {
	clock := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	aead, err := newAEAD()
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: Config{Now: func() time.Time { return clock }}, aead: aead}
	type payload struct {
		User string `json:"u"`
	}

	v, err := s.seal("mfa", payload{User: "alice"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var got payload
	if err := s.unseal("mfa", v, &got); err != nil || got.User != "alice" {
		t.Fatalf("unseal = %+v, %v", got, err)
	}
	if err := s.unseal("oidc", v, &got); err == nil {
		t.Fatal("a value sealed for one purpose must not open for another")
	}
	// Change a character in the middle: the last base64 character may carry
	// unused bits, so changing it could decode to the same bytes.
	b := []byte(v)
	if mid := len(b) / 2; b[mid] == 'A' {
		b[mid] = 'B'
	} else {
		b[mid] = 'A'
	}
	if err := s.unseal("mfa", string(b), &got); err == nil {
		t.Fatal("tampered value accepted")
	}
	otherKey, _ := newAEAD()
	other := &Server{cfg: s.cfg, aead: otherKey}
	if err := other.unseal("mfa", v, &got); err == nil {
		t.Fatal("value opened with another key")
	}
	clock = clock.Add(2 * time.Minute)
	if err := s.unseal("mfa", v, &got); err == nil {
		t.Fatal("expired value accepted")
	}
}
