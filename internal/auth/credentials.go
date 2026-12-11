package auth

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=k12r.io,resources=users,verbs=get;list;watch;create
// +kubebuilder:rbac:groups=k12r.io,resources=users/status,verbs=get;update;patch

const (
	UserLabel       = "k12r.io/user"
	passwordKey     = "password"
	totpKey         = "totp"
	totpLastStepKey = "totp-last-step"
)

var ErrInvalidCredentials = errors.New("invalid username or password")

// dummyHash keeps Verify's timing constant for users without a password.
var dummyHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("k12r-dummy-password"), bcryptCost)
	return h
})

// CredentialSecretName is the Secret holding a local user's password hash.
func CredentialSecretName(username string) string { return "user-" + username }

// Credentials stores local passwords as bcrypt hashes in Secrets.
type Credentials struct {
	Client    client.Client
	Namespace string
}

// SetPassword hashes and stores a password; the Secret is owned by the User so
// it is garbage-collected with it.
func (c *Credentials) SetPassword(ctx context.Context, user *v1alpha1.User, password string) error {
	hash, err := HashPassword(password, user.Name, emailLocalPart(user.Spec.Email))
	if err != nil {
		return err
	}
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName(user.Name), Namespace: c.Namespace}}
	_, err = controllerutil.CreateOrUpdate(ctx, c.Client, s, func() error {
		if s.Labels == nil {
			s.Labels = map[string]string{}
		}
		s.Labels[UserLabel] = user.Name
		if s.Data == nil {
			s.Data = map[string][]byte{}
		}
		s.Data[passwordKey] = hash
		return controllerutil.SetOwnerReference(user, s, c.Client.Scheme())
	})
	if err != nil {
		return fmt.Errorf("store password of %s: %w", user.Name, err)
	}
	return nil
}

// Verify checks a password. It returns ErrInvalidCredentials when the user has
// no password or it does not match.
func (c *Credentials) Verify(ctx context.Context, username, password string) error {
	var s corev1.Secret
	err := c.Client.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: CredentialSecretName(username)}, &s)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("read credentials: %w", err)
	}
	hash := s.Data[passwordKey]
	found := err == nil && len(hash) > 0
	if !found {
		hash = dummyHash()
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || !found {
		return ErrInvalidCredentials
	}
	return nil
}

func (c *Credentials) secret(ctx context.Context, username string) (*corev1.Secret, error) {
	var s corev1.Secret
	err := c.Client.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: CredentialSecretName(username)}, &s)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read credentials: %w", err)
	}
	return &s, nil
}

// HasTOTP reports whether the user has a confirmed TOTP secret.
func (c *Credentials) HasTOTP(ctx context.Context, username string) (bool, error) {
	s, err := c.secret(ctx, username)
	if err != nil || s == nil {
		return false, err
	}
	return len(s.Data[totpKey]) > 0, nil
}

// EnableTOTP stores a confirmed TOTP secret; step is the step of the code that
// confirmed it, so that code cannot be used again.
func (c *Credentials) EnableTOTP(ctx context.Context, user *v1alpha1.User, secret string, step int64) error {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName(user.Name), Namespace: c.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, c.Client, s, func() error {
		if s.Labels == nil {
			s.Labels = map[string]string{}
		}
		s.Labels[UserLabel] = user.Name
		if s.Data == nil {
			s.Data = map[string][]byte{}
		}
		s.Data[totpKey] = []byte(secret)
		s.Data[totpLastStepKey] = []byte(strconv.FormatInt(step, 10))
		return controllerutil.SetOwnerReference(user, s, c.Client.Scheme())
	})
	if err != nil {
		return fmt.Errorf("store TOTP secret of %s: %w", user.Name, err)
	}
	return c.setMFAStatus(ctx, user, true)
}

// VerifyTOTP checks a code and consumes its time step. Concurrent uses of the
// same code race on the Secret's resourceVersion: only one wins.
func (c *Credentials) VerifyTOTP(ctx context.Context, username, code string, now time.Time) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		s, err := c.secret(ctx, username)
		if err != nil {
			return err
		}
		if s == nil || len(s.Data[totpKey]) == 0 {
			return ErrInvalidTOTP
		}
		step, ok := MatchTOTP(string(s.Data[totpKey]), code, now)
		last, _ := strconv.ParseInt(string(s.Data[totpLastStepKey]), 10, 64)
		if !ok || step <= last {
			return ErrInvalidTOTP
		}
		s.Data[totpLastStepKey] = []byte(strconv.FormatInt(step, 10))
		return c.Client.Update(ctx, s)
	})
}

// DisableTOTP removes the user's TOTP secret.
func (c *Credentials) DisableTOTP(ctx context.Context, user *v1alpha1.User) error {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		s, err := c.secret(ctx, user.Name)
		if err != nil || s == nil {
			return err
		}
		if _, ok := s.Data[totpKey]; !ok {
			return nil
		}
		delete(s.Data, totpKey)
		delete(s.Data, totpLastStepKey)
		return c.Client.Update(ctx, s)
	})
	if err != nil {
		return fmt.Errorf("remove TOTP secret of %s: %w", user.Name, err)
	}
	return c.refreshMFAStatus(ctx, user)
}

func (c *Credentials) setMFAStatus(ctx context.Context, user *v1alpha1.User, enabled bool) error {
	orig := user.DeepCopy()
	user.Status.MFAEnabled = enabled
	if err := c.Client.Status().Patch(ctx, user, client.MergeFrom(orig)); err != nil {
		return fmt.Errorf("update mfaEnabled of %s: %w", user.Name, err)
	}
	return nil
}

func emailLocalPart(email string) string {
	local, _, _ := strings.Cut(email, "@")
	return local
}
