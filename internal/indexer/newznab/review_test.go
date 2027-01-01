package newznab

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	testHash    = "0123456789abcdef0123456789abcdef01234567"
	testMagnet  = "magnet:?xt=urn:btih:" + testHash
	testNZB     = `<?xml version="1.0" encoding="UTF-8"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file/></nzb>`
	testTorrent = "d8:announce3:abc4:infod6:lengthi5e4:name1:a12:piece lengthi1e6:pieces0:ee"
)

// IX-11: no way to print the client, or what is around it, shows the key.
func TestIX11PrintedClientHasNoKey(t *testing.T) {
	t.Parallel()
	client := newWorld().client(t, core.IndexerNewznab)
	holder := struct {
		client *Client
		inside Client
		Shown  Client
	}{client, *client, *client}
	for _, value := range []any{client, *client, &holder, holder, []any{*client}, map[string]any{"a": *client}} {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		text := fmt.Sprintf("%v|%+v|%#v|%s|%q|%x|%s", value, value, value, value, value, value, encoded)
		if strings.Contains(text, testKey) || strings.Contains(text, fmt.Sprintf("%x", testKey)) {
			t.Errorf("%T shows the key: %s", value, text)
		}
		if !strings.Contains(fmt.Sprintf("%+v", *client), "site.test") {
			t.Error("control: the printed client does not name the site")
		}
	}
}

// IX-11: a site that repeats the key in its answers does not bring it to a page.
func TestIX11RepeatedKeyStaysInTheClient(t *testing.T) {
	t.Parallel()
	w := newWorld()
	const number = "987654321012"
	w.serve(t, siteAddress, func(writer http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "caps" {
			send(t, writer, `<caps><searching><search available="yes" supportedParams="q,`+testKey+`,unheard"/></searching>`+
				`<categories><category id="2000"/><category id="`+number+`"/></categories></caps>`)
			return
		}
		link := `<link>http://site.test/1</link>`
		send(t, writer, feed(goodItem(1),
			`<item><title>x `+testKey+`</title>`+link+`</item>`, `<item><title>`+encodedKey+`</title>`+link+`</item>`,
			`<item><title>size</title>`+link+`<size>`+number+`</size></item>`,
			`<item><title>numbers</title><guid>`+number+`</guid>`+link+`<x:attr name="category" value="`+number+`"/>`+
				`<x:attr name="category" value="2000"/><x:attr name="seeders" value="`+number+`"/></item>`))
	})
	for _, key := range []string{testKey, number} {
		client, err := New(Config{
			Protocol: core.IndexerNewznab, Address: "http://site.test", APIKey: core.NewSecretText(key), Resolver: w, Dialer: w,
		})
		if err != nil {
			t.Fatal(err)
		}
		offered, err := client.Capabilities(t.Context())
		if err != nil || fmt.Sprint(offered.Modes) != "map[search:[q]]" {
			t.Errorf("capabilities %v, %v", offered, err)
		}
		results, err := client.Search(t.Context(), textQuery)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal([]any{offered, results})
		if err != nil {
			t.Fatal(err)
		}
		if text := strings.ToLower(string(encoded)); strings.Contains(text, key[1:]) {
			t.Errorf("the key %s is in %s", key, text)
		}
		want := map[string]int{testKey: 2, number: 1}[key]
		if results.Skipped[core.IndexerSkipSecret] != want || len(results.Releases) != 5-want {
			t.Errorf("key %s: %d releases, skipped %v", key, len(results.Releases), results.Skipped)
		}
	}
}

