package own

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/testutil"
)

const avistaZAnswer = `{"data":[{"url":"http://site.test/torrent/7","download":"http://site.test/rss/download/7/x.torrent","file_name":"The.file","release_title":"The title","type":"TV-SHOW","format":"OVA","category":{"5":"DVD"},"created_at_iso":"2027-01-02T05:04:05+02:00","file_size":1500,"seed":5,"leech":2}]}`

func avistaZOfTests(title string, category int, asked string) known {
	return known{
		login: "Bearer " + siteKey,
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{"/api/v1/jackett/torrents?" + strings.Replace(asked, "&search=a+name", "", 1)}},
			"a text":      {core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a name"}, []string{"/api/v1/jackett/torrents?" + asked}},
		},
		answer: avistaZAnswer, empty: `{"data":[]}`,
		result: core.IndexerRelease{
			Title: title, ID: core.NewSecretText("http://site.test/torrent/7"), Link: core.NewSecretText("http://site.test/rss/download/7/x.torrent"),
			Size: 1500, PublishedAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Categories: []int{category}, Seeders: new(5), Peers: new(7),
		},
		file: "/rss/download/7/x.torrent", isBareFile: title != "The title",
		unknown: []string{`{}`, `[]`, `{"data":[{"x":1}]}`, `{"message":"no"}`, `{"data":null}`},
	}
}

func TestSitesOfAvistaZ(t *testing.T) {
	const rows = `{"data":[{"url":"https://site.test/torrent/7","download":"https://site.test/rss/download/7/x.torrent","file_name":"The.file","release_title":"The title","type":"movie","format":"OVA","category":{"5":"DVD"},"created_at_iso":"2027-01-02T05:04:05+02:00","file_size":1500,"seed":5,"leech":2}]}`
	for name, want := range map[string]struct {
		query      core.IndexerQuery
		call       string
		title      string
		categories []int
	}{
		"AnimeZ":    {core.IndexerQuery{Text: "a show", Categories: []int{7000}}, "format%5B%5D=MANGA&format%5B%5D=NOVEL&format%5B%5D=ONE_SHOT&limit=50&search=a+show", "The title", []int{5070}},
		"AvistaZ":   {core.IndexerQuery{Mode: core.IndexerSearchSeries, TVDBID: "81189", Text: "a show", Season: new(1), Episode: "2", Categories: []int{5000}}, "in=1&limit=50&search=S01E02&tvdb=81189&type=2", "The.file", []int{2000}},
		"CinemaZ":   {core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "0123456", TMDBID: "9"}, "imdb=tt0123456&in=1&limit=50&type=0", "The.file", []int{2000}},
		"ExoticaZ":  {core.IndexerQuery{}, "in=1&limit=50&type=0", "The.file", []int{6000}},
		"PrivateHD": {core.IndexerQuery{Mode: core.IndexerSearchMovie, TMDBID: "9"}, "in=1&limit=50&tmdb=9&type=0", "The.file", []int{2000}},
	} {
		one := sites[strings.ToLower(name)]
		a := accountOf(&one.about)
		if calls := one.speaks.search(a, want.query); len(calls) != 1 || calls[0].url != "https://site.test/api/v1/jackett/torrents?"+want.call {
			t.Errorf("%s calls %+v, want %s", name, calls, want.call)
		}
		found, err := one.speaks.read(a, []byte(rows))
		wanted := core.IndexerRelease{
			Title: want.title, ID: core.NewSecretText("https://site.test/torrent/7"), Link: core.NewSecretText("https://site.test/rss/download/7/x.torrent"),
			Size: 1500, PublishedAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Categories: want.categories, Seeders: new(5), Peers: new(7),
		}
		if err != nil || len(found.releases) != 1 || !reflect.DeepEqual(found.releases[0], wanted) {
			t.Errorf("%s: %+v, %v", name, found, err)
		}
		for _, unknown := range []string{`{}`, `[]`, `{"data":[{"x":1}]}`, `{"message":"no"}`, `<html>`} {
			if found, err := one.speaks.read(a, []byte(unknown)); err == nil {
				t.Errorf("%s: %s is %+v", name, unknown, found)
			}
		}
	}
}

// tokenSite gives a token for the login, and takes only the last one.
type tokenSite struct {
	after  http.HandlerFunc // In place of the answer to the login.
	tokens int
}

func (s *tokenSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && s.after != nil:
		s.after(w, r)
	case r.Method == http.MethodPost:
		s.tokens++
		write(w, fmt.Sprintf(`{"token":"a-long-token-%d"}`, s.tokens))
	case strings.Contains(r.URL.Path, "download"):
		write(w, torrent)
	case s.tokens == 0 || r.Header.Get("Authorization") != fmt.Sprintf("Bearer a-long-token-%d", s.tokens):
		w.WriteHeader(http.StatusPreconditionFailed)
	default:
		w.WriteHeader(http.StatusNotFound) // Nothing found.
	}
}

