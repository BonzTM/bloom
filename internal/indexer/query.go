package indexer

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	categoryMovies = 2000
	categorySeries = 5000
)

// fit turns what a person looks for into a query that a site understands: by ID where it
// can, and by name otherwise. It never uses a parameter that the site does not offer, and
// returns false when the site offers no search for it.
func fit(wanted core.ReleaseQuery, offered core.IndexerCapabilities) (core.IndexerQuery, bool) {
	var query core.IndexerQuery
	var found bool
	switch wanted.Kind {
	case core.ReleaseMovie:
		query, found = fitMovie(wanted, offered)
		query.Categories = mainCategory(offered, categoryMovies)
	case core.ReleaseSeries:
		query, found = fitSeries(wanted, offered)
		query.Categories = mainCategory(offered, categorySeries)
	case core.ReleaseText:
		query, found = fitText(wanted.Text, offered, core.IndexerSearchText, core.IndexerSearchMovie, core.IndexerSearchSeries)
	}
	return query, found
}

func fitMovie(wanted core.ReleaseQuery, offered core.IndexerCapabilities) (core.IndexerQuery, bool) {
	takes := parametersOf(offered, core.IndexerSearchMovie)
	query := core.IndexerQuery{Mode: core.IndexerSearchMovie}
	if fitID(&query, wanted, takes) {
		return query, true
	}
	name := wanted.Text
	if wanted.Year > 0 {
		name += " " + strconv.Itoa(wanted.Year)
	}
	return fitText(name, offered, core.IndexerSearchMovie, core.IndexerSearchText)
}

func fitSeries(wanted core.ReleaseQuery, offered core.IndexerCapabilities) (core.IndexerQuery, bool) {
	takes := parametersOf(offered, core.IndexerSearchSeries)
	narrows := (wanted.Season == nil || takes("season")) && (wanted.Episode == nil || takes("ep"))
	query := core.IndexerQuery{Mode: core.IndexerSearchSeries}
	if narrows {
		query.Season = wanted.Season
		if wanted.Episode != nil {
			query.Episode = strconv.Itoa(*wanted.Episode)
		}
		if fitID(&query, wanted, takes) {
			return query, true
		}
		if takes("q") && wanted.Text != "" {
			query.Text = wanted.Text
			return query, true
		}
	}
	return fitText(strings.TrimSpace(wanted.Text+" "+episodeName(wanted)), offered, core.IndexerSearchText, core.IndexerSearchSeries)
}

// fitID uses one ID. A site can read several as conditions that must all hold.
func fitID(query *core.IndexerQuery, wanted core.ReleaseQuery, takes func(string) bool) bool {
	for _, known := range []struct {
		parameter, id string
		field         *string
	}{
		{"tvdbid", wanted.TVDBID, &query.TVDBID}, {"imdbid", wanted.IMDbID, &query.IMDbID}, {"tmdbid", wanted.TMDBID, &query.TMDBID},
	} {
		if known.id != "" && takes(known.parameter) {
			*known.field = known.id
			return true
		}
	}
	return false
}

// fitText uses the first mode that takes a text.
func fitText(text string, offered core.IndexerCapabilities, modes ...core.IndexerSearchMode) (core.IndexerQuery, bool) {
	for _, mode := range modes {
		if text != "" && parametersOf(offered, mode)("q") {
			return core.IndexerQuery{Mode: mode, Text: text}, true
		}
	}
	return core.IndexerQuery{}, false
}

func parametersOf(offered core.IndexerCapabilities, mode core.IndexerSearchMode) func(string) bool {
	return func(parameter string) bool { return slices.Contains(offered.Modes[mode], parameter) }
}

// episodeName is how releases name a season or an episode.
func episodeName(wanted core.ReleaseQuery) string {
	switch {
	case wanted.Season == nil:
		return ""
	case wanted.Episode == nil:
		return fmt.Sprintf("S%02d", *wanted.Season)
	default:
		return fmt.Sprintf("S%02dE%02d", *wanted.Season, *wanted.Episode)
	}
}

// mainCategory is empty for a site that does not have the category, so that a list with
// other numbers does not hide everything.
func mainCategory(offered core.IndexerCapabilities, category int) []int {
	if !slices.Contains(offered.Categories, category) {
		return nil
	}
	return []int{category}
}
