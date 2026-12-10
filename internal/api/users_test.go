package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
)

func (e *env) getUser(name string) v1alpha1.User {
	e.t.Helper()
	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/users/"+name, nil), "vera"))
	if rec.Code != http.StatusOK {
		e.t.Fatalf("get user %s: %d %s", name, rec.Code, rec.Body)
	}
	return decode[v1alpha1.User](e.t, rec)
}

func (e *env) putUser(actor string, u v1alpha1.User) *httptest.ResponseRecorder {
	return e.do(asCert(jsonReq(e.t, "PUT", "/api/v1/users/"+u.Name, u), actor))
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	return decode[apitypes.Error](t, rec).Code
}

func TestUserGuards(t *testing.T) {
	e := newEnv(t)

	root := e.getUser("root")
	root.Spec.Disabled = true
	if rec := e.putUser("root", root); errCode(t, rec) != "cannot_disable_self" {
		t.Fatalf("self disable: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/root", nil), "root")); errCode(t, rec) != "cannot_delete_self" {
		t.Fatalf("self delete: %d %s", rec.Code, rec.Body)
	}
	root = e.getUser("root")
	root.Spec.Roles = nil
	if rec := e.putUser("root", root); rec.Code != http.StatusConflict || errCode(t, rec) != "last_admin" {
		t.Fatalf("dropping the last admin: %d %s", rec.Code, rec.Body)
	}
	alice := e.getUser("alice")
	alice.Spec.AuthProvider = v1alpha1.AuthProviderOIDC
	if rec := e.putUser("root", alice); rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "immutable_field" {
		t.Fatalf("changing authProvider: %d %s", rec.Code, rec.Body)
	}

	ana := v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "ana"},
		Spec:       v1alpha1.UserSpec{Email: "ana@acme.com", Roles: []v1alpha1.PlatformRole{v1alpha1.RoleAdmin}},
	}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/users", ana), "root")); rec.Code != http.StatusCreated {
		t.Fatalf("create ana: %d %s", rec.Code, rec.Body)
	}
	if rec := e.putUser("root", root); rec.Code != http.StatusOK {
		t.Fatalf("with a second admin root may drop the role: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/ana", nil), "root")); rec.Code != http.StatusForbidden {
		t.Fatalf("root is no longer an admin: %d", rec.Code)
	}
}

func TestDisablingOrDeletingUserRevokesSessions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, _, _ = e.sessions.Create(ctx, "alice", "", "")
	_, _, _ = e.sessions.Create(ctx, "bob", "", "")

	alice := e.getUser("alice")
	alice.Spec.Disabled = true
	if rec := e.putUser("root", alice); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	if l, _ := e.sessions.List(ctx, "alice"); len(l) != 0 {
		t.Fatalf("alice sessions = %+v", l)
	}
	if ev, ok := e.audit.last(audit.TypeSessionsRevoked); !ok || ev.Details["target"] != "alice" {
		t.Fatalf("audit = %+v", ev)
	}

	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/bob", nil), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("delete bob: %d %s", rec.Code, rec.Body)
	}
	if l, _ := e.sessions.List(ctx, "bob"); len(l) != 0 {
		t.Fatalf("bob sessions = %+v", l)
	}
}
