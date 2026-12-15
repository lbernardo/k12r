package api

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

const (
	mfaCookie  = "k12r_mfa"
	mfaTTL     = 5 * time.Minute
	purposeMFA = "mfa"

	mfaVerify        = "verify"          // sign-in of a user with a second factor
	mfaEnroll        = "enroll"          // sign-in that must first enroll a second factor
	mfaSelfEnroll    = "self-enroll"     // TOTP enrollment started from the profile
	mfaSelfEnrollKey = "self-enroll-key" // security key registration started from the profile
)

var (
	errRateLimited   = errors.New("too many failed attempts")
	errChallenge     = errors.New("no sign-in in progress")
	errLoginInternal = errors.New("internal error")
)

// mfaChallenge is a pending second-factor step, kept in an encrypted cookie.
type mfaChallenge struct {
	User   string `json:"u"`
	Mode   string `json:"m"`
	Secret string `json:"k,omitempty"` // TOTP secret being enrolled
	// WebAuthn is the ceremony in progress (its challenge), if any.
	WebAuthn *webauthn.SessionData `json:"w,omitempty"`
	// Expires is when the step ends (Unix seconds); updating the cookie,
	// for instance to start a WebAuthn ceremony, does not extend it.
	Expires int64 `json:"x,omitempty"`
}

// loginStep is the outcome of a password check: a complete sign-in (user) or
// a second-factor step (challenge, with the factors it accepts).
type loginStep struct {
	user      *v1alpha1.User
	challenge *mfaChallenge
	methods   []string
}

func (s *Server) rateLimited(username, ip string, now time.Time) bool {
	return s.userLimiter.Blocked(username, now) || s.ipLimiter.Blocked(ip, now)
}

func (s *Server) loginFailed(username, ip string, now time.Time) {
	s.userLimiter.Fail(username, now)
	s.ipLimiter.Fail(ip, now)
}

// mfaRequired reports whether the user may only sign in with TOTP.
func (s *Server) mfaRequired(u *v1alpha1.User) bool {
	return s.cfg.RequireAdminMFA && auth.ProviderOf(u) == v1alpha1.AuthProviderLocal && auth.HasRole(u, v1alpha1.RoleAdmin)
}

// passwordStep checks a local password and decides whether a TOTP step follows.
func (s *Server) passwordStep(r *http.Request, username, password string) (loginStep, error) {
	now, ip := s.cfg.Now(), audit.SourceIP(r)
	if s.rateLimited(username, ip, now) {
		return loginStep{}, errRateLimited
	}
	user, err := s.checkLocalLogin(r.Context(), username, password)
	if err != nil {
		s.loginFailed(username, ip, now)
		return loginStep{}, err
	}
	factors, err := s.cfg.Credentials.Factors(r.Context(), user.Name)
	if err != nil {
		return loginStep{}, fmt.Errorf("%w: %w", errLoginInternal, err)
	}
	switch {
	case factors.Any():
		var methods []string
		if factors.TOTP {
			methods = append(methods, apitypes.MFAMethodTOTP)
		}
		if factors.SecurityKeys > 0 && s.webauthn != nil {
			methods = append(methods, apitypes.MFAMethodWebAuthn)
		}
		return loginStep{challenge: &mfaChallenge{User: user.Name, Mode: mfaVerify}, methods: methods}, nil
	case s.mfaRequired(user):
		secret, err := auth.NewTOTPSecret()
		if err != nil {
			return loginStep{}, fmt.Errorf("%w: %w", errLoginInternal, err)
		}
		methods := []string{apitypes.MFAMethodTOTP}
		if s.webauthn != nil {
			methods = append(methods, apitypes.MFAMethodWebAuthn)
		}
		return loginStep{challenge: &mfaChallenge{User: user.Name, Mode: mfaEnroll, Secret: secret}, methods: methods}, nil
	}
	s.userLimiter.Reset(username)
	return loginStep{user: user}, nil
}

