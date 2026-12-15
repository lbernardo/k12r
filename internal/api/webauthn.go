package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

const (
	defaultKeyName = "Security key"
	maxKeyNameLen  = 64
)

var errWebAuthnOff = errors.New("security keys are not available on this server")

// newWebAuthn configures the WebAuthn relying party for the external URL.
// Browsers only run WebAuthn in a secure context and refuse IP addresses as
// relying party IDs, so other URLs turn security keys off (errWebAuthnOff).
//
// The browser signs the page's real origin into every response, which a
// reverse proxy cannot rewrite: a console served from another origin (the
// dev server) must be listed in extraOrigins.
func newWebAuthn(u *url.URL, extraOrigins []string) (*webauthn.WebAuthn, error) {
	host := u.Hostname()
	if net.ParseIP(host) != nil {
		return nil, fmt.Errorf("%w: the external URL host %q is an IP address", errWebAuthnOff, host)
	}
	if !secureOrigin(u) {
		return nil, fmt.Errorf("%w: the external URL is not HTTPS", errWebAuthnOff)
	}
	origins := []string{u.Scheme + "://" + u.Host}
	for _, raw := range extraOrigins {
		o, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || o.Host == "" || (o.Path != "" && o.Path != "/") || !secureOrigin(o) {
			return nil, fmt.Errorf("WebAuthn origin %q must be an https URL (or http on localhost) without a path", raw)
		}
		// Browsers only allow an RP ID that is the origin's host or a parent of it.
		if h := o.Hostname(); h != host && !strings.HasSuffix(h, "."+host) {
			return nil, fmt.Errorf("WebAuthn origin %q is not on %s or one of its subdomains", raw, host)
		}
		origins = append(origins, o.Scheme+"://"+o.Host)
	}
	return webauthn.New(&webauthn.Config{RPID: host, RPDisplayName: "k12r", RPOrigins: origins})
}

// secureOrigin reports whether browsers treat the URL as a secure context.
func secureOrigin(u *url.URL) bool {
	h := u.Hostname()
	return u.Scheme == "https" || (u.Scheme == "http" && (h == "localhost" || strings.HasSuffix(h, ".localhost")))
}

// beginRegistration starts adding a security key: a second factor, so the key
// need not be discoverable; any authenticator (built-in or roaming) works.
func (s *Server) beginRegistration(u auth.WebAuthnUser) (*protocol.CredentialCreation, *webauthn.SessionData, error) {
	return s.webauthn.BeginRegistration(u,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementDiscouraged,
			UserVerification: protocol.VerificationPreferred,
		}),
		webauthn.WithExclusions(webauthn.Credentials(u.WebAuthnCredentials()).CredentialDescriptors()),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
	)
}

func keyName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return defaultKeyName
	}
	if utf8.RuneCountInString(name) > maxKeyNameLen {
		name = string([]rune(name)[:maxKeyNameLen])
	}
	return name
}

// registerSecurityKey verifies a WebAuthn attestation and stores the new key.
func (s *Server) registerSecurityKey(r *http.Request, user *v1alpha1.User, sd webauthn.SessionData, body apitypes.WebAuthnResponse) (*auth.SecurityKey, error) {
	ctx := r.Context()
	keys, err := s.cfg.Credentials.SecurityKeys(ctx, user.Name)
	if err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body.Credential)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", auth.ErrInvalidSecurityKey, err)
	}
	cred, err := s.webauthn.CreateCredential(auth.WebAuthnUser{User: user, Keys: keys}, sd, parsed)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", auth.ErrInvalidSecurityKey, err)
	}
	key := auth.SecurityKey{Name: keyName(body.Name), CreatedAt: s.cfg.Now().UTC(), Credential: *cred}
	if err := s.cfg.Credentials.AddSecurityKey(ctx, user, key); err != nil {
		return nil, err
	}
	s.record(r, audit.TypeMFAEnabled, user.Name, http.StatusOK, map[string]any{
		detailTarget: user.Name, detailMethod: apitypes.MFAMethodWebAuthn, "key": key.Name,
	})
	return &key, nil
}

