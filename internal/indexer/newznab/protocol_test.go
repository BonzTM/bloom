package newznab

import (
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// IX-4: the two protocols have the same calls, so only the feed tells them apart.
func TestSearchTellsWhichProtocolTheSiteSpeaks(t *testing.T) {
	t.Parallel()
	const usenet = `<item><title>A</title><link>http://site.test/1</link><enclosure url="http://site.test/1" type="application/x-nzb"/></item>`
	const torrent = `<item><title>A</title><link>http://site.test/1</link><enclosure url="http://site.test/1" type="application/x-bittorrent"/></item>`
	const magnet = `<item><title>A</title><link>magnet:?xt=urn:btih:0123456789012345678901234567890123456789</link></item>`
	const seeders = `<item><title>A</title><link>http://site.test/1</link><torznab:attr name="seeders" value="3"/></item>`
	const plain = `<item><title>A</title><link>http://site.test/1</link></item>`
	document := func(namespaces, items string) string {
		return `<?xml version="1.0"?><rss version="2.0" ` + namespaces + `><channel><title>site</title>` + items + `</channel></rss>`
	}
	const both = `xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/" xmlns:torznab="http://torznab.com/schemas/2015/feed"`
	for name, test := range map[string]struct {
		feed string
		want core.IndexerProtocol
	}{
		"a Usenet file":                       {document(both, usenet), core.IndexerNewznab},
		"a torrent file":                      {document(both, torrent), core.IndexerTorznab},
		"a magnet link":                       {document(both, magnet), core.IndexerTorznab},
		"seeders":                             {document(both, seeders), core.IndexerTorznab},
		"a torrent under the name of Newznab": {document(`xmlns:newznab="x"`, torrent), core.IndexerTorznab},
		"no file type, one name":              {document(`xmlns:newznab="x"`, plain), core.IndexerNewznab},
		"an empty feed, one name":             {document(`xmlns:torznab="x"`, ""), core.IndexerTorznab},
		"an empty feed, both names":           {document(both, ""), ""},
		"an empty feed, no name":              {document("", ""), ""},
		"both kinds of files":                 {document(both, usenet+torrent), ""},
		"a broken item before a good one":     {document(both, `<item><title>`+torrent), core.IndexerTorznab},
	} {
		if got := spokenProtocol([]byte(test.feed)); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
	if got := spokenProtocol([]byte(strings.Repeat("<item>", 1000))); got != "" {
		t.Errorf("junk: %q", got)
	}
}
