package apitypes

import "time"

// NotificationChannel is a channel as admins see it. Secrets are write-only:
// SecretsSet says which ones are stored, never their value. For Slack, Teams
// and Discord the URL is a secret, so only its host (Target) is shown.
type NotificationChannel struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Enabled      bool     `json:"enabled"`
	Events       []string `json:"events"`
	URL          string   `json:"url,omitempty"`    // generic webhook only
	Target       string   `json:"target,omitempty"` // host of a secret URL
	AllowPrivate bool     `json:"allowPrivate"`

	Host       string   `json:"host,omitempty"`
	Port       int      `json:"port,omitempty"`
	TLS        string   `json:"tls,omitempty"`
	Username   string   `json:"username,omitempty"`
	From       string   `json:"from,omitempty"`
	To         []string `json:"to,omitempty"`
	SecretsSet []string `json:"secretsSet"`

	LastAttemptAt *time.Time `json:"lastAttemptAt,omitempty"`
	LastOK        *bool      `json:"lastOK,omitempty"`
	LastError     string     `json:"lastError,omitempty"`
	LastEvent     string     `json:"lastEvent,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
}

// NotificationChannelList is the answer of GET /api/v1/notifications/channels.
type NotificationChannelList struct {
	Items  []NotificationChannel `json:"items"`
	Events []string              `json:"events"`
}

// NotificationChannelInput creates or updates a channel. Blank secrets keep
// what is stored.
type NotificationChannelInput struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Enabled      bool     `json:"enabled"`
	Events       []string `json:"events"`
	URL          string   `json:"url,omitempty"`
	AllowPrivate bool     `json:"allowPrivate,omitempty"`
	// Secret signs the generic webhook; empty on create generates one.
	Secret       string   `json:"secret,omitempty"`
	RotateSecret bool     `json:"rotateSecret,omitempty"`
	Host         string   `json:"host,omitempty"`
	Port         int      `json:"port,omitempty"`
	TLS          string   `json:"tls,omitempty"`
	Username     string   `json:"username,omitempty"`
	Password     string   `json:"password,omitempty"`
	From         string   `json:"from,omitempty"`
	To           []string `json:"to,omitempty"`
}

// NotificationChannelSaved is the answer of create and update.
// GeneratedSecret is set once, when the server made the webhook secret.
type NotificationChannelSaved struct {
	NotificationChannel
	GeneratedSecret string `json:"generatedSecret,omitempty"`
}

// NotificationTest is the body of the "Send test" call; To is where an e-mail
// channel sends the test (default: the admin's own address).
type NotificationTest struct {
	To string `json:"to,omitempty"`
}
