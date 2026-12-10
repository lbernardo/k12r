package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/lbernardo/k12r/api/v1alpha1"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
)

func TestClusterList(t *testing.T) {
	e := newEnv(t)
	get := func(user string) apitypes.ClusterList {
		return decode[apitypes.ClusterList](t, e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters", nil), user)))
	}
	dev := apitypes.Cluster{Name: "dev", DisplayName: "Dev", Phase: "Connected", Server: "https://k12r.example.com/k8s/dev"}
	prod := apitypes.Cluster{Name: "prod", Server: "https://k12r.example.com/k8s/prod"}

	aliceDev := dev
	aliceDev.Accessible = true
	if diff := cmp.Diff(apitypes.ClusterList{Items: []apitypes.Cluster{aliceDev}}, get("alice")); diff != "" {
		t.Fatalf("alice (-want +got):\n%s", diff)
	}
	if got := get("bob"); len(got.Items) != 0 {
		t.Fatalf("bob sees %+v", got.Items)
	}
	if diff := cmp.Diff(apitypes.ClusterList{Items: []apitypes.Cluster{dev, prod}}, get("vera")); diff != "" {
		t.Fatalf("viewer (-want +got):\n%s", diff)
	}
}

func TestClusterCRUD(t *testing.T) {
	e := newEnv(t)
	c := v1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "staging", Labels: map[string]string{"env": "stg"}},
		Spec:       v1alpha1.ClusterSpec{DisplayName: "Staging"},
	}
	if rec := e.do(asCert(jsonReq(t, "POST", "/api/v1/clusters", c), "root")); rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/staging", nil), "vera")); rec.Code != http.StatusOK ||
		decode[v1alpha1.Cluster](t, rec).Labels["env"] != "stg" {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/staging", nil), "alice")); rec.Code != http.StatusForbidden {
		t.Fatalf("no role: %d", rec.Code)
	}
}

func TestAgentInstall(t *testing.T) {
	e := newEnv(t)
	get := func(user, cluster string) *httptest.ResponseRecorder {
		return e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/"+cluster+"/agent", nil), user))
	}
	if rec := get("vera", "dev"); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d", rec.Code)
	}
	if rec := get("root", "dev"); rec.Code != http.StatusConflict || errCode(t, rec) != "token_pending" {
		t.Fatalf("no token yet: %d %s", rec.Code, rec.Body)
	}
	if rec := get("root", "ghost"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown cluster: %d", rec.Code)
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-agent-token", Namespace: ns},
		Data:       map[string][]byte{"token": []byte("s3cret")},
	}
	if err := e.client.Create(context.Background(), secret); err != nil {
		t.Fatal(err)
	}
	rec := get("root", "dev")
	want := apitypes.AgentInstall{Cluster: "dev", Token: "s3cret", TunnelAddress: "k12r.example.com:7443", CACert: string(e.ca.CertPEM)}
	if diff := cmp.Diff(want, decode[apitypes.AgentInstall](t, rec)); diff != "" {
		t.Fatalf("install (-want +got):\n%s", diff)
	}
	if ev, ok := e.audit.last(audit.TypeAgentTokenViewed); !ok || ev.Username != "root" || ev.Cluster != "dev" {
		t.Fatalf("audit = %+v", ev)
	}
}

func TestClusterAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var bob v1alpha1.User
	_ = e.client.Get(ctx, types.NamespacedName{Name: "bob"}, &bob)
	expired := metav1.NewTime(now.Add(-time.Hour))
	bob.Status.EffectivePermissions = []v1alpha1.EffectivePermission{{Cluster: "dev", RolePermission: "old", Source: "direct", ExpiresAt: &expired}}
	if err := e.client.Status().Update(ctx, &bob); err != nil {
		t.Fatal(err)
	}

	rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/dev/access", nil), "vera"))
	want := apitypes.ClusterAccessList{Items: []apitypes.ClusterAccess{{User: "alice", RolePermission: "dev-edit", Source: "group:devs"}}}
	if diff := cmp.Diff(want, decode[apitypes.ClusterAccessList](t, rec)); diff != "" {
		t.Fatalf("access (-want +got):\n%s", diff)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/dev/access", nil), "alice")); rec.Code != http.StatusForbidden {
		t.Fatalf("no role: %d", rec.Code)
	}
	if rec := e.do(asCert(httptest.NewRequest("GET", "/api/v1/clusters/ghost/access", nil), "vera")); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown cluster: %d", rec.Code)
	}
}
