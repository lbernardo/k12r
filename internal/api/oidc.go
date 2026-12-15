package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/oauth2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

const (
	oidcFlowCookie = "k12r_oidc"
	oidcFlowTTL    = 10 * time.Minute
	purposeOIDC    = "oidc"
)

// oidcFlow is kept in an encrypted cookie between /start and /callback.
type oidcFlow struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"x"`
}

func (s *Server) setFlowCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: oidcFlowCookie, Value: value, Path: "/auth/oidc", MaxAge: maxAge,
		HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	if s.oidc() == nil {
		http.NotFound(w, r)
		return
	}
	state, err1 := auth.NewToken()
	nonce, err2 := auth.NewToken()
	if err := errors.Join(err1, err2); err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}
	f := oidcFlow{
		State: state, Nonce: nonce, Verifier: oauth2.GenerateVerifier(),
		Next: safeNext(r.URL.Query().Get("next")),
	}
	sealed, err := s.seal(purposeOIDC, f, oidcFlowTTL)
	if err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}
	s.setFlowCookie(w, sealed, int(oidcFlowTTL.Seconds()))
	http.Redirect(w, r, s.oidc().AuthCodeURL(f.State, f.Nonce, f.Verifier), http.StatusFound)
}

// loginError sends the browser back to the console's sign-in page, which
// explains the error code: sso_expired, sso_denied or sso_failed.
func loginError(w http.ResponseWriter, r *http.Request, next, code string) {
	q := url.Values{"error": {code}}
	if next != "" && next != "/" {
		q.Set("next", next)
	}
	http.Redirect(w, r, "/login?"+q.Encode(), http.StatusSeeOther)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidc() == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	c, err := r.Cookie(oidcFlowCookie)
	if err != nil {
		loginError(w, r, "", "sso_expired")
		return
	}
	var f oidcFlow
	if err := s.unseal(purposeOIDC, c.Value, &f); err != nil || q.Get("state") != f.State {
		loginError(w, r, "", "sso_expired")
		return
	}
	s.setFlowCookie(w, "", -1)

	fail := func(status int, username, reason string) {
		s.record(r, audit.TypeLoginFailed, username, status, map[string]any{detailMethod: "oidc", "reason": reason})
		code := "sso_failed"
		if status == http.StatusForbidden {
			code = "sso_denied"
		}
		loginError(w, r, f.Next, code)
	}
	if e := q.Get("error"); e != "" {
		fail(http.StatusUnauthorized, "", "identity provider error: "+e)
		return
	}
	client := s.oidc()
	if client == nil {
		fail(http.StatusUnauthorized, "", "single sign-on was turned off")
		return
	}
	claims, err := client.Exchange(r.Context(), q.Get("code"), f.Verifier, f.Nonce)
	if err != nil {
		fail(http.StatusUnauthorized, "", err.Error())
		return
	}
	user, err := s.oidcUser(r.Context(), client, claims)
	if err != nil {
		fail(http.StatusForbidden, claims.Email, err.Error())
		return
	}
	if err := s.startSession(w, r, user, "oidc", claims.Groups); err != nil {
		s.cfg.Log.Error(err, "Failed to start session", "user", user.Name)
		loginError(w, r, f.Next, "sso_failed")
		return
	}
	http.Redirect(w, r, f.Next, http.StatusSeeOther)
}

// oidcUser finds the User for the claims, provisioning it when allowed. Local
// accounts can never be taken over through OIDC.
func (s *Server) oidcUser(ctx context.Context, client *auth.OIDC, claims auth.Claims) (*v1alpha1.User, error) {
	u, err := auth.FindUserByEmail(ctx, s.cfg.Client, claims.Email)
	if err != nil {
		return nil, err
	}
	if u == nil {
		if !client.AutoProvision() {
			return nil, errors.New("user is not provisioned")
		}
		u = &v1alpha1.User{
			ObjectMeta: metav1.ObjectMeta{Name: auth.UserNameFromEmail(claims.Email)},
			Spec: v1alpha1.UserSpec{
				Email: claims.Email, DisplayName: claims.Name, AuthProvider: v1alpha1.AuthProviderOIDC,
			},
		}
		if err := s.cfg.Client.Create(ctx, u); err != nil {
			return nil, fmt.Errorf("provision user: %w", err)
		}
		return u, nil
	}
	if auth.ProviderOf(u) != v1alpha1.AuthProviderOIDC {
		return nil, errors.New("e-mail belongs to a local account")
	}
	if u.Spec.Disabled {
		return nil, auth.ErrUserDisabled
	}
	return u, nil
}
