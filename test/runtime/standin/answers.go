package standin

import (
	"net/http"
	"strings"
	"time"
)

// AnswerSitesPath has one site for each of AnswerSites, below its name.
const AnswerSitesPath = "/answers"

// AnswerSite is a site whose search answers in XML or JSON, with a login that the other sites
// of these tests have only beside another kind of answer.
type AnswerSite struct {
	// Right and Wrong are what an operator enters, and Reason is what a wrong login gets.
	Right, Wrong map[string]string
	Reason       string
	// Want has each result: its title, size, date, and first category.
	Want []string

	settings, login, search string
	list                    string
	// knows says whether a call comes from the account.
	knows func(*http.Request) bool
}

const (
	answerFeed = `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:site="https://site.invalid/feed"><channel><title>New</title>` +
		`<item><title>A Film &amp; More</title><pubDate>Fri, 01 Jan 2027 00:30:00 +0100</pubDate><enclosure url="get?{key}n=1" length="1610612736"/><site:attr name="kind" value="1"/></item>` +
		`<item><title>A Show</title><pubDate>Thu, 31 Dec 2026 12:00:00 +0000</pubDate><enclosure url="get?{key}n=2" length="734003200"/><site:attr name="kind" value="2"/></item></channel></rss>`
	feedFields = `  rows: {selector: rss > channel > item}
  fields:
    category: {selector: "[name=kind]", attribute: value}
    title: {selector: title}
    download: {selector: enclosure, attribute: url}
    date: {selector: pubDate, filters: [{name: dateparse, args: "ddd, dd MMM yyyy HH:mm:ss zzz"}]}
    size: {selector: enclosure, attribute: length}
`
	answerList = `{"total":2,"found":{"rows":[{"kind":{"id":1},"name":"A Film & More","added":1798759800,"bytes":1610612736,"id":1},` +
		`{"kind":{"id":2},"name":"A Show","added":1798718400,"bytes":"700 MB","id":2}]}}`
	listFields = `  rows: {selector: found.rows, count: {selector: total}}
  fields:
    category: {selector: kind.id}
    title: {selector: name}
    _id: {selector: id}
    download: {text: "get?n={{ .Result._id }}"}
    date: {selector: added}
    size: {selector: bytes}
`
)

var answerResults = []string{"A Film & More|1610612736|2026-12-31T23:30:00Z|2000", "A Show|734003200|2026-12-31T12:00:00Z|5000"}

// AnswerSites are the sites below /answers/, by the ID of their definition.
var AnswerSites = map[string]AnswerSite{
	"xmlkey": {
		Right: map[string]string{"apikey": IndexerKey}, Wrong: map[string]string{"apikey": "of-somebody-else"}, Reason: "unauthorized", Want: answerResults,
		settings: "settings:\n  - {name: apikey, type: text, label: API key}\n",
		login:    "login:\n  path: user\n  method: get\n  inputs: {apikey: \"{{ .Config.apikey }}\"}\n  error: [{selector: \"error[code]\"}]\n",
		search:   "  paths: [{path: list, response: {type: xml}}]\n  inputs: {apikey: \"{{ .Config.apikey }}\", q: \"{{ .Keywords }}\"}\n" + feedFields,
		list:     strings.ReplaceAll(answerFeed, "{key}", "apikey="+encodedIndexerKey+"&amp;"),
		knows:    func(r *http.Request) bool { return r.URL.Query().Get("apikey") == IndexerKey },
	},
	"xmlopen": {
		Want:   answerResults,
		search: "  paths: [{path: list, response: {type: xml}}]\n  inputs: {q: \"{{ .Keywords }}\"}\n" + feedFields,
		list:   strings.ReplaceAll(answerFeed, "{key}", ""),
		knows:  func(*http.Request) bool { return true },
	},
	"jsoncookie": {
		Right: map[string]string{"cookie": "uid=7; pass=" + CookieSecret}, Wrong: map[string]string{"cookie": "uid=7; pass=of-somebody-else"}, Reason: "needs_cookie", Want: answerResults,
		settings: "settings:\n  - {name: cookie, type: text, label: Cookie}\n",
		login:    "login:\n  method: cookie\n  inputs: {cookie: \"{{ .Config.cookie }}\"}\n  test: {path: user, selector: a.logout}\n",
		search:   "  paths: [{path: list, response: {type: json}}]\n  inputs: {q: \"{{ .Keywords }}\"}\n" + listFields,
		list:     answerList,
		knows:    func(r *http.Request) bool { return r.Header.Get("Cookie") == "uid=7; pass="+CookieSecret },
	},
	"jsonform": {
		Right: map[string]string{"username": "me", "password": SitePassword}, Wrong: map[string]string{"username": "me", "password": "of somebody else"}, Reason: "login_refused", Want: answerResults,
		settings: "settings:\n  - {name: username, type: text, label: Username}\n  - {name: password, type: password, label: Password}\n",
		login:    "login:\n  path: login\n  method: form\n" + usualInputs + "  error: [{selector: div.wrong}]\n  test: {path: user, selector: a.logout}\n",
		search:   "  paths: [{path: list, response: {type: json}}]\n  inputs: {q: \"{{ .Keywords }}\"}\n" + listFields,
		list:     answerList,
		knows: func(r *http.Request) bool {
			cookie, err := r.Cookie("session")
			return err == nil && cookie.Value == passwordSession+"json"
		},
	},
}

