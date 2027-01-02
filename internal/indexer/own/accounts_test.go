package own

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

func accountOf(about *definition.Definition) account {
	return account{address: "https://site.test/", about: definition.Site{Definition: about}}
}

// The calls and the answers of the sites that take a name and a password. How Bloom signs in
// there has its own tests.
func TestGazellesByAccount(t *testing.T) {
	const group = `{"status":"success","response":{"results":[{"groupId":3,"groupName":"Name","groupYear":2009,"torrents":[{"torrentId":7,"fileName":"A.film.2009.1080p &amp; more","time":"2027-01-02 03:04:05","size":1500,"seeders":5,"leechers":2}]}]}}`
	const single = `{"status":"success","response":{"results":[{"groupId":3,"torrentId":7,"groupName":"A.show.S01E02.720p","category":"TvHD","groupTime":"1798859045","size":1500,"seeders":5,"leechers":2}]}}`
	for name, want := range map[string]struct {
		query      core.IndexerQuery
		call       string
		answer     string
		title      string
		published  time.Time
		categories []int
	}{
		"AlphaRatio": {
			core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "0123456"},
			"ajax.php?action=browse&order_by=time&order_way=desc&taglist=tt0123456",
			single, "A.show.S01E02.720p", time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC),
			[]int{5000},
		},
		"BrokenStones": {
			core.IndexerQuery{Text: "an.app 2"},
			"ajax.php?action=browse&order_by=time&order_way=desc&searchstr=an+app+2",
			group, "Name (2009)", time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC),
			[]int{4000},
		},
		"DICMusic": {
			core.IndexerQuery{Text: "a band", Categories: []int{3000}},
			"ajax.php?action=browse&filter_cat%5B1%5D=1&order_by=time&order_way=desc&searchstr=a+band",
			group, "Name (2009)", time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC),
			[]int{3000},
		},
		"GreatPosterWall": {
			core.IndexerQuery{Mode: core.IndexerSearchMovie, IMDbID: "tt0123456"},
			"ajax.php?action=browse&order_by=time&order_way=desc&searchstr=tt0123456",
			group, "A.film.2009.1080p & more", time.Date(2027, 1, 1, 19, 4, 5, 0, time.UTC),
			[]int{2000},
		},
	} {
		one := sites[strings.ToLower(name)]
		a := accountOf(&one.about)
		if calls := one.speaks.search(a, want.query); len(calls) != 1 || calls[0].url != "https://site.test/"+want.call {
			t.Errorf("%s calls %+v, want %s", name, calls, want.call)
		}
		found, err := one.speaks.read(a, []byte(want.answer))
		if err != nil || len(found.releases) != 1 {
			t.Errorf("%s: %+v, %v", name, found, err)
			continue
		}
		release := found.releases[0]
		if release.Title != want.title || !release.PublishedAt.Equal(want.published) || !slices.Equal(release.Categories, want.categories) || release.Link.Reveal() != "https://site.test/torrents.php?action=download&id=7" {
			t.Errorf("%s: %+v with %s", name, release, release.Link.Reveal())
		}
	}
	show := core.IndexerQuery{Mode: core.IndexerSearchSeries, Text: "a show", Season: new(1), Episode: "2"}
	if calls := alphaRatio.speaks.search(accountOf(&alphaRatio.about), show); calls[0].url != "https://site.test/ajax.php?action=browse&order_by=time&order_way=desc&searchstr=a+show+S01E02" {
		t.Errorf("an episode: %s", calls[0].url)
	}
}

// loginForm is the page for somebody whom the site does not know.
const loginForm = `<html><form id="loginform" action="login.php"><input name="username"><input type="password" name="password"></form></html>`

