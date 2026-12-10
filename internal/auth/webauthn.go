package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

const securityKeysKey = "webauthn"

// MaxSecurityKeys bounds the security keys of one user, which also bounds the
// size of the Secret and of the sign-in challenge cookie.
const MaxSecurityKeys = 10

// ErrInvalidSecurityKey means a WebAuthn response did not verify, or came from
// a key the user does not have.
var ErrInvalidSecurityKey = errors.New("invalid security key response")

// ErrTooManySecurityKeys means the user already has MaxSecurityKeys keys.
var ErrTooManySecurityKeys = errors.New("too many security keys")

// SecurityKey is a WebAuthn credential used as a second factor: a platform
// authenticator (Touch ID, Windows Hello) or a roaming one (a USB/NFC key, a
// phone).
type SecurityKey struct {
	Name       string              `json:"name"`
	CreatedAt  time.Time           `json:"createdAt"`
	LastUsedAt *time.Time          `json:"lastUsedAt,omitempty"`
	Credential webauthn.Credential `json:"credential"`
}

// ID is the credential ID, base64url-encoded.
func (k *SecurityKey) ID() string { return base64.RawURLEncoding.EncodeToString(k.Credential.ID) }

// WebAuthnUser adapts a User and its security keys to the webauthn library.
type WebAuthnUser struct {
	User *v1alpha1.User
	Keys []SecurityKey
}

// WebAuthnID is the user handle: the User's UID, which never changes and is
// not personal data. A recreated User gets a new UID, and its keys are gone
// with the old Secret anyway.
func (u WebAuthnUser) WebAuthnID() []byte   { return []byte(u.User.UID) }
func (u WebAuthnUser) WebAuthnName() string { return u.User.Name }
func (u WebAuthnUser) WebAuthnDisplayName() string {
	if u.User.Spec.DisplayName != "" {
		return u.User.Spec.DisplayName
	}
	return u.User.Name
}

func (u WebAuthnUser) WebAuthnCredentials() []webauthn.Credential {
	out := make([]webauthn.Credential, len(u.Keys))
	for i := range u.Keys {
		out[i] = u.Keys[i].Credential
	}
	return out
}

func decodeSecurityKeys(s *corev1.Secret) ([]SecurityKey, error) {
	if s == nil || len(s.Data[securityKeysKey]) == 0 {
		return nil, nil
	}
	var keys []SecurityKey
	if err := json.Unmarshal(s.Data[securityKeysKey], &keys); err != nil {
		return nil, fmt.Errorf("decode security keys: %w", err)
	}
	return keys, nil
}

func encodeSecurityKeys(s *corev1.Secret, keys []SecurityKey) error {
	if len(keys) == 0 {
		delete(s.Data, securityKeysKey)
		return nil
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return fmt.Errorf("encode security keys: %w", err)
	}
	s.Data[securityKeysKey] = raw
	return nil
}

// SecurityKeys returns the user's security keys.
func (c *Credentials) SecurityKeys(ctx context.Context, username string) ([]SecurityKey, error) {
	s, err := c.secret(ctx, username)
	if err != nil {
		return nil, err
	}
	return decodeSecurityKeys(s)
}

// MFAFactors tells which second factors the user has.
type MFAFactors struct {
	TOTP         bool
	SecurityKeys int
}

// Any reports whether the user has at least one second factor.
func (f MFAFactors) Any() bool { return f.TOTP || f.SecurityKeys > 0 }

// Factors reads the user's second factors.
func (c *Credentials) Factors(ctx context.Context, username string) (MFAFactors, error) {
	s, err := c.secret(ctx, username)
	if err != nil || s == nil {
		return MFAFactors{}, err
	}
	keys, err := decodeSecurityKeys(s)
	if err != nil {
		return MFAFactors{}, err
	}
	return MFAFactors{TOTP: len(s.Data[totpKey]) > 0, SecurityKeys: len(keys)}, nil
}

