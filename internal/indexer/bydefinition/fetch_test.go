package bydefinition

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// withDownload is pageSource with a part for the download.
func withDownload(part string) string { return pageSource + "download:\n" + part }

const twoLinks = "  selectors:\n    - {selector: a.first, attribute: href}\n    - {selector: a.second, attribute: href}\n"

// quickClient has no gap between two calls, for the tests that are not about it.
func quickClient(t *testing.T, w *world, source string, change func(*Config)) *Client {
	t.Helper()
	return newClient(t, w, source, func(config *Config) {
		config.CallGap = time.Nanosecond
		if change != nil {
			change(config)
		}
	})
}

// The answer to a "thank you" is not used. So it does not keep the one place for a large
// answer, which the page of the result needs next: that would wait until the time is over.
// How long a large page takes to read is no part of this test.
func TestLargeAnswerBeforeALargePage(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file":
			write(writer, torrent)
		default:
			write(writer, `<a class=first href="/file">get</a>`+strings.Repeat(" ", 1<<20-35))
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client := quickClient(t, w, withDownload("  before: {path: thanks}\n"+twoLinks), patient)
	if _, err := client.Fetch(ctx, core.NewSecretText("http://site.test/show/1")); err != nil {
		t.Errorf("the file: %v after %q", err, w.took())
	}
}

