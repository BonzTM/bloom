package own

import (
	"encoding/json"
	"html"
	"net/url"
	"time"

	"github.com/BonzTM/bloom/internal/indexer/definition"
)

// The sites below know a person by a name and a password. Their files come from the page for
// people, and not from the interface.
var (
	alphaRatio = gazelle{imdbIn: "taglist", file: "torrents.php"}.siteByAccount(definition.Definition{
		Name: "AlphaRatio", Description: "A general tracker", Links: []string{"https://alpharatio.cc/"}, RequestDelay: 3 * time.Second,
		Capabilities: definition.Capabilities{
			Modes:      map[string][]string{"search": {"q"}, "movie-search": {"q", "imdbid"}, "tv-search": {"q", "season", "ep"}},
			Categories: categoriesOfAlphaRatio,
		},
	}, false)
	brokenStones = gazelle{file: "torrents.php"}.siteByAccount(definition.Definition{
		Name: "BrokenStones", Description: "A tracker for macOS and iOS", Links: []string{"https://brokenstones.is/"},
		Capabilities: definition.Capabilities{Modes: textOnly, Categories: []definition.Category{
			{ID: "1", Common: "PC/Mac", Description: "MacOS Apps"},
			{ID: "2", Common: "PC/Mac", Description: "MacOS Games"},
			{ID: "3", Common: "PC/Mobile-iOS", Description: "iOS Apps"},
			{ID: "4", Common: "PC/Mobile-iOS", Description: "iOS Games"},
			{ID: "5", Common: "Other", Description: "Graphics"},
			{ID: "6", Common: "Audio", Description: "Audio"},
			{ID: "7", Common: "Other", Description: "Tutorials"},
			{ID: "8", Common: "Other", Description: "Other"},
		}},
	}, false)
	dicMusic = gazelle{file: "torrents.php"}.siteByAccount(definition.Definition{
		Name: "DICMusic", Language: "zh-CN", Description: "A Chinese tracker for music", Links: []string{"https://dicmusic.com/"},
		Capabilities: definition.Capabilities{Modes: textOnly, Categories: categoriesOfMusic[:2]},
	}, true)
	greatPosterWall = gazelle{
		imdbIn: "searchstr", file: "torrents.php", zone: time.FixedZone("", 8*60*60), // China has no summer time.
		title: func(_ gazelleGroup, one gazelleTorrent) string { return html.UnescapeString(one.FileName) },
	}.siteByAccount(definition.Definition{
		Name: "GreatPosterWall", Language: "zh-CN", Description: "A Chinese tracker for movies", Links: []string{"https://greatposterwall.com/"},
		Capabilities: definition.Capabilities{
			Modes:      map[string][]string{"search": {"q"}, "movie-search": {"q", "imdbid"}},
			Categories: []definition.Category{{ID: "1", Common: "Movies"}},
		},
	}, true)
)

// siteByAccount is one with a name and a password. Some of them also take the cookie of a
// browser, which is the only way for an account with a second factor.
func (g gazelle) siteByAccount(about definition.Definition, takesCookie bool) site {
	about.Settings = []definition.Setting{
		{Name: "username", Type: "text", Label: "User name"},
		{Name: "password", Type: "password", Label: "Password"},
	}
	if takesCookie {
		about.Settings = append(about.Settings, definition.Setting{Name: "cookie", Type: "password", Label: "Cookie of your browser, in place of the name and the password. An account with a second factor needs it"})
	}
	return site{number: 1, about: about, speaks: speaker{search: g.search, read: g.read, login: &login{
		ask: func(a account) request {
			form := url.Values{"username": {a.values["username"]}, "password": {a.values["password"]}, "keeplogged": {"1"}}
			return request{url: a.at("login.php", nil), body: []byte(form.Encode())}
		},
		look:   func(a account) request { return request{url: a.at("ajax.php", url.Values{"action": {"index"}})} },
		isGood: isGoodOfGazelle, page: "login.php", signedIn: "logout.php",
	}}}
}

func isGoodOfGazelle(data []byte) bool {
	var answer struct {
		Status string `json:"status"`
	}
	return json.Unmarshal(data, &answer) == nil && answer.Status == "success"
}

var categoriesOfAlphaRatio = []definition.Category{
	{ID: "1", Common: "TV/SD", Description: "TvSD"},
	{ID: "2", Common: "TV/HD", Description: "TvHD"},
	{ID: "3", Common: "TV/UHD", Description: "TvUHD"},
	{ID: "4", Common: "TV/SD", Description: "TvDVDRip"},
	{ID: "5", Common: "TV/SD", Description: "TvPackSD"},
	{ID: "6", Common: "TV/HD", Description: "TvPackHD"},
	{ID: "7", Common: "TV/UHD", Description: "TvPackUHD"},
	{ID: "8", Common: "Movies/SD", Description: "MovieSD"},
	{ID: "9", Common: "Movies/HD", Description: "MovieHD"},
	{ID: "10", Common: "Movies/UHD", Description: "MovieUHD"},
	{ID: "11", Common: "Movies/SD", Description: "MoviePackSD"},
	{ID: "12", Common: "Movies/HD", Description: "MoviePackHD"},
	{ID: "13", Common: "Movies/UHD", Description: "MoviePackUHD"},
	{ID: "14", Common: "XXX", Description: "MovieXXX"},
	{ID: "15", Common: "Movies/BluRay", Description: "Bluray"},
	{ID: "16", Common: "TV/Anime", Description: "AnimeSD"},
	{ID: "17", Common: "TV/Anime", Description: "AnimeHD"},
	{ID: "18", Common: "PC/Games", Description: "GamesPC"},
	{ID: "19", Common: "Console/XBox", Description: "GamesxBox"},
	{ID: "20", Common: "Console/PS4", Description: "GamesPS"},
	{ID: "21", Common: "Console/Wii", Description: "GamesNin"},
	{ID: "22", Common: "PC/0day", Description: "AppsWindows"},
	{ID: "23", Common: "PC/Mac", Description: "AppsMAC"},
	{ID: "24", Common: "PC/0day", Description: "AppsLinux"},
	{ID: "25", Common: "PC/Mobile-Other", Description: "AppsMobile"},
	{ID: "26", Common: "XXX", Description: "0dayXXX"},
	{ID: "27", Common: "Books", Description: "eBook"},
	{ID: "28", Common: "Audio/Audiobook", Description: "AudioBook"},
	{ID: "29", Common: "Audio/Other", Description: "Music"},
	{ID: "30", Common: "Other", Description: "Misc"},
}
