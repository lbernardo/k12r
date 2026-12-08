package api

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/k12r/k12r/api/v1alpha1"
)

func groupKind() kind {
	return kind{
		resource:  "groups",
		newObject: func() client.Object { return &v1alpha1.Group{} },
		newList:   func() client.ObjectList { return &v1alpha1.GroupList{} },
		copySpec:  func(dst, src client.Object) { dst.(*v1alpha1.Group).Spec = src.(*v1alpha1.Group).Spec },
	}
}

func rolePermissionKind() kind {
	return kind{
		resource:  "rolepermissions",
		newObject: func() client.Object { return &v1alpha1.RolePermission{} },
		newList:   func() client.ObjectList { return &v1alpha1.RolePermissionList{} },
		copySpec: func(dst, src client.Object) {
			dst.(*v1alpha1.RolePermission).Spec = src.(*v1alpha1.RolePermission).Spec
		},
	}
}
