// Package controller contains the k12r reconcilers.
package controller

import (
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Options configures the reconcilers.
type Options struct {
	// Namespace holds the platform's Secrets (agent tokens, credentials, CA).
	Namespace string
	// Now returns the current time; defaults to time.Now.
	Now func() time.Time
	// MissingReferenceGrace overrides DefaultMissingReferenceGrace when > 0.
	MissingReferenceGrace time.Duration
	// Publisher receives the desired RBAC state of each target cluster.
	Publisher RBACPublisher
	// Notifier receives access request events; optional.
	Notifier RequestNotifier
}

// CacheOptions restricts the Secret informer to the platform namespace.
func CacheOptions(namespace string) cache.Options {
	return cache.Options{ByObject: map[client.Object]cache.ByObject{
		&corev1.Secret{}: {Namespaces: map[string]cache.Config{namespace: {}}},
	}}
}

// Setup registers every k12r reconciler with the manager.
func Setup(mgr ctrl.Manager, o Options) error {
	if o.Publisher == nil {
		return fmt.Errorf("controller options: Publisher is required")
	}
	if err := (&ClusterReconciler{Client: mgr.GetClient(), Scheme: mgr.GetScheme(), Namespace: o.Namespace}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup cluster controller: %w", err)
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	grace := o.MissingReferenceGrace
	if grace <= 0 {
		grace = DefaultMissingReferenceGrace
	}
	if err := (&AccessRequestReconciler{Client: mgr.GetClient(), Now: now, MissingReferenceGrace: grace, Notifier: o.Notifier}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup accessrequest controller: %w", err)
	}
	if err := (&AccessReconciler{Client: mgr.GetClient(), Publisher: o.Publisher, Now: now}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup access controller: %w", err)
	}
	return nil
}
