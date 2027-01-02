package newznab

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

// IX-6: three bad results among 100 leave 97, with a reason for each. A site without
// XML and one with 11 MiB fail alone.
func TestIX6BadResultsAndBadSitesFailAlone(t *testing.T) {
	t.Parallel()
	brokenTitles := map[string]struct {
		title string
		want  core.IndexerSkip
	}{
		"empty":             {"<title> </title>", core.IndexerSkipTitle},
		"missing":           {"", core.IndexerSkipTitle},
		"invalid character": {"<title>a\xff</title>", core.IndexerSkipUnreadable},
		"never closed":      {"<title>a", core.IndexerSkipUnreadable},
		"unknown entity":    {"<title>&secret;</title>", core.IndexerSkipUnreadable},
		"bare ampersand":    {"<title>a & b</title>", core.IndexerSkipUnreadable},
	}
	for name, broken := range brokenTitles {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			items := make([]string, 0, 100)
			for number := range 100 {
				items = append(items, goodItem(number))
			}
			items[10] = `<item><title>no link</title><guid>x</guid><enclosure url="" length="5"/></item>`
			items[50] = `<item><title>no number</title><link>http://site.test/1</link><size>1.5 GB</size></item>`
			items[70] = `<item>` + broken.title + `<link>http://site.test/2</link></item>`
			w := newWorld()
			w.serve(t, siteAddress, page(t, http.StatusOK, feed(items...)))
			results, err := w.client(t, core.IndexerNewznab).Search(t.Context(), textQuery)
			if err != nil || len(results.Releases) != 97 {
				t.Fatalf("%d results and %v, want 97", len(results.Releases), err)
			}
			want := map[core.IndexerSkip]int{core.IndexerSkipLink: 1, core.IndexerSkipSize: 1, broken.want: 1}
			if !maps.Equal(results.Skipped, want) {
				t.Fatalf("skipped %v, want %v", results.Skipped, want)
			}
			last := results.Releases[96]
			if last.Title != "Movie 99 & more" || last.Size != 1099 || last.Link.Reveal() != "http://site.test/nzb/99" {
				t.Fatalf("the last result is %q with %d bytes", last.Title, last.Size)
			}
		})
	}
	for name, site := range map[string]struct {
		body string
		want core.IndexerErrorKind
	}{
		"no XML":      {`{"results": []}`, core.IndexerMalformed},
		"a web page":  {`<!DOCTYPE html><html><body>Sign in</body></html>`, core.IndexerMalformed},
		"nothing":     {``, core.IndexerMalformed},
		"11 MiB":      {feed(goodItem(1)) + strings.Repeat(" ", 11<<20), core.IndexerTooLarge},
		"no encoding": {`<?xml version="1.0" encoding="nonsense"?><rss/>`, core.IndexerMalformed},
	} {
		w := newWorld()
		w.serve(t, siteAddress, page(t, http.StatusOK, site.body))
		_, err := w.client(t, core.IndexerNewznab).Search(t.Context(), textQuery)
		if got := kindOf(t, err); got != site.want {
			t.Errorf("%s: %v, want %s", name, err, site.want)
		}
	}
}

func TestSearchKeepsTheFirst100Results(t *testing.T) {
	t.Parallel()
	items := make([]string, 0, 150)
	for number := range 150 {
		items = append(items, goodItem(number))
	}
	w := newWorld()
	w.serve(t, siteAddress, page(t, http.StatusOK, feed(items...)))
	results, err := w.client(t, core.IndexerNewznab).Search(t.Context(), textQuery)
	if err != nil || len(results.Releases) != 100 || results.Releases[99].Title != "Movie 99 & more" {
		t.Fatalf("%d results, %v", len(results.Releases), err)
	}
}

// blockedRows are the refused rows of the second table of spec 0004.
var blockedRows = []struct {
	name, link, host string
	addresses        []string
	want             outbound.Reason
}{
	{"a public host without permission", "http://new.test/f", "new.test", []string{"203.0.113.9"}, outbound.RefusedHost},
	{"a private host", "http://cdn.test/f", "cdn.test", []string{"10.0.0.9"}, outbound.RefusedPrivate},
	{"a public and a private address", "http://cdn.test/f", "cdn.test", []string{"203.0.113.9", "10.0.0.9"}, outbound.RefusedPrivate},
	{"the IPv6 form of a private address", "http://[::ffff:10.0.0.9]/f", "", nil, outbound.RefusedPrivate},
	{"another port", "http://site.test:81/f", "", nil, outbound.RefusedPort},
	{"HTTPS on the same host", "https://site.test/f", "", nil, outbound.RefusedUseHTTPS},
	{"loopback", "http://127.0.0.1/f", "", nil, outbound.RefusedForbidden},
	{"metadata", "http://169.254.169.254/f", "", nil, outbound.RefusedForbidden},
}

