// Package agentapi is the contract between the k12r manager and its agents. The
// manager talks to an agent with plain HTTP carried over the reverse tunnel.
package agentapi

import (
	"fmt"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	InfoPath = "/k12r/v1/info"
	RBACPath = "/k12r/v1/rbac"
	// BaseURL is a placeholder host: requests are dialed over the tunnel session.
	BaseURL = "http://agent"
)

// Info describes the agent and its cluster.
type Info struct {
	KubernetesVersion string `json:"kubernetesVersion"`
	AgentVersion      string `json:"agentVersion"`
}

// DesiredState is the complete set of managed RBAC objects a cluster must hold.
type DesiredState struct {
	ClusterRoles        []rbacv1.ClusterRole        `json:"clusterRoles,omitempty"`
	ClusterRoleBindings []rbacv1.ClusterRoleBinding `json:"clusterRoleBindings,omitempty"`
	RoleBindings        []rbacv1.RoleBinding        `json:"roleBindings,omitempty"`
}

// SyncResult reports what the agent did with a DesiredState.
type SyncResult struct {
	Applied int      `json:"applied"`
	Deleted int      `json:"deleted"`
	Errors  []string `json:"errors,omitempty"`
}

// FromObjects converts the output of rbac.DesiredRBAC into a DesiredState.
func FromObjects(objs []client.Object) (DesiredState, error) {
	var s DesiredState
	for _, o := range objs {
		switch v := o.(type) {
		case *rbacv1.ClusterRole:
			s.ClusterRoles = append(s.ClusterRoles, *v.DeepCopy())
		case *rbacv1.ClusterRoleBinding:
			s.ClusterRoleBindings = append(s.ClusterRoleBindings, *v.DeepCopy())
		case *rbacv1.RoleBinding:
			s.RoleBindings = append(s.RoleBindings, *v.DeepCopy())
		default:
			return DesiredState{}, fmt.Errorf("unsupported object type %T", o)
		}
	}
	return s, nil
}

func typeMeta(kind string) metav1.TypeMeta {
	return metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: kind}
}

// Objects returns copies of every object with TypeMeta set.
func (s DesiredState) Objects() []client.Object {
	out := make([]client.Object, 0, s.Len())
	for i := range s.ClusterRoles {
		o := s.ClusterRoles[i].DeepCopy()
		o.TypeMeta = typeMeta("ClusterRole")
		out = append(out, o)
	}
	for i := range s.ClusterRoleBindings {
		o := s.ClusterRoleBindings[i].DeepCopy()
		o.TypeMeta = typeMeta("ClusterRoleBinding")
		out = append(out, o)
	}
	for i := range s.RoleBindings {
		o := s.RoleBindings[i].DeepCopy()
		o.TypeMeta = typeMeta("RoleBinding")
		out = append(out, o)
	}
	return out
}

// Len is the number of objects in the state.
func (s DesiredState) Len() int {
	return len(s.ClusterRoles) + len(s.ClusterRoleBindings) + len(s.RoleBindings)
}
