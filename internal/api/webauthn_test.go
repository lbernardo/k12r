package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/descope/virtualwebauthn"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

var testRP = virtualwebauthn.RelyingParty{Name: "k12r", ID: "k12r.example.com", Origin: "https://k12r.example.com"}

// fakeKey is a software authenticator standing in for Touch ID or a USB key.
type fakeKey struct {
	authn virtualwebauthn.Authenticator
	cred  virtualwebauthn.Credential
}

func newFakeKey() *fakeKey {
	return &fakeKey{authn: virtualwebauthn.NewAuthenticator(), cred: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)}
}

// register answers creation options as navigator.credentials.create would.
func (k *fakeKey) register(t *testing.T, options *httptest.ResponseRecorder) json.RawMessage {
	t.Helper()
	if options.Code != http.StatusOK {
		t.Fatalf("creation options: %d %s", options.Code, options.Body)
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(options.Body.String())
	if err != nil {
		t.Fatal(err)
	}
	if opts.RelyingPartyID != testRP.ID {
		t.Fatalf("rp id = %q", opts.RelyingPartyID)
	}
	resp := virtualwebauthn.CreateAttestationResponse(testRP, k.authn, k.cred, *opts)
	k.authn.AddCredential(k.cred)
	return json.RawMessage(resp)
}

// assert answers request options as navigator.credentials.get would.
func (k *fakeKey) assert(t *testing.T, options *httptest.ResponseRecorder) json.RawMessage {
	t.Helper()
	if options.Code != http.StatusOK {
		t.Fatalf("request options: %d %s", options.Code, options.Body)
	}
	opts, err := virtualwebauthn.ParseAssertionOptions(options.Body.String())
	if err != nil {
		t.Fatal(err)
	}
	return json.RawMessage(virtualwebauthn.CreateAssertionResponse(testRP, k.authn, k.cred, *opts))
}

// addSecurityKey registers a key for the user through the profile endpoints.
func (e *env) addSecurityKey(username, name string) *fakeKey {
	e.t.Helper()
	k := newFakeKey()
	start := e.do(e.asSession(jsonReq(e.t, "POST", "/api/v1/me/webauthn", struct{}{}), username))
	body := apitypes.WebAuthnResponse{Name: name, Credential: k.register(e.t, start)}
	rec := e.do(e.asSession(withCookies(jsonReq(e.t, "POST", "/api/v1/me/webauthn/confirm", body), start), username))
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("confirm security key: %d %s", rec.Code, rec.Body)
	}
	return k
}

func (e *env) loadUser(name string) *v1alpha1.User {
	e.t.Helper()
	var u v1alpha1.User
	if err := e.client.Get(context.Background(), types.NamespacedName{Name: name}, &u); err != nil {
		e.t.Fatal(err)
	}
	return &u
}

func (e *env) myMFA(username string) apitypes.MFAStatus {
	e.t.Helper()
	return decode[apitypes.MFAStatus](e.t, e.do(e.asSession(httptest.NewRequest("GET", "/api/v1/me/mfa", nil), username)))
}

