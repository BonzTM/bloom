package bydefinition

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/testutil"
)

const (
	siteKey = "s3cret-key-of-the-site"
	torrent = "d8:announce3:url4:infod4:name1:aee"
)

var testNow = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

// world is a small internet: site.test in the network of the operator, and public hosts.
type world struct {
	server *httptest.Server

	mu    sync.Mutex
	calls []string // the host, the address, and the key of each call
}

func newWorld(t *testing.T, answer http.HandlerFunc) *world {
	t.Helper()
	w := &world{}
	w.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		w.calls = append(w.calls, strings.TrimSpace(r.Method+" "+r.Host+r.URL.RequestURI()+" "+r.Header.Get("Authorization")))
		w.mu.Unlock()
		answer(writer, r)
	}))
	t.Cleanup(w.server.Close)
	return w
}

func (w *world) took() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	calls := w.calls
	w.calls = nil
	return calls
}

func (*world) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	addresses := map[string]string{"site.test": "10.0.0.5", "api.test": "203.0.113.5", "files.test": "203.0.113.6"}
	address, ok := addresses[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return []netip.Addr{netip.MustParseAddr(address)}, nil
}

func (w *world) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "tcp", w.server.Listener.Addr().String())
}

// source is a tracker with an API. Tests change a part of it.
const source = `id: site
name: Site
type: private
encoding: UTF-8
links: [http://site.test/]
settings:
  - {name: apikey, type: text, label: Key}
caps:
  categorymappings:
    - {id: 1, cat: Movies}
  modes:
    search: [q]
login:
  path: api
  method: get
  error:
    - selector: a[href*="/login"]
    - selector: ":root:contains(\"Invalid key\")"
search:
  paths:
    - path: api/search
      response: {type: json}
  headers:
    Authorization: ["Bearer {{ .Config.apikey }}"]
    Accept: [application/json]
  inputs: {q: "{{ .Keywords }}"}
  rows: {selector: data}
  fields:
    title: {selector: name}
    details: {selector: page}
    download: {selector: file, optional: true}
    infohash: {selector: hash, optional: true}
    size: {selector: size, optional: true}
`

func newClient(t *testing.T, w *world, text string, change func(*Config)) *Client {
	t.Helper()
	d, err := definition.Read([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	config := Config{
		CallGap: core.IndexerCallGap,
		Site:    definition.Site{Definition: d, Address: "http://site.test", Settings: map[string]string{"apikey": siteKey}},
		Reader:  definition.NewReader(slog.New(slog.DiscardHandler)), Clock: testutil.NewFakeClock(testNow), Resolver: w, Dialer: w,
	}
	if change != nil {
		change(&config)
	}
	client, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func text(query string) core.IndexerQuery {
	return core.IndexerQuery{Mode: core.IndexerSearchText, Text: query}
}

func write(w http.ResponseWriter, body string) {
	if _, err := w.Write([]byte(body)); err != nil {
		return // The client has enough.
	}
}

// SD-3: a person searches and saves a file. The site wants its key in a header, each time.
func TestSD3SearchAndFetch(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+siteKey {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/dl/7" {
			if r.Header.Get("Accept") != "" {
				t.Error("the file is asked for as JSON")
			}
			write(writer, torrent)
			return
		}
		write(writer, `{"data":[{"name":"A Film","page":"/torrents/7","file":"dl/7","size":1024},{"name":"B","page":"","file":"http://files.test/b"},{"name":"Only a hash","hash":"`+strings.Repeat("ab", 20)+`"},{"name":"my `+siteKey+`","file":"x"},{"file":"without-a-title"}]}`)
	})
	client := newClient(t, w, source, nil)
	results, err := client.Search(t.Context(), text("a film"))
	if err != nil || len(results.Releases) != 2 {
		t.Fatalf("%+v, %v", results, err)
	}
	first, second := results.Releases[0], results.Releases[1]
	if first.Title != "A Film" || first.ID.Reveal() != "http://site.test/torrents/7" || first.Link.Reveal() != "http://site.test/dl/7" || first.Size != 1024 || second.ID.Reveal() != "http://files.test/b" {
		t.Errorf("%+v", results.Releases)
	}
	// A private tracker takes no part in a download by hash, and a page never shows the key.
	if results.Skipped[core.IndexerSkipLink] != 1 || results.Skipped[core.IndexerSkipSecret] != 1 || results.Skipped[core.IndexerSkipTitle] != 1 {
		t.Errorf("skipped %v", results.Skipped)
	}
	if file, err := client.Fetch(t.Context(), first.Link); err != nil || string(file.Data) != torrent {
		t.Errorf("file %q, %v", file.Data, err)
	}
	want := "GET site.test/api/search?q=a+film Bearer " + siteKey + "\nGET site.test/dl/7 Bearer " + siteKey
	if got := strings.Join(w.took(), "\n"); got != want {
		t.Errorf("calls\n%s\nwant\n%s", got, want)
	}
}

// The light check after a quiet time. Most definitions say how to ask whether the login is
// right, and that costs the site less than a search.
func TestLightRequestOfASite(t *testing.T) {
	t.Parallel()
	own := strings.Replace(source, "  path: api\n  method: get\n", "  path: api/me\n  method: get\n  inputs: {per_page: 1}\n  headers: {X-Own: [\"1\"]}\n", 1)
	before, _, _ := strings.Cut(source, "login:")
	_, after, _ := strings.Cut(source, "search:\n  paths:")
	none := before + "search:\n  paths:" + after
	for name, test := range map[string]struct {
		text   string
		answer http.HandlerFunc
		call   string
		want   core.IndexerErrorKind
	}{
		"the request for the login":          {own, status(http.StatusOK, `{"user":"me"}`), "GET site.test/api/me?per_page=1", ""},
		"a wrong key":                        {own, status(http.StatusOK, `{"error":"Invalid key"}`), "GET site.test/api/me?per_page=1", core.IndexerUnauthorized},
		"a wrong key with its status":        {own, status(http.StatusUnauthorized, ""), "GET site.test/api/me?per_page=1", core.IndexerUnauthorized},
		"a site that is away":                {own, status(http.StatusBadGateway, ""), "GET site.test/api/me?per_page=1", core.IndexerUnavailable},
		"a site without a login":             {none, status(http.StatusOK, `{"data":[]}`), "GET site.test/api/search ", ""},
		"a site without a login, and a page": {none, status(http.StatusOK, "<html>We moved</html>"), "GET site.test/api/search ", core.IndexerMalformed},
	} {
		w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/me" && r.Header.Get("X-Own") != "1" {
				t.Errorf("%s: the headers of the login are %v", name, r.Header)
			}
			test.answer(writer, r)
		})
		offered, err := newClient(t, w, test.text, nil).Capabilities(t.Context())
		failed, _ := errors.AsType[*core.IndexerError](err)
		if (err != nil) != (test.want != "") || failed != nil && failed.Kind != test.want {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
		if err == nil && (len(offered.Modes) != 1 || !slices.Equal(offered.Categories, []int{2000})) {
			t.Errorf("%s: the site offers %+v", name, offered)
		}
		calls := w.took()
		if len(calls) != 1 || !strings.HasPrefix(calls[0], test.call) || !strings.Contains(calls[0], siteKey) {
			t.Errorf("%s: %q, want one call %s with the key", name, calls, test.call)
		}
	}
}