// IX-10: each call of the client, redirected to each refused row, and a link there.
func TestIX10BlockedTargetsGetNoConnection(t *testing.T) {
	t.Parallel()
	for _, row := range blockedRows {
		for _, way := range []string{"test", "search", "fetch", "link"} {
			t.Run(row.name+"/"+way, func(t *testing.T) {
				t.Parallel()
				w := newWorld()
				if row.host != "" {
					w.names[row.host] = row.addresses
				}
				w.serve(t, siteAddress, func(writer http.ResponseWriter, r *http.Request) {
					http.Redirect(writer, r, row.link, http.StatusFound)
				})
				client, wantDialed := w.client(t, core.IndexerNewznab, "cdn.test"), []string{siteAddress}
				var err error
				switch way {
				case "test":
					_, err = client.Capabilities(t.Context())
				case "search":
					_, err = client.Search(t.Context(), textQuery)
				case "fetch":
					_, err = client.Fetch(t.Context(), core.NewSecretText("http://site.test/nzb/1"))
				default:
					wantDialed = nil
					_, err = client.Fetch(t.Context(), core.NewSecretText(row.link))
				}
				failed, ok := errors.AsType[*core.IndexerError](err)
				if !ok || failed.Kind != core.IndexerBlocked || failed.Reason != string(row.want) {
					t.Fatalf("error %v, want %s", err, row.want)
				}
				if !slices.Equal(w.dialed, wantDialed) {
					t.Fatalf("connected to %v, want %v", w.dialed, wantDialed)
				}
			})
		}
	}
}

// IX-10: the site gets its key. An allowed host serves the file without it.
func TestIX10OnlyTheSiteGetsTheKey(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.names["cdn.test"] = []string{"203.0.113.5"}
	cdn := w.serve(t, "203.0.113.5:80", page(t, http.StatusOK, testNZB))
	site := w.serve(t, siteAddress, func(writer http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" {
			send(t, writer, feed(`<item><title>a</title><link>http://site.test/get?apikey=`+testKey+`</link></item>`))
			return
		}
		writer.Header().Set("Set-Cookie", "session=1")
		http.Redirect(writer, r, "http://cdn.test/f?id=1&k="+encodedKey, http.StatusFound)
	})
	client := w.client(t, core.IndexerNewznab, "cdn.test")
	results, err := client.Search(t.Context(), textQuery)
	if err != nil || len(results.Releases) != 1 {
		t.Fatalf("search: %v, %v", results, err)
	}
	file, err := client.Fetch(t.Context(), results.Releases[0].Link)
	if err != nil || string(file.Data) != testNZB {
		t.Fatalf("fetch: %q, %v", file.Data, err)
	}
	for _, call := range site.all() {
		if call.URL.Query().Get("apikey") != testKey {
			t.Errorf("control: the site got %s without the key", call.URL)
		}
	}
	got := cdn.all()
	if len(got) != 1 || got[0].RequestURI != "/f?id=1" || got[0].Header.Get("Cookie") != "" || got[0].Header.Get("Referer") != "" {
		t.Fatalf("the allowed host got %+v", got)
	}
}

// IX-10: a torrent site may give a magnet link, as a link and as a redirect. Some write
// its scheme in capitals, which Bloom passes on in lower case.
func TestIX10MagnetLinks(t *testing.T) {
	t.Parallel()
	const magnet = testMagnet
	capitals := strings.Replace(magnet, "magnet:", "MAGNET:", 1)
	w := newWorld()
	w.serve(t, siteAddress, func(writer http.ResponseWriter, r *http.Request) {
		writer.Header().Set("Location", capitals)
		writer.WriteHeader(http.StatusFound)
	})
	for _, link := range []core.SecretText{core.NewSecretText(magnet), core.NewSecretText(capitals), core.NewSecretText("http://site.test/get/1")} {
		file, err := w.client(t, core.IndexerTorznab).Fetch(t.Context(), link)
		if err != nil || file.Magnet.Reveal() != magnet {
			t.Errorf("a torrent site: %q, %v", file.Magnet.Reveal(), err)
		}
		if _, err := w.client(t, core.IndexerNewznab).Fetch(t.Context(), link); kindOf(t, err) != core.IndexerBlocked {
			t.Errorf("a Usenet site: %v", err)
		}
	}
	if _, err := w.client(t, core.IndexerTorznab).Search(t.Context(), textQuery); kindOf(t, err) != core.IndexerMalformed {
		t.Errorf("a search: %v", err)
	}
}

