package tmdb

import (
	"strconv"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/BonzTM/bloom/internal/core"
	tmdbapi "github.com/BonzTM/bloom/internal/metadata/tmdb/api"
)

// A rating means little with a handful of votes, so a rating sort asks for a
// broadly seen title and a rating filter for one that is not a fluke. Series
// gather fewer votes than movies.
const (
	movieRatingSortVotes  = 300
	seriesRatingSortVotes = 150
	ratingFilterVotes     = 20
)

// watchMonetizationTypes keeps a provider filter to what a subscription, a
// free service, or an ad-supported one streams, as the title page does.
var watchMonetizationTypes = "flatrate|free|ads"

var movieSorts = map[core.MetadataSort]tmdbapi.DiscoverMovieParamsSortBy{
	core.MetadataSortPopularity:  tmdbapi.DiscoverMovieParamsSortByPopularityDesc,
	core.MetadataSortRating:      tmdbapi.DiscoverMovieParamsSortByVoteAverageDesc,
	core.MetadataSortReleaseDate: tmdbapi.DiscoverMovieParamsSortByPrimaryReleaseDateDesc,
	core.MetadataSortTitle:       tmdbapi.DiscoverMovieParamsSortByTitleAsc,
}

var seriesSorts = map[core.MetadataSort]tmdbapi.DiscoverTvParamsSortBy{
	core.MetadataSortPopularity:  tmdbapi.DiscoverTvParamsSortByPopularityDesc,
	core.MetadataSortRating:      tmdbapi.DiscoverTvParamsSortByVoteAverageDesc,
	core.MetadataSortReleaseDate: tmdbapi.DiscoverTvParamsSortByFirstAirDateDesc,
	core.MetadataSortTitle:       tmdbapi.DiscoverTvParamsSortByNameAsc,
}

func (c *Client) browseMovieParams(filter core.MetadataFilter, page int32) *tmdbapi.DiscoverMovieParams {
	sort, adult := movieSorts[filter.Sort], false
	region, monetization := c.watchFilter(filter)
	from, to := releaseRange(filter, c.clock.Now())
	return &tmdbapi.DiscoverMovieParams{
		Page: &page, SortBy: &sort, IncludeAdult: &adult,
		WithGenres: joinFilterIDs(filter.Genres, ","), WithCompanies: optionalID(filter.StudioID),
		WithKeywords: optionalID(filter.KeywordID), WithOriginalLanguage: optionalString(filter.Language),
		PrimaryReleaseDateGte: from, PrimaryReleaseDateLte: to,
		VoteAverageGte: optionalFloat(filter.MinRating), VoteCountGte: optionalFloat(minimumVotes(filter, movieRatingSortVotes)),
		WithRuntimeGte: optionalInt32(filter.RuntimeMin), WithRuntimeLte: optionalInt32(filter.RuntimeMax),
		WithWatchProviders: joinFilterIDs(filter.Providers, "|"), WatchRegion: region,
		WithWatchMonetizationTypes: monetization,
	}
}

func (c *Client) browseSeriesParams(filter core.MetadataFilter, page int32) *tmdbapi.DiscoverTvParams {
	sort, adult := seriesSorts[filter.Sort], false
	region, monetization := c.watchFilter(filter)
	from, to := releaseRange(filter, c.clock.Now())
	return &tmdbapi.DiscoverTvParams{
		Page: &page, SortBy: &sort, IncludeAdult: &adult,
		WithGenres: joinFilterIDs(filter.Genres, ","), WithNetworks: optionalInt32(filter.NetworkID),
		WithKeywords: optionalID(filter.KeywordID), WithOriginalLanguage: optionalString(filter.Language),
		FirstAirDateGte: from, FirstAirDateLte: to,
		VoteAverageGte: optionalFloat(filter.MinRating), VoteCountGte: optionalFloat(minimumVotes(filter, seriesRatingSortVotes)),
		WithRuntimeGte: optionalInt32(filter.RuntimeMin), WithRuntimeLte: optionalInt32(filter.RuntimeMax),
		WithWatchProviders: joinFilterIDs(filter.Providers, "|"), WatchRegion: region,
		WithWatchMonetizationTypes: monetization,
	}
}

// watchFilter returns the region and offer types TMDB requires beside a
// provider filter, or nothing without one.
func (c *Client) watchFilter(filter core.MetadataFilter) (region, monetization *string) {
	if len(filter.Providers) == 0 {
		return nil, nil
	}
	code := filter.Region
	if code == "" {
		code = c.region
	}
	return &code, &watchMonetizationTypes
}

func minimumVotes(filter core.MetadataFilter, sortVotes int) int {
	switch {
	case filter.Sort == core.MetadataSortRating:
		return sortVotes
	case filter.MinRating > 0:
		return ratingFilterVotes
	default:
		return 0
	}
}

// releaseRange turns the year range into dates. "Newest first" without a
// last year ends today: announced titles years away would otherwise fill the
// first pages.
func releaseRange(filter core.MetadataFilter, now time.Time) (from, to *openapi_types.Date) {
	if filter.YearFrom > 0 {
		from = &openapi_types.Date{Time: time.Date(filter.YearFrom, time.January, 1, 0, 0, 0, 0, time.UTC)}
	}
	if filter.YearTo > 0 {
		to = &openapi_types.Date{Time: time.Date(filter.YearTo, time.December, 31, 0, 0, 0, 0, time.UTC)}
	} else if filter.Sort == core.MetadataSortReleaseDate && filter.YearFrom <= now.UTC().Year() {
		to = &openapi_types.Date{Time: now.UTC()}
	}
	return from, to
}

func joinFilterIDs(ids []int, separator string) *string {
	if len(ids) == 0 {
		return nil
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.Itoa(id))
	}
	joined := strings.Join(parts, separator)
	return &joined
}

func optionalID(id int) *string {
	if id == 0 {
		return nil
	}
	return optionalString(strconv.Itoa(id))
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func optionalInt32(value int) *int32 {
	if value == 0 {
		return nil
	}
	converted := int32(value) //nolint:gosec // ValidateMetadataFilter bounds every value below MaxInt32.
	return &converted
}

func optionalFloat(value int) *float32 {
	if value == 0 {
		return nil
	}
	converted := float32(value)
	return &converted
}