// A public site can have only the hash, and then the magnet link is the file.
func TestHashOfAPublicSite(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("ab", 20)
	w := newWorld(t, func(writer http.ResponseWriter, _ *http.Request) {
		write(writer, `{"data":[{"name":"A Film","hash":"`+strings.ToUpper(hash)+`"},{"name":"B","file":"magnet:?xt=urn:btih:`+hash+`&dn=B"},{"name":"C","file":"magnet:?x=1"}]}`)
	})
	client := newClient(t, w, strings.Replace(source, "type: private", "type: public", 1), nil)
	results, err := client.Search(t.Context(), text("a"))
	if err != nil || len(results.Releases) != 2 || results.Releases[0].Link.Reveal() != "magnet:?xt=urn:btih:"+hash+"&dn=A+Film" || results.Skipped[core.IndexerSkipLink] != 1 {
		t.Fatalf("%+v, %v", results, err)
	}
	if file, err := client.Fetch(t.Context(), results.Releases[1].Link); err != nil || file.Magnet != results.Releases[1].Link {
		t.Errorf("%+v, %v", file, err)
	}
}

// SD-5: a definition names another host in a path, in a link, and through a redirect.
// Bloom calls it only when the operator allows it, and never with the key.
func TestSD5OtherHosts(t *testing.T) {
	t.Parallel()
	encoded := strings.ReplaceAll(siteKey, "-", "%2D")
	for name, test := range map[string]struct {
		path, host string
		link       string
		answer     http.HandlerFunc
	}{
		"a path":              {path: "http://api.test/search", host: "api.test"},
		"a path with the key": {path: "http://api.test/search?k={{ .Config.apikey }}&a=1", host: "api.test"},
		"a redirect of the search": {path: "api/search", host: "api.test", answer: func(writer http.ResponseWriter, r *http.Request) {
			http.Redirect(writer, r, "http://api.test/search?k="+encoded, http.StatusFound)
		}},
		"a link":              {link: "http://files.test/f?k=" + siteKey, host: "files.test"},
		"a link with the key": {link: "http://files.test/f?k=" + encoded + "&a=1", host: "files.test"},
		"a redirect of a link": {link: "http://site.test/f", host: "files.test", answer: func(writer http.ResponseWriter, r *http.Request) {
			http.Redirect(writer, r, "http://files.test/f?k="+siteKey, http.StatusFound)
		}},
	} {
		for _, allowed := range []bool{false, true} {
			w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
				switch {
				case r.Host == "site.test":
					test.answer(writer, r)
				case test.link != "":
					write(writer, torrent)
				default:
					write(writer, `{"data":[]}`)
				}
			})
			path := test.path
			if path == "" {
				path = "api/search"
			}
			client := newClient(t, w, strings.Replace(source, "path: api/search", "path: '"+path+"'", 1), func(config *Config) {
				if allowed {
					config.Hosts = []string{test.host}
				}
			})
			var err error
			if test.link != "" {
				_, err = client.Fetch(t.Context(), core.NewSecretText(test.link))
			} else {
				_, err = client.Search(t.Context(), text("a"))
			}
			elsewhere := 0
			for _, call := range w.took() {
				if !strings.Contains(call, "site.test") {
					elsewhere++
					if strings.Contains(call, "Bearer") || strings.Contains(call, siteKey) || strings.Contains(call, encoded) {
						t.Errorf("%s: another host gets the key: %s", name, call)
					}
				}
			}
			failed, blocked := errors.AsType[*core.IndexerError](err)
			if allowed && (err != nil || elsewhere != 1) {
				t.Errorf("%s, allowed: %d calls, %v", name, elsewhere, err)
			}
			if !allowed && (elsewhere != 0 || !blocked || failed.Kind != core.IndexerBlocked || failed.Host != test.host || strings.Contains(err.Error(), siteKey)) {
				t.Errorf("%s, not allowed: %d calls, %v", name, elsewhere, err)
			}
		}
	}
}

