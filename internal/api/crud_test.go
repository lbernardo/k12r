package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
)

type itemList[T any] struct {
	Items []T `json:"items"`
}

func TestCRUDRequiresRoles(t *testing.T) {
	e := newEnv(t)
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/groups", nil), "bob")); rec.Code != http.StatusForbidden {
		t.Fatalf("no role listing: %d", rec.Code)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/groups", nil), "vera")); rec.Code != http.StatusOK {
		t.Fatalf("viewer listing: %d", rec.Code)
	}
	body := v1alpha1.Group{ObjectMeta: metav1.ObjectMeta{Name: "devs"}}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/groups", body), "vera")); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer creating: %d", rec.Code)
	}
}

func TestGroupLifecycle(t *testing.T) {
	e := newEnv(t)
	create := v1alpha1.Group{
		ObjectMeta: metav1.ObjectMeta{Name: "devs", Labels: map[string]string{"team": "a"}, Annotations: map[string]string{"x": "y"}},
		Spec:       v1alpha1.GroupSpec{Members: []string{"alice"}},
	}
	rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/groups", create), "root"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	got := decode[v1alpha1.Group](t, rec)
	if got.ResourceVersion == "" || got.Labels["team"] != "a" || len(got.Annotations) != 0 || len(got.Spec.Members) != 1 {
		t.Fatalf("created = %+v", got)
	}
	if ev, ok := e.audit.last(audit.TypeCRDCreate); !ok || ev.Username != "root" || ev.Resource != "groups" || ev.Name != "devs" || ev.StatusCode != http.StatusCreated {
		t.Fatalf("create event = %+v", ev)
	}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/groups", create), "root")); rec.Code != http.StatusConflict ||
		decode[apitypes.Error](t, rec).Code != "already_exists" {
		t.Fatalf("duplicate: %d %s", rec.Code, rec.Body)
	}

	groups := decode[itemList[v1alpha1.Group]](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/groups", nil), "vera")))
	if len(groups.Items) != 1 || groups.Items[0].Name != "devs" || groups.Items[0].ManagedFields != nil {
		t.Fatalf("list = %+v", groups.Items)
	}

	put := func(g v1alpha1.Group) *httptest.ResponseRecorder {
		return e.do(asCert(jsonReq(t, "PUT", "/api/v1/groups/devs", g), "root"))
	}
	update := got
	update.Spec.Members = []string{"alice", "bob"}
	stale := update
	stale.ResourceVersion = "999"
	if rec := put(stale); rec.Code != http.StatusConflict || decode[apitypes.Error](t, rec).Code != "conflict" {
		t.Fatalf("stale update: %d %s", rec.Code, rec.Body)
	}
	noRV := update
	noRV.ResourceVersion = ""
	if rec := put(noRV); rec.Code != http.StatusBadRequest || decode[apitypes.Error](t, rec).Code != "resource_version_required" {
		t.Fatalf("update without resourceVersion: %d %s", rec.Code, rec.Body)
	}
	renamed := update
	renamed.Name = "other"
	if rec := put(renamed); rec.Code != http.StatusBadRequest {
		t.Fatalf("name mismatch: %d", rec.Code)
	}
	rec = put(update)
	if rec.Code != http.StatusOK || len(decode[v1alpha1.Group](t, rec).Spec.Members) != 2 {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	if ev, ok := e.audit.last(audit.TypeCRDUpdate); !ok || ev.Name != "devs" {
		t.Fatalf("update event = %+v", ev)
	}

	if rec := e.do(asCert(httptest.NewRequest("DELETE", "/api/v1/groups/devs", nil), "root")); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if ev, ok := e.audit.last(audit.TypeCRDDelete); !ok || ev.Name != "devs" {
		t.Fatalf("delete event = %+v", ev)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/groups/devs", nil), "vera")); rec.Code != http.StatusNotFound ||
		decode[apitypes.Error](t, rec).Code != "not_found" {
		t.Fatalf("get after delete: %d %s", rec.Code, rec.Body)
	}
}

func TestCRUDBodyHandling(t *testing.T) {
	e := newEnv(t)
	r := httptest.NewRequest("POST", "/api/v1/rolepermissions", strings.NewReader(`{"metadata":{"name":"x"},"spec":{"bogus":1}}`))
	if rec := e.do(asCert(r, "root")); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/rolepermissions", v1alpha1.RolePermission{}), "root")); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing name: %d", rec.Code)
	}

	rp := v1alpha1.RolePermission{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-view"},
		Spec: v1alpha1.RolePermissionSpec{
			Clusters:   v1alpha1.ClusterSelection{Names: []string{"dev"}},
			Namespaces: []string{"default"},
			Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}},
		},
		Status: v1alpha1.RolePermissionStatus{MatchedClusters: []string{"forged"}},
	}
	rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/rolepermissions", rp), "root"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if got := decode[v1alpha1.RolePermission](t, rec); len(got.Status.MatchedClusters) != 0 || len(got.Spec.Rules) != 1 {
		t.Fatalf("status must be ignored: %+v", got)
	}
}
