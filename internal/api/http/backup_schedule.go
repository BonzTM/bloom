package http

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const auditConfirmBackupDirectory = "backup.confirm_directory"

// backupStatus tells how the daily backups go. *backup.StatusReader satisfies it.
type backupStatus interface {
	Status(ctx context.Context) (core.BackupStatus, error)
	ConfirmDirectory(ctx context.Context, seen core.BackupConfirmation) error
}

type goodBackupResponse struct {
	At      time.Time `json:"at"`
	Bytes   int64     `json:"bytes"`
	Missing bool      `json:"missing"`
}

type backupFailureResponse struct {
	Reason  core.BackupFailure `json:"reason"`
	At      *time.Time         `json:"at,omitempty"`
	RetryAt *time.Time         `json:"retry_at,omitempty"`
}

// leftoverFilesResponse is about old files that Bloom could not remove.
type leftoverFilesResponse struct {
	Count  int                `json:"count"`
	Reason core.BackupFailure `json:"reason"`
}

// backupConfirmation goes out with the state that it is about, and comes back unchanged.
type backupConfirmation struct {
	Series   string    `json:"series"`
	FailedAt time.Time `json:"failed_at"`
}

type backupScheduleResponse struct {
	Enabled       bool                   `json:"enabled"`
	StartedAt     *time.Time             `json:"started_at,omitempty"`
	LastGood      *goodBackupResponse    `json:"last_good,omitempty"`
	Overdue       bool                   `json:"overdue"`
	Failure       *backupFailureResponse `json:"failure,omitempty"`
	Confirmation  *backupConfirmation    `json:"confirmation,omitempty"`
	LeftoverFiles *leftoverFilesResponse `json:"leftover_files,omitempty"`
}

func newBackupScheduleResponse(status core.BackupStatus) backupScheduleResponse {
	response := backupScheduleResponse{
		Enabled: status.Enabled, StartedAt: status.StartedAt, Overdue: status.Overdue,
	}
	if status.LastGood != nil {
		response.LastGood = &goodBackupResponse{At: status.LastGood.At, Bytes: status.LastGood.Size, Missing: status.LastGood.Missing}
	}
	if status.Failure != "" {
		response.Failure = &backupFailureResponse{Reason: status.Failure, At: status.FailedAt, RetryAt: status.RetryAt}
	}
	if status.Confirmation != nil {
		confirmation := backupConfirmation(*status.Confirmation)
		response.Confirmation = &confirmation
	}
	if status.Leftovers > 0 {
		response.LeftoverFiles = &leftoverFilesResponse{Count: status.Leftovers, Reason: status.LeftoverReason}
	}
	return response
}

func (s *Server) handleBackupSchedule(w http.ResponseWriter, r *http.Request) {
	status, err := s.backupStatus.Status(r.Context())
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, newBackupScheduleResponse(status))
}

// handleConfirmBackupDirectory accepts only the state that the person saw. An old page must
// not confirm a later failure.
func (s *Server) handleConfirmBackupDirectory(w http.ResponseWriter, r *http.Request) {
	seen, ok := decodeRequest[backupConfirmation](s, w, r)
	if !ok {
		return
	}
	if seen.Series == "" || seen.FailedAt.IsZero() {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "body", Code: "required", Message: "must be the confirmation from the schedule"}})
		return
	}
	err := s.backupStatus.ConfirmDirectory(r.Context(), core.BackupConfirmation(seen))
	if err != nil {
		reason := "failed"
		if errors.Is(err, core.ErrBackupDirectoryChanged) {
			reason = codeBackupDirectoryChanged
		}
		s.emitImportAudit(r, auditConfirmBackupDirectory, "backup", telemetry.AuditFailure, reason)
		writeError(w, r, s.logger, err)
		return
	}
	s.emitImportAudit(r, auditConfirmBackupDirectory, "backup", telemetry.AuditSuccess, "changed")
	s.handleBackupSchedule(w, r)
}
