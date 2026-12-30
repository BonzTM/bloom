package http

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/mediauser"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type createPasswordResetResponse struct {
	ResetPath string    `json:"reset_path"`
	ExpiresAt time.Time `json:"expires_at"`
}

type passwordResetPreviewResponse struct {
	MediaServerName string `json:"media_server_name"`
	MediaServerURL  string `json:"media_server_url,omitempty"`
	Username        string `json:"username"`
	PasswordRule    string `json:"password_rule"`
}

type redeemPasswordResetRequest struct {
	Password string `json:"password"`
}

const (
	auditResetCreate = "media_user.password_reset.create"
	auditResetRedeem = "media_user.password_reset.redeem"
)

func (s *Server) handleCreatePasswordReset(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.personRef(w, r)
	if !ok {
		s.auditPerson(r, auditResetCreate, ref, telemetry.AuditFailure, "invalid_input")
		return
	}
	account, _ := accountFrom(r.Context())
	created, err := s.people.CreatePasswordReset(r.Context(), ref, s.sessionProof(r.Context(), account))
	s.auditPersonOutcome(r, auditResetCreate, ref, err)
	if err != nil {
		s.writeMediaServerError(w, r, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusCreated, createPasswordResetResponse{
		ResetPath: "/reset/" + created.Code, ExpiresAt: created.ExpiresAt,
	})
}

func (s *Server) handlePreviewPasswordReset(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if !s.allowPasswordReset(w, r, code) {
		return
	}
	preview, err := s.people.PreviewPasswordReset(r.Context(), code)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, passwordResetPreviewResponse{
		MediaServerName: preview.ServerName, MediaServerURL: preview.ServerURL, Username: preview.Username, PasswordRule: passwordRule,
	})
}

func (s *Server) handleRedeemPasswordReset(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if !s.allowPasswordReset(w, r, code) {
		s.auditPerson(r, auditResetRedeem, mediauser.Ref{}, telemetry.AuditFailure, "rate_limited")
		return
	}
	request, ok := s.decodeRedeemPasswordReset(w, r)
	if !ok {
		s.auditPerson(r, auditResetRedeem, mediauser.Ref{}, telemetry.AuditFailure, "invalid_input")
		return
	}
	select {
	case s.resetSlots <- struct{}{}:
		defer func() { <-s.resetSlots }()
	default:
		s.auditPerson(r, auditResetRedeem, mediauser.Ref{}, telemetry.AuditFailure, "overloaded")
		w.Header().Set("Retry-After", "1")
		writeError(w, r, s.logger, errAuthenticationBusy)
		return
	}
	ref, err := s.people.RedeemPasswordReset(r.Context(), code, request.Password)
	s.auditPersonOutcome(r, auditResetRedeem, ref, err)
	if errors.Is(err, core.ErrPasswordResetUnavailable) {
		// Only the sentinel goes on: why this link died stays in the audit trail.
		err = core.ErrPasswordResetUnavailable
	}
	s.writePersonResult(w, r, err)
}

func (s *Server) decodeRedeemPasswordReset(
	w http.ResponseWriter, r *http.Request,
) (redeemPasswordResetRequest, bool) {
	request, ok := decodePersonBody[redeemPasswordResetRequest](s, w, r)
	if !ok {
		return redeemPasswordResetRequest{}, false
	}
	if err := core.ValidateNewPassword(request.Password); err != nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "password", Code: "invalid", Message: passwordRule}})
		return redeemPasswordResetRequest{}, false
	}
	return request, true
}

// allowPasswordReset bounds attempts per client address and per code, with the
// same settings that bound sign-in and invite acceptance.
func (s *Server) allowPasswordReset(w http.ResponseWriter, r *http.Request, code string) bool {
	digest := sha256.Sum256([]byte(code))
	allowed, retry := s.resetLimiter.allow(
		"reset-ip:"+clientIP(r, s.trustedProxyCIDRs), "reset-code:"+hex.EncodeToString(digest[:]),
	)
	if allowed {
		return true
	}
	seconds := max(1, int((retry+time.Second-1)/time.Second))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeError(w, r, s.logger, errRateLimited)
	return false
}
