package own

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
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
	siteKey = "a-key-of-the-site"
	torrent = "d4:infod4:name4:filee8:announce20:http://tracker.test/e"
)

var testNow = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

// world is the network: it notes each call.
type world struct {
	server *httptest.Server

	mu    sync.Mutex
	calls []string
}

func newWorld(t *testing.T, answer http.HandlerFunc) *world {
	t.Helper()
	w := &world{}
	w.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, r *http.Request) {
		login := r.Header.Get("Authorization") + r.Header.Get("ApiUser") + " " + r.Header.Get("ApiKey")
		w.mu.Lock()
		w.calls = append(w.calls, strings.TrimSpace(r.Method+" "+r.Host+r.URL.RequestURI()+" "+strings.TrimSpace(login)))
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
	addresses := map[string]string{"site.test": "10.0.0.5", "files.test": "203.0.113.6"}
	return []netip.Addr{netip.MustParseAddr(addresses[host])}, nil
}

func (w *world) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "tcp", w.server.Listener.Addr().String())
}

func newClient(t *testing.T, w *world, id string, hosts ...string) *Client {
	t.Helper()
	file, known := File(id)
	if !known {
		t.Fatalf("%s is no site", id)
	}
	about, _ := Describe(file.Content)
	values := map[string]string{}
	for _, setting := range about.Settings {
		values[setting.Name] = map[bool]string{true: siteKey, false: "somebody"}[setting.Secret()]
	}
	client, err := New(Config{
		Content: file.Content, Address: "http://site.test", Settings: values, CallGap: time.Millisecond, Hosts: hosts,
		Reader: definition.NewReaderWithin(time.Minute, slog.New(slog.DiscardHandler)), Clock: testutil.NewFakeClock(testNow), Resolver: w, Dialer: w,
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func write(w http.ResponseWriter, body string) {
	if _, err := w.Write([]byte(body)); err != nil {
		return // The client has enough.
	}
}

func says(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		write(w, body)
	}
}

func kindOf(err error) core.IndexerErrorKind {
	if failed, ok := errors.AsType[*core.IndexerError](err); ok {
		return failed.Kind
	}
	return ""
}

// known is what a site of the tests gets and answers. The data is made for Bloom.
type known struct {
	// login is what each call carries.
	login string
	// searches has the call for each query.
	searches map[string]struct {
		query core.IndexerQuery
		call  string
	}
	// answer has one good result, and bad is the same with one row that has no usable size.
	answer, empty string
	result        core.IndexerRelease
	// file is the call for it.
	file string
	// unknown are answers of another form.
	unknown []string
}

type search = struct {
	query core.IndexerQuery
	call  string
}

var knownSites = map[string]known{
	"filelist": {
		login: "Basic " + base64.StdEncoding.EncodeToString([]byte("somebody:"+siteKey)),
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, "/api.php?action=latest-torrents"},
			"a text":      {core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a film & more"}, "/api.php?action=search-torrents&query=a+film+%26+more&type=name"},
			"a movie": {
				core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "tt0123456", Categories: []int{2000}},
				"/api.php?action=search-torrents&category=1%2C2%2C3%2C4%2C6%2C19%2C20%2C25%2C26%2C28&query=tt0123456&type=imdb",
			},
			"an episode": {
				core.IndexerQuery{Mode: core.IndexerSearchSeries, IMDbID: "tt0123456", Season: new(3), Episode: "4"},
				"/api.php?action=search-torrents&episode=4&query=tt0123456&season=3&type=imdb",
			},
		},
		answer: `[{"id":7,"name":"Film.2027.1080p","size":1500,"seeders":5,"leechers":2,"upload_date":"2027-01-02 03:04:05","category":"Movies HD"}]`,
		empty:  `[]`,
		result: core.IndexerRelease{
			Title: "Film.2027.1080p", ID: core.NewSecretText("http://site.test/details.php?id=7"), Link: core.NewSecretText("http://site.test/download.php?id=7"),
			Size: 1500, PublishedAt: time.Date(2027, 1, 2, 1, 4, 5, 0, time.UTC), Categories: []int{2000}, Seeders: new(5), Peers: new(7),
		},
		file:    "/download.php?id=7&passkey=" + siteKey,
		unknown: []string{`{"error":"Something is wrong"}`, `{"data":[]}`, `null`, `[{"other":1}]`, `[1,2]`},
	},
	"passthepopcorn": {
		login: "somebody " + siteKey,
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, "/torrents.php?action=advanced&grouping=0&json=noredirect&order_by=time&order_way=desc&searchstr="},
			"a movie":     {core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "0123456"}, "/torrents.php?action=advanced&grouping=0&json=noredirect&order_by=time&order_way=desc&searchstr=tt0123456"},
		},
		answer: `{"TotalResults":"1","Movies":[{"GroupId":"3","Torrents":[{"Id":7,"ReleaseName":"Film.2027.1080p","Size":"1500","Seeders":"5","Leechers":"2","UploadTime":"2027-01-02 03:04:05"}]}]}`,
		empty:  `{"TotalResults":"0","Movies":[]}`,
		result: core.IndexerRelease{
			Title: "Film.2027.1080p", ID: core.NewSecretText("http://site.test/torrents.php?id=3&torrentid=7"), Link: core.NewSecretText("http://site.test/torrents.php?action=download&id=7"),
			Size: 1500, PublishedAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Categories: []int{2000}, Seeders: new(5), Peers: new(7),
		},
		file:    "/torrents.php?action=download&id=7",
		unknown: []string{`{"Movies":[]}`, `{"TotalResults":"3","Movies":[]}`, `{"TotalResults":"1","Movies":[{"GroupId":"3","Torrents":[{"Name":"x"}]}]}`, `[]`, `{"status":"error"}`},
	},
}

