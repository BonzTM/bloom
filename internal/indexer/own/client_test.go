package own

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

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
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		login := r.Header.Get("Authorization") + r.Header.Get("ApiUser") + " " + r.Header.Get("ApiKey")
		if key := r.Header.Get("X-Api-Key"); key != "" {
			login = "key " + key
		}
		if cookie := r.Header.Get("Cookie"); cookie != "" {
			login = cookie + " " + r.Header.Get("User-Agent")
		}
		w.mu.Lock()
		w.calls = append(w.calls, strings.TrimSpace(r.Method+" "+r.Host+r.URL.RequestURI()+" "+strings.TrimSpace(login)+string(body)))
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
	if client.SignsIn() { // As after a sign-in.
		text := []byte(`[{"name":"session","value":"` + siteKey + `","path":"/"}]`)
		if client.cookies == nil {
			text = []byte(siteKey)
		}
		if err := client.UseSession(text); err != nil {
			t.Fatal(err)
		}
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

// afterTicket answers a call for a ticket well, and each other one with answer.
func afterTicket(ticket string, answer http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("request") == "quick_user" {
			write(w, ticket)
			return
		}
		answer(w, r)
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
	// login is what each GET carries in its headers, and post is the address of a POST.
	login, post string
	// searches has the calls for each query: an address for a GET, and a body for a POST.
	searches map[string]search
	// answer has one good result, and bad is the same with one row that has no usable size.
	answer, empty string
	result        core.IndexerRelease
	// file is the call for it. Some sites have a call before it, with a ticket in its answer.
	file       string
	fileBefore []string
	// isBareFile says that the call for it has no login.
	isBareFile bool
	ticket     string
	// unknown are answers of another form.
	unknown []string
	// strange is what an answer means that nobody can get, and stranger what the page for the
	// login means. Without it, each of them is unknown too.
	strange, stranger core.IndexerErrorKind
}

type search struct {
	query core.IndexerQuery
	calls []string
}

// callsOf writes the calls as world notes them.
func (k known) callsOf(calls ...string) []string {
	all := make([]string, 0, len(calls))
	for _, call := range calls {
		if strings.HasPrefix(call, "{") {
			call = "POST site.test" + k.post + " " + call
		} else {
			call = "GET site.test" + call + " " + k.login
		}
		all = append(all, strings.TrimSpace(call))
	}
	return all
}

func (k known) callsOfFile() []string {
	if k.isBareFile {
		k.login = ""
	}
	return k.callsOf(append(slices.Clone(k.fileBefore), k.file)...)
}

var knownSites = map[string]known{
	"iptorrents":      ipTorrentsOfTests,
	"animez":          avistaZOfTests("The title", 5070, "limit=50&search=a+name"),
	"avistaz":         avistaZOfTests("The.file", 5000, "in=1&limit=50&search=a+name&type=0"),
	"cinemaz":         avistaZOfTests("The.file", 5000, "in=1&limit=50&search=a+name&type=0"),
	"exoticaz":        avistaZOfTests("The.file", 6000, "in=1&limit=50&search=a+name&type=0"),
	"privatehd":       avistaZOfTests("The.file", 5000, "in=1&limit=50&search=a+name&type=0"),
	"alpharatio":      byAccount("session="+siteKey, 5000, core.IndexerSignedOut),
	"brokenstones":    byAccount("session="+siteKey, 4000, core.IndexerSignedOut),
	"dicmusic":        byAccount(siteKey, 3000, core.IndexerNeedsCookie),
	"greatposterwall": byAccount(siteKey, 2000, core.IndexerNeedsCookie),
	"broadcasthenet": {
		post: "/",
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{btnCall(`{}`)}},
			"a text":      {core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a  show"}, []string{btnCall(`{"search":"a%show"}`)}},
			"a season": {
				core.IndexerQuery{Mode: core.IndexerSearchSeries, TVDBID: "81189", Season: new(3)},
				[]string{btnCall(`{"tvdb":"81189","category":"Season","name":"Season 3%"}`), btnCall(`{"tvdb":"81189","category":"Episode","name":"S03E%"}`)},
			},
			"an episode": {
				core.IndexerQuery{Mode: core.IndexerSearchSeries, IMDbID: "0123456", Season: new(3), Episode: "4"},
				[]string{btnCall(`{"imdb":"tt0123456","category":"Episode","name":"S03E%04%"}`)},
			},
		},
		answer: `{"id":"1","result":{"results":"1","torrents":{"7":{"TorrentID":"7","GroupID":"3","ReleaseName":"Film.2027.1080p","Size":"1500","Seeders":"5","Leechers":"2","Time":"1798859045","DownloadURL":"http://site.test/torrents.php?action=download&id=7&torrent_pass=x"}}}}`,
		empty:  `{"id":"1","result":{"results":"0","torrents":[]}}`,
		result: core.IndexerRelease{
			Title: "Film.2027.1080p", ID: core.NewSecretText("https://broadcasthe.net/torrents.php?id=3&torrentid=7"), Link: core.NewSecretText("http://site.test/torrents.php?action=download&id=7&torrent_pass=x"),
			Size: 1500, PublishedAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Categories: []int{5000}, Seeders: new(5), Peers: new(7),
		},
		file: "/torrents.php?action=download&id=7&torrent_pass=x",
		unknown: []string{
			`{"id":"1","error":{"code":-32000,"message":"x"}}`, `{"id":"1","result":{}}`, `{"id":"1","result":null}`, `{"id":"1","result":{"results":"4","torrents":[]}}`, `[]`, `Call Limit Exceeded`,
		},
	},
	"orpheus": {
		login: `token ` + siteKey,
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{"/ajax.php?action=browse&order_by=time&order_way=desc"}},
			"a text":      {core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a band", Categories: []int{3000}}, []string{"/ajax.php?action=browse&filter_cat%5B1%5D=1&filter_cat%5B4%5D=1&order_by=time&order_way=desc&searchstr=a+band"}},
		},
		answer: `{"status":"success","response":{"currentPage":1,"results":[{"groupId":3,"groupName":"Songs &amp; more","artist":"Band","groupYear":2009,"releaseType":"Album","torrents":[{"torrentId":7,"remasterTitle":"Again","remasterYear":2010,"media":"CD","format":"FLAC","encoding":"Lossless","hasLog":true,"logScore":100,"hasCue":true,"time":"2027-01-02 03:04:05","size":1500,"seeders":5,"leechers":2}]}]}}`,
		empty:  `{"status":"success","response":{"results":[]}}`,
		result: core.IndexerRelease{
			Title: "Band - Songs & more (2009) [Album] [Again 2010] [FLAC Lossless / CD / Log (100%) / Cue]", ID: core.NewSecretText("http://site.test/torrents.php?id=3&torrentid=7"), Link: core.NewSecretText("http://site.test/ajax.php?action=download&id=7"),
			Size: 1500, PublishedAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Categories: []int{3000}, Seeders: new(5), Peers: new(7),
		},
		file:    "/ajax.php?action=download&id=7",
		unknown: []string{`{"status":"success","response":{}}`, `{"status":"success","response":[]}`, `{"response":{"results":[]}}`, `{"status":"success","response":{"results":[{"x":1},4]}}`, `[]`},
	},
	"desigaane": {
		login: `` + siteKey,
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{"/ajax.php?action=browse&order_by=time&order_way=desc"}},
			"a text":      {core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a band", Categories: []int{3000}}, []string{"/ajax.php?action=browse&filter_cat%5B1%5D=1&order_by=time&order_way=desc&searchstr=a+band"}},
		},
		answer: `{"status":"success","response":{"currentPage":1,"results":[{"groupId":3,"groupName":"Songs &amp; more","artist":"Band","groupYear":2009,"releaseType":"Album","torrents":[{"torrentId":7,"remasterTitle":"Again","remasterYear":2010,"media":"CD","format":"FLAC","encoding":"Lossless","hasLog":true,"logScore":100,"hasCue":true,"time":"2027-01-02 03:04:05","size":1500,"seeders":5,"leechers":2}]}]}}`,
		empty:  `{"status":"success","response":{"results":[]}}`,
		result: core.IndexerRelease{
			Title: "Band - Songs & more (2009) [Album] [Again 2010] [FLAC Lossless / CD / Log (100%) / Cue]", ID: core.NewSecretText("http://site.test/torrents.php?id=3&torrentid=7"), Link: core.NewSecretText("http://site.test/ajax.php?action=download&id=7"),
			Size: 1500, PublishedAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Categories: []int{3000}, Seeders: new(5), Peers: new(7),
		},
		file:    "/ajax.php?action=download&id=7",
		unknown: []string{`{"status":"success","response":{}}`, `{"status":"success","response":[]}`, `{"response":{"results":[]}}`, `{"status":"success","response":{"results":[{"x":1},4]}}`, `[]`},
	},
	"redacted": {
		login: `` + siteKey,
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{"/ajax.php?action=browse&order_by=time&order_way=desc"}},
			"a text":      {core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a band", Categories: []int{3000}}, []string{"/ajax.php?action=browse&filter_cat%5B1%5D=1&filter_cat%5B4%5D=1&order_by=time&order_way=desc&searchstr=a+band"}},
		},
		answer: `{"status":"success","response":{"currentPage":1,"results":[{"groupId":3,"groupName":"Songs &amp; more","artist":"Band","groupYear":2009,"releaseType":"Album","torrents":[{"torrentId":7,"remasterTitle":"Again","remasterYear":2010,"media":"CD","format":"FLAC","encoding":"Lossless","hasLog":true,"logScore":100,"hasCue":true,"time":"2027-01-02 03:04:05","size":1500,"seeders":5,"leechers":2}]}]}}`,
		empty:  `{"status":"success","response":{"results":[]}}`,
		result: core.IndexerRelease{
			Title: "Band - Songs & more (2009) [Album] [Again 2010] [FLAC Lossless / CD / Log (100%) / Cue]", ID: core.NewSecretText("http://site.test/torrents.php?id=3&torrentid=7"), Link: core.NewSecretText("http://site.test/ajax.php?action=download&id=7"),
			Size: 1500, PublishedAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Categories: []int{3000}, Seeders: new(5), Peers: new(7),
		},
		file:    "/ajax.php?action=download&id=7",
		unknown: []string{`{"status":"success","response":{}}`, `{"status":"success","response":[]}`, `{"response":{"results":[]}}`, `{"status":"success","response":{"results":[{"x":1},4]}}`, `[]`},
	},
	"gazellegames": {
		login: "key " + siteKey,
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{"/api.php?empty_groups=filled&order_by=time&order_way=desc&request=search&search_type=torrents"}},
			"a text":      {core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a game"}, []string{"/api.php?empty_groups=filled&order_by=time&order_way=desc&request=search&search_type=torrents&searchstr=a+game"}},
		},
		answer: `{"status":"success","response":{"3":{"Year":2020,"Artists":[{"Id":"1","Name":"Windows"}],"Torrents":{"7":{"CategoryId":1,"ReleaseTitle":"Game &amp; more","TorrentType":"Torrent","Format":"ISO","Language":"English","Time":"2027-01-02 03:04:05","Size":"1500","Seeders":5,"Leechers":2}}}}}`,
		empty:  `{"status":"success","response":[]}`,
		ticket: `{"status":"success","response":{"username":"somebody","passkey":"a-passkey-of-the-site"}}`,
		result: core.IndexerRelease{
			Title: "Game & more (2020) [ISO / Windows / English]", ID: core.NewSecretText("http://site.test/torrents.php?id=3&torrentid=7"), Link: core.NewSecretText("http://site.test/torrents.php?action=download&id=7"),
			Size: 1500, PublishedAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Categories: []int{1000, 4000}, Seeders: new(5), Peers: new(7),
		},
		file:       "/torrents.php?action=download&id=7&authkey=bloom&torrent_pass=a-passkey-of-the-site",
		fileBefore: []string{"/api.php?request=quick_user"},
		unknown:    []string{`{"status":"success"}`, `{"status":"success","response":{}}`, `{"status":"success","response":{"3":{"Torrents":{"7":{"x":1}}}}}`, `{"response":[]}`, `[]`},
	},
	"hdbits": {
		post: "/api/torrents",
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{hdbCall(``, ``)}},
			"a text":      {core.IndexerQuery{Mode: core.IndexerSearchSeries, Text: "It's a show!", Season: new(3)}, []string{hdbCall(``, `"search":"It s a show S03",`)}},
			"a movie":     {core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "tt0123456", Categories: []int{2000}}, []string{hdbCall(`"category":[1],"imdb":{"id":123456},`, ``)}},
			"an episode":  {core.IndexerQuery{Mode: core.IndexerSearchSeries, TVDBID: "81189", Season: new(3), Episode: "4"}, []string{hdbCall(``, `"tvdb":{"episode":"4","id":81189,"season":3},`)}},
		},
		answer: `{"status":0,"data":[{"id":"7","name":"A film","filename":"Film.2027.1080p.torrent","size":1500,"seeders":5,"leechers":2,"utadded":1798859045,"type_category":1,"type_medium":3}]}`,
		empty:  `{"status":0,"data":[]}`,
		result: core.IndexerRelease{
			Title: "Film.2027.1080p", ID: core.NewSecretText("http://site.test/details.php?id=7"), Link: core.NewSecretText("http://site.test/download.php?id=7"),
			Size: 1500, PublishedAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Categories: []int{2000}, Seeders: new(5), Peers: new(7),
		},
		file:    "/download.php?id=7&passkey=" + siteKey,
		unknown: []string{`{"status":0}`, `{"status":1,"message":"x"}`, `{"data":[]}`, `{"status":0,"data":{"a":1}}`, `{"status":0,"data":[{"x":1}]}`},
	},
	"filelist": {
		login: "Basic " + base64.StdEncoding.EncodeToString([]byte("somebody:"+siteKey)),
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{"/api.php?action=latest-torrents"}},
			"a text":      {core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a film & more"}, []string{"/api.php?action=search-torrents&query=a+film+%26+more&type=name"}},
			"a movie": {
				core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "tt0123456", Categories: []int{2000}},
				[]string{"/api.php?action=search-torrents&category=1%2C2%2C3%2C4%2C6%2C19%2C20%2C25%2C26%2C28&query=tt0123456&type=imdb"},
			},
			"an episode": {
				core.IndexerQuery{Mode: core.IndexerSearchSeries, IMDbID: "tt0123456", Season: new(3), Episode: "4"},
				[]string{"/api.php?action=search-torrents&episode=4&query=tt0123456&season=3&type=imdb"},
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
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{"/torrents.php?action=advanced&grouping=0&json=noredirect&order_by=time&order_way=desc&searchstr="}},
			"a movie":     {core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "0123456"}, []string{"/torrents.php?action=advanced&grouping=0&json=noredirect&order_by=time&order_way=desc&searchstr=tt0123456"}},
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

