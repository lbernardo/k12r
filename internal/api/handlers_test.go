package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/k12r/k12r/internal/apitypes"
	"github.com/k12r/k12r/internal/audit"
	"github.com/k12r/k12r/internal/auth"
)

func TestMe(t *testing.T) {
	e := newEnv(t)

	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/me", nil), "alice"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	me := decode[apitypes.Me](t, rec)
	want := apitypes.Me{
		Username: "alice", Email: "alice@acme.com", AuthProvider: "local", AuthMethod: "certificate",
		Roles: []string{}, Groups: []string{"devs"}, Clusters: []string{"dev"},
	}
	if diff := cmp.Diff(want, me); diff != "" {
		t.Fatalf("me (-want +got):\n%s", diff)
	}

	rec = e.do(e.asSession(httptest.NewRequest("GET", "/api/v1/me", nil), "alice"))
	if me := decode[apitypes.Me](t, rec); me.AuthMethod != "session" || me.CSRFToken == "" {
		t.Fatalf("session me = %+v", me)
	}
}

func TestAuthenticationErrors(t *testing.T) {
	e := newEnv(t)
	rec := e.do(httptest.NewRequest("GET", "/api/v1/me", nil))
	if rec.Code != http.StatusUnauthorized || decode[apitypes.Error](t, rec).Code != "unauthenticated" {
		t.Fatalf("anonymous: %d %s", rec.Code, rec.Body)
	}
	rec = e.do(asCert(httptest.NewRequest("GET", "/api/v1/me", nil), "carol"))
	if rec.Code != http.StatusForbidden || decode[apitypes.Error](t, rec).Code != "user_disabled" {
		t.Fatalf("disabled: %d %s", rec.Code, rec.Body)
	}
}

func TestClusters(t *testing.T) {
	e := newEnv(t)
	got := decode[apitypes.ClusterList](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters", nil), "alice")))
	want := apitypes.ClusterList{Items: []apitypes.Cluster{{Name: "dev", DisplayName: "Dev", Phase: "Connected", Server: "https://k12r.example.com/k8s/dev"}}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("clusters (-want +got):\n%s", diff)
	}
	if got := decode[apitypes.ClusterList](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters", nil), "bob"))); len(got.Items) != 0 {
		t.Fatalf("bob sees %v", got.Items)
	}
}

func TestPasswordChange(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", "old password 123")
	put := func(target string, body apitypes.PasswordChange) *http.Request {
		return httptest.NewRequest("PUT", "/api/v1/users/"+target+"/password", jsonBody(t, body))
	}

	r := e.asSession(put("alice", apitypes.PasswordChange{Password: "new password 456", CurrentPassword: "old password 123"}), "alice")
	r.Header.Del(apitypes.CSRFHeader)
	if rec := e.do(r); rec.Code != http.StatusForbidden || decode[apitypes.Error](t, rec).Code != "csrf" {
		t.Fatalf("missing CSRF: %d %s", rec.Code, rec.Body)
	}

	if rec := e.do(e.asSession(put("alice", apitypes.PasswordChange{Password: "new password 456", CurrentPassword: "wrong"}), "alice")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong current password: %d", rec.Code)
	}
	if rec := e.do(e.asSession(put("alice", apitypes.PasswordChange{Password: "new password 456", CurrentPassword: "old password 123"}), "alice")); rec.Code != http.StatusNoContent {
		t.Fatalf("self change: %d %s", rec.Code, rec.Body)
	}
	if err := e.creds.Verify(context.Background(), "alice", "new password 456"); err != nil {
		t.Fatalf("new password not stored: %v", err)
	}

	if rec := e.do(asCert(put("alice", apitypes.PasswordChange{Password: "bob was here 789"}), "bob")); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin changing someone else: %d", rec.Code)
	}
	if rec := e.do(asCert(put("alice", apitypes.PasswordChange{Password: "set by admin 000"}), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("admin reset: %d %s", rec.Code, rec.Body)
	}
	if ev, ok := e.audit.last(audit.TypePasswordChanged); !ok || ev.Username != "root" || ev.Details["target"] != "alice" {
		t.Fatalf("audit event = %+v", ev)
	}
	if rec := e.do(asCert(put("dave", apitypes.PasswordChange{Password: "oidc users have none"}), "root")); rec.Code != http.StatusBadRequest {
		t.Fatalf("oidc user: %d", rec.Code)
	}
	if rec := e.do(asCert(put("alice", apitypes.PasswordChange{Password: "short"}), "root")); rec.Code != http.StatusBadRequest || decode[apitypes.Error](t, rec).Code != "weak_password" {
		t.Fatalf("weak password: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(put("ghost", apitypes.PasswordChange{Password: "nobody home 1234"}), "root")); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown user: %d", rec.Code)
	}
}

func TestLogoutEndsSession(t *testing.T) {
	e := newEnv(t)
	rec := e.do(e.asSession(httptest.NewRequest("POST", "/api/v1/auth/logout", nil), "alice"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	if e.sessions.Count() != 0 {
		t.Fatal("session not deleted")
	}
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].Name != auth.SessionCookie || c[0].MaxAge >= 0 {
		t.Fatalf("cookie not cleared: %+v", c)
	}
	if _, ok := e.audit.last(audit.TypeLogout); !ok {
		t.Fatal("logout not audited")
	}
}

func TestCACertificate(t *testing.T) {
	e := newEnv(t)
	rec := e.do(httptest.NewRequest("GET", "/ca.crt", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != string(e.ca.CertPEM) {
		t.Fatalf("GET /ca.crt: %d", rec.Code)
	}
}