// SD-3: the site gives a token for the login, which goes along with each search. When it does not
// take that any more, the search says so. Only AnimeZ wants it for a file.
func TestSD3TokenForAPassword(t *testing.T) {
	site := &tokenSite{}
	w := newWorld(t, site.ServeHTTP)
	for _, id := range []string{"avistaz", "animez"} {
		client := newClient(t, w, id)
		if err := client.UseSession(nil); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Search(t.Context(), core.IndexerQuery{}); kindOf(err) != core.IndexerSignedOut || len(w.took()) != 0 {
			t.Errorf("%s: a search without a token: %v", id, err)
		}
		_, err := client.Fetch(t.Context(), knownSites[id].result.Link)
		if wants := id == "animez"; wants != (kindOf(err) == core.IndexerSignedOut) || wants != (len(w.took()) == 0) {
			t.Errorf("%s: a file without a token: %v", id, err)
		}
		sent, err := client.SignIn(t.Context())
		if calls := w.took(); err != nil || !sent || !slices.Equal(calls, []string{"POST site.test/api/v1/jackett/auth password=" + siteKey + "&pid=" + siteKey + "&username=somebody"}) {
			t.Fatalf("%s: the sign-in: %t, %v, %q", id, sent, err, calls)
		}
		text, changed, err := client.Session()
		if err != nil || !changed || !strings.HasPrefix(string(text), "a-long-token-") || !client.HoldsSecret("x "+string(text)) {
			t.Errorf("%s: the session %q, %t, %v", id, text, changed, err)
		}
		other := newClient(t, w, id)
		if err := other.UseSession(text); err != nil {
			t.Fatal(err)
		}
		if results, err := other.Search(t.Context(), core.IndexerQuery{Text: "nothing"}); err != nil || len(results.Releases) != 0 {
			t.Errorf("%s: nothing found: %+v, %v", id, results, err)
		}
		if _, changed, err := other.Session(); err != nil || changed || other.BeginAgain() {
			t.Errorf("%s: a search changes the session, or there is a way back", id)
		}
		site.tokens++
		if _, err := other.Search(t.Context(), core.IndexerQuery{}); kindOf(err) != core.IndexerSignedOut {
			t.Errorf("%s: a search with an old token: %v", id, err)
		}
		w.took()
	}
}

// SD-4: what each answer to the login means. No token stays after a bad one.
func TestSD4AnswersToALoginForAToken(t *testing.T) {
	for name, test := range map[string]struct {
		after http.HandlerFunc
		kind  core.IndexerErrorKind
	}{
		"a 401":            {says(http.StatusUnauthorized, `{"message":"`+siteKey+` is wrong"}`), core.IndexerLoginRefused},
		"a 422":            {says(http.StatusUnprocessableEntity, `{"message":"no"}`), core.IndexerLoginRefused},
		"a 403":            {says(http.StatusForbidden, ""), core.IndexerLoginUnclear},
		"a limit":          {says(http.StatusTooManyRequests, ""), core.IndexerLimited},
		"an error":         {says(http.StatusBadGateway, ""), core.IndexerLoginUnclear},
		"no token":         {says(http.StatusOK, `{"message":"no"}`), core.IndexerLoginUnclear},
		"a token of zeros": {says(http.StatusOK, `{"token":0}`), core.IndexerLoginUnclear},
		"a page":           {says(http.StatusOK, "<html>"), core.IndexerLoginUnclear},
	} {
		w := newWorld(t, (&tokenSite{after: test.after}).ServeHTTP)
		client := newClient(t, w, "cinemaz")
		sent, err := client.SignIn(t.Context())
		failed, _ := errors.AsType[*core.IndexerError](err)
		if !sent || failed == nil || failed.Kind != test.kind || strings.Contains(fmt.Sprintf("%+v", failed), siteKey) || len(w.took()) != 1 {
			t.Errorf("%s: sent %t, %v", name, sent, err)
		}
		if text, changed, err := client.Session(); err != nil || len(text) != 0 || !changed {
			t.Errorf("%s: the session %q stays, %v", name, text, err)
		}
	}
	client := newClient(t, newWorld(t, (&tokenSite{}).ServeHTTP), "cinemaz")
	delete(client.account.values, "pid")
	if sent, err := client.SignIn(t.Context()); sent || kindOf(err) != core.IndexerMissingCredentials {
		t.Errorf("without a PID: %t, %v", sent, err)
	}
}

