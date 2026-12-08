package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const DefaultSessionTTL = 12 * time.Hour

var ErrSessionNotFound = errors.New("session not found or expired")

// Session is a browser login.
type Session struct {
	Username  string
	ExpiresAt time.Time
}

// SessionInfo describes a stored session without its token.
type SessionInfo struct {
	ID         string
	Username   string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
	SourceIP   string
	UserAgent  string
}

// SessionStore keeps browser sessions; tokens are opaque bearer secrets.
type SessionStore interface {
	Create(ctx context.Context, username, sourceIP, userAgent string) (token string, s Session, err error)
	Lookup(ctx context.Context, token string) (Session, error)
	Delete(ctx context.Context, token string) error
	// List returns the user's unexpired sessions, newest first.
	List(ctx context.Context, username string) ([]SessionInfo, error)
	// DeleteByID deletes one of the user's sessions; false when there is none.
	DeleteByID(ctx context.Context, username, id string) (bool, error)
	// DeleteUser deletes every session of the user.
	DeleteUser(ctx context.Context, username string) (int64, error)
}

// NewToken returns 32 random bytes, base64url-encoded.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// SessionID is the public identifier of a session: the SHA-256 of its token.
func SessionID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CSRFToken derives the anti-CSRF token of a session.
func CSRFToken(sessionToken string) string {
	sum := sha256.Sum256([]byte("k12r-csrf:" + sessionToken))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// PGSessions stores sessions in PostgreSQL, keyed by the SHA-256 of the token.
type PGSessions struct {
	Pool *pgxpool.Pool
	TTL  time.Duration
	Now  func() time.Time
}

func (s *PGSessions) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *PGSessions) Create(ctx context.Context, username, sourceIP, userAgent string) (string, Session, error) {
	token, err := NewToken()
	if err != nil {
		return "", Session{}, err
	}
	ttl := s.TTL
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	now := s.now()
	sess := Session{Username: username, ExpiresAt: now.Add(ttl)}
	_, err = s.Pool.Exec(ctx,
		`INSERT INTO sessions (id, username, created_at, expires_at, last_seen_at, source_ip, user_agent)
		 VALUES ($1, $2, $3, $4, $3, $5, $6)`,
		SessionID(token), username, now, sess.ExpiresAt, sourceIP, userAgent)
	if err != nil {
		return "", Session{}, fmt.Errorf("create session: %w", err)
	}
	return token, sess, nil
}

func (s *PGSessions) Lookup(ctx context.Context, token string) (Session, error) {
	now := s.now()
	id := SessionID(token)
	var sess Session
	err := s.Pool.QueryRow(ctx,
		`SELECT username, expires_at FROM sessions WHERE id = $1 AND expires_at > $2`, id, now).
		Scan(&sess.Username, &sess.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrSessionNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("lookup session: %w", err)
	}
	_, _ = s.Pool.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`, id, now)
	return sess, nil
}

func (s *PGSessions) Delete(ctx context.Context, token string) error {
	if _, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, SessionID(token)); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (s *PGSessions) List(ctx context.Context, username string) ([]SessionInfo, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id, username, created_at, expires_at, last_seen_at, source_ip, user_agent
		 FROM sessions WHERE username = $1 AND expires_at > $2 ORDER BY created_at DESC, id`,
		username, s.now())
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SessionInfo, error) {
		var i SessionInfo
		err := row.Scan(&i.ID, &i.Username, &i.CreatedAt, &i.ExpiresAt, &i.LastSeenAt, &i.SourceIP, &i.UserAgent)
		return i, err
	})
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	return out, nil
}

func (s *PGSessions) DeleteByID(ctx context.Context, username, id string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1 AND username = $2`, id, username)
	if err != nil {
		return false, fmt.Errorf("delete session: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (s *PGSessions) DeleteUser(ctx context.Context, username string) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE username = $1`, username)
	if err != nil {
		return 0, fmt.Errorf("delete sessions of %s: %w", username, err)
	}
	return tag.RowsAffected(), nil
}

// DeleteExpired removes expired sessions; meant for store.Janitor.
func (s *PGSessions) DeleteExpired(ctx context.Context) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= $1`, s.now())
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return tag.RowsAffected(), nil
}
