package standin

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// CookieSiteID is the definition of /cookies, which knows an account by the cookie of its
// browser. Like most of these sites, it shows the same empty page to everybody else.
const CookieSiteID = "cookiesite"

const cookieSiteDefinition = `# Written for the tests of Bloom.
id: cookiesite
name: Cookie site
type: private
language: en-US
links: [https://cookies.invalid/]
settings:
  - {name: cookie, type: text, label: Cookie}
  - {name: useragent, type: text, label: User-Agent}
caps:
  categorymappings: [{id: 1, cat: Movies}]
  modes: {search: [q]}
login:
  method: cookie
  inputs: {cookie: "{{ .Config.cookie }}"}
  test: {path: index.php, selector: a.logout}
search:
  paths: [{path: list.php}]
  headers: {User-Agent: ["{{ .Config.useragent }}"]}
  inputs: {q: "{{ .Keywords }}"}
  rows: {selector: "tr:has(a)"}
  fields:
    category: {text: 1}
    title: {selector: a}
    download: {selector: a, attribute: href}
    size: {selector: i}
`

// CookieSecret is in the cookie of each session. It has a character that is written another
// way in an address.
const CookieSecret = "stand-in-cookie=51c8"

// HasCookie finds the secret of a cookie in a text, as it is or as it is in an address.
func HasCookie(text string) bool {
	return strings.Contains(text, CookieSecret) || strings.Contains(strings.ToUpper(text), strings.ToUpper(url.QueryEscape(CookieSecret)))
}

// Cookie is the one of the session that /cookies knows now.
func (i *Indexer) Cookie() string {
	return fmt.Sprintf("uid=7; pass=%s%d", CookieSecret, i.session.Load())
}

// RotatingCookiePath is a site like /cookies that takes each cookie only once, and answers with
// the next one. RotatingCookie is the first.
const (
	RotatingCookiePath = "/rotating-cookies"
	RotatingCookie     = "uid=7; pass=" + CookieSecret + "-visit-0"
)

// RotatedCookie is the one that /rotating-cookies takes now.
func (i *Indexer) RotatedCookie() string {
	i.rotating.Lock()
	defer i.rotating.Unlock()
	return fmt.Sprintf("uid=7; pass=%s-visit-%d", CookieSecret, i.visit)
}

// VisitsWithOldCookie counts the calls of /rotating-cookies that did not have the last one.
func (i *Indexer) VisitsWithOldCookie() int64 { return i.oldVisits.Load() }

func (i *Indexer) rotate(w http.ResponseWriter, r *http.Request) bool {
	i.rotating.Lock()
	defer i.rotating.Unlock()
	if r.Header.Get("Cookie") != fmt.Sprintf("uid=7; pass=%s-visit-%d", CookieSecret, i.visit) {
		i.oldVisits.Add(1)
		return false
	}
	i.visit++
	w.Header().Set("Set-Cookie", fmt.Sprintf("pass=%s-visit-%d; Path=/; HttpOnly", CookieSecret, i.visit))
	return true
}

// EndSession makes the site forget its session. Cookie is another one afterwards.
func (i *Indexer) EndSession() { i.session.Add(1) }

func addCookieSite(mux *http.ServeMux, sites *Indexer) {
	page := func(text string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			known := text
			if r.Header.Get("Cookie") != sites.Cookie() || r.UserAgent() != "A browser" {
				known = `<p>Welcome, guest. <a href="login.php">Sign in</a></p>`
			}
			writeText(w, "text/html", known)
		}
	}
	mux.HandleFunc("GET /cookies/index.php", page(`<a class=logout href="out.php">Sign out</a>`))
	mux.HandleFunc("GET /cookies/list.php", func(w http.ResponseWriter, r *http.Request) {
		// One link leads to another host, with the secret in it.
		page(`<table><tr><td><a href="get.php">Release</a><td><i>1 GB</i>`+
			`<tr><td><a href="https://elsewhere.example.com/?p=`+url.QueryEscape(CookieSecret)+strconv.FormatInt(sites.session.Load(), 10)+`">Elsewhere</a><td><i>1 GB</i></table>`)(w, r)
	})
	mux.HandleFunc("GET "+RotatingCookiePath+"/", func(w http.ResponseWriter, r *http.Request) {
		if !sites.rotate(w, r) {
			writeText(w, "text/html", "<p>Welcome, guest</p>")
			return
		}
		writeText(w, "text/html", `<a class=logout href="out.php">Sign out</a><table><tr><td><a href="get.php">Rotating</a><td><i>1 GB</i></table>`)
	})
	mux.HandleFunc("GET /cookies/get.php", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != sites.Cookie() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		writeText(w, "application/x-bittorrent", Torrent)
	})
}
