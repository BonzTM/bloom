package own

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

// avistaZ is what one of these five sites does in another way than the others. They have the
// same interface, which gives a token for a name, a password, and a number of the account.
type avistaZ struct {
	// parameters are for what is asked besides the words.
	parameters func(categories []string) url.Values
	// categories are those of a result.
	categories func(a account, one avistaZRow) []int
	// title is the name of a result.
	title func(one avistaZRow) string
	// hasBareEpisodes is for a site with episodes that have no season.
	hasBareEpisodes bool
	// tokenForFiles is for a site whose links need the token too.
	tokenForFiles bool
}

// avistaZPath is a part of the addresses of these sites.
const avistaZPath = "api/v1/jackett/"

// avistaZGap is a little more than the six seconds that other programs keep to.
const avistaZGap = 7 * time.Second

var (
	animeZ = avistaZ{parameters: byFormat, categories: kindOfFormat, title: releaseTitle, tokenForFiles: true}.site("AnimeZ", "https://animez.to/", "A tracker for anime and manga", map[string][]string{"search": {"q"}, "movie-search": {"q"}, "tv-search": {"q", "season", "ep"}, "book-search": {"q"}}, []definition.Category{
		{ID: "TV", Common: "TV/Anime"},
		{ID: "TV_SHORT", Common: "TV/Anime"},
		{ID: "MOVIE", Common: "Movies"},
		{ID: "SPECIAL", Common: "TV/Anime"},
		{ID: "OVA", Common: "TV/Anime"},
		{ID: "ONA", Common: "TV/Anime"},
		{ID: "MUSIC", Common: "TV/Anime"},
		{ID: "MANGA", Common: "Books/Comics"},
		{ID: "NOVEL", Common: "Books/Foreign"},
		{ID: "ONE_SHOT", Common: "Books/Foreign"},
	})
	avistaZOfAsia = avistaZ{parameters: byType, categories: kindOfType, title: fileTitle, hasBareEpisodes: true}.site("AvistaZ", "https://avistaz.to/", "A tracker for movies and series of Asia", withTVDB, moviesAndSeries)
	cinemaZ       = avistaZ{parameters: byType, categories: kindOfType, title: fileTitle}.site("CinemaZ", "https://cinemaz.to/", "A tracker for movies and series from outside of Asia", withIMDb, moviesAndSeries)
	exoticaZ      = avistaZ{parameters: byType, categories: kindOfCategory, title: fileTitle}.site("ExoticaZ", "https://exoticaz.to/", "A tracker for adults", textOnly, []definition.Category{
		{ID: "1", Common: "XXX/x264"},
		{ID: "2", Common: "XXX/Pack"},
		{ID: "3", Common: "XXX/Pack"},
		{ID: "4", Common: "XXX/Pack"},
		{ID: "5", Common: "XXX/DVD"},
		{ID: "6", Common: "XXX/x264"},
		{ID: "7", Common: "XXX/ImageSet"},
		{ID: "8", Common: "XXX/ImageSet"},
	})
	privateHD = avistaZ{parameters: byType, categories: kindOfType, title: fileTitle}.site("PrivateHD", "https://privatehd.to/", "A tracker for movies and series in high resolution", withTVDB, moviesAndSeries)
)

var (
	withIMDb        = map[string][]string{"search": {"q"}, "movie-search": {"q", "imdbid"}, "tv-search": {"q", "season", "ep", "imdbid"}}
	withTVDB        = map[string][]string{"search": {"q"}, "movie-search": {"q", "imdbid", "tmdbid"}, "tv-search": {"q", "season", "ep", "imdbid", "tvdbid"}}
	moviesAndSeries = []definition.Category{{ID: "1", Common: "Movies"}, {ID: "2", Common: "TV"}}
)

func (z avistaZ) site(name, address, description string, modes map[string][]string, categories []definition.Category) site {
	about := definition.Definition{
		Name: name, Description: description, Links: []string{address}, RequestDelay: avistaZGap,
		Settings: []definition.Setting{
			{Name: "username", Type: "text", Label: "User name"},
			{Name: "password", Type: "password", Label: "Password"},
			{Name: "pid", Type: "password", Label: "PID, from your profile"},
		},
		Capabilities: definition.Capabilities{Modes: modes, Categories: categories},
	}
	return site{number: 1, about: about, speaks: speaker{
		search: z.search, read: z.read, bareFiles: !z.tokenForFiles, nothing: http.StatusNotFound,
		header: func(a account) http.Header { return http.Header{"Authorization": {"Bearer " + a.token}} },
		// Two public programs get a new token after a 401 and a 412 only. A 403 is the answer to this call.
		refuses: map[int]core.IndexerErrorKind{http.StatusPreconditionFailed: core.IndexerUnauthorized, http.StatusForbidden: core.IndexerRejected},
		trimmed: []string{"pid"},
		login:   &login{ask: loginOfAvistaZ, token: tokenOfAvistaZ, refused: []int{http.StatusUnauthorized, http.StatusUnprocessableEntity}},
	}}
}

