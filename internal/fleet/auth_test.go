package fleet

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func TestSecretAuthenticator(t *testing.T) {
	c := newFakeClient(t,
		&v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "dev"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "dev-agent-token", Namespace: "k12r-system"}, Data: map[string][]byte{"token": []byte("s3cret")}},
	)
	auth := SecretAuthenticator{Reader: c, Namespace: "k12r-system"}
	ctx := context.Background()

	if err := auth.Authenticate(ctx, "dev", "s3cret"); err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
	if err := auth.Authenticate(ctx, "dev", "nope"); err == nil {
		t.Fatal("invalid token accepted")
	}
	if err := auth.Authenticate(ctx, "ghost", "s3cret"); err == nil {
		t.Fatal("unknown cluster accepted")
	}
}
