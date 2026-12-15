package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/lbernardo/k12r/internal/apitypes"
)

// APIError is an error answered by the manager.
type APIError struct {
	Status int
	Body   apitypes.Error
}

func (e *APIError) Error() string {
	if e.Body.Message == "" {
		return fmt.Sprintf("k12r server answered %d", e.Status)
	}
	msg := fmt.Sprintf("%s (%d)", e.Body.Message, e.Status)
	if e.Status == http.StatusUnauthorized {
		msg += "\nIf you already ran `k12r login`, the server may sit behind an Ingress or proxy that terminates TLS, " +
			"so the client certificate never reaches k12r. Use an address that reaches k12r directly (see `k12r init`)."
	}
	return msg
}

// systemRoots overrides the system roots; nil uses them. Tests set it.
var systemRoots *x509.CertPool

// tlsConfig trusts caFile when set (else the system roots) and presents the
// stored client certificate when withCert is true.
func tlsConfig(caFile string, p Paths, withCert bool) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		raw, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("server CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(raw) {
			return nil, fmt.Errorf("%s contains no PEM certificate", caFile)
		}
		cfg.RootCAs = pool
	} else {
		cfg.RootCAs = systemRoots
	}
	if withCert {
		cert, err := tls.LoadX509KeyPair(p.Cert(), p.Key())
		if err != nil {
			return nil, fmt.Errorf("client certificate: %w (run `k12r login`)", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}

func httpClient(tlsCfg *tls.Config) *http.Client {
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsCfg, Proxy: http.ProxyFromEnvironment},
	}
}

func doJSON(ctx context.Context, c *http.Client, method, u string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		apiErr := &APIError{Status: resp.StatusCode}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&apiErr.Body)
		return apiErr
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// API calls the manager with the stored client certificate.
type API struct {
	base   *url.URL
	client *http.Client
}

// NewAPI loads the stored login.
func NewAPI(p Paths) (*API, Config, error) {
	cfg, err := LoadConfig(p)
	if err != nil {
		return nil, Config{}, err
	}
	if cfg.Username == "" {
		return nil, Config{}, ErrNotLoggedIn
	}
	base, err := url.Parse(cfg.Server)
	if err != nil {
		return nil, Config{}, fmt.Errorf("stored server URL: %w", err)
	}
	caFile := p.ServerCA()
	if _, err := os.Stat(caFile); errors.Is(err, os.ErrNotExist) {
		caFile = ""
	}
	tlsCfg, err := tlsConfig(caFile, p, true)
	if err != nil {
		return nil, Config{}, err
	}
	return &API{base: base, client: httpClient(tlsCfg)}, cfg, nil
}

// Clusters lists the clusters the caller can reach through the proxy.
func (a *API) Clusters(ctx context.Context) ([]apitypes.Cluster, error) {
	var list apitypes.ClusterList
	if err := doJSON(ctx, a.client, http.MethodGet, a.base.JoinPath("api/v1/clusters").String(), nil, &list); err != nil {
		return nil, err
	}
	out := make([]apitypes.Cluster, 0, len(list.Items))
	for _, c := range list.Items {
		if c.Accessible {
			out = append(out, c)
		}
	}
	return out, nil
}

func (a *API) SetPassword(ctx context.Context, user string, change apitypes.PasswordChange) error {
	u := a.base.JoinPath("api/v1/users", user, "password").String()
	return doJSON(ctx, a.client, http.MethodPut, u, change, nil)
}
