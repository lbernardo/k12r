package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
)

func TestSettings(t *testing.T) {
	e := newEnv(t, requireMFA, func(c *api.Config) {
		c.Settings = apitypes.Settings{SessionTTL: "12h0m0s", AuditRetention: "2160h0m0s", OIDC: apitypes.OIDCSettings{GroupsClaim: "groups"}}
	})
	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/settings", nil), "root"))
	want := apitypes.Settings{
		ExternalURL: "https://k12r.example.com", TunnelAddress: "k12r.example.com:7443", CertTTL: "8h0m0s", CertTTLDefault: "8h0m0s",
		SessionTTL: "12h0m0s", AuditRetention: "2160h0m0s", RequireAdminMFA: true,
		OIDC: apitypes.OIDCSettings{GroupsClaim: "groups"},
	}
	if diff := cmp.Diff(want, decode[apitypes.Settings](t, rec)); diff != "" {
		t.Fatalf("settings (-want +got):\n%s", diff)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/settings", nil), "vera")); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d", rec.Code)
	}
}
