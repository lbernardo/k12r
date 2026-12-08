package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/k12r/k12r/api/v1alpha1"
	"github.com/k12r/k12r/internal/audit"
	"github.com/k12r/k12r/internal/auth"
)

const (
	oidcFlowCookie = "k12r_oidc"
	oidcFlowTTL    = 10 * time.Minute
)

// oidcFlow is kept in a signed cookie between /start and /callback.
type oidcFlow struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"x"`
	Expires  int64  `json:"e"`
}

func (s *Server) sign(payload string) string {
	mac := hmac.New(sha256.New, s.flowKey)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) sealFlow(f oidcFlow) (string, error) {
	raw, err := json.Marshal(f)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + s.sign(payload), nil
}

func (s *Server) openFlow(value string) (oidcFlow, error) {
	payload, sig, ok := strings.Cut(value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.sign(payload))) {
		return oidcFlow{}, errors.New("invalid sign-in state")
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return oidcFlow{}, err
	}
	var f oidcFlow
	if err := json.Unmarshal(raw, &f); err != nil {
		return oidcFlow{}, err
	}
	if s.cfg.Now().Unix() > f.Expires {
		return oidcFlow{}, errors.New("sign-in state expired")
	}
	return f, nil
}

func (s *Server) setFlowCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: oidcFlowCookie, Value: value, Path: "/auth/oidc", MaxAge: maxAge,
		HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	if s.cfg.OIDC == nil {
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
		Next: safeNext(r.URL.Query().Get("next")), Expires: s.cfg.Now().Add(oidcFlowTTL).Unix(),
	}
	sealed, err := s.sealFlow(f)
	if err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}
	s.setFlowCookie(w, sealed, int(oidcFlowTTL.Seconds()))
	http.Redirect(w, r, s.cfg.OIDC.AuthCodeURL(f.State, f.Nonce, f.Verifier), http.StatusFound)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if s.cfg.OIDC == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	c, err := r.Cookie(oidcFlowCookie)
	if err != nil {
		s.renderLogin(w, http.StatusBadRequest, "/", "Your sign-in session expired, try again.")
		return
	}
	f, err := s.openFlow(c.Value)
	if err != nil || q.Get("state") != f.State {
		s.renderLogin(w, http.StatusBadRequest, "/", "Your sign-in session expired, try again.")
		return
	}
	s.setFlowCookie(w, "", -1)

	fail := func(status int, username, reason string) {
		s.record(r, audit.TypeLoginFailed, username, status, map[string]any{"method": "oidc", "reason": reason})
		s.renderLogin(w, status, f.Next, "Single sign-on failed: your account is not allowed to sign in.")
	}
	if e := q.Get("error"); e != "" {
		fail(http.StatusUnauthorized, "", "identity provider error: "+e)
		return
	}
	claims, err := s.cfg.OIDC.Exchange(r.Context(), q.Get("code"), f.Verifier, f.Nonce)
	if err != nil {
		fail(http.StatusUnauthorized, "", err.Error())
		return
	}
	user, err := s.oidcUser(r.Context(), claims)
	if err != nil {
		fail(http.StatusForbidden, claims.Email, err.Error())
		return
	}
	if err := s.startSession(w, r, user, "oidc", claims.Groups); err != nil {
		s.cfg.Log.Error(err, "Failed to start session", "user", user.Name)
		s.renderLogin(w, http.StatusInternalServerError, f.Next, "Sign-in failed, try again.")
		return
	}
	http.Redirect(w, r, f.Next, http.StatusSeeOther)
}

// oidcUser finds the User for the claims, provisioning it when allowed. Local
// accounts can never be taken over through OIDC.
func (s *Server) oidcUser(ctx context.Context, claims auth.Claims) (*v1alpha1.User, error) {
	u, err := auth.FindUserByEmail(ctx, s.cfg.Client, claims.Email)
	if err != nil {
		return nil, err
	}
	if u == nil {
		if !s.cfg.OIDC.AutoProvision() {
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
