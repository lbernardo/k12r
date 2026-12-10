package controller

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/rbac"
)

// accessKey is the single work-queue key: every change triggers a full recompute.
const accessKey = "global"

// AccessReconciler recomputes who can access which cluster, writes the result to
// User and RolePermission status and publishes the desired RBAC per cluster.
type AccessReconciler struct {
	client.Client
	Publisher RBACPublisher
	Now       func() time.Time
}

// +kubebuilder:rbac:groups=k12r.io,resources=clusters;users;groups;rolepermissions;accessrequests,verbs=get;list;watch
// +kubebuilder:rbac:groups=k12r.io,resources=users/status;rolepermissions/status,verbs=get;update;patch

func (r *AccessReconciler) Reconcile(ctx context.Context, _ ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	in, err := LoadInputs(ctx, r.Client, r.Now())
	if err != nil {
		return ctrl.Result{}, err
	}
	grants := rbac.ComputeGrants(in)

	if err := r.updateUserStatuses(ctx, in, grants); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.updateRolePermissionStatuses(ctx, in); err != nil {
		return ctrl.Result{}, err
	}
	for i := range in.Clusters {
		name := in.Clusters[i].Name
		objs := rbac.DesiredRBAC(name, in.RolePermissions, grants)
		if err := r.Publisher.Publish(ctx, name, objs); err != nil {
			return ctrl.Result{}, fmt.Errorf("publish rbac for cluster %s: %w", name, err)
		}
		log.V(1).Info("published desired rbac", "cluster", name, "objects", len(objs))
	}
	return ctrl.Result{RequeueAfter: nextExpiry(grants, in.Now)}, nil
}

// LoadInputs reads every object that access decisions depend on.
func LoadInputs(ctx context.Context, r client.Reader, now time.Time) (rbac.Inputs, error) {
	var (
		clusters v1alpha1.ClusterList
		users    v1alpha1.UserList
		groups   v1alpha1.GroupList
		rps      v1alpha1.RolePermissionList
		ars      v1alpha1.AccessRequestList
	)
	for _, l := range []client.ObjectList{&clusters, &users, &groups, &rps, &ars} {
		if err := r.List(ctx, l); err != nil {
			return rbac.Inputs{}, fmt.Errorf("list %T: %w", l, err)
		}
	}
	return rbac.Inputs{
		Clusters:        clusters.Items,
		Users:           users.Items,
		Groups:          groups.Items,
		RolePermissions: rps.Items,
		AccessRequests:  ars.Items,
		Now:             now,
	}, nil
}

func (r *AccessReconciler) updateUserStatuses(ctx context.Context, in rbac.Inputs, grants []rbac.Grant) error {
	byUser := map[string][]v1alpha1.EffectivePermission{}
	for _, g := range grants {
		ep := v1alpha1.EffectivePermission{Cluster: g.Cluster, RolePermission: g.RolePermission, Source: g.Source}
		if g.ExpiresAt != nil {
			t := metav1.NewTime(*g.ExpiresAt)
			ep.ExpiresAt = &t
		}
		byUser[g.User] = append(byUser[g.User], ep)
	}
	for i := range in.Users {
		u := &in.Users[i]
		groups := rbac.UserGroups(u, in.Groups)
		eff := byUser[u.Name]
		if equality.Semantic.DeepEqual(u.Status.Groups, groups) &&
			equality.Semantic.DeepEqual(u.Status.EffectivePermissions, eff) {
			continue
		}
		patch := client.MergeFrom(u.DeepCopy())
		u.Status.Groups = groups
		u.Status.EffectivePermissions = eff
		if err := r.Status().Patch(ctx, u, patch); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("patch user %s status: %w", u.Name, err)
		}
	}
	return nil
}

func (r *AccessReconciler) updateRolePermissionStatuses(ctx context.Context, in rbac.Inputs) error {
	for i := range in.RolePermissions {
		rp := &in.RolePermissions[i]
		orig := rp.DeepCopy()
		cond := metav1.Condition{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Resolved", ObservedGeneration: rp.Generation}
		matched, err := rbac.MatchClusters(rp, in.Clusters)
		if err != nil {
			matched = nil
			cond.Status = metav1.ConditionFalse
			cond.Reason = "InvalidSelector"
			cond.Message = err.Error()
		}
		rp.Status.MatchedClusters = matched
		meta.SetStatusCondition(&rp.Status.Conditions, cond)
		if equality.Semantic.DeepEqual(orig.Status, rp.Status) {
			continue
		}
		if err := r.Status().Patch(ctx, rp, client.MergeFrom(orig)); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("patch rolepermission %s status: %w", rp.Name, err)
		}
	}
	return nil
}

// nextExpiry returns how long until the earliest temporary grant expires (0 if none).
func nextExpiry(grants []rbac.Grant, now time.Time) time.Duration {
	var next time.Duration
	for _, g := range grants {
		if g.ExpiresAt == nil {
			continue
		}
		until := g.ExpiresAt.Sub(now) + time.Second
		if until > 0 && (next == 0 || until < next) {
			next = until
		}
	}
	return next
}

func (r *AccessReconciler) SetupWithManager(mgr ctrl.Manager) error {
	enqueue := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: accessKey}}}
	})
	// Cluster status changes (heartbeats) must not trigger recomputes; labels must.
	clusterChanges := builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))
	return ctrl.NewControllerManagedBy(mgr).
		Named("access").
		Watches(&v1alpha1.Cluster{}, enqueue, clusterChanges).
		Watches(&v1alpha1.User{}, enqueue).
		Watches(&v1alpha1.Group{}, enqueue).
		Watches(&v1alpha1.RolePermission{}, enqueue).
		Watches(&v1alpha1.AccessRequest{}, enqueue).
		Complete(r)
}