// What a site answers when it does not work, and what the operator reads about it.
func TestFailuresOfASite(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		answer http.HandlerFunc
		want   core.IndexerErrorKind
		wait   time.Duration
	}{
		"a wrong key":                       {status(http.StatusUnauthorized, ""), core.IndexerUnauthorized, 0},
		"a wrong key with status 200":       {status(http.StatusOK, `{"error":"Invalid key"}`), core.IndexerUnauthorized, 0},
		"a wrong key beside an empty list":  {status(http.StatusOK, `{"data":[],"error":"Invalid key"}`), core.IndexerUnauthorized, 0},
		"a wrong key beside an empty row":   {status(http.StatusOK, `{"data":[{"name":""}],"error":"Invalid key"}`), core.IndexerUnauthorized, 0},
		"a wrong key with a strange status": {status(http.StatusBadRequest, `{"error":"Invalid key"}`), core.IndexerUnauthorized, 0},
		"the login page": {func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/login" {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			write(w, `<html><body><a href="/login">Sign in</a></body></html>`)
		}, core.IndexerUnauthorized, 0},
		"too many calls": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(http.StatusTooManyRequests)
		}, core.IndexerLimited, 10 * time.Minute},
		"out of order":      {status(http.StatusBadGateway, "<html>Bad gateway</html>"), core.IndexerUnavailable, 0},
		"another web page":  {status(http.StatusOK, "<html>We moved</html>"), core.IndexerMalformed, 0},
		"a changed answer":  {status(http.StatusOK, `{"results":[]}`), core.IndexerMalformed, 0},
		"no connection":     {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, core.IndexerUnavailable, 0},
		"an endless answer": {endless, core.IndexerTooLarge, 0},
	} {
		w := newWorld(t, test.answer)
		_, err := newClient(t, w, source, nil).Search(t.Context(), text("a"))
		failed, ok := errors.AsType[*core.IndexerError](err)
		if !ok || failed.Kind != test.want || failed.RetryAfter != test.wait || strings.Contains(fmt.Sprintf("%+v", failed), siteKey) {
			t.Errorf("%s: %v, want %s and a wait of %s", name, err, test.want, test.wait)
		}
	}
	// A site that takes the call and never answers, and a person who does not wait.
	w := newWorld(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := newClient(t, w, source, nil).Search(ctx, text("a"))
	if failed, ok := errors.AsType[*core.IndexerError](err); !ok || failed.Kind != core.IndexerTimeout {
		t.Errorf("no answer: %v", err)
	}
}

// While one site sends a large answer slowly, the large answer of another one waits at its
// site, for both ways to ask.
func TestLargeAnswersWaitForEachOther(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"get", "post"} {
		arrives, goOn := make(chan struct{}), make(chan struct{})
		w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			write(writer, `{"data":["`+strings.Repeat("x", 2<<20))
			if strings.Contains(r.URL.RawQuery, "slow") {
				if err := http.NewResponseController(writer).Flush(); err != nil {
					t.Error(err)
				}
				close(arrives)
				<-goOn
			}
			write(writer, `"]}`)
		})
		reader := definition.NewReaderWithin(time.Hour, slog.New(slog.DiscardHandler))
		share := func(config *Config) { config.Reader = reader }
		first := make(chan error, 1)
		go func() {
			_, err := newClient(t, w, source, share).Search(t.Context(), text("slow"))
			first <- err
		}()
		<-arrives
		second := newClient(t, w, strings.Replace(source, "response: {type: json}", "response: {type: json}\n      method: "+method, 1), share)
		// The first one takes the place when its first megabyte has arrived, a moment later.
		waits := false
		for try := 0; try < 20 && !waits; try++ {
			short, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			_, err := second.Search(short, text("other"))
			waits = err != nil
			cancel()
		}
		if !waits {
			t.Errorf("%s: two large answers are in memory", method)
		}
		close(goOn)
		if err := <-first; err != nil {
			t.Errorf("%s: the first one: %v", method, err)
		}
		if _, err := second.Search(t.Context(), text("other")); err != nil {
			t.Errorf("%s: after the first one: %v", method, err)
		}
	}
}

// A day of failures, with more searches than places for answers, leaves every place free.
func TestFailedSearchesGiveTheirRoomBack(t *testing.T) {
	t.Parallel()
	works := false
	w := newWorld(t, func(writer http.ResponseWriter, _ *http.Request) {
		if works {
			write(writer, `{"data":[]}`)
			return
		}
		writer.WriteHeader(http.StatusBadGateway)
		write(writer, strings.Repeat("x", 2<<20))
	})
	client := newClient(t, w, source, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	for range 25 {
		if _, err := client.Search(ctx, text("a")); err == nil || ctx.Err() != nil {
			t.Fatalf("a failed search: %v", err)
		}
	}
	works = true
	if _, err := client.Search(ctx, text("a")); err != nil {
		t.Errorf("after the failures: %v", err)
	}
}

func status(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		write(w, body)
	}
}

func endless(w http.ResponseWriter, _ *http.Request) {
	piece := []byte(strings.Repeat(" ", 1<<20))
	for {
		if _, err := w.Write(piece); err != nil {
			return
		}
	}
}

// A file that is not one, as the operator finds it after a limit of the site.
func TestFetchOfSomethingElse(t *testing.T) {
	t.Parallel()
	for body, reason := range map[string]string{"<html>Limit reached</html>": "web_page", torrent[:20]: "not_a_torrent"} {
		w := newWorld(t, status(http.StatusOK, body))
		_, err := newClient(t, w, source, nil).Fetch(t.Context(), core.NewSecretText("http://site.test/dl"))
		if failed, ok := errors.AsType[*core.IndexerError](err); !ok || failed.Kind != core.IndexerMalformed || failed.Reason != reason {
			t.Errorf("%.10s: %v, want %s", body, err, reason)
		}
	}
	for code, kind := range map[int]core.IndexerErrorKind{http.StatusForbidden: core.IndexerUnauthorized, http.StatusNotFound: core.IndexerGone} {
		w := newWorld(t, status(code, "no"))
		_, err := newClient(t, w, source, nil).Fetch(t.Context(), core.NewSecretText("http://site.test/dl"))
		if failed, ok := errors.AsType[*core.IndexerError](err); !ok || failed.Kind != kind {
			t.Errorf("a file with %d: %v, want %s", code, err, kind)
		}
	}
}