func loginOfAvistaZ(a account) request {
	form := url.Values{"username": {a.values["username"]}, "password": {a.values["password"]}, "pid": {a.values["pid"]}}
	return request{url: a.at(avistaZPath+"auth", nil), body: []byte(form.Encode())}
}

func tokenOfAvistaZ(data []byte) string {
	var answer struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(data, &answer) != nil {
		return ""
	}
	return answer.Token
}

// byType takes one category only, and 0 stands for all.
func byType(categories []string) url.Values {
	kind := "0"
	if len(categories) == 1 {
		kind = categories[0]
	}
	return url.Values{"in": {"1"}, "type": {kind}}
}

func byFormat(categories []string) url.Values {
	if len(categories) == 0 {
		return url.Values{}
	}
	return url.Values{"format[]": categories}
}

func (z avistaZ) search(a account, query core.IndexerQuery) []request {
	categories := a.about.Categories(query.Categories)
	values := z.parameters(categories)
	values.Set("limit", strconv.Itoa(avistaZResults))
	words := ""
	switch {
	case query.IMDbID != "":
		values.Set("imdb", fullIMDb(query.IMDbID))
	case query.TMDBID != "":
		values.Set("tmdb", query.TMDBID)
	case query.TVDBID != "":
		values.Set("tvdb", query.TVDBID)
	default:
		words = query.Text
	}
	if words = strings.TrimSpace(words + " " + z.episode(query)); words != "" {
		values.Set("search", words)
	}
	isNarrow := len(categories) > 0 || words != "" || query.IMDbID+query.TMDBID+query.TVDBID != ""
	return []request{{url: a.at(avistaZPath+"torrents", values), isNarrow: isNarrow}}
}

func (z avistaZ) episode(query core.IndexerQuery) string {
	if z.hasBareEpisodes && query.Episode != "" && (query.Season == nil || *query.Season == 0) {
		return "E" + query.Episode
	}
	return episodeName(query)
}

// avistaZResults is the most that the sites give at once.
const avistaZResults = 50

type avistaZRow struct {
	Link         string                     `json:"download"`
	Details      string                     `json:"url"`
	File         string                     `json:"file_name"`
	ReleaseTitle string                     `json:"release_title"`
	Kind         string                     `json:"type"`
	Format       string                     `json:"format"`
	Category     map[string]json.RawMessage `json:"category"`
	Added        string                     `json:"created_at_iso"`
	Size         text                       `json:"file_size"`
	Seeders      text                       `json:"seed"`
	Leechers     text                       `json:"leech"`
}

func (z avistaZ) read(a account, data []byte) (listing, error) {
	var answer struct {
		Rows *[]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &answer); err != nil || answer.Rows == nil {
		return listing{}, errUnknownAnswer
	}
	return read(*answer.Rows, func(one avistaZRow) row {
		return row{
			title: z.title(one), link: one.Link, details: one.Details, size: string(one.Size), seeders: string(one.Seeders), leechers: string(one.Leechers),
			published: withZone(one.Added), categories: z.categories(a, one),
		}
	}).known()
}

func fileTitle(one avistaZRow) string { return one.File }

func releaseTitle(one avistaZRow) string { return cmp.Or(one.ReleaseTitle, one.File) }

// musicNumber is the common number of everything to listen to.
const musicNumber = 3000

// kindOfType: music has no category of the site, because nobody can ask for it.
func kindOfType(a account, one avistaZRow) []int {
	switch strings.ToUpper(one.Kind) {
	case "MOVIE":
		return a.about.Definition.CommonNumbers("1", "")
	case "TV-SHOW":
		return a.about.Definition.CommonNumbers("2", "")
	case "MUSIC":
		return []int{musicNumber}
	}
	return nil
}

func kindOfFormat(a account, one avistaZRow) []int {
	return a.about.Definition.CommonNumbers(one.Format, "")
}

func kindOfCategory(a account, one avistaZRow) []int {
	for id := range one.Category {
		if numbers := a.about.Definition.CommonNumbers(id, ""); len(numbers) > 0 {
			return numbers // All categories of this site are of one kind.
		}
	}
	return nil
}

// withZone reads a time that names its zone.
func withZone(text string) time.Time {
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}
	}
	return at.UTC()
}
