package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-logr/logr"
)

func writeCert(t *testing.T, dir, host string, mod time.Time) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"tls.crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		"tls.key": pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}
	for name, data := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
}

func commonName(t *testing.T, r *certReloader) string {
	t.Helper()
	c, err := r.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf.Subject.CommonName
}

func TestCertReloaderPicksUpARenewedCertificate(t *testing.T) {
	dir := t.TempDir()
	start := time.Now().Add(-time.Minute)
	writeCert(t, dir, "old.example.com", start)
	r, err := newCertReloader(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"), 0, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	if got := commonName(t, r); got != "old.example.com" {
		t.Fatalf("first certificate = %q", got)
	}
	writeCert(t, dir, "new.example.com", start.Add(time.Second))
	if got := commonName(t, r); got != "new.example.com" {
		t.Fatalf("after renewal = %q, want new.example.com", got)
	}
}

func TestCertReloaderKeepsTheCertificateWhenTheNewFilesAreBroken(t *testing.T) {
	dir := t.TempDir()
	start := time.Now().Add(-time.Minute)
	writeCert(t, dir, "old.example.com", start)
	r, err := newCertReloader(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"), 0, logr.Discard())
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "tls.crt")
	if err := os.WriteFile(bad, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(bad, start.Add(time.Second), start.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := commonName(t, r); got != "old.example.com" {
		t.Fatalf("certificate after a broken reload = %q", got)
	}
}

func TestCertReloaderFailsToStartWithoutFiles(t *testing.T) {
	if _, err := newCertReloader("/nonexistent/tls.crt", "/nonexistent/tls.key", 0, logr.Discard()); err == nil {
		t.Fatal("expected an error")
	}
}
