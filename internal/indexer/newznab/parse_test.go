package newznab

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func TestParseFeedReadsWhatASiteSays(t *testing.T) {
	t.Parallel()
	const source = `<item><title><![CDATA[Série & more]]></title><guid isPermaLink="true">http://site.test/1</guid>` +
		`<atom:link href="x"/><link>http://site.test/page</link><pubDate>Fri, 1 Jan 2027 02:00:00 +0200</pubDate>` +
		`<enclosure url="http://site.test/f.torrent" length="7" type="application/x-bittorrent"/>` +
		`<torznab:attr name="category" value="2000"/><torznab:attr name="category" value="2040"/>` +
		`<torznab:attr name="category" value="2000"/><torznab:attr name="size" value="9"/>` +
		`<torznab:attr name="seeders" value="0"/><torznab:attr name="peers" value="many"/>` +
		`<torznab:attr name="minimumseedtime" value="259200"/><torznab:attr name="minimumratio" value="1.1"/></item>`
	zero := 0
	want := core.IndexerRelease{
		Title: "Série & more", ID: core.NewSecretText("http://site.test/1"), Link: core.NewSecretText("http://site.test/f.torrent"), Size: 9,
		PublishedAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Categories: []int{2000, 2040}, Seeders: &zero,
		Seeding: core.Seeding{Time: 72 * time.Hour, Percent: 110},
	}
	results := parseFeed([]byte(feed(source)), core.IndexerTorznab, noSecret)
	if len(results.Releases) != 1 || !reflect.DeepEqual(results.Releases[0], want) {
		t.Fatalf("got %+v, skipped %v", results.Releases, results.Skipped)
	}
}

func TestParseItemLinksAndSizes(t *testing.T) {
	t.Parallel()
	const magnet = testMagnet
	rows := []struct {
		name, body string
		protocol   core.IndexerProtocol
		link       string
		size       int64
		skip       core.IndexerSkip
	}{
		{"no size", `<link>http://site.test/1</link>`, core.IndexerNewznab, "http://site.test/1", 0, ""},
		{"negative size", `<link>http://site.test/1</link><size>-1</size>`, core.IndexerNewznab, "", 0, core.IndexerSkipSize},
		{"size over the range", `<link>http://site.test/1</link><size>99999999999999999999</size>`, core.IndexerNewznab, "", 0, core.IndexerSkipSize},
		{"magnet link", `<link>` + magnet + `</link>`, core.IndexerTorznab, magnet, 0, ""},
		{"magnet attribute", `<x:attr name="magneturl" value="` + magnet + `"/>`, core.IndexerTorznab, magnet, 0, ""},
		{"magnet link at a Usenet site", `<link>` + magnet + `</link>`, core.IndexerNewznab, "", 0, core.IndexerSkipLink},
		{"script", `<link>javascript:alert(1)</link>`, core.IndexerTorznab, "", 0, core.IndexerSkipLink},
		{"another scheme", `<link>ftp://site.test/1</link>`, core.IndexerTorznab, "", 0, core.IndexerSkipLink},
		{"file", `<link>file:///etc/passwd</link>`, core.IndexerTorznab, "", 0, core.IndexerSkipLink},
	}
	for _, row := range rows {
		release, skip := parseItem([]byte(`<item><title>a</title>`+row.body+`</item>`), row.protocol, noSecret)
		if skip != row.skip || release.Link.Reveal() != row.link || release.Size != row.size {
			t.Errorf("%s: %q, %d, %q", row.name, release.Link.Reveal(), release.Size, skip)
		}
	}
}

