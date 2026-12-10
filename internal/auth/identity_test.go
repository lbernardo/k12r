package auth_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/authtest"
)

func withClientCert(r *http.Request, cn string) *http.Request {
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{Subject: pkix.Name{CommonName: cn}}}}}
	return r
}

func TestAuthenticator(t *testing.T) {
	c := newClient(t,
		&v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "alice"}, Spec: v1alpha1.UserSpec{Email: "alice@acme.com"}},
		&v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "carol"}, Spec: v1alpha1.UserSpec{Email: "carol@acme.com", Disabled: true}},
	)
	sessions := authtest.NewMemorySessions()
	a := &auth.Authenticator{Reader: c, Sessions: sessions}

	id, err := a.Authenticate(withClientCert(httptest.NewRequest("GET", "/", nil), "alice"))
	if err != nil || id.User.Name != "alice" || id.Method != auth.MethodCertificate {
		t.Fatalf("certificate: %+v %v", id, err)
	}

	token, _, _ := sessions.Create(context.Background(), "alice", "", "")
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
	id, err = a.Authenticate(r)
	if err != nil || id.Method != auth.MethodSession || id.SessionToken != token {
		t.Fatalf("session: %+v %v", id, err)
	}

	if _, err := a.Authenticate(httptest.NewRequest("GET", "/", nil)); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("anonymous: %v", err)
	}
	r = httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: "forged"})
	if _, err := a.Authenticate(r); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("forged session: %v", err)
	}
	if _, err := a.Authenticate(withClientCert(httptest.NewRequest("GET", "/", nil), "carol")); !errors.Is(err, auth.ErrUserDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	if _, err := a.Authenticate(withClientCert(httptest.NewRequest("GET", "/", nil), "ghost")); !errors.Is(err, auth.ErrUserNotFound) {
		t.Fatalf("deleted user: %v", err)
	}
}
