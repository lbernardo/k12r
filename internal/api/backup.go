package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
	"github.com/lbernardo/k12r/internal/backup"
)

// BackupService is what the backup endpoints need; *backup.Service implements it.
type BackupService interface {
	Get(ctx context.Context) (apitypes.BackupSettings, error)
	Update(ctx context.Context, u apitypes.BackupUpdate) error
	Test(ctx context.Context, u *apitypes.BackupUpdate) error
	List(ctx context.Context) ([]apitypes.BackupObject, error)
	RunAsync(actor string) error
}

func (s *Server) backupAvailable(w http.ResponseWriter) bool {
	if s.cfg.Backup == nil {
		writeError(w, http.StatusServiceUnavailable, "backup_unavailable", "backups are not available")
		return false
	}
	return true
}

// backupError maps service errors to responses. Validation and storage errors
// are the admin's to fix, so their messages are returned; they never hold secrets.
func (s *Server) backupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, backup.ErrReadOnly):
		writeError(w, http.StatusConflict, "read_only", err.Error())
	case errors.Is(err, backup.ErrBusy):
		writeError(w, http.StatusConflict, "busy", err.Error())
	default:
		writeError(w, http.StatusUnprocessableEntity, "invalid_backup", err.Error())
	}
}

func (s *Server) handleBackupGet(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	if !s.backupAvailable(w) {
		return
	}
	v, err := s.cfg.Backup.Get(r.Context())
	if err != nil {
		s.cfg.Log.Error(err, "Failed to read backup settings")
		writeError(w, http.StatusInternalServerError, "internal", "could not read backup settings")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleBackupPut(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
	if !s.backupAvailable(w) {
		return
	}
	var u apitypes.BackupUpdate
	if !readJSON(w, r, &u) {
		return
	}
	if err := s.cfg.Backup.Update(r.Context(), u); err != nil {
		s.backupError(w, err)
		return
	}
	s.record(r, audit.TypeBackupConfigured, id.User.Name, http.StatusOK, map[string]any{"enabled": u.Enabled})
	s.handleBackupGet(w, r, id)
}

func (s *Server) handleBackupTest(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	if !s.backupAvailable(w) {
		return
	}
	var u apitypes.BackupUpdate
	if r.ContentLength != 0 && !readJSON(w, r, &u) {
		return
	}
	var arg *apitypes.BackupUpdate
	if r.ContentLength != 0 {
		arg = &u
	}
	if err := s.cfg.Backup.Test(r.Context(), arg); err != nil {
		s.backupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleBackupRun(w http.ResponseWriter, _ *http.Request, id *auth.Identity) {
	if !s.backupAvailable(w) {
		return
	}
	if err := s.cfg.Backup.RunAsync(id.User.Name); err != nil {
		s.backupError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
}

func (s *Server) handleBackupList(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
	if !s.backupAvailable(w) {
		return
	}
	objs, err := s.cfg.Backup.List(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "storage_error", "could not list backups: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, objs)
}