// SD-3: the link of a result leads to its page, and the page to the file. The calls are as
// the definition describes them, and never more than three.
func TestSD3FileBehindAPage(t *testing.T) {
	t.Parallel()
	const hash = "0123456789abcdef0123456789ABCDEF01234567"
	const byHash = "  infohash:\n    hash: {selector: p.hash, filters: [{name: regexp, args: \"([A-Fa-f0-9]{40})\"}]}\n    title: {selector: h1}\n"
	pages := map[string]string{
		"/show/1":    `<a class=first href="../files/1.torrent">get</a>`,
		"/show/2":    `<a class=first href="/dead">get</a><a class=second href="/files/2">mirror</a>`,
		"/show/3":    `<a class=first href="/page">get</a><a class=second href="/files/3">mirror</a>`,
		"/show/4":    `<a class=first href="` + "magnet:?xt=urn:btih:" + hash + `">magnet</a>`,
		"/show/5":    `<p>This torrent was removed</p>`,
		"/show/6":    `<h1>A Film</h1><p class=hash>Hash: ` + hash + `</p>`,
		"/show/7":    `<a class=first href="/dead">1</a><a class=second href="/dead2">2</a>`,
		"/show/8":    `<a class=first href="javascript:get()">get</a><a class=second href="/files/8">mirror</a>`,
		"/api/hash":  `{"name":"A Film","hash":"` + hash + `"}`,
		"/page":      `<p>Wait 5 seconds</p>`,
		"/show/away": "",
		"/show/9":    `<a class=first href="/dead">get</a><a class=second href="magnet:?xt=urn:btih:` + hash + `">magnet</a>`,
	}
	w := func() *world {
		return newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			page, known := pages[r.URL.Path]
			switch {
			case strings.HasPrefix(r.URL.Path, "/files/"):
				write(writer, torrent)
			case r.URL.Path == "/show/10":
				http.Redirect(writer, r, "magnet:?xt=urn:btih:"+hash, http.StatusFound)
			case strings.HasSuffix(r.URL.Path, "/thanks"):
				http.Redirect(writer, r, "/", http.StatusFound)
			case known && page != "":
				write(writer, page)
			default:
				writer.WriteHeader(http.StatusNotFound)
			}
		})
	}
	magnet := "magnet:?xt=urn:btih:" + strings.ToLower(hash) + "&dn=A+Film"
	for name, test := range map[string]struct {
		part, link, magnet string
		want               core.IndexerErrorKind
		calls              []string
	}{
		"a link of the page":          {part: twoLinks, link: "/show/1", calls: []string{"GET /show/1", "GET /files/1.torrent"}},
		"the first link is dead":      {part: twoLinks, link: "/show/2", calls: []string{"GET /show/2", "GET /dead", "GET /files/2"}},
		"the first link is no file":   {part: twoLinks, link: "/show/3", calls: []string{"GET /show/3", "GET /page", "GET /files/3"}},
		"the first link is no link":   {part: twoLinks, link: "/show/8", calls: []string{"GET /show/8", "GET /files/8"}},
		"a magnet link":               {part: twoLinks, link: "/show/4", magnet: "magnet:?xt=urn:btih:" + hash, calls: []string{"GET /show/4"}},
		"a page without a link":       {part: twoLinks, link: "/show/5", want: core.IndexerMalformed, calls: []string{"GET /show/5"}},
		"a page that is gone":         {part: twoLinks, link: "/show/away", want: core.IndexerGone, calls: []string{"GET /show/away"}},
		"all links are dead":          {part: twoLinks, link: "/show/7", want: core.IndexerGone, calls: []string{"GET /show/7", "GET /dead", "GET /dead2"}},
		"a hash":                      {part: byHash, link: "/show/6", magnet: magnet, calls: []string{"GET /show/6"}},
		"a page without a hash":       {part: byHash, link: "/show/5", want: core.IndexerMalformed, calls: []string{"GET /show/5"}},
		"a thank you before":          {part: "  before: {path: \"{{ .DownloadUri.AbsoluteUri }}/thanks\", method: post}\n" + twoLinks, link: "/show/1", calls: []string{"POST /show/1/thanks", "GET /show/1", "GET /files/1.torrent"}},
		"a thank you with an ID":      {part: "  before: {path: \"thanks/{{ .DownloadUri.Query.id }}?id={{ .DownloadUri.Query.id }}\"}\n" + twoLinks, link: "/show/1?id=a%2Bb%26c%20d", calls: []string{"GET /thanks/a%2Bb%26c%20d?id=a%2Bb%26c%20d", "GET /show/1?id=a%2Bb%26c%20d", "GET /files/1.torrent"}},
		"a refused thank you":         {part: "  before: {path: nowhere}\n" + twoLinks, link: "/show/1", calls: []string{"GET /nowhere", "GET /show/1", "GET /files/1.torrent"}},
		"a hash of the call before":   {part: "  before: {path: api/hash, inputs: {id: \"{{ .DownloadUri.Query.id }}\", from: \"{{ .DownloadUri.AbsolutePath }}\"}}\n  infohash:\n    usebeforeresponse: true\n    hash: {selector: \":root\", filters: [{name: regexp, args: \"([a-fA-F0-9]{40})\"}]}\n    title: {text: A Film}\n", link: "/show/1?id=7", magnet: magnet, calls: []string{"GET /api/hash?id=7&from=%2Fshow%2F1"}},
		"only a POST":                 {part: "  method: post\n  headers: {Referer: [\"{{ .Config.sitelink }}list.php\"]}\n", link: "/files/9", calls: []string{"POST /files/9"}},
		"three calls and no more":     {part: "  before: {path: nowhere}\n" + twoLinks, link: "/show/2", want: core.IndexerGone, calls: []string{"GET /nowhere", "GET /show/2", "GET /dead"}},
		"a magnet link needs no call": {part: "  before: {path: nowhere}\n" + twoLinks, link: "/show/9", magnet: "magnet:?xt=urn:btih:" + hash, calls: []string{"GET /nowhere", "GET /show/9", "GET /dead"}},
		"a page that leads to one":    {part: twoLinks, link: "/show/10", magnet: "magnet:?xt=urn:btih:" + hash, calls: []string{"GET /show/10"}},
		"another host in the result":  {part: twoLinks, link: "http://files.test/show/1", want: core.IndexerBlocked},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := w()
			link := test.link
			if strings.HasPrefix(link, "/") {
				link = "http://site.test" + link
			}
			file, err := quickClient(t, w, withDownload(test.part), nil).Fetch(t.Context(), core.NewSecretText(link))
			if kindOf(err) != test.want || test.want == "" && err != nil {
				t.Errorf("%v, want %q", err, test.want)
			}
			if test.want == "" && (file.Magnet.Reveal() != test.magnet || test.magnet == "" && string(file.Data) != torrent) {
				t.Errorf("got %q and %q", file.Data, file.Magnet.Reveal())
			}
			took := w.took()
			calls := make([]string, 0, len(took))
			for _, call := range took {
				calls = append(calls, strings.Replace(call, " site.test", " ", 1))
			}
			if !slices.Equal(calls, test.calls) {
				t.Errorf("calls %q, want %q", calls, test.calls)
			}
		})
	}
}

