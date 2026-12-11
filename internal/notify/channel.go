package notify

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Kind is the type of a channel.
type Kind string

const (
	KindWebhook Kind = "webhook"
	KindSlack   Kind = "slack"
	KindTeams   Kind = "teams"
	KindDiscord Kind = "discord"
	KindEmail   Kind = "email"
)

// SMTP TLS modes.
const (
	TLSNone     = "none"     // plain text; credentials are refused unless the host is local
	TLSStartTLS = "starttls" // upgrade after EHLO (usually port 587)
	TLSImplicit = "tls"      // TLS from the first byte (usually port 465)
)

// Config is what a channel needs besides its secrets; the API returns it as is.
type Config struct {
	// URL is the generic webhook's target. Slack, Teams and Discord URLs are
	// secrets and live in Secrets.
	URL string `json:"url,omitempty"`
	// AllowPrivate lets the channel reach private network addresses (10/8,
	// 172.16/12, 192.168/16, fc00::/7, 100.64/10). Loopback, link-local and
	// cloud metadata addresses are never allowed.
	AllowPrivate bool `json:"allowPrivate,omitempty"`

	Host     string   `json:"host,omitempty"`
	Port     int      `json:"port,omitempty"`
	TLS      string   `json:"tls,omitempty"`
	Username string   `json:"username,omitempty"`
	From     string   `json:"from,omitempty"`
	To       []string `json:"to,omitempty"` // extra recipients of every e-mail
}

// Secrets are write-only: stored sealed, never returned.
type Secrets struct {
	URL      string `json:"url,omitempty"`      // Slack, Teams, Discord
	Secret   string `json:"secret,omitempty"`   // webhook HMAC key
	Password string `json:"password,omitempty"` // SMTP
}

// Status is the outcome of the last delivery on a channel.
type Status struct {
	LastAttemptAt *time.Time
	LastOK        *bool
	LastError     string
	LastEvent     string
}

// Channel is a configured destination. Secrets is filled only after Open.
type Channel struct {
	ID        string
	Name      string
	Kind      Kind
	Enabled   bool
	Events    []EventType
	Config    Config
	Secrets   Secrets
	Sealed    []byte // Secrets, encrypted; this is what the store keeps
	Status    Status
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (c Channel) subscribed(e EventType) bool {
	return c.Enabled && slices.Contains(c.Events, e)
}

// secretValues lists the secrets, to scrub them from error messages.
func (s Secrets) values() []string {
	var out []string
	for _, v := range []string{s.URL, s.Secret, s.Password} {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// ValidationError is a refused channel definition; Field names the input.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalid(field, format string, a ...any) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, a...)}
}

const (
	maxNameLen = 64
	maxChannel = 25
)

// validate checks c (with Secrets set to the values it will use) and fills
// defaults. It does not touch the network: the dialer re-checks every address.
func (c *Channel) validate(allowLoopback bool) error {
	c.Name = strings.TrimSpace(c.Name)
	switch {
	case c.Name == "":
		return invalid("name", "name is required")
	case len(c.Name) > maxNameLen:
		return invalid("name", "name must have at most %d characters", maxNameLen)
	}
	for _, e := range c.Events {
		if !validEvent(e) {
			return invalid("events", "unknown event %q", e)
		}
	}
	if len(c.Events) == 0 {
		return invalid("events", "choose at least one event")
	}
	switch c.Kind {
	case KindWebhook:
		if err := checkURL("url", c.Config.URL, false, allowLoopback); err != nil {
			return err
		}
		if c.Secrets.Secret == "" {
			return invalid("secret", "the signing secret is required")
		}
	case KindSlack, KindTeams, KindDiscord:
		if err := checkURL("url", c.Secrets.URL, true, allowLoopback); err != nil {
			return err
		}
	case KindEmail:
		return c.validateEmail()
	default:
		return invalid("kind", "kind must be webhook, slack, teams, discord or email")
	}
	return nil
}

func (c *Channel) validateEmail() error {
	cfg := &c.Config
	cfg.Host = strings.TrimSpace(cfg.Host)
	if cfg.Host == "" || strings.ContainsAny(cfg.Host, "/ \r\n@") {
		return invalid("host", "enter the SMTP server's host name")
	}
	if cfg.TLS == "" {
		cfg.TLS = TLSStartTLS
	}
	if !slices.Contains([]string{TLSNone, TLSStartTLS, TLSImplicit}, cfg.TLS) {
		return invalid("tls", "tls must be none, starttls or tls")
	}
	if cfg.Port == 0 {
		cfg.Port = map[string]int{TLSNone: 25, TLSStartTLS: 587, TLSImplicit: 465}[cfg.TLS]
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return invalid("port", "port must be between 1 and 65535")
	}
	if _, err := parseAddress(cfg.From); err != nil {
		return invalid("from", "enter a valid sender address")
	}
	if strings.ContainsAny(cfg.Username, "\r\n") {
		return invalid("username", "invalid user name")
	}
	for _, to := range cfg.To {
		if _, err := parseAddress(to); err != nil {
			return invalid("to", "%q is not a valid address", to)
		}
	}
	return nil
}

func parseAddress(s string) (string, error) {
	if strings.ContainsAny(s, "\r\n") {
		return "", errors.New("invalid address")
	}
	a, err := mail.ParseAddress(strings.TrimSpace(s))
	if err != nil {
		return "", err
	}
	return a.Address, nil
}

// blockedHosts are names that always point somewhere forbidden.
var blockedHosts = []string{"localhost", "metadata.google.internal", "metadata"}

// checkURL is the static half of the SSRF defence: scheme, no user info and no
// forbidden literal host. The dialer enforces the rest on the resolved address.
func checkURL(field, raw string, httpsOnly, allowLoopback bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return invalid(field, "enter a valid URL")
	}
	if u.Scheme != "https" && (httpsOnly || u.Scheme != "http") {
		if httpsOnly {
			return invalid(field, "the URL must start with https://")
		}
		return invalid(field, "the URL must start with http:// or https://")
	}
	if u.User != nil {
		return invalid(field, "the URL must not contain a user name or password")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !allowLoopback && (slices.Contains(blockedHosts, host) || strings.HasSuffix(host, ".localhost")) {
		return invalid(field, "this address is not allowed")
	}
	if ip := net.ParseIP(host); ip != nil {
		if reason := forbiddenWith(ip, true, allowLoopback); reason != "" {
			return invalid(field, "this address is not allowed (%s)", reason)
		}
	}
	return nil
}
