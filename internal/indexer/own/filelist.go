package own

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

var fileList = site{
	number: 1,
	about: definition.Definition{
		Name: "FileList", Description: "A general tracker from Romania", Language: "ro-RO",
		Links: []string{"https://filelist.io/"},
		Settings: []definition.Setting{
			{Name: "username", Type: "text", Label: "User name"},
			{Name: "passkey", Type: "password", Label: "Passkey, as in the tracker address of your download client"},
		},
		Capabilities: definition.Capabilities{
			Modes: map[string][]string{"search": {"q"}, "movie-search": {"q", "imdbid"}, "tv-search": {"q", "imdbid", "season", "ep"}},
			Categories: []definition.Category{
				{ID: "1", Common: "Movies/SD", Description: "Movies SD"},
				{ID: "2", Common: "Movies/DVD", Description: "Movies DVD"},
				{ID: "3", Common: "Movies/Foreign", Description: "Movies DVD-RO"},
				{ID: "4", Common: "Movies/HD", Description: "Movies HD"},
				{ID: "6", Common: "Movies/UHD", Description: "Movies 4K"},
				{ID: "19", Common: "Movies/Foreign", Description: "Movies HD-RO"},
				{ID: "20", Common: "Movies/BluRay", Description: "Movies Blu-Ray"},
				{ID: "25", Common: "Movies/3D", Description: "Movies 3D"},
				{ID: "26", Common: "Movies/BluRay", Description: "Movies 4K Blu-Ray"},
				{ID: "28", Common: "Movies/Foreign", Description: "RO Dubbed"},
				{ID: "28", Common: "TV/Foreign", Description: "RO Dubbed"},
				{ID: "5", Common: "Audio/Lossless", Description: "FLAC"},
				{ID: "11", Common: "Audio", Description: "Music"},
				{ID: "12", Common: "Audio/Video", Description: "Videoclips"},
				{ID: "7", Common: "XXX", Description: "XXX"},
				{ID: "8", Common: "PC", Description: "Apps"},
				{ID: "17", Common: "PC", Description: "Linux"},
				{ID: "22", Common: "PC/Mobile-Other", Description: "Mobile"},
				{ID: "9", Common: "PC/Games", Description: "Games PC"},
				{ID: "10", Common: "Console", Description: "Games Console"},
				{ID: "13", Common: "TV/Sport", Description: "Sport"},
				{ID: "15", Common: "TV", Description: "Cartoons"},
				{ID: "21", Common: "TV/HD", Description: "TV-Series HD"},
				{ID: "23", Common: "TV/SD", Description: "TV-Series SD"},
				{ID: "24", Common: "TV/Anime", Description: "Anime"},
				{ID: "27", Common: "TV/UHD", Description: "TV-Series 4K"},
				{ID: "31", Common: "TV/Foreign", Description: "K-Drama"},
				{ID: "16", Common: "Books", Description: "Docs"},
				{ID: "29", Common: "Books", Description: "Books"},
				{ID: "18", Common: "Other", Description: "Various"},
				{ID: "30", Common: "Other", Description: "Courses"},
			},
		},
	},
	speaks: speaker{search: searchFileList, read: readFileList, file: addPasskey, header: headerOfFileList, secrets: secretsOfFileList},
}

// fileListZone is the one of its dates. Two public programs read them with this offset all
// year. Nothing public says what the site sends in summer, so a date can be an hour off then.
var fileListZone = time.FixedZone("", 2*60*60)

func fileListLogin(a account) string {
	return base64.StdEncoding.EncodeToString([]byte(a.values["username"] + ":" + a.values["passkey"]))
}

func headerOfFileList(a account) http.Header {
	return http.Header{"Authorization": {"Basic " + fileListLogin(a)}}
}

func secretsOfFileList(a account) []string { return []string{fileListLogin(a)} }

func searchFileList(a account, query core.IndexerQuery) []request {
	values := url.Values{"action": {"latest-torrents"}}
	switch {
	case query.IMDbID != "":
		values = url.Values{"action": {"search-torrents"}, "type": {"imdb"}, "query": {fullIMDb(query.IMDbID)}}
	case query.Text != "":
		values = url.Values{"action": {"search-torrents"}, "type": {"name"}, "query": {query.Text}}
	}
	if query.Season != nil {
		values.Set("season", strconv.Itoa(*query.Season))
	}
	if query.Episode != "" {
		values.Set("episode", query.Episode)
	}
	if categories := a.about.Categories(query.Categories); len(categories) > 0 {
		values.Set("category", strings.Join(categories, ","))
	}
	return []request{{url: a.at("api.php", values)}}
}

type fileListRow struct {
	ID       text   `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Size     text   `json:"size"`
	Seeders  text   `json:"seeders"`
	Leechers text   `json:"leechers"`
	Uploaded string `json:"upload_date"`
}

// readFileList: a list, also when there is nothing. An error is an object.
func readFileList(a account, data []byte) (listing, error) {
	var rows []json.RawMessage
	if err := json.Unmarshal(data, &rows); err != nil || rows == nil {
		return listing{}, errUnknownAnswer
	}
	return read(rows, func(one fileListRow) row {
		found := row{
			title: one.Name, size: string(one.Size), seeders: string(one.Seeders), leechers: string(one.Leechers),
			published: when(one.Uploaded, fileListZone), categories: a.about.Definition.CommonNumbers("", one.Category),
		}
		if one.ID != "" {
			found.link = a.at("download.php", url.Values{"id": {string(one.ID)}})
			found.details = a.at("details.php", url.Values{"id": {string(one.ID)}})
		}
		return found
	}).known()
}

// addPasskey is for a site that wants it in the address of a file. The link of a result does
// not have it.
func addPasskey(a account, link string) request {
	return request{url: link + "&" + url.Values{"passkey": {a.values["passkey"]}}.Encode()}
}
