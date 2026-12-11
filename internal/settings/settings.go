// Package settings stores runtime configuration edited from the console, one
// JSON document per key, in the settings table. Secret fields are encrypted
// at rest with Seal and never leave the manager.
//
// Typical use: define a struct for a feature, keep secrets as sealed strings,
// and read/write it with Get and Put:
//
//	var cfg MyConfig
//	found, err := store.Get(ctx, "notifications", &cfg)
//	err = store.Put(ctx, "notifications", cfg, "alice")
package settings

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Entry is a stored document.
type Entry struct {
	Value     []byte
	UpdatedAt time.Time
	UpdatedBy string
}

// Backend persists documents by key.
type Backend interface {
	// Get returns false when the key is not set.
	Get(ctx context.Context, key string) (Entry, bool, error)
	Put(ctx context.Context, key string, value []byte, by string) error
	Delete(ctx context.Context, key string) error
}

// Store reads and writes typed settings and seals secret values.
type Store struct {
	backend Backend
	aead    cipher.AEAD // nil when no key was given
}

// New returns a Store. key is the 32-byte encryption key (see DeriveKey); nil
// disables Seal and Open, which then fail.
func New(b Backend, key []byte) (*Store, error) {
	s := &Store{backend: b}
	if key == nil {
		return s, nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("settings key: %w", err)
	}
	if s.aead, err = cipher.NewGCM(block); err != nil {
		return nil, err
	}
	return s, nil
}

// DeriveKey derives a 32-byte key from a manager secret (such as the CA's
// private key) for a purpose, with HKDF-SHA256. Rotating the secret makes
// previously sealed values unreadable, so they must be entered again.
func DeriveKey(secret []byte, purpose string) ([]byte, error) {
	if len(secret) == 0 {
		return nil, errors.New("settings: empty secret to derive the key from")
	}
	return hkdf.Key(sha256.New, secret, nil, "k12r/settings/"+purpose, 32)
}

// Get decodes the document at key into v and reports whether it exists.
func (s *Store) Get(ctx context.Context, key string, v any) (bool, error) {
	e, ok, err := s.backend.Get(ctx, key)
	if err != nil || !ok {
		return false, err
	}
	if err := json.Unmarshal(e.Value, v); err != nil {
		return false, fmt.Errorf("decode setting %q: %w", key, err)
	}
	return true, nil
}

// Entry returns the raw document with its metadata.
func (s *Store) Entry(ctx context.Context, key string) (Entry, bool, error) {
	return s.backend.Get(ctx, key)
}

// Put stores v as the document at key; by is who changed it.
func (s *Store) Put(ctx context.Context, key string, v any, by string) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode setting %q: %w", key, err)
	}
	return s.backend.Put(ctx, key, raw, by)
}

// Delete removes the document at key; a missing key is not an error.
func (s *Store) Delete(ctx context.Context, key string) error {
	return s.backend.Delete(ctx, key)
}

const sealedPrefix = "enc:v1:"

// ErrNoKey is returned by Seal and Open when the store has no encryption key.
var ErrNoKey = errors.New("settings: no encryption key configured")

// Seal encrypts a secret for storage. The result is text, safe inside JSON.
func (s *Store) Seal(plain string) (string, error) {
	if s.aead == nil {
		return "", ErrNoKey
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(plain), nil)), nil
}

// Open decrypts a value made by Seal.
func (s *Store) Open(sealed string) (string, error) {
	if s.aead == nil {
		return "", ErrNoKey
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(sealed, sealedPrefix))
	n := s.aead.NonceSize()
	if !strings.HasPrefix(sealed, sealedPrefix) || err != nil || len(raw) < n {
		return "", errors.New("settings: malformed sealed value")
	}
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return "", errors.New("settings: cannot decrypt value; the manager's key changed, enter the secret again")
	}
	return string(plain), nil
}

// PGBackend keeps documents in the settings table.
type PGBackend struct{ Pool *pgxpool.Pool }

func (b PGBackend) Get(ctx context.Context, key string) (Entry, bool, error) {
	var e Entry
	err := b.Pool.QueryRow(ctx, `SELECT value, updated_at, updated_by FROM settings WHERE key = $1`, key).
		Scan(&e.Value, &e.UpdatedAt, &e.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, false, nil
	}
	if err != nil {
		return Entry{}, false, fmt.Errorf("read setting %q: %w", key, err)
	}
	return e, true, nil
}

func (b PGBackend) Put(ctx context.Context, key string, value []byte, by string) error {
	_, err := b.Pool.Exec(ctx, `INSERT INTO settings (key, value, updated_by) VALUES ($1, $2, $3)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now(), updated_by = EXCLUDED.updated_by`,
		key, value, by)
	if err != nil {
		return fmt.Errorf("write setting %q: %w", key, err)
	}
	return nil
}

func (b PGBackend) Delete(ctx context.Context, key string) error {
	if _, err := b.Pool.Exec(ctx, `DELETE FROM settings WHERE key = $1`, key); err != nil {
		return fmt.Errorf("delete setting %q: %w", key, err)
	}
	return nil
}

// MemoryBackend is an in-memory Backend for tests.
type MemoryBackend struct {
	mu   sync.Mutex
	Now  func() time.Time
	data map[string]Entry
}

func (m *MemoryBackend) Get(_ context.Context, key string) (Entry, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.data[key]
	return e, ok, nil
}

func (m *MemoryBackend) Put(_ context.Context, key string, value []byte, by string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = map[string]Entry{}
	}
	now := time.Now
	if m.Now != nil {
		now = m.Now
	}
	m.data[key] = Entry{Value: append([]byte(nil), value...), UpdatedAt: now(), UpdatedBy: by}
	return nil
}

func (m *MemoryBackend) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}
