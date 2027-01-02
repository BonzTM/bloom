package definition

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// requestSite is the site tracker with another search.
func requestSite(t *testing.T, search string) Site {
	t.Helper()
	source := fixture(t, "tracker")
	source = strings.Replace(source, "    search: [q]\n", "    search: [q]\n    tv-search: [q, season, ep, tmdbid]\n    movie-search: [q, imdbid]\n", 1)
	source = strings.Replace(source, "    - {id: 2, cat: TV, desc: Shows}\n", "    - {id: 2, cat: TV, desc: Shows}\n    - {id: 3, cat: Audio}\n    - {id: 4, cat: Audio/MP3}\n", 1)
	source = strings.Replace(source, "  - {name: free, type: checkbox, label: Free only}\n", `  - {name: free, type: checkbox, label: Free only}
  - {name: sort, type: select, label: Sort, default: created_at, options: {created_at: new, size: size}}
  - {name: uploader, type: text, label: Uploader}
`, 1)
	start, end := strings.Index(source, "search:\n  paths:"), strings.Index(source, "  rows:")
	d, err := Read([]byte(source[:start] + "search:\n" + search + source[end:]))
	if err != nil {
		t.Fatal(err)
	}
	return Site{Definition: d, Address: "https://tracker.test", Settings: map[string]string{"apikey": "k&y", "free": "true"}}
}

func requestLines(requests []Request) string {
	lines := make([]string, 0, len(requests))
	for _, r := range requests {
		lines = append(lines, strings.TrimSpace(fmt.Sprintf("%s %s %s %s", r.Method, r.URL, r.Form, strings.TrimPrefix(fmt.Sprint(r.Header), "map"))))
	}
	return strings.Join(lines, "\n")
}

// SD-3: the requests of the usual kinds of sites with an API, for each kind of search.
func TestSD3Requests(t *testing.T) {
	t.Parallel()
	const tracker = `  paths:
    - path: api/torrents/filter
      response: {type: json}
  headers:
    Authorization: ["Bearer {{ .Config.apikey }}"]
    X-Uploader: ["{{ .Config.uploader }}"]
  inputs:
    $raw: "{{ range .Categories }}&categories[]={{.}}{{end}}"
    name: "{{ .Keywords }}"
    seasonNumber: "{{ .Query.Season }}"
    episodeNumber: "{{ .Query.Ep }}"
    imdbId: "{{ .Query.IMDBIDShort }}"
    tmdbId: "{{ .Query.TMDBID }}"
    "free[]": "{{ if .Config.free }}100{{ else }}{{ end }}"
    sortField: "{{ .Config.sort }}"
  keywordsfilters:
    - name: re_replace
      args: ["\\.", " "]
`
	const tail = "free%5B%5D=100&sortField=created_at  [Authorization:[Bearer k&y]]"
	season := 1
	year := 2026
	for name, test := range map[string]struct {
		search string
		query  core.IndexerQuery
		want   string
	}{
		"what is new": {tracker, core.IndexerQuery{Mode: core.IndexerSearchText}, "GET https://tracker.test/api/torrents/filter?" + tail},
		"a text": {
			tracker,
			core.IndexerQuery{Mode: core.IndexerSearchText, Text: "Dr. No & Co"},
			"GET https://tracker.test/api/torrents/filter?name=Dr++No+%26+Co&" + tail,
		},
		"a film by its number, in one of its categories": {
			tracker,
			core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "tt0055928", TMDBID: "646", Categories: []int{2000}},
			"GET https://tracker.test/api/torrents/filter?categories[]=1&imdbId=0055928&" + tail,
		},
		"an episode": {
			tracker,
			core.IndexerQuery{Mode: core.IndexerSearchSeries, Text: "Show", Season: &season, Episode: "2", Categories: []int{5000, 2000}},
			"GET https://tracker.test/api/torrents/filter?categories[]=1&categories[]=2&name=Show+S01E02&seasonNumber=1&episodeNumber=2&" + tail,
		},
		"a day of a daily show": {
			tracker,
			core.IndexerQuery{Mode: core.IndexerSearchSeries, Text: "Show", Season: &year, Episode: "12/31"},
			"GET https://tracker.test/api/torrents/filter?name=Show+2026+12+31&seasonNumber=2026&episodeNumber=12%2F31&" + tail,
		},
		"a category that the site does not have": {tracker, core.IndexerQuery{Mode: core.IndexerSearchText, Categories: []int{7000}}, ""},
		"a text in the path": {
			"  paths: [{path: 'search/{{ re_replace .Keywords \"\\s+\" \"-\" }}/{{ .Query.Q }}?sort={{ .Config.sort }}', response: {type: json}}]\n  inputs: {page: 1}\n",
			core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a  b/c?"},
			"GET https://tracker.test/search/a-b%2Fc%3F/a%20%20b%2Fc%3F?sort=created_at&page=1  []",
		},
		"a form": {
			"  paths: [{path: /api/search, method: '{{ if .Keywords }}post{{ else }}get{{ end }}', response: {type: json}}]\n  inputs: {q: '{{ .Keywords }}'}\n",
			core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a b"},
			"POST https://tracker.test/api/search q=a+b []",
		},
		"one path for each category": {
			"  paths:\n    - {path: films, categories: [1], response: {type: json}, inputs: {own: 1}}\n    - {path: others, categories: ['!', 1], response: {type: json}, inheritinputs: false, inputs: {own: 2}}\n  inputs: {all: 3}\n",
			core.IndexerQuery{Mode: core.IndexerSearchText, Categories: []int{2000, 5000}},
			"GET https://tracker.test/films?all=3&own=1  []\nGET https://tracker.test/others?own=2  []",
		},
		"only films": {
			"  paths:\n    - {path: films, categories: [1], response: {type: json}}\n    - {path: others, categories: ['!', 1], response: {type: json}}\n",
			core.IndexerQuery{Mode: core.IndexerSearchText, Categories: []int{2040}},
			"GET https://tracker.test/films  []",
		},
		"empty inputs that the site needs": {
			"  paths: [{path: a, response: {type: json}}]\n  allowEmptyInputs: true\n  inputs: {q: '{{ .Keywords }}', x: 1}\n",
			core.IndexerQuery{Mode: core.IndexerSearchText},
			"GET https://tracker.test/a?q=&x=1  []",
		},
		"another host": {
			"  paths: [{path: 'https://api.test/a', response: {type: json}}]\n", core.IndexerQuery{Mode: core.IndexerSearchText}, "GET https://api.test/a  []",
		},
	} {
		requests, _, err := requestSite(t, test.search).Requests(t.Context(), test.query, testNow)
		if got := requestLines(requests); err != nil || got != test.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, got, test.want)
		}
	}
}