func TestSelfRegisterSecurityKey(t *testing.T) {
	e := newEnv(t)
	if !decode[apitypes.AuthProviders](t, e.do(httptest.NewRequest("GET", "/api/v1/auth/providers", nil))).WebAuthn {
		t.Fatal("security keys should be available on an HTTPS host name")
	}

	k := newFakeKey()
	start := e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/webauthn", struct{}{}), "alice"))
	attestation := k.register(t, start)
	confirm := func(body apitypes.WebAuthnResponse, prev *httptest.ResponseRecorder) *httptest.ResponseRecorder {
		r := jsonReq(t, "POST", "/api/v1/me/webauthn/confirm", body)
		if prev != nil {
			withCookies(r, prev)
		}
		return e.do(e.asSession(r, "alice"))
	}
	if rec := confirm(apitypes.WebAuthnResponse{Credential: attestation}, nil); rec.Code != http.StatusConflict {
		t.Fatalf("without the registration cookie: %d %s", rec.Code, rec.Body)
	}
	if rec := confirm(apitypes.WebAuthnResponse{Credential: json.RawMessage(`{"id":"x"}`)}, start); rec.Code != http.StatusBadRequest ||
		decode[apitypes.Error](t, rec).Code != "invalid_security_key" {
		t.Fatalf("garbage credential: %d %s", rec.Code, rec.Body)
	}
	rec := confirm(apitypes.WebAuthnResponse{Name: "  MacBook   Touch ID ", Credential: attestation}, start)
	key := decode[apitypes.SecurityKey](t, rec)
	if rec.Code != http.StatusCreated || key.Name != "MacBook Touch ID" || key.ID == "" {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}

	st := e.myMFA("alice")
	if st.TOTP || len(st.SecurityKeys) != 1 || st.SecurityKeys[0].ID != key.ID || st.SecurityKeys[0].LastUsedAt != nil {
		t.Fatalf("mfa status = %+v", st)
	}
	if !e.loadUser("alice").Status.MFAEnabled {
		t.Fatal("status.mfaEnabled not set")
	}
	if ev, ok := e.audit.last(audit.TypeMFAEnabled); !ok || ev.Details["method"] != "webauthn" || ev.Details["key"] != "MacBook Touch ID" {
		t.Fatalf("audit = %+v", ev)
	}

	// The same authenticator cannot be registered twice.
	again := e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/webauthn", struct{}{}), "alice"))
	opts, err := virtualwebauthn.ParseAttestationOptions(again.Body.String())
	if err != nil || !k.cred.IsExcludedForAttestation(*opts) {
		t.Fatalf("registered key not excluded: %v %+v", err, opts)
	}

	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/me/webauthn", struct{}{}), "bob")); rec.Code != http.StatusForbidden {
		t.Fatalf("certificate: %d", rec.Code)
	}
	if rec := e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/webauthn", struct{}{}), "dave")); rec.Code != http.StatusBadRequest {
		t.Fatalf("OIDC user: %d", rec.Code)
	}
}

func TestAPILoginWithSecurityKey(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", password)
	k := e.addSecurityKey("alice", "YubiKey")

	sessions := e.sessions.Count()
	login := e.do(loginJSON(t, "alice"))
	resp := decode[apitypes.LoginResponse](t, login)
	if resp.Status != apitypes.LoginMFARequired || !slices.Equal(resp.Methods, []string{"webauthn"}) {
		t.Fatalf("login: %+v", resp)
	}
	if e.sessions.Count() != sessions {
		t.Fatal("a session must wait for the second factor")
	}
	options := e.do(withCookies(jsonReq(t, "POST", "/api/v1/auth/webauthn/options", struct{}{}), login))

	// A key the user does not have is refused.
	stranger := newFakeKey()
	rec := e.do(withCookies(jsonReq(t, "POST", "/api/v1/auth/webauthn", apitypes.WebAuthnResponse{Credential: stranger.assert(t, options)}), options))
	if rec.Code != http.StatusUnauthorized || decode[apitypes.Error](t, rec).Code != "invalid_security_key" {
		t.Fatalf("unknown key: %d %s", rec.Code, rec.Body)
	}
	if ev, _ := e.audit.last(audit.TypeLoginFailed); ev.Details["method"] != "webauthn" {
		t.Fatalf("failure audit = %+v", ev)
	}

	rec = e.do(withCookies(jsonReq(t, "POST", "/api/v1/auth/webauthn", apitypes.WebAuthnResponse{Credential: k.assert(t, options)}), options))
	if rec.Code != http.StatusOK || decode[apitypes.LoginResponse](t, rec).Status != apitypes.LoginOK {
		t.Fatalf("webauthn: %d %s", rec.Code, rec.Body)
	}
	if cookie(rec, auth.SessionCookie) == nil {
		t.Fatal("no session cookie")
	}
	if ev, _ := e.audit.last(audit.TypeLogin); ev.Username != "alice" || ev.Details["method"] != "local+webauthn" {
		t.Fatalf("login audit = %+v", ev)
	}
	if st := e.myMFA("alice"); st.SecurityKeys[0].LastUsedAt == nil {
		t.Fatalf("last use not recorded: %+v", st)
	}

	// Without a ceremony in progress there is nothing to answer.
	if rec := e.do(jsonReq(t, "POST", "/api/v1/auth/webauthn", apitypes.WebAuthnResponse{Credential: k.assert(t, options)})); rec.Code != http.StatusUnauthorized ||
		decode[apitypes.Error](t, rec).Code != "mfa_expired" {
		t.Fatalf("no cookie: %d %s", rec.Code, rec.Body)
	}
}

