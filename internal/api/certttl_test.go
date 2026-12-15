package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/settings"
)

func newCertTTLEnv(t *testing.T) *env {
	t.Helper()
	store, err := settings.New(&settings.MemoryBackend{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return newEnv(t, func(c *api.Config) { c.SettingsStore = store })
}

func putCertTTL(e *env, user, ttl string) *httptest.ResponseRecorder {
	return e.do(asCert(jsonReq(e.t, "PUT", "/api/v1/settings/cert-ttl", apitypes.CertTTLRequest{TTL: ttl}), user))
}

func issueFor(t *testing.T, e *env, user string) time.Time {
	t.Helper()
	rec := e.do(e.asSession(httptest.NewRequest("POST", "/api/v1/certificates", jsonBody(t, apitypes.CertificateRequest{CSR: newCSR(t)})), user))
	if rec.Code != http.StatusOK {
		t.Fatalf("issue certificate: %d %s", rec.Code, rec.Body)
	}
	return decode[apitypes.Certificate](t, rec).ExpiresAt
}

func TestCertTTLIsAdminOnly(t *testing.T) {
	e := newCertTTLEnv(t)
	for _, method := range []string{"PUT", "DELETE"} {
		for _, who := range []string{"vera", "alice"} {
			rec := e.do(asCert(jsonReq(t, method, "/api/v1/settings/cert-ttl", apitypes.CertTTLRequest{TTL: "5m"}), who))
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s as %s: %d", method, who, rec.Code)
			}
		}
	}
}

func TestCertTTLChangeAppliesToTheNextCertificate(t *testing.T) {
	e := newCertTTLEnv(t)
	if got := issueFor(t, e, "alice"); !got.Equal(now.Add(8 * time.Hour)) {
		t.Fatalf("default expiry = %v", got)
	}
	rec := putCertTTL(e, "root", "3m")
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	st := decode[apitypes.Settings](t, rec)
	if st.CertTTL != "3m0s" || st.CertTTLDefault != "8h0m0s" || !st.CertTTLEditable {
		t.Fatalf("settings after put = %+v", st)
	}
	if got := issueFor(t, e, "alice"); !got.Equal(now.Add(3 * time.Minute)) {
		t.Fatalf("expiry after the change = %v, want 3m", got)
	}
	ev, ok := e.audit.last(audit.TypeConfigCertTTL)
	if !ok || ev.Username != "root" || ev.Details["previous"] != "8h0m0s" || ev.Details["ttl"] != "3m0s" {
		t.Fatalf("audit event = %+v", ev)
	}
}

func TestCertTTLResetGoesBackToTheDeploymentValue(t *testing.T) {
	e := newCertTTLEnv(t)
	putCertTTL(e, "root", "10m")
	rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/settings/cert-ttl", nil), "root"))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if st := decode[apitypes.Settings](t, rec); st.CertTTL != "8h0m0s" {
		t.Fatalf("certTTL after reset = %q", st.CertTTL)
	}
	if got := issueFor(t, e, "alice"); !got.Equal(now.Add(8 * time.Hour)) {
		t.Fatalf("expiry after reset = %v", got)
	}
}

func TestCertTTLRejectsValuesOutOfRange(t *testing.T) {
	e := newCertTTLEnv(t)
	for _, v := range []string{"", "soon", "30s", "0", "-1h", "721h"} {
		if rec := putCertTTL(e, "root", v); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: %d, want 400", v, rec.Code)
		}
	}
	for _, v := range []string{"1m", "720h"} {
		if rec := putCertTTL(e, "root", v); rec.Code != http.StatusOK {
			t.Errorf("%q: %d, want 200", v, rec.Code)
		}
	}
	if _, ok := e.audit.last(audit.TypeConfigCertTTL); !ok {
		t.Error("accepted changes must be audited")
	}
}

func TestCertTTLWithoutASettingsStore(t *testing.T) {
	e := newEnv(t)
	if rec := putCertTTL(e, "root", "5m"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("put without a store: %d", rec.Code)
	}
	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/settings", nil), "root"))
	if st := decode[apitypes.Settings](t, rec); st.CertTTLEditable {
		t.Error("the TTL cannot be editable without a settings store")
	}
}
