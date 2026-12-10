package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lbernardo/k12r/internal/store"
)

func TestJanitorRunsEveryJobEvenWhenOneFails(t *testing.T) {
	var ran []string
	j := &store.Janitor{Jobs: map[string]func(context.Context) (int64, error){
		"a": func(context.Context) (int64, error) { ran = append(ran, "a"); return 0, errors.New("boom") },
		"b": func(context.Context) (int64, error) { ran = append(ran, "b"); return 3, nil },
	}}
	j.RunOnce(context.Background())
	if len(ran) != 2 || ran[0] != "a" || ran[1] != "b" {
		t.Fatalf("jobs ran = %v, want [a b] in name order", ran)
	}
	if !j.NeedLeaderElection() {
		t.Fatal("cleanup must run on the leader only")
	}
}