func TestAPILoginOffersBothFactors(t *testing.T) {
	e := newEnv(t)
	e.setPassword("alice", password)
	secret := e.enableTOTP("alice")
	e.addSecurityKey("alice", "")

	login := e.do(loginJSON(t, "alice"))
	if resp := decode[apitypes.LoginResponse](t, login); !slices.Equal(resp.Methods, []string{"totp", "webauthn"}) {
		t.Fatalf("methods = %v", resp.Methods)
	}
	if rec := e.do(mfaJSON(t, totp(t, secret, now), login)); rec.Code != http.StatusOK {
		t.Fatalf("TOTP still works: %d %s", rec.Code, rec.Body)
	}
	if st := e.myMFA("alice"); !st.TOTP || st.SecurityKeys[0].Name != "Security key" {
		t.Fatalf("mfa status = %+v", st)
	}
}

func TestAPILoginEnrollsAdminWithSecurityKey(t *testing.T) {
	e := newEnv(t, requireMFA)
	e.setPassword("root", password)

	login := e.do(loginJSON(t, "root"))
	resp := decode[apitypes.LoginResponse](t, login)
	if resp.Status != apitypes.LoginMFAEnrollmentRequired || !slices.Equal(resp.Methods, []string{"totp", "webauthn"}) || resp.Enrollment == nil {
		t.Fatalf("login: %+v", resp)
	}
	options := e.do(withCookies(jsonReq(t, "POST", "/api/v1/auth/webauthn/options", struct{}{}), login))
	k := newFakeKey()
	body := apitypes.WebAuthnResponse{Name: "Windows Hello", Credential: k.register(t, options)}
	rec := e.do(withCookies(jsonReq(t, "POST", "/api/v1/auth/webauthn", body), options))
	if rec.Code != http.StatusOK || decode[apitypes.LoginResponse](t, rec).Status != apitypes.LoginOK {
		t.Fatalf("enroll: %d %s", rec.Code, rec.Body)
	}
	if !e.loadUser("root").Status.MFAEnabled {
		t.Fatal("status.mfaEnabled not set")
	}

	// Next time the key is asked for, not enrollment.
	if resp := decode[apitypes.LoginResponse](t, e.do(loginJSON(t, "root"))); resp.Status != apitypes.LoginMFARequired {
		t.Fatalf("second login: %+v", resp)
	}
}

func TestRemoveSecurityKey(t *testing.T) {
	e := newEnv(t, requireMFA)
	remove := func(user, id, pw string) *httptest.ResponseRecorder {
		return e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/webauthn/"+id+"/remove", apitypes.SecurityKeyRemove{Password: pw}), user))
	}

	e.setPassword("alice", password)
	e.addSecurityKey("alice", "Old key")
	id := e.myMFA("alice").SecurityKeys[0].ID
	if rec := remove("alice", id, "wrong horse battery"); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong password: %d", rec.Code)
	}
	if rec := remove("alice", "nope", password); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown key: %d", rec.Code)
	}
	if rec := remove("alice", id, password); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if st := e.myMFA("alice"); len(st.SecurityKeys) != 0 || e.loadUser("alice").Status.MFAEnabled {
		t.Fatalf("after remove: %+v", st)
	}
	if ev, _ := e.audit.last(audit.TypeMFADisabled); ev.Details["key"] != "Old key" {
		t.Fatalf("audit = %+v", ev)
	}

	// An admin who must use MFA keeps at least one factor.
	e.setPassword("root", password)
	e.addSecurityKey("root", "")
	rootKey := e.myMFA("root").SecurityKeys[0].ID
	if rec := remove("root", rootKey, password); rec.Code != http.StatusConflict || decode[apitypes.Error](t, rec).Code != "mfa_required" {
		t.Fatalf("last factor of an admin: %d %s", rec.Code, rec.Body)
	}
	// With a key, TOTP is no longer the last factor and can go.
	secret := e.enableTOTP("root")
	disable := jsonReq(t, "POST", "/api/v1/me/mfa/disable", apitypes.MFADisable{Password: password, Code: totp(t, secret, now)})
	if rec := e.do(e.asSession(disable, "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("disable TOTP with a key left: %d %s", rec.Code, rec.Body)
	}
	if !e.loadUser("root").Status.MFAEnabled {
		t.Fatal("the security key still counts as MFA")
	}
}

