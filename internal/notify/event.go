// Package notify tells approvers and requesters about access request events
// through channels (generic webhook, Slack, Microsoft Teams, Discord, e-mail)
// that admins configure in the console. Delivery is asynchronous and never
// blocks the request flow.
package notify

import (
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"time"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// EventType names something that happened to an access request.
type EventType string

const (
	EventCreated  EventType = "request.created"
	EventApproved EventType = "request.approved"
	EventDenied   EventType = "request.denied"
	EventRevoked  EventType = "request.revoked"
	EventExpired  EventType = "request.expired"
	// EventTest is only sent by the "Send test" button.
	EventTest EventType = "test"
)

// AllEvents are the events a channel can subscribe to.
var AllEvents = []EventType{EventCreated, EventApproved, EventDenied, EventRevoked, EventExpired}

func validEvent(e EventType) bool {
	for _, v := range AllEvents {
		if v == e {
			return true
		}
	}
	return false
}

// Event is what happened, in the shape of the generic webhook's JSON body.
type Event struct {
	ID      string    `json:"id"`
	Type    string    `json:"type"`
	Time    time.Time `json:"time"`
	Request Request   `json:"request"`
	// Actor is who approved, denied or revoked; empty for system events.
	Actor   string `json:"actor,omitempty"`
	Comment string `json:"comment,omitempty"`
	// Cancelled marks a pending request withdrawn by its requester.
	Cancelled bool `json:"cancelled,omitempty"`
	// URL opens the request in the console.
	URL string `json:"url,omitempty"`
}

// Request is the access request the event is about.
type Request struct {
	Name           string     `json:"name"`
	User           string     `json:"user"`
	RolePermission string     `json:"rolePermission"`
	Duration       string     `json:"duration"`
	Reason         string     `json:"reason,omitempty"`
	State          string     `json:"state,omitempty"`
	Message        string     `json:"message,omitempty"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
}

// newEvent builds the event of typ for ar. actor is who caused it ("" for the
// controller). The caller fills URL (the Notifier does it).
func newEvent(typ EventType, ar *v1alpha1.AccessRequest, actor string, now time.Time) Event {
	r := Request{
		Name: ar.Name, User: ar.Spec.User, RolePermission: ar.Spec.RolePermission,
		Duration: ar.Spec.Duration.Duration.String(), Reason: ar.Spec.Reason,
		State: string(ar.Status.State), Message: ar.Status.Message,
	}
	if ar.Status.ExpiresAt != nil {
		t := ar.Status.ExpiresAt.Time
		r.ExpiresAt = &t
	}
	e := Event{ID: randomID(8), Type: string(typ), Time: now, Request: r, Actor: actor, Comment: ar.Status.ReviewComment}
	e.Cancelled = typ == EventRevoked && actor != "" && actor == ar.Spec.User
	return e
}

func randomID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (e Event) withLink(base *url.URL) Event {
	if base != nil && e.Request.Name != "" {
		e.URL = base.JoinPath("access", e.Request.Name).String()
	}
	return e
}

// Title is a one-line summary used as subject, fallback text and card title.
func (e Event) Title() string {
	r := e.Request
	switch EventType(e.Type) {
	case EventCreated:
		return "Access request: " + r.User + " asks for " + r.RolePermission
	case EventApproved:
		return "Access approved: " + r.RolePermission + " for " + r.User
	case EventDenied:
		return "Access denied: " + r.RolePermission + " for " + r.User
	case EventRevoked:
		if e.Cancelled {
			return "Access request cancelled: " + r.RolePermission + " by " + r.User
		}
		return "Access revoked: " + r.RolePermission + " for " + r.User
	case EventExpired:
		return "Access expired: " + r.RolePermission + " for " + r.User
	default:
		return "k12r test notification"
	}
}

// fields are the label/value pairs shown under the title, skipping empty ones.
func (e Event) fields() [][2]string {
	r := e.Request
	var out [][2]string
	add := func(k, v string) {
		if v != "" {
			out = append(out, [2]string{k, v})
		}
	}
	add("Requester", r.User)
	add("Permission", r.RolePermission)
	add("Duration", r.Duration)
	add("Reason", r.Reason)
	add("Decided by", e.Actor)
	add("Comment", e.Comment)
	add("Detail", r.Message)
	if r.ExpiresAt != nil {
		add("Expires", r.ExpiresAt.UTC().Format(time.RFC3339))
	}
	return out
}
