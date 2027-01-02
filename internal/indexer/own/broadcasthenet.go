package own

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

var broadcastheNet = site{
	number: 1,
	about: definition.Definition{
		Name: "BroadcastheNet", Description: "A tracker for series",
		Links: []string{"https://api.broadcasthe.net/"}, RequestDelay: 5 * time.Second,
		Settings: []definition.Setting{{Name: "key", Type: "password", Label: "API key, from your profile"}},
		Capabilities: definition.Capabilities{
			Modes:      map[string][]string{"search": {"q"}, "tv-search": {"q", "tvdbid", "imdbid", "season", "ep"}},
			Categories: []definition.Category{{ID: "tv", Common: "TV"}},
		},
	},
	speaks: speaker{
		search: searchBroadcastheNet, read: readBroadcastheNet,
		refuses: map[int]core.IndexerErrorKind{http.StatusServiceUnavailable: core.IndexerLimited},
	},
}

// broadcastheNetPage is the web site, which is another host than the one of the API.
const broadcastheNetPage = "https://broadcasthe.net/torrents.php"

// broadcastFilter is what a release has to fit. % stands for any text.
type broadcastFilter struct {
	Search   string `json:"search,omitempty"`
	TVDB     string `json:"tvdb,omitempty"`
	IMDb     string `json:"imdb,omitempty"`
	Category string `json:"category,omitempty"`
	Name     string `json:"name,omitempty"`
}

// searchBroadcastheNet asks twice for a season: for the packs of it, and for its episodes.
func searchBroadcastheNet(a account, query core.IndexerQuery) []request {
	wanted := broadcastFilter{Search: strings.Join(strings.Fields(query.Text), "%"), TVDB: query.TVDBID}
	if query.IMDbID != "" {
		wanted.IMDb = fullIMDb(query.IMDbID)
	}
	if query.Season == nil {
		return []request{askBroadcastheNet(a, wanted)}
	}
	episodes := wanted
	episodes.Category, episodes.Name = "Episode", fmt.Sprintf("S%02dE%%", *query.Season)
	if query.Episode != "" {
		if episode, err := strconv.Atoi(query.Episode); err == nil {
			episodes.Name += fmt.Sprintf("%02d%%", episode) // Also as the second one of a double episode.
		}
		return []request{askBroadcastheNet(a, episodes)}
	}
	wanted.Category, wanted.Name = "Season", fmt.Sprintf("Season %d%%", *query.Season)
	return []request{askBroadcastheNet(a, wanted), askBroadcastheNet(a, episodes)}
}

func askBroadcastheNet(a account, wanted broadcastFilter) request {
	return postJSON(a.at("", nil), map[string]any{
		"jsonrpc": "2.0", "id": "1", "method": "getTorrents", "params": []any{a.values["key"], wanted, maxResults, 0},
	})
}

type broadcastRow struct {
	ID       text   `json:"TorrentID"`
	GroupID  text   `json:"GroupID"`
	Name     string `json:"ReleaseName"`
	Size     text   `json:"Size"`
	Seeders  text   `json:"Seeders"`
	Leechers text   `json:"Leechers"`
	Time     text   `json:"Time"`
	Link     string `json:"DownloadURL"`
}

// readBroadcastheNet: the results are an object with a name for each, or an empty list.
func readBroadcastheNet(a account, data []byte) (listing, error) {
	var answer struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
		Result *struct {
			Count    *text           `json:"results"`
			Torrents json.RawMessage `json:"torrents"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return listing{}, errUnknownAnswer
	}
	switch {
	case answer.Error != nil && answer.Error.Code == -32001:
		return listing{}, &refusal{core.IndexerUnauthorized}
	case answer.Error != nil && answer.Error.Code == -32002:
		return listing{}, &refusal{core.IndexerLimited}
	case answer.Error != nil || answer.Result == nil || answer.Result.Count == nil:
		return listing{}, errUnknownAnswer
	case *answer.Result.Count == "0":
		return listing{}, nil
	}
	var named map[string]json.RawMessage
	if err := json.Unmarshal(answer.Result.Torrents, &named); err != nil || len(named) == 0 {
		return listing{}, errUnknownAnswer // It says that there are results, and has none.
	}
	rows := make([]json.RawMessage, 0, len(named))
	for _, name := range slices.SortedFunc(maps.Keys(named), newestFirst) {
		rows = append(rows, named[name])
	}
	return read(rows, func(one broadcastRow) row {
		return row{
			title: strings.ReplaceAll(one.Name, `\`, ""), link: overHTTPS(a, one.Link), details: fmt.Sprintf("%s?id=%s&torrentid=%s", broadcastheNetPage, one.GroupID, one.ID),
			size: string(one.Size), seeders: string(one.Seeders), leechers: string(one.Leechers),
			published: unix(string(one.Time)), categories: a.about.Definition.CommonNumbers("tv", ""),
		}
	}).byTime().known()
}

// newestFirst orders the numbers of releases, because an object has no order.
func newestFirst(one, other string) int {
	return cmp.Or(cmp.Compare(len(other), len(one)), cmp.Compare(other, one))
}

// overHTTPS: the site can write http into a link. Bloom does not go back to http from https.
func overHTTPS(a account, link string) string {
	if rest, plain := strings.CutPrefix(link, "http://"); plain && strings.HasPrefix(a.address, "https://") {
		return "https://" + rest
	}
	return link
}
