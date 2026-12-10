package api_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
)

func TestRolePermissionPreview(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.client.Create(ctx, &v1alpha1.Group{
		ObjectMeta: metav1.ObjectMeta{Name: "devs"},
		Spec:       v1alpha1.GroupSpec{Members: []string{"alice"}, RolePermissions: []string{"dev-edit"}},
	}); err != nil {
		t.Fatal(err)
	}
	rules := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}}
	// The stored version targets another namespace: the preview must use the body.
	if err := e.client.Create(ctx, &v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-edit"},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters: v1alpha1.ClusterSelection{Names: []string{"dev"}}, Namespaces: []string{"other"}, Rules: rules,
		},
	}); err != nil {
		t.Fatal(err)
	}

	candidate := v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-edit"},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters: v1alpha1.ClusterSelection{Names: []string{"dev", "prod"}}, Namespaces: []string{"team-a"}, Rules: rules,
		},
	}
	rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/rolepermissions/preview", candidate), "vera"))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	got := decode[apitypes.RolePermissionPreview](t, rec)
	if !slices.Equal(got.MatchedClusters, []string{"dev", "prod"}) {
		t.Fatalf("matched = %v", got.MatchedClusters)
	}
	if len(got.Grants) != 2 || got.Grants[0].User != "alice" || got.Grants[0].Source != "group:devs" {
		t.Fatalf("grants = %+v", got.Grants)
	}

	type object struct {
		Kind     string `json:"kind"`
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
	}
	objects := decode[struct {
		Objects map[string][]object `json:"objects"`
	}](t, rec).Objects
	dev := objects["dev"]
	if len(dev) != 2 || dev[0].Kind != "ClusterRole" || dev[0].Metadata.Name != "k12r:dev-edit" ||
		dev[1].Kind != "RoleBinding" || dev[1].Metadata.Namespace != "team-a" {
		t.Fatalf("dev objects = %+v", dev)
	}

	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/rolepermissions/preview", candidate), "bob")); rec.Code != http.StatusForbidden {
		t.Fatalf("no role: %d", rec.Code)
	}
	both := candidate
	both.Spec.ClusterRoleRef = "view"
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/rolepermissions/preview", both), "vera")); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rules and clusterRoleRef together: %d", rec.Code)
	}
}
