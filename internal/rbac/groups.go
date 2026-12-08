package rbac

import (
	"slices"

	"k8s.io/apimachinery/pkg/util/sets"

	v1alpha1 "github.com/k12r/k12r/api/v1alpha1"
)

// UserGroups returns the sorted names of groups the user belongs to, either as an
// explicit member or through an identity-provider group mapping.
func UserGroups(user *v1alpha1.User, groups []v1alpha1.Group) []string {
	idp := sets.New(user.Status.IdPGroups...)
	out := sets.New[string]()
	for i := range groups {
		g := &groups[i]
		if slices.Contains(g.Spec.Members, user.Name) {
			out.Insert(g.Name)
			continue
		}
		for _, og := range g.Spec.OIDCGroups {
			if idp.Has(og) {
				out.Insert(g.Name)
				break
			}
		}
	}
	return sets.List(out)
}