// SD-10: each site is searched in its own way, and its results and its file arrive.
func TestSD10SearchAndFetch(t *testing.T) {
	for _, id := range IDs() {
		site, tested := knownSites[id]
		if !tested {
			t.Errorf("%s has no test", id)
			continue
		}
		t.Run(id, func(t *testing.T) {
			answer := site.answer
			w := newWorld(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.RequestURI(), "download") {
					write(w, torrent)
					return
				}
				write(w, answer)
			})
			client := newClient(t, w, id)
			for name, one := range site.searches {
				results, err := client.Search(t.Context(), one.query)
				if err != nil || len(results.Releases) != 1 || !reflect.DeepEqual(results.Releases[0], site.result) {
					t.Errorf("%s: %+v, %v", name, results, err)
				}
				if calls := w.took(); !slices.Equal(calls, []string{"GET site.test" + one.call + " " + site.login}) {
					t.Errorf("%s: calls %q", name, calls)
				}
			}
			if strings.Contains(site.result.Link.Reveal()+site.result.ID.Reveal(), siteKey) {
				t.Error("a link of a result has the key in it")
			}
			file, err := client.Fetch(t.Context(), site.result.Link)
			if err != nil || string(file.Data) != torrent {
				t.Errorf("the file is %q, %v", file.Data, err)
			}
			if calls := w.took(); !slices.Equal(calls, []string{"GET site.test" + site.file + " " + site.login}) {
				t.Errorf("the file: calls %q", calls)
			}
			answer = site.empty
			if results, err := client.Search(t.Context(), core.IndexerQuery{Text: "nothing"}); err != nil || len(results.Releases) != 0 {
				t.Errorf("nothing found: %+v, %v", results, err)
			}
			if offered, err := client.Capabilities(t.Context()); err != nil || len(offered.Modes) == 0 {
				t.Errorf("the light call: %+v, %v", offered, err)
			}
		})
	}
}

// An answer that Bloom does not understand is never "nothing found". Nobody publishes what
// these sites say to a wrong key, so it can be that.
func TestUnknownAnswersAreNoEmptyList(t *testing.T) {
	for id, site := range knownSites {
		for _, answer := range append(site.unknown, `<html>Sign in</html>`, ``, `"text"`, `[{"id":`, strings.Repeat("[", 200)+strings.Repeat("]", 200)) {
			client := newClient(t, newWorld(t, says(http.StatusOK, answer)), id)
			if results, err := client.Search(t.Context(), core.IndexerQuery{}); kindOf(err) != core.IndexerUnknownAnswer {
				t.Errorf("%s: %.60q is %+v, %v", id, answer, results, err)
			}
		}
	}
}

func TestStatusOfAFailure(t *testing.T) {
	for id, kinds := range map[string]map[int]core.IndexerErrorKind{
		"filelist":       {401: core.IndexerUnauthorized, 403: core.IndexerUnauthorized, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"passthepopcorn": {401: core.IndexerUnauthorized, 403: core.IndexerLimitOrKey, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
	} {
		for status, want := range kinds {
			w := newWorld(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "90")
				w.WriteHeader(status)
				write(w, `{"message":"`+siteKey+` is wrong"}`)
			})
			client := newClient(t, w, id)
			_, searchErr := client.Search(t.Context(), core.IndexerQuery{})
			_, fetchErr := client.Fetch(t.Context(), knownSites[id].result.Link)
			for _, err := range []error{searchErr, fetchErr} {
				failed, _ := errors.AsType[*core.IndexerError](err)
				if failed == nil || failed.Kind != want || failed.RetryAfter != 90*time.Second || strings.Contains(fmt.Sprintf("%+v %v", failed, err), siteKey) {
					t.Errorf("%s with %d: %v, want %s", id, status, err, want)
				}
			}
		}
	}
}

