package api

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func TestIsReviewer(t *testing.T) {
	rp := &v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "prod-view"},
		Spec: v1alpha1.RolePermissionSpec{
			Approvers: v1alpha1.Approvers{Users: []string{"bob"}, Groups: []string{"leads"}},
		},
	}
	person := func(name string, roles []v1alpha1.PlatformRole, groups ...string) *v1alpha1.User {
		u := &v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: name}}
		u.Spec.Roles = roles
		u.Status.Groups = groups
		return u
	}
	admin := []v1alpha1.PlatformRole{v1alpha1.RoleAdmin}
	viewer := []v1alpha1.PlatformRole{v1alpha1.RoleViewer}

	cases := []struct {
		name string
		user *v1alpha1.User
		rp   *v1alpha1.RolePermission
		want bool
	}{
		{"listed user", person("bob", nil), rp, true},
		{"member of an approver group", person("erin", nil, "devs", "leads"), rp, true},
		{"admin", person("root", admin), rp, true},
		{"admin when the permission was deleted", person("root", admin), nil, true},
		{"viewer is not a reviewer", person("vera", viewer), rp, false},
		{"stranger", person("alice", nil, "devs"), rp, false},
		{"approver of a deleted permission", person("bob", nil), nil, false},
	}
	for _, c := range cases {
		if got := isReviewer(c.user, c.rp); got != c.want {
			t.Errorf("%s: isReviewer = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRequestPrefix(t *testing.T) {
	cases := map[string]string{
		requestPrefix("alice", "prod-view"): "alice-prod-view-",
		requestPrefix("alice", "x"):         "alice-x-",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("requestPrefix = %q, want %q", got, want)
		}
	}
	long := requestPrefix("a-very-long-user-name-from-the-idp", "a-very-long-permission-name")
	if len(long) > 41 || long[len(long)-1] != '-' || long[len(long)-2] == '-' {
		t.Errorf("long prefix = %q (len %d)", long, len(long))
	}
}
