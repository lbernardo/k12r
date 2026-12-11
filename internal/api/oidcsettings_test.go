package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/oidctest"
	"github.com/lbernardo/k12r/internal/settings"
)

func newSSOEnv(t *testing.T, static *auth.OIDCConfig) (*env, *auth.OIDCManager, *settings.MemoryBackend) {
	t.Helper()
	backend := &settings.MemoryBackend{}
	key, _ := settings.DeriveKey([]byte("ca-key"), "settings")
	store, err := settings.New(backend, key)
	if err != nil {
		t.Fatal(err)
	}
	m := &auth.OIDCManager{Store: store, RedirectURL: "https://k12r.example.com/auth/oidc/callback", Static: static}
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(c *api.Config) { c.OIDCManager = m })
	return e, m, backend
}

func putOIDC(e *env, user string, body apitypes.OIDCConfigRequest) *httptest.ResponseRecorder {
	return e.do(asCert(jsonReq(e.t, "PUT", "/api/v1/settings/oidc", body), user))
}

func TestOIDCSettingsAreAdminOnly(t *testing.T) {
	e, _, _ := newSSOEnv(t, nil)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/settings/oidc"}, {"PUT", "/api/v1/settings/oidc"},
		{"DELETE", "/api/v1/settings/oidc"}, {"POST", "/api/v1/settings/oidc/test"},
	} {
		for _, who := range []string{"vera", "alice"} {
			if rec := e.do(asCert(jsonReq(t, c.method, c.path, map[string]string{}), who)); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s as %s: %d", c.method, c.path, who, rec.Code)
			}
		}
	}
	if rec := e.do(jsonReq(t, "GET", "/api/v1/settings/oidc", nil)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", rec.Code)
	}
}

func TestOIDCSettingsSaveAppliesAndHidesTheSecret(t *testing.T) {
	idp := oidctest.New(t)
	e, _, backend := newSSOEnv(t, nil)

	get := func() apitypes.OIDCSettings {
		return decode[apitypes.OIDCSettings](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/settings/oidc", nil), "root")))
	}
	if st := get(); st.Enabled || st.Source != "" || st.RedirectURL != "https://k12r.example.com/auth/oidc/callback" {
		t.Fatalf("initial: %+v", st)
	}
	providers := func() apitypes.AuthProviders {
		return decode[apitypes.AuthProviders](t, e.do(httptest.NewRequest("GET", "/api/v1/auth/providers", nil)))
	}
	if providers().OIDC {
		t.Fatal("SSO must start off")
	}

	rec := putOIDC(e, "root", apitypes.OIDCConfigRequest{IssuerURL: idp.Issuer(), ClientID: "k12r", ClientSecret: "topsecret-value", AutoProvision: true})
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "topsecret-value") {
		t.Fatal("the response leaked the secret")
	}
	st := get()
	if !st.Enabled || st.Source != "console" || !st.SecretSet || st.ClientID != "k12r" || !st.AutoProvision {
		t.Fatalf("after put: %+v", st)
	}
	if !providers().OIDC {
		t.Fatal("hot reload: the login page must offer SSO right away")
	}
	if rec := e.do(httptest.NewRequest("GET", "/auth/oidc/start", nil)); rec.Code != http.StatusFound {
		t.Fatalf("start after save: %d", rec.Code)
	}

	// The same config also shows in the general settings.
	gen := decode[apitypes.Settings](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/settings", nil), "root")))
	if !gen.OIDC.Enabled || gen.OIDC.IssuerURL != idp.Issuer() {
		t.Fatalf("settings: %+v", gen.OIDC)
	}

	// Audit event without the secret.
	ev, ok := e.audit.last(audit.TypeConfigOIDCUpdated)
	if !ok || ev.Username != "root" || ev.Details["secretChanged"] != true || ev.Details["issuerURL"] != idp.Issuer() {
		t.Fatalf("audit: %+v", ev)
	}
	raw, _ := json.Marshal(ev)
	if strings.Contains(string(raw), "topsecret-value") {
		t.Fatal("the audit event leaked the secret")
	}
	if e, _, _ := backend.Get(context.Background(), auth.OIDCSettingsKey); strings.Contains(string(e.Value), "topsecret-value") {
		t.Fatal("the secret is stored in clear text")
	}

	// Disable.
	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/settings/oidc", nil), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if providers().OIDC || get().Enabled {
		t.Fatal("SSO should be off")
	}
	if rec := e.do(httptest.NewRequest("GET", "/auth/oidc/start", nil)); rec.Code != http.StatusNotFound {
		t.Fatalf("start after disable: %d", rec.Code)
	}
	if ev, _ := e.audit.last(audit.TypeConfigOIDCUpdated); ev.Details["action"] != "disabled" {
		t.Fatalf("audit: %+v", ev)
	}
}

