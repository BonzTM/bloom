package http

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader/registry"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/outbound"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// downloadClients manages the download clients. *registry.Service satisfies it.
type downloadClients interface {
	List(ctx context.Context, afterNameKey string, pageSize int) ([]core.RegisteredDownloadClient, error)
	Check(ctx context.Context, id string, settings registry.Settings) (core.DownloadClientInfo, error)
	Create(ctx context.Context, settings registry.Settings) (core.RegisteredDownloadClient, error)
	Update(ctx context.Context, id string, revision int64, settings registry.Settings) (core.RegisteredDownloadClient, error)
	Delete(ctx context.Context, id string) error
	Test(ctx context.Context, id string) (core.DownloadClientInfo, error)
}

type downloadClientRequest struct {
	Kind       core.DownloadClientKind `json:"kind"`
	Name       string                  `json:"name"`
	Address    string                  `json:"address"`
	Username   string                  `json:"username"`
	Credential credentialChange        `json:"credential"`
	Category   string                  `json:"category"`
	// StalledAfterMinutes is absent from a caller that does not know it. Then it stays.
	StalledAfterMinutes *int64 `json:"stalled_after_minutes"`
	// Revision is the one that the caller saw. Only a change has it.
	Revision *int64 `json:"revision"`
}

// downloadClientCheckRequest can name a stored client, whose credential an empty one means.
type downloadClientCheckRequest struct {
	downloadClientRequest

	ID string `json:"id"`
}

type downloadClientResponse struct {
	ID                  string                  `json:"id"`
	Kind                core.DownloadClientKind `json:"kind"`
	Name                string                  `json:"name"`
	Address             string                  `json:"address"`
	Username            string                  `json:"username"`
	HasCredential       bool                    `json:"has_credential"`
	Category            string                  `json:"category"`
	LoginRefused        bool                    `json:"login_refused"`
	StalledAfterMinutes int64                   `json:"stalled_after_minutes"`
	Revision            int64                   `json:"revision"`
	CreatedAt           time.Time               `json:"created_at"`
	UpdatedAt           time.Time               `json:"updated_at"`
}

type downloadClientsResponse struct {
	Items      []downloadClientResponse `json:"items"`
	NextCursor string                   `json:"next_cursor"`
}

// downloadClientCheckResponse is what a client says about itself.
type downloadClientCheckResponse struct {
	Version    string                    `json:"version"`
	Categories []string                  `json:"categories"`
	Refuses    core.DownloadClientReason `json:"refuses,omitempty"`
}

func downloadClientDTO(client core.RegisteredDownloadClient) downloadClientResponse {
	return downloadClientResponse{
		ID: client.ID, Kind: client.Kind, Name: client.Name, Address: client.Address, Username: client.Username,
		HasCredential: client.HasCredential, Category: client.Category, LoginRefused: client.LoginRefused,
		StalledAfterMinutes: int64(client.StalledAfter / time.Minute),
		Revision:            client.Revision, CreatedAt: client.CreatedAt, UpdatedAt: client.UpdatedAt,
	}
}

func downloadClientCheckDTO(info core.DownloadClientInfo) downloadClientCheckResponse {
	categories := info.Categories
	if categories == nil {
		categories = []string{}
	}
	return downloadClientCheckResponse{Version: info.Version, Categories: categories, Refuses: info.Refuses}
}

func (request downloadClientRequest) settings() registry.Settings {
	var stalledAfter *time.Duration
	if minutes := request.StalledAfterMinutes; minutes != nil {
		// Larger than every allowed one, and small enough for a duration.
		stalledAfter = new(time.Duration(min(max(*minutes, 0), 1<<20)) * time.Minute)
	}
	return registry.Settings{
		StalledAfter: stalledAfter,
		Kind:         request.Kind, Name: request.Name, Address: request.Address, Username: request.Username, Category: request.Category,
		Credential: core.NewSecretText(request.Credential.entered), RemoveCredential: request.Credential.remove,
	}
}

