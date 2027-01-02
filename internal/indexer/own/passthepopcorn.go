package own

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

var passThePopcorn = site{
	number: 1,
	about: definition.Definition{
		Name: "PassThePopcorn", Description: "A tracker for movies",
		Links: []string{"https://passthepopcorn.me/"}, RequestDelay: 4 * time.Second,
		Settings: []definition.Setting{
			{Name: "user", Type: "text", Label: "API user, from the security settings of your profile"},
			{Name: "key", Type: "password", Label: "API key, from the same place"},
		},
		Capabilities: definition.Capabilities{
			Modes:      map[string][]string{"search": {"q"}, "movie-search": {"q", "imdbid"}},
			Categories: []definition.Category{{ID: "1", Common: "Movies"}},
		},
	},
	speaks: speaker{
		search: searchPassThePopcorn, read: readPassThePopcorn, header: headerOfPassThePopcorn,
		refuses: map[int]core.IndexerErrorKind{http.StatusForbidden: core.IndexerLimitOrKey},
	},
}

func headerOfPassThePopcorn(a account) http.Header {
	return http.Header{"Apiuser": {a.values["user"]}, "Apikey": {a.values["key"]}}
}

func searchPassThePopcorn(a account, query core.IndexerQuery) []request {
	words := query.Text
	if query.IMDbID != "" {
		words = "tt" + strings.TrimPrefix(query.IMDbID, "tt")
	}
	return []request{{url: a.at("torrents.php", url.Values{
		"action": {"advanced"}, "json": {"noredirect"}, "grouping": {"0"}, "order_by": {"time"}, "order_way": {"desc"}, "searchstr": {words},
	})}}
}

type popcornMovie struct {
	GroupID  text              `json:"GroupId"`
	Torrents []json.RawMessage `json:"Torrents"`
}

type popcornRow struct {
	ID       text   `json:"Id"`
	Name     string `json:"ReleaseName"`
	Size     text   `json:"Size"`
	Seeders  text   `json:"Seeders"`
	Leechers text   `json:"Leechers"`
	Uploaded string `json:"UploadTime"`
}

// readPassThePopcorn: each movie has its releases. The times are in UTC.
func readPassThePopcorn(a account, data []byte) (listing, error) {
	var answer struct {
		Total  *text          `json:"TotalResults"`
		Movies []popcornMovie `json:"Movies"`
	}
	if err := json.Unmarshal(data, &answer); err != nil || answer.Total == nil {
		return listing{}, errUnknownAnswer
	}
	all := listing{skipped: map[core.IndexerSkip]int{}}
	rows := 0
	for _, movie := range answer.Movies {
		found, err := read(movie.Torrents, func(one popcornRow) row { return rowOfPopcorn(a, string(movie.GroupID), one) })
		if err != nil {
			return listing{}, err
		}
		rows += len(movie.Torrents)
		all.releases = append(all.releases, found.releases...)
		for skip, count := range found.skipped {
			all.skipped[skip] += count
		}
	}
	if rows == 0 && *answer.Total != "0" && *answer.Total != "" {
		return listing{}, errUnknownAnswer // It says that there are results, and has none.
	}
	return all, nil
}

func rowOfPopcorn(a account, group string, one popcornRow) row {
	found := row{
		title: one.Name, size: string(one.Size), seeders: string(one.Seeders), leechers: string(one.Leechers),
		published: when(one.Uploaded, time.UTC), categories: a.about.Definition.CommonNumbers("1", ""),
	}
	if one.ID != "" {
		found.link = a.at("torrents.php", url.Values{"action": {"download"}, "id": {string(one.ID)}})
		found.details = a.at("torrents.php", url.Values{"id": {group}, "torrentid": {string(one.ID)}})
	}
	return found
}

func number(value int) string { return strconv.Itoa(value) }
