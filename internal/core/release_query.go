package core

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxReleaseTextBytes = 200
	maxReleaseNumber    = 100_000
	firstTitleYear      = 1870
	lastTitleYear       = 2200
)

var (
	imdbID   = regexp.MustCompile(`^tt[0-9]{1,10}$`)
	numberID = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
)

// ReleaseQueryError names the part of a search that cannot be used.
type ReleaseQueryError struct{ Field string }

func (e *ReleaseQueryError) Error() string { return "release search " + e.Field + ": invalid" }

// Unwrap makes it an invalid argument for every caller that does not look closer.
func (*ReleaseQueryError) Unwrap() error { return ErrInvalidArgument }

// NormalizeReleaseQuery checks what a person looks for, and makes one space of several. Its
// error is a *ReleaseQueryError.
func NormalizeReleaseQuery(query ReleaseQuery) (ReleaseQuery, error) {
	if !utf8.ValidString(query.Text) || strings.ContainsFunc(query.Text, unicode.IsControl) || len(query.Text) > maxReleaseTextBytes {
		return ReleaseQuery{}, &ReleaseQueryError{Field: "text"}
	}
	query.Text = strings.Join(strings.Fields(query.Text), " ")
	for _, check := range []struct {
		field string
		valid bool
	}{
		{"kind", query.Kind == ReleaseText || query.Kind == ReleaseMovie || query.Kind == ReleaseSeries},
		{"year", query.Year == 0 || query.Kind != ReleaseText && query.Year >= firstTitleYear && query.Year <= lastTitleYear},
		{"imdb_id", query.IMDbID == "" || query.Kind != ReleaseText && imdbID.MatchString(query.IMDbID)},
		{"tmdb_id", query.TMDBID == "" || query.Kind != ReleaseText && numberID.MatchString(query.TMDBID)},
		{"tvdb_id", query.TVDBID == "" || query.Kind == ReleaseSeries && numberID.MatchString(query.TVDBID)},
		{"season", query.Season == nil || query.Kind == ReleaseSeries && *query.Season >= 0 && *query.Season <= maxReleaseNumber},
		{"episode", query.Episode == nil || query.Season != nil && *query.Episode >= 0 && *query.Episode <= maxReleaseNumber},
		{"text", query.Text != "" || query.Kind != ReleaseText && query.IMDbID+query.TMDBID+query.TVDBID != ""},
	} {
		if !check.valid {
			return ReleaseQuery{}, &ReleaseQueryError{Field: check.field}
		}
	}
	return query, nil
}

// Title is the movie or series of a title page. It is empty without a TMDB ID, which only a
// title page has.
func (q ReleaseQuery) Title() WantedTitle {
	tmdbID, err := strconv.ParseInt(q.TMDBID, 10, 64)
	kinds := map[ReleaseKind]MediaKind{ReleaseMovie: MediaKindMovie, ReleaseSeries: MediaKindSeries}
	kind, titled := kinds[q.Kind]
	if err != nil || !titled {
		return WantedTitle{}
	}
	return WantedTitle{Kind: kind, TMDBID: tmdbID, Name: q.Text, Year: q.Year, Season: q.Season, Episode: q.Episode}
}
