package api_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

func newCSR(t *testing.T) string {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "k12r-cli"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

func certCN(t *testing.T, certPEM string) string {
	t.Helper()
	block, _ := pem.Decode([]byte(certPEM))
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert.Subject.CommonName
}

// consoleURL is the test server's external URL: /cli/login only serves from there.
const consoleURL = "https://k12r.example.com"

func cliLoginURL(port, challenge, state string) string {
	return "/cli/login?" + url.Values{"port": {port}, "challenge": {challenge}, "state": {state}}.Encode()
}

func TestCLILoginFlow(t *testing.T) {
	e := newEnv(t)
	verifier := oauth2.GenerateVerifier()
	challenge := oauth2.S256ChallengeFromVerifier(verifier)
	target := cliLoginURL("49152", challenge, "st-1")

	rec := e.do(httptest.NewRequest("GET", consoleURL+target, nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next="+url.QueryEscape(target) {
		t.Fatalf("anonymous: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	token, _, _ := e.sessions.Create(context.Background(), "alice", "", "")
	r := httptest.NewRequest("GET", consoleURL+target, nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
	rec = e.do(r)
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || rec.Code != http.StatusSeeOther || loc.Scheme != "http" || loc.Host != "127.0.0.1:49152" || loc.Path != "/callback" || loc.Query().Get("state") != "st-1" {
		t.Fatalf("callback redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	code := loc.Query().Get("code")

	exchange := func(code, verifier string) *httptest.ResponseRecorder {
		return e.do(httptest.NewRequest("POST", "/api/v1/cli/exchange", jsonBody(t, apitypes.CLIExchange{Code: code, Verifier: verifier, CSR: newCSR(t)})))
	}
	if rec := exchange(code, oauth2.GenerateVerifier()); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong verifier: %d", rec.Code)
	}

	// The failed attempt consumed the code: start over.
	rec = e.do(r)
	loc, _ = url.Parse(rec.Header().Get("Location"))
	code = loc.Query().Get("code")
	rec = exchange(code, verifier)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange: %d %s", rec.Code, rec.Body)
	}
	cert := decode[apitypes.Certificate](t, rec)
	if cert.Username != "alice" || certCN(t, cert.Certificate) != "alice" || cert.ServerCA != string(e.ca.CertPEM) ||
		!cert.ExpiresAt.Equal(now.Add(8*time.Hour)) || cert.Server != "https://k12r.example.com" {
		t.Fatalf("certificate response = %+v", cert)
	}
	if ev, ok := e.audit.last(audit.TypeCertificateIssued); !ok || ev.Username != "alice" || ev.Details["via"] != "cli" {
		t.Fatalf("audit = %+v", ev)
	}
	if rec := exchange(code, verifier); rec.Code != http.StatusBadRequest {
		t.Fatalf("code reuse: %d", rec.Code)
	}
}

func TestCLILoginRejectsBadParameters(t *testing.T) {
	e := newEnv(t)
	challenge := oauth2.S256ChallengeFromVerifier(oauth2.GenerateVerifier())
	for _, target := range []string{
		cliLoginURL("80", challenge, "s"),
		cliLoginURL("abc", challenge, "s"),
		cliLoginURL("49152", "short", "s"),
		cliLoginURL("49152", challenge, ""),
	} {
		if rec := e.do(e.asSession(httptest.NewRequest("GET", consoleURL+target, nil), "alice")); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", target, rec.Code)
		}
	}
}

func TestCertificateEndpointRequiresSession(t *testing.T) {
	e := newEnv(t)
	rec := e.do(e.asSession(httptest.NewRequest("POST", "/api/v1/certificates", jsonBody(t, apitypes.CertificateRequest{CSR: newCSR(t)})), "alice"))
	if rec.Code != http.StatusOK || certCN(t, decode[apitypes.Certificate](t, rec).Certificate) != "alice" {
		t.Fatalf("session: %d %s", rec.Code, rec.Body)
	}
	rec = e.do(asCert(httptest.NewRequest("POST", "/api/v1/certificates", jsonBody(t, apitypes.CertificateRequest{CSR: newCSR(t)})), "alice"))
	if rec.Code != http.StatusForbidden || decode[apitypes.Error](t, rec).Code != "session_required" {
		t.Fatalf("certificate renewing itself: %d %s", rec.Code, rec.Body)
	}
	rec = e.do(e.asSession(httptest.NewRequest("POST", "/api/v1/certificates", jsonBody(t, apitypes.CertificateRequest{CSR: "junk"})), "alice"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid CSR: %d", rec.Code)
	}
}

func TestCLILoginRedirectsToTheExternalURL(t *testing.T) {
	e := newEnv(t)
	challenge := oauth2.S256ChallengeFromVerifier(oauth2.GenerateVerifier())
	target := cliLoginURL("49152", challenge, "st-1")
	for _, host := range []string{"https://api.k12r.example.com", "https://10.0.0.1:8443", "http://evil.example.org"} {
		rec := e.do(httptest.NewRequest("GET", host+target, nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != consoleURL+target {
			t.Errorf("%s: %d %q, want a redirect to %s%s", host, rec.Code, rec.Header().Get("Location"), consoleURL, target)
		}
	}
	// The sign-in page itself is not redirected again.
	rec := e.do(httptest.NewRequest("GET", consoleURL+target, nil))
	if loc := rec.Header().Get("Location"); strings.HasPrefix(loc, "http") {
		t.Errorf("the external URL must not redirect: %q", loc)
	}
}