// A site that can only search for a text still finds an episode, and gets no numbers. A
// checkbox that is off is empty.
func TestRequestOfASiteWithoutShows(t *testing.T) {
	t.Parallel()
	season := 1
	site := requestSite(t, "  paths: [{path: a, response: {type: json}}]\n  inputs: {t: '{{ .Query.Type }}', q: '{{ .Keywords }}', s: '{{ .Query.Season }}', id: '{{ .Query.TVDBID }}', f: '{{ .Config.free }}'}\n")
	delete(site.Definition.Capabilities.Modes, "tv-search")
	site.Settings["free"] = "false"
	requests, _, err := site.Requests(t.Context(), core.IndexerQuery{Mode: core.IndexerSearchSeries, Text: "Show", TVDBID: "7", Season: &season}, testNow)
	if got := requestLines(requests); err != nil || got != "GET https://tracker.test/a?t=search&q=Show+S01  []" {
		t.Errorf("%s, %v", got, err)
	}
}

// A search goes the whole way: the run of the request reads its answer.
func TestSD3RequestAndAnswer(t *testing.T) {
	t.Parallel()
	site := Site{Definition: answerDefinition(t, "tracker"), Address: "https://tracker.test", Settings: map[string]string{"apikey": "key"}}
	requests, run, err := site.Requests(t.Context(), core.IndexerQuery{Mode: core.IndexerSearchText, Text: "film"}, testNow)
	if err != nil || len(requests) != 1 {
		t.Fatal(requests, err)
	}
	answer, err := NewReader(quiet).ReadAnswer(t.Context(), site.Definition, requests[0].Path, run, []byte(trackerAnswer))
	if err != nil || len(answer.Results) != 2 || answer.Results[0].Details != "https://tracker.test/torrents/7" {
		t.Errorf("%+v, %v", answer, err)
	}
}

func TestOffersOfASite(t *testing.T) {
	t.Parallel()
	offers := requestSite(t, "  paths: [{path: a, response: {type: json}}]\n").Definition.Offers()
	if got := fmt.Sprint(offers.Categories, offers.Modes[core.IndexerSearchSeries], offers.Modes[core.IndexerSearchMovie], len(offers.Modes)); got != "[2000 3000 5000] [q season ep tmdbid] [q imdbid] 3" {
		t.Error(got)
	}
}

