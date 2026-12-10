package auth

import (
	"errors"
	"net/http"

	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

const SessionCookie = "k12r_session"

// Method is how a request was authenticated.
type Method string

const (
	MethodCertificate Method = "certificate"
	MethodSession     Method = "session"
)

// Identity is the authenticated caller of a request.
type Identity struct {
	User         *v1alpha1.User
	Method       Method
	SessionToken string // set for MethodSession
}

// Authenticator resolves a request to a User, from a verified k12r client
// certificate or from the session cookie.
type Authenticator struct {
	Reader   client.Reader
	Sessions SessionStore
}

func (a *Authenticator) Authenticate(r *http.Request) (*Identity, error) {
	ctx := r.Context()
	if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 && len(r.TLS.VerifiedChains[0]) > 0 {
		u, err := LoadUser(ctx, a.Reader, r.TLS.VerifiedChains[0][0].Subject.CommonName)
		if err != nil {
			return nil, err
		}
		return &Identity{User: u, Method: MethodCertificate}, nil
	}
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return nil, ErrUnauthenticated
	}
	s, err := a.Sessions.Lookup(ctx, c.Value)
	if errors.Is(err, ErrSessionNotFound) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	u, err := LoadUser(ctx, a.Reader, s.Username)
	if err != nil {
		return nil, err
	}
	return &Identity{User: u, Method: MethodSession, SessionToken: c.Value}, nil
}
