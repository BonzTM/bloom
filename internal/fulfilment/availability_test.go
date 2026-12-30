package fulfilment

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

type presenceStub struct {
	presence core.TitlePresence
	err      error
}

func (s presenceStub) TitlePresence(
	context.Context, core.MediaKind, core.MetadataProviderKind, string, []int,
) (core.TitlePresence, error) {
	return s.presence, s.err
}

type seriesStub struct {
	aired int
	err   error
}

func (s seriesStub) Series(context.Context, string, bool) (core.MetadataSeries, error) {
	return core.MetadataSeries{Seasons: []core.MetadataSeason{{Number: 1, EpisodeCount: 10, AiredEpisodes: s.aired}}}, s.err
}

func seasonPresence(episodes int) core.TitlePresence {
	presence := core.TitlePresence{Found: true}
	if episodes > 0 {
		presence.AddEpisodes(1, 1, episodes)
	}
	return presence
}

func TestMediaAvailabilityCompletesSeasons(t *testing.T) {
	complete := core.DownloadProgress{HasFile: true, SeasonFiles: map[int]int{1: 5}}
	tests := map[string]struct {
		episodes    int
		series      seriesStub
		progress    core.DownloadProgress
		progressErr error
		want        bool
	}{
		"one of ten episodes":                   {episodes: 1, series: seriesStub{aired: 10}},
		"every aired episode":                   {episodes: 10, series: seriesStub{aired: 10}, want: true},
		"airing season holds all aired so far":  {episodes: 4, series: seriesStub{aired: 4}, want: true},
		"nothing aired yet":                     {episodes: 0, series: seriesStub{aired: 0}, progress: complete},
		"manager numbers the season shorter":    {episodes: 5, series: seriesStub{aired: 10}, progress: complete, want: true},
		"manager done, server still scanning":   {episodes: 4, series: seriesStub{aired: 10}, progress: complete},
		"metadata down, manager confirms":       {episodes: 5, series: seriesStub{err: core.ErrMetadataUnavailable}, progress: complete, want: true},
		"metadata down, manager unreachable":    {episodes: 5, series: seriesStub{err: core.ErrMetadataUnavailable}, progressErr: core.ErrNotFound},
		"incomplete and manager gone stay open": {episodes: 1, series: seriesStub{aired: 10}, progressErr: core.ErrNotFound},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			fixture := newManagerFixture(t)
			fixture.progress, fixture.progressErr = test.progress, test.progressErr
			got, err := MediaAvailability{
				MediaServers: presenceStub{presence: seasonPresence(test.episodes)}, Metadata: test.series,
				Download: fixture, Logger: slog.New(slog.DiscardHandler),
			}.Available(t.Context(), core.MediaRequest{Kind: core.MediaKindSeries, Seasons: []core.RequestSeason{{Number: 1}}})
			if err != nil || got != test.want {
				t.Fatalf("Available = %t, %v; want %t", got, err, test.want)
			}
		})
	}
}

func TestMediaAvailabilityReturnsServerFailures(t *testing.T) {
	failure := errors.New("server down")
	_, err := MediaAvailability{MediaServers: presenceStub{err: failure}}.Available(t.Context(), core.MediaRequest{Kind: core.MediaKindMovie})
	if !errors.Is(err, failure) {
		t.Fatalf("Available error = %v, want %v", err, failure)
	}
}

func TestSeparateCopyWaitsForItsOwnFiles(t *testing.T) {
	fixture := newManagerFixture(t)
	availability := SeparateCopyAvailability{
		Profiles: fixture, Download: DownloadAvailability{Download: fixture},
		Next: MediaAvailability{MediaServers: presenceStub{presence: core.TitlePresence{Found: true}}},
	}
	movie := core.MediaRequest{Kind: core.MediaKindMovie, ProfileID: "profile"}
	for name, test := range map[string]struct{ separate, hasFile, want bool }{
		"ordinary profile accepts the held copy": {false, false, true},
		"separate copy is still downloading":     {true, false, false},
		"separate copy arrived":                  {true, true, true},
	} {
		fixture.profile.SeparateCopy, fixture.progress.HasFile = test.separate, test.hasFile
		if got, err := availability.Available(t.Context(), movie); err != nil || got != test.want {
			t.Fatalf("%s = %t, %v; want %t", name, got, err, test.want)
		}
	}
	fixture.profile.SeparateCopy, fixture.progressErr = true, core.ErrNotFound
	if _, err := availability.Available(t.Context(), movie); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing manager error = %v", err)
	}
}
