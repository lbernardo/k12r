package audit_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/k12r/k12r/internal/audit"
)

type fakeSink struct {
	mu      sync.Mutex
	batches [][]audit.Event
	err     error
}

func (s *fakeSink) Insert(_ context.Context, events []audit.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.batches = append(s.batches, append([]audit.Event(nil), events...))
	return nil
}

func (s *fakeSink) setErr(err error) { s.mu.Lock(); s.err = err; s.mu.Unlock() }

func (s *fakeSink) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, b := range s.batches {
		n += len(b)
	}
	return n
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestWriterBatchesAndFlushesOnStop(t *testing.T) {
	sink := &fakeSink{}
	w := audit.NewWriter(sink, audit.WriterOptions{BatchSize: 2, FlushInterval: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Start(ctx); close(done) }()

	for range 3 {
		w.Record(audit.Event{Type: audit.TypeKubeRequest, Username: "alice"})
	}
	eventually(t, "first full batch", func() bool { return sink.total() == 2 })
	cancel()
	<-done
	if sink.total() != 3 {
		t.Fatalf("events persisted = %d, want 3 (the partial batch must be flushed on stop)", sink.total())
	}
	if sink.batches[0][0].Time.IsZero() {
		t.Fatal("Record must stamp events without a time")
	}
}

func TestWriterFlushesOnInterval(t *testing.T) {
	sink := &fakeSink{}
	w := audit.NewWriter(sink, audit.WriterOptions{BatchSize: 100, FlushInterval: 20 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = w.Start(ctx) }()
	w.Record(audit.Event{Type: audit.TypeLogin})
	eventually(t, "interval flush", func() bool { return sink.total() == 1 })
}

func TestWriterDropsWhenBufferIsFull(t *testing.T) {
	w := audit.NewWriter(&fakeSink{}, audit.WriterOptions{BufferSize: 1})
	w.Record(audit.Event{Type: audit.TypeLogin})
	w.Record(audit.Event{Type: audit.TypeLogin}) // dropped, must not block
	if w.Healthy() {
		t.Fatal("a full buffer must report unhealthy")
	}
}

func TestWriterHealthFollowsSinkErrors(t *testing.T) {
	sink := &fakeSink{err: errors.New("db down")}
	w := audit.NewWriter(sink, audit.WriterOptions{BatchSize: 1, FlushInterval: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = w.Start(ctx) }()

	w.Record(audit.Event{Type: audit.TypeLogin})
	eventually(t, "unhealthy", func() bool { return !w.Healthy() })
	sink.setErr(nil)
	w.Record(audit.Event{Type: audit.TypeLogin})
	eventually(t, "healthy again", func() bool { return w.Healthy() })
}
