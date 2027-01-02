package http

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
)

// releaseSearches runs searches for the account that asks. *indexer.Searches satisfies it.
type releaseSearches interface {
	Start(ctx context.Context, accountID string, query core.ReleaseQuery) (core.ReleaseSearch, error)
	Get(ctx context.Context, accountID, id string) (core.ReleaseSearch, error)
	List(ctx context.Context, accountID, id string, after *core.ReleaseCursor, pageSize int) ([]core.StoredRelease, error)
	SaveFile(ctx context.Context, accountID, id string) (core.FoundRelease, core.IndexerFile, error)
}

// releaseQuery is what somebody looks for, in the request and in the answer about a search.
type releaseQuery struct {
	Kind    core.ReleaseKind `json:"kind"`
	Text    string           `json:"text,omitempty"`
	Year    int              `json:"year,omitempty"`
	IMDbID  string           `json:"imdb_id,omitempty"`
	TMDBID  string           `json:"tmdb_id,omitempty"`
	TVDBID  string           `json:"tvdb_id,omitempty"`
	Season  *int             `json:"season,omitempty"`
	Episode *int             `json:"episode,omitempty"`
}

type releaseSearchResponse struct {
	ID        string                      `json:"id"`
	Query     releaseQuery                `json:"query"`
	CreatedAt time.Time                   `json:"created_at"`
	ExpiresAt time.Time                   `json:"expires_at"`
	Finished  bool                        `json:"finished"`
	Found     int                         `json:"found"`
	Sites     []releaseSearchSiteResponse `json:"sites"`
}

type releaseSearchSiteResponse struct {
	ID    string                  `json:"id"`
	Name  string                  `json:"name"`
	State core.ReleaseSearchState `json:"state"`
	// From is who the state comes from: the site, or Bloom, which made no call or stopped.
	From    string                   `json:"from"`
	Reason  string                   `json:"reason,omitempty"`
	Host    string                   `json:"host,omitempty"`
	Until   *time.Time               `json:"until,omitempty"`
	Found   int                      `json:"found"`
	Skipped map[core.IndexerSkip]int `json:"skipped"`
}

type releaseResponse struct {
	ID          string               `json:"id"`
	SiteID      string               `json:"site_id"`
	SiteName    string               `json:"site_name"`
	Protocol    core.IndexerProtocol `json:"protocol"`
	Title       string               `json:"title"`
	Size        int64                `json:"size,omitempty"`
	PublishedAt *time.Time           `json:"published_at,omitempty"`
	Categories  []int                `json:"categories"`
	Seeders     *int                 `json:"seeders,omitempty"`
	Peers       *int                 `json:"peers,omitempty"`
	// Blocked says that nobody may send it to a download client.
	Blocked bool `json:"blocked,omitempty"`
}

type releasesResponse struct {
	Items      []releaseResponse `json:"items"`
	NextCursor string            `json:"next_cursor"`
}

func (s *Server) handleStartReleaseSearch(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest[releaseQuery](s, w, r)
	if !ok {
		return
	}
	account, _ := accountFrom(r.Context())
	search, err := s.releaseSearches.Start(r.Context(), account.ID, core.ReleaseQuery(request))
	s.answerReleaseSearch(w, r, http.StatusAccepted, search, err)
}

func (s *Server) handleGetReleaseSearch(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	account, _ := accountFrom(r.Context())
	search, err := s.releaseSearches.Get(r.Context(), account.ID, id)
	s.answerReleaseSearch(w, r, http.StatusOK, search, err)
}

func (s *Server) answerReleaseSearch(w http.ResponseWriter, r *http.Request, status int, search core.ReleaseSearch, err error) {
	var wrong *core.ReleaseQueryError
	switch {
	case errors.As(err, &wrong):
		s.writeValidation(w, r, []httputil.FieldError{{Field: wrong.Field, Code: "invalid", Message: "is not valid for this kind of search"}})
	case err != nil:
		writeError(w, r, s.logger, err)
	default:
		writeJSON(w, r, s.logger, status, releaseSearchDTO(search))
	}
}

func releaseSearchDTO(search core.ReleaseSearch) releaseSearchResponse {
	response := releaseSearchResponse{
		ID: search.ID, Query: releaseQuery(search.Query), CreatedAt: search.CreatedAt, ExpiresAt: search.CreatedAt.Add(core.ReleaseLifetime), Finished: true,
		Sites: make([]releaseSearchSiteResponse, 0, len(search.Sites)),
	}
	for _, site := range search.Sites {
		one := releaseSearchSiteResponse{
			ID: site.SiteID, Name: site.SiteName, State: site.State, From: "site", Reason: site.Reason, Host: site.Host,
			Until: site.Until, Found: site.Found, Skipped: site.Skipped,
		}
		if site.State.ByBloom() {
			one.From = "bloom"
		}
		if one.Skipped == nil {
			one.Skipped = map[core.IndexerSkip]int{}
		}
		response.Finished = response.Finished && site.State != core.ReleaseSearchRunning
		response.Found += site.Found
		response.Sites = append(response.Sites, one)
	}
	return response
}

func (s *Server) handleListReleases(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	pageSize, sizeErr := parseMediaServerPageSize(query["page_size"])
	after, cursorOK := parseReleaseCursor(query["cursor"])
	var fields []httputil.FieldError
	if sizeErr != "" {
		fields = append(fields, httputil.FieldError{Field: "page_size", Code: "invalid", Message: sizeErr})
	}
	if !cursorOK {
		fields = append(fields, httputil.FieldError{Field: "cursor", Code: "invalid", Message: "must be the cursor of the page before"})
	}
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	account, _ := accountFrom(r.Context())
	releases, err := s.releaseSearches.List(r.Context(), account.ID, id, after, pageSize+1)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := releasesResponse{Items: make([]releaseResponse, 0, len(releases))}
	if len(releases) > pageSize {
		releases = releases[:pageSize]
		response.NextCursor = releaseCursor(releases[pageSize-1])
	}
	for _, release := range releases {
		response.Items = append(response.Items, releaseDTO(release))
	}
	if err := s.markBlocked(r.Context(), releases, response.Items); err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

func releaseDTO(release core.StoredRelease) releaseResponse {
	response := releaseResponse{
		ID: release.ID, SiteID: release.SiteID, SiteName: release.SiteName, Protocol: release.Protocol, Title: release.Title,
		Size: release.Size, Categories: release.Categories, Seeders: release.Seeders, Peers: release.Peers,
	}
	if response.Categories == nil {
		response.Categories = []int{}
	}
	if !release.PublishedAt.IsZero() {
		response.PublishedAt = &release.PublishedAt
	}
	return response
}

// releaseCursor has the time and the number of the last result of a page.
func releaseCursor(release core.StoredRelease) string {
	_, number, _ := strings.Cut(release.ID, ".")
	raw := release.PublishedAt.UTC().Format(time.RFC3339Nano) + "|" + number
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func parseReleaseCursor(values []string) (*core.ReleaseCursor, bool) {
	if len(values) == 0 {
		return nil, true
	}
	raw, err := base64.RawURLEncoding.DecodeString(values[0])
	if err != nil || len(values) != 1 || len(raw) > 100 {
		return nil, false
	}
	at, number, _ := strings.Cut(string(raw), "|")
	published, timeErr := time.Parse(time.RFC3339Nano, at)
	parsed, numberErr := strconv.Atoi(number)
	if timeErr != nil || numberErr != nil || parsed < 0 {
		return nil, false
	}
	return &core.ReleaseCursor{PublishedAt: published, Number: parsed}, true
}