// verifySecurityKey checks a WebAuthn assertion against the user's keys.
func (s *Server) verifySecurityKey(ctx context.Context, user *v1alpha1.User, sd webauthn.SessionData, raw json.RawMessage) error {
	keys, err := s.cfg.Credentials.SecurityKeys(ctx, user.Name)
	if err != nil {
		return err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(raw)
	if err != nil {
		return fmt.Errorf("%w: %w", auth.ErrInvalidSecurityKey, err)
	}
	cred, err := s.webauthn.ValidateLogin(auth.WebAuthnUser{User: user, Keys: keys}, sd, parsed)
	if err != nil {
		return fmt.Errorf("%w: %w", auth.ErrInvalidSecurityKey, err)
	}
	// A counter that went backwards suggests a cloned authenticator.
	if cred.Authenticator.CloneWarning {
		return fmt.Errorf("%w: signature counter went backwards", auth.ErrInvalidSecurityKey)
	}
	return s.cfg.Credentials.UseSecurityKey(ctx, user.Name, cred, s.cfg.Now())
}

// handleAPIWebAuthnOptions starts the WebAuthn ceremony of a sign-in: an
// assertion with a registered key, or registering one when the user must
// enroll a second factor.
func (s *Server) handleAPIWebAuthnOptions(w http.ResponseWriter, r *http.Request) {
	if s.webauthn == nil {
		writeError(w, http.StatusNotFound, "webauthn_unavailable", errWebAuthnOff.Error())
		return
	}
	ch, err := s.readMFACookie(r)
	if err == nil && ch.Mode != mfaVerify && ch.Mode != mfaEnroll {
		err = errChallenge
	}
	if err != nil {
		status, code, msg := s.failLogin(r, "", "webauthn", err)
		writeError(w, status, code, msg)
		return
	}
	user, err := auth.LoadUser(r.Context(), s.cfg.Client, ch.User)
	var keys []auth.SecurityKey
	if err == nil {
		keys, err = s.cfg.Credentials.SecurityKeys(r.Context(), ch.User)
		if err != nil {
			err = fmt.Errorf("%w: %w", errLoginInternal, err)
		}
	}
	if err == nil && ch.Mode == mfaVerify && len(keys) == 0 {
		err = fmt.Errorf("%w: the user has no security key", auth.ErrInvalidSecurityKey)
	}
	if err != nil {
		status, code, msg := s.failLogin(r, ch.User, "webauthn", err)
		writeError(w, status, code, msg)
		return
	}
	wu := auth.WebAuthnUser{User: user, Keys: keys}
	var options any
	if ch.Mode == mfaVerify {
		options, ch.WebAuthn, err = s.webauthn.BeginLogin(wu)
	} else {
		options, ch.WebAuthn, err = s.beginRegistration(wu)
	}
	if err == nil {
		err = s.setMFACookie(w, ch)
	}
	if errors.Is(err, errChallenge) {
		status, code, msg := s.failLogin(r, ch.User, "webauthn", err)
		writeError(w, status, code, msg)
		return
	}
	if err != nil {
		s.cfg.Log.Error(err, "Failed to start WebAuthn ceremony", "user", ch.User)
		writeError(w, http.StatusInternalServerError, "internal", "Sign-in failed, try again.")
		return
	}
	writeJSON(w, http.StatusOK, options)
}

// handleAPIWebAuthn completes a sign-in with the browser's WebAuthn response.
func (s *Server) handleAPIWebAuthn(w http.ResponseWriter, r *http.Request) {
	var body apitypes.WebAuthnResponse
	if !readJSON(w, r, &body) {
		return
	}
	ch, err := s.readMFACookie(r)
	if err == nil && (ch.WebAuthn == nil || (ch.Mode != mfaVerify && ch.Mode != mfaEnroll)) {
		err = errChallenge
	}
	if err == nil && s.webauthn == nil {
		err = errChallenge
	}
	if err != nil {
		status, code, msg := s.failLogin(r, "", "webauthn", err)
		writeError(w, status, code, msg)
		return
	}
	user, err := s.webAuthnStep(r, ch, body)
	if err != nil {
		status, code, msg := s.failLogin(r, ch.User, "webauthn", err)
		writeError(w, status, code, msg)
		return
	}
	s.clearMFACookie(w)
	s.finishAPILogin(w, r, user, "local+webauthn")
}

func (s *Server) webAuthnStep(r *http.Request, ch mfaChallenge, body apitypes.WebAuthnResponse) (*v1alpha1.User, error) {
	ctx, now, ip := r.Context(), s.cfg.Now(), audit.SourceIP(r)
	if s.rateLimited(ch.User, ip, now) {
		return nil, errRateLimited
	}
	user, err := auth.LoadUser(ctx, s.cfg.Client, ch.User)
	if err != nil {
		return nil, err
	}
	if ch.Mode == mfaVerify {
		err = s.verifySecurityKey(ctx, user, *ch.WebAuthn, body.Credential)
	} else {
		_, err = s.registerSecurityKey(r, user, *ch.WebAuthn, body)
	}
	if errors.Is(err, auth.ErrInvalidSecurityKey) {
		s.loginFailed(ch.User, ip, now)
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoginInternal, err)
	}
	s.userLimiter.Reset(user.Name)
	return user, nil
}

