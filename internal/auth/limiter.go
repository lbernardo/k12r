package auth

import (
	"sync"
	"time"
)

// Limiter counts failures per key (user name, IP) in fixed time windows. It
// lives in memory: the manager runs a single replica.
type Limiter struct {
	maxFailures int
	window      time.Duration

	mu      sync.Mutex
	entries map[string]limiterEntry
}

type limiterEntry struct {
	count int
	start time.Time
}

const limiterPruneAt = 10000

func NewLimiter(maxFailures int, window time.Duration) *Limiter {
	return &Limiter{maxFailures: maxFailures, window: window, entries: map[string]limiterEntry{}}
}

func (l *Limiter) active(e limiterEntry, now time.Time) bool {
	return now.Before(e.start.Add(l.window))
}

// Blocked reports whether key reached the failure limit in the current window.
func (l *Limiter) Blocked(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	return ok && l.active(e, now) && e.count >= l.maxFailures
}

// Fail counts a failure for key.
func (l *Limiter) Fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok || !l.active(e, now) {
		e = limiterEntry{start: now}
	}
	e.count++
	l.entries[key] = e
	if len(l.entries) > limiterPruneAt {
		for k, v := range l.entries {
			if !l.active(v, now) {
				delete(l.entries, k)
			}
		}
	}
}

// Reset forgets the failures of key, after a successful sign-in.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}