func (s *Server) handleListDownloadClients(w http.ResponseWriter, r *http.Request) {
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
	response := downloadClientsResponse{Items: make([]downloadClientResponse, 0, len(clients)), NextCursor: next}
	for _, client := range clients {
		response.Items = append(response.Items, downloadClientDTO(client))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

// handleCheckDownloadClient stores nothing, so that an operator can choose a category first.
func (s *Server) handleCheckDownloadClient(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[downloadClientCheckRequest](s, w, r)
	if !ok {
		return
	}
	if request.ID != "" && !core.ValidID(request.ID) {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "id", Code: "invalid", Message: "must be a valid UUID"}})
		return
	}
	if !s.acceptNewDownloadClient(w, r, request.downloadClientRequest) {
		return
	}
	info, err := s.downloadClients.Check(r.Context(), request.ID, request.settings())
	s.answerDownloadClient(w, r, downloadClientAnswer{action: "check", id: request.ID, status: http.StatusOK, body: downloadClientCheckDTO(info), err: err})
}

func (s *Server) handleCreateDownloadClient(w http.ResponseWriter, r *http.Request) {
	request, ok := s.decodeNewDownloadClient(w, r)
	if !ok {
		return
	}
	client, err := s.downloadClients.Create(r.Context(), request.settings())
	s.answerDownloadClient(w, r, downloadClientAnswer{action: "create", id: client.ID, status: http.StatusCreated, body: downloadClientDTO(client), err: err})
}

func (s *Server) handleUpdateDownloadClient(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	request, ok := s.decodeDownloadClient(w, r)
	if !ok {
		return
	}
	if request.Revision == nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "revision", Code: "required", Message: "must be the revision that you read"}})
		return
	}
	client, err := s.downloadClients.Update(r.Context(), id, *request.Revision, request.settings())
	s.answerDownloadClient(w, r, downloadClientAnswer{action: "update", id: id, status: http.StatusOK, body: downloadClientDTO(client), err: err})
}

func (s *Server) handleTestDownloadClient(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok || !s.allowDownloadClientCheck(w, r) {
		return
	}
	info, err := s.downloadClients.Test(r.Context(), id)
	s.answerDownloadClient(w, r, downloadClientAnswer{action: "test", id: id, status: http.StatusOK, body: downloadClientCheckDTO(info), err: err})
}

func (s *Server) handleDeleteDownloadClient(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	err := s.downloadClients.Delete(r.Context(), id)
	s.auditDownloadClient(r, "delete", id, err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) decodeNewDownloadClient(w http.ResponseWriter, r *http.Request) (downloadClientRequest, bool) {
	request, ok := decodeRequest[downloadClientRequest](s, w, r)
	return request, ok && s.acceptNewDownloadClient(w, r, request)
}

// acceptNewDownloadClient is for settings that do not replace those of a revision.
func (s *Server) acceptNewDownloadClient(w http.ResponseWriter, r *http.Request, request downloadClientRequest) bool {
	if request.Revision != nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "revision", Code: "invalid", Message: "must be absent, except for a change"}})
		return false
	}
	return s.acceptDownloadClient(w, r, request)
}

func (s *Server) decodeDownloadClient(w http.ResponseWriter, r *http.Request) (downloadClientRequest, bool) {
	request, ok := decodeRequest[downloadClientRequest](s, w, r)
	return request, ok && s.acceptDownloadClient(w, r, request)
}

// acceptDownloadClient also gives the answer the time for the calls to the client.
func (s *Server) acceptDownloadClient(w http.ResponseWriter, r *http.Request, request downloadClientRequest) bool {
	entered := request.Credential.entered
	if len(entered) > core.MaxDownloadClientCredential || !utf8.ValidString(entered) || strings.ContainsFunc(entered, unicode.IsControl) {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "credential", Code: "invalid", Message: "must be a key or a password in one line, or empty"}})
		return false
	}
	return s.allowDownloadClientCheck(w, r)
}