// byAccount is a site of the family with a session, or with the cookie of a browser.
func byAccount(login string, category int, stranger core.IndexerErrorKind) known {
	return known{
		login: login + " Bloom",
		searches: map[string]search{
			"what is new": {core.IndexerQuery{Mode: core.IndexerSearchText}, []string{"/ajax.php?action=browse&order_by=time&order_way=desc"}},
			"a text":      {core.IndexerQuery{Mode: core.IndexerSearchText, Text: "a name"}, []string{"/ajax.php?action=browse&order_by=time&order_way=desc&searchstr=a+name"}},
		},
		answer: `{"status":"success","response":{"results":[{"groupId":3,"groupName":"","torrents":[]},{"groupId":3,"groupName":"Name &amp; more","torrents":[{"torrentId":7,"fileName":"Name &amp; more","size":1500,"seeders":5,"leechers":2}]}]}}`,
		empty:  `{"status":"success","response":{"results":[]}}`,
		file:   "/torrents.php?action=download&id=7",
		unknown: []string{
			`{"status":"success","response":{}}`, `{"status":"success","response":[]}`, `{"response":{"results":[]}}`, `{"status":"success","response":{"results":[{"x":1},4]}}`, `[]`,
		},
		result: core.IndexerRelease{
			Title: "Name & more", ID: core.NewSecretText("http://site.test/torrents.php?id=3&torrentid=7"), Link: core.NewSecretText("http://site.test/torrents.php?action=download&id=7"),
			Size: 1500, Categories: []int{category}, Seeders: new(5), Peers: new(7),
		},
		stranger: stranger,
	}
}

// siteWithLogin is a site that takes one password, and knows one session at a time.
type siteWithLogin struct {
	after    http.HandlerFunc // In place of the answer to the password.
	search   http.HandlerFunc // In place of the answer to a search, for an account.
	look     http.HandlerFunc
	form     string // The page for strangers, when it is not loginForm.
	sessions int
}

func (s *siteWithLogin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && s.after != nil:
		s.after(w, r)
	case r.Method == http.MethodPost:
		s.sessions++
		http.SetCookie(w, &http.Cookie{Name: "session", Value: fmt.Sprintf("a-long-session-%d", s.sessions), Path: "/"})
		w.Header().Set("Location", "/index.php")
		w.WriteHeader(http.StatusFound)
	case r.URL.Path == "/index.php":
		write(w, `<a href="logout.php">Sign out</a>`)
	case r.URL.Path == "/login.php":
		write(w, cmp.Or(s.form, loginForm))
	case !strings.Contains(r.Header.Get("Cookie"), fmt.Sprintf("session=a-long-session-%d", s.sessions)) || s.sessions == 0:
		w.Header().Set("Location", "login.php")
		w.WriteHeader(http.StatusFound)
	case r.URL.Query().Get("action") == "index" && s.look != nil:
		s.look(w, r)
	case r.URL.Query().Get("action") == "index":
		write(w, `{"status":"success","response":{"username":"somebody"}}`)
	case r.URL.Query().Get("action") == "download":
		write(w, torrent)
	case s.search != nil:
		s.search(w, r)
	default:
		write(w, `{"status":"success","response":{"results":[]}}`)
	}
}

func signedOutClient(t *testing.T, site *siteWithLogin) (*Client, *world) {
	t.Helper()
	w := newWorld(t, site.ServeHTTP)
	client := newClient(t, w, "alpharatio")
	if err := client.UseSession(nil); err != nil {
		t.Fatal(err)
	}
	return client, w
}

