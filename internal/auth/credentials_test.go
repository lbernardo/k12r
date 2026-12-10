package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/auth"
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

func TestCredentialsTOTP(t *testing.T) {
	ctx := context.Background()
	alice := &v1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: "alice", UID: "uid-alice"},
		Spec:       v1alpha1.UserSpec{Email: "alice@acme.com"},
	}
	c := newClient(t, alice)
	creds := &auth.Credentials{Client: c, Namespace: ns}
	if err := creds.SetPassword(ctx, alice, "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if has, err := creds.HasTOTP(ctx, "alice"); err != nil || has {
		t.Fatalf("HasTOTP before enrollment = %v, %v", has, err)
	}

	secret, err := auth.NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	code, _ := auth.TOTPCode(secret, now)
	step, ok := auth.MatchTOTP(secret, code, now)
	if !ok {
		t.Fatal("fresh code must match")
	}
	if err := creds.EnableTOTP(ctx, alice, secret, step); err != nil {
		t.Fatal(err)
	}
	var got v1alpha1.User
	if err := c.Get(ctx, types.NamespacedName{Name: "alice"}, &got); err != nil || !got.Status.MFAEnabled {
		t.Fatalf("status.mfaEnabled = %v, %v", got.Status.MFAEnabled, err)
	}
	if has, _ := creds.HasTOTP(ctx, "alice"); !has {
		t.Fatal("HasTOTP after enrollment = false")
	}

	if err := creds.VerifyTOTP(ctx, "alice", code, now); !errors.Is(err, auth.ErrInvalidTOTP) {
		t.Fatalf("the enrollment code must not be reusable: %v", err)
	}
	next := now.Add(30 * time.Second)
	code2, _ := auth.TOTPCode(secret, next)
	if err := creds.VerifyTOTP(ctx, "alice", code2, next); err != nil {
		t.Fatalf("next code: %v", err)
	}
	if err := creds.VerifyTOTP(ctx, "alice", code2, next); !errors.Is(err, auth.ErrInvalidTOTP) {
		t.Fatalf("replayed code: %v", err)
	}
	if err := creds.Verify(ctx, "alice", "correct horse battery"); err != nil {
		t.Fatalf("the password must survive TOTP changes: %v", err)
	}

	if err := creds.DisableTOTP(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if has, _ := creds.HasTOTP(ctx, "alice"); has {
		t.Fatal("HasTOTP after DisableTOTP = true")
	}
	_ = c.Get(ctx, types.NamespacedName{Name: "alice"}, &got)
	if got.Status.MFAEnabled {
		t.Fatal("status.mfaEnabled still true")
	}
	if err := creds.Verify(ctx, "alice", "correct horse battery"); err != nil {
		t.Fatalf("password lost on DisableTOTP: %v", err)
	}
	if err := creds.VerifyTOTP(ctx, "bob", "123456", now); !errors.Is(err, auth.ErrInvalidTOTP) {
		t.Fatalf("user without secret: %v", err)
	}
}
