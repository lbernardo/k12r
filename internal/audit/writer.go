package audit

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	droppedEvents = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "k12r_audit_events_dropped_total",
		Help: "Audit events dropped because the buffer was full.",
	})
	writeFailures = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "k12r_audit_write_failures_total",
		Help: "Failed attempts to persist a batch of audit events.",
	})
)

func init() {
	metrics.Registry.MustRegister(droppedEvents, writeFailures)
}

// Sink persists batches of events.
type Sink interface {
	Insert(ctx context.Context, events []Event) error
}

// WriterOptions tunes the Writer; zero values take the defaults.
type WriterOptions struct {
	BufferSize    int           // default 10000
	BatchSize     int           // default 500
	FlushInterval time.Duration // default 1s
	Now           func() time.Time
	Log           logr.Logger
}

// Writer buffers events in memory and persists them in batches. Recording never
// blocks the caller: when the buffer is full the event is dropped and counted
// (fail-open). A batch that fails to persist is retried on every flush
// interval. Healthy reports whether events are currently being persisted.
type Writer struct {
	sink    Sink
	opts    WriterOptions
	events  chan Event
	failing atomic.Bool
}

func NewWriter(sink Sink, o WriterOptions) *Writer {
	if o.BufferSize <= 0 {
		o.BufferSize = 10000
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 500
	}
	if o.FlushInterval <= 0 {
		o.FlushInterval = time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log.GetSink() == nil {
		o.Log = logr.Discard()
	}
	return &Writer{sink: sink, opts: o, events: make(chan Event, o.BufferSize)}
}

func (w *Writer) Record(e Event) {
	if e.Time.IsZero() {
		e.Time = w.opts.Now()
	}
	select {
	case w.events <- e:
	default:
		droppedEvents.Inc()
		w.opts.Log.Error(nil, "Dropped audit event because the buffer is full", "type", e.Type, "user", e.Username)
	}
}

// Healthy is false while the last write failed or the buffer is full.
func (w *Writer) Healthy() bool {
	return !w.failing.Load() && len(w.events) < cap(w.events)
}

func (w *Writer) NeedLeaderElection() bool { return false }

func (w *Writer) Start(ctx context.Context) error {
	t := time.NewTicker(w.opts.FlushInterval)
	defer t.Stop()
	batch := make([]Event, 0, w.opts.BatchSize)
	flush := func(fctx context.Context) {
		if len(batch) == 0 {
			return
		}
		if err := w.sink.Insert(fctx, batch); err != nil {
			w.failing.Store(true)
			writeFailures.Inc()
			w.opts.Log.Error(err, "Failed to write audit events; will retry", "count", len(batch))
			// Keep the batch for the next tick, bounded by the buffer size:
			// the oldest events are dropped first.
			if extra := len(batch) - w.opts.BufferSize; extra > 0 {
				droppedEvents.Add(float64(extra))
				batch = append(batch[:0], batch[extra:]...)
			}
			return
		}
		w.failing.Store(false)
		batch = batch[:0]
	}
	for {
		select {
		case e := <-w.events:
			batch = append(batch, e)
			// While failing, retries only happen on the ticker.
			if len(batch) >= w.opts.BatchSize && !w.failing.Load() {
				flush(ctx)
			}
		case <-t.C:
			flush(ctx)
		case <-ctx.Done():
			drainCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for {
				select {
				case e := <-w.events:
					batch = append(batch, e)
					if len(batch) >= w.opts.BatchSize {
						flush(drainCtx)
					}
				default:
					flush(drainCtx)
					return nil
				}
			}
		}
	}
}
