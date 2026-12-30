package tmdb

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	tmdbapi "github.com/BonzTM/bloom/internal/metadata/tmdb/api"
)

// maxSearchResults is the public contract's bound on one search answer;
// TMDB sends twenty per page, so more than this is not a search page.
const maxSearchResults = 100

const personMediaType = "person"

type rawSearchResult struct {
	rawTitle

	Department  string     `json:"known_for_department"`
	ProfilePath string     `json:"profile_path"`
	KnownFor    []rawTitle `json:"known_for"`
}

// Search searches TMDB for movies, series, and people, or for one of them.
func (c *Client) Search(ctx context.Context, input core.MetadataSearch) (core.MetadataSearchPage, error) {
	if err := core.ValidateMetadataSearch(input); err != nil {
		return core.MetadataSearchPage{}, err
	}
	const operation = "search"
	fetched, err := c.fetchTitle(ctx, operation, func(ctx context.Context) (*http.Response, error) {
		return c.callSearch(ctx, input)
	})
	if err != nil {
		return core.MetadataSearchPage{}, err
	}
	page, skipped, err := decodeSearchPage(fetched.body, input)
	c.observe(operation, fetched.started, fetched.status, err)
	c.observeSkipped(operation, skipped)
	if err != nil {
		return core.MetadataSearchPage{}, classifyError(operation, fetched.status, err)
	}
	return page, nil
}

// callSearch asks the narrowest TMDB search, so a page of one kind is a full
// page and not what is left of a mixed one.
func (c *Client) callSearch(ctx context.Context, input core.MetadataSearch) (*http.Response, error) {
	page := int32(input.Page) //nolint:gosec // ValidateMetadataSearch bounds this value to 1..500.
	switch searchMediaType(input) {
	case "movie":
		return c.api.SearchMovie(ctx, &tmdbapi.SearchMovieParams{Query: input.Query, Page: &page})
	case "tv":
		return c.api.SearchTv(ctx, &tmdbapi.SearchTvParams{Query: input.Query, Page: &page})
	case personMediaType:
		return c.api.SearchPerson(ctx, &tmdbapi.SearchPersonParams{Query: input.Query, Page: &page})
	default:
		return c.api.SearchMulti(ctx, &tmdbapi.SearchMultiParams{Query: input.Query, Page: &page})
	}
}

// searchMediaType is TMDB's name for the one kind searched, or empty for all.
func searchMediaType(input core.MetadataSearch) string {
	switch {
	case input.PeopleOnly:
		return personMediaType
	case input.Kind == nil:
		return ""
	case *input.Kind == core.MediaKindMovie:
		return "movie"
	default:
		return "tv"
	}
}

func decodeSearchPage(body []byte, input core.MetadataSearch) (core.MetadataSearchPage, int, error) {
	var raw rawDiscoverPage
	if err := json.Unmarshal(body, &raw); err != nil || raw.Results == nil {
		return core.MetadataSearchPage{}, 0, errors.Join(core.ErrMetadataMalformed, err)
	}
	if len(*raw.Results) > maxSearchResults {
		return core.MetadataSearchPage{}, 0, errors.Join(core.ErrMetadataMalformed, core.ErrInvalidArgument)
	}
	page := core.MetadataSearchPage{Page: input.Page, TotalPages: input.Page}
	if raw.TotalPages != nil {
		page.TotalPages = min(max(*raw.TotalPages, 0), core.MaxMetadataPage)
	}
	skipped := 0
	for _, encoded := range *raw.Results {
		if !addSearchResult(&page, encoded, searchMediaType(input)) {
			skipped++
		}
	}
	return page, skipped, nil
}

// addSearchResult files one result under its kind and reports whether it was
// usable. A single-kind search does not repeat the kind on each result.
func addSearchResult(page *core.MetadataSearchPage, encoded json.RawMessage, mediaType string) bool {
	var result rawSearchResult
	if json.Unmarshal(encoded, &result) != nil {
		return false
	}
	if mediaType == "" {
		// A missing media type is a malformed item.
		if result.MediaType == nil {
			return false
		}
		mediaType = *result.MediaType
	}
	if mediaType == personMediaType {
		person, ok := mapPersonMatch(result)
		if ok {
			page.People = append(page.People, person)
		}
		return ok
	}
	kind, known := resultKind(mediaType)
	if !known {
		// A kind Bloom does not show, such as a collection, is not malformed.
		return true
	}
	title, ok := mapSearchTitle(result.rawTitle, kind)
	if ok {
		page.Titles = append(page.Titles, title)
	}
	return ok
}

func mapPersonMatch(result rawSearchResult) (core.MetadataPersonMatch, bool) {
	name := strings.TrimSpace(value(result.Name))
	if result.ID == nil || *result.ID < 1 || *result.ID > core.MaxMetadataFilterID ||
		!core.MetadataTextValid(name, core.MaxMetadataShortTextBytes) {
		return core.MetadataPersonMatch{}, false
	}
	knownFor, _ := mapBounded(result.KnownFor, core.MaxMetadataPersonTitles, func(title rawTitle) (string, bool) {
		known := cmp.Or(value(title.Title), value(title.Name))
		return known, core.MetadataTextValid(known, core.MaxMetadataTitleBytes)
	})
	return core.MetadataPersonMatch{
		ID: *result.ID, Name: name, Department: optionalText(result.Department, maxStatusBytes),
		ProfilePath: imagePath(result.ProfilePath), KnownFor: knownFor,
	}, true
}