// SD-3: without a session, no call is made. After the sign-in, the session goes along with each
// call, also in another process. When the site forgets it, a search and a file say so.
func TestSD3SessionForAPassword(t *testing.T) {
	site := &siteWithLogin{}
	client, w := signedOutClient(t, site)
	link := knownSites["alpharatio"].result.Link
	if _, err := client.Search(t.Context(), core.IndexerQuery{}); kindOf(err) != core.IndexerSignedOut {
		t.Errorf("a search without a session: %v", err)
	}
	if _, err := client.Fetch(t.Context(), link); kindOf(err) != core.IndexerSignedOut || len(w.took()) != 0 {
		t.Errorf("a file without a session: %v", err)
	}
	if sent, err := client.SignIn(t.Context()); err != nil || !sent {
		t.Fatalf("the sign-in: %t, %v", sent, err)
	}
	if calls := w.took(); len(calls) != 3 || !strings.HasPrefix(calls[0], "POST site.test/login.php ") || !strings.HasSuffix(calls[0], "keeplogged=1&password="+siteKey+"&username=somebody") ||
		!strings.Contains(calls[1], "/index.php session=") || !strings.Contains(calls[2], "/ajax.php?action=index session=") {
		t.Errorf("the sign-in made the calls %q", calls)
	}
	text, changed, err := client.Session()
	if err != nil || !changed || !client.HoldsSecret("x a-long-session-1") {
		t.Fatalf("the session: %q, %t, %v", text, changed, err)
	}
	other := newClient(t, w, "alpharatio")
	if err := other.UseSession(text); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Search(t.Context(), core.IndexerQuery{}); err != nil {
		t.Errorf("a search in the session: %v", err)
	}
	if file, err := other.Fetch(t.Context(), link); err != nil || string(file.Data) != torrent {
		t.Errorf("a file in the session: %v", err)
	}
	site.sessions++ // The site has forgotten it.
	if _, err := other.Search(t.Context(), core.IndexerQuery{}); kindOf(err) != core.IndexerSignedOut {
		t.Errorf("a search after the session: %v", err)
	}
	if _, err := other.Fetch(t.Context(), link); kindOf(err) != core.IndexerSignedOut {
		t.Errorf("a file after the session: %v", err)
	}
	site.form = "You are banned for 6 hours" // The address of the page says enough.
	if _, err := other.Search(t.Context(), core.IndexerQuery{}); kindOf(err) != core.IndexerSignedOut {
		t.Errorf("a search that ends at another page for strangers: %v", err)
	}
	if err := client.UseSession([]byte("{")); err == nil || strings.Contains(err.Error(), "{") {
		t.Errorf("an unreadable session: %v", err)
	}
}

// SD-4: only the form in the answer is a refusal. Everything else that is no account is unclear,
// and a wait of the site comes first. No session stays.
func TestSD4AnswersToAPassword(t *testing.T) {
	waits := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "90")
		write(w, loginForm)
	}
	for name, test := range map[string]struct {
		site *siteWithLogin
		kind core.IndexerErrorKind
		wait time.Duration
	}{
		"the form again":         {&siteWithLogin{after: says(http.StatusOK, loginForm)}, core.IndexerLoginRefused, 0},
		"the form with a 403":    {&siteWithLogin{after: says(http.StatusForbidden, loginForm)}, core.IndexerLoginRefused, 0},
		"a ban without a form":   {&siteWithLogin{after: says(http.StatusOK, "You are banned for 6 hours")}, core.IndexerLoginUnclear, 0},
		"a question":             {&siteWithLogin{after: says(http.StatusOK, `<input name="2fa">`)}, core.IndexerLoginUnclear, 0},
		"an error":               {&siteWithLogin{after: says(http.StatusBadGateway, loginForm)}, core.IndexerLoginUnclear, 0},
		"a limit":                {&siteWithLogin{after: says(http.StatusTooManyRequests, "")}, core.IndexerLimited, 0},
		"a wait":                 {&siteWithLogin{after: waits}, core.IndexerLimited, 90 * time.Second},
		"a look without success": {&siteWithLogin{look: says(http.StatusOK, `{"status":"failure"}`)}, core.IndexerLoginUnclear, 0},
		"a look with a wait":     {&siteWithLogin{look: waits}, core.IndexerLimited, 90 * time.Second},
		"a look that fails":      {&siteWithLogin{look: says(http.StatusBadGateway, "")}, core.IndexerLoginUnclear, 0},
	} {
		client, w := signedOutClient(t, test.site)
		sent, err := client.SignIn(t.Context())
		failed, _ := errors.AsType[*core.IndexerError](err)
		if !sent || failed == nil || failed.Kind != test.kind || failed.RetryAfter != test.wait || strings.Contains(fmt.Sprintf("%+v", failed), siteKey) {
			t.Errorf("%s: sent %t, %v", name, sent, err)
		}
		if text, _, err := client.Session(); err != nil || len(text) != 0 {
			t.Errorf("%s: the session %q stays, %v", name, text, err)
		}
		passwords := 0
		for _, call := range w.took() {
			passwords += strings.Count(call, "POST ")
		}
		if passwords != 1 {
			t.Errorf("%s: the site got the password %d times", name, passwords)
		}
	}
}

