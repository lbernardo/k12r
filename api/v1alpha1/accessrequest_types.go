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

// AccessRequestSpec is an immutable request for temporary access.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
type AccessRequestSpec struct {
	// +kubebuilder:validation:MinLength=1
	User string `json:"user"`
	// +kubebuilder:validation:MinLength=1
	RolePermission string          `json:"rolePermission"`
	Duration       metav1.Duration `json:"duration"`
	// +kubebuilder:validation:MinLength=1
	Reason string `json:"reason"`
}

// AccessRequestState is the lifecycle state of an AccessRequest.
// +kubebuilder:validation:Enum=Pending;Approved;Denied;Expired;Revoked
type AccessRequestState string

const (
	AccessRequestPending  AccessRequestState = "Pending"
	AccessRequestApproved AccessRequestState = "Approved"
	AccessRequestDenied   AccessRequestState = "Denied"
	AccessRequestExpired  AccessRequestState = "Expired"
	AccessRequestRevoked  AccessRequestState = "Revoked"
)

// AccessRequestStatus is the observed state of an AccessRequest.
type AccessRequestStatus struct {
	// +optional
	State AccessRequestState `json:"state,omitempty"`
	// Message explains automatic decisions (validation failures, expiration).
	// +optional
	Message string `json:"message,omitempty"`
	// +optional
	ReviewedBy string `json:"reviewedBy,omitempty"`
	// +optional
	ReviewComment string `json:"reviewComment,omitempty"`
	// +optional
	ReviewedAt *metav1.Time `json:"reviewedAt,omitempty"`
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="User",type=string,JSONPath=`.spec.user`
// +kubebuilder:printcolumn:name="Permission",type=string,JSONPath=`.spec.rolePermission`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Expires",type=string,JSONPath=`.status.expiresAt`

// AccessRequest asks for temporary (just-in-time) access to a RolePermission.
type AccessRequest struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   AccessRequestSpec   `json:"spec"`
	Status AccessRequestStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// AccessRequestList contains a list of AccessRequest.
type AccessRequestList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AccessRequest `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &AccessRequest{}, &AccessRequestList{})
		return nil
	})
}