// A request can have the key in its address, and an error must not show it.
func TestRequestErrorsHaveNoKey(t *testing.T) {
	t.Parallel()
	site := requestSite(t, "  paths: [{path: 'http://[{{ .Config.sitelink }}', response: {type: json}}]\n  inputs: {key: '{{ .Config.apikey }}'}\n")
	site.Settings["apikey"] = "secret-key"
	if _, _, err := site.Requests(t.Context(), core.IndexerQuery{Mode: core.IndexerSearchText}, testNow); err == nil || strings.Contains(err.Error(), "secret-key") {
		t.Error(err)
	}
}

// A wrong key is the most common mistake. The site sends its login page, or a message.
func TestRefusedLogin(t *testing.T) {
	t.Parallel()
	source := strings.Replace(fixture(t, "tracker"), "search:\n  paths:", `login:
  path: api/torrents
  method: get
  error:
    - selector: a[href*="/login"]
    - selector: ":root:contains(\"Unauthenticated\")"
search:
  paths:`, 1)
	d, err := Read([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	for answer, want := range map[string]bool{
		`{"message":"Unauthenticated."}`: true, `<html><body><a href="https://tracker.test/login">Sign in</a></body></html>`: true,
		`{"message":"Too many requests"}`: false, trackerAnswer: false, "": false,
	} {
		if got, err := NewReader(quiet).RefusesLogin(t.Context(), d, answerRun(), []byte(answer)); err != nil || got != want {
			t.Errorf("%.60s: %v, %v", answer, got, err)
		}
	}
	if got, err := NewReader(quiet).RefusesLogin(t.Context(), answerDefinition(t, "feed"), answerRun(), []byte("x")); err != nil || got {
		t.Errorf("without a login: %v, %v", got, err)
	}
}

// cookieSite is a site that knows an account by the cookie of its browser.
func cookieSite(t *testing.T, cookie string) Site {
	t.Helper()
	source := strings.Replace(fixture(t, "browse"), "settings:\n", "settings:\n  - {name: cookie, type: text, label: Cookie}\n", 1)
	source = strings.Replace(source, "search:\n  paths", "login: {method: cookie, inputs: {cookie: \"{{ .Config.cookie }}\"}, test: {path: index.php, selector: a.logout}}\nsearch:\n  paths", 1)
	d, err := Read([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	return Site{Definition: d, Address: "https://browse.test/", Settings: map[string]string{"cookie": cookie}}
}

// The public set has no login by post with a picture. Pictures are for forms only: a login by post
// has no page that could show one, so Bloom would send the password without the answer.
func TestLoginByPostWithAPictureIsNotUsable(t *testing.T) {
	t.Parallel()
	const login = "path: in.php, method: post, inputs: {pass: x}, error: [{selector: b}], test: {path: index.php, selector: a.logout}"
	for entered, want := range map[string]string{
		login: "",
		login + ", captcha: {type: image, selector: img, input: code}": "Bloom can show a picture only for a login form",
	} {
		d, err := Read([]byte(strings.Replace(fixture(t, "browse"), "search:\n  paths", "login: {"+entered+"}\nsearch:\n  paths", 1)))
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Missing(); got != want {
			t.Errorf("%s: %q, want %q", entered, got, want)
		}
	}
}

// SD-3: the cookie goes along with each request, as the operator copied it from a browser.
func TestSD3CookieOfABrowser(t *testing.T) {
	t.Parallel()
	for entered, want := range map[string]string{
		"uid=7; pass=0123456789abcdef": "uid=7; pass=0123456789abcdef", " Cookie: uid=7 ": "uid=7", "cookie:uid=7": "uid=7", "a=b:c": "a=b:c", "": "",
	} {
		site := cookieSite(t, entered)
		requests, _, err := site.Requests(t.Context(), core.IndexerQuery{Mode: core.IndexerSearchText}, testNow)
		look, _, ok, lookErr := site.LoginRequest(t.Context(), testNow)
		run, runErr := site.DownloadRun("https://browse.test/get.php?id=7", testNow)
		if runErr != nil {
			t.Fatal(runErr)
		}
		header, headerErr := site.DownloadHeader(t.Context(), run)
		if err != nil || lookErr != nil || headerErr != nil || !ok || look.URL != "https://browse.test/index.php" || look.Method != http.MethodGet || site.Definition.Missing() != "" {
			t.Fatalf("%q: %v, %v, %v, look %s", entered, err, lookErr, headerErr, look.URL)
		}
		for name, got := range map[string]string{"search": requests[0].Header.Get("Cookie"), "look": look.Header.Get("Cookie"), "file": header.Get("Cookie")} {
			if got != want {
				t.Errorf("%q: the %s gets %q, want %q", entered, name, got, want)
			}
		}
	}
}

// SD-5: a page can repeat one value of the cookie without the others, also decoded.
func TestValuesOfACookieAreSecrets(t *testing.T) {
	t.Parallel()
	got := make([]string, 0, 4)
	for _, secret := range cookieSite(t, `uid=12345; lang=en; pass="0123456789abcdef"; token=ab%2Fcd%3D12345; flag`).Secrets() {
		got = append(got, secret.Reveal())
	}
	want := []string{`uid=12345; lang=en; pass="0123456789abcdef"; token=ab%2Fcd%3D12345; flag`, "0123456789abcdef", "ab%2Fcd%3D12345", "ab/cd=12345"}
	if !slices.Equal(got, want) {
		t.Errorf("secrets %q, want %q", got, want)
	}
}

func TestKnowsLogin(t *testing.T) {
	t.Parallel()
	site := cookieSite(t, "uid=7")
	for page, want := range map[string]bool{
		`<a class=logout href=/out>Sign out</a>`: true, `<form><input name=password></form>`: false, "": false,
		strings.Repeat("<p>a long text</p>", 20_000) + `<a class=logout>Sign out</a>`: true, // It stands at the end of a long page.
	} {
		if got, err := patientReader().KnowsLogin(t.Context(), site.Definition, answerRun(), []byte(page)); err != nil || got != want {
			t.Errorf("%.50s: %t, %v, want %t", page, got, err, want)
		}
	}
	site.Definition.Login.Test.Selector = nil
	if got, err := patientReader().KnowsLogin(t.Context(), site.Definition, answerRun(), nil); err != nil || !got {
		t.Errorf("a page without a mark for it: %t, %v", got, err)
	}
}

// A file can bring a key of its own as the default of a setting. Bloom never uses it and never
// shows it: the operator enters one.
func TestSecretsOfASite(t *testing.T) {
	t.Parallel()
	source := strings.Replace(fixture(t, "tracker"), "  - {name: apikey, type: text, label: Key}\n",
		"  - {name: apikey, type: text, label: Key, default: shared-key}\n  - {name: pin, type: password, label: Pin, default: shared-pin}\n  - {name: username, type: text, label: User, default: guest}\n", 1)
	d, err := Read([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	if d.Settings[0].Default != "" || d.Settings[1].Default != "" || d.Settings[2].Default != "guest" {
		t.Errorf("the defaults are %+v", d.Settings[:3])
	}
	for name, test := range map[string]struct {
		site Site
		want string
	}{
		"nothing entered":                {Site{}, ""},
		"an empty key":                   {Site{Settings: map[string]string{"apikey": ""}}, ""},
		"both":                           {Site{Settings: map[string]string{"apikey": "own", "pin": "1234", "username": "me"}}, "own 1234"},
		"one that was a password before": {Site{Settings: map[string]string{"username": "me"}, SecretNames: []string{"username"}}, "me"},
	} {
		test.site.Definition = d
		var got []string
		for _, secret := range test.site.Secrets() {
			got = append(got, secret.Reveal())
		}
		if strings.Join(got, " ") != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
		for setting, value := range test.site.values(core.IndexerQuery{}) {
			if strings.Contains(value, "shared") {
				t.Errorf("%s: a request has %s in %s", name, value, setting)
			}
		}
	}
}

// A form shows the first choice when the file names none. So that is the default, and the
// search of a site that is stored already uses it too.
func TestSelectAlwaysHasAChoice(t *testing.T) {
	t.Parallel()
	for given, want := range map[string]string{"": "size", "default: created, ": "created", "default: CREATED, ": "size"} {
		const free = "  - {name: free, type: checkbox, label: Free only}\n"
		source := strings.Replace(fixture(t, "tracker"), free, free+"  - {name: sort, type: select, label: Sort, "+given+"options: {size: size, created: new}}\n", 1)
		d, err := Read([]byte(source))
		if err != nil {
			t.Fatal(err)
		}
		if got := (Site{Definition: d}).values(core.IndexerQuery{})["Config.sort"]; got != want {
			t.Errorf("with %q a request has %q, want %q", given, got, want)
		}
	}
}
