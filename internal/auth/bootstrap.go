package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

const (
	InitialAdminSecret = "k12r-initial-admin"
	InitialAdminName   = "admin"
)

// EnsureInitialAdmin creates the "admin" User with a random password, stored in
// the k12r-initial-admin Secret, when no admin exists yet. It runs at most once:
// once the Secret exists (or any admin exists) it does nothing.
func EnsureInitialAdmin(ctx context.Context, c client.Client, creds *Credentials, namespace string) (bool, error) {
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: InitialAdminSecret}, &corev1.Secret{})
	if err == nil {
		return false, nil
	}
	if !apierrors.IsNotFound(err) {
		return false, fmt.Errorf("get initial admin secret: %w", err)
	}
	var users v1alpha1.UserList
	if err := c.List(ctx, &users); err != nil {
		return false, fmt.Errorf("list users: %w", err)
	}
	for i := range users.Items {
		if HasRole(&users.Items[i], v1alpha1.RoleAdmin) {
			return false, nil
		}
	}

	password, err := generatePassword()
	if err != nil {
		return false, err
	}

	admin := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: InitialAdminName},
		Spec: v1alpha1.UserSpec{
			Email:        "admin@k12r.local",
			DisplayName:  "Administrator",
			AuthProvider: v1alpha1.AuthProviderLocal,
			Roles:        []v1alpha1.PlatformRole{v1alpha1.RoleAdmin},
		},
	}
	if err := c.Create(ctx, admin); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return false, nil // a non-admin "admin" user exists: leave it alone
		}
		return false, fmt.Errorf("create initial admin: %w", err)
	}
	if err := creds.SetPassword(ctx, admin, password); err != nil {
		return false, err
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: InitialAdminSecret, Namespace: namespace},
		Data:       map[string][]byte{"username": []byte(InitialAdminName), "password": []byte(password)},
	}
	if err := c.Create(ctx, secret); err != nil {
		return false, fmt.Errorf("create initial admin secret: %w", err)
	}
	return true, nil
}

// generatePassword returns 24 random characters that meet the password policy.
func generatePassword() (string, error) {
	for range 20 {
		raw := make([]byte, 18)
		if _, err := rand.Read(raw); err != nil {
			return "", err
		}
		password := base64.RawURLEncoding.EncodeToString(raw)
		if CheckPassword(password, InitialAdminName) == nil {
			return password, nil
		}
	}
	return "", errors.New("could not generate a password that meets the policy")
}
