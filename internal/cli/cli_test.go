package cli_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/cli"
	"github.com/lbernardo/k12r/internal/pki"
)

// fakeManager implements the manager endpoints the CLI uses, for a user
// that already has a browser session.
type fakeManager struct {
	srv       *httptest.Server
	ca        *pki.CA
	challenge string
	passwords map[string]apitypes.PasswordChange
	caFile    string
}

func newFakeManager(t *testing.T) *fakeManager {
	t.Helper()
	now := time.Now()
	ca, err := pki.NewCA(now)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.IssueServerCert([]string{"127.0.0.1"}, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	m := &fakeManager{ca: ca, passwords: map[string]apitypes.PasswordChange{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /cli/login", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		m.challenge = q.Get("challenge")
		cb := url.URL{Scheme: "http", Host: "127.0.0.1:" + q.Get("port"), Path: "/callback",
			RawQuery: url.Values{"code": {"code-1"}, "state": {q.Get("state")}}.Encode()}
		http.Redirect(w, r, cb.String(), http.StatusSeeOther)
	})
	mux.HandleFunc("POST /api/v1/cli/exchange", func(w http.ResponseWriter, r *http.Request) {
		var req apitypes.CLIExchange
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Code != "code-1" || oauth2.S256ChallengeFromVerifier(req.Verifier) != m.challenge {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(apitypes.Error{Code: "invalid_code", Message: "bad code"})
			return
		}
		certPEM, exp, err := ca.IssueClientCert([]byte(req.CSR), "alice", time.Hour, time.Now())
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(apitypes.Certificate{
			Username: "alice", Certificate: string(certPEM), ServerCA: string(ca.CertPEM),
			ExpiresAt: exp, Server: m.srv.URL,
		})
	})
	requireCert := func(w http.ResponseWriter, r *http.Request) bool {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.TLS.VerifiedChains[0][0].Subject.CommonName != "alice" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(apitypes.Error{Code: "unauthenticated", Message: "no cert"})
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/v1/clusters", func(w http.ResponseWriter, r *http.Request) {
		if !requireCert(w, r) {
			return
		}
		_ = json.NewEncoder(w).Encode(apitypes.ClusterList{Items: []apitypes.Cluster{
			{Name: "dev", Phase: "Connected", Server: m.srv.URL + "/k8s/dev", Accessible: true},
			{Name: "prod", Phase: "Connected", Server: m.srv.URL + "/k8s/prod"},
		}})
	})
	mux.HandleFunc("PUT /api/v1/users/{name}/password", func(w http.ResponseWriter, r *http.Request) {
		if !requireCert(w, r) {
			return
		}
		var body apitypes.PasswordChange
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.passwords[r.PathValue("name")] = body
		w.WriteHeader(http.StatusNoContent)
	})
	m.srv = httptest.NewUnstartedServer(mux)
	m.srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{cert}, ClientCAs: ca.CertPool(),
		ClientAuth: tls.VerifyClientCertIfGiven, MinVersion: tls.VersionTLS12,
	}
	m.srv.StartTLS()
	t.Cleanup(m.srv.Close)
	m.caFile = filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(m.caFile, ca.CertPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return m
}

// browser follows the login redirect like a signed-in browser would.
func (m *fakeManager) browser(t *testing.T) func(string) error {
	return func(u string) error {
		go func() {
			c := m.srv.Client()
			c.CheckRedirect = nil
			resp, err := c.Get(u)
			if err != nil {
				t.Errorf("browser: %v", err)
				return
			}
			_ = resp.Body.Close()
		}()
		return nil
	}
}

