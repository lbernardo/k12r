package api

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"html/template"
	"net/http"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/k12r/k12r/api/v1alpha1"
	"github.com/k12r/k12r/internal/audit"
	"github.com/k12r/k12r/internal/auth"
)

//go:embed templates/*.html
var templateFS embed.FS

var pages = template.Must(template.ParseFS(templateFS, "templates/*.html"))

type loginPage struct {
	Next        string
	Error       string
	OIDCEnabled bool
}

type mfaPage struct {
	Enroll bool
	Secret string
	URI    template.URL
	Error  string
}

type homePage struct {
	Username    string
	DisplayName string
	CSRF        string
	Server      string
}

func (s *Server) oidcEnabled() bool { return s.cfg.OIDC != nil }

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(status)
	if err := pages.ExecuteTemplate(w, name, data); err != nil {
		s.cfg.Log.Error(err, "Failed to render page", "page", name)
	}
}

func (s *Server) renderLogin(w http.ResponseWriter, status int, next, msg string) {
	s.render(w, status, "login.html", loginPage{Next: next, Error: msg, OIDCEnabled: s.oidcEnabled()})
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

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	s.renderLogin(w, http.StatusOK, safeNext(r.URL.Query().Get("next")), "")
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		http.Error(w, "cross-origin sign-in refused", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	username := strings.TrimSpace(r.PostForm.Get("username"))
	next := safeNext(r.PostForm.Get("next"))
	step, err := s.passwordStep(r, username, r.PostForm.Get("password"), next)
	if err != nil {
		status, _, msg := s.failLogin(r, username, "local", err)
		s.renderLogin(w, status, next, msg)
		return
	}
	if step.challenge != nil {
		if err := s.setMFACookie(w, *step.challenge); err != nil {
			s.cfg.Log.Error(err, "Failed to start MFA step", "user", username)
			s.renderLogin(w, http.StatusInternalServerError, next, "Sign-in failed, try again.")
			return
		}
		http.Redirect(w, r, "/login/mfa", http.StatusSeeOther)
		return
	}
	if err := s.startSession(w, r, step.user, "local", nil); err != nil {
		s.cfg.Log.Error(err, "Failed to start session", "user", step.user.Name)
		s.renderLogin(w, http.StatusInternalServerError, next, "Sign-in failed, try again.")
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) renderMFA(w http.ResponseWriter, status int, ch mfaChallenge, msg string) {
	p := mfaPage{Enroll: ch.Mode == mfaEnroll, Error: msg}
	if p.Enroll {
		e := s.enrollment(ch.User, ch.Secret)
		p.Secret = e.Secret
		p.URI = template.URL(e.URI) //nolint:gosec // otpauth URI built by the server from a random secret
	}
	s.render(w, status, "mfa.html", p)
}

// signInChallenge returns the pending sign-in challenge, if any.
func (s *Server) signInChallenge(r *http.Request) (mfaChallenge, bool) {
	ch, err := s.readMFACookie(r)
	return ch, err == nil && ch.Mode != mfaSelfEnroll
}

func (s *Server) handleMFAPage(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.signInChallenge(r)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.renderMFA(w, http.StatusOK, ch, "")
}

func (s *Server) handleMFAForm(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		http.Error(w, "cross-origin sign-in refused", http.StatusForbidden)
		return
	}
	ch, ok := s.signInChallenge(r)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	user, err := s.mfaStep(r, ch, r.PostForm.Get("code"))
	if err != nil {
		status, _, msg := s.failLogin(r, ch.User, "totp", err)
		s.renderMFA(w, status, ch, msg)
		return
	}
	s.clearMFACookie(w)
	if err := s.startSession(w, r, user, "local+totp", nil); err != nil {
		s.cfg.Log.Error(err, "Failed to start session", "user", user.Name)
		s.renderLogin(w, http.StatusInternalServerError, ch.Next, "Sign-in failed, try again.")
		return
	}
	http.Redirect(w, r, safeNext(ch.Next), http.StatusSeeOther)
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
	s.record(r, audit.TypeLogin, user.Name, http.StatusOK, map[string]any{"method": method})
	return nil
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	id, err := s.auth.Authenticate(r)
	if err != nil || id.Method != auth.MethodSession {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, "home.html", homePage{
		Username: id.User.Name, DisplayName: id.User.Spec.DisplayName,
		CSRF: auth.CSRFToken(id.SessionToken), Server: s.cfg.ExternalURL.String(),
	})
}

func (s *Server) handleLogoutForm(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookie); err == nil && c.Value != "" {
		if subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(auth.CSRFToken(c.Value))) != 1 {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		if sess, err := s.cfg.Sessions.Lookup(r.Context(), c.Value); err == nil {
			s.record(r, audit.TypeLogout, sess.Username, http.StatusSeeOther, map[string]any{"method": "session"})
		}
		if err := s.cfg.Sessions.Delete(r.Context(), c.Value); err != nil {
			s.cfg.Log.Error(err, "Failed to delete session")
		}
	}
	s.clearSessionCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
