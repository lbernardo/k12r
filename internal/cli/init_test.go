package cli_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/lbernardo/k12r/internal/cli"
)

func readCA(t *testing.T, m *fakeManager) []byte {
	t.Helper()
	raw, err := os.ReadFile(m.caFile)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestInitStoresServerAndCA(t *testing.T) {
	m := newFakeManager(t)
	paths := cli.Paths{Dir: t.TempDir()}
	cfg, err := cli.Init(paths, cli.InitOptions{Server: m.srv.URL, CA: readCA(t, m)})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server != m.srv.URL || cfg.Username != "" {
		t.Fatalf("config = %+v", cfg)
	}
	loaded, err := cli.LoadConfig(paths)
	if err != nil || loaded.Server != m.srv.URL {
		t.Fatalf("LoadConfig = %+v, %v", loaded, err)
	}
	stored, err := os.ReadFile(paths.ServerCA())
	if err != nil || string(stored) != string(readCA(t, m)) {
		t.Fatalf("stored CA = %q, %v", stored, err)
	}
	if info, _ := os.Stat(paths.ServerCA()); info.Mode().Perm() != 0o600 {
		t.Fatalf("CA mode = %v", info.Mode())
	}
}

func TestInitValidatesInput(t *testing.T) {
	paths := cli.Paths{Dir: t.TempDir()}
	for name, opts := range map[string]cli.InitOptions{
		"http server":   {Server: "http://k12r.example.com"},
		"no host":       {Server: "https://"},
		"empty server":  {},
		"not a PEM":     {Server: "https://k12r.example.com", CA: []byte("nope")},
		"no certficate": {Server: "https://k12r.example.com", CA: []byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n")},
	} {
		if _, err := cli.Init(paths, opts); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := os.Stat(paths.Config()); !os.IsNotExist(err) {
		t.Fatal("a rejected init must not write anything")
	}
}

func TestInitKeepsOrClearsTheCA(t *testing.T) {
	m := newFakeManager(t)
	paths := cli.Paths{Dir: t.TempDir()}
	if _, err := cli.Init(paths, cli.InitOptions{Server: m.srv.URL, CA: readCA(t, m)}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Init(paths, cli.InitOptions{Server: m.srv.URL, KeepCA: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.ServerCA()); err != nil {
		t.Fatalf("KeepCA must keep the CA: %v", err)
	}
	if _, err := cli.Init(paths, cli.InitOptions{Server: m.srv.URL}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.ServerCA()); !os.IsNotExist(err) {
		t.Fatal("no CA means the system roots: the stored CA must go")
	}
}

func TestLoginUsesTheStoredCA(t *testing.T) {
	m := newFakeManager(t)
	paths := cli.Paths{Dir: t.TempDir()}
	if _, err := cli.Init(paths, cli.InitOptions{Server: m.srv.URL, CA: readCA(t, m)}); err != nil {
		t.Fatal(err)
	}
	cfg, err := cli.Login(context.Background(), cli.LoginOptions{
		Server: m.srv.URL, Paths: paths, OpenBrowser: m.browser(t), Out: os.Stderr, Timeout: 10 * time.Second,
	})
	if err != nil || cfg.Username != "alice" {
		t.Fatalf("Login = %+v, %v", cfg, err)
	}
}

func TestInitWithANewServerForgetsTheOldLogin(t *testing.T) {
	m := newFakeManager(t)
	paths, _ := login(t, m)
	if _, err := cli.Init(paths, cli.InitOptions{Server: "https://other.example.com", KeepCA: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := cli.NewAPI(paths); err != cli.ErrNotLoggedIn {
		t.Fatalf("NewAPI err = %v, want ErrNotLoggedIn", err)
	}
}

func TestLogoutKeepsTheInitSettings(t *testing.T) {
	m := newFakeManager(t)
	paths := cli.Paths{Dir: t.TempDir()}
	if _, err := cli.Init(paths, cli.InitOptions{Server: m.srv.URL, CA: readCA(t, m)}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Login(context.Background(), cli.LoginOptions{
		Server: m.srv.URL, Paths: paths, OpenBrowser: m.browser(t), Out: os.Stderr, Timeout: 10 * time.Second,
	}); err != nil {
		t.Fatal(err)
	}
	if err := cli.Logout(paths, t.TempDir()+"/kubeconfig"); err != nil {
		t.Fatal(err)
	}
	cfg, err := cli.LoadConfig(paths)
	if err != nil || cfg.Server != m.srv.URL || cfg.Username != "" {
		t.Fatalf("config after logout = %+v, %v", cfg, err)
	}
	if _, err := os.Stat(paths.ServerCA()); err != nil {
		t.Fatalf("logout must keep the CA: %v", err)
	}
	if _, err := os.Stat(paths.Key()); !os.IsNotExist(err) {
		t.Fatal("logout must delete the private key")
	}
}