func btnCall(wanted string) string {
	return `{"id":"1","jsonrpc":"2.0","method":"getTorrents","params":["` + siteKey + `",` + wanted + `,100,0]}`
}

// hdbCall has the parts in the order of their names.
func hdbCall(first, last string) string {
	last, _ = strings.CutSuffix(`"passkey":"`+siteKey+`",`+last+`"username":"somebody"`, ",")
	return `{` + first + `"limit":100,` + last + `}`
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
				switch address := r.URL.RequestURI(); {
				case strings.Contains(address, "download"):
					write(w, torrent)
				case strings.Contains(address, "quick_user"):
					write(w, site.ticket)
				default:
					write(w, answer)
				}
			})
			client := newClient(t, w, id)
			for name, one := range site.searches {
				results, err := client.Search(t.Context(), one.query)
				if err != nil || len(results.Releases) != len(one.calls) || !reflect.DeepEqual(results.Releases[0], site.result) {
					t.Errorf("%s: %+v, %v", name, results, err)
				}
				if calls := w.took(); !slices.Equal(calls, site.callsOf(one.calls...)) {
					t.Errorf("%s: calls %q, want %q", name, calls, site.callsOf(one.calls...))
				}
			}
			if strings.Contains(site.result.Link.Reveal()+site.result.ID.Reveal(), siteKey) {
				t.Error("a link of a result has the key in it")
			}
			file, err := client.Fetch(t.Context(), site.result.Link)
			if err != nil || string(file.Data) != torrent {
				t.Errorf("the file is %q, %v", file.Data, err)
			}
			if calls := w.took(); !slices.Equal(calls, site.callsOfFile()) {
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
		strange := []string{`<html>Sign in</html>`, loginForm, ``, `"text"`, `[{"id":`, strings.Repeat("[", 200) + strings.Repeat("]", 200)}
		for index, answer := range append(slices.Clone(site.unknown), strange...) {
			want := core.IndexerUnknownAnswer
			if index >= len(site.unknown) {
				want = cmp.Or(site.strange, want)
			}
			client := newClient(t, newWorld(t, says(http.StatusOK, answer)), id)
			if strings.Contains(answer, "password") {
				want = cmp.Or(site.stranger, want)
			}
			if results, err := client.Search(t.Context(), core.IndexerQuery{}); kindOf(err) != want {
				t.Errorf("%s: %.60q is %+v, %v", id, answer, results, err)
			}
		}
	}
}

