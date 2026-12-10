package fleet

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/controller"
)

// SecretAuthenticator checks an agent token against its Cluster's token Secret.
type SecretAuthenticator struct {
	Reader    client.Reader
	Namespace string
}

func (a SecretAuthenticator) Authenticate(ctx context.Context, cluster, token string) error {
	var c v1alpha1.Cluster
	if err := a.Reader.Get(ctx, types.NamespacedName{Name: cluster}, &c); err != nil {
		return fmt.Errorf("get cluster %q: %w", cluster, err)
	}
	var s corev1.Secret
	key := types.NamespacedName{Namespace: a.Namespace, Name: controller.AgentTokenSecretName(&c)}
	if err := a.Reader.Get(ctx, key, &s); err != nil {
		return fmt.Errorf("get agent token secret: %w", err)
	}
	want := s.Data["token"]
	if len(want) == 0 || subtle.ConstantTimeCompare(want, []byte(token)) != 1 {
		return errors.New("invalid agent token")
	}
	return nil
}
