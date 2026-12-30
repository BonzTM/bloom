package tmdb

import (
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const maxSeriesSeasons = 100

type rawTitleList struct {
	Results *[]json.RawMessage `json:"results"`
}

type rawTitle struct {
	BackdropPath *string `json:"backdrop_path"`
	FirstAirDate *string `json:"first_air_date"`
	ID           *int    `json:"id"`
	MediaType    *string `json:"media_type"`
	Name         *string `json:"name"`
	Overview     *string `json:"overview"`
	PosterPath   *string `json:"poster_path"`
	ReleaseDate  *string `json:"release_date"`
	Title        *string `json:"title"`
}

type rawSeries struct {
	rawTitle
	Seasons     *[]json.RawMessage `json:"seasons"`
	LastEpisode json.RawMessage    `json:"last_episode_to_air"`
}

type rawSeason struct {
	AirDate      *string `json:"air_date"`
	EpisodeCount *int    `json:"episode_count"`
	Name         *string `json:"name"`
	SeasonNumber *int    `json:"season_number"`
}

func mapSearchTitle(result rawTitle, kind core.MediaKind) (core.MetadataTitle, bool) {
	if result.ID == nil {
		return core.MetadataTitle{}, false
	}
	title, date := value(result.Title), value(result.ReleaseDate)
	if kind == core.MediaKindSeries {
		title, date = value(result.Name), value(result.FirstAirDate)
	}
	item := mapTitle(kind, *result.ID, title, date, result.Overview, result.PosterPath, result.BackdropPath)
	return item, core.ValidateMetadataTitle(item) == nil
}

func resultKind(mediaType string) (core.MediaKind, bool) {
	switch mediaType {
	case "movie":
		return core.MediaKindMovie, true
	case "tv":
		return core.MediaKindSeries, true
	default:
		return "", false
	}
}

func decodeMovieResponse(body []byte, status int) (core.MetadataTitle, error) {
	var raw rawTitle
	if err := json.Unmarshal(body, &raw); err != nil || raw.ID == nil || raw.Title == nil {
		return core.MetadataTitle{}, malformedTitle("movie", status, err)
	}
	title := mapTitle(
		core.MediaKindMovie, *raw.ID, *raw.Title, value(raw.ReleaseDate), raw.Overview, raw.PosterPath, raw.BackdropPath,
	)
	if err := core.ValidateMetadataTitle(title); err != nil {
		return core.MetadataTitle{}, malformedTitle("movie", status, err)
	}
	return title, nil
}

func decodeSeriesResponse(body []byte, status int, includeSpecials bool) (core.MetadataSeries, int, error) {
	var raw rawSeries
	if err := json.Unmarshal(body, &raw); err != nil || raw.ID == nil || raw.Name == nil {
		return core.MetadataSeries{}, 0, malformedTitle("series", status, err)
	}
	title := mapTitle(
		core.MediaKindSeries, *raw.ID, *raw.Name, value(raw.FirstAirDate), raw.Overview, raw.PosterPath, raw.BackdropPath,
	)
	if err := core.ValidateMetadataTitle(title); err != nil {
		return core.MetadataSeries{}, 0, malformedTitle("series", status, err)
	}
	var encoded []json.RawMessage
	if raw.Seasons != nil {
		encoded = *raw.Seasons
	}
	seasons, skipped := mapSeasons(encoded, includeSpecials)
	setAiredEpisodes(seasons, lastAiredEpisode(raw.LastEpisode))
	return core.MetadataSeries{MetadataTitle: title, Seasons: seasons}, skipped, nil
}

// lastAiredEpisode decodes the newest broadcast episode, or nil when the
// provider names none. A special does not say how far a regular season got.
func lastAiredEpisode(encoded json.RawMessage) *core.MetadataEpisode {
	var raw *rawEpisode
	if len(encoded) == 0 || json.Unmarshal(encoded, &raw) != nil {
		return nil
	}
	episode := nextEpisode(raw)
	if episode == nil || episode.Season < 1 || episode.Episode < 1 {
		return nil
	}
	return episode
}

// setAiredEpisodes counts what has been broadcast: all of an earlier season,
// the newest season up to its last aired episode, and nothing later. The count
// never exceeds the season, which also covers series numbered across seasons.
func setAiredEpisodes(seasons []core.MetadataSeason, last *core.MetadataEpisode) {
	for index := range seasons {
		season := &seasons[index]
		switch {
		case last == nil || season.Number < last.Season:
			season.AiredEpisodes = season.EpisodeCount
		case season.Number == last.Season:
			season.AiredEpisodes = min(last.Episode, season.EpisodeCount)
		}
	}
}

func mapSeasons(encoded []json.RawMessage, includeSpecials bool) ([]core.MetadataSeason, int) {
	limit := min(len(encoded), maxSeriesSeasons)
	seasons := make([]core.MetadataSeason, 0, limit)
	seen := make(map[int]struct{}, limit)
	skipped := len(encoded) - limit
	for _, item := range encoded[:limit] {
		var raw rawSeason
		if err := json.Unmarshal(item, &raw); err != nil {
			skipped++
			continue
		}
		if raw.SeasonNumber != nil && !includeSpecials && *raw.SeasonNumber == 0 {
			continue
		}
		season, ok := mapSeason(raw, includeSpecials)
		if _, duplicate := seen[season.Number]; duplicate {
			ok = false
		}
		if !ok {
			skipped++
			continue
		}
		seen[season.Number] = struct{}{}
		seasons = append(seasons, season)
	}
	return seasons, skipped
}

func mapSeason(raw rawSeason, includeSpecials bool) (core.MetadataSeason, bool) {
	if raw.SeasonNumber == nil || raw.Name == nil || raw.EpisodeCount == nil {
		return core.MetadataSeason{}, false
	}
	season := core.MetadataSeason{
		Number: *raw.SeasonNumber, Name: *raw.Name, EpisodeCount: *raw.EpisodeCount,
		AirDate: parseDate(value(raw.AirDate)),
	}
	return season, core.ValidateMetadataSeasons([]core.MetadataSeason{season}, includeSpecials) == nil
}

func mapTitle(
	kind core.MediaKind,
	id int,
	title string,
	date string,
	overview *string,
	posterPath *string,
	backdropPath *string,
) core.MetadataTitle {
	return core.MetadataTitle{
		Kind: kind, Provider: core.MetadataProviderTMDB, ProviderID: strconv.Itoa(id), Title: title,
		Year: yearFromDate(date), Overview: value(overview), PosterPath: value(posterPath), BackdropPath: value(backdropPath),
	}
}

func malformedTitle(operation string, status int, err error) error {
	if err == nil {
		err = core.ErrInvalidArgument
	}
	return classifyError(operation, status, errors.Join(core.ErrMetadataMalformed, err))
}

func parseDate(value string) *time.Time {
	if value == "" {
		return nil
	}
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return nil
	}
	return &parsed
}
