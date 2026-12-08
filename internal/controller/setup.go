// Package controller contains the k12r reconcilers.
package controller

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Options configures the reconcilers.
type Options struct {
	// Namespace holds the platform's Secrets (agent tokens, credentials, CA).
	Namespace string
}

// CacheOptions restricts the Secret informer to the platform namespace.
func CacheOptions(namespace string) cache.Options {
	return cache.Options{ByObject: map[client.Object]cache.ByObject{
		&corev1.Secret{}: {Namespaces: map[string]cache.Config{namespace: {}}},
	}}
}

// Setup registers every k12r reconciler with the manager.
func Setup(mgr ctrl.Manager, o Options) error {
	if err := (&ClusterReconciler{Client: mgr.GetClient(), Scheme: mgr.GetScheme(), Namespace: o.Namespace}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup cluster controller: %w", err)
	}
	return nil
}