func (s *Server) allowDownloadClientCheck(w http.ResponseWriter, r *http.Request) bool {
	if err := setTransferDeadline(w, registry.CheckLimit()+moduleAnswerReserve, false); err != nil {
		writeError(w, r, s.logger, err)
		return false
	}
	return true
}

type downloadClientAnswer struct {
	action, id string
	status     int
	body       any
	err        error
}

// answerDownloadClient ends a route that could call the client.
func (s *Server) answerDownloadClient(w http.ResponseWriter, r *http.Request, answer downloadClientAnswer) {
	s.auditDownloadClient(r, answer.action, answer.id, answer.err)
	wrong, isField := errors.AsType[*core.DownloadClientFieldError](answer.err)
	switch {
	case answer.err == nil:
		writeJSON(w, r, s.logger, answer.status, answer.body)
	case r.Context().Err() != nil: // Nobody waits for the answer.
	case isField:
		s.writeValidation(w, r, []httputil.FieldError{{Field: wrong.Field, Code: wrong.Code, Message: downloadClientFieldMessage(wrong)}})
	default:
		writeError(w, r, s.logger, answer.err)
	}
}

func downloadClientFieldMessage(wrong *core.DownloadClientFieldError) string {
	switch wrong.Code {
	case "required":
		return "must be entered again, because it belongs to the kind, the address, and the user before"
	case "repeats_credential":
		return "must not have the key or the password in it, because everybody who may see the client can read it"
	}
	if wrong.Field == "stalled_after_minutes" {
		return "must be from 15 minutes to 7 days"
	}
	return "is not valid"
}

// auditDownloadClient names the reason of a failure, and never the address or the credential.
func (s *Server) auditDownloadClient(r *http.Request, action, id string, err error) {
	account, _ := accountFrom(r.Context())
	event := telemetry.AuditEvent{
		Actor: account.ID, Action: "download_client." + action, Resource: "download_client:" + id, Result: telemetry.AuditSuccess,
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if id == "" {
		event.Resource = "download_client:unresolved"
	}
	if err != nil {
		event.Result, event.Reason = telemetry.AuditFailure, "failed"
		if _, code := errorClass(err); code == codeDownloadClientCheckFailed {
			event.Reason = downloadClientFailureReason(err)
		}
	}
	s.emitAudit(r, event)
}

func downloadClientErrorClass(err error) (int, string, bool) {
	_, failed := errors.AsType[*core.DownloadClientError](err)
	switch {
	case errors.Is(err, core.ErrDownloadClientChanged):
		return http.StatusConflict, codeDownloadClientChanged, true
	case errors.Is(err, core.ErrDownloadOpen):
		return http.StatusConflict, codeDownloadOpen, true
	case errors.Is(err, core.ErrDownloadFilesChanged):
		return http.StatusConflict, codeDownloadFilesChanged, true
	case errors.Is(err, core.ErrDownloadRemovalChanged):
		return http.StatusConflict, codeDownloadRemovalChanged, true
	case errors.Is(err, core.ErrReleaseBlocked):
		return http.StatusConflict, codeReleaseBlocked, true
	case errors.Is(err, core.ErrDownloadRetry):
		return http.StatusConflict, codeDownloadRetry, true
	case errors.Is(err, core.ErrDownloadPhase):
		return http.StatusConflict, codeDownloadPhase, true
	case errors.Is(err, core.ErrDownloadClientInUse):
		return http.StatusConflict, codeDownloadClientInUse, true
	case errors.Is(err, core.ErrModuleOff) || errors.Is(err, core.ErrNotFound): // Each can end a check in the middle.
		return 0, "", false
	case failed:
		return http.StatusUnprocessableEntity, codeDownloadClientCheckFailed, true
	default:
		return 0, "", false
	}
}

// downloadClientFailureReason is what the operator can act on.
func downloadClientFailureReason(err error) string {
	failed, ok := errors.AsType[*core.DownloadClientError](err)
	if !ok {
		return ""
	}
	if failed.Detail == string(outbound.FailedCertificate) {
		return failed.Detail
	}
	return string(failed.Reason)
}