// A file can come as a page that says no.
func TestFetchOfSomethingElse(t *testing.T) {
	for id, site := range knownSites {
		client := newClient(t, newWorld(t, says(http.StatusOK, `<html>Sign in</html>`)), id)
		if _, err := client.Fetch(t.Context(), site.result.Link); kindOf(err) != core.IndexerMalformed {
			t.Errorf("%s: %v", id, err)
		}
		client = newClient(t, newWorld(t, says(http.StatusNotFound, "")), id)
		if _, err := client.Fetch(t.Context(), site.result.Link); kindOf(err) != core.IndexerGone {
			t.Errorf("%s, a file that is gone: %v", id, err)
		}
	}
}

// SD-5: another host gets a call only when the operator allows it, and never the login.
func TestSD5RedirectToAnotherHost(t *testing.T) {
	for id, site := range knownSites {
		w := newWorld(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Host == "site.test" {
				w.Header().Set("Location", "http://files.test/f?user=somebody&p="+url.QueryEscape(r.URL.Query().Get("passkey")))
				w.WriteHeader(http.StatusFound)
				return
			}
			write(w, torrent)
		})
		if _, err := newClient(t, w, id).Fetch(t.Context(), site.result.Link); kindOf(err) != core.IndexerBlocked || len(w.took()) != 1 {
			t.Errorf("%s, a host that is not allowed: %v", id, err)
		}
		_, err := newClient(t, w, id, "files.test").Fetch(t.Context(), site.result.Link)
		if calls := w.took(); err != nil || len(calls) != 2 || strings.Contains(calls[1], siteKey) || strings.Contains(calls[1], "Basic") {
			t.Errorf("%s, an allowed host: %v, calls %q", id, err, calls)
		}
	}
}

// A few results that cannot be used cost the others nothing. One that shows the key is left out.
func TestResultsThatCannotBeUsed(t *testing.T) {
	const good = `{"id":1,"name":"Good"}`
	answer := `[` + strings.Join([]string{
		good, `{"id":2}`, `{"name":"No link"}`, `{"id":3,"name":"Size","size":"large"}`, `{"id":4,"name":"Minus","size":-1}`, `"text"`,
		`{"id":5,"name":"With ` + siteKey + `"}`, `{"id":6,"name":"Bad date","upload_date":"yesterday","seeders":null,"size":"12"}`,
	}, ",") + `]`
	results, err := newClient(t, newWorld(t, says(http.StatusOK, answer)), "filelist").Search(t.Context(), core.IndexerQuery{})
	want := map[core.IndexerSkip]int{core.IndexerSkipTitle: 1, core.IndexerSkipLink: 1, core.IndexerSkipSize: 2, core.IndexerSkipUnreadable: 1, core.IndexerSkipSecret: 1}
	if err != nil || len(results.Releases) != 2 || !reflect.DeepEqual(results.Skipped, want) {
		t.Fatalf("%+v, %v", results, err)
	}
	if late := results.Releases[1]; !late.PublishedAt.IsZero() || late.Seeders != nil || late.Size != 12 {
		t.Errorf("without a date: %+v", late)
	}
	many := `[` + strings.TrimSuffix(strings.Repeat(good+",", 150), ",") + `]`
	if results, err = newClient(t, newWorld(t, says(http.StatusOK, many)), "filelist").Search(t.Context(), core.IndexerQuery{}); err != nil || len(results.Releases) != maxResults {
		t.Errorf("%d results, %v", len(results.Releases), err)
	}
}