func TestAdminResetRemovesSecurityKeys(t *testing.T) {
	e := newEnv(t)
	e.enableTOTP("alice")
	e.addSecurityKey("alice", "")

	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/users/alice/mfa", nil), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body)
	}
	if st := e.myMFA("alice"); st.TOTP || len(st.SecurityKeys) != 0 || e.loadUser("alice").Status.MFAEnabled {
		t.Fatalf("after reset: %+v", st)
	}
}

func TestSecurityKeysOffWithoutHostName(t *testing.T) {
	e := newEnv(t, func(c *api.Config) { c.ExternalURL = mustURL(t, "https://10.0.0.1:8443") })
	if decode[apitypes.AuthProviders](t, e.do(httptest.NewRequest("GET", "/api/v1/auth/providers", nil))).WebAuthn {
		t.Fatal("WebAuthn cannot work with an IP address")
	}
	if rec := e.do(e.asSession(jsonReq(t, "POST", "/api/v1/me/webauthn", struct{}{}), "alice")); rec.Code != http.StatusNotFound {
		t.Fatalf("start: %d", rec.Code)
	}
}

// The console dev server proxies the API to the manager; the browser signs
// the dev server's origin into the response, which the proxy cannot rewrite.
func TestSecurityKeyFromProxiedDevServer(t *testing.T) {
	devRP := virtualwebauthn.RelyingParty{Name: "k12r", ID: "localhost", Origin: "http://localhost:5173"}
	enroll := func(e *env) *httptest.ResponseRecorder {
		e.setPassword("root", password)
		login := e.do(loginJSON(t, "root"))
		options := e.do(withCookies(jsonReq(t, "POST", "/api/v1/auth/webauthn/options", struct{}{}), login))
		opts, err := virtualwebauthn.ParseAttestationOptions(options.Body.String())
		if err != nil {
			t.Fatal(err)
		}
		k := newFakeKey()
		body := apitypes.WebAuthnResponse{Credential: json.RawMessage(virtualwebauthn.CreateAttestationResponse(devRP, k.authn, k.cred, *opts))}
		return e.do(withCookies(jsonReq(t, "POST", "/api/v1/auth/webauthn", body), options))
	}
	local := func(origins ...string) func(*api.Config) {
		return func(c *api.Config) {
			c.RequireAdminMFA = true
			c.ExternalURL = mustURL(t, "https://localhost:8443")
			c.WebAuthnOrigins = origins
		}
	}

	if rec := enroll(newEnv(t, local())); rec.Code != http.StatusUnauthorized || decode[apitypes.Error](t, rec).Code != "invalid_security_key" {
		t.Fatalf("unlisted origin: %d %s", rec.Code, rec.Body)
	}
	if rec := enroll(newEnv(t, local("http://localhost:5173"))); rec.Code != http.StatusOK {
		t.Fatalf("listed origin: %d %s", rec.Code, rec.Body)
	}
}

func TestWebAuthnOriginsMustMatchTheHost(t *testing.T) {
	base := newEnv(t)
	for _, origin := range []string{"https://evil.example", "http://k12r.example.com", "https://k12r.example.com/console", "not a url"} {
		_, err := api.New(api.Config{
			Client: base.client, Credentials: base.creds, Sessions: base.sessions, CA: base.ca,
			ExternalURL: mustURL(t, "https://k12r.example.com"), Audit: base.audit, WebAuthnOrigins: []string{origin},
		})
		if err == nil {
			t.Errorf("origin %q accepted", origin)
		}
	}
	e := newEnv(t, func(c *api.Config) { c.WebAuthnOrigins = []string{"https://console.k12r.example.com"} })
	if !decode[apitypes.AuthProviders](t, e.do(httptest.NewRequest("GET", "/api/v1/auth/providers", nil))).WebAuthn {
		t.Fatal("a subdomain origin is valid")
	}
}
