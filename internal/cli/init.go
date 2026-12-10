package cli

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net/url"
	"os"
)

// InitOptions is the default server and CA that `k12r init` stores.
type InitOptions struct {
	// Server is the k12r https URL.
	Server string
	// CA is the PEM bundle that verifies the server. Empty means the system
	// roots, and removes a CA stored earlier unless KeepCA is set.
	CA     []byte
	KeepCA bool
}

// Init stores the default server and CA without signing in. Everything is
// validated before anything is written. Pointing at another server forgets
// the previous login, because its certificate belongs to the old server.
func Init(p Paths, opts InitOptions) (Config, error) {
	base, err := url.Parse(opts.Server)
	if err != nil || base.Scheme != "https" || base.Host == "" {
		return Config{}, fmt.Errorf("the server must be an https URL, got %q", opts.Server)
	}
	if len(opts.CA) > 0 && !x509.NewCertPool().AppendCertsFromPEM(opts.CA) {
		return Config{}, errors.New("the CA file contains no PEM certificate")
	}

	cfg, err := LoadConfig(p)
	if err != nil && !errors.Is(err, ErrNotLoggedIn) {
		return Config{}, err
	}
	if cfg.Server != opts.Server {
		cfg = Config{}
	}
	cfg.Server = opts.Server

	switch {
	case opts.KeepCA:
	case len(opts.CA) > 0:
		if err := writeFile(p.ServerCA(), opts.CA); err != nil {
			return Config{}, err
		}
	default:
		if err := os.Remove(p.ServerCA()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return Config{}, err
		}
	}
	if err := saveConfig(p, cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