// That a file is gone is final, so it takes an answer of each link. One that failed for another
// reason can have the file later.
func TestFileIsOnlyGoneAtEveryLink(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		first, second int
		want          core.IndexerErrorKind
	}{
		"both":                 {http.StatusNotFound, http.StatusGone, core.IndexerGone},
		"the site is away":     {http.StatusServiceUnavailable, http.StatusNotFound, core.IndexerUnavailable},
		"and then it is away":  {http.StatusNotFound, http.StatusServiceUnavailable, core.IndexerUnavailable},
		"the first is no file": {http.StatusOK, http.StatusNotFound, core.IndexerMalformed},
	} {
		w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/show/1":
				write(writer, `<a class=first href="/first">get</a><a class=second href="/second">mirror</a>`)
			case "/first":
				writer.WriteHeader(test.first)
			default:
				writer.WriteHeader(test.second)
			}
		})
		_, err := quickClient(t, w, withDownload(twoLinks), nil).Fetch(t.Context(), core.NewSecretText("http://site.test/show/1"))
		if calls := w.took(); kindOf(err) != test.want || len(calls) != 3 {
			t.Errorf("%s: %v after %q, want %q after both links", name, err, calls, test.want)
		}
	}
}

// SD-5: the page of a result names the next address. Another host needs the permission of the
// operator, and never gets the cookie. An address with the secret in it is not called at all.
func TestSD5PageThatLeadsElsewhere(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		link  string
		hosts []string
		want  core.IndexerErrorKind
		calls int
	}{
		"not allowed":              {"http://files.test/1", nil, core.IndexerBlocked, 0},
		"allowed":                  {"http://files.test/1", []string{"files.test"}, "", 1},
		"with a value of a cookie": {"http://files.test/0123456789abcdef/1", []string{"files.test"}, core.IndexerBlocked, 0},
		"this computer":            {"http://127.0.0.1/1", []string{"files.test"}, core.IndexerBlocked, 0},
	} {
		others := 0
		w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			if r.Host == "site.test" {
				if r.Header.Get("Cookie") != siteCookie {
					t.Errorf("%s: the site got the cookie %q", name, r.Header.Get("Cookie"))
				}
				write(writer, fmt.Sprintf(`<a class=first href="%s">get</a>`, test.link))
				return
			}
			others++
			if r.Header.Get("Cookie") != "" || r.Header.Get("User-Agent") != "Bloom" {
				t.Errorf("%s: the other host got %v", name, r.Header)
			}
			write(writer, torrent)
		})
		client := quickClient(t, w, cookieSource+"download:\n"+twoLinks, func(config *Config) {
			config.Site.Settings, config.Hosts = map[string]string{"cookie": siteCookie, "useragent": "A browser"}, test.hosts
		})
		if _, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/show/1")); kindOf(err) != test.want || test.want == "" && err != nil || others != test.calls {
			t.Errorf("%s: %v after %d calls to another host, want %q and %d", name, err, others, test.want, test.calls)
		}
	}
}

// The same file is asked for once more, after the site had forgotten the session. A "thank you"
// that it has answered is not sent again: it can count at the site. Another result gets its own.
func TestRepeatedFileSendsNoSecondThankYou(t *testing.T) {
	t.Parallel()
	known := false
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/thanks"):
			write(writer, "welcome")
		case !known:
			writer.WriteHeader(http.StatusForbidden)
		case strings.HasPrefix(r.URL.Path, "/show/"):
			write(writer, `<a class=first href="/file">get</a>`)
		default:
			write(writer, torrent)
		}
	})
	client := quickClient(t, w, cookieSource+"download:\n  before: {path: \"{{ .DownloadUri.AbsoluteUri }}/thanks\", method: post}\n"+twoLinks, func(config *Config) {
		config.Site.Settings = map[string]string{"cookie": siteCookie}
	})
	if calls := client.CallsFor(core.IndexerUseFetch); calls != 3 {
		t.Errorf("%d calls for a file, want 3", calls)
	}
	if _, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/show/1")); kindOf(err) != core.IndexerNeedsCookie {
		t.Fatalf("the first time: %v", err)
	}
	if calls := client.CallsFor(core.IndexerUseFetch); calls != 2 {
		t.Errorf("%d calls for the repeat, want 2", calls)
	}
	known = true
	for _, link := range []string{"http://site.test/show/1", "http://site.test/show/2"} {
		if _, err := client.Fetch(t.Context(), core.NewSecretText(link)); err != nil {
			t.Errorf("%s: %v", link, err)
		}
	}
	got := w.took()
	want := []string{
		"POST site.test/show/1/thanks", "GET site.test/show/1", "GET site.test/show/1", "GET site.test/file",
		"POST site.test/show/2/thanks", "GET site.test/show/2", "GET site.test/file",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the site got %q, want %q", got, want)
	}
}

