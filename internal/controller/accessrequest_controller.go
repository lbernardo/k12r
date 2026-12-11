package controller

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/notify"
)

// RequestNotifier is told about the lifecycle transitions the controller makes.
// *notify.Notifier implements it; a nil value disables notifications.
type RequestNotifier interface {
	AccessRequest(typ notify.EventType, ar *v1alpha1.AccessRequest, actor string)
}

// DefaultMissingReferenceGrace is how long a new AccessRequest waits for its User
// or RolePermission to appear before being denied. It absorbs apply-order races
// (e.g. kubectl apply -k or GitOps creating the request before its references).
const DefaultMissingReferenceGrace = time.Minute

// missingRefRetry is how often a request waiting for a reference is re-checked.
const missingRefRetry = 2 * time.Second

// AccessRequestReconciler validates new requests and expires approved ones.
type AccessRequestReconciler struct {
	client.Client
	Now                   func() time.Time
	MissingReferenceGrace time.Duration
	// Notifier hears about new (Pending), invalid (Denied) and expired requests.
	Notifier RequestNotifier
}

// +kubebuilder:rbac:groups=k12r.io,resources=accessrequests,verbs=get;list;watch
// +kubebuilder:rbac:groups=k12r.io,resources=accessrequests/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=k12r.io,resources=rolepermissions;users,verbs=get;list;watch

func (r *AccessRequestReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var ar v1alpha1.AccessRequest
	if err := r.Get(ctx, req.NamespacedName, &ar); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	orig := ar.DeepCopy()
	now := r.Now()
	var result ctrl.Result
	var emit notify.EventType

	switch ar.Status.State {
	case "":
		msg, missingRef, err := r.validate(ctx, &ar)
		if err != nil {
			return ctrl.Result{}, err
		}
		switch {
		case missingRef && now.Sub(ar.CreationTimestamp.Time) < r.MissingReferenceGrace:
			ar.Status.Message = "waiting: " + msg
			result.RequeueAfter = missingRefRetry
		case msg != "":
			ar.Status.State = v1alpha1.AccessRequestDenied
			ar.Status.Message = msg
			emit = notify.EventDenied
		default:
			ar.Status.State = v1alpha1.AccessRequestPending
			ar.Status.Message = ""
			emit = notify.EventCreated
		}
	case v1alpha1.AccessRequestApproved:
		if ar.Status.ExpiresAt == nil {
			start := now
			if ar.Status.ReviewedAt != nil {
				start = ar.Status.ReviewedAt.Time
			}
			exp := metav1.NewTime(start.Add(ar.Spec.Duration.Duration))
			ar.Status.ExpiresAt = &exp
		}
		if !now.Before(ar.Status.ExpiresAt.Time) {
			ar.Status.State = v1alpha1.AccessRequestExpired
			ar.Status.Message = "access expired"
			emit = notify.EventExpired
		} else {
			result.RequeueAfter = ar.Status.ExpiresAt.Sub(now)
		}
	}

	if !equality.Semantic.DeepEqual(orig.Status, ar.Status) {
		patch := client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{})
		if err := r.Status().Patch(ctx, &ar, patch); err != nil {
			return ctrl.Result{}, fmt.Errorf("patch access request status: %w", err)
		}
		// Only after the patch stuck: a conflict retries the reconcile without telling anyone twice.
		if emit != "" && r.Notifier != nil {
			r.Notifier.AccessRequest(emit, &ar, "")
		}
	}
	return result, nil
}

// validate returns a human-readable denial reason ("" when the request is valid) and
// whether the reason is a referenced object that does not exist (yet).
func (r *AccessRequestReconciler) validate(ctx context.Context, ar *v1alpha1.AccessRequest) (string, bool, error) {
	if ar.Spec.Duration.Duration <= 0 {
		return "duration must be positive", false, nil
	}
	var rp v1alpha1.RolePermission
	if err := r.Get(ctx, types.NamespacedName{Name: ar.Spec.RolePermission}, &rp); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Sprintf("rolePermission %q not found", ar.Spec.RolePermission), true, nil
		}
		return "", false, fmt.Errorf("get rolePermission: %w", err)
	}
	if !rp.Spec.Requestable {
		return fmt.Sprintf("rolePermission %q is not requestable", rp.Name), false, nil
	}
	if rp.Spec.MaxRequestDuration != nil && ar.Spec.Duration.Duration > rp.Spec.MaxRequestDuration.Duration {
		return fmt.Sprintf("requested duration %s exceeds maximum %s", ar.Spec.Duration.Duration, rp.Spec.MaxRequestDuration.Duration), false, nil
	}
	var u v1alpha1.User
	if err := r.Get(ctx, types.NamespacedName{Name: ar.Spec.User}, &u); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Sprintf("user %q not found", ar.Spec.User), true, nil
		}
		return "", false, fmt.Errorf("get user: %w", err)
	}
	if u.Spec.Disabled {
		return fmt.Sprintf("user %q is disabled", u.Name), false, nil
	}
	return "", false, nil
}

func (r *AccessRequestReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("accessrequest").
		For(&v1alpha1.AccessRequest{}).
		Complete(r)
}
