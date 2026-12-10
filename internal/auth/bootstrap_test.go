package auth_test

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
)

func TestEnsureInitialAdmin(t *testing.T) {
	c := newClient(t)
	creds := &auth.Credentials{Client: c, Namespace: ns}
	ctx := context.Background()

	created, err := auth.EnsureInitialAdmin(ctx, c, creds, ns)
	if err != nil || !created {
		t.Fatalf("first boot: created=%v err=%v", created, err)
	}
	var admin v1alpha1.User
	if err := c.Get(ctx, types.NamespacedName{Name: auth.InitialAdminName}, &admin); err != nil {
		t.Fatal(err)
	}
	if !auth.HasRole(&admin, v1alpha1.RoleAdmin) {
		t.Fatalf("admin roles = %v", admin.Spec.Roles)
	}
	var s corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: auth.InitialAdminSecret}, &s); err != nil {
		t.Fatal(err)
	}
	if err := creds.Verify(ctx, "admin", string(s.Data["password"])); err != nil {
		t.Fatalf("initial password does not verify: %v", err)
	}

	created, err = auth.EnsureInitialAdmin(ctx, c, creds, ns)
	if err != nil || created {
		t.Fatalf("second boot must be a no-op: created=%v err=%v", created, err)
	}
}

func TestEnsureInitialAdminSkipsWhenAnAdminExists(t *testing.T) {
	c := newClient(t, &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "root"},
		Spec:       v1alpha1.UserSpec{Email: "root@acme.com", Roles: []v1alpha1.PlatformRole{v1alpha1.RoleAdmin}},
	})
	created, err := auth.EnsureInitialAdmin(context.Background(), c, &auth.Credentials{Client: c, Namespace: ns}, ns)
	if err != nil || created {
		t.Fatalf("created=%v err=%v", created, err)
	}
}
