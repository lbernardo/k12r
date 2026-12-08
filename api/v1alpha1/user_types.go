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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// PlatformRole is a role inside the k12r platform itself (not in target clusters).
// +kubebuilder:validation:Enum=admin;viewer
type PlatformRole string

const (
	RoleAdmin  PlatformRole = "admin"
	RoleViewer PlatformRole = "viewer"
)

// AuthProvider identifies how a user authenticates.
// +kubebuilder:validation:Enum=local;oidc
type AuthProvider string

const (
	AuthProviderLocal AuthProvider = "local"
	AuthProviderOIDC  AuthProvider = "oidc"
)

// UserSpec is the desired state of a User.
type UserSpec struct {
	// +kubebuilder:validation:MinLength=3
	Email string `json:"email"`
	// +optional
	DisplayName string `json:"displayName,omitempty"`
	// +kubebuilder:default=local
	// +optional
	AuthProvider AuthProvider `json:"authProvider,omitempty"`
	// Disabled blocks login and revokes all cluster access.
	// +optional
	Disabled bool `json:"disabled,omitempty"`
	// Roles inside the k12r platform.
	// +optional
	Roles []PlatformRole `json:"roles,omitempty"`
	// RolePermissions granted directly to this user.
	// +optional
	RolePermissions []string `json:"rolePermissions,omitempty"`
}

// EffectivePermission is one resolved (cluster, RolePermission) grant.
type EffectivePermission struct {
	Cluster        string `json:"cluster"`
	RolePermission string `json:"rolePermission"`
	// Source is "direct", "group:<name>" or "request:<name>".
	Source string `json:"source"`
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`
}

// UserStatus is the observed state of a User.
type UserStatus struct {
	// Groups the user belongs to (members + OIDC mapping).
	// +optional
	Groups []string `json:"groups,omitempty"`
	// IdPGroups are the groups claimed by the identity provider at last OIDC login.
	// +optional
	IdPGroups []string `json:"idpGroups,omitempty"`
	// +optional
	EffectivePermissions []EffectivePermission `json:"effectivePermissions,omitempty"`
	// +optional
	LastLogin *metav1.Time `json:"lastLogin,omitempty"`
	// +optional
	MFAEnabled bool `json:"mfaEnabled,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Email",type=string,JSONPath=`.spec.email`
// +kubebuilder:printcolumn:name="Disabled",type=boolean,JSONPath=`.spec.disabled`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// User is a person allowed to use k12r.
type User struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   UserSpec   `json:"spec"`
	Status UserStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// UserList contains a list of User.
type UserList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []User `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &User{}, &UserList{})
		return nil
	})
}
