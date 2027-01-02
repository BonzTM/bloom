package http

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	auditDownloadBackup = "backup.download"
	// backupRetryAfter is a guess: a backup of 1 GB takes a few seconds, and a slow
	// connection takes longer.
	backupRetryAfter = "60"
)

// backupWriter writes every record of one moment. It writes nothing when it cannot
// make a backup at all.
type backupWriter interface {
	WriteBackup(ctx context.Context, out io.Writer) error
}

// handleDownloadBackup sends one backup at a time, because each one keeps a snapshot of
// the database open until the last byte has left.
func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	select {
	case s.backupSlot <- struct{}{}:
		defer func() { <-s.backupSlot }()
	default:
		s.auditBackup(r, telemetry.AuditFailure, "overloaded")
		w.Header().Set("Retry-After", backupRetryAfter)
		writeError(w, r, s.logger, errAuthenticationBusy)
		return
	}
	if err := s.setExportWriteDeadline(w); err != nil {
		s.auditBackup(r, telemetry.AuditFailure, "failed")
		writeError(w, r, s.logger, fmt.Errorf("extend the deadline of a backup: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.importTransferTimeout)
	defer cancel()
	file := &backupResponse{writer: w, name: "bloom-backup-" + s.clock.Now().UTC().Format("2006-01-02T150405Z") + ".zip"}
	if err := s.backups.WriteBackup(ctx, file); err != nil {
		s.failBackup(w, r, file, err)
		return
	}
	s.auditBackup(r, telemetry.AuditSuccess, "downloaded")
}

// failBackup ends the connection when a part has left, so that no browser keeps it as a
// complete file.
func (s *Server) failBackup(w http.ResponseWriter, r *http.Request, file *backupResponse, err error) {
	s.auditBackup(r, telemetry.AuditFailure, "failed")
	if !file.begun {
		writeError(w, r, s.logger, err)
		return
	}
	s.logger.ErrorContext(r.Context(), "send a backup", "error", err)
	panic(http.ErrAbortHandler)
}

// backupResponse sends the headers with the first bytes. An error before them can then
// still have a status of its own.
type backupResponse struct {
	writer http.ResponseWriter
	name   string
	begun  bool
}

func (b *backupResponse) Write(data []byte) (int, error) {
	if !b.begun {
		b.begun = true
		header := b.writer.Header()
		header.Set("Content-Type", "application/zip")
		header.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, b.name))
		header.Set("Cache-Control", "no-store")
		b.writer.WriteHeader(http.StatusOK)
		if streamingSessionCommitFailed(b.writer) {
			return 0, errors.New("the session could not be stored")
		}
	}
	return b.writer.Write(data)
}

func (s *Server) auditBackup(r *http.Request, result telemetry.AuditResult, reason string) {
	s.emitImportAudit(r, auditDownloadBackup, "backup", result, reason)
}
