// Package audit records who did what, where and when: kube requests through the
// proxy and platform events such as logins and certificate issuance.
package audit

import (
	"net"
	"net/http"
	"time"
)

const (
	TypeKubeRequest       = "kube.request"
	TypeKubeWatchOpen     = "kube.watch.open"
	TypeKubeWatchClose    = "kube.watch.close"
	TypeKubeSessionStart  = "kube.session.start"
	TypeKubeSessionEnd    = "kube.session.end"
	TypeLogin             = "auth.login"
	TypeLoginFailed       = "auth.login_failed"
	TypeLogout            = "auth.logout"
	TypeCertificateIssued = "auth.certificate_issued"
	TypePasswordChanged   = "auth.password_changed"
	TypeMFAEnabled        = "auth.mfa_enabled"
	TypeMFADisabled       = "auth.mfa_disabled"
	TypeSessionsRevoked   = "auth.sessions_revoked"
	TypeCRDCreate         = "crd.create"
	TypeCRDUpdate         = "crd.update"
	TypeCRDDelete         = "crd.delete"
	TypeAgentTokenViewed  = "cluster.agent_token_viewed"
	TypeConfigOIDCUpdated = "config.oidc_updated"
	TypeConfigCertTTL     = "config.cert_ttl_updated"

	TypeBackupCompleted  = "backup.completed"
	TypeBackupFailed     = "backup.failed"
	TypeBackupConfigured = "backup.configured"

	TypeAccessRequestCreate  = "accessrequest.create"
	TypeAccessRequestApprove = "accessrequest.approve"
	TypeAccessRequestDeny    = "accessrequest.deny"
	TypeAccessRequestRevoke  = "accessrequest.revoke"
)

// Event is one audit record (table audit_events).
type Event struct {
	Time        time.Time
	Type        string
	Username    string
	Groups      []string
	Cluster     string
	Verb        string
	Resource    string
	Subresource string
	Namespace   string
	Name        string
	StatusCode  int
	Latency     time.Duration
	SourceIP    string
	UserAgent   string
	RequestID   string
	Details     map[string]any
}

// Recorder accepts audit events.
type Recorder interface {
	Record(Event)
}

// SourceIP returns the client address of a request, without the port.
func SourceIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