// The key is revoked between the search and the download, and the site says so in its own way.
func TestFetchWithARefusedKey(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]http.HandlerFunc{
		"a message":                       status(http.StatusOK, `{"error":"Invalid key"}`),
		"the login page":                  status(http.StatusOK, `<html><body><a href="/login">Sign in</a></body></html>`),
		"a message with a strange status": status(http.StatusBadRequest, `{"error":"Invalid key"}`),
	} {
		_, err := newClient(t, newWorld(t, answer), source, nil).Fetch(t.Context(), core.NewSecretText("http://site.test/dl"))
		if failed, ok := errors.AsType[*core.IndexerError](err); !ok || failed.Kind != core.IndexerUnauthorized || failed.Operation != "fetch" {
			t.Errorf("%s: %v, want unauthorized", name, err)
		}
	}
	// A file is a file, also when it has the words of a refusal in it.
	file := strings.Replace(torrent, "4:name1:a", "4:name11:Invalid key", 1)
	if got, err := newClient(t, newWorld(t, status(http.StatusOK, file)), source, nil).Fetch(t.Context(), core.NewSecretText("http://site.test/dl")); err != nil || string(got.Data) != file {
		t.Errorf("a torrent: %q, %v", got.Data, err)
	}
}

// A search of two pages keeps the gap between two calls, and the operator can turn the
// module off in between.
func TestSearchWithSeveralRequests(t *testing.T) {
	t.Parallel()
	two := strings.Replace(source, "    - path: api/search\n", "    - path: api/old\n      response: {type: json}\n    - path: api/search\n", 1)
	for name, off := range map[string]bool{"on": false, "off": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, status(http.StatusOK, `{"data":[{"name":"A","file":"x"}]}`))
			client := newClient(t, w, two, func(config *Config) {
				config.Admit = func(context.Context) error {
					if off {
						return core.ErrModuleOff
					}
					return nil
				}
			})
			started := time.Now()
			results, err := client.Search(t.Context(), text("a"))
			calls := len(w.took())
			if off && (!errors.Is(err, core.ErrModuleOff) || calls != 1) {
				t.Errorf("%d calls, %v", calls, err)
			}
			if !off && (err != nil || calls != 2 || len(results.Releases) != 2 || time.Since(started) < core.IndexerCallGap) {
				t.Errorf("%d calls and %d results after %s, %v", calls, len(results.Releases), time.Since(started), err)
			}
		})
	}
}

// patient gives a client so much time to read that only the other limits end its work, on any
// computer.
func patient(config *Config) {
	config.Reader = definition.NewReaderWithin(time.Hour, slog.New(slog.DiscardHandler))
}

// The site is fine, but its answer is more work than Bloom does for one. The operator must
// not look for a wrong address.
func TestReasonOfAnAnswerWithTooMuchWork(t *testing.T) {
	t.Parallel()
	shows := strings.Replace(source, "title: {selector: name}", "title: {selector: $.text}", 1)
	for name, test := range map[string]struct {
		change func(*Config)
		want   core.IndexerErrorKind
	}{
		"too much time": {slow, core.IndexerTimeout},
		"too much text": {patient, core.IndexerTooLarge},
	} {
		w := newWorld(t, status(http.StatusOK, `{"text":"`+strings.Repeat("a", 1<<20)+`","data":[`+strings.Repeat("{},", 20)+`{}]}`))
		_, err := newClient(t, w, shows, test.change).Search(t.Context(), text("a"))
		if failed, ok := errors.AsType[*core.IndexerError](err); !ok || failed.Kind != test.want {
			t.Errorf("%s: %v, want %s", name, err, test.want)
		}
	}
}

// slow gives a client no time to read a page.
func slow(config *Config) {
	config.Reader = definition.NewReaderWithin(time.Nanosecond, slog.New(slog.DiscardHandler))
}

// A page that takes too long is no wrong answer and no refused account, whatever Bloom looks
// for in it: a cookie that still works must not be reported as one that ended.
func TestReasonOfALoginPageThatTakesTooLong(t *testing.T) {
	t.Parallel()
	byKey := strings.Replace(pageSource, "search:\n  paths", "login: {method: get, path: me, error: [{selector: div.login}]}\nsearch:\n  paths", 1)
	for name, test := range map[string]struct{ source, page string }{
		"with a cookie": {cookieSource, `<a class=logout>Sign out</a>`},
		"with a key":    {byKey, `<p>Welcome</p>`},
	} {
		for want, change := range map[core.IndexerErrorKind]func(*Config){core.IndexerTimeout: slow, "": patient} {
			w := newWorld(t, status(http.StatusOK, test.page))
			_, err := newClient(t, w, test.source, func(config *Config) {
				config.Site.Settings = map[string]string{"cookie": siteCookie, "useragent": "A browser"}
				change(config)
			}).Capabilities(t.Context())
			if kindOf(err) != want || want == "" && err != nil || len(w.took()) != 1 {
				t.Errorf("%s: %v, want %q after one call: %q", name, err, want, w.took())
			}
		}
	}
}

// The list is empty at a glance, but the look for a refused login beside it goes through each
// group of three of 100 elements for each of 3000 others. No computer does that within the limit.
func TestReasonOfASlowLookBesideAnEmptyList(t *testing.T) {
	t.Parallel()
	source := strings.Replace(pageSource, "search:\n  paths", "login: {method: get, path: me, error: [{selector: b.never div div div p}]}\nsearch:\n  paths", 1)
	source = strings.Replace(source, "    - path: forum/list.php\n", "    - path: forum/list.php\n      response: {type: html, noResultsMessage: Nothing}\n", 1)
	w := newWorld(t, status(http.StatusOK, "Nothing"+strings.Repeat("<div>", 100)+strings.Repeat("<p></p>", 3000)))
	_, err := newClient(t, w, source, func(config *Config) {
		config.Reader = definition.NewReaderWithin(200*time.Millisecond, slog.New(slog.DiscardHandler))
	}).Search(t.Context(), text("a"))
	if kindOf(err) != core.IndexerTimeout {
		t.Errorf("%v, want a timeout", err)
	}
}

