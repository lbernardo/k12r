package auth_test

import (
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/auth"
)

func TestLimiter(t *testing.T) {
	l := auth.NewLimiter(3, time.Minute)
	for i := range 3 {
		if l.Blocked("alice", now) {
			t.Fatalf("blocked after %d failures", i)
		}
		l.Fail("alice", now)
	}
	if !l.Blocked("alice", now.Add(30*time.Second)) {
		t.Fatal("not blocked after 3 failures")
	}
	if l.Blocked("bob", now) {
		t.Fatal("keys must be independent")
	}
	if l.Blocked("alice", now.Add(time.Minute)) {
		t.Fatal("still blocked after the window")
	}
	for range 3 {
		l.Fail("alice", now.Add(time.Minute))
	}
	l.Reset("alice")
	if l.Blocked("alice", now.Add(time.Minute)) {
		t.Fatal("still blocked after Reset")
	}
}
