package own

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	ipHead = `<html><body><a href="/lout.php">out</a><table id="torrents"><thead><tr><th>Type</th><th>Name</th><th></th><th></th><th>Sort by comments</th><th>Sort by size</th><th>Sort by files</th><th>Sort by snatches</th><th>Sort by seeders</th><th>Sort by leechers</th></tr></thead><tbody>`
	ipGood = `<tr><td><a href="?48"><img></a></td><td><a class="hv" href="/t/71">A film &amp; more 1080p</a><div class="sub">Drama, War | 2 hours ago by somebody</div></td><td></td><td><a href="/download.php/71/A.film.torrent">get</a></td><td>0</td><td>1.5 GB</td><td>3</td><td>9</td><td>1,234</td><td>6</td></tr>`
	ipFoot = `</tbody></table></body></html>`
)

var ipTorrentsOfTests = known{
	login: siteKey + " somebody",
	searches: map[string]search{
		"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{"/t"}},
		"a text":      {core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a (film) +x", Categories: []int{7000}}, []string{"/t?102=&35=&92=&94=&95=&q=%2B%28a+film+x%29"}},
		"a film":      {core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "0123456"}, []string{"/t?q=%2B%28tt0123456%29&qf=all"}},
		"a season":    {core.IndexerQuery{Mode: core.IndexerSearchSeries, Text: "a show", Season: new(3)}, []string{"/t?q=%2B%28a+show+S03%2A%29"}},
		"an episode":  {core.IndexerQuery{Mode: core.IndexerSearchSeries, IMDbID: "tt0123456", Season: new(3), Episode: "4"}, []string{"/t?q=%2B%28tt0123456%29+%2B%28S03E04%29&qf=all"}},
	},
	answer: ipHead + ipGood + ipFoot,
	empty:  ipHead + `<tr><td colspan="10">No Torrents Found!</td></tr>` + ipFoot,
	result: core.IndexerRelease{
		Title: "A film & more 1080p", ID: core.NewSecretText("http://site.test/t/71"), Link: core.NewSecretText("http://site.test/download.php/71/A.film.torrent"),
		Size: 1610612736, PublishedAt: testNow.Add(-2 * time.Hour), Categories: []int{2000}, Seeders: new(1234), Peers: new(1240),
	},
	file: "/download.php/71/A.film.torrent",
	unknown: []string{
		ipHead + ipFoot, `<a href="/lout.php">out</a>`, ipHead + `<tr><td>Something else</td></tr>` + ipFoot,
		`<a href="/lout.php">out</a><table id="torrents"><tr><td>No Torrents Found</td></tr></table>`,
	},
	strange: core.IndexerNeedsCookie, stranger: core.IndexerNeedsCookie,
}

// The columns are found by their headings, because an account can hide some. Without one, or with
// words in the place of pictures, a result comes without what it says.
func TestPagesOfIPTorrents(t *testing.T) {
	const other = `<html><a href="/lout.php">out</a><table id="torrents"><thead><tr><th>Name</th><th>Sort by seeders</th><th>Sort by size</th></tr></thead><tbody>` +
		`<tr><td>Movies <a class="hv" href="/t/1">First</a><a href="/download.php/1/x">get</a><div class="sub">last week</div></td><td>7</td><td>10 MB</td></tr>` +
		`<tr><td><a class="hv" href="/t/2">No file</a></td><td>7</td><td>10 MB</td></tr>` +
		`<tr><td><a class="hv" href="/t/3">No size</a><a href="/download.php/3/x">get</a></td><td>7</td><td>large</td></tr>` +
		`<tr><td><a class="hv" href="/t/4">Short</a><a href="/download.php/4/x">get</a></td></tr></tbody></table></html>`
	results, err := newClient(t, newWorld(t, says(http.StatusOK, other)), "iptorrents").Search(t.Context(), core.IndexerQuery{})
	if err != nil || len(results.Releases) != 2 || results.Skipped[core.IndexerSkipLink] != 1 || results.Skipped[core.IndexerSkipSize] != 1 {
		t.Fatalf("%+v, %v", results, err)
	}
	first, short := results.Releases[0], results.Releases[1]
	if first.Title != "First" || first.Size != 10<<20 || *first.Seeders != 7 || first.Peers != nil || !first.PublishedAt.IsZero() || len(first.Categories) != 0 {
		t.Errorf("another layout: %+v", first)
	}
	if short.Title != "Short" || short.Size != 0 || short.Seeders != nil {
		t.Errorf("a short row: %+v", short)
	}
}

// A page that is no answer for an account asks for a new cookie, whatever else it says.
func TestIPTorrentsWithoutAnAccount(t *testing.T) {
	signedOut := strings.Replace(ipTorrentsOfTests.answer, "lout.php", "login.php", 1)
	client := newClient(t, newWorld(t, says(http.StatusOK, signedOut)), "iptorrents")
	if results, err := client.Search(t.Context(), core.IndexerQuery{}); kindOf(err) != core.IndexerNeedsCookie {
		t.Errorf("%+v, %v", results, err)
	}
	if !client.HoldsSecret("x " + siteKey) {
		t.Error("the cookie is no secret")
	}
}

// Each category of a site is one that Bloom knows, so none of them falls away.
func TestCategoriesOfTheSites(t *testing.T) {
	for _, id := range IDs() {
		file, _ := File(id)
		about, _ := Describe(file.Content)
		for _, category := range about.Capabilities.Categories {
			if numbers := about.CommonNumbers(category.ID, ""); len(numbers) == 0 || numbers[0] == 0 {
				t.Errorf("%s: %+v is %v", id, category, numbers)
			}
		}
	}
}