// Without a name or a password, the site gets nothing.
func TestSignInWithoutAPassword(t *testing.T) {
	client, w := signedOutClient(t, &siteWithLogin{})
	for _, name := range []string{"username", "password"} {
		client.account.values = map[string]string{"username": "somebody", "password": siteKey, name: ""}
		if sent, err := client.SignIn(t.Context()); sent || kindOf(err) != core.IndexerMissingCredentials || len(w.took()) != 0 {
			t.Errorf("without the %s: %t, %v", name, sent, err)
		}
	}
}

// A login that never arrives is not sent, and the password goes to no other host.
func TestSD5PasswordStaysAtTheSite(t *testing.T) {
	w := newWorld(t, (&siteWithLogin{}).ServeHTTP)
	w.server.Close()
	client := newClient(t, w, "brokenstones")
	if sent, err := client.SignIn(t.Context()); sent || kindOf(err) != core.IndexerUnavailable {
		t.Errorf("nobody answers: %t, %v", sent, err)
	}
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		site := &siteWithLogin{after: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "http://files.test/login.php")
			w.WriteHeader(status)
		}}
		client, w := signedOutClient(t, site)
		sent, err := client.SignIn(t.Context())
		if calls := w.took(); !sent || kindOf(err) != core.IndexerLoginUnclear || len(calls) != 1 {
			t.Errorf("a redirect with %d: %t, %v, calls %q", status, sent, err, calls)
		}
	}
}

