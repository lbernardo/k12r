package proxy_test

import (
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/authtest"
	"github.com/lbernardo/k12r/internal/proxy"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

type recorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recorder) Record(e audit.Event) { r.mu.Lock(); r.events = append(r.events, e); r.mu.Unlock() }

func (r *recorder) all() []audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]audit.Event(nil), r.events...)
}

// redirect sends every request to the test upstream, standing in for the tunnel.
type redirect struct{ target *url.URL }

func (rt redirect) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = rt.target.Scheme, rt.target.Host
	return http.DefaultTransport.RoundTrip(r)
}

type tunnels map[string]*url.URL

func (t tunnels) Transport(cluster string) (http.RoundTripper, bool) {
	u, ok := t[cluster]
	if !ok {
		return nil, false
	}
	return redirect{u}, true
}

type upstream struct {
	mu   sync.Mutex
	hits int
	last *http.Request
	srv  *httptest.Server
}

func newUpstream(t *testing.T) *upstream {
	u := &upstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.hits++
		u.last = r.Clone(r.Context())
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"PodList","items":[]}`))
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *upstream) url() *url.URL { parsed, _ := url.Parse(u.srv.URL); return parsed }

type fixture struct {
	handler  *proxy.Handler
	upstream *upstream
	audit    *recorder
	sessions *authtest.MemorySessions
	users    client.Client
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	users := []*v1alpha1.User{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "alice"},
			Status: v1alpha1.UserStatus{
				Groups: []string{"devs"},
				EffectivePermissions: []v1alpha1.EffectivePermission{
					{Cluster: "dev", RolePermission: "dev-edit", Source: "group:devs"},
					{Cluster: "offline", RolePermission: "dev-edit", Source: "group:devs"},
				},
			},
		},
		{ObjectMeta: metav1.ObjectMeta{Name: "bob"}},
		{ObjectMeta: metav1.ObjectMeta{Name: "carol"}, Spec: v1alpha1.UserSpec{Disabled: true}},
	}
	b := fake.NewClientBuilder().WithScheme(scheme)
	for _, u := range users {
		b = b.WithObjects(u)
	}
	reader := b.Build()
	f := &fixture{users: reader, upstream: newUpstream(t), audit: &recorder{}, sessions: authtest.NewMemorySessions()}
	f.handler = &proxy.Handler{
		Auth:    &auth.Authenticator{Reader: reader, Sessions: f.sessions},
		Tunnels: tunnels{"dev": f.upstream.url()},
		Audit:   f.audit,
		Now:     func() time.Time { return now },
	}
	return f
}

func asCert(r *http.Request, user string) *http.Request {
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{Subject: pkix.Name{CommonName: user}}}}}
	return r
}

func (f *fixture) serve(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, r)
	return rec
}

func status(t *testing.T, rec *httptest.ResponseRecorder) metav1.Status {
	t.Helper()
	var st metav1.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Kind != "Status" {
		t.Fatalf("body is not a metav1.Status: %q (%v)", rec.Body.String(), err)
	}
	return st
}

func TestProxyForwardsWithImpersonation(t *testing.T) {
	f := newFixture(t)
	r := asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/namespaces/team-a/pods?limit=5", nil), "alice")
	r.Header.Set("Authorization", "Bearer stolen")
	r.Header.Set("Cookie", "k12r_session=x")
	r.Header.Set("Impersonate-User", "system:admin")
	r.Header.Add("Impersonate-Group", "system:masters")
	r.Header.Set("Impersonate-Extra-Scopes", "all")

	rec := f.serve(r)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "PodList") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	got := f.upstream.last
	if got.URL.Path != "/kube/api/v1/namespaces/team-a/pods" || got.URL.RawQuery != "limit=5" {
		t.Fatalf("forwarded to %s?%s", got.URL.Path, got.URL.RawQuery)
	}
	if got.Header.Get("Impersonate-User") != "k12r:alice" || strings.Join(got.Header.Values("Impersonate-Group"), ",") != "k12r:devs" {
		t.Fatalf("impersonation headers: user=%q groups=%v", got.Header.Get("Impersonate-User"), got.Header.Values("Impersonate-Group"))
	}
	for _, h := range []string{"Authorization", "Cookie", "Impersonate-Extra-Scopes"} {
		if got.Header.Get(h) != "" {
			t.Errorf("client header %s leaked upstream", h)
		}
	}
	if rec.Header().Get(proxy.RequestIDHeader) == "" {
		t.Fatal("missing request id header")
	}

	events := f.audit.all()
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	ev := events[0]
	if ev.Type != audit.TypeKubeRequest || ev.Username != "alice" || ev.Cluster != "dev" || ev.Verb != "list" ||
		ev.Resource != "pods" || ev.Namespace != "team-a" || ev.StatusCode != 200 || ev.RequestID == "" || len(ev.Groups) != 1 {
		t.Fatalf("audit event = %+v", ev)
	}
}

func TestProxyDeniesWithoutAccess(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct{ user, path string }{
		{"bob", "/k8s/dev/api/v1/pods"},
		{"alice", "/k8s/prod/api/v1/pods"},
	} {
		rec := f.serve(asCert(httptest.NewRequest("GET", tc.path, nil), tc.user))
		if rec.Code != http.StatusForbidden || status(t, rec).Reason != metav1.StatusReasonForbidden {
			t.Errorf("%s %s: %d %s", tc.user, tc.path, rec.Code, rec.Body)
		}
	}
	if f.upstream.hits != 0 {
		t.Fatal("denied requests must never reach the cluster")
	}
	if events := f.audit.all(); len(events) != 2 || events[0].StatusCode != 403 {
		t.Fatalf("denials must be audited: %+v", events)
	}
}

func TestProxyRequiresAClientCertificate(t *testing.T) {
	f := newFixture(t)
	if rec := f.serve(httptest.NewRequest("GET", "/k8s/dev/api/v1/pods", nil)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", rec.Code)
	}
	token, _, _ := f.sessions.Create(t.Context(), "alice", "", "")
	r := httptest.NewRequest("GET", "/k8s/dev/api/v1/pods", nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
	if rec := f.serve(r); rec.Code != http.StatusUnauthorized {
		t.Fatalf("browser session: %d", rec.Code)
	}
	if rec := f.serve(asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/pods", nil), "carol")); rec.Code != http.StatusForbidden {
		t.Fatalf("disabled user: %d", rec.Code)
	}
	if rec := f.serve(asCert(httptest.NewRequest("GET", "/k8s/", nil), "alice")); rec.Code != http.StatusNotFound {
		t.Fatalf("missing cluster: %d", rec.Code)
	}
}

func TestProxyUnavailable(t *testing.T) {
	f := newFixture(t)
	rec := f.serve(asCert(httptest.NewRequest("GET", "/k8s/offline/api/v1/pods", nil), "alice"))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(status(t, rec).Message, "not connected") {
		t.Fatalf("disconnected cluster: %d %s", rec.Code, rec.Body)
	}
	f.handler.AuditHealthy = func() bool { return false }
	rec = f.serve(asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/pods", nil), "alice"))
	if rec.Code != http.StatusServiceUnavailable || f.upstream.hits != 0 {
		t.Fatalf("fail-closed audit: %d hits=%d", rec.Code, f.upstream.hits)
	}
}

func TestProxyAuditsWatchOpenAndClose(t *testing.T) {
	f := newFixture(t)
	f.serve(asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/namespaces/team-a/pods?watch=true", nil), "alice"))
	events := f.audit.all()
	if len(events) != 2 || events[0].Type != audit.TypeKubeWatchOpen || events[1].Type != audit.TypeKubeWatchClose || events[1].Verb != "watch" {
		t.Fatalf("watch events = %+v", events)
	}
}

func TestProxyAuditsAuthenticationRefusals(t *testing.T) {
	f := newFixture(t)
	f.serve(asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/namespaces/team-a/pods", nil), "carol"))
	f.serve(asCert(httptest.NewRequest("GET", "/k8s/dev/api/v1/pods", nil), "ghost"))
	f.serve(httptest.NewRequest("GET", "/k8s/dev/api/v1/pods", nil))

	events := f.audit.all()
	if len(events) != 3 {
		t.Fatalf("events = %+v", events)
	}
	want := []struct {
		user   string
		status int
		reason string
	}{
		{"carol", http.StatusForbidden, "user_disabled"},
		{"ghost", http.StatusUnauthorized, "unknown_user"},
		{"", http.StatusUnauthorized, "no_client_certificate"},
	}
	for i, w := range want {
		ev := events[i]
		if ev.Type != audit.TypeKubeRequest || ev.Username != w.user || ev.StatusCode != w.status ||
			ev.Cluster != "dev" || ev.Details["reason"] != w.reason || ev.RequestID == "" {
			t.Errorf("event %d = %+v, want user=%q status=%d reason=%q", i, ev, w.user, w.status, w.reason)
		}
	}
	if events[0].Namespace != "team-a" || events[0].Verb != "list" {
		t.Errorf("refusals must keep the request target: %+v", events[0])
	}
	if f.upstream.hits != 0 {
		t.Fatal("refused requests must never reach the cluster")
	}
}
