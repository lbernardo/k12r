package pki_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/pki"
)

func csrFor(t *testing.T, key crypto.Signer, cn string) []byte {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: cn}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func TestIssueClientCertUsesAuthenticatedUsername(t *testing.T) {
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	certPEM, notAfter, err := ca.IssueClientCert(csrFor(t, key, "mallory"), "alice", 8*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(certPEM)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if cert.Subject.CommonName != "alice" {
		t.Fatalf("CN = %q: the CSR subject must be ignored", cert.Subject.CommonName)
	}
	if !notAfter.Equal(now.Add(8*time.Hour)) || !cert.NotAfter.Equal(notAfter) {
		t.Fatalf("notAfter = %v, cert.NotAfter = %v", notAfter, cert.NotAfter)
	}
	_, err = cert.Verify(x509.VerifyOptions{
		Roots:       ca.CertPool(),
		CurrentTime: now.Add(time.Hour),
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		t.Fatalf("client cert does not verify for client auth: %v", err)
	}
}

func TestIssueClientCertRejectsBadInput(t *testing.T) {
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ca.IssueClientCert([]byte("junk"), "alice", time.Hour, now); err == nil {
		t.Fatal("expected error for invalid PEM")
	}
	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	if _, _, err := ca.IssueClientCert(csrFor(t, weak, "alice"), "alice", time.Hour, now); err == nil {
		t.Fatal("expected error for a 1024-bit RSA key")
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tampered := csrFor(t, key, "alice")
	block, _ := pem.Decode(tampered)
	block.Bytes[len(block.Bytes)-1] ^= 0xff
	if _, _, err := ca.IssueClientCert(pem.EncodeToMemory(block), "alice", time.Hour, now); err == nil {
		t.Fatal("expected error for a CSR with a broken signature")
	}
}
