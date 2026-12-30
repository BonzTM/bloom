package http

import (
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type requesterResponse struct {
	AccountID string `json:"account_id"`
	Username  string `json:"username"`
}

type quotaAllowanceResponse struct {
	Limit      int `json:"limit"`
	Used       int `json:"used"`
	Remaining  int `json:"remaining"`
	PeriodDays int `json:"period_days"`
}

// requestAllowanceResponse leaves a side null when it has no limit.
type requestAllowanceResponse struct {
	Movies  *quotaAllowanceResponse `json:"movies"`
	Seasons *quotaAllowanceResponse `json:"seasons"`
}

func (s *Server) handleCancelRequest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !core.ValidID(id) {
		writeError(w, r, s.logger, core.ErrNotFound)
		return
	}
	account, _ := accountFrom(r.Context())
	item, err := s.requestService.Cancel(r.Context(), account.ID, id, hasPermission(r, core.PermissionRequestsApprove))
	if err != nil {
		s.emitRequestAudit(r, "request.cancel", "request:"+id, "", "", telemetry.AuditFailure)
		s.writeRequestError(w, r, err)
		return
	}
	s.emitRequestAudit(r, "request.cancel", "request:"+id, item.Kind, item.Title, telemetry.AuditSuccess)
	writeJSON(w, r, s.logger, http.StatusOK, requestDTO(item))
}

func (s *Server) handleCloseRequest(w http.ResponseWriter, r *http.Request) {
	id, body, ok := s.decodeDecision(w, r)
	if !ok {
		return
	}
	account, _ := accountFrom(r.Context())
	item, err := s.requestService.Close(
		r.Context(), account.ID, id, hasPermission(r, core.PermissionRequestsApprove), body.Reason,
	)
	if err != nil {
		s.emitRequestAudit(r, "request.close", "request:"+id, "", "", telemetry.AuditFailure)
		s.writeRequestError(w, r, err)
		return
	}
	s.emitRequestAudit(r, "request.close", "request:"+id, item.Kind, item.Title, telemetry.AuditSuccess)
	writeJSON(w, r, s.logger, http.StatusOK, requestDTO(item))
}

func (s *Server) handleDeleteRequest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !core.ValidID(id) {
		writeError(w, r, s.logger, core.ErrNotFound)
		return
	}
	account, _ := accountFrom(r.Context())
	item, err := s.requestService.Delete(r.Context(), account.ID, id, hasPermission(r, core.PermissionRequestsApprove))
	if err != nil {
		s.emitRequestAudit(r, "request.delete", "request:"+id, "", "", telemetry.AuditFailure)
		s.writeRequestError(w, r, err)
		return
	}
	s.emitRequestAudit(r, "request.delete", "request:"+id, item.Kind, item.Title, telemetry.AuditSuccess)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListRequesters(w http.ResponseWriter, r *http.Request) {
	requesters, err := s.requestService.Requesters(r.Context())
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, map[string]any{"items": mapDTOs(requesters, func(item core.Requester) requesterResponse {
		return requesterResponse{AccountID: item.AccountID, Username: item.Username}
	})})
}

func (s *Server) handleRequestAllowance(w http.ResponseWriter, r *http.Request) {
	account, _ := accountFrom(r.Context())
	allowance, err := s.requestService.Allowance(r.Context(), account.ID, hasPermission(r, core.PermissionRequestsApprove))
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, requestAllowanceResponse{
		Movies: quotaAllowanceDTO(allowance.Movies), Seasons: quotaAllowanceDTO(allowance.Seasons),
	})
}

func quotaAllowanceDTO(allowance *core.QuotaAllowance) *quotaAllowanceResponse {
	if allowance == nil {
		return nil
	}
	return &quotaAllowanceResponse{
		Limit: allowance.Limit, Used: allowance.Used, Remaining: allowance.Remaining,
		PeriodDays: int(allowance.Period / (24 * time.Hour)),
	}
}
