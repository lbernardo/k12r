package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/lbernardo/k12r/internal/settings"
)

// OIDCSettingsKey is the settings key of the console-managed OIDC config.
const OIDCSettingsKey = "oidc"

// OIDC config sources.
const (
	OIDCSourceHelm    = "helm"    // flags/environment: read-only in the console
	OIDCSourceConsole = "console" // the settings table
)

var (
	// ErrOIDCManagedByHelm is returned when changing a config set by flags.
	ErrOIDCManagedByHelm = errors.New("single sign-on is set by the deployment (Helm values or flags) and cannot be changed here")
	// ErrOIDCInvalid wraps problems with a submitted config; the message is for the admin.
	ErrOIDCInvalid = errors.New("invalid single sign-on configuration")
)

const oidcDiscoveryTimeout = 10 * time.Second

// StoredOIDC is the config kept in the settings table. ClientSecret is sealed.
type StoredOIDC struct {
	IssuerURL     string   `json:"issuerURL"`
	ClientID      string   `json:"clientID"`
	ClientSecret  string   `json:"clientSecret,omitempty"`
	Scopes        []string `json:"scopes,omitempty"`
	GroupsClaim   string   `json:"groupsClaim,omitempty"`
	AutoProvision bool     `json:"autoProvision"`
}

// OIDCInput is what an admin submits. An empty ClientSecret keeps the stored one.
type OIDCInput struct {
	IssuerURL     string
	ClientID      string
	ClientSecret  string
	Scopes        []string
	GroupsClaim   string
	AutoProvision bool
}

// OIDCState is the active configuration, without the secret.
type OIDCState struct {
	Source        string // "", OIDCSourceHelm or OIDCSourceConsole
	IssuerURL     string
	ClientID      string
	SecretSet     bool
	Scopes        []string
	GroupsClaim   string
	AutoProvision bool
}

// OIDCTestResult is what the identity provider's discovery document says.
type OIDCTestResult struct {
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
	Warnings              []string
}

// OIDCManager owns the OIDC client the server uses. The client is swapped
// atomically, so saving a config applies at once, and a config that fails to
// initialise never replaces a working one. A config from flags (Static) wins
// over the settings table.
type OIDCManager struct {
	Store       *settings.Store
	RedirectURL string
	Static      *OIDCConfig
	// Connect builds a client from a config; default NewOIDC.
	Connect func(context.Context, OIDCConfig) (*OIDC, error)

	cur atomic.Pointer[OIDC]

	mu      sync.Mutex
	state   OIDCState
	version [32]byte // hash of the stored document the client was built from
}

// Current returns the active client, nil when single sign-on is off.
func (m *OIDCManager) Current() *OIDC { return m.cur.Load() }

func (m *OIDCManager) connect(ctx context.Context, cfg OIDCConfig) (*OIDC, error) {
	cfg.RedirectURL = m.RedirectURL
	if m.Connect != nil {
		return m.Connect(ctx, cfg)
	}
	return NewOIDC(ctx, cfg)
}

