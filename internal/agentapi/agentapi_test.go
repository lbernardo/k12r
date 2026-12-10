package agentapi_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lbernardo/k12r/internal/agentapi"
)

func clientFor(srv *httptest.Server) *http.Client {
	addr := srv.Listener.Addr().String()
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}}
}

func sampleObjects() []client.Object {
	return []client.Object{
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "k12r:a", Namespace: "team-a"}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "edit"}},
		&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "k12r:b"}},
		&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "k12r:b"}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "k12r:b"}},
	}
}

func TestFromObjectsAndBack(t *testing.T) {
	state, err := agentapi.FromObjects(sampleObjects())
	if err != nil {
		t.Fatal(err)
	}
	if state.Len() != 3 {
		t.Fatalf("Len = %d, want 3", state.Len())
	}

	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var decoded agentapi.DesiredState
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}

	var kinds []string
	for _, o := range decoded.Objects() {
		kinds = append(kinds, o.GetObjectKind().GroupVersionKind().Kind+"/"+o.GetName())
	}
	want := []string{"ClusterRole/k12r:b", "ClusterRoleBinding/k12r:b", "RoleBinding/k12r:a"}
	if diff := cmp.Diff(want, kinds); diff != "" {
		t.Fatalf("Objects mismatch (-want +got):\n%s", diff)
	}
}

func TestFromObjectsRejectsUnsupportedTypes(t *testing.T) {
	_, err := agentapi.FromObjects([]client.Object{&rbacv1.Role{}})
	if err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("expected unsupported type error, got %v", err)
	}
}

func TestClientHelpers(t *testing.T) {
	var got agentapi.DesiredState
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+agentapi.InfoPath, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(agentapi.Info{KubernetesVersion: "v1.36.0", AgentVersion: "test"})
	})
	mux.HandleFunc("PUT "+agentapi.RBACPath, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(agentapi.SyncResult{Applied: got.Len(), Errors: []string{"x"}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	hc := clientFor(srv)
	ctx := context.Background()

	info, err := agentapi.GetInfo(ctx, hc)
	if err != nil || info.KubernetesVersion != "v1.36.0" {
		t.Fatalf("GetInfo = %+v, %v", info, err)
	}

	state, _ := agentapi.FromObjects(sampleObjects())
	res, err := agentapi.PutRBAC(ctx, hc, state)
	if err != nil {
		t.Fatal(err)
	}
	if res.Applied != 3 || got.Len() != 3 || len(res.Errors) != 1 {
		t.Fatalf("unexpected result %+v (server got %d objects)", res, got.Len())
	}
}

func TestClientReportsHTTPErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	_, err := agentapi.GetInfo(context.Background(), clientFor(srv))
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected error containing body, got %v", err)
	}
}
