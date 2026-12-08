package api

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

// errSealed hides why a sealed value was refused.
var errSealed = errors.New("invalid or expired state")

type sealedEnvelope struct {
	Purpose string          `json:"p"`
	Expires int64           `json:"e"`
	Value   json.RawMessage `json:"v"`
}

// newAEAD returns AES-256-GCM with a random key. The key lives only in this
// process: restarting the manager invalidates sign-ins in progress.
func newAEAD() (cipher.AEAD, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// seal encrypts v for a purpose ("oidc", "mfa"); the result is URL-safe and
// only opens with the same purpose before ttl elapses.
func (s *Server) seal(purpose string, v any, ttl time.Duration) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(sealedEnvelope{Purpose: purpose, Expires: s.cfg.Now().Add(ttl).Unix(), Value: raw})
	if err != nil {
		return "", err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, []byte(purpose))), nil
}

// unseal opens a value made by seal into v.
func (s *Server) unseal(purpose, value string, v any) error {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	n := s.aead.NonceSize()
	if err != nil || len(raw) < n {
		return errSealed
	}
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], []byte(purpose))
	if err != nil {
		return errSealed
	}
	var env sealedEnvelope
	if err := json.Unmarshal(plain, &env); err != nil || env.Purpose != purpose || s.cfg.Now().Unix() > env.Expires {
		return errSealed
	}
	if err := json.Unmarshal(env.Value, v); err != nil {
		return errSealed
	}
	return nil
}