// A 404 says that nothing was found, but there is always something new. So when the interface
// has gone, the test of the site and its regular check say so, and do not show an empty list.
func TestAvistaZWithoutItsInterface(t *testing.T) {
	client := newClient(t, newWorld(t, says(http.StatusNotFound, "")), "privatehd")
	for name, query := range map[string]core.IndexerQuery{
		"a text": {Text: "a name"}, "an ID": {Mode: core.IndexerSearchMovie, IMDbID: "0123456"}, "an episode": {Mode: core.IndexerSearchSeries, Season: new(1)}, "a category": {Categories: []int{2000}},
	} {
		if results, err := client.Search(t.Context(), query); err != nil || len(results.Releases) != 0 {
			t.Errorf("%s: %+v, %v", name, results, err)
		}
	}
	elsewhere := newClient(t, newWorld(t, leadsTo(says(http.StatusNotFound, ""))), "privatehd", "files.test")
	if results, err := elsewhere.Search(t.Context(), core.IndexerQuery{Text: "a name"}); err == nil {
		t.Errorf("another host finds nothing: %+v", results)
	}
	if results, err := client.Search(t.Context(), core.IndexerQuery{Mode: core.IndexerSearchText}); kindOf(err) != core.IndexerMalformed {
		t.Errorf("what is new: %+v, %v", results, err)
	}
	if _, err := client.Capabilities(t.Context()); kindOf(err) != core.IndexerMalformed {
		t.Errorf("the check: %v", err)
	}
}

// Somebody copies the PID with the space beside it. The site gets it without, and can repeat it
// so. Then it has to be known as a secret in that form.
func TestPIDWithSpaces(t *testing.T) {
	file, _ := File("avistaz")
	w := newWorld(t, (&tokenSite{}).ServeHTTP)
	settings := map[string]string{"username": "somebody", "password": "a password ", "pid": "  a-pid-of-somebody\t"}
	client := func() *Client {
		made, err := New(Config{
			Content: file.Content, Address: "http://site.test", Settings: settings, CallGap: time.Millisecond,
			Reader: definition.NewReaderWithin(time.Minute, slog.New(slog.DiscardHandler)), Clock: testutil.NewFakeClock(testNow), Resolver: w, Dialer: w,
		})
		if err != nil {
			t.Fatal(err)
		}
		return made
	}
	one := client()
	if !one.HoldsSecret("The pid a-pid-of-somebody is wrong") || settings["pid"] != "  a-pid-of-somebody\t" {
		t.Error("the PID is no secret without its spaces, or the settings of the caller changed")
	}
	if sent, err := one.SignIn(t.Context()); err != nil || !sent {
		t.Errorf("the sign-in: %t, %v", sent, err)
	}
	if calls := w.took(); len(calls) != 1 || !strings.HasSuffix(calls[0], "password=a+password+&pid=a-pid-of-somebody&username=somebody") {
		t.Errorf("the site gets %q", calls)
	}
	if !one.SameLogin(settings) { // What is stored has the spaces still.
		t.Error("the same login with the spaces is another one")
	}
	settings["pid"] = " \t"
	if sent, err := client().SignIn(t.Context()); sent || kindOf(err) != core.IndexerMissingCredentials || len(w.took()) != 0 {
		t.Errorf("a PID of spaces: %t, %v", sent, err)
	}
}

// SD-4: only a 401 and a 412 say that the token is over. With a 403 the site refuses this call,
// and a new token would not help. So no password goes out for it.
func TestOnlyTheseStatusesEndAToken(t *testing.T) {
	for _, id := range []string{"animez", "avistaz", "cinemaz", "exoticaz", "privatehd"} {
		for status, want := range map[int]core.IndexerErrorKind{
			http.StatusUnauthorized: core.IndexerSignedOut, http.StatusPreconditionFailed: core.IndexerSignedOut, http.StatusForbidden: core.IndexerRejected,
		} {
			client := newClient(t, newWorld(t, says(status, `{"message":"no"}`)), id)
			if _, err := client.Search(t.Context(), core.IndexerQuery{}); kindOf(err) != want {
				t.Errorf("%s, a search with %d: %v, want %s", id, status, err, want)
			}
			_, err := client.Fetch(t.Context(), knownSites[id].result.Link)
			if kind := kindOf(err); err == nil || id == "animez" && kind != want || id != "animez" && kind == core.IndexerSignedOut {
				t.Errorf("%s, a file with %d: %v", id, status, err)
			}
		}
	}
}

// AvistaZ has episodes without a season. Its sister sites do not say so.
func TestEpisodeWithoutASeason(t *testing.T) {
	for id, want := range map[string]string{"avistaz": "E323", "privatehd": "S00E323", "cinemaz": "S00E323", "animez": "S00E323"} {
		one := sites[id]
		for name, query := range map[string]core.IndexerQuery{
			"a show " + want: {Mode: core.IndexerSearchSeries, Text: "a show", Season: new(0), Episode: "323"},
			"a show S02E03":  {Mode: core.IndexerSearchSeries, Text: "a show", Season: new(2), Episode: "3"},
			"a show S00":     {Mode: core.IndexerSearchSeries, Text: "a show", Season: new(0)},
		} {
			if calls := one.speaks.search(accountOf(&one.about), query); !strings.Contains(calls[0].url, "&search="+strings.ReplaceAll(name, " ", "+")) {
				t.Errorf("%s: %s, want %s", id, calls[0].url, name)
			}
		}
	}
}
