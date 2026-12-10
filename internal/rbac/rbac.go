// Package rbac computes, without I/O, which users get which RolePermissions on
// which clusters, and the Kubernetes RBAC objects that implement those grants.
package rbac

import (
	"time"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
)

const (
	ManagedLabel        = "k12r.io/managed"
	RolePermissionLabel = "k12r.io/role-permission"
	SubjectPrefix       = "k12r:"

	SourceDirect        = "direct"
	SourceGroupPrefix   = "group:"
	SourceRequestPrefix = "request:"
)

// Inputs is a snapshot of every k12r object relevant to access decisions.
type Inputs struct {
	Clusters        []v1alpha1.Cluster
	Users           []v1alpha1.User
	Groups          []v1alpha1.Group
	RolePermissions []v1alpha1.RolePermission
	AccessRequests  []v1alpha1.AccessRequest
	Now             time.Time
}

// Grant gives User the RolePermission on Cluster, for the given Source.
type Grant struct {
	User           string
	Cluster        string
	RolePermission string
	Source         string
	ExpiresAt      *time.Time
}
