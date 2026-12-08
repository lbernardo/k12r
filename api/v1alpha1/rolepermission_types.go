/*
Copyright 2026 The k12r Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// ClusterSelection selects target clusters by name and/or labels (union).
// +kubebuilder:validation:XValidation:rule="has(self.names) || has(self.selector)",message="clusters must set names or selector"
type ClusterSelection struct {
	// +optional
	Names []string `json:"names,omitempty"`
	// +optional
	Selector *metav1.LabelSelector `json:"selector,omitempty"`
}

// Approvers may approve AccessRequests for a RolePermission.
type Approvers struct {
	// +optional
	Users []string `json:"users,omitempty"`
	// +optional
	Groups []string `json:"groups,omitempty"`
}

// RolePermissionSpec is the desired state of a RolePermission.
// +kubebuilder:validation:XValidation:rule="has(self.clusterRoleRef) != has(self.rules)",message="exactly one of clusterRoleRef or rules must be set"
// +kubebuilder:validation:XValidation:rule="!has(self.requestable) || !self.requestable || has(self.maxRequestDuration)",message="maxRequestDuration is required when requestable is true"
type RolePermissionSpec struct {
	// +optional
	Description string `json:"description,omitempty"`
	// Clusters selects the target clusters.
	Clusters ClusterSelection `json:"clusters"`
	// Namespaces in the target clusters; ["*"] means cluster-wide.
	// +kubebuilder:validation:MinItems=1
	Namespaces []string `json:"namespaces"`
	// ClusterRoleRef reuses an existing ClusterRole in the target cluster.
	// +kubebuilder:validation:MinLength=1
	// +optional
	ClusterRoleRef string `json:"clusterRoleRef,omitempty"`
	// Rules define an inline role, materialized as ClusterRole "k12r:<name>".
	// +kubebuilder:validation:MinItems=1
	// +optional
	Rules []rbacv1.PolicyRule `json:"rules,omitempty"`
	// Requestable allows users to request this permission temporarily.
	// +optional
	Requestable bool `json:"requestable,omitempty"`
	// +optional
	MaxRequestDuration *metav1.Duration `json:"maxRequestDuration,omitempty"`
	// +optional
	Approvers Approvers `json:"approvers,omitempty"`
}

// RolePermissionStatus is the observed state of a RolePermission.
type RolePermissionStatus struct {
	// +optional
	MatchedClusters []string `json:"matchedClusters,omitempty"`
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Requestable",type=boolean,JSONPath=`.spec.requestable`
// +kubebuilder:printcolumn:name="Clusters",type=string,JSONPath=`.status.matchedClusters`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// RolePermission is a reusable permission on a set of target clusters.
type RolePermission struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   RolePermissionSpec   `json:"spec"`
	Status RolePermissionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// RolePermissionList contains a list of RolePermission.
type RolePermissionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []RolePermission `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &RolePermission{}, &RolePermissionList{})
		return nil
	})
}
