package cli

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"golang.org/x/oauth2"

	"github.com/lbernardo/k12r/internal/apitypes"
)

// LoginOptions configures Login.
type LoginOptions struct {
	Server string
	// CAFile verifies the manager's TLS certificate; empty uses the system roots.
	CAFile string
	Paths  Paths
	// OpenBrowser opens the login URL; Login prints it to Out either way.
	OpenBrowser func(url string) error
	Out         io.Writer
	Timeout     time.Duration // default 5m
}

type callbackResult struct {
	code string
	err  error
}

// Login runs the browser login and stores a fresh key and certificate. The
// private key never leaves this machine: only its CSR is sent.
func Login(ctx context.Context, opts LoginOptions) (Config, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Minute
	}
	base, err := url.Parse(opts.Server)
	if err != nil || base.Scheme != "https" || base.Host == "" {
		return Config{}, fmt.Errorf("--server must be an https URL, got %q", opts.Server)
	}
	explicitCA := opts.CAFile != ""
	if !explicitCA {
		// The CA stored by `k12r init` (or a previous login) verifies the server.
		if _, err := os.Stat(opts.Paths.ServerCA()); err == nil {
			opts.CAFile = opts.Paths.ServerCA()
		}
	}
	tlsCfg, err := tlsConfig(opts.CAFile, opts.Paths, false)
	if err != nil {
		return Config{}, err
	}
	if !explicitCA && opts.CAFile != "" && !serverTrusted(ctx, base, tlsCfg) {
		// The stored CA no longer verifies the server, e.g. it now sits behind a
		// publicly trusted certificate: fall back to the system roots.
		if sys, err := tlsConfig("", opts.Paths, false); err == nil && serverTrusted(ctx, base, sys) {
			opts.CAFile, tlsCfg = "", sys
		}
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Config{}, err
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "k12r-cli"}}, key)
	if err != nil {
		return Config{}, err
	}
	verifier := oauth2.GenerateVerifier()
	stateBytes := make([]byte, 16)
	if _, err := rand.Read(stateBytes); err != nil {
		return Config{}, err
	}
	state := hex.EncodeToString(stateBytes)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Config{}, fmt.Errorf("local callback listener: %w", err)
	}
	results := make(chan callbackResult, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		res := callbackResult{code: q.Get("code")}
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 || res.code == "" {
			res = callbackResult{err: errors.New("login callback with an invalid state")}
			http.Error(w, "Invalid login callback. Run `k12r login` again.", http.StatusBadRequest)
		} else {
			_, _ = io.WriteString(w, "k12r login complete. You can close this tab.")
		}
		select {
		case results <- res:
		default:
		}
	})}
	go func() { _ = srv.Serve(lis) }()
	defer func() { _ = srv.Close() }()

	port := lis.Addr().(*net.TCPAddr).Port
	loginURL := base.JoinPath("cli/login")
	loginURL.RawQuery = url.Values{
		"port": {strconv.Itoa(port)}, "challenge": {oauth2.S256ChallengeFromVerifier(verifier)}, "state": {state},
	}.Encode()
	_, _ = fmt.Fprintf(opts.Out, "Open this URL to sign in:\n\n  %s\n\n", loginURL)
	if opts.OpenBrowser != nil {
		if err := opts.OpenBrowser(loginURL.String()); err != nil {
			_, _ = fmt.Fprintf(opts.Out, "Could not open a browser (%v); open the URL manually.\n", err)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	var res callbackResult
	select {
	case res = <-results:
	case <-ctx.Done():
		return Config{}, fmt.Errorf("timed out waiting for the browser login")
	}
	if res.err != nil {
		return Config{}, res.err
	}

	var cert apitypes.Certificate
	exchange := apitypes.CLIExchange{
		Code: res.code, Verifier: verifier,
		CSR: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})),
	}
	if err := doJSON(ctx, httpClient(tlsCfg), http.MethodPost, base.JoinPath("api/v1/cli/exchange").String(), exchange, &cert); err != nil {
		return Config{}, fmt.Errorf("exchange login code: %w", err)
	}

	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return Config{}, err
	}
	p := opts.Paths
	if err := writeFile(p.Key(), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})); err != nil {
		return Config{}, err
	}
	if err := writeFile(p.Cert(), []byte(cert.Certificate)); err != nil {
		return Config{}, err
	}
	if opts.CAFile != "" {
		serverCA, err := os.ReadFile(opts.CAFile)
		if err != nil {
			return Config{}, err
		}
		if err := writeFile(p.ServerCA(), serverCA); err != nil {
			return Config{}, err
		}
	} else {
		// The system roots verified the server (a publicly trusted certificate):
		// keep no CA, so later commands and the kubeconfig use the system roots too.
		_ = os.Remove(p.ServerCA())
	}
	cfg := Config{Server: opts.Server, Username: cert.Username, ExpiresAt: cert.ExpiresAt}
	if err := saveConfig(p, cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// serverTrusted reports whether a TLS handshake with the server succeeds under
// cfg. Only certificate verification failures count as "not trusted"; a
// network error is left for the real request to report.
func serverTrusted(ctx context.Context, base *url.URL, cfg *tls.Config) bool {
	host := base.Host
	if base.Port() == "" {
		host = net.JoinHostPort(base.Hostname(), "443")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c := cfg.Clone()
	c.ServerName = base.Hostname()
	conn, err := (&tls.Dialer{Config: c}).DialContext(ctx, "tcp", host)
	if err != nil {
		var unknown x509.UnknownAuthorityError
		var invalid x509.CertificateInvalidError
		var hostErr x509.HostnameError
		var verr *tls.CertificateVerificationError
		return !errors.As(err, &unknown) && !errors.As(err, &invalid) && !errors.As(err, &hostErr) && !errors.As(err, &verr)
	}
	_ = conn.Close()
	return true
}
