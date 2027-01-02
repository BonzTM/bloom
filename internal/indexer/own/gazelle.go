package own

import (
	"cmp"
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

// The sites of this file run the same software, which publishes its interface. They differ in the
// login, and in what the fields of gazelle say.
var (
	orpheus = gazelle{}.site(definition.Definition{
		Name: "Orpheus", Description: "A tracker for music", Links: []string{"https://orpheus.network/"},
		Capabilities: definition.Capabilities{Modes: textOnly, Categories: categoriesOfMusic},
	}, "token ")
	redacted = gazelle{}.site(definition.Definition{
		Name: "Redacted", Description: "A tracker for music", Links: []string{"https://redacted.sh/"}, RequestDelay: 3 * time.Second,
		Capabilities: definition.Capabilities{Modes: textOnly, Categories: categoriesOfMusic},
	}, "")
	desiGaane = gazelle{}.site(definition.Definition{
		Name: "DesiGaane", Description: "A tracker for the music of South Asia", Links: []string{"https://desigaane.rocks/"},
		Capabilities: definition.Capabilities{Modes: textOnly, Categories: []definition.Category{{ID: "1", Common: "Audio", Description: "Music"}}},
	}, "")
)

var (
	textOnly          = map[string][]string{"search": {"q"}}
	categoriesOfMusic = []definition.Category{
		{ID: "1", Common: "Audio", Description: "Music"},
		{ID: "2", Common: "PC", Description: "Applications"},
		{ID: "3", Common: "Books/EBook", Description: "E-Books"},
		{ID: "4", Common: "Audio/Audiobook", Description: "Audiobooks"},
		{ID: "5", Common: "Other", Description: "E-Learning Videos"},
		{ID: "6", Common: "Other", Description: "Comedy"},
		{ID: "7", Common: "Books/Comics", Description: "Comics"},
	}
)

// gazelle is what one of these sites does in another way than the others. Each field has its
// usual value when it is empty.
type gazelle struct {
	// imdbIn is the parameter for an ID of IMDb.
	imdbIn string
	// file is the page that gives a file.
	file string
	// zone is the one of its dates.
	zone *time.Location
	// title names a release of a group.
	title func(gazelleGroup, gazelleTorrent) string
}

// site is one with a key, which goes after scheme into the header.
func (g gazelle) site(about definition.Definition, scheme string) site {
	about.Settings = []definition.Setting{{Name: "key", Type: "password", Label: "API key, from the access settings of your account"}}
	return site{number: 1, about: about, speaks: speaker{
		search: g.search, read: g.read,
		header: func(a account) http.Header { return http.Header{"Authorization": {scheme + a.values["key"]}} },
	}}
}

func (g gazelle) search(a account, query core.IndexerQuery) []request {
	values := url.Values{"action": {"browse"}, "order_by": {"time"}, "order_way": {"desc"}}
	words := query.Text
	if query.IMDbID != "" && g.imdbIn != "" {
		values.Set(g.imdbIn, fullIMDb(query.IMDbID))
		words = ""
	}
	// The titles have no dots.
	if words = strings.TrimSpace(strings.ReplaceAll(words, ".", " ") + " " + episodeName(query)); words != "" {
		values.Set("searchstr", words)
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
	FileName     string `json:"fileName"`
	Kind         string `json:"category"`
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

// read: a failure has an error, whose words are not published. Only the one that other
// programs know for a wrong key counts as that.
func (g gazelle) read(a account, data []byte) (listing, error) {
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
		all = all.with(read(torrents, func(one gazelleTorrent) row { return g.row(a, group, one) }))
	}
	return all.byTime().known()
}

func refusedByGazelle(words string) *refusal {
	if words == "bad credentials" {
		return &refusal{core.IndexerUnauthorized}
	}
	return &refusal{core.IndexerRejected}
}

func (g gazelle) row(a account, group gazelleGroup, one gazelleTorrent) row {
	found := row{
		size: string(one.Size), seeders: string(one.Seeders), leechers: string(one.Leechers), published: when(one.Added, cmp.Or(g.zone, time.UTC)),
		title: html.UnescapeString(group.Name), categories: a.about.Definition.CommonNumbers("", group.Category),
	}
	if group.Torrents != nil && group.Name != "" {
		title := titleOfMusic
		if g.title != nil {
			title = g.title
		}
		found.title = title(group, one)
		if found.categories = a.about.Definition.CommonNumbers("", one.Kind); one.Kind == "" || len(found.categories) == 0 {
			found.categories = a.about.Definition.CommonNumbers("1", "")
		}
	}
	if found.published.IsZero() {
		found.published = unix(string(group.Time))
	}
	if found.published.IsZero() { // The same field is a date at some sites.
		found.published = when(string(group.Time), cmp.Or(g.zone, time.UTC))
	}
	if one.TorrentID != "" {
		found.link = a.at(cmp.Or(g.file, "ajax.php"), url.Values{"action": {"download"}, "id": {string(one.TorrentID)}})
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