func TestParseCapabilities(t *testing.T) {
	t.Parallel()
	got, err := parseCapabilities([]byte(`<caps><server title="x"/><searching><search available="yes"/>`+
		`<tv-search available="yes" supportedParams="q, season,EP"/><movie-search available="no" supportedParams="q"/></searching>`+
		`<categories><category id="2000" name="Movies"><subcat id="2040"/></category><category id="5000"/></categories></caps>`), noSecret)
	want := core.IndexerCapabilities{
		Modes:      map[core.IndexerSearchMode][]string{core.IndexerSearchText: {"q"}, core.IndexerSearchSeries: {"q", "season", "ep"}},
		Categories: []int{2000, 5000},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, refused := range []string{feed(), `<caps/>`, `<caps><searching>`} {
		if _, err := parseCapabilities([]byte(refused), noSecret); err == nil {
			t.Errorf("%s: no error", refused)
		}
	}
}

func TestOtherEncoding(t *testing.T) {
	t.Parallel()
	source := "<?xml version='1.0' encoding='ISO-8859-1'?><rss><item><title>S\xe9rie</title><link>http://site.test/1</link></item></rss>"
	document, err := toUTF8([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	results := parseFeed(document, core.IndexerNewznab, noSecret)
	if len(results.Releases) != 1 || results.Releases[0].Title != "Série" {
		t.Fatalf("got %+v", results)
	}
}

// Entities that a document declares are never expanded, and hostile shapes end soon.
func TestHostileDocumentsEndSoon(t *testing.T) {
	t.Parallel()
	entities := `<!DOCTYPE rss [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;"><!ENTITY f SYSTEM "file:///etc/passwd">]>` +
		`<rss><item><title>&b;</title><link>http://site.test/1</link></item><item><title>&f;</title><link>http://site.test/1</link></item></rss>`
	results := parseFeed([]byte(entities), core.IndexerNewznab, noSecret)
	if len(results.Releases) != 0 || results.Skipped[core.IndexerSkipUnreadable] != 2 {
		t.Errorf("entities: %+v", results)
	}
	started := time.Now()
	for _, unit := range []string{"</item ", "</item", "<item ", "<item>", "<item><title>", "<a>", "<title>", "</item>", "<!--", "<![CDATA["} {
		document := append([]byte("<rss><item>"), bytes.Repeat([]byte(unit), maxAnswerBytes/len(unit))...)
		if got := len(parseFeed(document, core.IndexerNewznab, noSecret).Releases); got != 0 || rootOf(document) != "rss" {
			t.Errorf("%s: %d releases", unit, got)
		}
	}
	// Reading a document again for each of its tags takes more than 10 minutes.
	if took := time.Since(started); took > 2*time.Minute {
		t.Errorf("10 documents of 10 MiB took %s", took)
	}
}

func FuzzParseFeed(f *testing.F) {
	f.Add(feed(goodItem(1)))
	f.Add(`<rss><item><title>a<item/>`)
	f.Add("<?xml version='1.0' encoding='utf-16'?><rss>")
	f.Fuzz(func(t *testing.T, source string) {
		document, err := toUTF8([]byte(source))
		if err != nil {
			return
		}
		results := parseFeed(document, core.IndexerTorznab, noSecret)
		skipped := 0
		for _, count := range results.Skipped {
			skipped += count
		}
		if len(results.Releases)+skipped > maxResults {
			t.Fatalf("%d releases and %d skipped", len(results.Releases), skipped)
		}
		for _, release := range results.Releases {
			if strings.TrimSpace(release.Title) == "" || release.Link.Reveal() == "" || release.Size < 0 {
				t.Fatalf("release %+v", release)
			}
		}
	})
}

// IX-6: markers inside a description are text. They split no result, and a section
// that never ends hides no later result.
func TestIX6MarkersInsideTextSplitNoResult(t *testing.T) {
	t.Parallel()
	const link = `<link>http://site.test/1</link></item>`
	rows := map[string]struct {
		items             string
		releases, skipped int
	}{
		"start in a CDATA section": {`<item><title>a</title><description><![CDATA[x <item> y]]></description>` + link, 1, 0},
		"end in a CDATA section":   {`<item><title>a</title><description><![CDATA[x </item> y]]></description>` + link, 1, 0},
		"both in a comment":        {`<item><title>a</title><!-- <item> </item> -->` + link, 1, 0},
		"comment in a section":     {`<item><title>a</title><description><![CDATA[<!-- ]]></description>` + link + goodItem(2), 2, 0},
		"a comment between":        {goodItem(1) + `<!-- <item><title>old</title>` + link + ` -->` + goodItem(2), 2, 0},
		"section without an end":   {`<item><title><![CDATA[a</title>` + link + goodItem(2) + goodItem(3), 2, 1},
		"comment without an end":   {`<item><title>a</title><!-- ` + link + goodItem(2) + goodItem(3), 2, 1},
		"its end is in the next section": {
			`<item><title><![CDATA[a</title>` + link + `<item><title><![CDATA[b]]></title>` + link, 1, 1,
		},
		"no end, then another": {`<item><title>a</title>` + goodItem(2), 1, 1},
		"the last has no end":  {goodItem(1) + `<item><title>a`, 1, 1},
		"a space in the end":   {`<item><title>a</title><link>http://site.test/1</link></item >` + goodItem(2), 2, 0},
		"a longer name":        {`<items>` + goodItem(1) + `</items>`, 1, 0},
		"too long":             {`<item><title>a</title><description>` + strings.Repeat("x", maxItemBytes) + `</description>` + link + goodItem(2), 1, 1},
	}
	for name, row := range rows {
		results := parseFeed([]byte(feed(row.items)), core.IndexerNewznab, noSecret)
		if len(results.Releases) != row.releases || results.Skipped[core.IndexerSkipUnreadable] != row.skipped {
			t.Errorf("%s: %d releases, skipped %v", name, len(results.Releases), results.Skipped)
		}
	}
}
