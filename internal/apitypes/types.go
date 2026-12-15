// Package apitypes holds the JSON types of the k12r REST API, shared by the
// server and the CLI.
package apitypes

import (
	"encoding/json"
	"time"
)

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
	MFAEnabled   bool     `json:"mfaEnabled"`
	MFARequired  bool     `json:"mfaRequired"`
	CSRFToken    string   `json:"csrfToken,omitempty"`
}

// Cluster is a cluster as listed by GET /api/v1/clusters. Admins and viewers
// see every cluster; other users only those they can access. Accessible tells
// whether the caller can reach it through the proxy.
type Cluster struct {
	Name              string            `json:"name"`
	DisplayName       string            `json:"displayName,omitempty"`
	Description       string            `json:"description,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Phase             string            `json:"phase"`
	Server            string            `json:"server"`
	Accessible        bool              `json:"accessible"`
	LastHeartbeat     *time.Time        `json:"lastHeartbeat,omitempty"`
	KubernetesVersion string            `json:"kubernetesVersion,omitempty"`
	AgentVersion      string            `json:"agentVersion,omitempty"`
}

type ClusterList struct {
	Items []Cluster `json:"items"`
}

// AgentInstall is what an agent needs to connect a cluster.
type AgentInstall struct {
	Cluster       string `json:"cluster"`
	Token         string `json:"token"`
	TunnelAddress string `json:"tunnelAddress"`
	CACert        string `json:"caCert"`
}

// ClusterAccess is one user's grant on a cluster.
type ClusterAccess struct {
	User           string     `json:"user"`
	RolePermission string     `json:"rolePermission"`
	Source         string     `json:"source"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
}

