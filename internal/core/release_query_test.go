package core_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func TestNormalizeReleaseQuery(t *testing.T) {
	season, episode := 1, 2
	for name, test := range map[string]struct {
		query core.ReleaseQuery
		field string
	}{
		"a text":                      {core.ReleaseQuery{Kind: core.ReleaseText, Text: "  two   words "}, ""},
		"a movie by ID":               {core.ReleaseQuery{Kind: core.ReleaseMovie, IMDbID: "tt0113277"}, ""},
		"an episode":                  {core.ReleaseQuery{Kind: core.ReleaseSeries, Text: "Dark", TVDBID: "334824", Season: &season, Episode: &episode}, ""},
		"a series with its year":      {core.ReleaseQuery{Kind: core.ReleaseSeries, Text: "Dark", Year: 2017}, ""},
		"a year of a text":            {core.ReleaseQuery{Kind: core.ReleaseText, Text: "x", Year: 2017}, "year"},
		"nothing":                     {core.ReleaseQuery{Kind: core.ReleaseText, Text: "  "}, "text"},
		"no kind":                     {core.ReleaseQuery{Text: "x"}, "kind"},
		"a page of text":              {core.ReleaseQuery{Kind: core.ReleaseText, Text: strings.Repeat("x", 201)}, "text"},
		"two lines":                   {core.ReleaseQuery{Kind: core.ReleaseText, Text: "a\nb"}, "text"},
		"a year that is none":         {core.ReleaseQuery{Kind: core.ReleaseMovie, Text: "x", Year: 19995}, "year"},
		"an ID that is none":          {core.ReleaseQuery{Kind: core.ReleaseMovie, IMDbID: "0113277&x=1"}, "imdb_id"},
		"an episode without a season": {core.ReleaseQuery{Kind: core.ReleaseSeries, Text: "x", Episode: &episode}, "episode"},
		"a season of a movie":         {core.ReleaseQuery{Kind: core.ReleaseMovie, Text: "x", Season: &season}, "season"},
	} {
		got, err := core.NormalizeReleaseQuery(test.query)
		var wrong *core.ReleaseQueryError
		if test.field == "" && err != nil || test.field != "" && (!errors.As(err, &wrong) || wrong.Field != test.field) {
			t.Errorf("%s: %v, want the field %q", name, err, test.field)
		}
		if name == "a text" && got.Text != "two words" {
			t.Errorf("the text is %q", got.Text)
		}
	}
}

// A download keeps the title of its title page. A free search has none.
func TestTheTitleOfASearch(t *testing.T) {
	season := 1
	for name, test := range map[string]struct {
		query core.ReleaseQuery
		want  core.WantedTitle
	}{
		"a season from its title page": {
			core.ReleaseQuery{Kind: core.ReleaseSeries, Text: "Dark", Year: 2017, TMDBID: "70523", TVDBID: "334824", Season: &season},
			core.WantedTitle{Kind: core.MediaKindSeries, TMDBID: 70523, Name: "Dark", Year: 2017, Season: &season},
		},
		"a movie from its title page": {
			core.ReleaseQuery{Kind: core.ReleaseMovie, Text: "Hackers", Year: 1995, TMDBID: "10428"},
			core.WantedTitle{Kind: core.MediaKindMovie, TMDBID: 10428, Name: "Hackers", Year: 1995},
		},
		"a typed text":       {core.ReleaseQuery{Kind: core.ReleaseText, Text: "Dark"}, core.WantedTitle{}},
		"a typed movie name": {core.ReleaseQuery{Kind: core.ReleaseMovie, Text: "Hackers"}, core.WantedTitle{}},
	} {
		if got := test.query.Title(); got != test.want {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}
