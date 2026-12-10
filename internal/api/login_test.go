package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

const password = "correct horse battery"

func loginJSON(t *testing.T, username string) *http.Request {
	return jsonReq(t, "POST", "/api/v1/auth/login", apitypes.LoginRequest{Username: username, Password: password})
}

func mfaJSON(t *testing.T, code string, prev *httptest.ResponseRecorder) *http.Request {
	r := jsonReq(t, "POST", "/api/v1/auth/mfa", apitypes.MFACode{Code: code})
	if prev != nil {
		withCookies(r, prev)
	}
	return r
}

func requireMFA(c *api.Config) { c.RequireAdminMFA = true }

func TestAuthProviders(t *testing.T) {
	e := newEnv(t)
	got := decode[apitypes.AuthProviders](t, e.do(httptest.NewRequest("GET", "/api/v1/auth/providers", nil)))
	if !got.Local || got.OIDC {
		t.Fatalf("providers = %+v", got)
	}
}

func TestAPILoginWithoutMFA(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", password)

	rec := e.do(loginJSON(t, "alice"))
	if rec.Code != http.StatusOK || decode[apitypes.LoginResponse](t, rec).Status != apitypes.LoginOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	if cookie(rec, auth.SessionCookie) == nil || e.sessions.Count() != 1 {
		t.Fatalf("no session: cookies=%v sessions=%d", rec.Result().Cookies(), e.sessions.Count())
	}
	if ev, ok := e.audit.last(audit.TypeLogin); !ok || ev.Username != "alice" || ev.Details["method"] != "local" {
		t.Fatalf("login event = %+v", ev)
	}
}

func TestAPILoginRefusals(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", password)

	r := httptest.NewRequest("POST", "/api/v1/auth/login", jsonBody(t, apitypes.LoginRequest{Username: "alice", Password: password}))
	r.Header.Set("Content-Type", "text/plain")
	if rec := e.do(r); rec.Code != http.StatusForbidden || decode[apitypes.Error](t, rec).Code != "cross_origin" {
		t.Fatalf("non-JSON body: %d %s", rec.Code, rec.Body)
	}
	r = loginJSON(t, "alice")
	r.Header.Set("Origin", "https://evil.example")
	if rec := e.do(r); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin: %d", rec.Code)
	}

	bad := apitypes.LoginRequest{Username: "alice", Password: "wrong horse battery"}
	for i := range 5 {
		rec := e.do(jsonReq(t, "POST", "/api/v1/auth/login", bad))
		if rec.Code != http.StatusUnauthorized || decode[apitypes.Error](t, rec).Code != "invalid_credentials" {
			t.Fatalf("attempt %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	rec := e.do(loginJSON(t, "alice"))
	if rec.Code != http.StatusTooManyRequests || decode[apitypes.Error](t, rec).Code != "too_many_attempts" {
		t.Fatalf("after 5 failures: %d %s", rec.Code, rec.Body)
	}
	if ev, ok := e.audit.last(audit.TypeLoginFailed); !ok || ev.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("rate limit not audited: %+v", ev)
	}
	if e.sessions.Count() != 0 {
		t.Fatal("a refused login created a session")
	}
}

func TestAPILoginEnrollsAdminInTOTP(t *testing.T) {
	e := newEnv(t, requireMFA)
	e.setPassword("root", password)

	rec := e.do(loginJSON(t, "root"))
	resp := decode[apitypes.LoginResponse](t, rec)
	if rec.Code != http.StatusOK || resp.Status != apitypes.LoginMFAEnrollmentRequired || resp.Enrollment == nil ||
		resp.Enrollment.Secret == "" || !strings.HasPrefix(resp.Enrollment.URI, "otpauth://totp/") {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	if cookie(rec, auth.SessionCookie) != nil || cookie(rec, "k12r_mfa") == nil {
		t.Fatal("the session must wait for the second factor")
	}

	if r := e.do(mfaJSON(t, "000000", rec)); r.Code != http.StatusUnauthorized || decode[apitypes.Error](t, r).Code != "invalid_code" {
		t.Fatalf("wrong code: %d %s", r.Code, r.Body)
	}
	done := e.do(mfaJSON(t, totp(t, resp.Enrollment.Secret, now), rec))
	if done.Code != http.StatusOK || decode[apitypes.LoginResponse](t, done).Status != apitypes.LoginOK || cookie(done, auth.SessionCookie) == nil {
		t.Fatalf("enrollment: %d %s", done.Code, done.Body)
	}

	var root v1alpha1.User
	_ = e.client.Get(context.Background(), types.NamespacedName{Name: "root"}, &root)
	if !root.Status.MFAEnabled {
		t.Fatal("status.mfaEnabled not set")
	}
	if _, ok := e.audit.last(audit.TypeMFAEnabled); !ok {
		t.Fatal("enrollment not audited")
	}
	if ev, _ := e.audit.last(audit.TypeLogin); ev.Details["method"] != "local+totp" {
		t.Fatalf("login method = %v", ev.Details["method"])
	}
}

func TestAPILoginVerifiesTOTP(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", password)
	secret := e.enableTOTP("alice")
	code := totp(t, secret, now)

	rec := e.do(loginJSON(t, "alice"))
	if decode[apitypes.LoginResponse](t, rec).Status != apitypes.LoginMFARequired || cookie(rec, auth.SessionCookie) != nil {
		t.Fatalf("login: %s", rec.Body)
	}
	if r := e.do(mfaJSON(t, code, rec)); r.Code != http.StatusOK {
		t.Fatalf("valid code: %d %s", r.Code, r.Body)
	}

	rec = e.do(loginJSON(t, "alice"))
	if r := e.do(mfaJSON(t, code, rec)); r.Code != http.StatusUnauthorized || decode[apitypes.Error](t, r).Code != "invalid_code" {
		t.Fatalf("replayed code: %d %s", r.Code, r.Body)
	}
	if r := e.do(mfaJSON(t, code, nil)); r.Code != http.StatusUnauthorized || decode[apitypes.Error](t, r).Code != "mfa_expired" {
		t.Fatalf("no challenge: %d %s", r.Code, r.Body)
	}
}

func TestAPILoginRecordsLastLogin(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", password)

	rec := e.do(loginJSON(t, "alice"))
	c := cookie(rec, auth.SessionCookie)
	if rec.Code != http.StatusOK || c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("login: %d cookie=%+v", rec.Code, c)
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

func TestAPILoginRefusesUnusableAccounts(t *testing.T) {
	e := newEnv(t)
	e.setPassword("carol", password)                          // disabled
	for _, name := range []string{"carol", "dave", "ghost"} { // disabled, OIDC, unknown
		rec := e.do(loginJSON(t, name))
		if rec.Code != http.StatusUnauthorized || decode[apitypes.Error](t, rec).Code != "invalid_credentials" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if e.sessions.Count() != 0 {
		t.Fatal("a refused login created a session")
	}
}
