package auth_test

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/k12r/k12r/api/v1alpha1"
	"github.com/k12r/k12r/internal/auth"
)

func TestCredentials(t *testing.T) {
	alice := &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", UID: "uid-alice"}, Spec: v1alpha1.UserSpec{Email: "alice@acme.com"}}
	c := newClient(t, alice)
	creds := &auth.Credentials{Client: c, Namespace: ns}
	ctx := context.Background()

	if err := creds.SetPassword(ctx, alice, "short"); !errors.Is(err, auth.ErrWeakPassword) {
		t.Fatalf("short password: got %v, want ErrWeakPassword", err)
	}
	if err := creds.Verify(ctx, "alice", "whatever-password"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("no secret yet: got %v", err)
	}
	if err := creds.SetPassword(ctx, alice, "correct horse battery"); err != nil {
		t.Fatal(err)
	}

	var s corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: "user-alice"}, &s); err != nil {
		t.Fatal(err)
	}
	if s.Labels[auth.UserLabel] != "alice" || len(s.OwnerReferences) != 1 || s.OwnerReferences[0].Name != "alice" {
		t.Fatalf("secret metadata: labels=%v owners=%v", s.Labels, s.OwnerReferences)
	}
	if string(s.Data["password"]) == "correct horse battery" {
		t.Fatal("password stored in clear text")
	}

	if err := creds.Verify(ctx, "alice", "correct horse battery"); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	if err := creds.Verify(ctx, "alice", "wrong horse battery"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("wrong password: got %v", err)
	}

	if err := creds.SetPassword(ctx, alice, "another long password"); err != nil {
		t.Fatal(err)
	}
	if err := creds.Verify(ctx, "alice", "another long password"); err != nil {
		t.Fatalf("updated password rejected: %v", err)
	}
}