func login(t *testing.T, m *fakeManager) (cli.Paths, cli.Config) {
	t.Helper()
	paths := cli.Paths{Dir: t.TempDir()}
	cfg, err := cli.Login(context.Background(), cli.LoginOptions{
		Server: m.srv.URL, CAFile: m.caFile, Paths: paths, OpenBrowser: m.browser(t),
		Out: os.Stderr, Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths, cfg
}

func TestLoginStoresKeyAndCertificate(t *testing.T) {
	m := newFakeManager(t)
	paths, cfg := login(t, m)
	if cfg.Username != "alice" || cfg.Server != m.srv.URL || cfg.ExpiresAt.IsZero() {
		t.Fatalf("config = %+v", cfg)
	}
	loaded, err := cli.LoadConfig(paths)
	if err != nil || loaded.Username != "alice" {
		t.Fatalf("LoadConfig = %+v, %v", loaded, err)
	}
	info, err := os.Stat(paths.Key())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("private key must be 0600: %v %v", info, err)
	}
	if _, err := tls.LoadX509KeyPair(paths.Cert(), paths.Key()); err != nil {
		t.Fatalf("stored certificate does not match the key: %v", err)
	}
	raw, _ := os.ReadFile(paths.Cert())
	block, _ := pem.Decode(raw)
	cert, _ := x509.ParseCertificate(block.Bytes)
	if cert.Subject.CommonName != "alice" {
		t.Fatalf("CN = %q", cert.Subject.CommonName)
	}
}

func TestLoginRejectsMismatchedState(t *testing.T) {
	m := newFakeManager(t)
	paths := cli.Paths{Dir: t.TempDir()}
	evil := func(u string) error {
		parsed, _ := url.Parse(u)
		port := parsed.Query().Get("port")
		go func() {
			resp, err := http.Get("http://127.0.0.1:" + port + "/callback?code=x&state=forged")
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	}
	_, err := cli.Login(context.Background(), cli.LoginOptions{
		Server: m.srv.URL, CAFile: m.caFile, Paths: paths, OpenBrowser: evil, Out: os.Stderr, Timeout: 5 * time.Second,
	})
	if err == nil {
		t.Fatal("a callback with a forged state must fail the login")
	}
	if _, err := cli.LoadConfig(paths); err != cli.ErrNotLoggedIn {
		t.Fatalf("nothing should be stored: %v", err)
	}
}

func TestAPIUsesTheClientCertificate(t *testing.T) {
	m := newFakeManager(t)
	paths, _ := login(t, m)
	api, _, err := cli.NewAPI(paths)
	if err != nil {
		t.Fatal(err)
	}
	clusters, err := api.Clusters(context.Background())
	if err != nil || len(clusters) != 1 || clusters[0].Name != "dev" {
		t.Fatalf("Clusters = %+v, %v", clusters, err)
	}
	if err := api.SetPassword(context.Background(), "bob", apitypes.PasswordChange{Password: "n3w-passw0rd!"}); err != nil {
		t.Fatal(err)
	}
	if m.passwords["bob"].Password != "n3w-passw0rd!" {
		t.Fatalf("passwords = %+v", m.passwords)
	}
}

func TestNotLoggedIn(t *testing.T) {
	if _, _, err := cli.NewAPI(cli.Paths{Dir: t.TempDir()}); err != cli.ErrNotLoggedIn {
		t.Fatalf("err = %v", err)
	}
}

func TestUseClusterAndLogout(t *testing.T) {
	m := newFakeManager(t)
	paths, cfg := login(t, m)
	kubeconfig := filepath.Join(t.TempDir(), "config")
	// A pre-existing, unrelated context must survive.
	if err := os.WriteFile(kubeconfig, []byte(`apiVersion: v1
kind: Config
clusters: [{name: other, cluster: {server: "https://other:6443"}}]
users: [{name: other, user: {token: x}}]
contexts: [{name: other, context: {cluster: other, user: other}}]
current-context: other
`), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := cli.UseCluster(kubeconfig, paths, cfg, apitypes.Cluster{Name: "dev", Server: m.srv.URL + "/k8s/dev"})
	if err != nil || name != "k12r-dev" {
		t.Fatalf("UseCluster = %q, %v", name, err)
	}
	kc, err := clientcmd.LoadFromFile(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	host := mustHost(t, m.srv.URL)
	user := kc.AuthInfos["k12r@"+host]
	if kc.CurrentContext != "k12r-dev" || kc.Clusters["k12r-dev"].Server != m.srv.URL+"/k8s/dev" ||
		kc.Clusters["k12r-dev"].CertificateAuthority != paths.ServerCA() ||
		user == nil || user.ClientCertificate != paths.Cert() || user.ClientKey != paths.Key() ||
		kc.Contexts["k12r-dev"].AuthInfo != "k12r@"+host || kc.Contexts["other"] == nil {
		t.Fatalf("kubeconfig = %+v", kc)
	}

	if err := cli.Logout(paths, kubeconfig); err != nil {
		t.Fatal(err)
	}
	kc, _ = clientcmd.LoadFromFile(kubeconfig)
	if kc.Contexts["k12r-dev"] != nil || kc.AuthInfos["k12r@"+host] != nil || kc.Contexts["other"] == nil || kc.CurrentContext != "" {
		t.Fatalf("after logout: %+v", kc)
	}
	if _, err := os.Stat(paths.Key()); !os.IsNotExist(err) {
		t.Fatal("logout must delete the private key")
	}
}

func mustHost(t *testing.T, raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Hostname() + "-" + strconv.Itoa(portOf(u))
}

func portOf(u *url.URL) int { p, _ := strconv.Atoi(u.Port()); return p }

func TestLoginKeepsNoCAWhenTheSystemRootsVerifyTheServer(t *testing.T) {
	m := newFakeManager(t)
	defer cli.SetSystemRoots(m.ca.CertPool())()
	paths := cli.Paths{Dir: t.TempDir()}
	if _, err := cli.Login(context.Background(), cli.LoginOptions{
		Server: m.srv.URL, Paths: paths, OpenBrowser: m.browser(t), Out: os.Stderr, Timeout: 10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.ServerCA()); !os.IsNotExist(err) {
		t.Fatalf("the manager's CA must not be stored when the system roots verify the server: %v", err)
	}
}

func TestLoginDropsAStaleStoredCA(t *testing.T) {
	m := newFakeManager(t)
	defer cli.SetSystemRoots(m.ca.CertPool())()
	other, err := pki.NewCA(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	paths := cli.Paths{Dir: t.TempDir()}
	if err := os.WriteFile(paths.ServerCA(), other.CertPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Login(context.Background(), cli.LoginOptions{
		Server: m.srv.URL, Paths: paths, OpenBrowser: m.browser(t), Out: os.Stderr, Timeout: 10 * time.Second,
	}); err != nil {
		t.Fatalf("a stored CA that no longer verifies must fall back to the system roots: %v", err)
	}
	if _, err := os.Stat(paths.ServerCA()); !os.IsNotExist(err) {
		t.Fatalf("the stale CA must be removed: %v", err)
	}
}

func TestLoginKeepsTheStoredCAWhenItVerifiesTheServer(t *testing.T) {
	m := newFakeManager(t)
	paths := cli.Paths{Dir: t.TempDir()}
	if err := os.WriteFile(paths.ServerCA(), m.ca.CertPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Login(context.Background(), cli.LoginOptions{
		Server: m.srv.URL, Paths: paths, OpenBrowser: m.browser(t), Out: os.Stderr, Timeout: 10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.ServerCA()); err != nil {
		t.Fatalf("the stored CA must be kept: %v", err)
	}
}

func TestUseClusterKeepsTheServerTheCLIWasInitWith(t *testing.T) {
	m := newFakeManager(t)
	paths, cfg := login(t, m)
	kubeconfig := filepath.Join(t.TempDir(), "config")
	// The API reports the console address; kubectl must use the init address.
	_, err := cli.UseCluster(kubeconfig, paths, cfg, apitypes.Cluster{Name: "dev", Server: "https://console.example.com/k8s/dev"})
	if err != nil {
		t.Fatal(err)
	}
	kc, err := clientcmd.LoadFromFile(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := kc.Clusters["k12r-dev"].Server, m.srv.URL+"/k8s/dev"; got != want {
		t.Fatalf("server = %q, want %q", got, want)
	}
}
