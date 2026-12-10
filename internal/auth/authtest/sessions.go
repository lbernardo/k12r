// Package authtest provides in-memory test doubles for package auth.
package authtest

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/lbernardo/k12r/internal/auth"
)

// MemorySessions is an in-memory auth.SessionStore.
type MemorySessions struct {
	mu       sync.Mutex
	sessions map[string]auth.SessionInfo // by token
	Now      func() time.Time
}

func NewMemorySessions() *MemorySessions {
	return &MemorySessions{sessions: map[string]auth.SessionInfo{}, Now: time.Now}
}

func (m *MemorySessions) Create(_ context.Context, username, sourceIP, userAgent string) (string, auth.Session, error) {
	token, err := auth.NewToken()
	if err != nil {
		return "", auth.Session{}, err
	}
	now := m.Now()
	info := auth.SessionInfo{
		ID: auth.SessionID(token), Username: username, CreatedAt: now, LastSeenAt: now,
		ExpiresAt: now.Add(auth.DefaultSessionTTL), SourceIP: sourceIP, UserAgent: userAgent,
	}
	m.mu.Lock()
	m.sessions[token] = info
	m.mu.Unlock()
	return token, auth.Session{Username: username, ExpiresAt: info.ExpiresAt}, nil
}

func (m *MemorySessions) Lookup(_ context.Context, token string) (auth.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[token]
	if !ok || !m.Now().Before(s.ExpiresAt) {
		return auth.Session{}, auth.ErrSessionNotFound
	}
	return auth.Session{Username: s.Username, ExpiresAt: s.ExpiresAt}, nil
}

func (m *MemorySessions) Delete(_ context.Context, token string) error {
	m.mu.Lock()
	delete(m.sessions, token)
	m.mu.Unlock()
	return nil
}

func (m *MemorySessions) List(_ context.Context, username string) ([]auth.SessionInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	var out []auth.SessionInfo
	for _, s := range m.sessions {
		if s.Username == username && now.Before(s.ExpiresAt) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b auth.SessionInfo) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (m *MemorySessions) DeleteByID(_ context.Context, username, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for token, s := range m.sessions {
		if s.ID == id && s.Username == username {
			delete(m.sessions, token)
			return true, nil
		}
	}
	return false, nil
}

func (m *MemorySessions) DeleteUser(_ context.Context, username string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for token, s := range m.sessions {
		if s.Username == username {
			delete(m.sessions, token)
			n++
		}
	}
	return n, nil
}

// Count is the number of stored sessions.
func (m *MemorySessions) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}
