package auth_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"golang.org/x/oauth2"

	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/oidctest"
)

// authorize runs the IdP's authorize step and returns the code.
func authorize(t *testing.T, authURL string) string {
	t.Helper()
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return loc.Query().Get("code")
}

func TestOIDCExchange(t *testing.T) {
	idp := oidctest.New(t)
	ctx := context.Background()
	o, err := auth.NewOIDC(ctx, auth.OIDCConfig{
		IssuerURL: idp.Issuer(), ClientID: "k12r", ClientSecret: "s3cret",
		RedirectURL: "http://127.0.0.1:1/auth/oidc/callback",
	})
	if err != nil {
		t.Fatal(err)
	}

	verifier := oauth2.GenerateVerifier()
	claims, err := o.Exchange(ctx, authorize(t, o.AuthCodeURL("st", "n1", verifier)), verifier, "n1")
	if err != nil {
		t.Fatal(err)
	}
	if claims.Email != "erin@example.com" || claims.Name != "Erin" || len(claims.Groups) != 1 || claims.Groups[0] != "acme:eng" {
		t.Fatalf("claims = %+v", claims)
	}

	if _, err := o.Exchange(ctx, authorize(t, o.AuthCodeURL("st", "n1", verifier)), verifier, "other"); err == nil {
		t.Fatal("nonce mismatch must fail")
	}
	if _, err := o.Exchange(ctx, authorize(t, o.AuthCodeURL("st", "n1", verifier)), oauth2.GenerateVerifier(), "n1"); err == nil {
		t.Fatal("wrong PKCE verifier must fail")
	}
	idp.EmailVerified = false
	if _, err := o.Exchange(ctx, authorize(t, o.AuthCodeURL("st", "n1", verifier)), verifier, "n1"); err == nil {
		t.Fatal("unverified e-mail must fail")
	}
}
