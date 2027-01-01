package metadata

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

type datesTestProvider struct {
	airedTestProvider

	movieDates, seriesDates int
	err                     error
}

func (p *datesTestProvider) MovieDates(_ context.Context, id string) (core.MetadataDates, error) {
	p.movieDates++
	return core.MetadataDates{MetadataTitle: availabilityTestTitle(core.MediaKindMovie, id)}, p.err
}

func (p *datesTestProvider) SeriesDates(_ context.Context, id string) (core.MetadataSeriesDates, error) {
	p.seriesDates++
	return core.MetadataSeriesDates{
		MetadataTitle: availabilityTestTitle(core.MediaKindSeries, id),
		Seasons:       []core.MetadataSeason{{Number: 0, EpisodeCount: 2}, {Number: 1, EpisodeCount: 8, AiredEpisodes: 8}},
	}, p.err
}

func (p *datesTestProvider) Probe(context.Context) error { return p.err }

// Nothing is asked twice: an open title page has the dates of a movie already.
func TestMovieDatesComeFromAnOpenTitlePage(t *testing.T) {
	provider := &datesTestProvider{}
	service, _ := newDetailTestService(t, provider)
	if _, err := service.MovieDates(t.Context(), "99"); err != nil || provider.movieDates != 1 {
		t.Fatalf("without a page: %v after %d reads, want one", err, provider.movieDates)
	}
	service.cache.put(
		cacheKey{provider: core.MetadataProviderTMDB, resource: detailResource, kind: core.MediaKindMovie, id: "99"},
		cacheValue{movie: core.MetadataMovieDetail{
			MetadataTitle: availabilityTestTitle(core.MediaKindMovie, "99"),
			Details: core.MetadataDetails{ReleaseDates: []core.MetadataReleaseDate{{
				Type: core.MetadataReleaseDigital, Date: time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC),
			}}},
		}},
	)
	dates, err := service.MovieDates(t.Context(), "99")
	if err != nil || provider.movieDates != 1 || len(dates.Dates) != 1 || dates.Dates[0].Day != "2027-03-01" || dates.Title != "Title 99" {
		t.Fatalf("with a page: %+v, %v after %d reads, want the stored date", dates, err, provider.movieDates)
	}
}

// Nothing is asked twice: lists know from the calendar how far a held series is.
func TestSeriesDatesServeTheAvailabilityOfLists(t *testing.T) {
	provider := &datesTestProvider{}
	service, states := newDetailTestService(t, provider)
	if _, err := service.SeriesDates(t.Context(), "2"); err != nil {
		t.Fatal(err)
	}
	provider.titles = []core.MetadataTitle{availabilityTestTitle(core.MediaKindSeries, "2")}
	states.holdings = map[core.MetadataTitleKey]core.TitleHoldings{
		core.MetadataKey(provider.titles[0]): {Copies: 1, Episodes: map[int]int{1: 8}},
	}
	if got := searchOnce(t, service); got[0] != core.TitleAvailable || provider.seriesCalls.Load() != 0 {
		t.Fatalf("availability = %v after %d more reads, want available and none", got, provider.seriesCalls.Load())
	}
}

func TestDatesReportTheFailureOfTheProvider(t *testing.T) {
	service, _ := newDetailTestService(t, &datesTestProvider{err: core.ErrMetadataUnavailable})
	if _, err := service.MovieDates(t.Context(), "1"); !errors.Is(err, core.ErrMetadataUnavailable) {
		t.Errorf("movie: %v", err)
	}
	if _, err := service.SeriesDates(t.Context(), "1"); !errors.Is(err, core.ErrMetadataUnavailable) {
		t.Errorf("series: %v", err)
	}
	if err := service.Probe(t.Context()); !errors.Is(err, core.ErrMetadataUnavailable) {
		t.Errorf("probe: %v", err)
	}
	if _, err := service.SeriesDates(t.Context(), "x"); !errors.Is(err, core.ErrInvalidArgument) {
		t.Errorf("wrong number: %v", err)
	}
	unable, _ := newDetailTestService(t, &airedTestProvider{})
	if _, err := unable.MovieDates(t.Context(), "1"); err == nil {
		t.Error("a provider without dates gave some")
	}
}