// One search brings at most 100 results and 10 MiB, also when it needs two requests.
func TestLimitsOfASearchWithSeveralRequests(t *testing.T) {
	t.Parallel()
	two := strings.Replace(source, "    - path: api/search\n", "    - path: api/old\n      response: {type: json}\n    - path: api/search\n", 1)
	page := func(results, size int) string {
		rows := strings.TrimSuffix(strings.Repeat(`{"name":"A","file":"x"},`, results), ",")
		return `{"data":[` + rows + `],"notes":"` + strings.Repeat("x", size) + `"}`
	}
	for name, test := range map[string]struct {
		answer         string
		calls, results int
		want           core.IndexerErrorKind
	}{
		"together within the limit": {page(99, 4<<20), 2, 100, ""},
		"together too large":        {page(1, 6<<20), 2, 0, core.IndexerTooLarge},
		"100 results at once":       {page(100, 0), 1, 100, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, status(http.StatusOK, test.answer))
			results, err := newClient(t, w, two, patient).Search(t.Context(), text("a"))
			failed, _ := errors.AsType[*core.IndexerError](err)
			if (err != nil) != (test.want != "") || failed != nil && failed.Kind != test.want {
				t.Errorf("%v, want %q", err, test.want)
			}
			if calls := len(w.took()); calls != test.calls || len(results.Releases) != test.results {
				t.Errorf("%d calls and %d results, want %d and %d", calls, len(results.Releases), test.calls, test.results)
			}
		})
	}
}

// A site can show its words for a wrong key somewhere beside real results.
func TestResultsAreKeptBesideAMessage(t *testing.T) {
	t.Parallel()
	w := newWorld(t, status(http.StatusOK, `{"data":[{"name":"A","file":"x"}],"error":"Invalid key"}`))
	if results, err := newClient(t, w, source, nil).Search(t.Context(), text("a")); err != nil || len(results.Releases) != 1 {
		t.Errorf("%+v, %v", results, err)
	}
}

func kindOf(err error) core.IndexerErrorKind {
	failed, _ := errors.AsType[*core.IndexerError](err)
	if failed == nil {
		return ""
	}
	return failed.Kind
}

// pageSource is a site with web pages in a folder, which everybody can read.
const pageSource = `id: pages
name: Pages
type: public
links: [http://site.test/]
caps:
  categorymappings:
    - {id: 1, cat: Movies}
  modes:
    search: [q]
search:
  paths:
    - path: forum/list.php
  inputs: {q: "{{ .Keywords }}"}
  error:
    - selector: div.error
  rows: {selector: "tr:has(a.get)"}
  fields:
    title: {selector: a.page}
    details: {selector: a.page, attribute: href}
    download: {selector: a.get, attribute: href}
`

// SD-3: a person searches a site with web pages and saves a file. A relative link starts at
// the page that has it, as in a browser.
func TestSD3SearchAndFetchOnWebPages(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/forum/list.php" {
			write(writer, torrent)
			return
		}
		writer.Header().Set("Content-Type", "text/html")
		write(writer, `<table>`+
			`<tr><td><a class=page href="show.php?id=1">One</a><td><a class=get href="get.php?id=1">get</a>`+
			`<tr><td><a class=page href="/show/2">Two</a><td><a class=get href="//files.test/2">get</a>`+
			`<tr><td><a class=page href="show.php?id=3">Three</a><td><a class=get href="javascript:get(3)">get</a></table>`)
	})
	client := newClient(t, w, pageSource, nil)
	results, err := client.Search(t.Context(), text("a film"))
	if err != nil || len(results.Releases) != 3 {
		t.Fatalf("%+v, %v", results, err)
	}
	for index, want := range []string{"http://site.test/forum/show.php?id=1 http://site.test/forum/get.php?id=1", "http://site.test/show/2 http://files.test/2"} {
		if got := results.Releases[index].ID.Reveal() + " " + results.Releases[index].Link.Reveal(); got != want {
			t.Errorf("the links are %s, want %s", got, want)
		}
	}
	file, err := client.Fetch(t.Context(), results.Releases[0].Link)
	if err != nil || string(file.Data) != torrent {
		t.Errorf("the file: %q, %v", file.Data, err)
	}
	if got, want := w.took(), []string{"GET site.test/forum/list.php?q=a+film", "GET site.test/forum/get.php?id=1"}; !slices.Equal(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
	for _, index := range []int{1, 2} { // SD-5: another host, and no address at all
		if _, err := client.Fetch(t.Context(), results.Releases[index].Link); kindOf(err) != core.IndexerBlocked {
			t.Errorf("link %d: %v", index, err)
		}
	}
	if calls := w.took(); len(calls) != 0 {
		t.Errorf("refused links made the calls %q", calls)
	}
}

// A site can send the search to another page. Its links start there, also at another host,
// which still needs the permission of the operator.
func TestLinksStartAtTheFinalPage(t *testing.T) {
	t.Parallel()
	for target, want := range map[string]string{
		"/browse/list.php?q=a":           "http://site.test/browse/get.php?id=1",
		"http://api.test/other/list.php": "http://api.test/other/get.php?id=1",
	} {
		w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/forum/list.php" {
				http.Redirect(writer, r, target, http.StatusFound)
				return
			}
			write(writer, `<table><tr><td><a class=page href="show.php">One</a><td><a class=get href="get.php?id=1">get</a></table>`)
		})
		client := newClient(t, w, pageSource, func(config *Config) { config.Hosts = []string{"api.test"} })
		results, err := client.Search(t.Context(), text("a"))
		if err != nil || len(results.Releases) != 1 || results.Releases[0].Link.Reveal() != want {
			t.Errorf("%s: %+v, %v, want %s", target, results, err, want)
		}
	}
}

