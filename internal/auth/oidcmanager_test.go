package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/auth/oidctest"
	"github.com/lbernardo/k12r/internal/settings"
)

func newStore(t *testing.T, backend settings.Backend) *settings.Store {
	t.Helper()
	key, err := settings.DeriveKey([]byte("ca-private-key"), "settings")
	if err != nil {
		t.Fatal(err)
	}
	s, err := settings.New(backend, key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newManager(t *testing.T, backend settings.Backend) *auth.OIDCManager {
	t.Helper()
	return &auth.OIDCManager{Store: newStore(t, backend), RedirectURL: "https://k12r.example.com/auth/oidc/callback"}
}

func input(idp *oidctest.Provider) auth.OIDCInput {
	return auth.OIDCInput{IssuerURL: idp.Issuer(), ClientID: "k12r", ClientSecret: "s3cret", AutoProvision: true}
}

func TestOIDCManagerSaveAppliesWithoutRestart(t *testing.T) {
	idp := oidctest.New(t)
	backend := &settings.MemoryBackend{}
	m := newManager(t, backend)
	ctx := context.Background()
	if err := m.Start(ctx); err != nil || m.Current() != nil {
		t.Fatalf("start with nothing stored: %v, %v", err, m.Current())
	}
	if err := m.Save(ctx, input(idp), "root"); err != nil {
		t.Fatal(err)
	}
	if m.Current() == nil || !m.Current().AutoProvision() {
		t.Fatal("saved config did not become active")
	}
	st := m.State()
	if st.Source != auth.OIDCSourceConsole || st.IssuerURL != idp.Issuer() || !st.SecretSet || st.GroupsClaim != "groups" {
		t.Fatalf("state: %+v", st)
	}
	if len(st.Scopes) != 3 {
		t.Fatalf("default scopes: %v", st.Scopes)
	}
}

func TestOIDCManagerEncryptsTheSecretAtRest(t *testing.T) {
	idp := oidctest.New(t)
	backend := &settings.MemoryBackend{}
	m := newManager(t, backend)
	if err := m.Save(context.Background(), input(idp), "root"); err != nil {
		t.Fatal(err)
	}
	e, ok, _ := backend.Get(context.Background(), auth.OIDCSettingsKey)
	if !ok || strings.Contains(string(e.Value), "s3cret") || !strings.Contains(string(e.Value), "enc:v1:") {
		t.Fatalf("stored document must hold a sealed secret: %s", e.Value)
	}
	// Another manager with the same key reads it back.
	m2 := newManager(t, backend)
	if err := m2.Start(context.Background()); err != nil || m2.Current() == nil {
		t.Fatalf("restart: %v %v", err, m2.Current())
	}
}

func TestOIDCManagerKeepsStoredSecretWhenBlank(t *testing.T) {
	idp := oidctest.New(t)
	backend := &settings.MemoryBackend{}
	m := newManager(t, backend)
	ctx := context.Background()
	if err := m.Save(ctx, input(idp), "root"); err != nil {
		t.Fatal(err)
	}
	before, _, _ := backend.Get(ctx, auth.OIDCSettingsKey)
	in := input(idp)
	in.ClientSecret = ""
	in.GroupsClaim = "roles"
	if err := m.Save(ctx, in, "root"); err != nil {
		t.Fatal(err)
	}
	after, _, _ := backend.Get(ctx, auth.OIDCSettingsKey)
	if !m.State().SecretSet || m.State().GroupsClaim != "roles" || string(before.Value) == string(after.Value) {
		t.Fatalf("state %+v", m.State())
	}
	st := newStore(t, backend)
	var doc auth.StoredOIDC
	if _, err := st.Get(ctx, auth.OIDCSettingsKey, &doc); err != nil {
		t.Fatal(err)
	}
	if plain, err := st.Open(doc.ClientSecret); err != nil || plain != "s3cret" {
		t.Fatalf("secret after blank update: %q %v", plain, err)
	}
}

func TestOIDCManagerKeepsWorkingClientWhenNewOneFails(t *testing.T) {
	idp := oidctest.New(t)
	m := newManager(t, &settings.MemoryBackend{})
	ctx := context.Background()
	if err := m.Save(ctx, input(idp), "root"); err != nil {
		t.Fatal(err)
	}
	old := m.Current()
	bad := input(idp)
	bad.IssuerURL = "http://127.0.0.1:1"
	err := m.Save(ctx, bad, "root")
	if !errors.Is(err, auth.ErrOIDCInvalid) {
		t.Fatalf("want ErrOIDCInvalid, got %v", err)
	}
	if m.Current() != old || m.State().IssuerURL != idp.Issuer() {
		t.Fatal("the working client must stay after a failed save")
	}
}

func TestOIDCManagerValidatesInput(t *testing.T) {
	m := newManager(t, &settings.MemoryBackend{})
	for name, in := range map[string]auth.OIDCInput{
		"no issuer":  {ClientID: "k12r"},
		"bad scheme": {IssuerURL: "ftp://idp.example.com", ClientID: "k12r"},
		"no host":    {IssuerURL: "https://", ClientID: "k12r"},
		"no client":  {IssuerURL: "https://idp.example.com"},
	} {
		if err := m.Save(context.Background(), in, "root"); !errors.Is(err, auth.ErrOIDCInvalid) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := m.Test(context.Background(), in); !errors.Is(err, auth.ErrOIDCInvalid) {
			t.Errorf("%s (test): %v", name, err)
		}
	}
}

func TestOIDCManagerHelmWins(t *testing.T) {
	idp := oidctest.New(t)
	backend := &settings.MemoryBackend{}
	// A stored config exists, but the deployment's config takes precedence.
	if err := newManager(t, backend).Save(context.Background(), input(idp), "root"); err != nil {
		t.Fatal(err)
	}
	m := newManager(t, backend)
	m.Static = &auth.OIDCConfig{IssuerURL: idp.Issuer(), ClientID: "from-helm", ClientSecret: "x"}
	ctx := context.Background()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if st := m.State(); st.Source != auth.OIDCSourceHelm || st.ClientID != "from-helm" || !st.SecretSet {
		t.Fatalf("state: %+v", st)
	}
	if err := m.Save(ctx, input(idp), "root"); !errors.Is(err, auth.ErrOIDCManagedByHelm) {
		t.Fatalf("save: %v", err)
	}
	if err := m.Disable(ctx); !errors.Is(err, auth.ErrOIDCManagedByHelm) {
		t.Fatalf("disable: %v", err)
	}
	if err := m.Refresh(ctx); err != nil || m.State().ClientID != "from-helm" {
		t.Fatalf("refresh must not replace it: %v %+v", err, m.State())
	}
}

func TestOIDCManagerStaticFailureIsAnError(t *testing.T) {
	m := newManager(t, &settings.MemoryBackend{})
	m.Static = &auth.OIDCConfig{IssuerURL: "http://127.0.0.1:1", ClientID: "x"}
	if err := m.Start(context.Background()); err == nil {
		t.Fatal("an unusable helm config must fail the start, as before")
	}
}

func TestOIDCManagerRefreshPicksUpOtherReplicasChanges(t *testing.T) {
	idp := oidctest.New(t)
	backend := &settings.MemoryBackend{}
	a, b := newManager(t, backend), newManager(t, backend)
	ctx := context.Background()
	_ = a.Start(ctx)
	_ = b.Start(ctx)
	if err := a.Save(ctx, input(idp), "root"); err != nil {
		t.Fatal(err)
	}
	if b.Current() != nil {
		t.Fatal("b should not know yet")
	}
	if err := b.Refresh(ctx); err != nil || b.Current() == nil {
		t.Fatalf("refresh: %v", err)
	}
	cur := b.Current()
	if err := b.Refresh(ctx); err != nil || b.Current() != cur {
		t.Fatal("an unchanged config must not rebuild the client")
	}
	if err := a.Disable(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Refresh(ctx); err != nil || b.Current() != nil || b.State().Source != "" {
		t.Fatalf("disable did not propagate: %v %+v", err, b.State())
	}
}

func TestOIDCManagerRefreshKeepsClientOnBadStoredConfig(t *testing.T) {
	idp := oidctest.New(t)
	backend := &settings.MemoryBackend{}
	m := newManager(t, backend)
	ctx := context.Background()
	if err := m.Save(ctx, input(idp), "root"); err != nil {
		t.Fatal(err)
	}
	old := m.Current()
	if err := backend.Put(ctx, auth.OIDCSettingsKey, []byte(`{"issuerURL":"http://127.0.0.1:1","clientID":"x"}`), "other"); err != nil {
		t.Fatal(err)
	}
	if err := m.Refresh(ctx); err == nil {
		t.Fatal("expected the refresh to report the failure")
	}
	if m.Current() != old {
		t.Fatal("the working client must stay")
	}
}

func TestOIDCManagerUnreadableSecretDoesNotCrashStart(t *testing.T) {
	idp := oidctest.New(t)
	backend := &settings.MemoryBackend{}
	if err := newManager(t, backend).Save(context.Background(), input(idp), "root"); err != nil {
		t.Fatal(err)
	}
	// Same table, different manager key (e.g. the CA was replaced).
	key, _ := settings.DeriveKey([]byte("another-ca"), "settings")
	other, _ := settings.New(backend, key)
	m := &auth.OIDCManager{Store: other}
	if err := m.Start(context.Background()); err == nil || m.Current() != nil {
		t.Fatalf("want an error and SSO off, got %v / %v", err, m.Current())
	}
}

func TestOIDCManagerTest(t *testing.T) {
	idp := oidctest.New(t)
	m := newManager(t, &settings.MemoryBackend{})
	res, err := m.Test(context.Background(), input(idp))
	if err != nil {
		t.Fatal(err)
	}
	if res.Issuer != idp.Issuer() || !strings.HasSuffix(res.AuthorizationEndpoint, "/authorize") || res.TokenEndpoint == "" {
		t.Fatalf("result: %+v", res)
	}
	bad := input(idp)
	bad.IssuerURL = "http://127.0.0.1:1"
	if _, err := m.Test(context.Background(), bad); !errors.Is(err, auth.ErrOIDCInvalid) || !strings.Contains(err.Error(), "openid-configuration") {
		t.Fatalf("unreachable issuer: %v", err)
	}
}
