package controller

import (
	"context"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/notify"
)

type heard struct {
	typ   notify.EventType
	state v1alpha1.AccessRequestState
}

type recordingNotifier struct{ got []heard }

func (r *recordingNotifier) AccessRequest(typ notify.EventType, ar *v1alpha1.AccessRequest, _ string) {
	r.got = append(r.got, heard{typ, ar.Status.State})
}

func TestReconcileNotifiesLifecycleTransitions(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	rp := &v1alpha1.RolePermission{ObjectMeta: metav1.ObjectMeta{Name: "view"}, Spec: v1alpha1.RolePermissionSpec{Requestable: true}}
	alice := &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: "alice"}, Spec: v1alpha1.UserSpec{Email: "alice@acme.com"}}
	mk := func(name, user string) *v1alpha1.AccessRequest {
		return &v1alpha1.AccessRequest{ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: v1alpha1.AccessRequestSpec{User: user, RolePermission: "view", Duration: metav1.Duration{Duration: time.Hour}}}
	}
	exp := metav1.NewTime(now.Add(-time.Minute))
	approved := mk("approved", "alice")
	approved.Status = v1alpha1.AccessRequestStatus{State: v1alpha1.AccessRequestApproved, ExpiresAt: &exp}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AccessRequest{}).
		WithObjects(rp, alice, mk("fresh", "alice"), mk("ghost", "nobody"), approved).Build()

	n := &recordingNotifier{}
	r := &AccessRequestReconciler{Client: cl, Now: func() time.Time { return now }, MissingReferenceGrace: 0, Notifier: n}
	for _, name := range []string{"fresh", "ghost", "approved", "fresh"} { // the second pass of "fresh" is a no-op
		if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: name}}); err != nil {
			t.Fatal(err)
		}
	}
	want := []heard{
		{notify.EventCreated, v1alpha1.AccessRequestPending},
		{notify.EventDenied, v1alpha1.AccessRequestDenied},
		{notify.EventExpired, v1alpha1.AccessRequestExpired},
	}
	if len(n.got) != len(want) {
		t.Fatalf("heard %v, want %v", n.got, want)
	}
	for i := range want {
		if n.got[i] != want[i] {
			t.Errorf("event %d = %v, want %v", i, n.got[i], want[i])
		}
	}
}