func TestStatusOfAFailure(t *testing.T) {
	for id, kinds := range map[string]map[int]core.IndexerErrorKind{
		"broadcasthenet":  {401: core.IndexerUnauthorized, 403: core.IndexerUnauthorized, 429: core.IndexerLimited, 503: core.IndexerLimited},
		"orpheus":         {401: core.IndexerUnauthorized, 403: core.IndexerUnauthorized, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"desigaane":       {401: core.IndexerUnauthorized, 403: core.IndexerUnauthorized, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"redacted":        {401: core.IndexerUnauthorized, 403: core.IndexerUnauthorized, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"gazellegames":    {401: core.IndexerUnauthorized, 403: core.IndexerUnauthorized, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"hdbits":          {401: core.IndexerUnauthorized, 403: core.IndexerLimitOrKey, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"filelist":        {401: core.IndexerUnauthorized, 403: core.IndexerUnauthorized, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"alpharatio":      {401: core.IndexerSignedOut, 403: core.IndexerSignedOut, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"brokenstones":    {401: core.IndexerSignedOut, 403: core.IndexerSignedOut, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"dicmusic":        {401: core.IndexerNeedsCookie, 403: core.IndexerNeedsCookie, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"greatposterwall": {401: core.IndexerNeedsCookie, 403: core.IndexerNeedsCookie, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"animez":          {401: core.IndexerSignedOut, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"avistaz":         {429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"iptorrents":      {401: core.IndexerNeedsCookie, 403: core.IndexerNeedsCookie, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
		"passthepopcorn":  {401: core.IndexerUnauthorized, 403: core.IndexerLimitOrKey, 429: core.IndexerLimited, 503: core.IndexerUnavailable},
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

// Two sites say with a good status that they refuse the key, or that there were too many calls.
func TestRefusalInTheAnswer(t *testing.T) {
	for answer, want := range map[string]struct {
		id   string
		kind core.IndexerErrorKind
	}{
		`{"id":"1","result":null,"error":{"code":-32001,"message":"Invalid API Key"}}`:     {"broadcasthenet", core.IndexerUnauthorized},
		`{"id":"1","result":null,"error":{"code":-32002,"message":"Call Limit Exceeded"}}`: {"broadcasthenet", core.IndexerLimited},
		`{"status":5,"message":"` + siteKey + ` is wrong"}`:                                {"hdbits", core.IndexerUnauthorized},
		`{"status":"failure","error":"bad credentials"}`:                                   {"orpheus", core.IndexerUnauthorized},
		`{"status":"failure","error":"` + siteKey + ` is bad","response":[]}`:              {"redacted", core.IndexerRejected},
		`{"status":"failure","error":"no"}`:                                                {"gazellegames", core.IndexerRejected},
		`{"status":4,"message":"Login missing"}`:                                           {"hdbits", core.IndexerUnauthorized},
	} {
		_, err := newClient(t, newWorld(t, says(http.StatusOK, answer)), want.id).Search(t.Context(), core.IndexerQuery{})
		if kindOf(err) != want.kind || strings.Contains(err.Error(), siteKey) {
			t.Errorf("%s: %v, want %s", answer, err, want.kind)
		}
	}
}

// The API of BroadcastheNet names the links of its web site, which is another host, and an
// object has no order.
func TestLinksOfBroadcastheNet(t *testing.T) {
	a := account{address: "https://api.site.test/"}
	for link, want := range map[string]string{"http://files.test/f": "https://files.test/f", "https://files.test/f": "https://files.test/f", "": ""} {
		if got := overHTTPS(a, link); got != want {
			t.Errorf("%q is %q, want %q", link, got, want)
		}
	}
	const one = `{"ReleaseName":"%s","DownloadURL":"http://site.test/%s"}`
	answer := `{"result":{"results":3,"torrents":{"9":` + fmt.Sprintf(one, "9", "9") + `,"100":` + fmt.Sprintf(one, `1\\00`, "100") + `,"10":` + fmt.Sprintf(one, "10", "10") + `}}}`
	results, err := newClient(t, newWorld(t, says(http.StatusOK, answer)), "broadcasthenet").Search(t.Context(), core.IndexerQuery{})
	if err != nil || len(results.Releases) != 3 || results.Releases[0].Title != "100" || results.Releases[1].Title != "10" || results.Releases[2].Title != "9" {
		t.Errorf("%+v, %v", results, err)
	}
}

// A whole disc has the better title in its name.
func TestTitlesOfHDBits(t *testing.T) {
	for _, test := range []struct {
		row  hdBitsRow
		want string
	}{
		{hdBitsRow{Name: "A film", File: "A.Film.torrent", Medium: "3"}, "A.Film"},
		{hdBitsRow{Name: "A film on a disc", File: "x.torrent", Medium: "1"}, "A film on a disc"},
		{hdBitsRow{Name: "A film"}, "A film"},
	} {
		if got := titleOfHDBits(test.row); got != test.want {
			t.Errorf("%+v is %q", test.row, got)
		}
	}
}

// A file can come as a page that says no.
func TestFetchOfSomethingElse(t *testing.T) {
	for id, site := range knownSites {
		client := newClient(t, newWorld(t, afterTicket(site.ticket, says(http.StatusOK, `<html>Sign in</html>`))), id)
		if _, err := client.Fetch(t.Context(), site.result.Link); kindOf(err) != core.IndexerMalformed {
			t.Errorf("%s: %v", id, err)
		}
		client = newClient(t, newWorld(t, afterTicket(site.ticket, says(http.StatusNotFound, ""))), id)
		if _, err := client.Fetch(t.Context(), site.result.Link); kindOf(err) != core.IndexerGone {
			t.Errorf("%s, a file that is gone: %v", id, err)
		}
	}
}

// BroadcastheNet names the links itself, with a key of the person that Bloom does not know. It
// is in no error, log, or span, whether the file comes or not.
func TestAKeyInALinkOfTheSiteStaysSecret(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	const personal = "key-of-a-person"
	to := func(target string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", target)
			w.WriteHeader(http.StatusFound)
		}
	}
	for name, test := range map[string]struct {
		host   string
		file   http.HandlerFunc
		calls  int
		failed core.IndexerErrorKind
	}{
		"it comes":               {"files.test", says(http.StatusOK, torrent), 1, ""},
		"a host that is refused": {"other.test", says(http.StatusOK, torrent), 0, core.IndexerBlocked},
		"it is gone":             {"files.test", says(http.StatusNotFound, personal), 1, core.IndexerGone},
		"the site is down":       {"files.test", says(http.StatusBadGateway, personal), 1, core.IndexerUnavailable},
		"a page comes":           {"files.test", says(http.StatusOK, "<html>"+personal), 1, core.IndexerMalformed},
		"a redirect":             {"files.test", to("http://other.test/?p=" + personal), 1, core.IndexerBlocked},
		"a redirect to nowhere":  {"files.test", to("http://%5B" + personal), 1, core.IndexerBlocked},
	} {
		answer := `{"result":{"results":"1","torrents":{"7":{"ReleaseName":"One","DownloadURL":"http://` + test.host + `/f?torrent_pass=` + personal + `"}}}}`
		w := newWorld(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				write(w, answer)
				return
			}
			test.file(w, r)
		})
		client := newClient(t, w, "broadcasthenet", "files.test")
		results, err := client.Search(t.Context(), core.IndexerQuery{})
		if err != nil || len(results.Releases) != 1 {
			t.Fatalf("%s: %+v, %v", name, results, err)
		}
		w.took()
		_, err = client.Fetch(t.Context(), results.Releases[0].Link)
		if calls := w.took(); kindOf(err) != test.failed || (test.failed == "") != (err == nil) || len(calls) != test.calls || test.calls > 0 && !strings.Contains(calls[0], personal) {
			t.Errorf("%s: %v, want %q, calls %q", name, err, test.failed, calls)
		}
		var seen bytes.Buffer
		slog.New(slog.NewJSONHandler(&seen, nil)).Info("fetch", "error", err, "results", results)
		fmt.Fprintf(&seen, "%v %+v %#v %+v %#v %+v", err, err, err, results, results, exporter.GetSpans())
		for cause := err; cause != nil; cause = errors.Unwrap(cause) {
			fmt.Fprintf(&seen, "%+v", cause)
		}
		if text := seen.String(); strings.Contains(text, personal) || !strings.Contains(text, "site.test") || !strings.Contains(text, "One") {
			t.Errorf("%s: this has the key, or not the site: %s", name, text)
		}
	}
}

// SD-5: another host gets a call only when the operator allows it, and never the login.
func TestSD5RedirectToAnotherHost(t *testing.T) {
	for id, site := range knownSites {
		w := newWorld(t, afterTicket(site.ticket, func(w http.ResponseWriter, r *http.Request) {
			if r.Host == "site.test" {
				w.Header().Set("Location", "http://files.test/f?user=somebody&p="+url.QueryEscape(r.URL.Query().Get("passkey")+r.URL.Query().Get("torrent_pass")))
				w.WriteHeader(http.StatusFound)
				return
			}
			write(w, torrent)
		}))
		own := len(site.fileBefore) + 1 // The calls at the site itself.
		if _, err := newClient(t, w, id).Fetch(t.Context(), site.result.Link); kindOf(err) != core.IndexerBlocked || len(w.took()) != own {
			t.Errorf("%s, a host that is not allowed: %v", id, err)
		}
		_, err := newClient(t, w, id, "files.test").Fetch(t.Context(), site.result.Link)
		if calls := w.took(); err != nil || len(calls) != own+1 || strings.Contains(calls[own], siteKey) || strings.Contains(calls[own], "Basic") || strings.Contains(calls[own], "a-passkey") {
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
		`[{"id":1,"name":"Size","size":"large"}]`:                                                                    {"filelist", core.IndexerUnknownAnswer},
		`[{"name":"No number"}]`:                                                                                     {"filelist", core.IndexerUnknownAnswer},
		`[{"id":1},{"name":"No number"},3]`:                                                                          {"filelist", core.IndexerUnknownAnswer},
		`{"TotalResults":"1","Movies":[{"Torrents":[{"ReleaseName":"No number"}]}]}`:                                 {"passthepopcorn", core.IndexerUnknownAnswer},
		`{"TotalResults":"1","Movies":[{"GroupId":"3","Torrents":[]}]}`:                                              {"passthepopcorn", core.IndexerUnknownAnswer},
		`{"TotalResults":"","Movies":[{"GroupId":"3"}]}`:                                                             {"passthepopcorn", core.IndexerUnknownAnswer},
		`{"TotalResults":null,"Movies":[]}`:                                                                          {"passthepopcorn", core.IndexerUnknownAnswer},
		`{"TotalResults":"","Movies":[]}`:                                                                            {"passthepopcorn", ""},
		`{"status":0,"data":[{"name":"No number"}]}`:                                                                 {"hdbits", core.IndexerUnknownAnswer},
		`{"status":0,"data":[{"id":7,"name":"Large","size":"a lot of"},{"id":8}]}`:                                   {"hdbits", core.IndexerUnknownAnswer},
		`{"result":{"results":"1","torrents":{"7":{"ReleaseName":"No link"}}}}`:                                      {"broadcasthenet", core.IndexerUnknownAnswer},
		`{"status":"success","response":{"results":[{"groupId":3,"groupName":"Album","torrents":[{"size":"1"}]}]}}`:  {"redacted", core.IndexerUnknownAnswer},
		`{"status":"success","response":{"results":[{"groupId":3,"groupName":"Album","torrents":[]}]}}`:              {"orpheus", ""},
		`{"status":"success","response":{"3":{"Torrents":{"7":{"ReleaseTitle":"Large","Size":"a lot of"}}}}}`:        {"gazellegames", core.IndexerUnknownAnswer},
		`{"status":"success","response":{"3":{"Torrents":{"7":{"ReleaseTitle":"At a shop","TorrentType":"Link"}}}}}`: {"gazellegames", ""},
		`{"TotalResults":0}`: {"passthepopcorn", ""},
	} {
		results, err := newClient(t, newWorld(t, says(http.StatusOK, answer)), want.id).Search(t.Context(), core.IndexerQuery{})
		if kindOf(err) != want.kind || want.kind == "" && err != nil || len(results.Releases) != 0 {
			t.Errorf("%s: %+v, %v, want %q", answer, results, err, want.kind)
		}
	}
}

// A group with nothing that can be used costs the other groups nothing.
func TestGroupsThatCannotBeUsed(t *testing.T) {
	const good = `"3":{"Year":2020,"Torrents":{"7":{"ReleaseTitle":"Good"}}}`
	for id, answers := range map[string][]string{
		"gazellegames": {`{"status":"success","response":{` + good + `,"4":{"Torrents":{"8":{}}}}}`, `{"status":"success","response":{` + good + `,"4":5}}`, `{"status":"success","response":{"4":{},` + good + `}}`},
		"redacted":     {`{"status":"success","response":{"results":[{"groupId":4,"groupName":"Bad","torrents":["x"]},{"groupId":3,"groupName":"Good (2020)","torrents":[{"torrentId":7}]}]}}`, `{"status":"success","response":{"results":[5,{"groupId":3,"groupName":"Good (2020)","torrents":[{"torrentId":7}]}]}}`},
	} {
		for _, answer := range answers {
			results, err := newClient(t, newWorld(t, says(http.StatusOK, answer)), id).Search(t.Context(), core.IndexerQuery{})
			if err != nil || len(results.Releases) != 1 || results.Releases[0].Title != "Good (2020)" || len(results.Skipped) != 1 {
				t.Errorf("%s: %+v, %v", answer, results, err)
			}
		}
	}
}

// Without the passkey of the account, no file is asked for.
func TestFileWithoutATicket(t *testing.T) {
	for answer, want := range map[string]core.IndexerErrorKind{
		`{"status":"failure","error":"bad credentials"}`: core.IndexerUnauthorized,
		`{"status":"success","response":{}}`:             core.IndexerUnknownAnswer,
		`{"status":"success","response":[]}`:             core.IndexerUnknownAnswer,
		`<html>Sign in</html>`:                           core.IndexerUnknownAnswer,
	} {
		w := newWorld(t, says(http.StatusOK, answer))
		if _, err := newClient(t, w, "gazellegames").Fetch(t.Context(), knownSites["gazellegames"].result.Link); kindOf(err) != want || len(w.took()) != 1 {
			t.Errorf("%s: %v, want %s", answer, err, want)
		}
	}
}

// A release without some of its details has a readable title too. Other things than music have
// their name only.
func TestTitlesOfGazelle(t *testing.T) {
	none := []json.RawMessage{}
	for want, group := range map[string]gazelleGroup{
		"Songs":                     {Name: "Songs", Kind: "Unknown", Year: "0", Torrents: &none},
		"Songs (2009) [FLAC]":       {Name: "Songs", Year: "2009", Torrents: &none, gazelleTorrent: gazelleTorrent{Format: "FLAC"}},
		"A & B - Songs [Log (80%)]": {Name: "Songs", Artist: "A &amp; B", Torrents: &none, gazelleTorrent: gazelleTorrent{HasLog: true, LogScore: "80"}},
	} {
		if got := titleOfMusic(group, group.gazelleTorrent); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	answer := `{"status":"success","response":{"results":[{"groupId":4,"torrentId":9,"groupName":"A program","category":"Applications","groupTime":"1798679045","size":5}]}}`
	results, err := newClient(t, newWorld(t, says(http.StatusOK, answer)), "orpheus").Search(t.Context(), core.IndexerQuery{})
	if err != nil || len(results.Releases) != 1 || results.Releases[0].Title != "A program" || !slices.Equal(results.Releases[0].Categories, []int{4000}) || results.Releases[0].PublishedAt.Unix() != 1798679045 {
		t.Errorf("%+v, %v", results, err)
	}
	if got := titleOfGame(gamesGroup{Year: "2020"}, gamesTorrent{Name: "Game 2021 Edition"}); got != "Game 2021 Edition" {
		t.Errorf("a name with a year is %q", got)
	}
}

// An object has no order, so the newest releases come first by their time. The limit then takes
// away the oldest ones, and not a new release of an old group.
func TestTheLimitKeepsTheNewestReleases(t *testing.T) {
	added := func(hours int) string { return testNow.Add(time.Duration(hours) * time.Hour).Format(time.DateTime) }
	old := []string{`"7000":{"ReleaseTitle":"Newest","Time":"` + added(1) + `"}`}
	recent := make([]string, 0, maxResults)
	for index := range maxResults {
		recent = append(recent, fmt.Sprintf(`"%d":{"ReleaseTitle":"Recent %d","Time":"%s"}`, 5000+index, index, added(index-maxResults)))
	}
	games := `{"status":"success","response":{"3":{"Torrents":{` + strings.Join(old, ",") + `}},"900":{"Torrents":{` + strings.Join(recent, ",") + `}}}}`
	shows := make([]string, 0, maxResults+1)
	for index := range maxResults + 1 { // The newest one has the lowest number.
		shows = append(shows, fmt.Sprintf(`"%d":{"ReleaseName":"%d","DownloadURL":"http://site.test/f","Time":"%d"}`, 5000+index, index, testNow.Add(-time.Duration(index)*time.Hour).Unix()))
	}
	for id, test := range map[string]struct{ answer, first, last string }{
		"gazellegames":   {games, "Newest", "Recent 1"},
		"broadcasthenet": {`{"result":{"results":"101","torrents":{` + strings.Join(shows, ",") + `}}}`, "0", "99"},
	} {
		results, err := newClient(t, newWorld(t, says(http.StatusOK, test.answer)), id).Search(t.Context(), core.IndexerQuery{})
		if err != nil || len(results.Releases) != maxResults || results.Releases[0].Title != test.first || results.Releases[maxResults-1].Title != test.last {
			t.Errorf("%s: %d results, %v", id, len(results.Releases), err)
		}
	}
	// Without a time, or with the same one, the number decides, also across groups.
	same := `{"status":"success","response":{"900":{"Torrents":{"5":{"ReleaseTitle":"5"},"8":{"ReleaseTitle":"8","Time":"` + added(0) + `"}}},"3":{"Torrents":{"6":{"ReleaseTitle":"6"},"10":{"ReleaseTitle":"10","Time":"` + added(0) + `"}}}}}`
	results, err := newClient(t, newWorld(t, says(http.StatusOK, same)), "gazellegames").Search(t.Context(), core.IndexerQuery{})
	titles := make([]string, 0, len(results.Releases))
	for _, release := range results.Releases {
		titles = append(titles, release.Title)
	}
	if err != nil || !slices.Equal(titles, []string{"10", "8", "6", "5"}) {
		t.Errorf("the same time: %q, %v", titles, err)
	}
}

// A list of groups orders the groups only. So a new release in the last one comes first too.
func TestTheLimitKeepsTheNewestReleasesOfGroups(t *testing.T) {
	for id, form := range map[string]struct{ release, group, answer string }{
		"passthepopcorn": {`{"Id":%d,"ReleaseName":"%s","UploadTime":"%s"}`, `{"GroupId":"%d","Torrents":[%s]}`, `{"TotalResults":"2","Movies":[%s]}`},
		"redacted": {
			`{"torrentId":%d,"remasterTitle":"%s","time":"%s"}`, `{"groupId":%d,"groupName":"Album","torrents":[%s]}`,
			`{"status":"success","response":{"results":[%s]}}`,
		},
	} {
		first := make([]string, 0, maxResults)
		for index := range maxResults {
			first = append(first, fmt.Sprintf(form.release, index+1, fmt.Sprintf("Old %d", index), testNow.Add(-time.Duration(index+2)*time.Hour).Format(time.DateTime)))
		}
		second := fmt.Sprintf(form.release, 900, "Newest", testNow.Add(-time.Hour).Format(time.DateTime))
		answer := fmt.Sprintf(form.answer, fmt.Sprintf(form.group, 3, strings.Join(first, ","))+","+fmt.Sprintf(form.group, 4, second))
		results, err := newClient(t, newWorld(t, says(http.StatusOK, answer)), id).Search(t.Context(), core.IndexerQuery{})
		if err != nil || len(results.Releases) != maxResults || !strings.Contains(results.Releases[0].Title, "Newest") || !strings.Contains(results.Releases[maxResults-1].Title, "Old 98") {
			t.Errorf("%s: %d results, %v", id, len(results.Releases), err)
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
