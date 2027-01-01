package http

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/notify/follow"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	defaultFollowedTitlePageSize = 20
	maxFollowedTitleCursorBytes  = 200
)

// followedTitles lists what the signed-in account follows.
type followedTitles interface {
	List(ctx context.Context, accountID string, after *core.FollowedTitleCursor, pageSize int) (core.FollowedTitlePage, error)
	Choose(ctx context.Context, accountID string, provider core.MetadataProviderKind, providerID string, kinds []core.MediaKind) error
}

type followedTitleResponse struct {
	Provider   core.MetadataProviderKind `json:"provider"`
	ProviderID string                    `json:"provider_id"`
	// Kind is null while it is not known which title is meant.
	Kind       *core.MediaKind           `json:"kind"`
	FollowedAt time.Time                 `json:"followed_at"`
	Titles     []followedMeaningResponse `json:"titles"`
}

// followedMeaningResponse is a title that an entry means. Title is empty when the
// name could not be read; the state is Bloom's own and does not need it.
type followedMeaningResponse struct {
	Kind         core.MediaKind            `json:"kind"`
	Provider     core.MetadataProviderKind `json:"provider"`
	ProviderID   string                    `json:"provider_id"`
	Title        string                    `json:"title"`
	Year         int                       `json:"year"`
	PosterPath   string                    `json:"poster_path"`
	RequestState core.MetadataRequestState `json:"request_state"`
	Availability core.TitleAvailability    `json:"availability"`
}

type followedTitlesResponse struct {
	Items      []followedTitleResponse `json:"items"`
	NextCursor string                  `json:"next_cursor"`
}

type followedKindsRequest struct {
	Kinds []core.MediaKind `json:"kinds"`
}

func (s *Server) handleListFollowedTitles(w http.ResponseWriter, r *http.Request) {
	account, ok := accountFrom(r.Context())
	if !ok {
		writeError(w, r, s.logger, errAuthenticationRequired)
		return
	}
	after, size, fields := followedTitlePageParams(r)
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	page, err := s.followedTitles.List(r.Context(), account.ID, after, size)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, followedTitlesResponse{
		Items: mapDTOs(page.Entries, followedTitleDTO), NextCursor: encodeFollowedTitleCursor(page.Next),
	})
}

// handleChooseFollowedKinds answers which title an entry without a kind means.
func (s *Server) handleChooseFollowedKinds(w http.ResponseWriter, r *http.Request) {
	if !loginContentTypeSupported(r.Header.Get("Content-Type")) {
		writeError(w, r, s.logger, errUnsupportedMediaType)
		return
	}
	account, provider, providerID, ok := s.titleSubscriptionInput(w, r)
	if !ok {
		return
	}
	body, err := httputil.DecodeJSON[followedKindsRequest](w, r, s.maxBodyBytes)
	if err == nil {
		_, err = core.ChooseTitleKinds(body.Kinds)
	}
	if err != nil {
		s.writeValidation(w, r, []httputil.FieldError{{
			Field: "kinds", Code: "invalid", Message: "must name movie, series, or both, each once",
		}})
		return
	}
	resource := titleSubscriptionResource(provider, providerID)
	if err := s.followedTitles.Choose(r.Context(), account.ID, provider, providerID, body.Kinds); err != nil {
		s.emitNotificationAudit(r, "title_subscription.update", resource, "", telemetry.AuditFailure)
		writeError(w, r, s.logger, err)
		return
	}
	s.emitNotificationAudit(r, "title_subscription.update", resource, "", telemetry.AuditSuccess)
	w.WriteHeader(http.StatusNoContent)
}

// titleKindParam reads the optional kind of a follow. A client from before kinds
// sends none, which reads as an empty kind. A query that does not parse is an
// error: dropping its broken part could turn one kind into both.
func titleKindParam(r *http.Request) (core.MediaKind, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return "", core.ErrInvalidArgument
	}
	values, named := query["kind"]
	if !named {
		return "", nil
	}
	if len(values) != 1 || !core.MediaKind(values[0]).Valid() {
		return "", core.ErrInvalidArgument
	}
	return core.MediaKind(values[0]), nil
}

func followedTitlePageParams(r *http.Request) (*core.FollowedTitleCursor, int, []httputil.FieldError) {
	query, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil {
		return nil, 0, []httputil.FieldError{{Field: "query", Code: "invalid", Message: "must be a valid query string"}}
	}
	var fields []httputil.FieldError
	size := defaultFollowedTitlePageSize
	if raw := query.Get("page_size"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > follow.MaxPageSize {
			fields = append(fields, httputil.FieldError{
				Field: "page_size", Code: "invalid", Message: "must be from 1 to " + strconv.Itoa(follow.MaxPageSize),
			})
		}
		size = value
	}
	raw := query.Get("cursor")
	if raw == "" {
		return nil, size, fields
	}
	after, err := decodeFollowedTitleCursor(raw)
	if err != nil {
		fields = append(fields, httputil.FieldError{Field: "cursor", Code: "invalid", Message: "must be a next_cursor value"})
	}
	return after, size, fields
}

func encodeFollowedTitleCursor(cursor *core.FollowedTitleCursor) string {
	if cursor == nil {
		return ""
	}
	value := strings.Join([]string{
		cursor.FollowedAt.Format(time.RFC3339Nano), cursor.ProviderID, string(cursor.Kind),
	}, "|")
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

func decodeFollowedTitleCursor(raw string) (*core.FollowedTitleCursor, error) {
	if len(raw) > maxFollowedTitleCursorBytes {
		return nil, errors.New("cursor is too long")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, errors.New("cursor is not base64url")
	}
	parts := strings.Split(string(decoded), "|")
	if len(parts) != 3 || core.ValidateProviderID(parts[1]) != nil ||
		(parts[2] != "" && !core.MediaKind(parts[2]).Valid()) {
		return nil, errors.New("cursor has an invalid position")
	}
	followedAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return nil, errors.New("cursor has an invalid time")
	}
	return &core.FollowedTitleCursor{FollowedAt: followedAt, ProviderID: parts[1], Kind: core.MediaKind(parts[2])}, nil
}

func followedTitleDTO(entry core.FollowedTitleEntry) followedTitleResponse {
	response := followedTitleResponse{
		Provider: entry.Provider, ProviderID: entry.ProviderID, FollowedAt: entry.FollowedAt,
		Titles: mapDTOs(entry.Titles, followedMeaningDTO),
	}
	if entry.Kind != "" {
		response.Kind = &entry.Kind
	}
	return response
}

func followedMeaningDTO(item core.MetadataDiscoverItem) followedMeaningResponse {
	return followedMeaningResponse{
		Kind: item.Kind, Provider: item.Provider, ProviderID: item.ProviderID, Title: item.Title, Year: item.Year,
		PosterPath: item.PosterPath, RequestState: item.RequestState, Availability: item.Availability,
	}
}
