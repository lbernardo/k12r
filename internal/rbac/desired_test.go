package rbac

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func managedLabels(rp string) map[string]string {
	return map[string]string{ManagedLabel: "true", RolePermissionLabel: rp}
}

func userSubjects(users ...string) []rbacv1.Subject {
	out := make([]rbacv1.Subject, 0, len(users))
	for _, u := range users {
		out = append(out, rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "k12r:" + u})
	}
	return out
}

func roleBinding(rp, ns, role string, users ...string) *rbacv1.RoleBinding {
	return &rbacv1.RoleBinding{
		TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding"},
		ObjectMeta: metav1.ObjectMeta{Name: "k12r:" + rp, Namespace: ns, Labels: managedLabels(rp)},
		Subjects:   userSubjects(users...),
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
	}
}

func TestDesiredRBAC(t *testing.T) {
	podRead := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list"}}}

	refRP := rolePerm("dev-edit", names("dev"), "team-b", "team-a")
	refRP.Spec.ClusterRoleRef = "edit"

	inlineRP := v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "pod-reader"},
		Spec:       v1alpha1.RolePermissionSpec{Clusters: names("dev"), Namespaces: []string{"*"}, Rules: podRead},
	}
	unusedRP := rolePerm("unused", names("dev"), "*")
	rps := []v1alpha1.RolePermission{refRP, inlineRP, unusedRP}

	grants := []Grant{
		{User: "bob", Cluster: "dev", RolePermission: "dev-edit", Source: "direct"},
		{User: "alice", Cluster: "dev", RolePermission: "dev-edit", Source: "group:devs"},
		{User: "alice", Cluster: "dev", RolePermission: "dev-edit", Source: "direct"},
		{User: "alice", Cluster: "dev", RolePermission: "pod-reader", Source: "direct"},
		{User: "carol", Cluster: "prod", RolePermission: "dev-edit", Source: "direct"},
	}

	want := []client.Object{
		roleBinding("dev-edit", "team-a", "edit", "alice", "bob"),
		roleBinding("dev-edit", "team-b", "edit", "alice", "bob"),
		&rbacv1.ClusterRole{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"},
			ObjectMeta: metav1.ObjectMeta{Name: "k12r:pod-reader", Labels: managedLabels("pod-reader")},
			Rules:      podRead,
		},
		&rbacv1.ClusterRoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding"},
			ObjectMeta: metav1.ObjectMeta{Name: "k12r:pod-reader", Labels: managedLabels("pod-reader")},
			Subjects:   userSubjects("alice"),
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "k12r:pod-reader"},
		},
	}

	got := DesiredRBAC("dev", rps, grants)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("DesiredRBAC mismatch (-want +got):\n%s", diff)
	}

	if got := DesiredRBAC("staging", rps, grants); len(got) != 0 {
		t.Fatalf("expected no objects for cluster without grants, got %d", len(got))
	}
}
