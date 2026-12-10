package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

var (
	ErrUnauthenticated = errors.New("authentication required")
	ErrUserNotFound    = errors.New("user not found")
	ErrUserDisabled    = errors.New("user is disabled")
)

// LoadUser reads a User. A disabled user is returned together with ErrUserDisabled.
func LoadUser(ctx context.Context, r client.Reader, name string) (*v1alpha1.User, error) {
	if name == "" {
		return nil, ErrUserNotFound
	}
	var u v1alpha1.User
	if err := r.Get(ctx, types.NamespacedName{Name: name}, &u); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("get user %q: %w", name, err)
	}
	if u.Spec.Disabled {
		return &u, ErrUserDisabled
	}
	return &u, nil
}

// ProviderOf returns how the user authenticates (local when unset).
func ProviderOf(u *v1alpha1.User) v1alpha1.AuthProvider {
	if u.Spec.AuthProvider == "" {
		return v1alpha1.AuthProviderLocal
	}
	return u.Spec.AuthProvider
}

func HasRole(u *v1alpha1.User, role v1alpha1.PlatformRole) bool {
	return slices.Contains(u.Spec.Roles, role)
}

// HasClusterAccess reports whether the user holds an unexpired effective
// permission on the cluster.
func HasClusterAccess(u *v1alpha1.User, cluster string, now time.Time) bool {
	for _, p := range u.Status.EffectivePermissions {
		if p.Cluster == cluster && (p.ExpiresAt == nil || p.ExpiresAt.After(now)) {
			return true
		}
	}
	return false
}

// AccessibleClusters lists the clusters the user can reach, sorted.
func AccessibleClusters(u *v1alpha1.User, now time.Time) []string {
	var out []string
	for _, p := range u.Status.EffectivePermissions {
		if p.ExpiresAt == nil || p.ExpiresAt.After(now) {
			out = append(out, p.Cluster)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// FindUserByEmail returns the User with that e-mail, or nil when none matches.
func FindUserByEmail(ctx context.Context, r client.Reader, email string) (*v1alpha1.User, error) {
	var users v1alpha1.UserList
	if err := r.List(ctx, &users); err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	for i := range users.Items {
		if strings.EqualFold(users.Items[i].Spec.Email, email) {
			return &users.Items[i], nil
		}
	}
	return nil, nil
}

// UserNameFromEmail derives a valid object name from an e-mail address.
func UserNameFromEmail(email string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(email) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	name := b.String()
	if len(name) > 63 {
		name = name[:63]
	}
	name = strings.Trim(name, "-")
	if name == "" {
		return "user"
	}
	return name
}
