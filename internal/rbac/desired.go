package rbac

import (
	"cmp"
	"maps"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

func rbacTypeMeta(kind string) metav1.TypeMeta {
	return metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: kind}
}

// DesiredRBAC returns the RBAC objects that must exist in the given cluster so
// that each granted user (impersonated as "k12r:<user>") holds its RolePermissions.
func DesiredRBAC(cluster string, rolePermissions []v1alpha1.RolePermission, grants []Grant) []client.Object {
	usersByRP := map[string]sets.Set[string]{}
	for _, g := range grants {
		if g.Cluster != cluster {
			continue
		}
		if usersByRP[g.RolePermission] == nil {
			usersByRP[g.RolePermission] = sets.New[string]()
		}
		usersByRP[g.RolePermission].Insert(g.User)
	}

	rps := slices.Clone(rolePermissions)
	slices.SortFunc(rps, func(a, b v1alpha1.RolePermission) int { return cmp.Compare(a.Name, b.Name) })

	var objs []client.Object
	for i := range rps {
		rp := &rps[i]
		users := usersByRP[rp.Name]
		if users.Len() == 0 {
			continue
		}
		labels := map[string]string{ManagedLabel: "true", RolePermissionLabel: rp.Name}
		name := SubjectPrefix + rp.Name

		roleName := rp.Spec.ClusterRoleRef
		if roleName == "" {
			roleName = name
			objs = append(objs, &rbacv1.ClusterRole{
				TypeMeta:   rbacTypeMeta("ClusterRole"),
				ObjectMeta: metav1.ObjectMeta{Name: roleName, Labels: maps.Clone(labels)},
				Rules:      slices.Clone(rp.Spec.Rules),
			})
		}
		roleRef := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: roleName}

		subjects := func() []rbacv1.Subject {
			out := make([]rbacv1.Subject, 0, users.Len())
			for _, u := range sets.List(users) {
				out = append(out, rbacv1.Subject{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: SubjectPrefix + u})
			}
			return out
		}

		if slices.Contains(rp.Spec.Namespaces, "*") {
			objs = append(objs, &rbacv1.ClusterRoleBinding{
				TypeMeta:   rbacTypeMeta("ClusterRoleBinding"),
				ObjectMeta: metav1.ObjectMeta{Name: name, Labels: maps.Clone(labels)},
				Subjects:   subjects(),
				RoleRef:    roleRef,
			})
			continue
		}
		for _, ns := range sets.List(sets.New(rp.Spec.Namespaces...)) {
			objs = append(objs, &rbacv1.RoleBinding{
				TypeMeta:   rbacTypeMeta("RoleBinding"),
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: maps.Clone(labels)},
				Subjects:   subjects(),
				RoleRef:    roleRef,
			})
		}
	}
	return objs
}
