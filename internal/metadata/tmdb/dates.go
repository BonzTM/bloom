package tmdb

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	tmdbapi "github.com/BonzTM/bloom/internal/metadata/tmdb/api"
)

// The calendar reaches the client through the metadata service.
var _ core.MetadataDatesProvider = (*Client)(nil)

const (
	// maxDatedSeasons bounds the calls for one series: the season on air, and the
	// ones that are announced after it. The specials come on top.
	maxDatedSeasons = 3
	// maxSeasonEpisodes bounds one season. A daily show has about 260 a year.
	maxSeasonEpisodes = 2000
)

var movieDatesAppend = "release_dates"

// A missing or null list is a broken answer, and not a movie without dates. Otherwise the
// dates from before would be lost.
type rawMovieDates struct {
	ReleaseDates *rawResults[rawRegion] `json:"release_dates"`
}

type rawSeriesDates struct {
	// Seasons is nil in a broken answer. A series without seasons has an empty list.
	Seasons     *[]json.RawMessage `json:"seasons"`
	Status      string             `json:"status"`
	LastEpisode *rawEpisode        `json:"last_episode_to_air"`
	NextEpisode *rawEpisode        `json:"next_episode_to_air"`
}

type rawSeasonDates struct {
	Episodes *[]rawEpisode `json:"episodes"`
}

// MovieDates returns a movie with the first release of each type in the region.
func (c *Client) MovieDates(ctx context.Context, providerID string) (core.MetadataDates, error) {
	id, err := parseProviderID(providerID)
	if err != nil {
		return core.MetadataDates{}, err
	}
	const operation = "movie_dates"
	params := &tmdbapi.MovieDetailsParams{AppendToResponse: &movieDatesAppend}
	fetched, err := c.fetchTitle(withPace(ctx), operation, func(ctx context.Context) (*http.Response, error) {
		return c.api.MovieDetails(ctx, id, params)
	})
	if err != nil {
		return core.MetadataDates{}, err
	}
	dates, err := decodeMovieDates(fetched, c.region)
	c.observe(operation, fetched.started, fetched.status, err)
	return dates, err
}

func decodeMovieDates(fetched fetchedTitle, region string) (core.MetadataDates, error) {
	title, err := decodeMovieResponse(fetched.body, fetched.status)
	if err != nil {
		return core.MetadataDates{}, err
	}
	var raw rawMovieDates
	if err := json.Unmarshal(fetched.body, &raw); err != nil || raw.ReleaseDates == nil {
		return core.MetadataDates{}, malformedTitle("movie_dates", fetched.status, err)
	}
	regions := raw.ReleaseDates.Results
	// A list that is missing or null decodes to nil, and an empty one does not.
	if regions == nil || slices.ContainsFunc(regions, func(r rawRegion) bool { return r.Code == region && r.Releases == nil }) {
		return core.MetadataDates{}, malformedTitle("movie_dates", fetched.status, nil)
	}
	return core.NewMovieDates(title, releaseDates(regionReleases(regions, region))), nil
}

// SeriesDates returns a series with the episodes of the season on air, of the
// announced ones, and of the specials. TMDB names only one next episode in the
// series itself, so each season takes one more call.
func (c *Client) SeriesDates(ctx context.Context, providerID string) (core.MetadataSeriesDates, error) {
	id, err := parseProviderID(providerID)
	if err != nil {
		return core.MetadataSeriesDates{}, err
	}
	const operation = "series_dates"
	fetched, err := c.fetchTitle(withPace(ctx), operation, func(ctx context.Context) (*http.Response, error) {
		return c.api.TvSeriesDetails(ctx, id, nil)
	})
	if err != nil {
		return core.MetadataSeriesDates{}, err
	}
	series, raw, err := c.decodeSeriesDates(fetched)
	c.observe(operation, fetched.started, fetched.status, err)
	if err != nil {
		return core.MetadataSeriesDates{}, err
	}
	dates := core.MetadataSeriesDates{
		MetadataTitle: series.MetadataTitle, Ended: seriesEnded(raw), Seasons: series.Seasons,
	}
	for _, number := range datedSeasons(series.Seasons, raw, c.clock.Now()) {
		episodes, err := c.seasonDates(ctx, id, number)
		if err != nil {
			return core.MetadataSeriesDates{}, err
		}
		dates.Dates = append(dates.Dates, episodes...)
	}
	return dates, nil
}

