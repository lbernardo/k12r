package store

import (
	"context"
	"slices"
	"time"

	"github.com/go-logr/logr"
)

// Janitor runs cleanup jobs (audit retention, expired sessions) periodically.
// It implements manager.Runnable and runs on the leader only.
type Janitor struct {
	Interval time.Duration // default 1h
	Jobs     map[string]func(ctx context.Context) (int64, error)
	Log      logr.Logger
}

func (j *Janitor) NeedLeaderElection() bool { return true }

func (j *Janitor) Start(ctx context.Context) error {
	interval := j.Interval
	if interval <= 0 {
		interval = time.Hour
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		j.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// RunOnce runs every job once, in name order; a failing job does not stop the others.
func (j *Janitor) RunOnce(ctx context.Context) {
	log := j.Log
	if log.GetSink() == nil {
		log = logr.Discard()
	}
	names := make([]string, 0, len(j.Jobs))
	for name := range j.Jobs {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		n, err := j.Jobs[name](ctx)
		if err != nil {
			log.Error(err, "Cleanup job failed", "job", name)
			continue
		}
		if n > 0 {
			log.Info("Cleanup job removed rows", "job", name, "rows", n)
		}
	}
}
