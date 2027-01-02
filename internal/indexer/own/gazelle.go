package own

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

// Orpheus and Redacted run the same software, which publishes its interface. They differ in
// the header for the key.
var (
	orpheus  = gazelleSite("Orpheus", "https://orpheus.network/", 0, "token ")
	redacted = gazelleSite("Redacted", "https://redacted.sh/", 3*time.Second, "")
)

func gazelleSite(name, address string, gap time.Duration, scheme string) site {
	return site{
		number: 1,
		about: definition.Definition{
			Name: name, Description: "A tracker for music", Links: []string{address}, RequestDelay: gap,
			Settings: []definition.Setting{{Name: "key", Type: "password", Label: "API key, from the access settings of your account"}},
			Capabilities: definition.Capabilities{
				Modes: map[string][]string{"search": {"q"}},
				Categories: []definition.Category{
					{ID: "1", Common: "Audio", Description: "Music"},
					{ID: "2", Common: "PC", Description: "Applications"},
					{ID: "3", Common: "Books/EBook", Description: "E-Books"},
					{ID: "4", Common: "Audio/Audiobook", Description: "Audiobooks"},
					{ID: "5", Common: "Other", Description: "E-Learning Videos"},
					{ID: "6", Common: "Other", Description: "Comedy"},
					{ID: "7", Common: "Books/Comics", Description: "Comics"},
				},
			},
		},
		speaks: speaker{
			search: searchGazelle, read: readGazelle,
			header: func(a account) http.Header { return http.Header{"Authorization": {scheme + a.values["key"]}} },
		},
	}
}

func searchGazelle(a account, query core.IndexerQuery) []request {
	values := url.Values{"action": {"browse"}, "order_by": {"time"}, "order_way": {"desc"}}
	if query.Text != "" {
		values.Set("searchstr", query.Text)
	}
	for _, category := range a.about.Categories(query.Categories) {
		values.Set("filter_cat["+category+"]", "1")
	}
	return []request{{url: a.at("ajax.php", values)}}
}

// gazelleGroup is an album with its releases, or one release of another kind.
type gazelleGroup struct {
	ID       text               `json:"groupId"`
	Name     string             `json:"groupName"`
	Artist   string             `json:"artist"`
	Year     text               `json:"groupYear"`
	Kind     string             `json:"releaseType"`
	Category string             `json:"category"`
	Time     text               `json:"groupTime"`
	Torrents *[]json.RawMessage `json:"torrents"`
	gazelleTorrent
}

type gazelleTorrent struct {
	TorrentID    text   `json:"torrentId"`
	Format       string `json:"format"`
	Encoding     string `json:"encoding"`
	Media        string `json:"media"`
	RemasterName string `json:"remasterTitle"`
	RemasterYear text   `json:"remasterYear"`
	HasLog       bool   `json:"hasLog"`
	LogScore     text   `json:"logScore"`
	HasCue       bool   `json:"hasCue"`
	Added        string `json:"time"`
	Size         text   `json:"size"`
	Seeders      text   `json:"seeders"`
	Leechers     text   `json:"leechers"`
}

// readGazelle: a failure has an error, whose words are not published. Only the one that other
// programs know for a wrong key counts as that.
func readGazelle(a account, data []byte) (listing, error) {
	var answer struct {
		Status   string `json:"status"`
		Error    string `json:"error"`
		Response struct {
			Results *[]json.RawMessage `json:"results"`
		} `json:"response"`
	}
	err := json.Unmarshal(data, &answer)
	if answer.Status == "failure" {
		return listing{}, refusedByGazelle(answer.Error)
	}
	if err != nil || answer.Status != "success" || answer.Response.Results == nil {
		return listing{}, errUnknownAnswer
	}
	all := newListing()
	for _, raw := range *answer.Response.Results {
		var group gazelleGroup
		torrents := []json.RawMessage{raw}
		if json.Unmarshal(raw, &group) == nil && group.Torrents != nil {
			torrents = *group.Torrents
		}
		all = all.with(read(torrents, func(one gazelleTorrent) row { return rowOfGazelle(a, group, one) }))
	}
	return all.byTime().known()
}

func refusedByGazelle(words string) *refusal {
	if words == "bad credentials" {
		return &refusal{core.IndexerUnauthorized}
	}
	return &refusal{core.IndexerRejected}
}

func rowOfGazelle(a account, group gazelleGroup, one gazelleTorrent) row {
	found := row{
		size: string(one.Size), seeders: string(one.Seeders), leechers: string(one.Leechers), published: when(one.Added, time.UTC),
		title: html.UnescapeString(group.Name), categories: a.about.Definition.CommonNumbers("", group.Category),
	}
	if group.Torrents != nil && group.Name != "" {
		found.title, found.categories = titleOfMusic(group, one), a.about.Definition.CommonNumbers("1", "")
	}
	if found.published.IsZero() {
		found.published = unix(string(group.Time))
	}
	if one.TorrentID != "" {
		found.link = a.at("ajax.php", url.Values{"action": {"download"}, "id": {string(one.TorrentID)}})
		found.details = a.at("torrents.php", url.Values{"id": {string(group.ID)}, "torrentid": {string(one.TorrentID)}})
	}
	return found
}

// titleOfMusic names what makes one release of an album another one than the next.
func titleOfMusic(group gazelleGroup, one gazelleTorrent) string {
	title := group.Name
	if group.Artist != "" {
		title = group.Artist + " - " + title
	}
	if group.Year != "" && group.Year != "0" {
		title += " (" + string(group.Year) + ")"
	}
	if group.Kind != "" && group.Kind != "Unknown" {
		title += " [" + group.Kind + "]"
	}
	if one.RemasterName != "" {
		title += " [" + strings.TrimSpace(one.RemasterName+" "+yearText(one.RemasterYear)) + "]"
	}
	parts := []string{strings.TrimSpace(one.Format + " " + one.Encoding), one.Media}
	if one.HasLog {
		parts = append(parts, "Log ("+string(one.LogScore)+"%)")
	}
	if one.HasCue {
		parts = append(parts, "Cue")
	}
	return html.UnescapeString(title + inBrackets(parts))
}

func yearText(year text) string {
	if number, err := strconv.Atoi(string(year)); err != nil || number <= 0 {
		return ""
	}
	return string(year)
}

// inBrackets joins the parts that are there.
func inBrackets(parts []string) string {
	var there []string
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			there = append(there, part)
		}
	}
	if len(there) == 0 {
		return ""
	}
	return " [" + strings.Join(there, " / ") + "]"
}
