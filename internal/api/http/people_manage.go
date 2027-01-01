package http

import (
	"errors"
	"net/http"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/mediauser"
	"github.com/BonzTM/bloom/internal/telemetry"
)

type mediaUserLimitsBody struct {
	AllowDownloads     *bool  `json:"allow_downloads,omitempty"`
	AllowLiveTV        *bool  `json:"allow_live_tv,omitempty"`
	MaxActiveSessions  *int   `json:"max_active_sessions,omitempty"`
	RemoteBitrateLimit *int64 `json:"remote_bitrate_limit,omitempty"`
}

func (b mediaUserLimitsBody) limits() core.MediaUserLimits {
	return core.MediaUserLimits(b)
}

type updatePersonRequest struct {
	Disabled      *bool              `json:"disabled"`
	LibraryAccess *libraryAccessBody `json:"library_access"`
	mediaUserLimitsBody
}

func (r updatePersonRequest) change() core.MediaUserPolicyChange {
	change := core.MediaUserPolicyChange{Disabled: r.Disabled, Limits: r.limits()}
	if r.LibraryAccess != nil {
		change.Libraries = &core.MediaUserLibraryAccess{All: r.LibraryAccess.All, IDs: r.LibraryAccess.LibraryIDs}
	}
	return change
}

func (s *Server) handleUpdatePerson(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.personRef(w, r)
	if !ok {
		s.auditPerson(r, "media_user.update", ref, telemetry.AuditFailure, "invalid_input")
		return
	}
	change, ok := s.decodeUpdatePerson(w, r)
	if !ok {
		s.auditPerson(r, "media_user.update", ref, telemetry.AuditFailure, "invalid_input")
		return
	}
	if change.Disabled != nil && s.refusesAPIKey(w, r) {
		return // Whether somebody can sign in is not for a script (ADR 0017).
	}
	account, _ := accountFrom(r.Context())
	err := s.people.Update(r.Context(), account.ID, ref, change)
	for _, action := range personChangeActions(change) {
		s.auditPersonOutcome(r, action, ref, err)
	}
	if errors.Is(err, mediauser.ErrUnknownLibrary) {
		s.writeValidation(w, r, []httputil.FieldError{{
			Field: "library_access", Code: "invalid", Message: "must contain only libraries from this media server",
		}})
		return
	}
	s.writePersonResult(w, r, err)
}

// personChangeActions names each audited effect of one update.
func personChangeActions(change core.MediaUserPolicyChange) []string {
	actions := make([]string, 0, 3)
	if change.Disabled != nil {
		if *change.Disabled {
			actions = append(actions, "media_user.disable")
		} else {
			actions = append(actions, "media_user.enable")
		}
	}
	if change.Libraries != nil {
		actions = append(actions, "media_user.library_access.set")
	}
	if !change.Limits.Empty() {
		actions = append(actions, "media_user.limits.set")
	}
	return actions
}

func (s *Server) handleDeletePerson(w http.ResponseWriter, r *http.Request) {
	ref, ok := s.personRef(w, r)
	if !ok {
		s.auditPerson(r, "media_user.delete", ref, telemetry.AuditFailure, "invalid_input")
		return
	}
	account, _ := accountFrom(r.Context())
	err := s.people.Delete(r.Context(), account.ID, ref)
	s.auditPersonOutcome(r, "media_user.delete", ref, err)
	s.writePersonResult(w, r, err)
}

func (s *Server) writePersonResult(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		s.writeMediaServerError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) decodeUpdatePerson(w http.ResponseWriter, r *http.Request) (core.MediaUserPolicyChange, bool) {
	request, ok := decodePersonBody[updatePersonRequest](s, w, r)
	if !ok {
		return core.MediaUserPolicyChange{}, false
	}
	change := request.change()
	fields := make([]httputil.FieldError, 0, 2)
	if change.Empty() {
		fields = append(fields, httputil.FieldError{Field: "body", Code: "invalid", Message: "must change at least one value"})
	}
	if err := (core.MediaUserPolicyChange{Libraries: change.Libraries}).Validate(); err != nil {
		fields = append(fields, httputil.FieldError{
			Field: "library_access", Code: "invalid", Message: "must be all libraries or a list of distinct library ids",
		})
	}
	fields = append(fields, limitFieldErrors(change.Limits)...)
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return core.MediaUserPolicyChange{}, false
	}
	return change, true
}

