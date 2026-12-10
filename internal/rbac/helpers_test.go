package rbac

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func cluster(name string, labels map[string]string) v1alpha1.Cluster {
	return v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
}

func user(name string, rps ...string) v1alpha1.User {
	return v1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: v1alpha1.UserSpec{Email: name + "@example.com", RolePermissions: rps}}
}

func group(name string, members []string, rps ...string) v1alpha1.Group {
	return v1alpha1.Group{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: v1alpha1.GroupSpec{Members: members, RolePermissions: rps}}
}

// rolePerm builds a RolePermission bound to ClusterRole "view".
func rolePerm(name string, sel v1alpha1.ClusterSelection, namespaces ...string) v1alpha1.RolePermission {
	return v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       v1alpha1.RolePermissionSpec{Clusters: sel, Namespaces: namespaces, ClusterRoleRef: "view"},
	}
}

func names(n ...string) v1alpha1.ClusterSelection { return v1alpha1.ClusterSelection{Names: n} }

func labelSel(kv map[string]string) v1alpha1.ClusterSelection {
	return v1alpha1.ClusterSelection{Selector: &metav1.LabelSelector{MatchLabels: kv}}
}
