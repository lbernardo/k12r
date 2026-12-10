package agent_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lbernardo/k12r/internal/agent"
	"github.com/lbernardo/k12r/internal/agentapi"
)

type fakeApplier struct{ got agentapi.DesiredState }

func (f *fakeApplier) Apply(_ context.Context, s agentapi.DesiredState) agentapi.SyncResult {
	f.got = s
	return agentapi.SyncResult{Applied: s.Len()}
}

func TestHandler(t *testing.T) {
	fa := &fakeApplier{}
	infoErr := error(nil)
	h := agent.NewHandler(fa, func(context.Context) (agentapi.Info, error) {
		return agentapi.Info{KubernetesVersion: "v1.36.0", AgentVersion: "test"}, infoErr
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, agentapi.InfoPath, nil))
	var info agentapi.Info
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.AgentVersion != "test" {
		t.Fatalf("GET info: %d %s", rec.Code, rec.Body)
	}

	state := agentapi.DesiredState{ClusterRoles: []rbacv1.ClusterRole{{ObjectMeta: metav1.ObjectMeta{Name: "k12r:x"}}}}
	raw, _ := json.Marshal(state)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, agentapi.RBACPath, bytes.NewReader(raw)))
	var res agentapi.SyncResult
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil || res.Applied != 1 || fa.got.Len() != 1 {
		t.Fatalf("PUT rbac: %d %s", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, agentapi.RBACPath, bytes.NewReader([]byte("{"))))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid JSON: got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, agentapi.RBACPath, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE: got %d", rec.Code)
	}

	infoErr = errors.New("apiserver down")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, agentapi.InfoPath, nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("info error: got %d", rec.Code)
	}
}
