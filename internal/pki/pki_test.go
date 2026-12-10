package pki_test

import (
	"context"
	"crypto/x509"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/lbernardo/k12r/internal/pki"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func TestIssueServerCertChainsToCA(t *testing.T) {
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.IssueServerCert([]string{"tunnel.example.com", "127.0.0.1"}, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	leaf := cert.Leaf
	for _, host := range []string{"tunnel.example.com", "127.0.0.1"} {
		_, err := leaf.Verify(x509.VerifyOptions{
			DNSName:     host,
			Roots:       ca.CertPool(),
			CurrentTime: now.Add(time.Minute),
			KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		})
		if err != nil {
			t.Fatalf("verify for %s: %v", host, err)
		}
	}
	if !leaf.NotAfter.Equal(now.Add(time.Hour).Truncate(time.Second)) {
		t.Fatalf("NotAfter = %v", leaf.NotAfter)
	}
	if len(cert.Certificate) != 2 {
		t.Fatalf("expected leaf + CA in chain, got %d", len(cert.Certificate))
	}
}

func TestParseCARoundTrip(t *testing.T) {
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := pki.ParseCA(ca.CertPEM, ca.KeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.Cert.Equal(ca.Cert) {
		t.Fatal("parsed certificate differs")
	}
	if _, err := pki.ParseCA([]byte("junk"), ca.KeyPEM); err == nil {
		t.Fatal("expected error for invalid PEM")
	}
}

func TestEnsureCACreatesOnceAndReuses(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	ctx := context.Background()

	first, err := pki.EnsureCA(ctx, c, "k12r-system", now)
	if err != nil {
		t.Fatal(err)
	}
	var s corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: "k12r-system", Name: pki.CASecretName}, &s); err != nil {
		t.Fatalf("secret not created: %v", err)
	}
	if s.Type != corev1.SecretTypeTLS {
		t.Fatalf("secret type = %s", s.Type)
	}

	second, err := pki.EnsureCA(ctx, c, "k12r-system", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !second.Cert.Equal(first.Cert) {
		t.Fatal("EnsureCA generated a new CA instead of reusing the stored one")
	}
}