// A file can be at another host that the operator allowed. What that one refuses says nothing
// about the session at the site, so no password goes out for it.
func TestAnotherHostEndsNoSession(t *testing.T) {
	for name, there := range map[string]http.HandlerFunc{"a 403": says(http.StatusForbidden, "no"), "a 401": says(http.StatusUnauthorized, "no"), "a form": says(http.StatusOK, loginForm)} {
		w := newWorld(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Host == "files.test" {
				there(w, r)
				return
			}
			w.Header().Set("Location", "http://files.test/login.php")
			w.WriteHeader(http.StatusFound)
		})
		_, err := newClient(t, w, "alpharatio", "files.test").Fetch(t.Context(), knownSites["alpharatio"].result.Link)
		if kind := kindOf(err); kind == "" || kind == core.IndexerSignedOut {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// After the password, a site can lead to another host that the operator allowed. What that one
// says is no answer to the login: it gives no token, and refuses nothing.
func TestAnotherHostAnswersNoLogin(t *testing.T) {
	for id, there := range map[string]string{"avistaz": `{"token":"a-token-of-another-host"}`, "alpharatio": loginForm} {
		w := newWorld(t, leadsTo(says(http.StatusOK, there)))
		client := newClient(t, w, id, "files.test")
		sent, err := client.SignIn(t.Context())
		if text, _, _ := client.Session(); !sent || kindOf(err) != core.IndexerLoginUnclear || len(text) != 0 { //nolint:errcheck // An error comes without a text.
			t.Errorf("%s: %t, %v, the session %q", id, sent, err, text)
		}
	}
}

// leadsTo is a site that leads each call to another host.
func leadsTo(there http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "files.test" {
			there(w, r)
			return
		}
		w.Header().Set("Location", "http://files.test/login.php")
		w.WriteHeader(http.StatusFound)
	}
}

// Another host can stand before a search too, such as a mirror or a check. Its page knows no
// account, and that says nothing about the cookie or the session at the site.
func TestAnotherHostAsksForNoCookie(t *testing.T) {
	for _, id := range []string{"iptorrents", "greatposterwall", "alpharatio"} {
		for _, page := range []string{loginForm, "<html>Wait a moment</html>", `{"status":"failure","error":"bad credentials"}`} {
			client := newClient(t, newWorld(t, leadsTo(says(http.StatusOK, page))), id, "files.test")
			if _, err := client.Search(t.Context(), core.IndexerQuery{}); kindOf(err) != core.IndexerUnknownAnswer {
				t.Errorf("%s, %s: %v", id, page, err)
			}
		}
	}
}

// The time of a group is a number or a date. A date is in the zone of the site.
func TestTimeOfAGroup(t *testing.T) {
	for id, hour := range map[string]int{"alpharatio": 3, "greatposterwall": -5} {
		for text, want := range map[string]time.Time{
			`"1798859045"`: time.Unix(1798859045, 0).UTC(), `"2027-01-02 03:04:05"`: time.Date(2027, 1, 2, hour, 4, 5, 0, time.UTC), `"yesterday"`: {}, `""`: {},
		} {
			answer := `{"status":"success","response":{"results":[{"groupId":3,"groupName":"Name","groupTime":` + text + `,"torrents":[{"torrentId":7,"fileName":"Name"}]}]}}`
			found, err := sites[id].speaks.read(accountOf(new(sites[id].about)), []byte(answer))
			if err != nil || len(found.releases) != 1 || !found.releases[0].PublishedAt.Equal(want) {
				t.Errorf("%s, %s: %+v, %v", id, text, found, err)
			}
		}
	}
}

// Somebody can enter the cookie of a browser in place of a name and a password. The site can
// change it, and there is one way back to what was entered.
func TestCookieInPlaceOfAPassword(t *testing.T) {
	for _, id := range []string{"greatposterwall", "iptorrents"} {
		empty := knownSites[id].empty
		renews := func(w http.ResponseWriter, _ *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "a-renewed-session", Path: "/"})
			write(w, empty)
		}
		client := newClient(t, newWorld(t, renews), id)
		if client.SignsIn() || !client.KeepsSession() || client.BeginAgain() {
			t.Error("with a cookie, it signs in, keeps no session, or begins again before a change")
		}
		if _, err := client.Search(t.Context(), core.IndexerQuery{}); err != nil {
			t.Fatal(err)
		}
		text, changed, err := client.Session()
		if err != nil || !changed || !strings.Contains(string(text), "a-renewed-session") {
			t.Errorf("the renewed cookie: %q, %t, %v", text, changed, err)
		}
		if !client.BeginAgain() || client.BeginAgain() {
			t.Error("the way back is there once")
		}
		if text, changed, err := client.Session(); err != nil || !changed || len(text) != 0 {
			t.Errorf("after the way back: %q, %t, %v", text, changed, err)
		}
		if _, err := client.Search(t.Context(), core.IndexerQuery{}); err != nil || client.BeginAgain() {
			t.Errorf("after the site has renewed it again, there is a second way back, %v", err)
		}
		stays := newClient(t, newWorld(t, renews), id)
		stays.StayInSession()
		if _, err := stays.Search(t.Context(), core.IndexerQuery{}); err != nil || stays.BeginAgain() {
			t.Errorf("a try ends the session, %v", err)
		}
	}
}

// A session stays while the site gets the same name and password.
func TestSameLogin(t *testing.T) {
	client := newClient(t, newWorld(t, says(http.StatusOK, "")), "alpharatio")
	for name, test := range map[string]struct {
		values map[string]string
		want   bool
	}{
		"the same":           {map[string]string{"username": "somebody", "password": siteKey}, true},
		"another setting":    {map[string]string{"username": "somebody", "password": siteKey, "gone": "x"}, true},
		"another name":       {map[string]string{"username": "nobody", "password": siteKey}, false},
		"another password":   {map[string]string{"username": "somebody", "password": "x"}, false},
		"a cookie before it": {map[string]string{"username": "somebody", "password": siteKey, "cookie": "session=x"}, false},
		"nothing":            {nil, false},
	} {
		if got := client.SameLogin(test.values); got != test.want {
			t.Errorf("%s: %t", name, got)
		}
	}
}