// Some sites take the search as a form that is sent. The links of that page start there too.
func TestLinksOfASearchByPost(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			write(writer, `<table><tr><td><a class=page href="show.php">One</a><td><a class=get href="get.php?id=1">get</a></table>`)
			return
		}
		write(writer, torrent)
	})
	client := newClient(t, w, strings.Replace(pageSource, "path: forum/list.php\n", "path: forum/list.php\n      method: post\n", 1), func(config *Config) { config.CallGap = time.Nanosecond })
	results, err := client.Search(t.Context(), text("a"))
	if err != nil || len(results.Releases) != 1 || results.Releases[0].Link.Reveal() != "http://site.test/forum/get.php?id=1" {
		t.Fatalf("%+v, %v", results, err)
	}
	if _, err = client.Fetch(t.Context(), results.Releases[0].Link); err != nil {
		t.Error(err)
	}
	if calls, want := w.took(), []string{"POST site.test/forum/list.php", "GET site.test/forum/get.php?id=1"}; !slices.Equal(calls, want) {
		t.Errorf("calls = %q, want %q", calls, want)
	}
}

// The message of a wrong key wins over the text for an empty list, which can be in a script.
func TestRefusedLoginBesideTheTextForNothing(t *testing.T) {
	t.Parallel()
	source := strings.Replace(pageSource, "    - path: forum/list.php\n", "    - path: forum/list.php\n      response: {type: html, noResultsMessage: Nothing}\n", 1)
	source = strings.Replace(source, "search:\n  paths", "login: {method: get, path: me, error: [{selector: div.login}]}\nsearch:\n  paths", 1)
	for page, want := range map[string]core.IndexerErrorKind{
		`<script>"Nothing"</script><div class=login>Sign in</div>`:                         core.IndexerUnauthorized,
		`<script>"Nothing"</script><div class=error>x</div><div class=login>Sign in</div>`: core.IndexerUnauthorized,
		`<script>"Nothing"</script><div class=error>x</div>`:                               core.IndexerUnavailable,
		`<p>Nothing</p>`: "",
	} {
		_, err := newClient(t, newWorld(t, status(http.StatusOK, page)), source, nil).Search(t.Context(), text("a"))
		if kindOf(err) != want || want == "" && err != nil {
			t.Errorf("%s: %v, want %q", page, err, want)
		}
	}
}

// cookieSource is a site with web pages that knows an account by the cookie of its browser.
var cookieSource = strings.Replace(strings.Replace(pageSource, "type: public\n", "type: private\nsettings:\n  - {name: cookie, type: text, label: Cookie}\n  - {name: useragent, type: text, label: User-Agent}\n", 1),
	"search:\n  paths", "login: {method: cookie, inputs: {cookie: \"{{ .Config.cookie }}\"}, test: {path: index.php, selector: a.logout}}\nsearch:\n  headers: {User-Agent: [\"{{ .Config.useragent }}\"]}\n  paths", 1)

const siteCookie = "uid=7; pass=0123456789abcdef"

func cookieClient(t *testing.T, w *world) *Client {
	t.Helper()
	return newClient(t, w, cookieSource, func(config *Config) {
		config.Site.Settings = map[string]string{"cookie": siteCookie, "useragent": "A browser"}
		config.Hosts = []string{"files.test"}
	})
}

// The way back to the cookie of the operator is one more call, so it waits when the site asks for
// that. The changed cookie stays, because the site has judged nothing yet.
func TestLookThatIsAskedToWait(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Retry-After", "3600")
		writer.WriteHeader(http.StatusUnauthorized)
	})
	client := cookieClient(t, w)
	if err := client.UseSession([]byte(`[{"Name":"uid","Value":"a-changed-one","Path":"/"}]`)); err != nil {
		t.Fatal(err)
	}
	begun, err := client.LookAtLogin(t.Context())
	if calls := w.took(); begun || retryOf(err) != time.Hour || len(calls) != 1 {
		t.Errorf("begun %t, %v with a wait of %s after %q, want one call and the wait", begun, err, retryOf(err), calls)
	}
	if kept, _, err := client.Session(); err != nil || !strings.Contains(string(kept), "a-changed-one") {
		t.Errorf("the session is %q, %v", kept, err)
	}
}

// SD-3 and SD-5: the site gets the cookie with the look, the search, and the file. Another
// host never gets it, and a link with one of its values in it is not even kept as it is.
func TestSD3SearchWithACookie(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		own := r.Host == "site.test"
		if got := r.Header.Get("Cookie"); own && got != siteCookie || !own && got != "" {
			t.Errorf("%s got the cookie %q", r.Host, got)
		}
		if got := r.Header.Get("User-Agent"); own != (got == "A browser") {
			t.Errorf("%s got the name %q", r.Host, got)
		}
		switch r.URL.Path {
		case "/index.php":
			write(writer, `<a class=logout>Sign out</a>`)
		case "/forum/list.php":
			write(writer, `<table><tr><td><a class=page href="1">One</a><td><a class=get href="get.php?id=1">get</a>`+
				`<tr><td><a class=page href="2">Two</a><td><a class=get href="http://files.test/2">get</a>`+
				`<tr><td><a class=page href="3">Three</a><td><a class=get href="http://files.test/%30123456789abcdef/3">get</a>`+
				`<tr><td><a class=page href="4">0123456789abcdef</a><td><a class=get href="get.php?id=4">get</a></table>`)
		default:
			write(writer, torrent)
		}
	})
	client := cookieClient(t, w)
	if _, err := client.Capabilities(t.Context()); err != nil {
		t.Fatal(err)
	}
	results, err := client.Search(t.Context(), text("a"))
	if err != nil || len(results.Releases) != 3 || results.Skipped[core.IndexerSkipSecret] != 1 {
		t.Fatalf("%+v, %v", results, err)
	}
	for index, want := range []core.IndexerErrorKind{"", "", core.IndexerBlocked} {
		if _, err := client.Fetch(t.Context(), results.Releases[index].Link); kindOf(err) != want || want == "" && err != nil {
			t.Errorf("file %d: %v, want %q", index, err, want)
		}
	}
	if !client.HoldsSecret("x?p=0123456789abcdef") || client.HoldsSecret("x?uid=7") {
		t.Error("a value of the cookie is a secret when it is long")
	}
}

