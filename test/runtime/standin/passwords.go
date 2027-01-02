package standin

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// PasswordSiteID is the definition of /passwords, which takes a name and a password. Like many
// sites, it has the form for them in the head of each page.
const PasswordSiteID = "passwordsite"

//nolint:gosec // It has the names of the fields, and no password.
const passwordSiteDefinition = `# Written for the tests of Bloom.
id: passwordsite
name: Password site
type: private
language: en-US
links: [https://passwords.invalid/]
settings:
  - {name: username, type: text, label: Username}
  - {name: password, type: password, label: Password}
caps:
  categorymappings: [{id: 1, cat: Movies}]
  modes: {search: [q]}
login:
  path: takelogin.php
  method: post
  inputs: {username: "{{ .Config.username }}", password: "{{ .Config.password }}", returnto: ""}
  error: [{selector: div.wrong}]
  test: {path: index.php, selector: a.logout}
search:
  paths: [{path: list.php}]
  inputs: {q: "{{ .Keywords }}"}
  rows: {selector: "tr:has(a)"}
  fields:
    category: {text: 1}
    title: {selector: a}
    download: {selector: a, attribute: href}
    size: {selector: i}
`

const (
	// PasswordSitePath is where the site is.
	PasswordSitePath = "/passwords"
	// SitePassword is what it takes at first. It has characters that are written another way in
	// a form, in an address, and in JSON.
	SitePassword = "stand-in password&4e"
	// passwordSession is in each session of the site.
	passwordSession = "stand-in-session-77c1-"
)

// HasLogin finds the password, or a session that it gave, in a text.
func HasLogin(text string) bool {
	upper := strings.ToUpper(text)
	for _, form := range []string{SitePassword, url.QueryEscape(SitePassword), url.PathEscape(SitePassword), strings.ReplaceAll(SitePassword, "&", `\u0026`), passwordSession} {
		if strings.Contains(upper, strings.ToUpper(form)) {
			return true
		}
	}
	return false
}

// passwords is the state of the site.
type passwords struct {
	mu       sync.Mutex
	password string
	session  int
	known    bool
	// slow is how long a path takes to answer.
	slow map[string]time.Duration
}

// EndLogin makes /passwords forget its session, and take this password from now on.
func (i *Indexer) EndLogin(password string) {
	i.passwords.mu.Lock()
	defer i.passwords.mu.Unlock()
	i.passwords.known, i.passwords.password = false, password
}

// SlowLogin makes one page of /passwords take this time to answer: /takelogin.php, or another
// one for a signed-in person.
func (i *Indexer) SlowLogin(page string, takes time.Duration) {
	i.passwords.mu.Lock()
	defer i.passwords.mu.Unlock()
	i.passwords.slow = map[string]time.Duration{page: takes}
}

// takes waits as long as the page needs. It returns false when the caller is gone.
func (p *passwords) takes(r *http.Request) bool {
	p.mu.Lock()
	wait := p.slow[strings.TrimPrefix(r.URL.Path, PasswordSitePath)]
	p.mu.Unlock()
	select {
	case <-time.After(wait):
		return true
	case <-r.Context().Done():
		return false
	}
}

func (p *passwords) signIn(w http.ResponseWriter, r *http.Request) {
	if !p.takes(r) {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.PostFormValue("username") != "me" || r.PostFormValue("password") != p.password {
		writeText(w, "text/html", loginHead+`<div class=wrong>Wrong name or password.</div>`)
		return
	}
	p.session, p.known = p.session+1, true
	http.SetCookie(w, &http.Cookie{Name: "session", Value: fmt.Sprint(passwordSession, p.session), Path: "/", HttpOnly: true}) //nolint:gosec // The stand-in has no HTTPS.
	http.Redirect(w, r, PasswordSitePath+"/index.php", http.StatusFound)
}

const loginHead = `<form action=takelogin.php method=post><input name=username><input type=password name=password></form>`

func (p *passwords) page(text string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("session")
		p.mu.Lock()
		known := err == nil && p.known && cookie.Value == fmt.Sprint(passwordSession, p.session)
		p.mu.Unlock()
		if !known {
			writeText(w, "text/html", loginHead+"<p>Welcome, guest</p>")
			return
		}
		if !p.takes(r) {
			return
		}
		writeText(w, "text/html", loginHead+`<a class=logout href="out.php">Sign out</a>`+text)
	}
}

func addPasswordSite(mux *http.ServeMux, sites *Indexer) {
	p := &sites.passwords
	p.password = SitePassword
	mux.HandleFunc("POST "+PasswordSitePath+"/takelogin.php", p.signIn)
	mux.HandleFunc("GET "+PasswordSitePath+"/index.php", p.page(""))
	mux.HandleFunc("GET "+PasswordSitePath+"/list.php", p.page(`<table><tr><td><a href="get.php">Behind a password</a><td><i>1 GB</i></table>`))
}