// Start loads the config at boot. A Static config that cannot be used is an
// error, as it always was; a stored one is only reported, so a bad value in
// the database never keeps the manager from starting.
func (m *OIDCManager) Start(ctx context.Context) error {
	if m.Static != nil {
		o, err := m.connect(ctx, *m.Static)
		if err != nil {
			return err
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.cur.Store(o)
		m.state = OIDCState{
			Source: OIDCSourceHelm, IssuerURL: m.Static.IssuerURL, ClientID: m.Static.ClientID,
			SecretSet: m.Static.ClientSecret != "", Scopes: m.Static.Scopes,
			GroupsClaim: m.Static.GroupsClaim, AutoProvision: m.Static.AutoProvision,
		}
		return nil
	}
	return m.Refresh(ctx)
}

// Refresh applies the stored config when it changed, for example after
// another replica saved it. The previous client stays when the new one fails.
func (m *OIDCManager) Refresh(ctx context.Context) error {
	if m.Static != nil || m.Store == nil {
		return nil
	}
	e, ok, err := m.Store.Entry(ctx, OIDCSettingsKey)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !ok {
		if m.cur.Load() != nil || m.state.Source != "" {
			m.cur.Store(nil)
			m.state = OIDCState{}
			m.version = [32]byte{}
		}
		return nil
	}
	sum := sha256.Sum256(e.Value)
	if sum == m.version {
		return nil
	}
	var st StoredOIDC
	if _, err := m.Store.Get(ctx, OIDCSettingsKey, &st); err != nil {
		return err
	}
	cfg, err := m.configFrom(st)
	if err != nil {
		return err
	}
	o, err := m.connect(ctx, cfg)
	if err != nil {
		return err
	}
	m.cur.Store(o)
	m.version = sum
	m.state = stateOf(OIDCSourceConsole, st)
	return nil
}

func (m *OIDCManager) configFrom(st StoredOIDC) (OIDCConfig, error) {
	cfg := OIDCConfig{
		IssuerURL: st.IssuerURL, ClientID: st.ClientID, Scopes: st.Scopes,
		GroupsClaim: st.GroupsClaim, AutoProvision: st.AutoProvision,
	}
	if st.ClientSecret != "" {
		secret, err := m.Store.Open(st.ClientSecret)
		if err != nil {
			return OIDCConfig{}, err
		}
		cfg.ClientSecret = secret
	}
	return cfg, nil
}

func stateOf(source string, st StoredOIDC) OIDCState {
	return OIDCState{
		Source: source, IssuerURL: st.IssuerURL, ClientID: st.ClientID, SecretSet: st.ClientSecret != "",
		Scopes: st.Scopes, GroupsClaim: st.GroupsClaim, AutoProvision: st.AutoProvision,
	}
}

// State describes the active configuration. When a stored config could not be
// applied, it describes the one in use.
func (m *OIDCManager) State() OIDCState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// normalize validates input and fills defaults; the secret is resolved later.
func normalizeOIDC(in OIDCInput) (OIDCInput, error) {
	in.IssuerURL = strings.TrimRight(strings.TrimSpace(in.IssuerURL), "/")
	in.ClientID = strings.TrimSpace(in.ClientID)
	in.GroupsClaim = strings.TrimSpace(in.GroupsClaim)
	if in.GroupsClaim == "" {
		in.GroupsClaim = "groups"
	}
	u, err := url.Parse(in.IssuerURL)
	switch {
	case in.IssuerURL == "":
		return in, fmt.Errorf("%w: the issuer URL is required", ErrOIDCInvalid)
	case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "":
		return in, fmt.Errorf("%w: the issuer URL must be an http(s) address such as https://idp.example.com", ErrOIDCInvalid)
	}
	if in.ClientID == "" {
		return in, fmt.Errorf("%w: the client ID is required", ErrOIDCInvalid)
	}
	var scopes []string
	for _, s := range in.Scopes {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(scopes, s) {
			scopes = append(scopes, s)
		}
	}
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "email", "profile"}
	}
	in.Scopes = scopes
	return in, nil
}

// secretFor returns the plain client secret to use: the submitted one or the stored one.
func (m *OIDCManager) secretFor(ctx context.Context, in OIDCInput) (string, error) {
	if in.ClientSecret != "" || m.Store == nil {
		return in.ClientSecret, nil
	}
	var st StoredOIDC
	if ok, err := m.Store.Get(ctx, OIDCSettingsKey, &st); err != nil || !ok || st.ClientSecret == "" {
		return "", err
	}
	return m.Store.Open(st.ClientSecret)
}

func discoveryError(issuer string, err error) error {
	return fmt.Errorf("%w: could not read the discovery document at %s/.well-known/openid-configuration: %v", ErrOIDCInvalid, issuer, err)
}

