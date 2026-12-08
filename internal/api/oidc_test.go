package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/k12r/k12r/api/v1alpha1"
	"github.com/k12r/k12r/internal/api"
	"github.com/k12r/k12r/internal/audit"
	"github.com/k12r/k12r/internal/auth"
	"github.com/k12r/k12r/internal/auth/oidctest"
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
	srv.Config.Handler = e.server
	srv.Start()
	t.Cleanup(srv.Close)
	return e, base
}

// ssoLogin drives a browser through /auth/oidc/start and returns the final page.
func ssoLogin(t *testing.T, base string) (int, string) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	resp, err := browser.Get(base + "/auth/oidc/start?next=/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestOIDCAutoProvisionsUser(t *testing.T) {
	idp := oidctest.New(t)
	e, base := newOIDCEnv(t, idp, true)

	if rec := e.do(httptest.NewRequest("GET", "/login", nil)); !strings.Contains(rec.Body.String(), "/auth/oidc/start") {
		t.Fatal("login page must offer SSO when OIDC is configured")
	}

	status, body := ssoLogin(t, base)
	if status != http.StatusOK || !strings.Contains(body, "erin-example-com") {
		t.Fatalf("final page: %d\n%s", status, body)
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
	if status, body := ssoLogin(t, base); status != http.StatusOK || !strings.Contains(body, "<strong>dave</strong>") {
		t.Fatalf("dave: %d\n%s", status, body)
	}
}

func TestOIDCRefusals(t *testing.T) {
	idp := oidctest.New(t)
	idp.Email = "alice@acme.com" // a local account
	e, base := newOIDCEnv(t, idp, true)
	if status, _ := ssoLogin(t, base); status != http.StatusForbidden {
		t.Fatalf("local account through OIDC: %d", status)
	}
	if e.sessions.Count() != 0 {
		t.Fatal("no session may be created")
	}
	if _, ok := e.audit.last(audit.TypeLoginFailed); !ok {
		t.Fatal("refusal not audited")
	}

	idp2 := oidctest.New(t)
	idp2.Email = "stranger@example.com"
	_, base2 := newOIDCEnv(t, idp2, false)
	if status, _ := ssoLogin(t, base2); status != http.StatusForbidden {
		t.Fatalf("unknown user without auto-provisioning: %d", status)
	}

	resp, err := http.Get(base + "/auth/oidc/callback?state=forged&code=x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("callback without flow cookie: %d", resp.StatusCode)
	}
}
