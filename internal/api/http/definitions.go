package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/sets"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// definitionSets manages the definitions of sites without an API. *sets.Manager satisfies it.
type definitionSets interface {
	State(ctx context.Context) (sets.State, error)
	SetSource(ctx context.Context, address string, hosts []string) (sets.State, error)
	Retry(ctx context.Context) (sets.State, error)
	UseBefore(ctx context.Context, setID string) (sets.State, error)
	Upload(ctx context.Context, receive func() ([]byte, error)) (sets.State, error)
}

type definitionSourceRequest struct {
	Address      definitionAddress `json:"address"`
	AllowedHosts []string          `json:"allowed_hosts"`
}

// definitionAddress is null for the public source. Without the field nobody asked for that,
// and so it is an error.
type definitionAddress struct {
	given bool
	text  *string
}

func (a *definitionAddress) UnmarshalJSON(data []byte) error {
	a.given = true
	return json.Unmarshal(data, &a.text)
}

type definitionStateResponse struct {
	Source  definitionSourceResponse   `json:"source"`
	Loading bool                       `json:"loading"`
	Looking bool                       `json:"looking"`
	Failure *definitionFailureResponse `json:"failure,omitempty"`
	Set     *definitionSetResponse     `json:"set,omitempty"`
	// Before is the set that an operator can go back to.
	Before *definitionSetBeforeResponse `json:"before,omitempty"`
}

