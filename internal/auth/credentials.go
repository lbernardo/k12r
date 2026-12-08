package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	v1alpha1 "github.com/k12r/k12r/api/v1alpha1"
)

// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=k12r.io,resources=users,verbs=get;list;watch;create
// +kubebuilder:rbac:groups=k12r.io,resources=users/status,verbs=get;update;patch

const (
	UserLabel   = "k12r.io/user"
	passwordKey = "password"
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
	hash, err := HashPassword(password)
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