type ClusterAccessList struct {
	Items []ClusterAccess `json:"items"`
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

// LoginRequest signs in with a local password.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Login statuses.
const (
	LoginOK                    = "ok"
	LoginMFARequired           = "mfa_required"
	LoginMFAEnrollmentRequired = "mfa_enrollment_required"
)

// Second factors.
const (
	MFAMethodTOTP     = "totp"
	MFAMethodWebAuthn = "webauthn"
)

// LoginResponse tells whether the sign-in is complete or needs a second factor:
// a TOTP code (POST /api/v1/auth/mfa) or a security key (POST
// /api/v1/auth/webauthn/options, then POST /api/v1/auth/webauthn). Methods
// lists the factors the user can use, or, with mfa_enrollment_required, the
// ones they can enroll. Enrollment is the TOTP secret to enroll.
type LoginResponse struct {
	Status     string         `json:"status"`
	Methods    []string       `json:"methods,omitempty"`
	Enrollment *MFAEnrollment `json:"enrollment,omitempty"`
}

// MFAEnrollment is a new TOTP secret and its otpauth:// URI (for a QR code).
type MFAEnrollment struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

// MFACode carries a 6-digit TOTP code.
type MFACode struct {
	Code string `json:"code"`
}

// AuthProviders lists the sign-in methods offered by the login screen.
type AuthProviders struct {
	Local bool `json:"local"`
	OIDC  bool `json:"oidc"`
	// WebAuthn tells whether security keys (Touch ID, Windows Hello, USB keys)
	// can be used as a second factor. It needs an HTTPS external URL with a
	// host name, not an IP address.
	WebAuthn bool `json:"webauthn"`
}

// MFADisable turns off the caller's TOTP; both factors are required.
type MFADisable struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

// WebAuthnResponse finishes a WebAuthn ceremony. Credential is the browser's
// PublicKeyCredential in its JSON form; Name labels a key being registered.
type WebAuthnResponse struct {
	Name       string          `json:"name,omitempty"`
	Credential json.RawMessage `json:"credential"`
}

// SecurityKey is a registered WebAuthn credential.
type SecurityKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// MFAStatus lists the caller's second factors (GET /api/v1/me/mfa).
type MFAStatus struct {
	TOTP         bool          `json:"totp"`
	SecurityKeys []SecurityKey `json:"securityKeys"`
}

// SecurityKeyRemove removes one of the caller's security keys; it needs the
// password.
type SecurityKeyRemove struct {
	Password string `json:"password"`
}

// Session is one of the caller's browser sessions.
type Session struct {
	ID         string    `json:"id"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	SourceIP   string    `json:"sourceIP"`
	UserAgent  string    `json:"userAgent"`
	Current    bool      `json:"current"`
}

type SessionList struct {
	Items []Session `json:"items"`
}

// PreviewGrant is a grant the previewed RolePermission would produce.
type PreviewGrant struct {
	User      string     `json:"user"`
	Cluster   string     `json:"cluster"`
	Source    string     `json:"source"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// RolePermissionPreview shows what a RolePermission would do if saved:
// matched clusters, who gets it, and the RBAC objects per cluster.
type RolePermissionPreview struct {
	MatchedClusters []string         `json:"matchedClusters"`
	Grants          []PreviewGrant   `json:"grants"`
	Objects         map[string][]any `json:"objects"`
}

// AuditEvent is an audit log entry.
type AuditEvent struct {
	ID          int64          `json:"id"`
	Time        time.Time      `json:"time"`
	Type        string         `json:"type"`
	Username    string         `json:"username"`
	Groups      []string       `json:"groups"`
	Cluster     string         `json:"cluster,omitempty"`
	Verb        string         `json:"verb,omitempty"`
	Resource    string         `json:"resource,omitempty"`
	Subresource string         `json:"subresource,omitempty"`
	Namespace   string         `json:"namespace,omitempty"`
	Name        string         `json:"name,omitempty"`
	StatusCode  int            `json:"statusCode"`
	LatencyMs   int64          `json:"latencyMs"`
	SourceIP    string         `json:"sourceIP,omitempty"`
	UserAgent   string         `json:"userAgent,omitempty"`
	RequestID   string         `json:"requestID,omitempty"`
	Details     map[string]any `json:"details"`
}

// AuditPage is a page of events, newest first; pass Next as ?cursor= for the next one.
type AuditPage struct {
	Items []AuditEvent `json:"items"`
	Next  string       `json:"next,omitempty"`
}

// OIDCSettings is the single sign-on configuration, without the client
// secret: SecretSet only says whether one is stored. Source is "helm" when the
// deployment sets it (read-only in the console), "console" when an admin did,
// and empty when single sign-on is off. RedirectURL is what to register at the
// identity provider.
type OIDCSettings struct {
	Enabled       bool     `json:"enabled"`
	Source        string   `json:"source,omitempty"`
	IssuerURL     string   `json:"issuerURL,omitempty"`
	ClientID      string   `json:"clientID,omitempty"`
	SecretSet     bool     `json:"secretSet"`
	GroupsClaim   string   `json:"groupsClaim,omitempty"`
	Scopes        []string `json:"scopes,omitempty"`
	AutoProvision bool     `json:"autoProvision"`
	RedirectURL   string   `json:"redirectURL,omitempty"`
}

// CertTTLRequest is the body of PUT /api/v1/settings/cert-ttl: a Go duration
// such as "8h" or "3m".
type CertTTLRequest struct {
	TTL string `json:"ttl"`
}

// OIDCConfigRequest is the body of PUT /api/v1/settings/oidc and of the test
// action. An empty ClientSecret keeps the stored one.
type OIDCConfigRequest struct {
	IssuerURL     string   `json:"issuerURL"`
	ClientID      string   `json:"clientID"`
	ClientSecret  string   `json:"clientSecret,omitempty"`
	GroupsClaim   string   `json:"groupsClaim,omitempty"`
	Scopes        []string `json:"scopes,omitempty"`
	AutoProvision bool     `json:"autoProvision"`
}

// OIDCTestResult is the answer of POST /api/v1/settings/oidc/test.
type OIDCTestResult struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorizationEndpoint"`
	TokenEndpoint         string   `json:"tokenEndpoint"`
	Warnings              []string `json:"warnings,omitempty"`
}

// Settings is the read-only manager configuration shown to admins. Durations
// use Go syntax ("8h0m0s").
type Settings struct {
	ExternalURL   string `json:"externalURL"`
	TunnelAddress string `json:"tunnelAddress"`
	CertTTL       string `json:"certTTL"`
	// CertTTLDefault is the deployment's value (--cert-ttl); CertTTL is the
	// one in effect, which an admin may have changed in the console.
	CertTTLDefault  string       `json:"certTTLDefault,omitempty"`
	CertTTLEditable bool         `json:"certTTLEditable"`
	SessionTTL      string       `json:"sessionTTL"`
	AuditRetention  string       `json:"auditRetention"`
	AuditFailClosed bool         `json:"auditFailClosed"`
	RequireAdminMFA bool         `json:"requireAdminMFA"`
	OIDC            OIDCSettings `json:"oidc"`
}

// AccessRequest is an AccessRequest as the console and CLI show it. State is
// "Pending" until the controller validates it, and "Expired" as soon as an
// approved request runs out, even before the controller records that.
// CanReview tells whether the caller may approve or deny it now; CanRevoke
// whether the caller may revoke it (or cancel it, when it is their own).
type AccessRequest struct {
	Name           string     `json:"name"`
	User           string     `json:"user"`
	RolePermission string     `json:"rolePermission"`
	Clusters       []string   `json:"clusters"`
	Duration       string     `json:"duration"`
	Reason         string     `json:"reason"`
	State          string     `json:"state"`
	Message        string     `json:"message,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	ReviewedBy     string     `json:"reviewedBy,omitempty"`
	ReviewComment  string     `json:"reviewComment,omitempty"`
	ReviewedAt     *time.Time `json:"reviewedAt,omitempty"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
	CanReview      bool       `json:"canReview"`
	CanRevoke      bool       `json:"canRevoke"`
}

type AccessRequestList struct {
	Items []AccessRequest `json:"items"`
}

// AccessRequestCreate asks for access to a RolePermission. Duration is a Go
// duration such as "30m" or "2h".
type AccessRequestCreate struct {
	RolePermission string `json:"rolePermission"`
	Duration       string `json:"duration"`
	Reason         string `json:"reason"`
}

// AccessRequestDecision carries the reviewer's comment (required to deny).
type AccessRequestDecision struct {
	Comment string `json:"comment,omitempty"`
}

// RequestablePermission is a RolePermission anyone may ask for. Approvers
// lists users by name and groups as "group:<name>".
type RequestablePermission struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Clusters    []string `json:"clusters"`
	Namespaces  []string `json:"namespaces"`
	MaxDuration string   `json:"maxDuration"`
	Approvers   []string `json:"approvers"`
}