func (s AnswerSite) definition(id string) string {
	kind := "private"
	if s.login == "" {
		kind = "public"
	}
	return `# Written for the tests of Bloom.
id: ` + id + `
name: Answers ` + id + `
type: ` + kind + `
language: en-US
links: [https://` + id + `.invalid/]
` + s.settings + `caps:
  categorymappings: [{id: 1, cat: Movies}, {id: 2, cat: TV}]
  modes: {search: [q]}
` + s.login + "search:\n" + s.search
}

// PackAnswerSites returns an archive with the definitions of AnswerSites.
func PackAnswerSites() ([]byte, error) {
	files := map[string][]byte{}
	for id, site := range AnswerSites {
		files[id] = []byte(site.definition(id))
	}
	return packSites(time.Time{}, files)
}

// addAnswerSites gives each site its page of the account, its list, its files, and its login.
func addAnswerSites(mux *http.ServeMux) {
	for id, site := range AnswerSites {
		path := AnswerSitesPath + "/" + id
		mux.HandleFunc("GET "+path+"/user", site.answer("text/html", `<a class=logout href="out">Sign out</a>`))
		mux.HandleFunc("GET "+path+"/get", site.answer("application/x-bittorrent", Torrent))
		mux.HandleFunc("GET "+path+"/list", func(w http.ResponseWriter, r *http.Request) {
			list := site.list
			if r.URL.Query().Get("q") == NewLook {
				list = strings.NewReplacer("item>", "entry>", `"rows"`, `"lines"`).Replace(list)
			}
			site.answer("text/plain", list)(w, r) // Many of these sites give no better type.
		})
		mux.HandleFunc("GET "+path+"/login", func(w http.ResponseWriter, _ *http.Request) {
			writeText(w, "text/html", `<form id=login action=login method=post>`+usualFields+`</form>`)
		})
		mux.HandleFunc("POST "+path+"/login", func(w http.ResponseWriter, r *http.Request) {
			if r.PostFormValue("username") != site.Right["username"] || r.PostFormValue("password") != site.Right["password"] {
				writeText(w, "text/html", `<div class=wrong>Wrong name or password.</div>`)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: passwordSession + "json", Path: "/", HttpOnly: true}) //nolint:gosec // The stand-in has no HTTPS.
			http.Redirect(w, r, path+"/user", http.StatusSeeOther)
		})
	}
}

// answer is for the account. Everybody else gets what these sites say to a guest.
func (s AnswerSite) answer(kind, text string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case s.knows(r):
			writeText(w, kind, text)
		case s.Reason == "unauthorized":
			writeText(w, "text/xml", `<?xml version="1.0"?><error code="100" description="Wrong key"/>`)
		default:
			writeText(w, "text/html", "<p>Welcome, guest</p>")
		}
	}
}
