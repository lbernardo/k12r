package notify

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
)

// Cipher seals channel secrets with AES-256-GCM. The key is derived (HKDF) from
// key material the manager already keeps in a Secret, such as the CA key, so
// there is nothing new to configure. Each value is bound to its channel id.
type Cipher struct{ aead cipher.AEAD }

// NewCipher derives the encryption key from secret (at least 16 bytes).
func NewCipher(secret []byte) (*Cipher, error) {
	if len(secret) < 16 {
		return nil, errors.New("notify: key material is too short")
	}
	key, err := hkdf.Key(sha256.New, secret, nil, "k12r notification secrets v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead}, nil
}

// Seal encrypts s for channel id.
func (c *Cipher) Seal(id string, s Secrets) ([]byte, error) {
	plain, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return c.aead.Seal(nonce, nonce, plain, []byte(id)), nil
}

// Open decrypts what Seal made for the same id.
func (c *Cipher) Open(id string, sealed []byte) (Secrets, error) {
	var s Secrets
	n := c.aead.NonceSize()
	if len(sealed) == 0 {
		return s, nil
	}
	if len(sealed) < n {
		return s, errUnreadable
	}
	plain, err := c.aead.Open(nil, sealed[:n], sealed[n:], []byte(id))
	if err != nil {
		return s, errUnreadable
	}
	if err := json.Unmarshal(plain, &s); err != nil {
		return s, fmt.Errorf("%w: %v", errUnreadable, err)
	}
	return s, nil
}

var errUnreadable = errors.New("stored secrets cannot be decrypted; enter them again")
