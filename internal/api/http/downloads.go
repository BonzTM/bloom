package http

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/downloader/queue"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// downloads does what a person asks for. *queue.Desk satisfies it.
type downloads interface {
	Send(ctx context.Context, accountID, releaseID, clientID string) (core.Download, bool, error)
	SendAgain(ctx context.Context, accountID, id string) (core.Download, error)
	Retry(ctx context.Context, accountID, id string) (core.Download, error)
	GiveUp(ctx context.Context, id string) (core.Download, error)
	Handle(ctx context.Context, id string) (core.Download, error)
	BlockDownload(ctx context.Context, accountID, id string) (core.BlockedRelease, bool, error)
	BlockFound(ctx context.Context, accountID, releaseID string) (core.BlockedRelease, bool, error)
	Unblock(ctx context.Context, id string) error
	ListBlocked(ctx context.Context, after *core.BlockedReleaseCursor, pageSize int) ([]core.BlockedRelease, error)
	Get(ctx context.Context, id string) (core.Download, error)
	List(ctx context.Context, filter core.DownloadFilter) ([]core.Download, error)
}

type sendDownloadRequest struct {
	ReleaseID string `json:"release_id"`
	ClientID  string `json:"client_id"`
}

type downloadResponse struct {
	ID     string             `json:"id"`
	Phase  core.DownloadPhase `json:"phase"`
	Reason string             `json:"reason,omitempty"`
	// SentBy is empty after the deletion of the account.
	SentBy   string              `json:"sent_by,omitempty"`
	Client   downloadClientOfOne `json:"client"`
	Category string              `json:"category"`
	// JobName is what to look for at the client.
	JobName   string                  `json:"job_name"`
	Release   downloadReleaseResponse `json:"release"`
	Title     *core.DownloadSubject   `json:"title,omitempty"`
	Job       *downloadJobResponse    `json:"job,omitempty"`
	NextTryAt *time.Time              `json:"next_try_at,omitempty"`
	// SentAt is when the call began that can have made the job.
	SentAt *time.Time `json:"sent_at,omitempty"`
	// Stalled says that it downloads, and no byte came for the time of its client.
	Stalled bool `json:"stalled,omitempty"`
	// IdleSeconds is how long it downloaded without a byte.
	IdleSeconds int64 `json:"idle_seconds,omitempty"`
	// LastByteAt is absent while no byte came at all.
	LastByteAt *time.Time `json:"last_byte_at,omitempty"`
	// EndedAt is when Bloom saw that the client was done with it.
	EndedAt *time.Time `json:"ended_at,omitempty"`
	// Leftover says that it finished long ago, and nobody dealt with its files.
	Leftover  bool       `json:"leftover,omitempty"`
	HandledAt *time.Time `json:"handled_at,omitempty"`
	// HandledHow is absent before that. Bloom itself handles one that it paused, and a retry the
	// one that it sends once more.
	HandledHow core.DownloadHandling `json:"handled_how,omitempty"`
	// RemovedAt is when Bloom took the job out of its client. Its files are there.
	RemovedAt *time.Time `json:"removed_at,omitempty"`
	// FilesUnclear says that nobody knows whether the files were deleted with it.
	FilesUnclear bool `json:"files_unclear,omitempty"`
	// FilesGone is files_deleted or files_trashed, also after a retry.
	FilesGone core.DownloadHandling `json:"files_gone,omitempty"`
	// Removal is one without an answer.
	Removal *downloadRemovalResponse `json:"removal,omitempty"`
	// Retry says for a failed or missing one whether it can be sent once more, or why not.
	Retry core.DownloadRetry `json:"retry,omitempty"`
	// Blocked says that nobody may send the release now.
	Blocked bool `json:"blocked,omitempty"`
	// MissingSince is the first look without the job, once it is missing.
	MissingSince *time.Time `json:"missing_since,omitempty"`
	Replaces     string     `json:"replaces,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type downloadClientOfOne struct {
	ID      string                  `json:"id"`
	Name    string                  `json:"name"`
	Kind    core.DownloadClientKind `json:"kind"`
	Removed bool                    `json:"removed"`
}

type downloadReleaseResponse struct {
	Name     string               `json:"name"`
	SiteName string               `json:"site_name"`
	Protocol core.IndexerProtocol `json:"protocol"`
	Size     int64                `json:"size,omitempty"`
}

// downloadJobResponse is what the client said the last time. Problem is why it could not be
// read then.
type downloadJobResponse struct {
	State       core.DownloadState `json:"state"`
	ClientState string             `json:"client_state,omitempty"`
	Size        int64              `json:"size,omitempty"`
	Left        int64              `json:"left"`
	Location    string             `json:"location,omitempty"`
	Failure     string             `json:"failure,omitempty"`
	EndedAt     *time.Time         `json:"ended_at,omitempty"`
	Problem     core.DownloadSkip  `json:"problem,omitempty"`
	SeenAt      time.Time          `json:"seen_at"`
}

type downloadsResponse struct {
	Items      []downloadResponse `json:"items"`
	NextCursor string             `json:"next_cursor"`
}

type downloadTargetResponse struct {
	ID       string                  `json:"id"`
	Name     string                  `json:"name"`
	Kind     core.DownloadClientKind `json:"kind"`
	Protocol core.IndexerProtocol    `json:"protocol"`
}

type downloadTargetsResponse struct {
	Items      []downloadTargetResponse `json:"items"`
	NextCursor string                   `json:"next_cursor"`
}

func downloadDTO(download core.Download, now time.Time) downloadResponse {
	release := download.Release
	response := downloadResponse{
		ID: download.ID, Phase: download.Phase, Reason: download.Reason, SentBy: download.AccountName,
		Client:   downloadClientOfOne{ID: download.ClientID, Name: download.ClientName, Kind: download.ClientKind, Removed: download.ClientGone},
		JobName:  downloader.JobName(download.ClientKind, release.Name, download.Mark),
		Category: download.Category, Replaces: download.Replaces, Retry: download.Retry(), Blocked: download.Blocked, HandledHow: download.HandledHow, CreatedAt: download.CreatedAt, UpdatedAt: download.UpdatedAt,
		Release: downloadReleaseResponse{Name: release.Name, SiteName: release.SiteName, Protocol: release.Protocol, Size: release.Size},
	}
	if release.Title != (core.DownloadSubject{}) {
		response.Title = &release.Title
	}
	if download.Phase == core.DownloadWaiting {
		response.NextTryAt = &download.NextTryAt
	}
	if !download.IntentAt.IsZero() {
		response.SentAt = &download.IntentAt
	}
	if response.Stalled = download.Stalled(); !download.ByteAt.IsZero() {
		response.LastByteAt = &download.ByteAt
	}
	response.IdleSeconds = int64(download.Idle / time.Second)
	if response.Leftover = download.Leftover(now); !download.EndedAt.IsZero() {
		response.EndedAt = &download.EndedAt
	}
	if !download.HandledAt.IsZero() {
		response.HandledAt, response.HandledHow = &download.HandledAt, download.HandledHow
	}
	if response.Removal = downloadRemovalDTO(download, now); !download.RemovedAt.IsZero() {
		response.RemovedAt, response.FilesUnclear, response.FilesGone = &download.RemovedAt, download.FilesUnclear, download.FilesGone
	}
	if download.Missing {
		response.MissingSince = &download.AbsentSince
	}
	if look := download.Look; !look.At.IsZero() {
		response.Job = &downloadJobResponse{
			State: look.State, ClientState: look.ClientState, Size: look.Size, Left: look.Left, Location: look.Location,
			Failure: look.Failure, EndedAt: look.EndedAt, Problem: look.Skipped, SeenAt: look.At,
		}
	}
	return response
}

func (s *Server) handleSendDownload(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[sendDownloadRequest](s, w, r)
	if !ok {
		return
	}
	var fields []httputil.FieldError
	if request.ReleaseID == "" || len(request.ReleaseID) > maxReleaseID {
		fields = append(fields, httputil.FieldError{Field: "release_id", Code: "invalid", Message: "must be the ID of a result"})
	}
	if !core.ValidID(request.ClientID) {
		fields = append(fields, httputil.FieldError{Field: "client_id", Code: "invalid", Message: "must be a valid UUID"})
	}
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	account, _ := accountFrom(r.Context())
	download, created, err := s.downloads.Send(r.Context(), account.ID, request.ReleaseID, request.ClientID)
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	s.answerDownload(w, r, "send", download.ID, status, download, err)
}

// codeOtherProtocol is the code of a field: the client takes another kind of release.
const codeOtherProtocol = "other_protocol"

// maxReleaseID is longer than every ID of a result.
const maxReleaseID = 100

func (s *Server) handleSendDownloadAgain(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	account, _ := accountFrom(r.Context())
	download, err := s.downloads.SendAgain(r.Context(), account.ID, id)
	s.answerDownload(w, r, "send_again", id, http.StatusCreated, download, err)
}

func (s *Server) handleRetryDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	account, _ := accountFrom(r.Context())
	download, err := s.downloads.Retry(r.Context(), account.ID, id)
	s.answerDownload(w, r, "retry", id, http.StatusCreated, download, err)
}

func (s *Server) handleGiveUpDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	download, err := s.downloads.GiveUp(r.Context(), id)
	s.answerDownload(w, r, "give_up", id, http.StatusOK, download, err)
}

func (s *Server) handleHandledDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	download, err := s.downloads.Handle(r.Context(), id)
	s.answerDownload(w, r, "handled", id, http.StatusOK, download, err)
}

// answerDownload ends a route that changes something, with a line in the security log.
func (s *Server) answerDownload(w http.ResponseWriter, r *http.Request, action, id string, status int, download core.Download, err error) {
	reason := ""
	switch {
	case err != nil:
		reason = downloadReason(err)
	case status == http.StatusOK && action == "send": // It is the download of an earlier send.
		reason = "already_open"
	}
	s.auditDownload(r, action, id, err != nil, reason)
	switch {
	case errors.Is(err, queue.ErrOtherProtocol):
		s.writeValidation(w, r, []httputil.FieldError{{Field: "client_id", Code: codeOtherProtocol, Message: "must be a client that takes this kind of release"}})
	case err != nil:
		writeError(w, r, s.logger, err)
	default:
		writeJSON(w, r, s.logger, status, downloadDTO(download, s.clock.Now()))
	}
}

func (s *Server) auditDownload(r *http.Request, action, id string, failed bool, reason string) {
	account, _ := accountFrom(r.Context())
	event := telemetry.AuditEvent{
		Actor: account.ID, Action: "download." + action, Resource: "download:" + id, Result: telemetry.AuditSuccess, Reason: reason,
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if id == "" {
		event.Resource = "download:unresolved"
	}
	if failed {
		event.Result = telemetry.AuditFailure
	}
	s.emitAudit(r, event)
}

// downloadReason is the code that the person gets as the answer.
func downloadReason(err error) string {
	if errors.Is(err, queue.ErrOtherProtocol) {
		return codeOtherProtocol
	}
	_, code := errorClass(err)
	return code
}

func (s *Server) handleGetDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	download, err := s.downloads.Get(r.Context(), id)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, downloadDTO(download, s.clock.Now()))
}

func (s *Server) handleListDownloads(w http.ResponseWriter, r *http.Request) {
	filter, fields := downloadFilter(r)
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	pageSize := filter.PageSize
	filter.PageSize++
	found, err := s.downloads.List(r.Context(), filter)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := downloadsResponse{Items: make([]downloadResponse, 0, len(found))}
	if len(found) > pageSize {
		found = found[:pageSize]
		response.NextCursor = found[pageSize-1].ID
	}
	for _, download := range found {
		response.Items = append(response.Items, downloadDTO(download, s.clock.Now()))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

// downloadFilter reads the query. The cursor is the ID of the last download of a page.
func downloadFilter(r *http.Request) (core.DownloadFilter, []httputil.FieldError) {
	query := r.URL.Query()
	var fields []httputil.FieldError
	pageSize, sizeErr := parseMediaServerPageSize(query["page_size"])
	if sizeErr != "" {
		fields = append(fields, httputil.FieldError{Field: "page_size", Code: "invalid", Message: sizeErr})
	}
	filter := core.DownloadFilter{Phase: core.DownloadPhase(query.Get("phase")), AfterID: query.Get("cursor"), PageSize: pageSize}
	if len(query["phase"]) > 1 || filter.Phase != "" && !filter.Phase.Valid() {
		fields = append(fields, httputil.FieldError{Field: "phase", Code: "invalid", Message: "must be one phase of a download"})
	}
	filter.View = core.DownloadView(query.Get("view"))
	if len(query["view"]) > 1 || filter.View != "" && !filter.View.Valid() {
		fields = append(fields, httputil.FieldError{Field: "view", Code: "invalid", Message: "must be attention, running, or ended"})
	}
	if len(query["cursor"]) > 1 || filter.AfterID != "" && !core.ValidID(filter.AfterID) {
		fields = append(fields, httputil.FieldError{Field: "cursor", Code: "invalid", Message: "must be the cursor of the page before"})
	}
	return filter, fields
}

// handleListDownloadTargets is for somebody who sends and may not see the settings.
func (s *Server) handleListDownloadTargets(w http.ResponseWriter, r *http.Request) {
	after, pageSize, fields := mediaServerPageParams(r)
	if len(fields) != 0 {
		s.writeValidation(w, r, fields)
		return
	}
	clients, err := s.downloadClients.List(r.Context(), after, pageSize+1)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	clients, next := namePage(clients, pageSize, func(client core.RegisteredDownloadClient) string { return client.Name })
	response := downloadTargetsResponse{Items: make([]downloadTargetResponse, 0, len(clients)), NextCursor: next}
	for _, client := range clients {
		protocol := core.IndexerNewznab
		if client.Kind.Takes(core.IndexerTorznab) {
			protocol = core.IndexerTorznab
		}
		response.Items = append(response.Items, downloadTargetResponse{ID: client.ID, Name: client.Name, Kind: client.Kind, Protocol: protocol})
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}