// IX-9 for the client: only a file of the protocol is a file.
func TestIX9OnlyAFileOfTheProtocolIsAFile(t *testing.T) {
	t.Parallel()
	rows := map[string]struct {
		protocol core.IndexerProtocol
		body     string
		reason   string // "" for a good file
	}{
		"an NZB":                 {core.IndexerNewznab, testNZB, ""},
		"an older NZB":           {core.IndexerNewznab, "<?xml version='1.0' encoding='ISO-8859-1'?>\n<!DOCTYPE nzb PUBLIC \"a\" \"b\">\n<nzb>\xe9</nzb>\n", ""},
		"a torrent":              {core.IndexerTorznab, testTorrent, ""},
		"text after an NZB":      {core.IndexerNewznab, testNZB + "\n<!-- made by a tool -->\n<?end?>\n", ""},
		"a space in its end":     {core.IndexerNewznab, strings.Replace(testNZB, "</nzb>", "</nzb >", 1), ""},
		"20 levels":              {core.IndexerNewznab, strings.Repeat("<nzb>", 20) + strings.Repeat("</nzb>", 20), ""},
		"21 levels":              {core.IndexerNewznab, strings.Repeat("<nzb>", 21) + strings.Repeat("</nzb>", 21), "not_an_nzb"},
		"only a comment":         {core.IndexerNewznab, `<!-- nothing -->`, "web_page"},
		"cut in a CDATA section": {core.IndexerNewznab, `<nzb><file><segment><![CDATA[</nzb>`, "not_an_nzb"},
		"cut in a comment":       {core.IndexerNewznab, `<nzb><file/><!-- </nzb>`, "not_an_nzb"},
		"an open element":        {core.IndexerNewznab, `<nzb><file></nzb>`, "not_an_nzb"},
		"two NZBs":               {core.IndexerNewznab, `<nzb></nzb><nzb></nzb>`, "not_an_nzb"},
		"an unknown encoding":    {core.IndexerNewznab, `<?xml version="1.0" encoding="nonsense"?><nzb></nzb>`, "not_an_nzb"},
		"more after an NZB":      {core.IndexerNewznab, testNZB + "<html>", "not_an_nzb"},
		"words after an NZB":     {core.IndexerNewznab, testNZB + "<!-- a --> Sign in", "not_an_nzb"},
		"a sign-in page":         {core.IndexerNewznab, `<html>Sign in</html>`, "web_page"},
		"a modern page":          {core.IndexerTorznab, "\n<!DOCTYPE html><html lang=en><p>Sign in", "web_page"},
		"a torrent as an NZB":    {core.IndexerNewznab, testTorrent, "not_an_nzb"},
		"an NZB as a torrent":    {core.IndexerTorznab, testNZB, "not_a_torrent"},
		"half an NZB":            {core.IndexerNewznab, testNZB[:len(testNZB)-4], "not_an_nzb"},
		"half a torrent":         {core.IndexerTorznab, testTorrent[:len(testTorrent)-1], "not_a_torrent"},
		"more than a torrent":    {core.IndexerTorznab, testTorrent + "x", "not_a_torrent"},
		"no info":                {core.IndexerTorznab, "d8:announce3:abce", "not_a_torrent"},
		"info deeper inside":     {core.IndexerTorznab, "d1:ad4:infodeee", "not_a_torrent"},
		"info is a number":       {core.IndexerTorznab, "d4:infoi1ee", "not_a_torrent"},
		"info is a list":         {core.IndexerTorznab, "d4:infolee", "not_a_torrent"},
		"info as a value":        {core.IndexerTorznab, "d1:x4:infodee", "not_a_torrent"},
		"letters as a number":    {core.IndexerTorznab, "d4:infod6:lengthiabceee", "not_a_torrent"},
		"only a sign":            {core.IndexerTorznab, "d4:infod6:lengthi-eee", "not_a_torrent"},
		"a leading zero":         {core.IndexerTorznab, "d4:infod6:lengthi05eee", "not_a_torrent"},
		"minus zero":             {core.IndexerTorznab, "d4:infod6:lengthi-0eee", "not_a_torrent"},
		"zero":                   {core.IndexerTorznab, "d4:infod6:lengthi0eee", ""},
		"a zero in a length":     {core.IndexerTorznab, "d4:infod06:lengthi0eee", "not_a_torrent"},
		"an empty text":          {core.IndexerTorznab, "d0:0:4:infodee", ""},
		"a negative number":      {core.IndexerTorznab, "d4:infod6:lengthi-5eee", ""},
		"a key without value":    {core.IndexerTorznab, "d4:infode1:xe", "not_a_torrent"},
		"a number as a key":      {core.IndexerTorznab, "di1e1:x4:infodee", "not_a_torrent"},
		"deep but good":          {core.IndexerTorznab, "d1:a" + strings.Repeat("l", 98) + strings.Repeat("e", 98) + "4:infodee", ""},
		"info in the text":       {core.IndexerTorznab, "d8:announce7:4:infode", "not_a_torrent"},
		"a length too large":     {core.IndexerTorznab, "d99999999999999999999:a", "not_a_torrent"},
		"open lists":             {core.IndexerTorznab, "d4:info" + strings.Repeat("l", 1<<20), "not_a_torrent"},
		"JSON":                   {core.IndexerNewznab, `{"error": "no"}`, "not_an_nzb"},
		"nothing":                {core.IndexerTorznab, "", "not_a_torrent"},
	}
	for name, row := range rows {
		w := newWorld()
		w.serve(t, siteAddress, page(t, http.StatusOK, row.body))
		file, err := w.client(t, row.protocol).Fetch(t.Context(), core.NewSecretText("http://site.test/f"))
		if row.reason == "" {
			if err != nil || string(file.Data) != row.body {
				t.Errorf("%s: %q, %v", name, file.Data, err)
			}
			continue
		}
		failed, ok := errors.AsType[*core.IndexerError](err)
		if !ok || failed.Kind != core.IndexerMalformed || failed.Reason != row.reason || file.Data != nil {
			t.Errorf("%s: %v with %d bytes, want %s", name, err, len(file.Data), row.reason)
		}
	}
}

