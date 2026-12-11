package api_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lbernardo/k12r/internal/api"
	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/backup"
)

type fakeBackup struct {
	view    apitypes.BackupSettings
	updated *apitypes.BackupUpdate
	err     error
	ran     string
}

func (f *fakeBackup) Get(context.Context) (apitypes.BackupSettings, error) { return f.view, nil }
func (f *fakeBackup) Update(_ context.Context, u apitypes.BackupUpdate) error {
	f.updated = &u
	return f.err
}
func (f *fakeBackup) Test(context.Context, *apitypes.BackupUpdate) error { return f.err }
func (f *fakeBackup) List(context.Context) ([]apitypes.BackupObject, error) {
	return []apitypes.BackupObject{{Key: "k", Status: "complete"}}, nil
}
func (f *fakeBackup) RunAsync(actor string) error { f.ran = actor; return f.err }

func TestBackupEndpoints(t *testing.T) {
	fb := &fakeBackup{view: apitypes.BackupSettings{Enabled: true, Retention: 7, SecretKey: true}}
	e := newEnv(t, func(c *api.Config) { c.Backup = fb })
	do := func(method, path, body, user string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
		return e.do(asCert(req, user))
	}

	rec := do("GET", "/api/v1/backup", "", "root")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "secretAccessKey\"") || !strings.Contains(rec.Body.String(), `"secretAccessKeySet":true`) {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	if rec := do("GET", "/api/v1/backup", "", "vera"); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d", rec.Code)
	}
	if rec := do("PUT", "/api/v1/backup", `{"enabled":true,"secretAccessKey":"topsecret","bogus":1}`, "root"); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown fields: %d", rec.Code)
	}
	rec = do("PUT", "/api/v1/backup", `{"enabled":true,"retention":3,"secretAccessKey":"topsecret"}`, "root")
	if rec.Code != 200 || fb.updated == nil || fb.updated.SecretAccessKey != "topsecret" || strings.Contains(rec.Body.String(), "topsecret") {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	if ev, ok := e.audit.last(audit.TypeBackupConfigured); !ok || strings.Contains(strings.Join(keys(ev.Details), ","), "secret") {
		t.Fatalf("configuration change not audited cleanly: %+v", ev)
	}
	if rec := do("POST", "/api/v1/backup/run", "", "root"); rec.Code != http.StatusAccepted || fb.ran != "root" {
		t.Fatalf("run: %d", rec.Code)
	}
	if rec := do("GET", "/api/v1/backup/objects", "", "root"); rec.Code != 200 {
		t.Fatalf("objects: %d", rec.Code)
	}
	fb.err = backup.ErrReadOnly
	if rec := do("PUT", "/api/v1/backup", `{}`, "root"); rec.Code != http.StatusConflict {
		t.Fatalf("read-only: %d", rec.Code)
	}
	fb.err = backup.ErrBusy
	if rec := do("POST", "/api/v1/backup/run", "", "root"); rec.Code != http.StatusConflict {
		t.Fatalf("busy: %d", rec.Code)
	}
	fb.err = context.DeadlineExceeded
	if rec := do("POST", "/api/v1/backup/test", `{"enabled":true}`, "root"); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("test failure: %d", rec.Code)
	}

	none := newEnv(t)
	if rec := none.do(asCert(httptest.NewRequest("GET", "/api/v1/backup", nil), "root")); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no service: %d", rec.Code)
	}
}

func keys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