func (s *Server) handleMyMFA(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !requireLocal(w, id.User) {
		return
	}
	f, err := s.cfg.Credentials.Factors(r.Context(), id.User.Name)
	var keys []auth.SecurityKey
	if err == nil {
		keys, err = s.cfg.Credentials.SecurityKeys(r.Context(), id.User.Name)
	}
	if err != nil {
		s.cfg.Log.Error(err, "Failed to read credentials", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not read the credentials")
		return
	}
	out := apitypes.MFAStatus{TOTP: f.TOTP, SecurityKeys: make([]apitypes.SecurityKey, 0, len(keys))}
	for i := range keys {
		out.SecurityKeys = append(out.SecurityKeys, securityKeyJSON(&keys[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func securityKeyJSON(k *auth.SecurityKey) apitypes.SecurityKey {
	return apitypes.SecurityKey{ID: k.ID(), Name: k.Name, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt}
}

// handleSecurityKeyStart starts registering a security key from the profile.
func (s *Server) handleSecurityKeyStart(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !requireSession(w, id) || !requireLocal(w, id.User) {
		return
	}
	if s.webauthn == nil {
		writeError(w, http.StatusNotFound, "webauthn_unavailable", errWebAuthnOff.Error())
		return
	}
	keys, err := s.cfg.Credentials.SecurityKeys(r.Context(), id.User.Name)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to read credentials", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not read the credentials")
		return
	}
	if len(keys) >= auth.MaxSecurityKeys {
		writeError(w, http.StatusConflict, "too_many_security_keys", fmt.Sprintf("you can register up to %d security keys", auth.MaxSecurityKeys))
		return
	}
	creation, sd, err := s.beginRegistration(auth.WebAuthnUser{User: id.User, Keys: keys})
	if err == nil {
		err = s.setMFACookie(w, mfaChallenge{User: id.User.Name, Mode: mfaSelfEnrollKey, WebAuthn: sd})
	}
	if err != nil {
		s.cfg.Log.Error(err, "Failed to start security key registration", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not start the registration")
		return
	}
	writeJSON(w, http.StatusOK, creation)
}

func (s *Server) handleSecurityKeyConfirm(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	var body apitypes.WebAuthnResponse
	if !readJSON(w, r, &body) {
		return
	}
	ch, err := s.readMFACookie(r)
	if err != nil || ch.Mode != mfaSelfEnrollKey || ch.User != id.User.Name || ch.WebAuthn == nil || s.webauthn == nil {
		writeError(w, http.StatusConflict, "mfa_expired", "the registration expired; start it again")
		return
	}
	key, err := s.registerSecurityKey(r, id.User, *ch.WebAuthn, body)
	switch {
	case errors.Is(err, auth.ErrInvalidSecurityKey):
		writeError(w, http.StatusBadRequest, "invalid_security_key", "the security key could not be verified")
		return
	case errors.Is(err, auth.ErrTooManySecurityKeys):
		writeError(w, http.StatusConflict, "too_many_security_keys", fmt.Sprintf("you can register up to %d security keys", auth.MaxSecurityKeys))
		return
	case err != nil:
		s.cfg.Log.Error(err, "Failed to register security key", "user", id.User.Name)
		writeError(w, http.StatusInternalServerError, "internal", "could not register the security key")
		return
	}
	s.clearMFACookie(w)
	writeJSON(w, http.StatusCreated, securityKeyJSON(key))
}

// handleSecurityKeyRemove removes one of the caller's keys; it asks for the
// password so that an unattended session cannot weaken the account.
func (s *Server) handleSecurityKeyRemove(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !requireSession(w, id) || !requireLocal(w, id.User) {
		return
	}
	var body apitypes.SecurityKeyRemove
	if !readJSON(w, r, &body) {
		return
	}
	ctx, name, now, ip := r.Context(), id.User.Name, s.cfg.Now(), audit.SourceIP(r)
	f, err := s.cfg.Credentials.Factors(ctx, name)
	if err != nil {
		s.cfg.Log.Error(err, "Failed to read credentials", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not read the credentials")
		return
	}
	if s.mfaRequired(id.User) && !f.TOTP && f.SecurityKeys <= 1 {
		writeError(w, http.StatusConflict, "mfa_required", "admins must keep a second factor; add another one first")
		return
	}
	if s.rateLimited(name, ip, now) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "too many failed attempts, try again in a few minutes")
		return
	}
	if err := s.cfg.Credentials.Verify(ctx, name, body.Password); err != nil {
		s.loginFailed(name, ip, now)
		writeError(w, http.StatusForbidden, "invalid_credentials", "the password is incorrect")
		return
	}
	removed, err := s.cfg.Credentials.RemoveSecurityKey(ctx, id.User, r.PathValue("id"))
	if err != nil {
		s.cfg.Log.Error(err, "Failed to remove security key", "user", name)
		writeError(w, http.StatusInternalServerError, "internal", "could not remove the security key")
		return
	}
	if removed == nil {
		writeError(w, http.StatusNotFound, "not_found", "security key not found")
		return
	}
	s.record(r, audit.TypeMFADisabled, name, http.StatusNoContent, map[string]any{
		detailTarget: name, detailMethod: apitypes.MFAMethodWebAuthn, "key": removed.Name,
	})
	w.WriteHeader(http.StatusNoContent)
}