// IX-11: each action works once and fails in several ways. The key is in no error,
// log, span, or printed result. The controls find the site there, and the key at the site.
func TestIX11KeyStaysOutOfEverythingThatTheClientReports(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	release := `<item><title>a</title><guid>http://site.test/?k=` + testKey + `</guid><link>http://site.test/get/` + encodedKey + `</link></item>`
	answers := map[string]http.HandlerFunc{
		"works": func(writer http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("t") == "caps" {
				send(t, writer, `<caps><searching><search available="yes"/></searching></caps>`)
				return
			}
			if r.URL.Path == "/get" {
				send(t, writer, testNZB)
				return
			}
			send(t, writer, feed(release))
		},
		"repeats the key": page(t, http.StatusOK, `<error code="100" description="bad key `+testKey+`"/>`),
		"error page":      page(t, http.StatusInternalServerError, testKey+encodedKey),
		"broken answer":   page(t, http.StatusOK, `<caps><`+testKey+`>`),
		"redirect": func(writer http.ResponseWriter, r *http.Request) {
			http.Redirect(writer, r, "http://new.test/"+encodedKey, http.StatusFound)
		},
		"redirect to name": func(writer http.ResponseWriter, r *http.Request) {
			http.Redirect(writer, r, "http://"+testKey+".test/", http.StatusFound)
		},
		"broken redirect": func(writer http.ResponseWriter, _ *http.Request) {
			writer.Header().Set("Location", "http://%zz"+testKey)
			writer.WriteHeader(http.StatusFound)
		},
		"hangs up": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	}
	var seen bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&seen, &slog.HandlerOptions{Level: slog.LevelDebug}))
	worked, failed := 0, 0
	siteGotKey := 0
	for name, handler := range answers {
		w := newWorld()
		site := w.serve(t, siteAddress, handler)
		client := w.client(t, core.IndexerNewznab)
		offered, testErr := client.Capabilities(t.Context())
		results, searchErr := client.Search(t.Context(), textQuery)
		_, fetchErr := client.Fetch(t.Context(), core.NewSecretText("http://site.test/get?k="+encodedKey))
		log.Info(name, "offered", offered, "results", results)
		fmt.Fprintf(&seen, "%v %+v %#v %#v\n", results, results, results, client.apiKey)
		for _, err := range []error{testErr, searchErr, fetchErr} {
			if err == nil {
				worked++
				continue
			}
			failed++
			log.Error(name, "error", err)
			fmt.Fprintf(&seen, "%v %+v %#v\n", err, err, err)
		}
		for _, call := range site.all() {
			if text, err := url.QueryUnescape(call.RequestURI); err == nil && strings.Contains(text, testKey) {
				siteGotKey++
			}
		}
	}
	spans := fmt.Sprintf("%+v", exporter.GetSpans())
	if worked != 3 || failed != 21 || siteGotKey != 24 {
		t.Fatalf("control: %d worked, %d failed, and the site got the key %d times", worked, failed, siteGotKey)
	}
	for _, text := range []string{seen.String(), spans} {
		if strings.Contains(strings.ToLower(text), "eaky0123456789") {
			t.Fatalf("the key is in %s", text)
		}
	}
	if !strings.Contains(spans, "site.test") || !strings.Contains(seen.String(), "new.test") {
		t.Error("control: the site is not in the spans, or the other host is not in the errors")
	}
}

