package rbac

import (
	"cmp"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/util/sets"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

// RequestActive reports whether an AccessRequest currently grants access.
func RequestActive(ar *v1alpha1.AccessRequest, now time.Time) bool {
	return ar.Status.State == v1alpha1.AccessRequestApproved &&
		ar.Status.ExpiresAt != nil &&
		now.Before(ar.Status.ExpiresAt.Time)
}

// ComputeGrants resolves every (user, cluster, RolePermission) grant from direct
// assignments, group membership and active access requests.
func ComputeGrants(in Inputs) []Grant {
	rpClusters := make(map[string][]string, len(in.RolePermissions))
	for i := range in.RolePermissions {
		rp := &in.RolePermissions[i]
		matched, err := MatchClusters(rp, in.Clusters)
		if err != nil {
			continue // invalid selector matches nothing; surfaced in RolePermission status
		}
		rpClusters[rp.Name] = matched
	}

	var grants []Grant
	add := func(userName, rp, source string, expiresAt *time.Time) {
		for _, c := range rpClusters[rp] {
			grants = append(grants, Grant{User: userName, Cluster: c, RolePermission: rp, Source: source, ExpiresAt: expiresAt})
		}
	}

	for i := range in.Users {
		u := &in.Users[i]
		if u.Spec.Disabled {
			continue
		}
		for _, rp := range u.Spec.RolePermissions {
			add(u.Name, rp, SourceDirect, nil)
		}
		member := sets.New(UserGroups(u, in.Groups)...)
		for j := range in.Groups {
			g := &in.Groups[j]
			if !member.Has(g.Name) {
				continue
			}
			for _, rp := range g.Spec.RolePermissions {
				add(u.Name, rp, SourceGroupPrefix+g.Name, nil)
			}
		}
		for j := range in.AccessRequests {
			ar := &in.AccessRequests[j]
			if ar.Spec.User != u.Name || !RequestActive(ar, in.Now) {
				continue
			}
			exp := ar.Status.ExpiresAt.Time
			add(u.Name, ar.Spec.RolePermission, SourceRequestPrefix+ar.Name, &exp)
		}
	}

	slices.SortFunc(grants, func(a, b Grant) int {
		return cmp.Or(
			cmp.Compare(a.User, b.User),
			cmp.Compare(a.Cluster, b.Cluster),
			cmp.Compare(a.RolePermission, b.RolePermission),
			cmp.Compare(a.Source, b.Source),
		)
	})
	return grants
}
