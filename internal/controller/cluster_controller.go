package controller

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

const clusterLabel = "k12r.io/cluster"

// ClusterReconciler provisions the agent bootstrap token and initial status of a Cluster.
type ClusterReconciler struct {
	client.Client
	Scheme    *runtime.Scheme
	Namespace string
}

// AgentTokenSecretName returns the Secret holding the cluster's agent token.
func AgentTokenSecretName(c *v1alpha1.Cluster) string {
	if c.Spec.AgentTokenSecretRef != nil && c.Spec.AgentTokenSecretRef.Name != "" {
		return c.Spec.AgentTokenSecretRef.Name
	}
	return c.Name + "-agent-token"
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// +kubebuilder:rbac:groups=k12r.io,resources=clusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=k12r.io,resources=clusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create

func (r *ClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var c v1alpha1.Cluster
	if err := r.Get(ctx, req.NamespacedName, &c); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	secretName := AgentTokenSecretName(&c)
	var s corev1.Secret
	err := r.Get(ctx, types.NamespacedName{Namespace: r.Namespace, Name: secretName}, &s)
	switch {
	case apierrors.IsNotFound(err):
		token, err := newToken()
		if err != nil {
			return ctrl.Result{}, err
		}
		s = corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: r.Namespace, Labels: map[string]string{clusterLabel: c.Name}},
			Type:       corev1.SecretTypeOpaque,
			Data:       map[string][]byte{"token": []byte(token)},
		}
		if c.Spec.AgentTokenSecretRef == nil {
			if err := controllerutil.SetControllerReference(&c, &s, r.Scheme); err != nil {
				return ctrl.Result{}, fmt.Errorf("set owner reference: %w", err)
			}
		}
		if err := r.Create(ctx, &s); err != nil {
			return ctrl.Result{}, fmt.Errorf("create agent token secret: %w", err)
		}
	case err != nil:
		return ctrl.Result{}, fmt.Errorf("get agent token secret: %w", err)
	}

	orig := c.DeepCopy()
	if c.Status.Phase == "" {
		c.Status.Phase = v1alpha1.ClusterPhasePending
	}
	c.Status.AgentTokenSecretRef = &corev1.LocalObjectReference{Name: secretName}
	if !equality.Semantic.DeepEqual(orig.Status, c.Status) {
		if err := r.Status().Patch(ctx, &c, client.MergeFrom(orig)); err != nil {
			return ctrl.Result{}, fmt.Errorf("patch cluster status: %w", err)
		}
	}
	return ctrl.Result{}, nil
}

func (r *ClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("cluster").
		For(&v1alpha1.Cluster{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Owns(&corev1.Secret{}).
		Complete(r)
}