func TestErrorKinds(t *testing.T) {
	t.Parallel()
	rows := []struct {
		status int
		body   string
		want   core.IndexerErrorKind
	}{
		{200, `<error code="100"/>`, core.IndexerUnauthorized},
		{200, `<?xml version="1.0"?><error code="500"/>`, core.IndexerLimited},
		{403, `<error code="501"/>`, core.IndexerLimited},
		{200, `<error code="201"/>`, core.IndexerRejected},
		{200, `<error/>`, core.IndexerRejected},
		{200, "<?xml version='1.0' encoding='ISO-8859-1'?><error code='100' description='cl\xe9'/>", core.IndexerUnauthorized},
		{200, `<error code="900"/>`, core.IndexerUnavailable},
		{401, "", core.IndexerUnauthorized},
		{403, "", core.IndexerUnauthorized},
		{429, "", core.IndexerLimited},
		{500, "", core.IndexerUnavailable},
		{404, "", core.IndexerMalformed},
	}
	for _, row := range rows {
		w := newWorld()
		site := w.serve(t, siteAddress, page(t, row.status, row.body))
		_, err := w.client(t, core.IndexerNewznab).Search(t.Context(), textQuery)
		if got := kindOf(t, err); got != row.want || len(site.all()) != 1 {
			t.Errorf("%d %s: %s after %d calls, want %s after 1", row.status, row.body, got, len(site.all()), row.want)
		}
	}
	// A file that is gone is told from a site with a wrong address or other trouble.
	for _, row := range []struct {
		status int
		body   string
		want   core.IndexerErrorKind
	}{
		{404, "<html>Not found</html>", core.IndexerGone},
		{410, "", core.IndexerGone},
		{200, `<error code="300" description="No such item"/>`, core.IndexerGone},
		{404, `<error code="300"/>`, core.IndexerGone},
		{404, `<error code="100"/>`, core.IndexerUnauthorized},
		{200, `<error code="201"/>`, core.IndexerRejected},
		{200, `<error code="101"/>`, core.IndexerUnauthorized},
		{503, "", core.IndexerUnavailable},
		{200, "<html>Sign in</html>", core.IndexerMalformed},
	} {
		w := newWorld()
		w.serve(t, siteAddress, page(t, row.status, row.body))
		if _, err := w.client(t, core.IndexerNewznab).Fetch(t.Context(), core.NewSecretText("http://site.test/nzb/1")); kindOf(t, err) != row.want {
			t.Errorf("file with %d %s: %v, want %s", row.status, row.body, err, row.want)
		}
	}
	// A refused download is not a file, whatever the encoding of the answer is.
	w := newWorld()
	w.serve(t, siteAddress, page(t, http.StatusOK, "<?xml version='1.0' encoding='ISO-8859-1'?><error description='cl\xe9' code='501'/>"))
	if _, err := w.client(t, core.IndexerNewznab).Fetch(t.Context(), core.NewSecretText("http://site.test/nzb/1")); kindOf(t, err) != core.IndexerLimited {
		t.Errorf("fetch: %v", err)
	}
	// A file keeps its bytes.
	file := "<?xml version='1.0' encoding='ISO-8859-1'?><nzb>\xe9</nzb>"
	w = newWorld()
	w.serve(t, siteAddress, page(t, http.StatusOK, file))
	if got, err := w.client(t, core.IndexerNewznab).Fetch(t.Context(), core.NewSecretText("http://site.test/nzb/1")); err != nil || string(got.Data) != file {
		t.Errorf("file: %q, %v", got.Data, err)
	}
	// No connection at all.
	_, err := newWorld().client(t, core.IndexerNewznab).Search(t.Context(), textQuery)
	if kindOf(t, err) != core.IndexerUnavailable {
		t.Errorf("no connection: %v", err)
	}
}

// A site that limits Bloom says for how long.
func TestRetryAfter(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.serve(t, siteAddress, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Retry-After", "600")
		writer.WriteHeader(http.StatusTooManyRequests)
	})
	_, err := w.client(t, core.IndexerNewznab).Search(t.Context(), textQuery)
	if failed, ok := errors.AsType[*core.IndexerError](err); !ok || failed.RetryAfter != 10*time.Minute {
		t.Errorf("error %v", err)
	}
}

func TestSearchParameters(t *testing.T) {
	t.Parallel()
	season := 0
	rows := []struct {
		query core.IndexerQuery
		want  string
	}{
		{textQuery, "extended=1&limit=100&q=movie&t=search"},
		{
			core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "tt0123", TMDBID: "9", Categories: []int{2000, 2040}},
			"cat=2000%2C2040&extended=1&imdbid=0123&limit=100&t=movie&tmdbid=9",
		},
		{
			core.IndexerQuery{Mode: core.IndexerSearchSeries, TVDBID: "7", Season: &season, Episode: "3"},
			"ep=3&extended=1&limit=100&season=0&t=tvsearch&tvdbid=7",
		},
	}
	for _, row := range rows {
		got, err := searchParameters(row.query)
		if err != nil || got.Encode() != row.want {
			t.Errorf("%+v: %s, %v", row.query, got.Encode(), err)
		}
	}
	if _, err := searchParameters(core.IndexerQuery{}); !errors.Is(err, core.ErrInvalidArgument) {
		t.Errorf("no mode: %v", err)
	}
}

func TestNewAddsTheAPIPathAndRefusesAKeyInTheAddress(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"http://site.test": "http://site.test/api", "http://site.test/api/": "http://site.test/api",
		"http://site.test/1/results": "http://site.test/1/results/api",
	} {
		client, err := New(Config{Protocol: core.IndexerTorznab, Address: address})
		if err != nil || client.endpoint != want {
			t.Errorf("%s: %v, %v", address, client, err)
		}
	}
	for _, config := range []Config{
		{Protocol: core.IndexerNewznab, Address: "http://site.test/api?apikey=" + testKey},
		{Protocol: core.IndexerNewznab, Address: "http://127.0.0.1"},
		{Protocol: "rss", Address: "http://site.test"},
	} {
		if _, err := New(config); err == nil || strings.Contains(err.Error(), testKey) {
			t.Errorf("%s: %v", config.Address, err)
		}
	}
}
