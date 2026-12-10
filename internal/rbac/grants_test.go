package rbac

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func request(name, userName, rp string, state v1alpha1.AccessRequestState, expiresAt *time.Time) v1alpha1.AccessRequest {
	ar := v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       v1alpha1.AccessRequestSpec{User: userName, RolePermission: rp, Duration: metav1.Duration{Duration: time.Hour}, Reason: "test"},
		Status:     v1alpha1.AccessRequestStatus{State: state},
	}
	if expiresAt != nil {
		t := metav1.NewTime(*expiresAt)
		ar.Status.ExpiresAt = &t
	}
	return ar
}

func TestComputeGrants(t *testing.T) {
	clusters := []v1alpha1.Cluster{
		cluster("dev-br", map[string]string{"env": "dev"}),
		cluster("dev-us", map[string]string{"env": "dev"}),
		cluster("prod-us", map[string]string{"env": "prod"}),
	}
	rps := []v1alpha1.RolePermission{
		rolePerm("dev-edit", labelSel(map[string]string{"env": "dev"}), "team-a"),
		rolePerm("prod-view", names("prod-us"), "*"),
	}
	inHour := now.Add(time.Hour)
	hourAgo := now.Add(-time.Hour)

	disabled := user("dave", "prod-view")
	disabled.Spec.Disabled = true

	cases := []struct {
		name string
		in   Inputs
		want []Grant
	}{
		{
			name: "direct grant on one cluster",
			in:   Inputs{Clusters: clusters, RolePermissions: rps, Users: []v1alpha1.User{user("alice", "prod-view")}},
			want: []Grant{{User: "alice", Cluster: "prod-us", RolePermission: "prod-view", Source: "direct"}},
		},
		{
			name: "group grant expands to every matched cluster",
			in: Inputs{Clusters: clusters, RolePermissions: rps, Users: []v1alpha1.User{user("alice")},
				Groups: []v1alpha1.Group{group("devs", []string{"alice"}, "dev-edit")}},
			want: []Grant{
				{User: "alice", Cluster: "dev-br", RolePermission: "dev-edit", Source: "group:devs"},
				{User: "alice", Cluster: "dev-us", RolePermission: "dev-edit", Source: "group:devs"},
			},
		},
		{
			name: "disabled user gets nothing",
			in:   Inputs{Clusters: clusters, RolePermissions: rps, Users: []v1alpha1.User{disabled}},
			want: nil,
		},
		{
			name: "unknown role permission is ignored",
			in:   Inputs{Clusters: clusters, RolePermissions: rps, Users: []v1alpha1.User{user("alice", "ghost")}},
			want: nil,
		},
		{
			name: "only approved, unexpired requests count",
			in: Inputs{Now: now, Clusters: clusters, RolePermissions: rps, Users: []v1alpha1.User{user("alice")},
				AccessRequests: []v1alpha1.AccessRequest{
					request("r-active", "alice", "prod-view", v1alpha1.AccessRequestApproved, &inHour),
					request("r-expired", "alice", "prod-view", v1alpha1.AccessRequestApproved, &hourAgo),
					request("r-pending", "alice", "prod-view", v1alpha1.AccessRequestPending, nil),
					request("r-other-user", "bob", "prod-view", v1alpha1.AccessRequestApproved, &inHour),
				}},
			want: []Grant{{User: "alice", Cluster: "prod-us", RolePermission: "prod-view", Source: "request:r-active", ExpiresAt: &inHour}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeGrants(tc.in)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("ComputeGrants mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRequestActive(t *testing.T) {
	inHour := now.Add(time.Hour)
	ar := request("r", "alice", "rp", v1alpha1.AccessRequestApproved, &inHour)
	if !RequestActive(&ar, now) {
		t.Fatal("expected active before expiry")
	}
	if RequestActive(&ar, inHour) {
		t.Fatal("expected inactive at expiry")
	}
	ar.Status.State = v1alpha1.AccessRequestRevoked
	if RequestActive(&ar, now) {
		t.Fatal("expected revoked request inactive")
	}
}
