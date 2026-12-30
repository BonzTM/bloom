package http

import (
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type setPersonExpiryRequest struct {
	ExpiresAt *time.Time                 `json:"expires_at"`
	Action    core.MediaUserExpiryAction `json:"action"`
}

func (s *Server) handleSetPersonExpiry(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.personRef(w, r)
	if !ok {
		s.auditPerson(r, "media_user.expiry.set", ref, telemetry.AuditFailure, "invalid_input")
		return
	}
	request, ok := s.decodeSetPersonExpiry(w, r)
	if !ok {
		s.auditPerson(r, "media_user.expiry.set", ref, telemetry.AuditFailure, "invalid_input")
		return
	}
	account, _ := accountFrom(r.Context())
	err := s.people.SetExpiry(r.Context(), account.ID, ref, *request.ExpiresAt, request.Action)
	s.auditPersonOutcome(r, "media_user.expiry.set", ref, err)
	s.writePersonResult(w, r, err)
}

func (s *Server) decodeSetPersonExpiry(w http.ResponseWriter, r *http.Request) (setPersonExpiryRequest, bool) {
	request, ok := decodePersonBody[setPersonExpiryRequest](s, w, r)
	if !ok {
		return setPersonExpiryRequest{}, false
	}
	if request.Action == "" {
		request.Action = core.MediaUserExpiryDisable
	}
	fields := make([]httputil.FieldError, 0, 2)
	now := s.clockNow()
	if request.ExpiresAt == nil || !request.ExpiresAt.After(now) ||
		request.ExpiresAt.After(now.AddDate(0, 0, core.MaxMediaUserAccessDays)) {
		fields = append(fields, httputil.FieldError{
			Field: "expires_at", Code: "invalid", Message: "must be in the future and at most 3650 days away",
		})
	}
	if !request.Action.Valid() {
		fields = append(fields, httputil.FieldError{Field: "action", Code: "invalid", Message: "must be disable or delete"})
	}
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return setPersonExpiryRequest{}, false
	}
	return request, true
}

func (s *Server) handleClearPersonExpiry(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.personRef(w, r)
	if !ok {
		s.auditPerson(r, "media_user.expiry.clear", ref, telemetry.AuditFailure, "invalid_input")
		return
	}
	err := s.people.ClearExpiry(r.Context(), ref)
	s.auditPersonOutcome(r, "media_user.expiry.clear", ref, err)
	s.writePersonResult(w, r, err)
}