type definitionSetBeforeResponse struct {
	ID          string     `json:"id"`
	Uploaded    bool       `json:"uploaded"`
	IsDefault   bool       `json:"is_default"`
	Address     string     `json:"address,omitempty"`
	Version     string     `json:"version"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	AddedAt     time.Time  `json:"added_at"`
	Sites       int        `json:"sites"`
}

type definitionSetBeforeRequest struct {
	ID string `json:"id"`
}

type definitionSourceResponse struct {
	Address      string   `json:"address"`
	AllowedHosts []string `json:"allowed_hosts"`
	IsDefault    bool     `json:"is_default"`
}

type definitionFailureResponse struct {
	Message string     `json:"message"`
	Tries   int        `json:"tries"`
	RetryAt *time.Time `json:"retry_at,omitempty"`
}

type definitionSetResponse struct {
	Uploaded    bool                        `json:"uploaded"`
	IsDefault   bool                        `json:"is_default"`
	Address     string                      `json:"address,omitempty"`
	Version     string                      `json:"version"`
	SHA256      string                      `json:"sha256"`
	PublishedAt *time.Time                  `json:"published_at,omitempty"`
	License     string                      `json:"license,omitempty"`
	AddedAt     time.Time                   `json:"added_at"`
	Definitions int                         `json:"definitions"`
	Unreadable  int                         `json:"unreadable"`
	Problems    []definitionProblemResponse `json:"problems"`
}

type definitionProblemResponse struct {
	SiteID  string `json:"site_id"`
	Problem string `json:"problem"`
}

func definitionStateDTO(state sets.State) definitionStateResponse {
	hosts := state.Source.Hosts
	if hosts == nil {
		hosts = []string{}
	}
	response := definitionStateResponse{
		Source:  definitionSourceResponse{Address: state.Source.Address, AllowedHosts: hosts, IsDefault: state.IsDefault},
		Loading: state.Source.Wanted, Looking: state.IsLooking,
	}
	if state.Source.Failures > 0 {
		response.Failure = &definitionFailureResponse{
			Message: state.Source.Failure, Tries: state.Source.Failures, RetryAt: state.Source.RetryAt,
		}
	}
	if state.Set != nil {
		response.Set = definitionSetDTO(*state.Set)
	}
	if before := state.Before; before != nil {
		response.Before = &definitionSetBeforeResponse{
			ID: before.Set.ID, Uploaded: before.Set.Address == "", IsDefault: before.Set.Address == sets.DefaultAddress, Address: before.Set.Address,
			Version: before.Set.Version, PublishedAt: before.Set.Date, AddedAt: before.Set.AddedAt, Sites: before.Sites,
		}
	}
	return response
}

func definitionSetDTO(summary core.DefinitionSetSummary) *definitionSetResponse {
	set := summary.Set
	response := &definitionSetResponse{
		Uploaded: set.Address == "", IsDefault: set.Address == sets.DefaultAddress, Address: set.Address, Version: set.Version, SHA256: set.SHA256, PublishedAt: set.Date,
		License: set.License, AddedAt: set.AddedAt, Definitions: summary.Definitions, Unreadable: summary.Unreadable,
		Problems: make([]definitionProblemResponse, 0, len(summary.Problems)),
	}
	for _, problem := range summary.Problems {
		response.Problems = append(response.Problems, definitionProblemResponse(problem))
	}
	return response
}

func (s *Server) handleGetDefinitions(w http.ResponseWriter, r *http.Request) {
	state, err := s.definitionSets.State(r.Context())
	s.answerDefinitions(w, r, state, err)
}

func (s *Server) handleSetDefinitionSource(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[definitionSourceRequest](s, w, r)
	if !ok {
		return
	}
	if !request.Address.given || request.Address.text != nil && *request.Address.text == "" {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "address", Code: "required", Message: "must be an address, or null for the public source"}})
		return
	}
	address := ""
	if request.Address.text != nil {
		address = *request.Address.text
	}
	state, err := s.definitionSets.SetSource(r.Context(), address, request.AllowedHosts)
	s.auditDefinitions(r, "definition_source.update", err)
	s.answerDefinitions(w, r, state, err)
}

// handleRetryDefinitions takes no body, so a page with an older source cannot bring it back.
func (s *Server) handleRetryDefinitions(w http.ResponseWriter, r *http.Request) {
	state, err := s.definitionSets.Retry(r.Context())
	s.auditDefinitions(r, "definition_source.retry", err)
	s.answerDefinitions(w, r, state, err)
}

// handleUseDefinitionsBefore names the set, so that two people who go back at once do not go
// forward again.
func (s *Server) handleUseDefinitionsBefore(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[definitionSetBeforeRequest](s, w, r)
	if !ok {
		return
	}
	if !core.ValidID(request.ID) {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "id", Code: "invalid", Message: "must be the one of the set before"}})
		return
	}
	state, err := s.definitionSets.UseBefore(r.Context(), request.ID)
	s.auditDefinitions(r, "definition_set.restore", err)
	s.answerDefinitions(w, r, state, err)
}

func (s *Server) handleUploadDefinitions(w http.ResponseWriter, r *http.Request) {
	state, err := s.uploadDefinitions(w, r)
	s.auditDefinitions(r, "definition_set.upload", err)
	s.answerDefinitions(w, r, state, err)
}

// uploadDefinitions gives a slow connection the time of every other upload, and then the
// answer its own. The wait for another upload is a part of that time.
func (s *Server) uploadDefinitions(w http.ResponseWriter, r *http.Request) (sets.State, error) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/zip" && mediaType != "application/octet-stream" {
		return sets.State{}, errUnsupportedMediaType
	}
	if err = setTransferDeadline(w, s.importTransferTimeout, true); err != nil {
		return sets.State{}, err
	}
	if err = setTransferDeadline(w, s.importTransferTimeout+sets.UploadLimit()+moduleAnswerReserve, false); err != nil {
		return sets.State{}, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.importTransferTimeout+sets.UploadLimit())
	defer cancel()
	return s.definitionSets.Upload(ctx, func() ([]byte, error) { return readDefinitionArchive(w, r) })
}

func readDefinitionArchive(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	archive, err := io.ReadAll(http.MaxBytesReader(w, r.Body, definition.MaxSetBytes))
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		return nil, &core.InvalidArgumentError{Field: "file", Code: "too_large", Message: "must not be larger than 16 MB"}
	}
	if err != nil {
		return nil, &core.InvalidArgumentError{Field: "file", Code: "invalid", Message: "did not arrive completely"}
	}
	return archive, nil
}

func (s *Server) answerDefinitions(w http.ResponseWriter, r *http.Request, state sets.State, err error) {
	if wrong, ok := errors.AsType[*core.InvalidArgumentError](err); ok {
		s.writeValidation(w, r, []httputil.FieldError{{Field: wrong.Field, Code: wrong.Code, Message: wrong.Message}})
		return
	}
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, definitionStateDTO(state))
}

// auditDefinitions never has the address, which an operator can mistype with a key in it.
func (s *Server) auditDefinitions(r *http.Request, action string, err error) {
	account, _ := accountFrom(r.Context())
	event := telemetry.AuditEvent{
		Actor: account.ID, Action: action, Resource: "definitions", Result: telemetry.AuditSuccess,
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if err != nil {
		event.Result, event.Reason = telemetry.AuditFailure, "failed"
	}
	s.emitAudit(r, event)
}
