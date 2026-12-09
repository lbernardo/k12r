package api

import (
	"slices"
	"strings"

	v1alpha1 "github.com/k12r/k12r/api/v1alpha1"
	"github.com/k12r/k12r/internal/auth"
)

// maxCommentLen bounds reasons and review comments.
const maxCommentLen = 500

// isReviewer reports whether u may approve, deny or revoke requests for rp:
// admins, users listed in rp.spec.approvers.users and members of its
// approvers.groups. A nil rp (the permission was deleted) leaves only admins.
func isReviewer(u *v1alpha1.User, rp *v1alpha1.RolePermission) bool {
	if auth.HasRole(u, v1alpha1.RoleAdmin) {
		return true
	}
	if rp == nil {
		return false
	}
	a := rp.Spec.Approvers
	if slices.Contains(a.Users, u.Name) {
		return true
	}
	return slices.ContainsFunc(u.Status.Groups, func(g string) bool { return slices.Contains(a.Groups, g) })
}

// requestPrefix is the metadata.generateName of a request: "<user>-<permission>-",
// cut so the generated name stays short.
func requestPrefix(user, rp string) string {
	base := user + "-" + rp
	if len(base) > 40 {
		base = base[:40]
	}
	return strings.TrimRight(base, "-.") + "-"
}