// A browser can have a long cookie, of up to the 8 KB that the form takes.
func TestLongCookieGoesToTheSite(t *testing.T) {
	t.Parallel()
	long := "session=" + strings.Repeat("a", 8<<10-len("session="))
	got := ""
	client := newClient(t, newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Cookie")
		write(writer, `<a class=logout>Sign out</a>`)
	}), cookieSource, func(config *Config) { config.Site.Settings = map[string]string{"cookie": long} })
	if _, err := client.LookAtLogin(t.Context()); err != nil || got != long {
		t.Errorf("the site got %d bytes, %v", len(got), err)
	}
}

// A site changes its cookie with each answer. The client goes on with the new one, hands it to
// the next client, and goes back to the one of the operator when the site has forgotten it.
func TestSiteThatChangesItsCookie(t *testing.T) {
	t.Parallel()
	visit, forgotten := 0, false
	var got []string
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		cookie := r.Header.Get("Cookie")
		got = append(got, r.URL.Path+" "+cookie)
		if forgotten && cookie != siteCookie {
			write(writer, `<form><input name=password></form>`)
			return
		}
		visit++
		writer.Header().Set("Set-Cookie", fmt.Sprintf("pass=visit-%d; Path=/", visit))
		write(writer, `<a class=logout>Sign out</a><table><tr><td><a class=page href="1">One</a><td><a class=get href="2">get</a></table>`)
	})
	first := cookieClient(t, w)
	if text, changed, err := first.Session(); text != nil || changed || err != nil {
		t.Errorf("before the first call: %s, %t, %v", text, changed, err)
	}
	if _, err := first.Search(t.Context(), text("a")); err != nil {
		t.Fatal(err)
	}
	session, changed, err := first.Session()
	if err != nil || !changed || !first.HoldsSecret("0123456789abcdef") {
		t.Fatalf("after it: %s, %t, %v", session, changed, err)
	}
	second := cookieClient(t, w)
	if err = second.UseSession(session); err != nil {
		t.Fatal(err)
	}
	if begun, lookErr := second.LookAtLogin(t.Context()); lookErr != nil || begun {
		t.Errorf("the next client: %t, %v", begun, lookErr)
	}
	forgotten = true
	if begun, lookErr := second.LookAtLogin(t.Context()); lookErr != nil || !begun {
		t.Errorf("with the cookie of the operator: %t, %v", begun, lookErr)
	}
	want := []string{"/forum/list.php " + siteCookie, "/index.php uid=7; pass=visit-1", "/index.php uid=7; pass=visit-2", "/index.php " + siteCookie}
	if !slices.Equal(got, want) {
		t.Errorf("the site got %q, want %q", got, want)
	}
	if err = second.UseSession([]byte("no JSON with a secret")); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("a broken session: %v", err)
	}
}

// Many sites give each guest a cookie. So a refusal changes the cookies too, and must not
// begin the look again and again: there is one way back, and only from a changed cookie.
func TestGuestCookieDoesNotRepeatTheLook(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		session string
		want    []string
	}{
		"with the cookie of the operator": {"", []string{siteCookie}},
		"with a changed one":              {`[{"name":"pass","value":"changed-12345","path":"/"}]`, []string{"pass=changed-12345", siteCookie}},
	} {
		var got []string
		w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			got = append(got, r.Header.Get("Cookie"))
			writer.Header().Set("Set-Cookie", fmt.Sprintf("guest=number-%d-12345", len(got)))
			write(writer, `<form><input name=password></form>`)
		})
		client := newClient(t, w, cookieSource, func(config *Config) {
			config.Site.Settings, config.CallGap = map[string]string{"cookie": siteCookie}, time.Nanosecond
		})
		if test.session != "" {
			if err := client.UseSession([]byte(test.session)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := client.LookAtLogin(t.Context()); kindOf(err) != core.IndexerNeedsCookie || !slices.Equal(got, test.want) {
			t.Errorf("%s: %v, and the site got %q, want %q", name, err, got, test.want)
		}
		// The cookie of a guest is no session to go on with.
		if text, _, err := client.Session(); text != nil || err != nil {
			t.Errorf("%s: the session is %s, %v", name, text, err)
		}
	}
}

// A check can look twice. The way back to the cookie of the operator is there once for all its
// calls, so a site that changes its cookie and never takes it gets no more than that.
func TestOneWayBackForAllLooks(t *testing.T) {
	t.Parallel()
	var got []string
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		cookie := r.Header.Get("Cookie")
		got = append(got, cookie)
		writer.Header().Set("Set-Cookie", "pass=changed-12345; Path=/")
		if cookie == siteCookie {
			write(writer, `<a class=logout>Sign out</a>`)
		}
	})
	client := newClient(t, w, cookieSource, func(config *Config) {
		config.Site.Settings, config.CallGap = map[string]string{"cookie": siteCookie}, time.Nanosecond
	})
	for look, want := range []core.IndexerErrorKind{"", "", core.IndexerNeedsCookie} {
		if _, err := client.LookAtLogin(t.Context()); kindOf(err) != want || want == "" && err != nil {
			t.Errorf("look %d: %v, want %q", look+1, err, want)
		}
	}
	if want := []string{siteCookie, "uid=7; pass=changed-12345", siteCookie, "uid=7; pass=changed-12345"}; !slices.Equal(got, want) {
		t.Errorf("the site got %q, want %q", got, want)
	}
	if client.BeginAgain() {
		t.Error("there is a second way back")
	}
}