// A site that says that there were too many calls gets no other one.
func TestFetchEndsAtALimitOfTheSite(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"/thanks", "/show/1", "/first"} {
		calls := 0
		w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			calls++
			if r.URL.Path == step {
				writer.Header().Set("Retry-After", "600")
				writer.WriteHeader(http.StatusTooManyRequests)
				return
			}
			write(writer, `<a class=first href="/first">1</a><a class=second href="/second">2</a>`)
		})
		client := quickClient(t, w, withDownload("  before: {path: thanks}\n"+twoLinks), nil)
		if _, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/show/1")); kindOf(err) != core.IndexerLimited {
			t.Errorf("%s: %v", step, err)
		}
		if want := map[string]int{"/thanks": 1, "/show/1": 2, "/first": 3}[step]; calls != want {
			t.Errorf("%s: %d calls, want %d", step, calls, want)
		}
	}
}

// The call before the download can show that the site refuses more than this call. Then its
// reason counts, and nothing else is called. A second "thank you" that the site does not want
// is harmless.
func TestAnswerToTheCallBefore(t *testing.T) {
	t.Parallel()
	for answer, want := range map[int]core.IndexerErrorKind{
		http.StatusUnauthorized: core.IndexerNeedsCookie, http.StatusTooManyRequests: core.IndexerLimited,
		http.StatusInternalServerError: core.IndexerUnavailable, http.StatusServiceUnavailable: core.IndexerUnavailable,
		http.StatusForbidden: "", http.StatusNotFound: "", http.StatusSeeOther: "", http.StatusOK: "",
	} {
		for _, method := range []string{"get", "post"} {
			w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/thanks":
					writer.Header().Set("Retry-After", "600")
					writer.Header().Set("Location", "/")
					writer.WriteHeader(answer)
				case "/show/1":
					write(writer, `<a class=first href="/file">get</a>`)
				default:
					write(writer, torrent)
				}
			})
			client := quickClient(t, w, cookieSource+"download:\n  before: {path: thanks, method: "+method+"}\n"+twoLinks, func(config *Config) {
				config.Site.Settings = map[string]string{"cookie": siteCookie}
			})
			_, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/show/1"))
			if kindOf(err) != want || want == "" && err != nil {
				t.Errorf("%s %d: %v, want %q", method, answer, err, want)
				continue
			}
			failed, _ := errors.AsType[*core.IndexerError](err)
			if calls := len(w.took()); want != "" && (calls != 1 || failed.RetryAfter != 10*time.Minute) {
				t.Errorf("%s %d: %d calls, and the site wants a wait of %s", method, answer, calls, failed.RetryAfter)
			}
		}
	}
}

// A page can be hostile too. It costs this one file.
func TestFetchOfAHostilePage(t *testing.T) {
	t.Parallel()
	for name, page := range map[string]string{"too many elements": strings.Repeat("<p>", 200_000), "too large": strings.Repeat("x", 2<<20)} {
		client := quickClient(t, newWorld(t, status(http.StatusOK, page)), withDownload(twoLinks), nil)
		if _, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/show/1")); kindOf(err) != core.IndexerMalformed {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The site answered in time, and only the page of this file takes too long. The reason says so,
// because a timeout alone would concern every call to the site.
func TestPageOfAFileThatTakesTooLong(t *testing.T) {
	t.Parallel()
	const byHash = "  before: {path: thanks}\n  infohash:\n    usebeforeresponse: true\n    hash: {selector: p.hash}\n    title: {selector: h1}\n"
	page := status(http.StatusOK, `<h1>A Film</h1><p class=hash>0123456789abcdef0123456789abcdef01234567</p><a class=first href="/file">get</a>`)
	for name, source := range map[string]string{"the link of the file": withDownload(twoLinks), "the hash in the call before": withDownload(byHash)} {
		w := newWorld(t, page)
		_, err := quickClient(t, w, source, slow).Fetch(t.Context(), core.NewSecretText("http://site.test/show/1"))
		failed, ok := errors.AsType[*core.IndexerError](err)
		if !ok || failed.Kind != core.IndexerTimeout || failed.Reason != core.IndexerSlowPage || len(w.took()) != 1 {
			t.Errorf("%s: %v after %q, want a timeout for a slow page after one call", name, err, w.took())
		}
	}
}

// The gap between two calls holds for these too.
func TestFetchKeepsTheGap(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/show/1" {
			write(writer, `<a class=first href="/file">1</a>`)
			return
		}
		write(writer, torrent)
	})
	const gap = 50 * time.Millisecond
	client := newClient(t, w, withDownload(twoLinks), func(config *Config) { config.CallGap = gap })
	began := time.Now()
	if _, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/show/1")); err != nil || time.Since(began) < gap {
		t.Errorf("%v after %s", err, time.Since(began))
	}
}
