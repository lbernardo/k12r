package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

func TestAdminAndReaderRoles(t *testing.T) {
	e := newEnv(t)
	del := func(actor string) int {
		return e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/alice/sessions", nil), actor)).Code
	}
	if code := del("bob"); code != http.StatusForbidden {
		t.Fatalf("no role: %d", code)
	}
	if code := del("vera"); code != http.StatusForbidden {
		t.Fatalf("viewer: %d", code)
	}
	if code := del("root"); code != http.StatusNoContent {
		t.Fatalf("admin: %d", code)
	}
}

func TestMeReportsMFA(t *testing.T) {
	e := newEnv(t, requireMFA)
	me := decode[apitypes.Me](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/me", nil), "root")))
	if me.MFAEnabled || !me.MFARequired {
		t.Fatalf("root me = %+v", me)
	}
	e.enableTOTP("alice")
	me = decode[apitypes.Me](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/me", nil), "alice")))
	if !me.MFAEnabled || me.MFARequired {
		t.Fatalf("alice me = %+v", me)
	}
}

func TestSelfEnrollMFA(t *testing.T) {
	e := newEnv(t)
	start := e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/mfa", struct{}{}), "alice"))
	enr := decode[apitypes.MFAEnrollment](t, start)
	if start.Code != http.StatusOK || enr.Secret == "" || cookie(start, "k12r_mfa") == nil {
		t.Fatalf("start: %d %s", start.Code, start.Body)
	}
	confirm := func(code string) *httptest.ResponseRecorder {
		return e.do(e.asSession(withCookies(jsonReq(t, "POST", "/api/v1/me/mfa/confirm", apitypes.MFACode{Code: code}), start), "alice"))
	}
	if rec := confirm("000000"); rec.Code != http.StatusBadRequest || decode[apitypes.Error](t, rec).Code != "invalid_code" {
		t.Fatalf("wrong code: %d %s", rec.Code, rec.Body)
	}
	if rec := confirm(totp(t, enr.Secret, now)); rec.Code != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	if has, _ := e.creds.HasTOTP(context.Background(), "alice"); !has {
		t.Fatal("TOTP not stored")
	}
	if rec := e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/mfa", struct{}{}), "alice")); rec.Code != http.StatusConflict {
		t.Fatalf("second enrollment: %d", rec.Code)
	}

	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/me/mfa", struct{}{}), "bob")); rec.Code != http.StatusForbidden ||
		decode[apitypes.Error](t, rec).Code != "session_required" {
		t.Fatalf("certificate: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/mfa", struct{}{}), "dave")); rec.Code != http.StatusBadRequest {
		t.Fatalf("OIDC user: %d", rec.Code)
	}
}

func TestDisableMFA(t *testing.T) {
	e := newEnv(t, requireMFA)
	e.setPassword("alice", password)
	secret := e.enableTOTP("alice")
	disable := func(user string, body apitypes.MFADisable) *httptest.ResponseRecorder {
		return e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/mfa/disable", body), user))
	}

	if rec := disable("alice", apitypes.MFADisable{Password: "wrong horse battery", Code: totp(t, secret, now)}); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong password: %d", rec.Code)
	}
	if rec := disable("alice", apitypes.MFADisable{Password: password, Code: totp(t, secret, now)}); rec.Code != http.StatusNoContent {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	if has, _ := e.creds.HasTOTP(context.Background(), "alice"); has {
		t.Fatal("TOTP still stored")
	}
	if ev, ok := e.audit.last(audit.TypeMFADisabled); !ok || ev.Username != "alice" {
		t.Fatalf("audit = %+v", ev)
	}

	e.setPassword("root", password)
	rootSecret := e.enableTOTP("root")
	if rec := disable("root", apitypes.MFADisable{Password: password, Code: totp(t, rootSecret, now)}); rec.Code != http.StatusConflict ||
		decode[apitypes.Error](t, rec).Code != "mfa_required" {
		t.Fatalf("admin with required MFA: %d %s", rec.Code, rec.Body)
	}
}

func TestOwnSessions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, _, _ := e.sessions.Create(ctx, "alice", "10.0.0.9", "other-browser")
	bobs, _, _ := e.sessions.Create(ctx, "bob", "", "")

	list := decode[apitypes.SessionList](t, e.do(e.asSession(httptest.NewRequest("GET", "/api/v1/me/sessions", nil), "alice")))
	if len(list.Items) != 2 {
		t.Fatalf("sessions = %+v", list.Items)
	}
	current := 0
	for _, s := range list.Items {
		if s.Current {
			current++
		}
	}
	if current != 1 {
		t.Fatalf("want exactly one current session: %+v", list.Items)
	}

	del := func(id string) int {
		return e.do(e.asSession(httptest.NewRequest("DELETE", "/api/v1/me/sessions/"+id, nil), "alice")).Code
	}
	if code := del(auth.SessionID(bobs)); code != http.StatusNotFound {
		t.Fatalf("deleting bob's session: %d", code)
	}
	if code := del(auth.SessionID(other)); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if _, err := e.sessions.Lookup(ctx, other); err == nil {
		t.Fatal("session still valid")
	}
	if ev, ok := e.audit.last(audit.TypeSessionsRevoked); !ok || ev.Details["target"] != "alice" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestAdminUserActions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.enableTOTP("alice")
	_, _, _ = e.sessions.Create(ctx, "alice", "", "")

	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/alice/mfa", nil), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("reset MFA: %d %s", rec.Code, rec.Body)
	}
	if has, _ := e.creds.HasTOTP(ctx, "alice"); has {
		t.Fatal("TOTP not reset")
	}
	if ev, _ := e.audit.last(audit.TypeMFADisabled); ev.Username != "root" || ev.Details["target"] != "alice" {
		t.Fatalf("audit = %+v", ev)
	}
	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/ghost/mfa", nil), "root")); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown user: %d", rec.Code)
	}

	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/alice/sessions", nil), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d", rec.Code)
	}
	if list, _ := e.sessions.List(ctx, "alice"); len(list) != 0 {
		t.Fatalf("sessions left: %+v", list)
	}

	_, _, _ = e.sessions.Create(ctx, "alice", "", "")
	put := jsonReq(t, "PUT", "/api/v1/users/alice/password", apitypes.PasswordChange{Password: "set by admin 000"})
	if rec := e.do(asCert(put, "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("password reset: %d", rec.Code)
	}
	if list, _ := e.sessions.List(ctx, "alice"); len(list) != 0 {
		t.Fatal("a password reset by an admin must end the user's sessions")
	}
}