type RequestablePermissionList struct {
	Items []RequestablePermission `json:"items"`
}

// BackupS3 is the S3 target of the automatic backups, without secrets.
type BackupS3 struct {
	Endpoint     string `json:"endpoint"`
	Region       string `json:"region"`
	Bucket       string `json:"bucket"`
	Prefix       string `json:"prefix"`
	UsePathStyle bool   `json:"usePathStyle"`
	AccessKeyID  string `json:"accessKeyId"`
}

// BackupResult is the outcome of one backup run.
type BackupResult struct {
	Time       time.Time `json:"time"`
	OK         bool      `json:"ok"`
	Trigger    string    `json:"trigger"` // "schedule" or "manual"
	Key        string    `json:"key,omitempty"`
	Size       int64     `json:"size,omitempty"`
	DurationMs int64     `json:"durationMs"`
	Pruned     int       `json:"pruned,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// BackupSettings is GET /api/v1/backup. Secrets are write-only: the response
// only tells whether they are set. ReadOnly is true when Helm values set the
// configuration; then PUT is refused.
type BackupSettings struct {
	ReadOnly   bool          `json:"readOnly"`
	Enabled    bool          `json:"enabled"`
	Schedule   string        `json:"schedule"` // five-field cron expression, UTC
	Retention  int           `json:"retention"`
	S3         BackupS3      `json:"s3"`
	SecretKey  bool          `json:"secretAccessKeySet"`
	Encrypted  bool          `json:"passphraseSet"`
	LastResult *BackupResult `json:"lastResult,omitempty"`
	Running    bool          `json:"running"`
}

// BackupUpdate is the body of PUT /api/v1/backup and POST /api/v1/backup/test.
// Empty secrets keep the stored ones; ClearPassphrase removes the passphrase.
type BackupUpdate struct {
	Enabled         bool     `json:"enabled"`
	Schedule        string   `json:"schedule"`
	Retention       int      `json:"retention"`
	S3              BackupS3 `json:"s3"`
	SecretAccessKey string   `json:"secretAccessKey,omitempty"`
	Passphrase      string   `json:"passphrase,omitempty"`
	ClearPassphrase bool     `json:"clearPassphrase,omitempty"`
}

// BackupObject is one archive in the bucket.
type BackupObject struct {
	Key       string    `json:"key"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
	Encrypted bool      `json:"encrypted"`
	Status    string    `json:"status"` // "complete"
}
