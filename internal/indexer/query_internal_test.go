package indexer

import (
	"reflect"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// IX-13: a site that can search by ID is asked by ID, and another one by name. No site gets
// a parameter that it does not offer.
func TestEachSiteIsAskedInItsOwnWay(t *testing.T) {
	season, episode := 1, 2
	movie := core.ReleaseQuery{Kind: core.ReleaseMovie, Text: "Heat", Year: 1995, IMDbID: "tt0113277", TMDBID: "949"}
	show := core.ReleaseQuery{Kind: core.ReleaseSeries, Text: "Severance", TVDBID: "371980", Season: &season, Episode: &episode}
	full := core.ReleaseQuery{Kind: core.ReleaseSeries, Text: "Severance", TVDBID: "371980", Season: &season}
	text := core.ReleaseQuery{Kind: core.ReleaseText, Text: "ubuntu"}
	byID := core.IndexerCapabilities{
		Modes: map[core.IndexerSearchMode][]string{
			core.IndexerSearchText: {"q"}, core.IndexerSearchMovie: {"q", "imdbid", "tmdbid"}, core.IndexerSearchSeries: {"q", "tvdbid", "season", "ep"},
		},
		Categories: []int{2000, 5000},
	}
	byName := core.IndexerCapabilities{Modes: map[core.IndexerSearchMode][]string{core.IndexerSearchText: {"q"}}}
	noEpisodes := core.IndexerCapabilities{Modes: map[core.IndexerSearchMode][]string{core.IndexerSearchText: {"q"}, core.IndexerSearchSeries: {"q", "tvdbid"}}}
	noNumbers := core.IndexerCapabilities{Modes: map[core.IndexerSearchMode][]string{core.IndexerSearchText: {"q"}, core.IndexerSearchSeries: {"q", "tvdbid", "season"}}}
	onlyIDs := core.IndexerCapabilities{Modes: map[core.IndexerSearchMode][]string{core.IndexerSearchMovie: {"imdbid"}}}
	for name, test := range map[string]struct {
		wanted  core.ReleaseQuery
		offered core.IndexerCapabilities
		want    core.IndexerQuery
		found   bool
	}{
		"a movie by ID":                    {movie, byID, core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "tt0113277", Categories: []int{2000}}, true},
		"a movie by name":                  {movie, byName, core.IndexerQuery{Mode: core.IndexerSearchText, Text: "Heat 1995"}, true},
		"an episode by ID":                 {show, byID, core.IndexerQuery{Mode: core.IndexerSearchSeries, TVDBID: "371980", Season: &season, Episode: "2", Categories: []int{5000}}, true},
		"an episode by name":               {show, byName, core.IndexerQuery{Mode: core.IndexerSearchText, Text: "Severance S01E02"}, true},
		"a season by name":                 {full, byName, core.IndexerQuery{Mode: core.IndexerSearchText, Text: "Severance S01"}, true},
		"an episode, and only whole shows": {show, noEpisodes, core.IndexerQuery{Mode: core.IndexerSearchText, Text: "Severance S01E02"}, true},
		"an episode, and only seasons":     {show, noNumbers, core.IndexerQuery{Mode: core.IndexerSearchText, Text: "Severance S01E02"}, true},
		"a text":                           {text, byID, core.IndexerQuery{Mode: core.IndexerSearchText, Text: "ubuntu"}, true},
		"a text, and only IDs":             {text, onlyIDs, core.IndexerQuery{}, false},
	} {
		if got, found := fit(test.wanted, test.offered); found != test.found || !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %+v, %t; want %+v, %t", name, got, found, test.want, test.found)
		}
	}
}
