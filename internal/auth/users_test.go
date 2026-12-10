package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
)

func userWithPerms(perms ...v1alpha1.EffectivePermission) *v1alpha1.User {
	return &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "alice"},
		Spec:       v1alpha1.UserSpec{Email: "Alice@Acme.com"},
		Status:     v1alpha1.UserStatus{EffectivePermissions: perms},
	}
}

func TestClusterAccess(t *testing.T) {
	past := metav1.NewTime(now.Add(-time.Minute))
	future := metav1.NewTime(now.Add(time.Hour))
	u := userWithPerms(
		v1alpha1.EffectivePermission{Cluster: "dev", RolePermission: "a", Source: "direct"},
		v1alpha1.EffectivePermission{Cluster: "dev", RolePermission: "b", Source: "group:devs"},
		v1alpha1.EffectivePermission{Cluster: "prod", RolePermission: "c", Source: "request:x", ExpiresAt: &future},
		v1alpha1.EffectivePermission{Cluster: "stage", RolePermission: "d", Source: "request:y", ExpiresAt: &past},
	)
	for cluster, want := range map[string]bool{"dev": true, "prod": true, "stage": false, "other": false} {
		if got := auth.HasClusterAccess(u, cluster, now); got != want {
			t.Errorf("HasClusterAccess(%s) = %v, want %v", cluster, got, want)
		}
	}
	if diff := cmp.Diff([]string{"dev", "prod"}, auth.AccessibleClusters(u, now)); diff != "" {
		t.Fatalf("AccessibleClusters (-want +got):\n%s", diff)
	}
}

func TestLoadUser(t *testing.T) {
	c := newClient(t,
		&v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "alice"}, Spec: v1alpha1.UserSpec{Email: "alice@acme.com"}},
		&v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "carol"}, Spec: v1alpha1.UserSpec{Email: "carol@acme.com", Disabled: true}},
	)
	ctx := context.Background()
	if u, err := auth.LoadUser(ctx, c, "alice"); err != nil || u.Name != "alice" {
		t.Fatalf("alice: %v %v", u, err)
	}
	if _, err := auth.LoadUser(ctx, c, "ghost"); !errors.Is(err, auth.ErrUserNotFound) {
		t.Fatalf("ghost: %v", err)
	}
	if _, err := auth.LoadUser(ctx, c, ""); !errors.Is(err, auth.ErrUserNotFound) {
		t.Fatalf("empty name: %v", err)
	}
	if u, err := auth.LoadUser(ctx, c, "carol"); !errors.Is(err, auth.ErrUserDisabled) || u == nil {
		t.Fatalf("carol: %v %v", u, err)
	}

	found, err := auth.FindUserByEmail(ctx, c, "ALICE@acme.com")
	if err != nil || found == nil || found.Name != "alice" {
		t.Fatalf("FindUserByEmail = %v, %v", found, err)
	}
	if none, err := auth.FindUserByEmail(ctx, c, "nobody@acme.com"); err != nil || none != nil {
		t.Fatalf("unknown email = %v, %v", none, err)
	}
}

func TestUserNameFromEmail(t *testing.T) {
	for in, want := range map[string]string{
		"alice@acme.com":        "alice-acme-com",
		"Bob.Smith+k8s@Acme.io": "bob-smith-k8s-acme-io",
		"--weird__@@x--":        "weird-x",
		"@":                     "user",
	} {
		if got := auth.UserNameFromEmail(in); got != want {
			t.Errorf("UserNameFromEmail(%q) = %q, want %q", in, got, want)
		}
	}
	long := auth.UserNameFromEmail("a123456789a123456789a123456789a123456789a123456789a123456789a123456789@x.io")
	if len(long) > 63 || long[len(long)-1] == '-' {
		t.Errorf("long name %q is not a valid DNS label", long)
	}
}
