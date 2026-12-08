package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/k12r/k12r/api/v1alpha1"
	"github.com/k12r/k12r/internal/audit"
	"github.com/k12r/k12r/internal/auth"
)

func loginForm(username, password, next string) *http.Request {
	form := url.Values{"username": {username}, "password": {password}, "next": {next}}
	r := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func TestLoginPage(t *testing.T) {
	e := newEnv(t)
	rec := e.do(httptest.NewRequest("GET", "/login?next=/cli/login%3Fport%3D9999", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `name="password"`) || !strings.Contains(body, `value="/cli/login?port=9999"`) {
		t.Fatalf("login page: %d\n%s", rec.Code, body)
	}
	if strings.Contains(body, "/auth/oidc/start") {
		t.Fatal("SSO link shown without OIDC configured")
	}
}

func TestLocalLogin(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", "correct horse battery")

	rec := e.do(loginForm("alice", "wrong horse battery", "/"))
	if rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("wrong password: %d cookies=%v", rec.Code, rec.Result().Cookies())
	}
	if ev, ok := e.audit.last(audit.TypeLoginFailed); !ok || ev.Username != "alice" {
		t.Fatalf("failed login not audited: %+v", ev)
	}

	rec = e.do(loginForm("alice", "correct horse battery", "/cli/login?port=9999"))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/cli/login?port=9999" {
		t.Fatalf("login: %d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != auth.SessionCookie || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie = %+v", cookies)
	}
	if e.sessions.Count() != 1 {
		t.Fatalf("sessions = %d", e.sessions.Count())
	}
	if _, ok := e.audit.last(audit.TypeLogin); !ok {
		t.Fatal("login not audited")
	}
	var alice v1alpha1.User
	_ = e.client.Get(context.Background(), types.NamespacedName{Name: "alice"}, &alice)
	if alice.Status.LastLogin == nil || !alice.Status.LastLogin.Time.Equal(now) {
		t.Fatalf("lastLogin = %v", alice.Status.LastLogin)
	}
	if alice.Status.Groups == nil {
		t.Fatal("the status patch must not wipe computed fields")
	}
}

func TestLoginRefusals(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", "correct horse battery")
	e.setPassword("carol", "correct horse battery")

	if rec := e.do(loginForm("alice", "correct horse battery", "//evil.example/x")); rec.Header().Get("Location") != "/" {
		t.Fatalf("open redirect: Location=%q", rec.Header().Get("Location"))
	}
	for _, name := range []string{"carol", "dave", "ghost"} {
		if rec := e.do(loginForm(name, "correct horse battery", "/")); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, rec.Code)
		}
	}
	r := loginForm("alice", "correct horse battery", "/")
	r.Header.Set("Origin", "https://evil.example")
	if rec := e.do(r); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin login: %d", rec.Code)
	}
}

func TestHomeAndLogoutForm(t *testing.T) {
	e := newEnv(t)
	if rec := e.do(httptest.NewRequest("GET", "/", nil)); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("anonymous home: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	token, _, _ := e.sessions.Create(context.Background(), "alice", "", "")
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
	rec := e.do(r)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "alice") || !strings.Contains(rec.Body.String(), auth.CSRFToken(token)) {
		t.Fatalf("home: %d\n%s", rec.Code, rec.Body)
	}

	post := func(csrf string) *http.Request {
		r := httptest.NewRequest("POST", "/logout", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
		return r
	}
	e.do(post("forged"))
	if e.sessions.Count() != 1 {
		t.Fatal("logout without a valid CSRF token must keep the session")
	}
	if rec := e.do(post(auth.CSRFToken(token))); rec.Code != http.StatusSeeOther || e.sessions.Count() != 0 {
		t.Fatalf("logout: %d sessions=%d", rec.Code, e.sessions.Count())
	}
}