// AddSecurityKey stores a newly registered security key.
func (c *Credentials) AddSecurityKey(ctx context.Context, user *v1alpha1.User, key SecurityKey) error {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName(user.Name), Namespace: c.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, c.Client, s, func() error {
		if s.Labels == nil {
			s.Labels = map[string]string{}
		}
		s.Labels[UserLabel] = user.Name
		if s.Data == nil {
			s.Data = map[string][]byte{}
		}
		keys, err := decodeSecurityKeys(s)
		if err != nil {
			return err
		}
		if len(keys) >= MaxSecurityKeys {
			return ErrTooManySecurityKeys
		}
		if slices.ContainsFunc(keys, func(k SecurityKey) bool { return k.ID() == key.ID() }) {
			return ErrInvalidSecurityKey
		}
		if err := encodeSecurityKeys(s, append(keys, key)); err != nil {
			return err
		}
		return controllerutil.SetOwnerReference(user, s, c.Client.Scheme())
	})
	if errors.Is(err, ErrTooManySecurityKeys) || errors.Is(err, ErrInvalidSecurityKey) {
		return err
	}
	if err != nil {
		return fmt.Errorf("store security key of %s: %w", user.Name, err)
	}
	return c.setMFAStatus(ctx, user, true)
}

// UseSecurityKey records a successful sign-in with a key: its new signature
// counter and flags, and when it was used.
func (c *Credentials) UseSecurityKey(ctx context.Context, username string, cred *webauthn.Credential, now time.Time) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		s, err := c.secret(ctx, username)
		if err != nil {
			return err
		}
		keys, err := decodeSecurityKeys(s)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(keys, func(k SecurityKey) bool { return string(k.Credential.ID) == string(cred.ID) })
		if i < 0 {
			return ErrInvalidSecurityKey
		}
		used := now.UTC()
		keys[i].Credential = *cred
		keys[i].LastUsedAt = &used
		if err := encodeSecurityKeys(s, keys); err != nil {
			return err
		}
		return c.Client.Update(ctx, s)
	})
}

// RemoveSecurityKey deletes a key by ID and returns it, or nil when the user
// has no such key.
func (c *Credentials) RemoveSecurityKey(ctx context.Context, user *v1alpha1.User, id string) (*SecurityKey, error) {
	var removed *SecurityKey
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		removed = nil
		s, err := c.secret(ctx, user.Name)
		if err != nil || s == nil {
			return err
		}
		keys, err := decodeSecurityKeys(s)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(keys, func(k SecurityKey) bool { return k.ID() == id })
		if i < 0 {
			return nil
		}
		k := keys[i]
		removed = &k
		if err := encodeSecurityKeys(s, slices.Delete(keys, i, i+1)); err != nil {
			return err
		}
		return c.Client.Update(ctx, s)
	})
	if err != nil {
		return nil, fmt.Errorf("remove security key of %s: %w", user.Name, err)
	}
	if removed == nil {
		return nil, nil
	}
	return removed, c.refreshMFAStatus(ctx, user)
}

// ResetMFA removes every second factor of the user: TOTP and security keys.
func (c *Credentials) ResetMFA(ctx context.Context, user *v1alpha1.User) error {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		s, err := c.secret(ctx, user.Name)
		if err != nil || s == nil {
			return err
		}
		_, hasTOTP := s.Data[totpKey]
		_, hasKeys := s.Data[securityKeysKey]
		if !hasTOTP && !hasKeys {
			return nil
		}
		delete(s.Data, totpKey)
		delete(s.Data, totpLastStepKey)
		delete(s.Data, securityKeysKey)
		return c.Client.Update(ctx, s)
	})
	if err != nil {
		return fmt.Errorf("reset second factors of %s: %w", user.Name, err)
	}
	return c.setMFAStatus(ctx, user, false)
}

// refreshMFAStatus sets status.mfaEnabled from the factors left in the Secret.
func (c *Credentials) refreshMFAStatus(ctx context.Context, user *v1alpha1.User) error {
	f, err := c.Factors(ctx, user.Name)
	if err != nil {
		return err
	}
	return c.setMFAStatus(ctx, user, f.Any())
}
