package own

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

var hdBits = site{
	number: 1,
	about: definition.Definition{
		Name: "HDBits", Description: "A tracker for movies and series in HD",
		Links: []string{"https://hdbits.org/"},
		Settings: []definition.Setting{
			{Name: "username", Type: "text", Label: "User name"},
			{Name: "passkey", Type: "password", Label: "Passkey, from the details of your account"},
		},
		Capabilities: definition.Capabilities{
			Modes: map[string][]string{"search": {"q"}, "movie-search": {"q", "imdbid"}, "tv-search": {"q", "tvdbid", "season", "ep"}},
			Categories: []definition.Category{
				{ID: "1", Common: "Movies", Description: "Movie"},
				{ID: "2", Common: "TV", Description: "TV"},
				{ID: "3", Common: "TV/Documentary", Description: "Documentary"},
				{ID: "4", Common: "Audio", Description: "Music"},
				{ID: "5", Common: "TV/Sport", Description: "Sport"},
				{ID: "6", Common: "Audio", Description: "Audio Track"},
				{ID: "7", Common: "XXX", Description: "XXX"},
				{ID: "8", Common: "Other", Description: "Misc/Demo"},
			},
		},
	},
	speaks: speaker{
		search: searchHDBits, read: readHDBits, file: addPasskey,
		refuses: map[int]core.IndexerErrorKind{http.StatusForbidden: core.IndexerLimitOrKey},
	},
}

func searchHDBits(a account, query core.IndexerQuery) []request {
	wanted := map[string]any{"username": a.values["username"], "passkey": a.values["passkey"], "limit": maxResults}
	imdb, imdbErr := strconv.Atoi(strings.TrimPrefix(query.IMDbID, "tt"))
	tvdb, tvdbErr := strconv.Atoi(query.TVDBID)
	switch {
	case tvdbErr == nil:
		wanted["tvdb"] = tvdbOf(tvdb, query)
	case imdbErr == nil:
		wanted["imdb"] = map[string]any{"id": imdb}
	default:
		if words := onlyWords(strings.TrimSpace(query.Text + " " + episodeName(query))); words != "" {
			wanted["search"] = words
		}
	}
	var categories []int
	for _, id := range a.about.Categories(query.Categories) {
		if number, err := strconv.Atoi(id); err == nil {
			categories = append(categories, number)
		}
	}
	if len(categories) > 0 {
		wanted["category"] = categories
	}
	return []request{postJSON(a.at("api/torrents", nil), wanted)}
}

func tvdbOf(id int, query core.IndexerQuery) map[string]any {
	wanted := map[string]any{"id": id}
	if query.Season != nil {
		wanted["season"] = *query.Season
	}
	if query.Episode != "" {
		wanted["episode"] = query.Episode
	}
	return wanted
}

// onlyWords leaves out the signs, which this site does not search for.
func onlyWords(words string) string {
	return strings.Join(strings.FieldsFunc(words, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

type hdBitsRow struct {
	ID       text   `json:"id"`
	Name     string `json:"name"`
	File     string `json:"filename"`
	Size     text   `json:"size"`
	Seeders  text   `json:"seeders"`
	Leechers text   `json:"leechers"`
	Added    text   `json:"utadded"`
	Category text   `json:"type_category"`
	Medium   text   `json:"type_medium"`
}

// readHDBits: 0 is good, 4 is a missing login, and 5 a refused one.
func readHDBits(a account, data []byte) (listing, error) {
	var answer struct {
		Status *int               `json:"status"`
		Rows   *[]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &answer); err != nil || answer.Status == nil {
		return listing{}, errUnknownAnswer
	}
	switch {
	case *answer.Status == 4 || *answer.Status == 5:
		return listing{}, &refusal{core.IndexerUnauthorized}
	case *answer.Status != 0 || answer.Rows == nil:
		return listing{}, errUnknownAnswer
	}
	return read(*answer.Rows, func(one hdBitsRow) row {
		found := row{
			title: titleOfHDBits(one), size: string(one.Size), seeders: string(one.Seeders), leechers: string(one.Leechers),
			published: unix(string(one.Added)), categories: a.about.Definition.CommonNumbers(string(one.Category), ""),
		}
		if one.ID != "" {
			found.link = a.at("download.php", url.Values{"id": {string(one.ID)}})
			found.details = a.at("details.php", url.Values{"id": {string(one.ID)}})
		}
		return found
	}).known()
}

// titleOfHDBits prefers the name of the file, which has the group and the quality. Whole discs
// (medium 1) and category 7 have it in the name of the release.
func titleOfHDBits(one hdBitsRow) string {
	name := strings.TrimSuffix(one.File, ".torrent")
	if name == "" || one.Category == "7" || one.Medium == "1" {
		return one.Name
	}
	return name
}

// episodeName is how releases name a season or an episode.
func episodeName(query core.IndexerQuery) string {
	if query.Season == nil {
		return ""
	}
	name := fmt.Sprintf("S%02d", *query.Season)
	if episode, err := strconv.Atoi(query.Episode); err == nil {
		name += fmt.Sprintf("E%02d", episode)
	}
	return name
}
