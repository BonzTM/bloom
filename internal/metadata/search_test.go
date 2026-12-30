package metadata

import (
	"context"
	"errors"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

type searchTestProvider struct {
	serviceTestProvider

	calls int
	err   error
}

func (p *searchTestProvider) Search(_ context.Context, input core.MetadataSearch) (core.MetadataSearchPage, error) {
	p.calls++
	page := core.MetadataSearchPage{
		People: []core.MetadataPersonMatch{{ID: 1, Name: "Person"}}, Page: input.Page, TotalPages: 3,
	}
	for _, item := range discoveryTestItems(11) {
		page.Titles = append(page.Titles, item.MetadataTitle)
	}
	return page, p.err
}

func TestSearchTitlesCachesEachQueryAndMarksTitles(t *testing.T) {
	provider := &searchTestProvider{}
	service, states := newDetailTestService(t, provider)
	movie := core.MediaKindMovie
	for _, input := range []core.MetadataSearch{
		{Query: "Heat", Page: 1},
		{Query: "heat", Page: 1},
		{Query: "heat", Page: 2},
		{Query: "heat", Page: 1, Kind: &movie},
		{Query: "heat", Page: 1, PeopleOnly: true},
		{Query: "heat", Page: 1, PeopleOnly: true},
	} {
		results, err := service.SearchTitles(t.Context(), discoveryTestAccount, input)
		if err != nil || results.Page != input.Page || results.TotalPages != 3 || len(results.People) != 1 ||
			results.Titles[10].RequestState != core.MetadataRequestAvailable ||
			results.Titles[0].RequestState != core.MetadataRequestNone {
			t.Fatalf("SearchTitles(%+v) = %+v, %v", input, results, err)
		}
	}
	if provider.calls != 4 || states.callCount() != 6 {
		t.Fatalf("calls = provider %d states %d, want 4 and 6", provider.calls, states.callCount())
	}
}

func TestSearchTitlesRejectsInvalidInputAndDoesNotCacheFailures(t *testing.T) {
	provider := &searchTestProvider{err: core.ErrMetadataUnavailable}
	service, _ := newDetailTestService(t, provider)
	if _, err := service.SearchTitles(t.Context(), discoveryTestAccount, core.MetadataSearch{Query: "x"}); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("missing page error = %v", err)
	}
	for range 2 {
		_, err := service.SearchTitles(t.Context(), discoveryTestAccount, core.MetadataSearch{Query: "x", Page: 1})
		if !errors.Is(err, core.ErrMetadataUnavailable) {
			t.Fatalf("SearchTitles error = %v", err)
		}
	}
	if provider.calls != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.calls)
	}
}