// A movie with nothing that can be used costs the other movies nothing.
func TestMoviesThatCannotBeUsed(t *testing.T) {
	const good = `{"GroupId":"3","Torrents":[{"Id":7,"ReleaseName":"Good"}]}`
	for bad, want := range map[string]core.IndexerSkip{
		`{"GroupId":"4","Torrents":[{"Id":8}]}`:                                         core.IndexerSkipTitle,
		`{"GroupId":"4","Torrents":["text"]}`:                                           core.IndexerSkipUnreadable,
		`{"GroupId":"4","Torrents":[{"ReleaseName":"No number"}]}`:                      core.IndexerSkipLink,
		`{"GroupId":"4","Torrents":[{"Id":8,"ReleaseName":"Large","Size":"a lot of"}]}`: core.IndexerSkipSize,
		`{"GroupId":"4"}`:                 core.IndexerSkipUnreadable,
		`{"GroupId":"4","Torrents":"no"}`: core.IndexerSkipUnreadable,
		`4`:                               core.IndexerSkipUnreadable,
	} {
		for _, movies := range []string{good + "," + bad, bad + "," + good} {
			answer := `{"TotalResults":"2","Movies":[` + movies + `]}`
			results, err := newClient(t, newWorld(t, says(http.StatusOK, answer)), "passthepopcorn").Search(t.Context(), core.IndexerQuery{})
			if err != nil || len(results.Releases) != 1 || results.Releases[0].Title != "Good" || !reflect.DeepEqual(results.Skipped, map[core.IndexerSkip]int{want: 1}) {
				t.Errorf("%s: %+v, %v", movies, results, err)
			}
		}
	}
}

// Nothing was found only when the site says so.
func TestAnswersWithoutAUsefulResult(t *testing.T) {
	for answer, want := range map[string]struct {
		id   string
		kind core.IndexerErrorKind
	}{
		`[{"id":1,"name":"Size","size":"large"}]`:                                    {"filelist", core.IndexerUnknownAnswer},
		`[{"name":"No number"}]`:                                                     {"filelist", core.IndexerUnknownAnswer},
		`[{"id":1},{"name":"No number"},3]`:                                          {"filelist", core.IndexerUnknownAnswer},
		`{"TotalResults":"1","Movies":[{"Torrents":[{"ReleaseName":"No number"}]}]}`: {"passthepopcorn", core.IndexerUnknownAnswer},
		`{"TotalResults":"1","Movies":[{"GroupId":"3","Torrents":[]}]}`:              {"passthepopcorn", core.IndexerUnknownAnswer},
		`{"TotalResults":"","Movies":[{"GroupId":"3"}]}`:                             {"passthepopcorn", core.IndexerUnknownAnswer},
		`{"TotalResults":null,"Movies":[]}`:                                          {"passthepopcorn", core.IndexerUnknownAnswer},
		`{"TotalResults":"","Movies":[]}`:                                            {"passthepopcorn", ""},
		`{"TotalResults":0}`:                                                         {"passthepopcorn", ""},
	} {
		results, err := newClient(t, newWorld(t, says(http.StatusOK, answer)), want.id).Search(t.Context(), core.IndexerQuery{})
		if kindOf(err) != want.kind || want.kind == "" && err != nil || len(results.Releases) != 0 {
			t.Errorf("%s: %+v, %v, want %q", answer, results, err, want.kind)
		}
	}
}

// SD-6: an answer with too many parts, or a very large one, ends this search and no more.
func TestSD6HostileAnswers(t *testing.T) {
	parts := `[` + strings.Repeat(`{},`, 200_000) + `{}]`
	if _, err := newClient(t, newWorld(t, says(http.StatusOK, parts)), "filelist").Search(t.Context(), core.IndexerQuery{}); kindOf(err) != core.IndexerUnknownAnswer {
		t.Errorf("many parts: %v", err)
	}
	large := `["` + strings.Repeat("a", maxSearchBytes) + `"]`
	if _, err := newClient(t, newWorld(t, says(http.StatusOK, large)), "filelist").Search(t.Context(), core.IndexerQuery{}); kindOf(err) != core.IndexerTooLarge {
		t.Errorf("a large one: %v", err)
	}
}

func TestNewChecksItsConfiguration(t *testing.T) {
	reader, clock := definition.NewReader(slog.New(slog.DiscardHandler)), testutil.NewFakeClock(testNow)
	file, _ := File("filelist")
	for name, config := range map[string]Config{
		"an unknown site":  {Content: []byte("bloom-own-site: nobody 1"), Address: "https://site.test", CallGap: time.Second, Reader: reader, Clock: clock},
		"no gap":           {Content: file.Content, Address: "https://site.test", Reader: reader, Clock: clock},
		"no address":       {Content: file.Content, CallGap: time.Second, Reader: reader, Clock: clock},
		"its own computer": {Content: file.Content, Address: "http://127.0.0.1", CallGap: time.Second, Reader: reader, Clock: clock},
	} {
		if _, err := New(config); err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
}
