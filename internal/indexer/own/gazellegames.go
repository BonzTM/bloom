package own

import (
	"encoding/json"
	"html"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

var gazelleGames = site{
	number: 1,
	about: definition.Definition{
		Name: "GazelleGames", Description: "A tracker for games", Links: []string{"https://gazellegames.net/"},
		Settings: []definition.Setting{{Name: "key", Type: "password", Label: "API key with the rights User and Torrents, from the access settings of your account"}},
		Capabilities: definition.Capabilities{
			Modes: map[string][]string{"search": {"q"}},
			Categories: []definition.Category{
				{ID: "1", Common: "Console", Description: "Games"},
				{ID: "1", Common: "PC/Games", Description: "Games"},
				{ID: "2", Common: "PC", Description: "Applications"},
				{ID: "3", Common: "Books/EBook", Description: "E-Books"},
				{ID: "4", Common: "Audio", Description: "Soundtracks"},
			},
		},
	},
	speaks: speaker{
		search: searchGazelleGames, read: readGazelleGames, file: fileOfGazelleGames, ticket: &ticket{askPasskey, readPasskey},
		header: func(a account) http.Header { return http.Header{"X-Api-Key": {a.values["key"]}} },
	},
}

func searchGazelleGames(a account, query core.IndexerQuery) []request {
	values := url.Values{"request": {"search"}, "search_type": {"torrents"}, "empty_groups": {"filled"}, "order_by": {"time"}, "order_way": {"desc"}}
	if query.Text != "" {
		values.Set("searchstr", strings.ReplaceAll(query.Text, ".", " ")) // The titles have no dots.
	}
	return []request{{url: a.at("api.php", values)}}
}

type gamesGroup struct {
	Year      text                    `json:"Year"`
	Platforms []struct{ Name string } `json:"Artists"`
	Torrents  json.RawMessage         `json:"Torrents"`
}

type gamesTorrent struct {
	Name         string `json:"ReleaseTitle"`
	Kind         string `json:"TorrentType"`
	Category     text   `json:"CategoryId"`
	Format       string `json:"Format"`
	Encoding     string `json:"Encoding"`
	Language     string `json:"Language"`
	Region       string `json:"Region"`
	Misc         string `json:"Miscellaneous"`
	RemasterName string `json:"RemasterTitle"`
	RemasterYear text   `json:"RemasterYear"`
	Added        string `json:"Time"`
	Size         text   `json:"Size"`
	Seeders      text   `json:"Seeders"`
	Leechers     text   `json:"Leechers"`
}

// readGazelleGames: the groups are an object with a name for each, or an empty list.
func readGazelleGames(a account, data []byte) (listing, error) {
	var answer struct {
		Status   string          `json:"status"`
		Error    string          `json:"error"`
		Response json.RawMessage `json:"response"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return listing{}, errUnknownAnswer
	}
	if answer.Status == "failure" {
		return listing{}, refusedByGazelle(answer.Error)
	}
	if answer.Status != "success" {
		return listing{}, errUnknownAnswer
	}
	var none []json.RawMessage
	if json.Unmarshal(answer.Response, &none) == nil && none != nil && len(none) == 0 {
		return listing{}, nil
	}
	var groups map[string]json.RawMessage
	if err := json.Unmarshal(answer.Response, &groups); err != nil || groups == nil {
		return listing{}, errUnknownAnswer
	}
	all := newListing()
	releases := map[string]listing{} // by their numbers, which are of the whole site
	for groupID, group := range groups {
		if !readGame(a, groupID, group, releases) {
			all = all.with(unreadable())
		}
	}
	for _, number := range slices.SortedFunc(maps.Keys(releases), newestFirst) {
		all = all.with(releases[number])
	}
	if all.rows == 0 {
		return listing{}, errUnknownAnswer // It has groups and no release.
	}
	return all.byTime().known()
}

// readGame adds the releases of one group. They are an object with a name for each too, and an
// empty list when there is none. It returns false when the group cannot be read.
func readGame(a account, groupID string, raw json.RawMessage, releases map[string]listing) bool {
	var group gamesGroup
	if json.Unmarshal(raw, &group) != nil {
		return false
	}
	if string(group.Torrents) == "[]" {
		return true
	}
	var named map[string]json.RawMessage
	if json.Unmarshal(group.Torrents, &named) != nil || named == nil {
		return false
	}
	for number, one := range named {
		releases[number] = read([]json.RawMessage{one}, func(one gamesTorrent) row { return rowOfGames(a, group, groupID, number, one) })
	}
	return true
}

func rowOfGames(a account, group gamesGroup, groupID, number string, one gamesTorrent) row {
	found := row{
		title: titleOfGame(group, one), size: string(one.Size), seeders: string(one.Seeders), leechers: string(one.Leechers),
		published: when(one.Added, time.UTC), categories: a.about.Definition.CommonNumbers(string(one.Category), ""),
		details: a.at("torrents.php", url.Values{"id": {groupID}, "torrentid": {number}}),
	}
	found.elsewhere = one.Kind != "" && !strings.EqualFold(one.Kind, "torrent")
	if !found.elsewhere {
		found.link = a.at("torrents.php", url.Values{"action": {"download"}, "id": {number}})
	}
	return found
}

var someYear = regexp.MustCompile(`\b(?:19|20|21)\d{2}\b`)

func titleOfGame(group gamesGroup, one gamesTorrent) string {
	if one.Name == "" {
		return ""
	}
	title := one.Name
	if year := yearText(group.Year); year != "" && !someYear.MatchString(title) {
		title += " (" + year + ")"
	}
	if one.RemasterName != "" {
		title += " [" + strings.TrimSpace(one.RemasterName+" "+yearText(one.RemasterYear)) + "]"
	}
	platforms := make([]string, 0, len(group.Platforms))
	for _, platform := range group.Platforms {
		platforms = append(platforms, platform.Name)
	}
	parts := []string{one.Format + " " + one.Encoding, strings.Join(platforms, ", "), one.Language, one.Region, one.Misc}
	return html.UnescapeString(title + inBrackets(parts))
}

// askPasskey and readPasskey get what the address of a file needs besides the key.
func askPasskey(a account) request {
	return request{url: a.at("api.php", url.Values{"request": {"quick_user"}})}
}

func readPasskey(data []byte) (string, error) {
	var answer struct {
		Status   string                   `json:"status"`
		Error    string                   `json:"error"`
		Response struct{ Passkey string } `json:"response"`
	}
	err := json.Unmarshal(data, &answer)
	if answer.Status == "failure" {
		return "", refusedByGazelle(answer.Error)
	}
	if err != nil || answer.Response.Passkey == "" {
		return "", errUnknownAnswer
	}
	return answer.Response.Passkey, nil
}

// fileOfGazelleGames: the site wants an authkey too, and takes any.
func fileOfGazelleGames(a account, link string) request {
	return request{url: link + "&" + url.Values{"authkey": {"bloom"}, "torrent_pass": {a.ticket}}.Encode()}
}
