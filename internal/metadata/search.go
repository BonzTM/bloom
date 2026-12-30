package metadata

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
)

// Search returns one cached or upstream page of matches. A search follows
// each keystroke and is often cancelled, so callers never share one upstream
// call: one person typing on must not fail another's identical search.
func (s *Service) Search(ctx context.Context, input core.MetadataSearch) (core.MetadataSearchPage, error) {
	key := cacheKey{provider: core.MetadataProviderTMDB, resource: "search", id: searchCacheID(input)}
	if value, ok := s.cache.get(key); ok {
		return value.search, nil
	}
	provider, err := s.loadProvider(ctx, core.MetadataProviderTMDB)
	if err != nil {
		return core.MetadataSearchPage{}, err
	}
	page, err := provider.Search(ctx, input)
	if err != nil {
		return core.MetadataSearchPage{}, s.providerError(ctx, "search metadata", err)
	}
	s.cache.put(key, cacheValue{search: page})
	return page, nil
}

// SearchTitles returns one page of matches with the caller's request state on every title.
func (s *Service) SearchTitles(
	ctx context.Context, accountID string, input core.MetadataSearch,
) (core.MetadataSearchResults, error) {
	if !core.ValidID(accountID) || core.ValidateMetadataSearch(input) != nil {
		return core.MetadataSearchResults{}, core.ErrInvalidArgument
	}
	page, err := s.Search(ctx, input)
	if err != nil {
		return core.MetadataSearchResults{}, err
	}
	items := make([]core.MetadataDiscoverItem, 0, len(page.Titles))
	for _, title := range page.Titles {
		items = append(items, core.MetadataDiscoverItem{MetadataTitle: title, RequestState: core.MetadataRequestNone})
	}
	items, err = s.relatedStates(ctx, accountID, items)
	if err != nil {
		return core.MetadataSearchResults{}, err
	}
	return core.MetadataSearchResults{
		Titles: items, People: page.People, Page: page.Page, TotalPages: page.TotalPages,
	}, nil
}

func searchCacheID(input core.MetadataSearch) string {
	scope := "all"
	switch {
	case input.PeopleOnly:
		scope = "person"
	case input.Kind != nil:
		scope = string(*input.Kind)
	}
	// TMDB ignores case, so one query typed two ways is one entry.
	return scope + ":" + strconv.Itoa(input.Page) + ":" + strings.ToLower(input.Query)
}

func cloneSearchPage(page core.MetadataSearchPage) core.MetadataSearchPage {
	page.Titles = slices.Clone(page.Titles)
	page.People = slices.Clone(page.People)
	return page
}
