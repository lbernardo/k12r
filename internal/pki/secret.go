package pki

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// CASecretName is the Secret (type kubernetes.io/tls) holding the k12r CA.
const CASecretName = "k12r-ca"

// EnsureCA loads the CA from its Secret, creating it on first boot.
func EnsureCA(ctx context.Context, c client.Client, namespace string, now time.Time) (*CA, error) {
	var s corev1.Secret
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: CASecretName}, &s)
	switch {
	case err == nil:
		return ParseCA(s.Data[corev1.TLSCertKey], s.Data[corev1.TLSPrivateKeyKey])
	case !apierrors.IsNotFound(err):
		return nil, fmt.Errorf("get CA secret: %w", err)
	}

	ca, err := NewCA(now)
	if err != nil {
		return nil, err
	}
	s = corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: CASecretName, Namespace: namespace},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{corev1.TLSCertKey: ca.CertPEM, corev1.TLSPrivateKeyKey: ca.KeyPEM},
	}
	if err := c.Create(ctx, &s); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return EnsureCA(ctx, c, namespace, now) // another replica created it first
		}
		return nil, fmt.Errorf("create CA secret: %w", err)
	}
	return ca, nil
}