// mfaStep completes a sign-in challenge with a TOTP code.
func (s *Server) mfaStep(r *http.Request, ch mfaChallenge, code string) (*v1alpha1.User, error) {
	ctx, now, ip := r.Context(), s.cfg.Now(), audit.SourceIP(r)
	if s.rateLimited(ch.User, ip, now) {
		return nil, errRateLimited
	}
	user, err := auth.LoadUser(ctx, s.cfg.Client, ch.User)
	if err != nil {
		return nil, err
	}
	switch ch.Mode {
	case mfaVerify:
		err = s.cfg.Credentials.VerifyTOTP(ctx, user.Name, code, now)
	case mfaEnroll:
		err = s.enableTOTP(r, user, ch.Secret, code)
	default:
		return nil, errChallenge
	}
	if errors.Is(err, auth.ErrInvalidTOTP) {
		s.loginFailed(ch.User, ip, now)
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoginInternal, err)
	}
	s.userLimiter.Reset(user.Name)
	return user, nil
}

// enableTOTP confirms a new secret with a code from the user's app.
func (s *Server) enableTOTP(r *http.Request, user *v1alpha1.User, secret, code string) error {
	step, ok := auth.MatchTOTP(secret, code, s.cfg.Now())
	if !ok {
		return auth.ErrInvalidTOTP
	}
	if err := s.cfg.Credentials.EnableTOTP(r.Context(), user, secret, step); err != nil {
		return err
	}
	s.record(r, audit.TypeMFAEnabled, user.Name, http.StatusOK, map[string]any{detailTarget: user.Name, detailMethod: apitypes.MFAMethodTOTP})
	return nil
}

// failLogin audits a refused sign-in step and maps the error to a response.
func (s *Server) failLogin(r *http.Request, username, method string, err error) (status int, code, message string) {
	status, code, message = http.StatusUnauthorized, "invalid_credentials", "Invalid username or password."
	switch {
	case errors.Is(err, errRateLimited):
		status, code, message = http.StatusTooManyRequests, "too_many_attempts", "Too many failed attempts, try again in a few minutes."
	case errors.Is(err, auth.ErrInvalidTOTP):
		code, message = "invalid_code", "The authentication code is invalid or was already used."
	case errors.Is(err, auth.ErrInvalidSecurityKey):
		code, message = "invalid_security_key", "The security key could not be verified."
		s.cfg.Log.Info("Refused security key", "user", username, "error", err.Error())
	case errors.Is(err, errChallenge):
		code, message = "mfa_expired", "The sign-in attempt expired, sign in again."
	case errors.Is(err, errLoginInternal):
		s.cfg.Log.Error(err, "Failed to process sign-in", "user", username)
		status, code, message = http.StatusInternalServerError, "internal", "Sign-in failed, try again."
	}
	s.record(r, audit.TypeLoginFailed, username, status, map[string]any{detailMethod: method, "reason": err.Error()})
	return status, code, message
}

func (s *Server) enrollment(username, secret string) *apitypes.MFAEnrollment {
	return &apitypes.MFAEnrollment{
		Secret: secret,
		URI:    auth.TOTPURI("k12r ("+s.cfg.ExternalURL.Host+")", username, secret),
	}
}

func (s *Server) setMFACookie(w http.ResponseWriter, ch mfaChallenge) error {
	now := s.cfg.Now()
	if ch.Expires == 0 {
		ch.Expires = now.Add(mfaTTL).Unix()
	}
	ttl := time.Unix(ch.Expires, 0).Sub(now)
	if ttl <= 0 {
		return errChallenge
	}
	v, err := s.seal(purposeMFA, ch, ttl)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: mfaCookie, Value: v, Path: "/", MaxAge: int(ttl.Seconds()),
		HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteStrictMode,
	})
	return nil
}

func (s *Server) readMFACookie(r *http.Request) (mfaChallenge, error) {
	var ch mfaChallenge
	c, err := r.Cookie(mfaCookie)
	if err != nil || s.unseal(purposeMFA, c.Value, &ch) != nil {
		return mfaChallenge{}, errChallenge
	}
	return ch, nil
}

func (s *Server) clearMFACookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: mfaCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteStrictMode,
	})
}

// jsonPost guards unauthenticated JSON endpoints against cross-site use: the
// Origin must be ours (or absent) and the body JSON, which a browser cannot
// send cross-site without a CORS preflight.
func (s *Server) jsonPost(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if !s.sameOrigin(r) || mt != "application/json" {
			writeError(w, http.StatusForbidden, "cross_origin", "cross-origin or non-JSON request refused")
			return
		}
		h(w, r)
	}
}

func (s *Server) handleProviders(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, apitypes.AuthProviders{Local: true, OIDC: s.oidcEnabled(), WebAuthn: s.webauthn != nil})
}

