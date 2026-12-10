package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
)

func consoleEnv(t *testing.T, ui fstest.MapFS) *env {
	return newEnv(t, func(c *api.Config) { c.Web = ui })
}

func TestConsoleServesIndexForClientRoutes(t *testing.T) {
	e := consoleEnv(t, fstest.MapFS{
		"index.html":         {Data: []byte(`<!doctype html><div id="root"></div>`)},
		"assets/app-1a2b.js": {Data: []byte(`console.log("k12r")`)},
		"favicon.svg":        {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		".gitkeep":           {},
	})
	for _, path := range []string{"/", "/login?next=%2Fcli%2Flogin", "/clusters/dev", "/index.html", "/.gitkeep"} {
		rec := e.do(httptest.NewRequest("GET", path, nil))
		h := rec.Header()
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="root"`) ||
			h.Get("Cache-Control") != "no-store" || h.Get("X-Frame-Options") != "DENY" ||
			!strings.Contains(h.Get("Content-Security-Policy"), "script-src 'self';") ||
			!strings.Contains(h.Get("Content-Security-Policy"), "connect-src 'self' wss://k12r.example.com;") {
			t.Fatalf("%s: %d %v\n%s", path, rec.Code, h, rec.Body)
		}
	}

	rec := e.do(httptest.NewRequest("GET", "/assets/app-1a2b.js", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != `console.log("k12r")` ||
		rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		!strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("asset: %d %v", rec.Code, rec.Header())
	}
	rec = e.do(httptest.NewRequest("GET", "/favicon.svg", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-cache" ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("favicon: %d %v", rec.Code, rec.Header())
	}
	for _, path := range []string{"/assets/missing.js", "/assets/", "/assets"} {
		if rec := e.do(httptest.NewRequest("GET", path, nil)); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, rec.Code)
		}
	}
	if rec := e.do(httptest.NewRequest("HEAD", "/users", nil)); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD: %d len=%d", rec.Code, rec.Body.Len())
	}
}

func TestConsoleLeavesAPIAndFormsAlone(t *testing.T) {
	e := consoleEnv(t, fstest.MapFS{"index.html": {Data: []byte(`<div id="root"></div>`)}})
	rec := e.do(httptest.NewRequest("GET", "/api/v1/does-not-exist", nil))
	if rec.Code != http.StatusNotFound || decode[apitypes.Error](t, rec).Code != "not_found" {
		t.Fatalf("unknown API path: %d %s", rec.Code, rec.Body)
	}
	// The old HTML form endpoints are gone.
	for _, path := range []string{"/login", "/login/mfa", "/logout"} {
		rec := e.do(httptest.NewRequest("POST", path, strings.NewReader("username=alice")))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("POST %s: %d", path, rec.Code)
		}
	}
	if rec := e.do(httptest.NewRequest("GET", "/api/v1/auth/providers", nil)); rec.Code != http.StatusOK {
		t.Fatalf("real API routes still win: %d", rec.Code)
	}
}

func TestConsoleWithoutBuild(t *testing.T) {
	e := consoleEnv(t, fstest.MapFS{".gitkeep": {}})
	rec := e.do(httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "make web-build") {
		t.Fatalf("missing build: %d\n%s", rec.Code, rec.Body)
	}
}
