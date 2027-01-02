package http

import (
	"context"
	"encoding/base64"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// blockedMarks says which results of a search nobody may send. It knows none while the module
// downloaders is off.
type blockedMarks interface {
	BlockedFingerprints(ctx context.Context, fingerprints []string) ([]string, error)
}

type blockReleaseRequest struct {
	ReleaseID string `json:"release_id"`
}

type blockedReleaseResponse struct {
	ID       string               `json:"id"`
	Name     string               `json:"name"`
	SiteName string               `json:"site_name"`
	Protocol core.IndexerProtocol `json:"protocol"`
	// BlockedBy is empty after the deletion of the account.
	BlockedBy string    `json:"blocked_by,omitempty"`
	BlockedAt time.Time `json:"blocked_at"`
}

type blockedReleasesResponse struct {
	Items      []blockedReleaseResponse `json:"items"`
	NextCursor string                   `json:"next_cursor"`
}

func blockedReleaseDTO(release core.BlockedRelease) blockedReleaseResponse {
	return blockedReleaseResponse{
		ID: release.ID, Name: release.Name, SiteName: release.SiteName, Protocol: release.Protocol, BlockedBy: release.AccountName, BlockedAt: release.BlockedAt,
	}
}

func (s *Server) handleBlockDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	account, _ := accountFrom(r.Context())
	blocked, isNew, err := s.downloads.BlockDownload(r.Context(), account.ID, id)
	s.answerBlock(w, r, blocked, isNew, err)
}

func (s *Server) handleBlockRelease(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[blockReleaseRequest](s, w, r)
	if !ok {
		return
	}
	if request.ReleaseID == "" || len(request.ReleaseID) > maxReleaseID {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "release_id", Code: "invalid", Message: "must be the ID of a result"}})
		return
	}
	account, _ := accountFrom(r.Context())
	blocked, isNew, err := s.downloads.BlockFound(r.Context(), account.ID, request.ReleaseID)
	s.answerBlock(w, r, blocked, isNew, err)
}

func (s *Server) answerBlock(w http.ResponseWriter, r *http.Request, blocked core.BlockedRelease, isNew bool, err error) {
	status, reason := http.StatusCreated, ""
	if !isNew {
		status, reason = http.StatusOK, "already_blocked"
	}
	s.auditBlock(r, "block", blocked.ID, reason, err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, status, blockedReleaseDTO(blocked))
}

func (s *Server) handleUnblockRelease(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	err := s.downloads.Unblock(r.Context(), id)
	s.auditBlock(r, "unblock", id, "", err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) auditBlock(r *http.Request, action, id, reason string, err error) {
	account, _ := accountFrom(r.Context())
	event := telemetry.AuditEvent{
		Actor: account.ID, Action: "release." + action, Resource: "blocked_release:" + id, Result: telemetry.AuditSuccess, Reason: reason,
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if id == "" {
		event.Resource = "blocked_release:unresolved"
	}
	if err != nil {
		event.Result, event.Reason = telemetry.AuditFailure, downloadReason(err)
	}
	s.emitAudit(r, event)
}

func (s *Server) handleListBlockedReleases(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	pageSize, sizeErr := parseMediaServerPageSize(query["page_size"])
	var after *core.BlockedReleaseCursor
	var fields []httputil.FieldError
	if sizeErr != "" {
		fields = append(fields, httputil.FieldError{Field: "page_size", Code: "invalid", Message: sizeErr})
	}
	if raw := query.Get("cursor"); raw != "" {
		cursor, err := decodeRequestCursor(raw)
		if err != nil || len(query["cursor"]) > 1 {
			fields = append(fields, httputil.FieldError{Field: "cursor", Code: "invalid", Message: "must be the cursor of the page before"})
		} else {
			after = &core.BlockedReleaseCursor{BlockedAt: cursor.CreatedAt, ID: cursor.ID}
		}
	}
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	found, err := s.downloads.ListBlocked(r.Context(), after, pageSize+1)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := blockedReleasesResponse{Items: make([]blockedReleaseResponse, 0, len(found))}
	if len(found) > pageSize {
		found = found[:pageSize]
		response.NextCursor = blockedReleaseCursor(found[pageSize-1])
	}
	for _, release := range found {
		response.Items = append(response.Items, blockedReleaseDTO(release))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

// blockedReleaseCursor has the form that decodeRequestCursor reads.
func blockedReleaseCursor(last core.BlockedRelease) string {
	return base64.RawURLEncoding.EncodeToString([]byte(last.BlockedAt.Format(time.RFC3339Nano) + "|" + last.ID))
}

// markBlocked asks once for the whole page.
func (s *Server) markBlocked(ctx context.Context, releases []core.StoredRelease, answers []releaseResponse) error {
	prints := make([]string, len(releases))
	for index, release := range releases {
		prints[index] = release.Fingerprint
	}
	blocked, err := s.blockedMarks.BlockedFingerprints(ctx, prints)
	if err != nil {
		return err
	}
	isBlocked := make(map[string]bool, len(blocked))
	for _, fingerprint := range blocked {
		isBlocked[fingerprint] = true
	}
	for index, release := range releases {
		answers[index].Blocked = isBlocked[release.Fingerprint]
	}
	return nil
}
