// Package authtest provides in-memory test doubles for package auth.
package authtest

import (
	"context"
	"sync"
	"time"

	"github.com/k12r/k12r/internal/auth"
)

// MemorySessions is an in-memory auth.SessionStore.
type MemorySessions struct {
	mu       sync.Mutex
	sessions map[string]auth.Session
	Now      func() time.Time
}

func NewMemorySessions() *MemorySessions {
	return &MemorySessions{sessions: map[string]auth.Session{}, Now: time.Now}
}

func (m *MemorySessions) Create(_ context.Context, username, _, _ string) (string, auth.Session, error) {
	token, err := auth.NewToken()
	if err != nil {
		return "", auth.Session{}, err
	}
	s := auth.Session{Username: username, ExpiresAt: m.Now().Add(auth.DefaultSessionTTL)}
	m.mu.Lock()
	m.sessions[token] = s
	m.mu.Unlock()
	return token, s, nil
}

func (m *MemorySessions) Lookup(_ context.Context, token string) (auth.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[token]
	if !ok || !m.Now().Before(s.ExpiresAt) {
		return auth.Session{}, auth.ErrSessionNotFound
	}
	return s, nil
}

func (m *MemorySessions) Delete(_ context.Context, token string) error {
	m.mu.Lock()
	delete(m.sessions, token)
	m.mu.Unlock()
	return nil
}

// Count is the number of stored sessions.
func (m *MemorySessions) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}