// Test fetches the issuer's discovery document and checks the scopes and the
// groups claim against it. It changes nothing.
func (m *OIDCManager) Test(ctx context.Context, in OIDCInput) (OIDCTestResult, error) {
	in, err := normalizeOIDC(in)
	if err != nil {
		return OIDCTestResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, oidcDiscoveryTimeout)
	defer cancel()
	p, err := oidc.NewProvider(ctx, in.IssuerURL)
	if err != nil {
		return OIDCTestResult{}, discoveryError(in.IssuerURL, err)
	}
	var doc struct {
		Issuer          string   `json:"issuer"`
		AuthURL         string   `json:"authorization_endpoint"`
		TokenURL        string   `json:"token_endpoint"`
		ScopesSupported []string `json:"scopes_supported"`
		ClaimsSupported []string `json:"claims_supported"`
	}
	if err := p.Claims(&doc); err != nil {
		return OIDCTestResult{}, discoveryError(in.IssuerURL, err)
	}
	res := OIDCTestResult{Issuer: doc.Issuer, AuthorizationEndpoint: doc.AuthURL, TokenEndpoint: doc.TokenURL}
	if len(doc.ScopesSupported) > 0 {
		for _, s := range in.Scopes {
			if !slices.Contains(doc.ScopesSupported, s) {
				res.Warnings = append(res.Warnings, fmt.Sprintf("The provider does not list the scope %q as supported.", s))
			}
		}
	}
	if len(doc.ClaimsSupported) > 0 && !slices.Contains(doc.ClaimsSupported, in.GroupsClaim) {
		res.Warnings = append(res.Warnings, fmt.Sprintf("The provider does not list the claim %q; groups will be empty unless it adds it to the ID token.", in.GroupsClaim))
	}
	return res, nil
}

// Save validates the config against the provider, stores it and applies it.
// Nothing changes when validation or initialisation fails.
func (m *OIDCManager) Save(ctx context.Context, in OIDCInput, by string) error {
	if m.Static != nil {
		return ErrOIDCManagedByHelm
	}
	if m.Store == nil {
		return errors.New("settings storage is not available")
	}
	in, err := normalizeOIDC(in)
	if err != nil {
		return err
	}
	secret, err := m.secretFor(ctx, in)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, oidcDiscoveryTimeout)
	defer cancel()
	cfg := OIDCConfig{
		IssuerURL: in.IssuerURL, ClientID: in.ClientID, ClientSecret: secret,
		Scopes: in.Scopes, GroupsClaim: in.GroupsClaim, AutoProvision: in.AutoProvision,
	}
	o, err := m.connect(cctx, cfg)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrOIDCInvalid, err)
	}
	st := StoredOIDC{
		IssuerURL: in.IssuerURL, ClientID: in.ClientID, Scopes: in.Scopes,
		GroupsClaim: in.GroupsClaim, AutoProvision: in.AutoProvision,
	}
	if secret != "" {
		if st.ClientSecret, err = m.Store.Seal(secret); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.Store.Put(ctx, OIDCSettingsKey, st, by); err != nil {
		return err
	}
	if e, ok, err := m.Store.Entry(ctx, OIDCSettingsKey); err == nil && ok {
		m.version = sha256.Sum256(e.Value)
	} else {
		m.version = [32]byte{} // the next Refresh rebuilds the client
	}
	m.cur.Store(o)
	m.state = stateOf(OIDCSourceConsole, st)
	return nil
}

// Disable removes the stored config and turns single sign-on off.
func (m *OIDCManager) Disable(ctx context.Context) error {
	if m.Static != nil {
		return ErrOIDCManagedByHelm
	}
	if m.Store == nil {
		return errors.New("settings storage is not available")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.Store.Delete(ctx, OIDCSettingsKey); err != nil {
		return err
	}
	m.cur.Store(nil)
	m.state = OIDCState{}
	m.version = [32]byte{}
	return nil
}

// Run re-reads the stored config every interval until ctx ends, so a change
// saved on another replica applies here too. It makes OIDCManager a
// controller-runtime Runnable.
func (m *OIDCManager) Run(ctx context.Context, interval time.Duration, onError func(error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := m.Refresh(ctx); err != nil && onError != nil {
				onError(err)
			}
		}
	}
}
