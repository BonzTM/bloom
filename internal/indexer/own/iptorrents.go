package own

import (
	"bytes"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

// ipTorrents has no API. Its page looks different with the cookie of a browser, and the cookie
// only works together with the name of that browser.
var ipTorrents = site{
	number: 1,
	about: definition.Definition{
		Name: "IPTorrents", Description: "A general tracker",
		Links: []string{
			"https://iptorrents.com/", "https://iptorrents.me/", "https://nemo.iptorrents.com/", "https://ipt.getcrazy.me/",
			"https://ipt.findnemo.net/", "https://ipt.beelyrics.net/", "https://ipt.venom.global/", "https://ipt.workisboring.net/",
			"https://ipt.lol/", "https://ipt.cool/", "https://ipt.world/", "https://ipt.octopus.town/",
		},
		Settings: []definition.Setting{
			{Name: "cookie", Type: "password", Label: "Cookie of the browser in which you are signed in"},
			{Name: "useragent", Type: "text", Label: "User-Agent of the same browser"},
		},
		Login: &definition.Login{Method: "cookie", Inputs: []definition.Input{{Name: "cookie"}}},
		Capabilities: definition.Capabilities{
			Modes: map[string][]string{
				"search": {"q"}, "movie-search": {"q", "imdbid"}, "tv-search": {"q", "imdbid", "season", "ep"}, "music-search": {"q"}, "book-search": {"q"},
			},
			Categories: categoriesOfIPTorrents(),
		},
	},
	speaks: speaker{
		search: searchIPTorrents, readPage: readIPTorrents, header: headerOfIPTorrents, login: &login{signedIn: signedInAtIPTorrents},
	},
}

// categoriesOfIPTorrents has the numbers of the site for each common category.
func categoriesOfIPTorrents() []definition.Category {
	var all []definition.Category
	for _, each := range []struct{ common, numbers string }{
		{"Movies", "72 54 68 100"},
		{"Movies/3D", "87"},
		{"Movies/SD", "77 90 96 62 7"},
		{"Movies/UHD", "101"},
		{"Movies/HD", "89"},
		{"Movies/DVD", "6"},
		{"Movies/BluRay", "48"},
		{"Movies/Foreign", "38"},
		{"Movies/WEB-DL", "20"},
		{"TV", "73 65"},
		{"TV/Documentary", "26"},
		{"TV/Sport", "55"},
		{"TV/SD", "78 24 25 66 79 4"},
		{"TV/HD", "23 5 99"},
		{"TV/Foreign", "82 83"},
		{"TV/WEB-DL", "22"},
		{"TV/Anime", "60"},
		{"Console", "74"},
		{"Console/Other", "2 47"},
		{"Console/PS4", "71"},
		{"Console/Wii", "50"},
		{"Console/XBox", "44"},
		{"PC/Games", "43 45"},
		{"Audio", "75 93"},
		{"Audio/MP3", "3"},
		{"Audio/Lossless", "80"},
		{"Audio/Video", "37"},
		{"Audio/Other", "21"},
		{"Audio/Audiobook", "64"},
		{"PC/0day", "1 86"},
		{"PC/Mac", "69"},
		{"PC/Mobile-Other", "58"},
		{"Other", "76 98 36"},
		{"Books", "35 102"},
		{"Books/Comics", "94"},
		{"Books/Other", "95"},
		{"Books/Mags", "92"},
		{"XXX", "88 8 81"},
		{"XXX/Other", "85"},
		{"XXX/Pack", "91"},
		{"XXX/ImageSet", "84"},
	} {
		for number := range strings.FieldsSeq(each.numbers) {
			all = append(all, definition.Category{ID: number, Common: each.common})
		}
	}
	return all
}

// signedInAtIPTorrents is the link to sign out, which only a page for an account has.
const signedInAtIPTorrents = "lout.php"

// headerOfIPTorrents goes beside the cookie, which the site can change.
func headerOfIPTorrents(a account) http.Header {
	header := http.Header{}
	if browser := strings.TrimSpace(a.values["useragent"]); browser != "" {
		header.Set("User-Agent", browser)
	}
	return header
}

// searchIPTorrents: a group in brackets with a plus has to be in the result. The ID is only in
// the description. A star ends the name of a whole season, because the episode follows it.
func searchIPTorrents(a account, query core.IndexerQuery) []request {
	values := url.Values{}
	for _, category := range a.about.Categories(query.Categories) {
		values.Set(category, "")
	}
	var groups []string
	if query.IMDbID != "" {
		groups = append(groups, "+("+fullIMDb(query.IMDbID)+")")
		values.Set("qf", "all")
	}
	words := strings.TrimSpace(onlyWords(query.Text) + " " + episodeName(query))
	if query.Season != nil && query.Episode == "" {
		words += "*"
	}
	if words != "" {
		groups = append(groups, "+("+words+")")
	}
	if len(groups) > 0 {
		values.Set("q", strings.Join(groups, " "))
	}
	return []request{{url: a.at("t", values)}}
}

var (
	ipTable    = cascadia.MustCompile(`table#torrents`)
	ipHeading  = cascadia.MustCompile(`thead > tr > th`)
	ipRow      = cascadia.MustCompile(`tbody > tr`)
	ipTitle    = cascadia.MustCompile(`a.hv`)
	ipFile     = cascadia.MustCompile(`a[href^="/download.php/"]`)
	ipCategory = cascadia.MustCompile(`td:first-child a[href^="?"]`)
	ipAbout    = cascadia.MustCompile(`div.sub`)
)

// readIPTorrents finds the results in the page for an account.
func readIPTorrents(a account, data []byte, page *html.Node, now time.Time) (listing, error) {
	if !bytes.Contains(data, []byte(signedInAtIPTorrents)) {
		return listing{}, &refusal{core.IndexerUnauthorized}
	}
	table := ipTable.MatchFirst(page)
	if table == nil {
		return listing{}, errUnknownAnswer
	}
	var columns []string
	for _, heading := range ipHeading.MatchAll(table) {
		columns = append(columns, shownText(heading))
	}
	rows := ipRow.MatchAll(table)
	if ipTitle.MatchFirst(table) == nil && bytes.Contains(data, []byte("No Torrents Found!")) {
		return listing{}, nil
	}
	found := newListing()
	for _, one := range rows {
		found = found.withRow(rowOfIPTorrents(a, one, columns, now))
	}
	if found.rows == 0 {
		return listing{}, errUnknownAnswer
	}
	return found.known()
}

func rowOfIPTorrents(a account, one *html.Node, columns []string, now time.Time) row {
	cells := cellsOf(one)
	cell := func(heading string) string {
		if at := slices.Index(columns, heading); at >= 0 && at < len(cells) {
			return shownText(cells[at])
		}
		return ""
	}
	found := row{size: cell("Sort by size"), seeders: number(cell("Sort by seeders")), leechers: number(cell("Sort by leechers"))}
	if size, readable := definition.Size(found.size); readable {
		found.size = strconv.FormatInt(size, 10)
	}
	if title := ipTitle.MatchFirst(one); title != nil {
		found.title, found.details = shownText(title), onSite(a, attribute(title, "href"))
	}
	if file := ipFile.MatchFirst(one); file != nil {
		found.link = onSite(a, attribute(file, "href"))
	}
	if category := ipCategory.MatchFirst(one); category != nil { // The account can show words in place of pictures.
		found.categories = a.about.Definition.CommonNumbers(strings.TrimPrefix(attribute(category, "href"), "?"), "")
	}
	if about := ipAbout.MatchFirst(one); about != nil {
		found.published = publishedAt(shownText(about), now)
	}
	return found
}

// publishedAt reads "Drama, War | 2 hours ago by somebody".
func publishedAt(about string, now time.Time) time.Time {
	parts := strings.Split(about, "|")
	age, _, _ := strings.Cut(parts[len(parts)-1], " by ")
	at, readable := definition.Ago(age, now)
	if !readable {
		return time.Time{}
	}
	return at
}

func number(shown string) string {
	if count := definition.Count(shown); count != nil {
		return strconv.Itoa(*count)
	}
	return ""
}

// onSite is the address of a link that starts at the root of the site.
func onSite(a account, link string) string { return a.at(strings.TrimLeft(link, "/"), nil) }

func cellsOf(row *html.Node) []*html.Node {
	var cells []*html.Node
	for cell := range row.ChildNodes() {
		if cell.Type == html.ElementNode {
			cells = append(cells, cell)
		}
	}
	return cells
}

func attribute(node *html.Node, name string) string {
	for _, each := range node.Attr {
		if each.Key == name {
			return each.Val
		}
	}
	return ""
}

// shownText is the text of an element in one line.
func shownText(node *html.Node) string {
	var text strings.Builder
	for part := range node.Descendants() {
		if part.Type == html.TextNode {
			text.WriteString(part.Data)
		}
	}
	return strings.Join(strings.Fields(text.String()), " ")
}