func limitFieldErrors(limits core.MediaUserLimits) []httputil.FieldError {
	fields := make([]httputil.FieldError, 0, 2)
	if err := (core.MediaUserLimits{MaxActiveSessions: limits.MaxActiveSessions}).Validate(); err != nil {
		fields = append(fields, httputil.FieldError{
			Field: "max_active_sessions", Code: "invalid", Message: "must be 0 through 100",
		})
	}
	if err := (core.MediaUserLimits{RemoteBitrateLimit: limits.RemoteBitrateLimit}).Validate(); err != nil {
		fields = append(fields, httputil.FieldError{
			Field: "remote_bitrate_limit", Code: "invalid", Message: "must be 0 or 64000 through 2147483647 bits per second",
		})
	}
	return fields
}

func decodePersonBody[T any](s *Server, w http.ResponseWriter, r *http.Request) (T, bool) {
	var empty T
	if !loginContentTypeSupported(r.Header.Get("Content-Type")) {
		writeError(w, r, s.logger, errUnsupportedMediaType)
		return empty, false
	}
	request, err := httputil.DecodeJSON[T](w, r, s.maxBodyBytes)
	if err != nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "body", Code: "invalid", Message: "must be one valid JSON object"}})
		return empty, false
	}
	return request, true
}

func (s *Server) personRef(w http.ResponseWriter, r *http.Request) (mediauser.Ref, bool) {
	serverID, ok := accountMediaPathID(w, r, s, "media_server_id")
	if !ok {
		return mediauser.Ref{}, false
	}
	userID := r.PathValue("media_user_id")
	if !core.ValidMediaItemID(userID) {
		s.writeValidation(w, r, []httputil.FieldError{{
			Field: "media_user_id", Code: "invalid", Message: "must be a media-server user id",
		}})
		return mediauser.Ref{}, false
	}
	return mediauser.Ref{ServerID: serverID, UserID: userID}, true
}

func (s *Server) auditPersonOutcome(r *http.Request, action string, ref mediauser.Ref, err error) {
	if err == nil {
		s.auditPerson(r, action, ref, telemetry.AuditSuccess, "applied")
		return
	}
	result := telemetry.AuditFailure
	if errors.Is(err, core.ErrMediaUserAdministrator) || errors.Is(err, core.ErrForbidden) ||
		errors.Is(err, core.ErrPermissionNotHeld) || errors.Is(err, core.ErrLastRoleAdministrator) {
		result = telemetry.AuditDenied
	}
	s.auditPerson(r, action, ref, result, personFailureReason(err))
}

func (s *Server) auditPerson(
	r *http.Request, action string, ref mediauser.Ref, result telemetry.AuditResult, reason string,
) {
	resource := "media_user:unresolved"
	if ref != (mediauser.Ref{}) {
		resource = mediauser.AuditResource(ref)
	}
	account, authenticated := accountFrom(r.Context())
	actor := account.ID
	if !authenticated {
		actor = "anonymous"
	}
	err := s.audit.Emit(r.Context(), telemetry.AuditEvent{
		Actor: actor, Action: action, Resource: resource, Result: result, Reason: reason,
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	})
	if err != nil {
		s.auditFailureMetrics.IncAuditWriteFailure()
		s.logger.ErrorContext(r.Context(), "write audit event", "error", err, "action", action)
	}
}

func personFailureReason(err error) string {
	switch {
	case errors.Is(err, core.ErrMediaUserAdministrator):
		return "administrator"
	case errors.Is(err, core.ErrPermissionNotHeld):
		return "permission_not_held"
	case errors.Is(err, core.ErrLastRoleAdministrator):
		return "last_role_administrator"
	case errors.Is(err, core.ErrForbidden):
		return "forbidden"
	case errors.Is(err, core.ErrPasswordResetUnavailable):
		return "unavailable"
	case errors.Is(err, core.ErrMediaUserRemovalUnconfirmed):
		return "not_confirmed"
	case errors.Is(err, core.ErrMediaUserLibrariesBlocked):
		return "libraries_blocked"
	case isMediaServerErrorKind(err, core.MediaServerSaturated):
		return "busy"
	case errors.Is(err, core.ErrMediaUserManagementUnsupported):
		return "unsupported"
	case isMediaServerError(err):
		return "media_server_failure"
	case errors.Is(err, core.ErrNotFound):
		return "not_found"
	case errors.Is(err, core.ErrInvalidArgument):
		return "invalid_input"
	case errors.Is(err, core.ErrMediaUserExpiryLeased):
		return "expiry_in_progress"
	default:
		return "internal_error"
	}
}
