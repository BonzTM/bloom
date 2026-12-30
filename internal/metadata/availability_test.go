package metadata

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

type airedTestProvider struct {
	detailTestProvider
	seriesCalls atomic.Int32
	seriesErr   error
	titles      []core.MetadataTitle
}

func (p *airedTestProvider) Search(context.Context, core.MetadataSearch) (core.MetadataSearchPage, error) {
	return core.MetadataSearchPage{Titles: p.titles, Page: 1, TotalPages: 1}, nil
}

func (p *airedTestProvider) Series(_ context.Context, id string, _ bool) (core.MetadataSeries, error) {
	p.seriesCalls.Add(1)
	return core.MetadataSeries{
		MetadataTitle: availabilityTestTitle(core.MediaKindSeries, id),
		Seasons:       []core.MetadataSeason{{Number: 1, Name: "Season 1", EpisodeCount: 8, AiredEpisodes: 8}},
	}, p.seriesErr
}

func availabilityTestTitle(kind core.MediaKind, id string) core.MetadataTitle {
	return core.MetadataTitle{Kind: kind, Provider: core.MetadataProviderTMDB, ProviderID: id, Title: "Title " + id}
}

func searchAvailability(t *testing.T, provider *airedTestProvider) ([]core.TitleAvailability, *Service) {
	t.Helper()
	service, states := newDetailTestService(t, provider)
	provider.titles = []core.MetadataTitle{
		availabilityTestTitle(core.MediaKindMovie, "1"), availabilityTestTitle(core.MediaKindSeries, "2"),
		availabilityTestTitle(core.MediaKindSeries, "3"), availabilityTestTitle(core.MediaKindSeries, "4"),
	}
	states.holdings = map[core.MetadataTitleKey]core.TitleHoldings{
		core.MetadataKey(provider.titles[0]): {Copies: 1},
		core.MetadataKey(provider.titles[1]): {Copies: 1, Episodes: map[int]int{1: 8}},
		core.MetadataKey(provider.titles[2]): {Copies: 1, Episodes: map[int]int{1: 2}},
		core.MetadataKey(provider.titles[3]): {Open: map[int]core.TitleAvailability{1: core.TitleRequested}},
	}
	return searchOnce(t, service), service
}

func searchOnce(t *testing.T, service *Service) []core.TitleAvailability {
	t.Helper()
	items, err := service.SearchTitles(t.Context(), detailTestAccount, core.MetadataSearch{Query: "title", Page: 1})
	if err != nil {
		t.Fatalf("SearchTitles: %v", err)
	}
	got := make([]core.TitleAvailability, 0, len(items.Titles))
	for _, item := range items.Titles {
		got = append(got, item.Availability)
	}
	return got
}

func TestSearchTitlesReportsAvailability(t *testing.T) {
	provider := &airedTestProvider{}
	got, service := searchAvailability(t, provider)
	want := []core.TitleAvailability{core.TitleAvailable, core.TitleAvailable, core.TitlePartial, core.TitleRequested}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("availability = %v, want %v", got, want)
		}
	}
	searchOnce(t, service)
	// Only the two held series need season facts, and only once.
	if calls := provider.seriesCalls.Load(); calls != 2 {
		t.Fatalf("series reads = %d, want 2", calls)
	}
}

func TestSearchTitlesKeepsHeldSeriesPartialWithoutSeasonFacts(t *testing.T) {
	got, _ := searchAvailability(t, &airedTestProvider{seriesErr: core.ErrMetadataUnavailable})
	if got[1] != core.TitlePartial || got[0] != core.TitleAvailable {
		t.Fatalf("availability = %v", got)
	}
}

func TestSearchTitlesRejectsAnUnknownCaller(t *testing.T) {
	service, _ := newDetailTestService(t, &airedTestProvider{})
	if _, err := service.SearchTitles(t.Context(), "", core.MetadataSearch{Query: "x", Page: 1}); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("error = %v, want ErrInvalidArgument", err)
	}
}

func TestMovieDetailNamesClaimedProfiles(t *testing.T) {
	service, states := newDetailTestService(t, &detailTestProvider{})
	states.claims = []core.ProfileClaim{{ProfileID: "copy"}}
	movie, err := service.MovieDetail(t.Context(), detailTestAccount, "99")
	if err != nil || len(movie.ClaimedProfiles) != 1 || movie.ClaimedProfiles[0] != "copy" {
		t.Fatalf("claimed = %v, %v", movie.ClaimedProfiles, err)
	}
}
