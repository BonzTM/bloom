package http

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/indexer/helper"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const indexerHelperRoute = "/api/v1/indexers/helper"

// indexerHelper manages the helper for bot checks. *helper.Service satisfies it.
type indexerHelper interface {
	Get(ctx context.Context) (core.IndexerHelper, error)
	Save(ctx context.Context, address string) (core.IndexerHelper, string, error)
	Remove(ctx context.Context) error
}

type indexerHelperRequest struct {
	Address string `json:"address"`
}

// indexerHelperResponse is empty while the helper is off.
type indexerHelperResponse struct {
	Helper *indexerHelperDTO `json:"helper,omitempty"`
	// Version is what the helper just said. Only a save asks it.
	Version string `json:"version,omitempty"`
}

type indexerHelperDTO struct {
	ID        string    `json:"id"`
	Address   string    `json:"address"`
	ChangedAt time.Time `json:"changed_at"`
}

func (s *Server) handleGetIndexerHelper(w http.ResponseWriter, r *http.Request) {
	stored, err := s.indexerHelper.Get(r.Context())
	switch {
	case errors.Is(err, core.ErrNotFound):
		writeJSON(w, r, s.logger, http.StatusOK, indexerHelperResponse{})
	case err != nil:
		writeError(w, r, s.logger, err)
	default:
		writeJSON(w, r, s.logger, http.StatusOK, indexerHelperResponse{Helper: new(indexerHelperDTO(stored))})
	}
}

func (s *Server) handleSaveIndexerHelper(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[indexerHelperRequest](s, w, r)
	if !ok {
		return
	}
	if err := setTransferDeadline(w, helper.CheckLimit()+moduleAnswerReserve, false); err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	saved, version, err := s.indexerHelper.Save(r.Context(), request.Address)
	s.auditIndexerHelper(r, "update", err)
	wrong, isField := errors.AsType[*core.InvalidArgumentError](err)
	switch {
	case err == nil:
		writeJSON(w, r, s.logger, http.StatusOK, indexerHelperResponse{Helper: new(indexerHelperDTO(saved)), Version: version})
	case r.Context().Err() != nil: // Nobody waits for the answer.
	case isField:
		s.writeValidation(w, r, []httputil.FieldError{{Field: wrong.Field, Code: wrong.Code, Message: wrong.Message}})
	default:
		writeError(w, r, s.logger, err)
	}
}

func (s *Server) handleRemoveIndexerHelper(w http.ResponseWriter, r *http.Request) {
	err := s.indexerHelper.Remove(r.Context())
	s.auditIndexerHelper(r, "delete", err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// auditIndexerHelper names the reason of a failure, and never the address.
func (s *Server) auditIndexerHelper(r *http.Request, action string, err error) {
	account, _ := accountFrom(r.Context())
	event := telemetry.AuditEvent{
		Actor: account.ID, Action: "indexer_helper." + action, Resource: "indexer_helper", Result: telemetry.AuditSuccess,
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if err != nil {
		event.Result, event.Reason = telemetry.AuditFailure, "failed"
		if reason := indexerHelperReason(err); reason != "" {
			event.Reason = reason
		}
	}
	s.emitAudit(r, event)
}

func indexerHelperReason(err error) string {
	if failed, ok := errors.AsType[*core.IndexerHelperError](err); ok {
		return string(failed.Reason)
	}
	return ""
}
