package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/indexer/sets"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const maxIndexerAPIKeyBytes = 1024

// indexerSites manages the sites. *indexer.Service satisfies it.
type indexerSites interface {
	List(ctx context.Context, afterNameKey string, pageSize int) ([]core.IndexerSite, error)
	Create(ctx context.Context, settings indexer.Settings) (core.IndexerSite, error)
	Update(ctx context.Context, id string, revision int64, settings indexer.Settings) (core.IndexerSite, error)
	Delete(ctx context.Context, id string) error
	TestWithPicture(ctx context.Context, id string, confirmed bool, wish indexer.PictureWish) (core.IndexerSite, error)
	Switch(ctx context.Context, id string, on bool) (core.IndexerSite, error)
	// Form is for a site with a definition.
	Form(ctx context.Context, id string, newer bool) (sets.SiteForm, error)
	TryUpdateAgain(ctx context.Context, id string) (core.IndexerSite, error)
}

type indexerSiteRequest struct {
	Protocol       core.IndexerProtocol `json:"protocol"`
	Name           string               `json:"name"`
	Address        string               `json:"address"`
	APIKey         credentialChange     `json:"api_key"`
	AllowedHosts   []string             `json:"allowed_hosts"`
	SearchesPerDay *int                 `json:"searches_per_day"`
	FetchesPerDay  *int                 `json:"fetches_per_day"`
	// DefinitionID and Settings are for a site without an API (spec 0007). Null takes a
	// setting away.
	DefinitionID string `json:"definition_id"`
	// DefinitionChecksum is the one of the form that the caller read.
	DefinitionChecksum string             `json:"definition_checksum"`
	Settings           map[string]*string `json:"settings"`
	// ConfirmLogin sends a name and a password again that the site has refused.
	ConfirmLogin bool `json:"confirm_login"`
	// Picture is what a person has read for an indexer_picture_needed of this same request.
	Picture pictureAnswer `json:"picture"`
	// UseHelper is for such a site too. Without it, a change keeps what is stored.
	UseHelper *bool `json:"use_helper"`
	// Revision is the one that the caller saw. Only a change has it.
	Revision *int64 `json:"revision"`
}

const maxPictureAnswer = 100

// pictureAnswer comes with the ticket of the picture that it is for. Without one, its zero value
// stays.
type pictureAnswer struct {
	ticket, answer string
	// isSent says that the field is there, and isNull that it has nothing.
	isSent, isNull bool
}