// IX-5 for the client: a feed that is cut off never looks like "nothing found".
func TestIX5CutFeedIsAFailure(t *testing.T) {
	t.Parallel()
	whole := feed(goodItem(1), goodItem(2))
	empty := feed()
	rows := map[string]struct {
		body     string
		releases int
		cut      int
		kind     core.IndexerErrorKind
	}{
		"empty":                     {empty, 0, 0, ""},
		"whole":                     {whole, 2, 0, ""},
		"only the start":            {`<rss><channel>`, 0, 0, core.IndexerMalformed},
		"another document":          {`<html><channel></channel></rss></html>`, 0, 0, core.IndexerMalformed},
		"without a channel":         {`<rss version="2.0"></rss>`, 0, 0, core.IndexerMalformed},
		"an empty one is cut":       {empty[:len(empty)-3], 0, 0, core.IndexerMalformed},
		"cut in its own end":        {strings.TrimSuffix(empty, ">") + "\n", 0, 0, core.IndexerMalformed},
		"cut after a result":        {strings.TrimSuffix(whole, `</channel></rss>`), 2, 1, ""},
		"cut in the last result":    {whole[:strings.LastIndex(whole, "<enclosure")], 1, 1, ""},
		"cut in the only result":    {feed(goodItem(1))[:300], 0, 0, core.IndexerMalformed},
		"the end is only in a text": {`<rss><channel><item><title><![CDATA[</rss>]]></title>`, 0, 0, core.IndexerMalformed},
	}
	for name, row := range rows {
		w := newWorld()
		w.serve(t, siteAddress, page(t, http.StatusOK, row.body))
		results, err := w.client(t, core.IndexerNewznab).Search(t.Context(), textQuery)
		if kindOf(t, err) != row.kind || len(results.Releases) != row.releases || results.Skipped[core.IndexerSkipCutOff] != row.cut {
			t.Errorf("%s: %d releases, skipped %v, %v", name, len(results.Releases), results.Skipped, err)
		}
	}
}

func TestTorznabIDAndMagnetLink(t *testing.T) {
	t.Parallel()
	attribute := func(name, value string) string { return `<torznab:attr name="` + name + `" value="` + value + `"/>` }
	const base32 = "AEBAGBAFAYDQQCIKBMGA2DQPCAIREEYU"
	rows := map[string]struct{ body, id, link string }{
		"ID as an attribute":     {attribute("guid", "id-1") + attribute("magneturl", testMagnet), "id-1", testMagnet},
		"the element wins":       {`<guid>id-2</guid>` + attribute("guid", "id-1") + `<link>` + testMagnet + `</link>`, "id-2", testMagnet},
		"hash only":              {attribute("infohash", strings.ToUpper(testHash)), "", testMagnet + "&dn=a+%26+b"},
		"bad magnet, good hash":  {attribute("magneturl", "magnet:garbage") + attribute("infohash", testHash), "", testMagnet + "&dn=a+%26+b"},
		"link before the hash":   {attribute("infohash", testHash) + `<link>http://site.test/1</link>`, "", "http://site.test/1"},
		"base32":                 {`<link>magnet:?dn=a&amp;xt=urn:btih:` + base32 + `</link>`, "", "magnet:?dn=a&xt=urn:btih:" + base32},
		"version 2":              {`<link>magnet:?xt=urn:btmh:1220` + testHash + testHash[:24] + `</link>`, "", "magnet:?xt=urn:btmh:1220" + testHash + testHash[:24]},
		"no hash":                {`<link>magnet:?dn=a</link>`, "", ""},
		"short hash":             {`<link>magnet:?xt=urn:btih:0123</link>`, "", ""},
		"bad hash":               {attribute("infohash", strings.Repeat("z", 40)), "", ""},
		"another kind of a hash": {`<link>magnet:?xt=urn:md5:` + testHash + `</link>`, "", ""},
	}
	for name, row := range rows {
		results := parseFeed([]byte(feed(`<item><title>a &amp; b</title>`+row.body+`</item>`)), core.IndexerTorznab, noSecret)
		if row.link == "" {
			if len(results.Releases) != 0 || results.Skipped[core.IndexerSkipLink] != 1 {
				t.Errorf("%s: %d releases, skipped %v", name, len(results.Releases), results.Skipped)
			}
			continue
		}
		if len(results.Releases) != 1 || results.Releases[0].Link.Reveal() != row.link || results.Releases[0].ID.Reveal() != row.id {
			t.Errorf("%s: %d releases, skipped %v", name, len(results.Releases), results.Skipped)
		}
	}
	if results := parseFeed([]byte(feed(`<item><title>a</title>`+attribute("infohash", testHash)+`</item>`)), core.IndexerNewznab, noSecret); len(results.Releases) != 0 {
		t.Error("a Usenet site got a magnet link")
	}
	w := newWorld()
	w.serve(t, siteAddress, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Location", "magnet:garbage")
		writer.WriteHeader(http.StatusFound)
	})
	for _, link := range []string{"magnet:garbage", "http://site.test/1"} {
		if _, err := w.client(t, core.IndexerTorznab).Fetch(t.Context(), core.NewSecretText(link)); kindOf(t, err) != core.IndexerMalformed {
			t.Errorf("fetch %s: %v", link, err)
		}
	}
}

func noSecret(string) bool { return false }
