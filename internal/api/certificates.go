package api

import (
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"golang.org/x/oauth2"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

const cliCodeTTL = 2 * time.Minute

type cliCode struct {
	username  string
	challenge string
	expires   time.Time
}

// codeStore holds one-time CLI login codes in memory (single replica).
type codeStore struct {
	mu    sync.Mutex
	codes map[string]cliCode
}

func newCodeStore() *codeStore { return &codeStore{codes: map[string]cliCode{}} }

func (c *codeStore) put(code string, v cliCode, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, old := range c.codes {
		if now.After(old.expires) {
			delete(c.codes, k)
		}
	}
	c.codes[code] = v
}

// take returns and removes a code: every code is single-use, even on failure.
func (c *codeStore) take(code string, now time.Time) (cliCode, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.codes[code]
	delete(c.codes, code)
	if !ok || now.After(v.expires) {
		return cliCode{}, false
	}
	return v, true
}

func (s *Server) handleCLILogin(w http.ResponseWriter, r *http.Request) {
	// The sign-in page only works from the external URL (same-origin checks, cookies, OIDC):
	// the CLI may have been pointed at another address that reaches the manager directly.
	if r.Host != s.cfg.ExternalURL.Host {
		target := s.cfg.ExternalURL.JoinPath("cli/login")
		target.RawQuery = r.URL.RawQuery
		http.Redirect(w, r, target.String(), http.StatusSeeOther)
		return
	}
	q := r.URL.Query()
	port, err := strconv.Atoi(q.Get("port"))
	challenge, state := q.Get("challenge"), q.Get("state")
	if err != nil || port < 1024 || port > 65535 || len(challenge) != 43 || state == "" || len(state) > 128 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid CLI login parameters")
		return
	}
	id, err := s.auth.Authenticate(r)
	if err != nil || id.Method != auth.MethodSession {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		return
	}
	code, err := auth.NewToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not create a login code")
		return
	}
	now := s.cfg.Now()
	s.codes.put(code, cliCode{username: id.User.Name, challenge: challenge, expires: now.Add(cliCodeTTL)}, now)
	callback := url.URL{
		Scheme:   "http",
		Host:     net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		Path:     "/callback",
		RawQuery: url.Values{"code": {code}, "state": {state}}.Encode(),
	}
	http.Redirect(w, r, callback.String(), http.StatusSeeOther)
}

func (s *Server) handleCLIExchange(w http.ResponseWriter, r *http.Request) {
	var req apitypes.CLIExchange
	if !readJSON(w, r, &req) {
		return
	}
	v, ok := s.codes.take(req.Code, s.cfg.Now())
	if !ok || subtle.ConstantTimeCompare([]byte(oauth2.S256ChallengeFromVerifier(req.Verifier)), []byte(v.challenge)) != 1 {
		writeError(w, http.StatusBadRequest, "invalid_code", "the login code is invalid, expired or already used")
		return
	}
	user, err := auth.LoadUser(r.Context(), s.cfg.Client, v.username)
	if err != nil {
		if errors.Is(err, auth.ErrUserDisabled) || errors.Is(err, auth.ErrUserNotFound) {
			writeError(w, http.StatusForbidden, "user_disabled", "the user can no longer sign in")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", "could not load the user")
		return
	}
	s.issueCertificate(w, r, user, req.CSR, "cli")
}

func (s *Server) handleCertificate(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if id.Method != auth.MethodSession {
		writeError(w, http.StatusForbidden, "session_required", "certificates can only be requested from a browser session")
		return
	}
	var req apitypes.CertificateRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.issueCertificate(w, r, id.User, req.CSR, "web")
}

func (s *Server) issueCertificate(w http.ResponseWriter, r *http.Request, user *v1alpha1.User, csrPEM, via string) {
	certPEM, notAfter, err := s.cfg.CA.IssueClientCert([]byte(csrPEM), user.Name, s.certTTL(r.Context()), s.cfg.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_csr", err.Error())
		return
	}
	s.record(r, audit.TypeCertificateIssued, user.Name, http.StatusOK, map[string]any{
		"via": via, "expiresAt": notAfter.UTC().Format(time.RFC3339),
	})
	writeJSON(w, http.StatusOK, apitypes.Certificate{
		Username: user.Name, Certificate: string(certPEM), ServerCA: string(s.cfg.ServerCA),
		ExpiresAt: notAfter, Server: s.cfg.ExternalURL.String(),
	})
}