func (s *Server) handleAPILogin(w http.ResponseWriter, r *http.Request) {
	var body apitypes.LoginRequest
	if !readJSON(w, r, &body) {
		return
	}
	username := strings.TrimSpace(body.Username)
	step, err := s.passwordStep(r, username, body.Password)
	if err != nil {
		status, code, msg := s.failLogin(r, username, "local", err)
		writeError(w, status, code, msg)
		return
	}
	if step.challenge == nil {
		s.finishAPILogin(w, r, step.user, "local")
		return
	}
	if err := s.setMFACookie(w, *step.challenge); err != nil {
		s.cfg.Log.Error(err, "Failed to start MFA step", "user", username)
		writeError(w, http.StatusInternalServerError, "internal", "Sign-in failed, try again.")
		return
	}
	resp := apitypes.LoginResponse{Status: apitypes.LoginMFARequired, Methods: step.methods}
	if step.challenge.Mode == mfaEnroll {
		resp.Status = apitypes.LoginMFAEnrollmentRequired
		resp.Enrollment = s.enrollment(step.challenge.User, step.challenge.Secret)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAPIMFA(w http.ResponseWriter, r *http.Request) {
	var body apitypes.MFACode
	if !readJSON(w, r, &body) {
		return
	}
	ch, err := s.readMFACookie(r)
	if err == nil && ch.Mode == mfaSelfEnroll {
		err = errChallenge
	}
	if err != nil {
		status, code, msg := s.failLogin(r, "", "totp", err)
		writeError(w, status, code, msg)
		return
	}
	user, err := s.mfaStep(r, ch, body.Code)
	if err != nil {
		status, code, msg := s.failLogin(r, ch.User, "totp", err)
		writeError(w, status, code, msg)
		return
	}
	s.clearMFACookie(w)
	s.finishAPILogin(w, r, user, "local+totp")
}

func (s *Server) finishAPILogin(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, method string) {
	if err := s.startSession(w, r, user, method, nil); err != nil {
		s.cfg.Log.Error(err, "Failed to start session", "user", user.Name)
		writeError(w, http.StatusInternalServerError, "internal", "Sign-in failed, try again.")
		return
	}
	writeJSON(w, http.StatusOK, apitypes.LoginResponse{Status: apitypes.LoginOK})
}

func (s *Server) oidcEnabled() bool { return s.oidc() != nil }

// oidc is the client for single sign-on, nil when it is off. It can change at
// runtime, so callers read it once per request.
func (s *Server) oidc() *auth.OIDC {
	if s.cfg.OIDCManager != nil {
		return s.cfg.OIDCManager.Current()
	}
	return s.cfg.OIDC
}

// safeNext only allows same-site relative redirects.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, `/\`) {
		return "/"
	}
	return next
}

func (s *Server) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin == "" || origin == s.cfg.ExternalURL.Scheme+"://"+s.cfg.ExternalURL.Host
}

// checkLocalLogin always runs bcrypt so response time does not reveal which
// users exist.
func (s *Server) checkLocalLogin(ctx context.Context, username, password string) (*v1alpha1.User, error) {
	user, err := auth.LoadUser(ctx, s.cfg.Client, username)
	verifyErr := s.cfg.Credentials.Verify(ctx, username, password)
	switch {
	case err != nil:
		return nil, err
	case auth.ProviderOf(user) != v1alpha1.AuthProviderLocal:
		return nil, errors.New("user signs in with OIDC")
	case verifyErr != nil:
		return nil, verifyErr
	}
	return user, nil
}

// startSession logs the user in: session cookie, status.lastLogin (and
// status.idpGroups for OIDC) and an audit event.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, method string, idpGroups []string) error {
	token, sess, err := s.cfg.Sessions.Create(r.Context(), user.Name, audit.SourceIP(r), r.UserAgent())
	if err != nil {
		return err
	}
	s.setSessionCookie(w, token, sess.ExpiresAt)

	orig := user.DeepCopy()
	lastLogin := metav1.NewTime(s.cfg.Now())
	user.Status.LastLogin = &lastLogin
	if idpGroups != nil {
		user.Status.IdPGroups = idpGroups
	}
	if err := s.cfg.Client.Status().Patch(r.Context(), user, client.MergeFrom(orig)); err != nil {
		s.cfg.Log.Error(err, "Failed to record last login", "user", user.Name)
	}
	s.record(r, audit.TypeLogin, user.Name, http.StatusOK, map[string]any{detailMethod: method})
	return nil
}
