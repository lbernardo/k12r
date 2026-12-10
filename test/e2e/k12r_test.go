//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/cli"
)

// apiClient is a browser-like client of the manager API: a cookie jar and the CSRF header.
type apiClient struct {
	t     *testing.T
	base  string
	c     *http.Client
	jar   *cookiejar.Jar
	pool  *x509.CertPool
	csrf  string
	quiet bool
}

func (e *env) newClient() *apiClient {
	e.t.Helper()
	pem, err := os.ReadFile(e.caFile)
	if err != nil {
		e.t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		e.t.Fatal("the saved CA has no certificate")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return &apiClient{
		t: e.t, base: e.baseURL, jar: jar, pool: pool,
		c: &http.Client{
			Jar: jar, Timeout: 15 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}},
		},
	}
}

// call sends JSON and decodes a successful JSON answer into out. It returns the status code.
func (a *apiClient) call(method, path string, in, out any) int {
	a.t.Helper()
	st, _ := a.callRaw(method, path, in, out)
	return st
}

// callRaw is call that also returns the response body.
func (a *apiClient) callRaw(method, path string, in, out any) (int, []byte) {
	a.t.Helper()
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			a.t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.base+path, body)
	if err != nil {
		a.t.Fatal(err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.csrf != "" {
		req.Header.Set(apitypes.CSRFHeader, a.csrf)
	}
	resp, err := a.c.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		if !a.quiet {
			a.t.Logf("%s %s -> %d %s", method, path, resp.StatusCode, raw)
		}
	} else if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			a.t.Fatalf("%s %s: decode %s: %v", method, path, raw, err)
		}
	}
	return resp.StatusCode, raw
}

// signIn logs in through the JSON API.
func (a *apiClient) signIn(username, password string) {
	a.t.Helper()
	var resp apitypes.LoginResponse
	if st := a.call("POST", "/api/v1/auth/login", apitypes.LoginRequest{Username: username, Password: password}, &resp); st != http.StatusOK {
		a.t.Fatalf("login %s: status %d", username, st)
	}
	if resp.Status != apitypes.LoginOK {
		a.t.Fatalf("login %s: unexpected status %q", username, resp.Status)
	}
	var me apitypes.Me
	if st := a.call("GET", "/api/v1/me", nil, &me); st != http.StatusOK || me.Username != username {
		a.t.Fatalf("me after login: %d %+v", st, me)
	}
	a.csrf = me.CSRFToken
}

// cookieHeader is the Cookie header a browser would send to the manager.
func (a *apiClient) cookieHeader() string {
	u, _ := url.Parse(a.base)
	var parts []string
	for _, c := range a.jar.Cookies(u) {
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

// initialAdminPassword reads the generated admin password; it is never logged.
func (e *env) initialAdminPassword() string {
	e.t.Helper()
	out := e.mustKubectl(e.hub, "get", "secret", "k12r-initial-admin", "-n", namespace, "-o", "jsonpath={.data.password}")
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out))
	if err != nil || len(b) == 0 {
		e.t.Fatal("the initial admin Secret has no readable password")
	}
	return string(b)
}

// cliUser is one `k12r login` of a user, with its own state directory and kubeconfig.
type cliUser struct {
	e          *env
	username   string
	paths      cli.Paths
	kubeconfig string
	bin        string
}

// buildCLI compiles the k12r binary once into a temp dir.
func (e *env) buildCLI(dir string) string {
	e.t.Helper()
	bin := filepath.Join(dir, "k12r")
	mustRun(e.t, e.root, nil, "go", "build", "-o", bin, "./cmd/k12r")
	return bin
}

// login runs the real login flow in-process: the OpenBrowser hook performs the web half with
// the user's signed-in session, so the certificate comes from the CSR exchange.
func (e *env) login(bin, username, password string) *cliUser {
	e.t.Helper()
	dir := e.t.TempDir()
	u := &cliUser{e: e, username: username, paths: cli.Paths{Dir: filepath.Join(dir, "k12r")}, kubeconfig: filepath.Join(dir, "kubeconfig")}
	browser := e.newClient()
	browser.signIn(username, password)
	var logs bytes.Buffer
	cfg, err := cli.Login(context.Background(), cli.LoginOptions{
		Server: e.baseURL, CAFile: e.caFile, Paths: u.paths, Out: &logs, Timeout: time.Minute,
		OpenBrowser: func(loginURL string) error {
			go func() {
				resp, err := browser.c.Get(loginURL) // follows the redirect to the CLI's local callback
				if err != nil {
					e.t.Errorf("browser login: %v", err)
					return
				}
				resp.Body.Close()
			}()
			return nil
		},
	})
	if err != nil {
		e.t.Fatalf("k12r login as %s: %v\n%s", username, err, logs.String())
	}
	if cfg.Username != username {
		e.t.Fatalf("logged in as %q, want %q", cfg.Username, username)
	}
	u.bin = bin
	return u
}

func (u *cliUser) env() []string {
	return []string{"K12R_HOME=" + u.paths.Dir, "HOME=" + u.e.home, "KUBECONFIG=" + u.kubeconfig}
}

// use runs `k12r use <cluster>`, writing the context into the user's own kubeconfig.
func (u *cliUser) use(cluster string) {
	u.e.t.Helper()
	mustRun(u.e.t, u.e.root, u.env(), u.bin, "use", cluster, "--kubeconfig", u.kubeconfig)
}

// kubectl runs kubectl against a cluster through the k12r proxy.
func (u *cliUser) kubectl(cluster string, args ...string) (string, error) {
	args = append([]string{"--kubeconfig", u.kubeconfig, "--context", "k12r-" + cluster}, args...)
	return run(u.e.root, u.env(), "kubectl", args...)
}

func describe(out string, err error) string {
	return fmt.Sprintf("err=%v out=%s", err, strings.TrimSpace(out))
}
