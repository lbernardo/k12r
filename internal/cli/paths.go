// Package cli implements the k12r command-line client.
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ErrNotLoggedIn means there is no stored login: run `k12r login`.
var ErrNotLoggedIn = errors.New("not logged in: run `k12r login --server <url>`")

// Paths locates the CLI's state.
type Paths struct{ Dir string }

// DefaultPaths uses $K12R_HOME, or ~/.k12r.
func DefaultPaths() (Paths, error) {
	if dir := os.Getenv("K12R_HOME"); dir != "" {
		return Paths{Dir: dir}, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("home directory: %w", err)
	}
	return Paths{Dir: filepath.Join(home, ".k12r")}, nil
}

func (p Paths) Config() string   { return filepath.Join(p.Dir, "config.json") }
func (p Paths) Key() string      { return filepath.Join(p.Dir, "client.key") }
func (p Paths) Cert() string     { return filepath.Join(p.Dir, "client.crt") }
func (p Paths) ServerCA() string { return filepath.Join(p.Dir, "server-ca.crt") }

// Config is the stored login.
type Config struct {
	Server    string    `json:"server"`
	Username  string    `json:"username"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func LoadConfig(p Paths) (Config, error) {
	raw, err := os.ReadFile(p.Config())
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, ErrNotLoggedIn
	}
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("%s: %w", p.Config(), err)
	}
	return cfg, nil
}

func saveConfig(p Paths, cfg Config) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(p.Config(), raw)
}

// writeFile replaces path atomically with an owner-only (0600) file.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after the rename
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