func (p *pictureAnswer) UnmarshalJSON(data []byte) error {
	var parts struct {
		Ticket string `json:"ticket"`
		Answer string `json:"answer"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&parts); err != nil {
		return err
	}
	*p = pictureAnswer{ticket: parts.Ticket, answer: strings.TrimSpace(parts.Answer), isSent: true, isNull: string(data) == "null"}
	return nil
}

// wrong is what a picture lacks. It is nil for a complete one, and when nobody sent one.
func (p pictureAnswer) wrong() []httputil.FieldError {
	switch {
	case !p.isSent:
		return nil
	case p.isNull:
		return []httputil.FieldError{{Field: "picture", Code: "required", Message: "must be an object with a ticket and an answer"}}
	case p.ticket == "" || len(p.ticket) > core.MaxIndexerPictureTicket:
		return []httputil.FieldError{{Field: "picture.ticket", Code: "invalid", Message: "must be the one of the picture"}}
	case p.answer == "" || utf8.RuneCountInString(p.answer) > maxPictureAnswer:
		return []httputil.FieldError{{Field: "picture.answer", Code: "invalid", Message: "must be what the picture shows, in 1 to 100 characters"}}
	}
	return nil
}

// wishOf says who can read a picture. A ticket of somebody else does not fit.
func (p pictureAnswer) wishOf(r *http.Request) indexer.PictureWish {
	account, _ := accountFrom(r.Context())
	return indexer.PictureWish{AccountID: account.ID, Ticket: p.ticket, Answer: p.answer}
}

type testIndexerSiteRequest struct {
	Picture pictureAnswer `json:"picture"`
}

// decodeTest returns no picture for a request without a body, which needs no content type. The
// client does not always say that it has none.
func (s *Server) decodeTest(w http.ResponseWriter, r *http.Request) (pictureAnswer, bool) {
	first := make([]byte, 1)
	_, err := io.ReadFull(r.Body, first)
	if errors.Is(err, io.EOF) {
		return pictureAnswer{}, true
	}
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(first), r.Body), r.Body}
	request, ok := decodeRequest[testIndexerSiteRequest](s, w, r)
	if !ok {
		return pictureAnswer{}, false
	}
	if wrong := request.Picture.wrong(); wrong != nil {
		s.writeValidation(w, r, wrong)
		return pictureAnswer{}, false
	}
	return request.Picture, true
}

// pictureToRead leaves out everything that is only for the site.
func pictureToRead(err error) *httputil.PictureToRead {
	picture, ok := errors.AsType[*indexer.PictureError](err)
	if !ok {
		return nil
	}
	return &httputil.PictureToRead{Type: picture.Type, Data: picture.Data, Ticket: picture.Ticket, SendingsLeft: picture.SendingsLeft}
}

// credentialChange is an entered key or password. Nothing or an empty text keeps the stored one, as
// a form sends it, and null removes it.
type credentialChange struct {
	entered string
	remove  bool
}

func (c *credentialChange) UnmarshalJSON(data []byte) error {
	*c = credentialChange{remove: string(data) == "null"}
	if c.remove {
		return nil
	}
	return json.Unmarshal(data, &c.entered)
}

type indexerSiteResponse struct {
	ID             string                  `json:"id"`
	Protocol       core.IndexerProtocol    `json:"protocol"`
	Name           string                  `json:"name"`
	Address        string                  `json:"address"`
	HasAPIKey      bool                    `json:"has_api_key"`
	AllowedHosts   []string                `json:"allowed_hosts"`
	SearchesPerDay *int                    `json:"searches_per_day,omitempty"`
	FetchesPerDay  *int                    `json:"fetches_per_day,omitempty"`
	MediaKinds     []core.IndexerMediaKind `json:"media_kinds"`
	// Definition is absent for a site with an API.
	Definition *siteDefinitionResponse `json:"definition,omitempty"`
	Enabled    bool                    `json:"enabled"`
	Failure    *indexerFailureResponse `json:"failure,omitempty"`
	Revision   int64                   `json:"revision"`
	CreatedAt  time.Time               `json:"created_at"`
	UpdatedAt  time.Time               `json:"updated_at"`
}

// siteDefinitionResponse has the readable settings, and only the names of the secret ones.
type siteDefinitionResponse struct {
	ID             string            `json:"id"`
	Version        string            `json:"version"`
	Settings       map[string]string `json:"settings"`
	StoredSettings []string          `json:"stored_settings"`
	UsesHelper     bool              `json:"uses_helper"`
	NeedsNewer     bool              `json:"needs_newer_version,omitempty"`
	// Update is absent for a site that is on the definition of the set in use.
	Update *definitionUpdateResponse `json:"update,omitempty"`
}

// definitionUpdateResponse is why a site is not on the definition of the set in use.
type definitionUpdateResponse struct {
	State   core.DefinitionUpdateState `json:"state"`
	Version string                     `json:"version"`
	Source  string                     `json:"source,omitempty"`
	Reason  string                     `json:"reason,omitempty"`
	Host    string                     `json:"host,omitempty"`
	// Address is the new one of a site that has moved.
	Address string     `json:"address,omitempty"`
	NextAt  *time.Time `json:"next_at,omitempty"`
}

// indexerFailureResponse is why the last calls of a site failed.
type indexerFailureResponse struct {
	Reason string `json:"reason"`
	Host   string `json:"host,omitempty"`
	// Since is the time of the first failure in a row, and WaitUntil the earliest next call.
	Since     time.Time `json:"since"`
	WaitUntil time.Time `json:"wait_until"`
}

type indexerSitesResponse struct {
	Items      []indexerSiteResponse `json:"items"`
	NextCursor string                `json:"next_cursor"`
}

func indexerSiteDTO(site core.IndexerSite) indexerSiteResponse {
	hosts := site.Hosts
	if hosts == nil {
		hosts = []string{}
	}
	response := indexerSiteResponse{
		ID: site.ID, Protocol: site.Protocol, Name: site.Name, Address: site.Address, HasAPIKey: site.HasAPIKey,
		AllowedHosts: hosts, SearchesPerDay: site.SearchesPerDay, FetchesPerDay: site.FetchesPerDay,
		MediaKinds: site.Capabilities.MediaKinds(), Revision: site.Revision, CreatedAt: site.CreatedAt, UpdatedAt: site.UpdatedAt,
		Enabled: !site.Off,
	}
	if used := site.Definition; used != nil {
		response.Definition = &siteDefinitionResponse{
			ID: used.ID, Version: used.Version, Settings: map[string]string{}, StoredSettings: append([]string{}, used.SecretNames...),
			UsesHelper: used.UsesHelper, NeedsNewer: used.NeedsNewer,
		}
		maps.Copy(response.Definition.Settings, used.Settings)
		if update := used.Update; update.State != core.DefinitionCurrent {
			response.Definition.Update = &definitionUpdateResponse{
				State: update.State, Version: update.Version, Source: update.Source, Reason: update.Reason, Host: update.Host, NextAt: update.NextAt,
			}
			if update.State == core.DefinitionMoved {
				response.Definition.Update.Host, response.Definition.Update.Address = "", update.Host
			}
		}
	}
	if failure := site.Failure; failure != nil {
		response.Failure = &indexerFailureResponse{Reason: failure.Reason, Host: failure.Host, Since: failure.Since, WaitUntil: failure.WaitUntil}
	}
	return response
}

func (request indexerSiteRequest) settings(r *http.Request) indexer.Settings {
	return indexer.Settings{
		Protocol: request.Protocol, Name: request.Name, Address: request.Address, Hosts: request.AllowedHosts,
		SearchesPerDay: request.SearchesPerDay, FetchesPerDay: request.FetchesPerDay,
		APIKey: core.NewSecretText(request.APIKey.entered), RemoveKey: request.APIKey.remove,
		DefinitionID: request.DefinitionID, DefinitionChecksum: request.DefinitionChecksum, ConfirmLogin: request.ConfirmLogin, Values: request.Settings, UseHelper: request.UseHelper,
		Picture: request.Picture.wishOf(r),
	}
}

func (s *Server) handleListIndexerSites(w http.ResponseWriter, r *http.Request) {
	after, pageSize, fields := mediaServerPageParams(r)
	if len(fields) != 0 {
		s.writeValidation(w, r, fields)
		return
	}
	sites, err := s.indexerSites.List(r.Context(), after, pageSize+1)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	sites, next := namePage(sites, pageSize, func(site core.IndexerSite) string { return site.Name })
	response := indexerSitesResponse{Items: make([]indexerSiteResponse, 0, len(sites)), NextCursor: next}
	for _, site := range sites {
		response.Items = append(response.Items, indexerSiteDTO(site))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

func (s *Server) handleCreateIndexerSite(w http.ResponseWriter, r *http.Request) {
	request, ok := s.decodeIndexerSite(w, r)
	if !ok {
		return
	}
	if request.Revision != nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "revision", Code: "invalid", Message: "must be absent for a new site"}})
		return
	}
	site, err := s.indexerSites.Create(r.Context(), request.settings(r))
	s.answerIndexerSite(w, r, "create", http.StatusCreated, site, err)
}

func (s *Server) handleUpdateIndexerSite(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	request, ok := s.decodeIndexerSite(w, r)
	if !ok {
		return
	}
	if request.Revision == nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "revision", Code: "required", Message: "must be the revision that you read"}})
		return
	}
	site, err := s.indexerSites.Update(r.Context(), id, *request.Revision, request.settings(r))
	s.answerIndexerSite(w, r, "update", http.StatusOK, site, err)
}

func (s *Server) handleTestIndexerSite(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	confirmed := false
	switch r.URL.Query().Get("confirm_login") {
	case "", "false":
	case "true":
		confirmed = true
	default:
		s.writeValidation(w, r, []httputil.FieldError{{Field: "confirm_login", Code: "invalid", Message: "must be true or false"}})
		return
	}
	picture, ok := s.decodeTest(w, r)
	if !ok || !s.allowIndexerCheck(w, r) {
		return
	}
	site, err := s.indexerSites.TestWithPicture(r.Context(), id, confirmed, picture.wishOf(r))
	s.answerIndexerSite(w, r, "test", http.StatusOK, site, err)
}

func (s *Server) handleSwitchIndexerSite(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	request, ok := decodeRequest[switchModuleRequest](s, w, r)
	if !ok {
		return
	}
	if request.Enabled == nil {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "enabled", Code: "required", Message: "must be true or false"}})
		return
	}
	action := "disable"
	if *request.Enabled {
		action = "enable"
	}
	site, err := s.indexerSites.Switch(r.Context(), id, *request.Enabled)
	s.answerIndexerSite(w, r, action, http.StatusOK, site, err)
}

// handleTryUpdateAgain makes no call itself. The worker does, within a minute.
func (s *Server) handleTryUpdateAgain(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	site, err := s.indexerSites.TryUpdateAgain(r.Context(), id)
	s.answerIndexerSite(w, r, "retry_definition", http.StatusOK, site, err)
}

func (s *Server) handleDeleteIndexerSite(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	err := s.indexerSites.Delete(r.Context(), id)
	s.auditIndexerSite(r, "delete", id, err)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodeIndexerSite also gives the answer the time for the call to the site.
func (s *Server) decodeIndexerSite(w http.ResponseWriter, r *http.Request) (indexerSiteRequest, bool) {
	request, ok := decodeRequest[indexerSiteRequest](s, w, r)
	if !ok {
		return request, false
	}
	if !validIndexerAPIKey(request.APIKey.entered) {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "api_key", Code: "invalid", Message: "must be a key without spaces around it, or empty"}})
		return request, false
	}
	if wrong := request.Picture.wrong(); wrong != nil {
		s.writeValidation(w, r, wrong)
		return request, false
	}
	return request, s.allowIndexerCheck(w, r)
}

func validIndexerAPIKey(value string) bool {
	return len(value) <= maxIndexerAPIKeyBytes && utf8.ValidString(value) && value == strings.TrimSpace(value) &&
		strings.IndexFunc(value, unicode.IsControl) < 0
}

func (s *Server) allowIndexerCheck(w http.ResponseWriter, r *http.Request) bool {
	if err := setTransferDeadline(w, indexer.CheckLimit()+moduleAnswerReserve, false); err != nil {
		writeError(w, r, s.logger, err)
		return false
	}
	return true
}

// answerIndexerSite ends a route that could call the site.
func (s *Server) answerIndexerSite(w http.ResponseWriter, r *http.Request, action string, status int, site core.IndexerSite, err error) {
	id := site.ID
	if id == "" {
		id = r.PathValue("id")
	}
	s.auditIndexerSite(r, action, id, err)
	var wrong *core.IndexerSiteFieldError
	switch {
	case err == nil:
		writeJSON(w, r, s.logger, status, indexerSiteDTO(site))
	case r.Context().Err() != nil: // Nobody waits for the answer.
	case errors.As(err, &wrong):
		s.writeValidation(w, r, []httputil.FieldError{{Field: wrong.Field, Code: wrong.Code, Message: indexerFieldMessage(wrong)}})
	default:
		writeError(w, r, s.logger, err)
	}
}

func indexerFieldMessage(wrong *core.IndexerSiteFieldError) string {
	switch wrong.Code {
	case "required":
		if wrong.Field == "definition_checksum" {
			return "must be the one of the form that you read"
		}
		return "must be entered again, because Bloom has no key for this address"
	case "not_supported":
		if wrong.Field == "use_helper" {
			return "is not possible for this site, which Bloom reaches in its own way"
		}
		return "is a site that Bloom cannot use yet"
	case "repeats_key":
		return "must not have the key in it, because everybody who may see the site can read it"
	default:
		return "is not valid"
	}
}

// auditIndexerSite names the reason of a failure, and never the address or the key.
func (s *Server) auditIndexerSite(r *http.Request, action, id string, err error) {
	account, _ := accountFrom(r.Context())
	event := telemetry.AuditEvent{
		Actor: account.ID, Action: "indexer_site." + action, Resource: "indexer_site:" + id, Result: telemetry.AuditSuccess,
		Source: clientIP(r, s.trustedProxyCIDRs), RequestID: requestIDFrom(r.Context()),
	}
	if id == "" {
		event.Resource = "indexer_site:unresolved"
	}
	if err != nil {
		event.Result, event.Reason = telemetry.AuditFailure, "failed"
		if _, code := errorClass(err); code == codeIndexerCheckFailed || code == codeIndexerPictureNeeded {
			event.Reason = indexer.FailureReason(err)
		}
	}
	s.emitAudit(r, event)
}

func indexerErrorClass(err error) (int, string, bool) {
	var failed *core.IndexerError
	var pause *core.IndexerPauseError
	switch {
	case errors.As(err, &pause):
		return http.StatusTooManyRequests, codeIndexerSiteWaits, true
	case errors.Is(err, core.ErrReleaseMoved):
		return http.StatusConflict, codeReleaseMoved, true
	case errors.Is(err, core.ErrReleaseExpired):
		return http.StatusGone, codeSearchExpired, true
	case errors.Is(err, core.ErrTooManyReleaseSearches):
		return http.StatusTooManyRequests, codeTooManySearches, true
	case errors.Is(err, core.ErrIndexerSiteOff):
		return http.StatusConflict, codeIndexerSiteOff, true
	case errors.Is(err, core.ErrIndexerBusy):
		return http.StatusConflict, codeIndexerSiteBusy, true
	case errors.Is(err, core.ErrIndexerSignedInAgain):
		return http.StatusConflict, codeIndexerSignedInAgain, true
	case errors.Is(err, core.ErrIndexerPassing):
		return http.StatusConflict, codeIndexerPassing, true
	case errors.Is(err, core.ErrIndexerLoginWasRefused):
		return http.StatusConflict, codeLoginWasRefused, true
	case errors.Is(err, core.ErrIndexerSiteChanged):
		return http.StatusConflict, codeIndexerSiteChanged, true
	case errors.Is(err, core.ErrDefinitionSetChanged):
		return http.StatusConflict, codeDefinitionSetChanged, true
	case errors.Is(err, core.ErrIndexerDefinitionChanged):
		return http.StatusConflict, codeIndexerDefinitionChanged, true
	case errors.Is(err, core.ErrModuleOff): // It can end a call in the middle.
		return 0, "", false
	case pictureToRead(err) != nil:
		return http.StatusConflict, codeIndexerPictureNeeded, true
	case errors.As(err, &failed):
		return http.StatusUnprocessableEntity, codeIndexerCheckFailed, true
	default:
		return 0, "", false
	}
}

func refusedIndexerHost(err error, code string) string {
	var failed *core.IndexerError
	if code != codeIndexerCheckFailed || !errors.As(err, &failed) {
		return ""
	}
	return failed.Host
}
