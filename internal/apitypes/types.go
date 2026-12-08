// Package apitypes holds the JSON types of the k12r REST API, shared by the
// server and the CLI.
package apitypes

import "time"

// CSRFHeader must carry the session's CSRF token on mutating requests
// authenticated by a browser session.
const CSRFHeader = "X-CSRF-Token"

// Error is the body of every API error.
type Error struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details"`
}

// Me describes the caller.
type Me struct {
	Username     string   `json:"username"`
	Email        string   `json:"email"`
	DisplayName  string   `json:"displayName,omitempty"`
	AuthProvider string   `json:"authProvider"`
	AuthMethod   string   `json:"authMethod"`
	Roles        []string `json:"roles"`
	Groups       []string `json:"groups"`
	Clusters     []string `json:"clusters"`
	CSRFToken    string   `json:"csrfToken,omitempty"`
}

// Cluster is a cluster the caller can reach through the proxy.
type Cluster struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
	Phase       string `json:"phase"`
	Server      string `json:"server"`
}

type ClusterList struct {
	Items []Cluster `json:"items"`
}

// PasswordChange sets a local user's password. CurrentPassword is required
// when users change their own password.
type PasswordChange struct {
	Password        string `json:"password"`
	CurrentPassword string `json:"currentPassword,omitempty"`
}

// CertificateRequest asks for a client certificate for the caller.
type CertificateRequest struct {
	CSR string `json:"csr"`
}

// Certificate is an issued client certificate. ServerCA is the PEM bundle that
// verifies the manager's TLS certificate; empty when it is publicly trusted.
type Certificate struct {
	Username    string    `json:"username"`
	Certificate string    `json:"certificate"`
	ServerCA    string    `json:"serverCA,omitempty"`
	ExpiresAt   time.Time `json:"expiresAt"`
	Server      string    `json:"server"`
}

// CLIExchange trades a one-time CLI login code for a certificate.
type CLIExchange struct {
	Code     string `json:"code"`
	Verifier string `json:"verifier"`
	CSR      string `json:"csr"`
}