func (c *Client) decodeSeriesDates(fetched fetchedTitle) (core.MetadataSeries, rawSeriesDates, error) {
	series, skipped, err := decodeSeriesResponse(fetched.body, fetched.status, true)
	if err != nil {
		return core.MetadataSeries{}, rawSeriesDates{}, err
	}
	c.observeSkipped("series_dates", skipped)
	var raw rawSeriesDates
	if err := json.Unmarshal(fetched.body, &raw); err != nil || raw.Seasons == nil {
		return core.MetadataSeries{}, rawSeriesDates{}, malformedTitle("series_dates", fetched.status, err)
	}
	return series, raw, nil
}

func seriesEnded(raw rawSeriesDates) bool {
	return raw.NextEpisode == nil && (raw.Status == "Ended" || raw.Status == "Canceled")
}

// datedSeasons are the seasons to read: the one on air, those after it, and the
// specials. A series that has ended gets no specials.
func datedSeasons(seasons []core.MetadataSeason, raw rawSeriesDates, now time.Time) []int {
	first := seasonOnAir(seasons, raw, now)
	numbers := make([]int, 0, len(seasons))
	specials := false
	for _, season := range seasons {
		if season.Number == 0 {
			specials = !seriesEnded(raw)
		} else if season.Number >= first {
			numbers = append(numbers, season.Number)
		}
	}
	slices.Sort(numbers)
	numbers = numbers[:min(len(numbers), maxDatedSeasons)]
	if specials {
		numbers = append(numbers, 0)
	}
	return numbers
}

// seasonOnAir is the season of the last or of the next episode, whichever is
// earlier. Without a regular one it is the newest season that has begun, and 0 when
// none has: then the first announced season is the next one.
func seasonOnAir(seasons []core.MetadataSeason, raw rawSeriesDates, now time.Time) int {
	named, begun := 0, 0
	for _, episode := range []*rawEpisode{raw.LastEpisode, raw.NextEpisode} {
		if episode != nil && episode.Season > 0 && (named == 0 || episode.Season < named) {
			named = episode.Season
		}
	}
	for _, season := range seasons {
		if season.AirDate != nil && !season.AirDate.After(now) {
			begun = max(begun, season.Number)
		}
	}
	return cmp.Or(named, begun)
}

func (c *Client) seasonDates(ctx context.Context, seriesID int32, number int) ([]core.MetadataDate, error) {
	const operation = "season_dates"
	fetched, err := c.fetchTitle(withPace(ctx), operation, func(ctx context.Context) (*http.Response, error) {
		return c.api.TvSeasonDetails(ctx, seriesID, int32(number), nil) //nolint:gosec // ValidateMetadataSeasons bounds it.
	})
	if err != nil {
		return nil, fmt.Errorf("season %d: %w", number, err)
	}
	dates, skipped, err := decodeSeasonDates(fetched, number)
	c.observe(operation, fetched.started, fetched.status, err)
	c.observeSkipped(operation, skipped)
	return dates, err
}

// decodeSeasonDates keeps the episodes with a day. One that has none yet is not in
// the calendar, and one with a wrong number is counted.
func decodeSeasonDates(fetched fetchedTitle, number int) (dates []core.MetadataDate, skipped int, err error) {
	var raw rawSeasonDates
	if err := json.Unmarshal(fetched.body, &raw); err != nil || raw.Episodes == nil || len(*raw.Episodes) > maxSeasonEpisodes {
		return nil, 0, malformedTitle("season_dates", fetched.status, err)
	}
	for _, encoded := range *raw.Episodes {
		encoded.Season = number
		episode := nextEpisode(&encoded)
		if episode == nil {
			skipped++
			continue
		}
		if episode.AirDate == nil {
			continue
		}
		dates = append(dates, core.MetadataDate{
			Day: core.NewCalendarDay(*episode.AirDate), Type: core.CalendarReleaseEpisode,
			Season: number, Episode: episode.Episode, EpisodeName: episode.Name,
		})
	}
	return dates, skipped, nil
}