// For the try of another definition, a client never gives the session up, whatever the site says.
func TestClientThatStaysInItsSession(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, _ *http.Request) { write(writer, "Welcome, guest") })
	client := cookieClient(t, w)
	if err := client.UseSession([]byte(`[{"Name":"pass","Value":"changed-12345","Path":"/"}]`)); err != nil {
		t.Fatal(err)
	}
	client.StayInSession()
	_, err := client.LookAtLogin(t.Context())
	text, changed, sessionErr := client.Session()
	if kindOf(err) != core.IndexerNeedsCookie || sessionErr != nil || changed || !strings.Contains(string(text), "changed-12345") || client.BeginAgain() || len(w.took()) != 1 {
		t.Errorf("%v, and the session is %q, changed %t", err, text, changed)
	}
}

// The site gives a cookie for an hour and renews it with each answer. Two processes use it every
// minute for three hours, each with what is stored. It never ends, and few calls store it.
func TestSessionThatTheSiteRenews(t *testing.T) {
	t.Parallel()
	refused := 0
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("pass"); err != nil {
			refused++
			return
		}
		http.SetCookie(writer, &http.Cookie{Name: "pass", Value: "changed-12345", Path: "/", MaxAge: 3600})
		write(writer, `<a class=logout>Sign out</a>`)
	})
	clock := testutil.NewFakeClock(testNow)
	process := func() *Client {
		return newClient(t, w, cookieSource, func(config *Config) {
			config.Clock, config.CallGap = clock, time.Nanosecond
			config.Site.Settings = map[string]string{"cookie": siteCookie, "useragent": "A browser"}
		})
	}
	processes := []*Client{process(), process()}
	var stored []byte
	writes := 0
	for minute := range 3 * 60 {
		client := processes[minute%2]
		if err := client.UseSession(stored); err != nil {
			t.Fatal(err)
		}
		if _, err := client.LookAtLogin(t.Context()); err != nil {
			t.Fatalf("after %d minutes: %v", minute, err)
		}
		text, changed, err := client.Session()
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			stored = text
			writes++
		}
		clock.Advance(time.Minute)
	}
	if refused != 0 || writes > 20 {
		t.Errorf("%d calls without the cookie, and it was stored %d times in 180 calls", refused, writes)
	}
}

// SD-4: what a site does with an old cookie. Each time, the operator has to enter a new one.
func TestSD4SiteWithAnOldCookie(t *testing.T) {
	t.Parallel()
	signIn := `<form action=login.php><input name=password></form>`
	for name, answer := range map[string]http.HandlerFunc{
		"it shows its login page": status(http.StatusOK, signIn),
		"it refuses":              status(http.StatusForbidden, "no"),
		"it leads to its login page": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/login.php" {
				write(w, signIn)
				return
			}
			http.Redirect(w, r, "/login.php", http.StatusFound)
		},
	} {
		client := cookieClient(t, newWorld(t, answer))
		if _, err := client.LookAtLogin(t.Context()); !client.LooksAtLogin() || kindOf(err) != core.IndexerNeedsCookie {
			t.Errorf("%s: the look: %v", name, err)
		}
		if _, err := client.Capabilities(t.Context()); kindOf(err) != core.IndexerNeedsCookie {
			t.Errorf("%s: the check: %v", name, err)
		}
	}
	if _, err := cookieClient(t, newWorld(t, status(http.StatusForbidden, "no"))).Search(t.Context(), text("a")); kindOf(err) != core.IndexerNeedsCookie {
		t.Errorf("a refused search: %v", err)
	}
	// An answer that is no good page says nothing about the cookie.
	for name, test := range map[string]struct {
		answer http.HandlerFunc
		want   core.IndexerErrorKind
	}{
		"the site is away":     {status(http.StatusServiceUnavailable, signIn), core.IndexerUnavailable},
		"too many calls":       {status(http.StatusTooManyRequests, signIn), core.IndexerLimited},
		"no such page":         {status(http.StatusNotFound, signIn), core.IndexerMalformed},
		"a page without end":   {status(http.StatusOK, strings.Repeat("<p>", 200_000)), core.IndexerMalformed},
		"a page that is large": {status(http.StatusOK, strings.Repeat("x", 11<<20)), core.IndexerTooLarge},
	} {
		if _, err := cookieClient(t, newWorld(t, test.answer)).LookAtLogin(t.Context()); kindOf(err) != test.want {
			t.Errorf("%s: %v, want %s", name, err, test.want)
		}
	}
	if newClient(t, newWorld(t, status(http.StatusOK, "")), pageSource, nil).LooksAtLogin() {
		t.Error("a site without a login has a look at it")
	}
}

// A page that says that the search failed is no empty list.
func TestPageThatReportsAFailure(t *testing.T) {
	t.Parallel()
	w := newWorld(t, status(http.StatusOK, `<div class=error>The database is down</div>`))
	if _, err := newClient(t, w, pageSource, nil).Search(t.Context(), text("a")); kindOf(err) != core.IndexerUnavailable {
		t.Errorf("%v", err)
	}
}

// The operator reads why a site is not supported yet.
func TestSitesThatAreNotSupportedYet(t *testing.T) {
	t.Parallel()
	for want, text := range map[string]string{
		"cannot show the picture": strings.Replace(source, "  method: get\n", "  method: form\n  captcha: {type: image, selector: img.code, input: code}\n", 1),
	} {
		d, err := definition.Read([]byte(text))
		if err != nil {
			t.Errorf("%s: %v", want, err)
			continue
		}
		_, err = New(Config{Site: definition.Site{Definition: d, Address: "http://site.test"}, Reader: definition.NewReader(slog.New(slog.DiscardHandler)), Clock: testutil.NewFakeClock(testNow), CallGap: core.IndexerCallGap})
		if !errors.Is(err, ErrNotSupported) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %s", err, want)
		}
	}
}
