package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/oidctest"
)

func newOIDCEnv(t *testing.T, idp *oidctest.Provider, autoProvision bool) (*env, string) {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	base := "http://" + srv.Listener.Addr().String()
	o, err := auth.NewOIDC(context.Background(), auth.OIDCConfig{
		IssuerURL: idp.Issuer(), ClientID: "k12r", ClientSecret: "s3cret",
		RedirectURL: base + "/auth/oidc/callback", AutoProvision: autoProvision,
	})
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(c *api.Config) {
		c.ExternalURL = mustURL(t, base)
		c.OIDC = o
	})
	// The browser's cookie jar runs on the wall clock, so the session cookie
	// must expire relative to it, not to the fixed test clock.
	e.sessions.Now = time.Now
	srv.Config.Handler = e.server
	srv.Start()
	t.Cleanup(srv.Close)
	return e, base
}

// ssoLogin drives a browser through /auth/oidc/start and returns the browser,
// with whatever session it got, and the console URL it landed on.
func ssoLogin(t *testing.T, base string) (*http.Client, *url.URL) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	resp, err := browser.Get(base + "/auth/oidc/start?next=/clusters")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("landed on %s with %d", resp.Request.URL, resp.StatusCode)
	}
	return browser, resp.Request.URL
}

func whoAmI(t *testing.T, browser *http.Client, base string) string {
	t.Helper()
	resp, err := browser.Get(base + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var me apitypes.Me
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&me) != nil {
		t.Fatalf("GET /api/v1/me: %d", resp.StatusCode)
	}
	return me.Username
}

func TestOIDCAutoProvisionsUser(t *testing.T) {
	idp := oidctest.New(t)
	e, base := newOIDCEnv(t, idp, true)

	if got := decode[apitypes.AuthProviders](t, e.do(httptest.NewRequest("GET", "/api/v1/auth/providers", nil))); !got.OIDC {
		t.Fatal("providers must offer SSO when OIDC is configured")
	}
	browser, landed := ssoLogin(t, base)
	if landed.Path != "/clusters" || whoAmI(t, browser, base) != "erin-example-com" {
		t.Fatalf("landed on %s", landed)
	}
	var u v1alpha1.User
	if err := e.client.Get(context.Background(), types.NamespacedName{Name: "erin-example-com"}, &u); err != nil {
		t.Fatal(err)
	}
	if u.Spec.Email != "erin@example.com" || u.Spec.AuthProvider != v1alpha1.AuthProviderOIDC ||
		len(u.Status.IdPGroups) != 1 || u.Status.IdPGroups[0] != "acme:eng" || u.Status.LastLogin == nil {
		t.Fatalf("provisioned user = %+v", u)
	}
	if ev, ok := e.audit.last(audit.TypeLogin); !ok || ev.Details["method"] != "oidc" {
		t.Fatalf("login event = %+v", ev)
	}
}

func TestOIDCMatchesExistingUserByEmail(t *testing.T) {
	idp := oidctest.New(t)
	idp.Email = "DAVE@acme.com"
	_, base := newOIDCEnv(t, idp, true)
	if browser, landed := ssoLogin(t, base); landed.Path != "/clusters" || whoAmI(t, browser, base) != "dave" {
		t.Fatalf("dave landed on %s", landed)
	}
}

func TestOIDCRefusals(t *testing.T) {
	denied := func(t *testing.T, landed *url.URL) {
		t.Helper()
		q := landed.Query()
		if landed.Path != "/login" || q.Get("error") != "sso_denied" || q.Get("next") != "/clusters" {
			t.Fatalf("landed on %s", landed)
		}
	}

	idp := oidctest.New(t)
	idp.Email = "alice@acme.com" // a local account
	e, base := newOIDCEnv(t, idp, true)
	_, landed := ssoLogin(t, base)
	denied(t, landed)
	if e.sessions.Count() != 0 {
		t.Fatal("no session may be created")
	}
	if ev, ok := e.audit.last(audit.TypeLoginFailed); !ok || ev.StatusCode != http.StatusForbidden {
		t.Fatalf("refusal not audited: %+v", ev)
	}

	idp2 := oidctest.New(t)
	idp2.Email = "stranger@example.com"
	_, base2 := newOIDCEnv(t, idp2, false)
	_, landed = ssoLogin(t, base2)
	denied(t, landed)

	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(base + "/auth/oidc/callback?state=forged&code=x")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login?error=sso_expired" {
		t.Fatalf("callback without flow cookie: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}