func TestOIDCSettingsRejectsBadConfigAndKeepsTheWorkingOne(t *testing.T) {
	idp := oidctest.New(t)
	e, m, _ := newSSOEnv(t, nil)
	if rec := putOIDC(e, "root", apitypes.OIDCConfigRequest{IssuerURL: idp.Issuer(), ClientID: "k12r", ClientSecret: "s"}); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	old := m.Current()
	rec := putOIDC(e, "root", apitypes.OIDCConfigRequest{IssuerURL: "http://127.0.0.1:1", ClientID: "k12r"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "openid-configuration") {
		t.Fatalf("unreachable issuer: %d %s", rec.Code, rec.Body)
	}
	if rec := putOIDC(e, "root", apitypes.OIDCConfigRequest{IssuerURL: idp.Issuer()}); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing client id: %d", rec.Code)
	}
	if m.Current() != old {
		t.Fatal("the working client was replaced")
	}
}

func TestOIDCSettingsTest(t *testing.T) {
	idp := oidctest.New(t)
	e, m, _ := newSSOEnv(t, nil)
	rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/settings/oidc/test", apitypes.OIDCConfigRequest{IssuerURL: idp.Issuer(), ClientID: "k12r"}), "root"))
	if rec.Code != http.StatusOK {
		t.Fatalf("test: %d %s", rec.Code, rec.Body)
	}
	if res := decode[apitypes.OIDCTestResult](t, rec); res.Issuer != idp.Issuer() || res.AuthorizationEndpoint == "" {
		t.Fatalf("result: %+v", res)
	}
	if m.Current() != nil {
		t.Fatal("testing must not apply anything")
	}
	rec = e.do(asCert(jsonReq(t, "POST", "/api/v1/settings/oidc/test", apitypes.OIDCConfigRequest{IssuerURL: "http://127.0.0.1:1", ClientID: "k12r"}), "root"))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "could not read the discovery document") {
		t.Fatalf("bad issuer: %d %s", rec.Code, rec.Body)
	}
}

func TestOIDCSettingsFromHelmAreReadOnly(t *testing.T) {
	idp := oidctest.New(t)
	e, _, _ := newSSOEnv(t, &auth.OIDCConfig{IssuerURL: idp.Issuer(), ClientID: "helm-client", ClientSecret: "x", GroupsClaim: "roles"})
	st := decode[apitypes.OIDCSettings](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/settings/oidc", nil), "root")))
	if !st.Enabled || st.Source != "helm" || st.ClientID != "helm-client" || !st.SecretSet || st.GroupsClaim != "roles" {
		t.Fatalf("state: %+v", st)
	}
	if rec := putOIDC(e, "root", apitypes.OIDCConfigRequest{IssuerURL: idp.Issuer(), ClientID: "other"}); rec.Code != http.StatusConflict {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/settings/oidc", nil), "root")); rec.Code != http.StatusConflict {
		t.Fatalf("delete: %d", rec.Code)
	}
	if _, ok := e.audit.last(audit.TypeConfigOIDCUpdated); ok {
		t.Fatal("refused changes must not be audited as updates")
	}
}

func TestLocalLoginKeepsWorkingWhenSSOIsBroken(t *testing.T) {
	idp := oidctest.New(t)
	e, _, _ := newSSOEnv(t, nil)
	_ = putOIDC(e, "root", apitypes.OIDCConfigRequest{IssuerURL: idp.Issuer(), ClientID: "k12r"})
	e.setPassword("root", "correct horse battery staple")
	idp.Server.Close() // the identity provider goes away
	rec := e.do(jsonReq(t, "POST", "/api/v1/auth/login", apitypes.LoginRequest{Username: "root", Password: "correct horse battery staple"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("local login: %d %s", rec.Code, rec.Body)
	}
}
