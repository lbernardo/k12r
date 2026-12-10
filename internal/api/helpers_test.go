package api_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/authtest"
	"github.com/lbernardo/k12r/internal/pki"
)

const ns = "k12r-system"

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

type recorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recorder) Record(e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

// last returns the most recent event of a type.
func (r *recorder) last(typ string) (audit.Event, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range slices.Backward(r.events) {
		if v.Type == typ {
			return v, true
		}
	}
	return audit.Event{}, false
}

type env struct {
	t        *testing.T
	server   *api.Server
	client   client.Client
	sessions *authtest.MemorySessions
	creds    *auth.Credentials
	audit    *recorder
	ca       *pki.CA
}

func user(name string, mutate ...func(*v1alpha1.User)) *v1alpha1.User {
	u := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID("uid-" + name)},
		Spec:       v1alpha1.UserSpec{Email: name + "@acme.com"},
	}
	for _, m := range mutate {
		m(u)
	}
	return u
}

func defaultObjects() []client.Object {
	return []client.Object{
		user("alice", func(u *v1alpha1.User) {
			u.Status.Groups = []string{"devs"}
			u.Status.EffectivePermissions = []v1alpha1.EffectivePermission{{Cluster: "dev", RolePermission: "dev-edit", Source: "group:devs"}}
		}),
		user("bob"),
		user("root", func(u *v1alpha1.User) { u.Spec.Roles = []v1alpha1.PlatformRole{v1alpha1.RoleAdmin} }),
		user("vera", func(u *v1alpha1.User) { u.Spec.Roles = []v1alpha1.PlatformRole{v1alpha1.RoleViewer} }),
		user("carol", func(u *v1alpha1.User) { u.Spec.Disabled = true }),
		user("dave", func(u *v1alpha1.User) { u.Spec.AuthProvider = v1alpha1.AuthProviderOIDC }),
		&v1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "dev"},
			Spec:       v1alpha1.ClusterSpec{DisplayName: "Dev"},
			Status:     v1alpha1.ClusterStatus{Phase: v1alpha1.ClusterPhaseConnected},
		},
		&v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "prod"}},
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func newEnv(t *testing.T, mutate ...func(*api.Config)) *env {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(defaultObjects()...).
		WithStatusSubresource(&v1alpha1.User{}, &v1alpha1.Cluster{}, &v1alpha1.AccessRequest{}).Build()
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{
		t: t, client: c, sessions: authtest.NewMemorySessions(),
		creds: &auth.Credentials{Client: c, Namespace: ns}, audit: &recorder{}, ca: ca,
	}
	e.sessions.Now = func() time.Time { return now }
	cfg := api.Config{
		Client: c, Credentials: e.creds, Sessions: e.sessions, CA: ca, ServerCA: ca.CertPEM,
		ExternalURL: mustURL(t, "https://k12r.example.com"), Audit: e.audit,
		Now:       func() time.Time { return now },
		Namespace: ns, TunnelAddress: "k12r.example.com:7443",
	}
	for _, m := range mutate {
		m(&cfg)
	}
	if e.server, err = api.New(cfg); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) setPassword(name, password string) {
	e.t.Helper()
	var u v1alpha1.User
	if err := e.client.Get(context.Background(), types.NamespacedName{Name: name}, &u); err != nil {
		e.t.Fatal(err)
	}
	if err := e.creds.SetPassword(context.Background(), &u, password); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) do(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.server.ServeHTTP(rec, r)
	return rec
}

// asCert marks the request as carrying a verified k12r client certificate.
func asCert(r *http.Request, username string) *http.Request {
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{Subject: pkix.Name{CommonName: username}}}}}
	return r
}

// asSession logs the user in and attaches the session cookie and CSRF header.
func (e *env) asSession(r *http.Request, username string) *http.Request {
	e.t.Helper()
	token, _, err := e.sessions.Create(context.Background(), username, "", "")
	if err != nil {
		e.t.Fatal(err)
	}
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
	r.Header.Set(apitypes.CSRFHeader, auth.CSRFToken(token))
	return r
}

func jsonBody(t *testing.T, v any) io.Reader {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(raw)
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %T from %q: %v", v, rec.Body.String(), err)
	}
	return v
}

// jsonReq builds a request with a JSON body.
func jsonReq(t *testing.T, method, path string, v any) *http.Request {
	t.Helper()
	r := httptest.NewRequest(method, path, jsonBody(t, v))
	r.Header.Set("Content-Type", "application/json")
	return r
}

// withCookies sends back the cookies a previous response set.
func withCookies(r *http.Request, prev *httptest.ResponseRecorder) *http.Request {
	for _, c := range prev.Result().Cookies() {
		if c.MaxAge >= 0 && c.Value != "" {
			r.AddCookie(c)
		}
	}
	return r
}

// cookie returns the cookie a response set, or nil.
func cookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name && c.MaxAge >= 0 && c.Value != "" {
			return c
		}
	}
	return nil
}

// totp returns the code of secret at a time.
func totp(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, err := auth.TOTPCode(secret, at)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// enableTOTP gives the user a TOTP secret whose code at `now` is still unused.
func (e *env) enableTOTP(name string) string {
	e.t.Helper()
	var u v1alpha1.User
	if err := e.client.Get(context.Background(), types.NamespacedName{Name: name}, &u); err != nil {
		e.t.Fatal(err)
	}
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.creds.EnableTOTP(context.Background(), &u, secret, now.Unix()/30-2); err != nil {
		e.t.Fatal(err)
	}
	return secret
}
