package http

import (
	"context"
	"net/http"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// watchDeleter removes finished history rows for good.
type watchDeleter interface {
	Delete(ctx context.Context, watchIDs []string) (core.WatchDeletionResult, error)
}

type deleteWatchesRequest struct {
	WatchIDs []string `json:"watch_ids"`
}

type deleteWatchesResponse struct {
	Deleted     []string `json:"deleted"`
	StillActive []string `json:"still_active"`
	NotFound    []string `json:"not_found"`
}

func (s *Server) handleDeleteWatches(w http.ResponseWriter, r *http.Request) {
	if !loginContentTypeSupported(r.Header.Get("Content-Type")) {
		writeError(w, r, s.logger, errUnsupportedMediaType)
		return
	}
	request, err := httputil.DecodeJSON[deleteWatchesRequest](w, r, s.maxBodyBytes)
	if err != nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "body", Code: "invalid", Message: "must be one valid JSON object"}})
		return
	}
	if !validWatchIDs(request.WatchIDs) {
		s.writeValidation(w, r, []httputil.FieldError{{
			Field: "watch_ids", Code: "invalid", Message: "must be 1 through 100 distinct UUIDs",
		}})
		return
	}
	result, err := s.watchDeleter.Delete(r.Context(), request.WatchIDs)
	if err != nil {
		s.auditWatchDeletions(r, request.WatchIDs, telemetry.AuditFailure, "failed")
		writeError(w, r, s.logger, err)
		return
	}
	deleted := make([]string, 0, len(result.Deleted))
	for _, watch := range result.Deleted {
		deleted = append(deleted, watch.ID)
	}
	s.auditWatchDeletions(r, deleted, telemetry.AuditSuccess, "deleted")
	writeJSON(w, r, s.logger, http.StatusOK, deleteWatchesResponse{
		Deleted: deleted, StillActive: nonNilStrings(result.Active), NotFound: nonNilStrings(result.Missing),
	})
}

func validWatchIDs(ids []string) bool {
	if len(ids) < 1 || len(ids) > core.MaxWatchDeletions {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !core.ValidID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// auditWatchDeletions writes one event per watch, so a row can be traced by its
// own ID after it is gone.
func (s *Server) auditWatchDeletions(r *http.Request, ids []string, result telemetry.AuditResult, reason string) {
	for _, id := range ids {
		s.emitMediaServerAudit(r, "playback.watch.delete", watchResource(id), "", false, result, reason)
	}
}
