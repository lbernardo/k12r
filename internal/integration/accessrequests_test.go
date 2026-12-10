package integration

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/rbac"
)

func TestAccessRequestLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := startManager(ctx, t)

	sfx := strconv.FormatInt(time.Now().UnixNano()%1_000_000_000, 36)
	cluster, rp := "ar-dev-"+sfx, "ar-view-"+sfx
	requester, approver := "ar-alice-"+sfx, "ar-bob-"+sfx

	upsert(ctx, t, s.k8s, &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: cluster}})
	upsert(ctx, t, s.k8s, &v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: rp},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters:           v1alpha1.ClusterSelection{Names: []string{cluster}},
			Namespaces:         []string{"default"},
			Rules:              []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list"}}},
			Requestable:        true,
			MaxRequestDuration: &metav1.Duration{Duration: time.Hour},
			Approvers:          v1alpha1.Approvers{Users: []string{approver}},
		},
	})
	creds := &auth.Credentials{Client: s.k8s, Namespace: ns}
	for _, name := range []string{requester, approver} {
		u := &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: v1alpha1.UserSpec{Email: name + "@acme.com"}}
		upsert(ctx, t, s.k8s, u)
		if err := creds.SetPassword(ctx, u, name+" password 123"); err != nil {
			t.Fatal(err)
		}
	}

	granted := func() error {
		var u v1alpha1.User
		if err := s.k8s.Get(ctx, client.ObjectKey{Name: requester}, &u); err != nil {
			return err
		}
		for _, p := range u.Status.EffectivePermissions {
			if p.Cluster == cluster && p.RolePermission == rp && strings.HasPrefix(p.Source, rbac.SourceRequestPrefix) {
				return nil
			}
		}
		return fmt.Errorf("effectivePermissions = %+v", u.Status.EffectivePermissions)
	}

	rw, aw := s.web(t), s.web(t)
	rw.signIn(requester, requester+" password 123")
	aw.signIn(approver, approver+" password 123")

	// The requester sees the permission and asks for it; the controller validates it.
	var offers apitypes.RequestablePermissionList
	if st := rw.call("GET", "/api/v1/requestable-permissions", nil, &offers); st != http.StatusOK {
		t.Fatalf("requestable: %d", st)
	}
	found := false
	for _, o := range offers.Items {
		found = found || (o.Name == rp && len(o.Clusters) == 1 && o.Clusters[0] == cluster)
	}
	if !found {
		t.Fatalf("requestable = %+v", offers.Items)
	}
	var created apitypes.AccessRequest
	if st := rw.call("POST", "/api/v1/accessrequests", apitypes.AccessRequestCreate{RolePermission: rp, Duration: "30m", Reason: "INC-1"}, &created); st != http.StatusCreated {
		t.Fatalf("create: %d", st)
	}
	path := "/api/v1/accessrequests/" + created.Name
	waitUntil(t, 15*time.Second, "the request to be validated", func() error {
		var ar apitypes.AccessRequest
		if st := aw.call("GET", path, nil, &ar); st != http.StatusOK || !ar.CanReview {
			return fmt.Errorf("status %d, request %+v", st, ar)
		}
		return nil
	})
	if err := granted(); err == nil {
		t.Fatal("access was granted before the approval")
	}

	// The approver lists it, the requester cannot approve it, the approver can.
	var review apitypes.AccessRequestList
	if st := aw.call("GET", "/api/v1/accessrequests?scope=review&state=Pending", nil, &review); st != http.StatusOK || len(matching(review.Items, created.Name)) != 1 {
		t.Fatalf("review list: %d %+v", st, review.Items)
	}
	if st := rw.call("POST", path+"/approve", apitypes.AccessRequestDecision{}, nil); st != http.StatusForbidden {
		t.Fatalf("self approval: %d", st)
	}
	var approved apitypes.AccessRequest
	if st := aw.call("POST", path+"/approve", apitypes.AccessRequestDecision{Comment: "ok"}, &approved); st != http.StatusOK || approved.State != "Approved" {
		t.Fatalf("approve: %d %+v", st, approved)
	}

	// The controllers grant the permission, then it goes away on revoke.
	waitUntil(t, 20*time.Second, "the grant of "+requester, granted)
	if st := aw.call("POST", path+"/revoke", apitypes.AccessRequestDecision{Comment: "done"}, nil); st != http.StatusOK {
		t.Fatalf("revoke: %d", st)
	}
	waitUntil(t, 20*time.Second, "the grant to be removed", func() error {
		if granted() == nil {
			return fmt.Errorf("still granted")
		}
		return nil
	})
	var final apitypes.AccessRequest
	if st := rw.call("GET", path, nil, &final); st != http.StatusOK || final.State != "Revoked" || final.ReviewedBy != approver {
		t.Fatalf("final: %d %+v", st, final)
	}
}

func matching(items []apitypes.AccessRequest, want string) []string {
	var out []string
	for _, i := range items {
		if i.Name == want {
			out = append(out, i.Name)
		}
	}
	return out
}
