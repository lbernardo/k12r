package app

import (
	"crypto/tls"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/go-logr/logr"
)

// certReloader serves a certificate from files and picks up a renewed one
// without a restart: cert-manager rewrites the Secret, Kubernetes updates the
// mounted files, and the next handshake after the files change loads them.
type certReloader struct {
	certFile, keyFile string
	interval          time.Duration
	log               logr.Logger

	mu      sync.Mutex
	cert    *tls.Certificate
	modTime time.Time // newest modification time of the two files when loaded
	checked time.Time
}

func newCertReloader(certFile, keyFile string, interval time.Duration, log logr.Logger) (*certReloader, error) {
	r := &certReloader{certFile: certFile, keyFile: keyFile, interval: interval, log: log}
	if err := r.load(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *certReloader) load() error {
	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return fmt.Errorf("load TLS certificate: %w", err)
	}
	mod, err := r.newest()
	if err != nil {
		return err
	}
	r.cert, r.modTime, r.checked = &cert, mod, time.Now()
	return nil
}

func (r *certReloader) newest() (time.Time, error) {
	var newest time.Time
	for _, f := range []string{r.certFile, r.keyFile} {
		fi, err := os.Stat(f) // follows the Secret volume's symlinks
		if err != nil {
			return time.Time{}, fmt.Errorf("stat TLS file: %w", err)
		}
		if fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	return newest, nil
}

// GetCertificate is the tls.Config callback. A failed reload keeps serving the
// previous certificate.
func (r *certReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.checked) >= r.interval {
		r.checked = time.Now()
		if mod, err := r.newest(); err != nil {
			r.log.Error(err, "Could not check the TLS certificate files")
		} else if !mod.Equal(r.modTime) {
			if err := r.load(); err != nil {
				r.log.Error(err, "Could not reload the TLS certificate, keeping the previous one")
			} else {
				r.log.Info("Reloaded the TLS certificate")
			}
		}
	}
	return r.cert, nil
}
