package standin

import (
	"fmt"
	"net/http"
	"strings"
	"sync"

	"golang.org/x/text/encoding/charmap"
)

// FormSitesPath has one site for each of FormSites, below its name.
const FormSitesPath = "/forms"

// FormCode is the code of an app that formcode takes at first.
const FormCode = "481516"

// FormSite is a site whose login form has to be read before it is filled in.
type FormSite struct {
	login, settings, encoding string
	page                      func(elsewhere string) string
	// sent is what has to arrive, besides the name and the password.
	sent map[string]string
	// Name and Password are what the site takes.
	Name, Password string
}

const (
	usualInputs = "  form: form#login\n  inputs: {username: \"{{ .Config.username }}\", password: \"{{ .Config.password }}\"}\n"
	usualFields = `<input name=username><input type=password name=password>`
)

func usualPage(text string) func(string) string { return func(string) string { return text } }

// FormSites are the kinds of login forms that the public definitions describe, by the ID of
// their definition.
var FormSites = map[string]FormSite{
	// The page gives a token and a box that is checked.
	"formhidden": {
		login: usualInputs, page: usualPage(`<form id=login action=take.php method=post><input type=hidden name=token value="t&amp;81">` +
			`<input type=checkbox name=keep value=1 checked><input type=checkbox name=public value=1>` + usualFields + `</form>`),
		sent: map[string]string{"token": "t&81", "keep": "1", "public": ""}, Name: "me", Password: SitePassword,
	},
	// The form is in a table, and its fields have names that change.
	"formtable": {
		login: "  form: form#login\n  selectors: true\n  inputs: {\"input[type=text]\": \"{{ .Config.username }}\", \"input[type=password]\": \"{{ .Config.password }}\"}\n",
		page:  usualPage(`<table><form id=login action=take.php method=post><tr><td><input type=text name=username><tr><td><input type=password name=password></form></table>`),
		Name:  "me", Password: SitePassword,
	},
	// A script has the token and sends the form to another address.
	"formscript": {
		login: "  submitpath: ajax/take.php\n" + usualInputs + "  selectorinputs: {key: {selector: \"script:contains(stKey)\", filters: [{name: regexp, args: \"stKey: '(.+?)'\"}]}}\n",
		page:  usualPage(`<script>var page = {stKey: 'k-81'}</script><form id=login>` + usualFields + `</form>`),
		sent:  map[string]string{"key": "k-81"}, Name: "me", Password: SitePassword,
	},
	// It is in windows-1251, and so are the name and the password.
	"formcyrillic": { //nolint:gosec // A password of the stand-in.
		login: usualInputs, encoding: "encoding: windows-1251\n",
		page: usualPage(`<form id=login action=take.php method=post><input type=hidden name=say value="Вход">` + usualFields + `</form>`),
		sent: map[string]string{"say": "Вход"}, Name: "Иван", Password: "пароль для теста",
	},
	// It also wants the code of an app.
	"formcode": {
		login:    strings.Replace(usualInputs, "password: \"{{ .Config.password }}\"", "password: \"{{ .Config.password }}\", code: \"{{ .Config.2facode }}\"", 1),
		settings: "  - {name: 2facode, type: text, label: 2FA code}\n",
		page:     usualPage(`<form id=login action=take.php method=post>` + usualFields + `<input name=code></form>`), Name: "me", Password: SitePassword,
	},
	// The form leads to another host.
	"formelsewhere": {login: usualInputs, page: func(elsewhere string) string {
		return `<form id=login action="` + elsewhere + `/take.php" method=post>` + usualFields + `</form>`
	}, Name: "me", Password: SitePassword},
}

func (s FormSite) definition(id string) string {
	return `# Written for the tests of Bloom.
id: ` + id + `
name: ` + id + `
type: private
` + s.encoding + `links: [https://` + id + `.invalid/]
settings:
  - {name: username, type: text, label: Username}
  - {name: password, type: password, label: Password}
` + s.settings + `caps:
  categorymappings: [{id: 1, cat: Movies}]
  modes: {search: [q]}
login:
  path: login.php
` + s.login + `  error: [{selector: div.wrong}]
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
}

// forms is the state of all these sites.
type forms struct {
	mu       sync.Mutex
	sessions map[string]int
	known    map[string]bool
	code     string
	// elsewhere is the address of the other host in formelsewhere.
	elsewhere string
	// isNew says that formhidden has its new login form.
	isNew bool
}

// EndFormLogin makes one of the sites forget its session. formcode takes this code from now on.
func (i *Indexer) EndFormLogin(id, code string) {
	i.forms.mu.Lock()
	defer i.forms.mu.Unlock()
	i.forms.known[id], i.forms.code = false, code
}

// LeadFormTo names the other host of formelsewhere.
func (i *Indexer) LeadFormTo(address string) {
	i.forms.mu.Lock()
	defer i.forms.mu.Unlock()
	i.forms.elsewhere = address
}

// NewLoginForm changes the login form of formhidden. Only the definition of PackNewForm finds it.
func (i *Indexer) NewLoginForm() {
	i.forms.mu.Lock()
	defer i.forms.mu.Unlock()
	i.forms.isNew = true
}

func addFormSites(mux *http.ServeMux, sites *Indexer) {
	f := &sites.forms
	f.sessions, f.known, f.code = map[string]int{}, map[string]bool{}, FormCode
	for id, site := range FormSites {
		path := FormSitesPath + "/" + id
		mux.HandleFunc("GET "+path+"/login.php", func(w http.ResponseWriter, _ *http.Request) {
			f.mu.Lock()
			page := site.page(f.elsewhere)
			if id == "formhidden" && f.isNew {
				page = strings.Replace(page, "id=login", "id=enter", 1)
			}
			f.mu.Unlock()
			w.Header().Set("Set-Cookie", "guest="+passwordSession+"guest; Path=/")
			writeText(w, "text/html", site.encode(page))
		})
		mux.HandleFunc("POST "+path+"/take.php", func(w http.ResponseWriter, r *http.Request) { f.signIn(w, r, id, site) })
		mux.HandleFunc("POST "+path+"/ajax/take.php", func(w http.ResponseWriter, r *http.Request) { f.signIn(w, r, id, site) })
		mux.HandleFunc("GET "+path+"/index.php", f.page(id, ""))
		mux.HandleFunc("GET "+path+"/list.php", f.page(id, `<table><tr><td><a href="get.php">Behind a form</a><td><i>1 GB</i></table>`))
	}
}

func (s FormSite) encode(text string) string {
	if s.encoding == "" {
		return text
	}
	encoded, err := charmap.Windows1251.NewEncoder().String(text)
	if err != nil {
		panic(err) // The text is in this file.
	}
	return encoded
}

func (f *forms) signIn(w http.ResponseWriter, r *http.Request, id string, site FormSite) {
	f.mu.Lock()
	defer f.mu.Unlock()
	guest, err := r.Cookie("guest")
	good := err == nil && guest.Value == passwordSession+"guest" && r.PostFormValue("username") == site.encode(site.Name) && r.PostFormValue("password") == site.encode(site.Password)
	for name, value := range site.sent {
		good = good && r.PostFormValue(name) == site.encode(value)
	}
	if site.settings != "" {
		good = good && r.PostFormValue("code") == f.code
		f.code = "" // It works once.
	}
	if !good {
		writeText(w, "text/html", `<div class=wrong>Wrong name or password.</div>`)
		return
	}
	f.sessions[id]++
	f.known[id] = true
	http.SetCookie(w, &http.Cookie{Name: "session", Value: fmt.Sprint(passwordSession, id, f.sessions[id]), Path: "/", HttpOnly: true}) //nolint:gosec // The stand-in has no HTTPS.
	http.Redirect(w, r, FormSitesPath+"/"+id+"/index.php", http.StatusSeeOther)
}

func (f *forms) page(id, text string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("session")
		f.mu.Lock()
		known := err == nil && f.known[id] && cookie.Value == fmt.Sprint(passwordSession, id, f.sessions[id])
		f.mu.Unlock()
		if !known {
			writeText(w, "text/html", "<p>Welcome, guest</p>")
			return
		}
		writeText(w, "text/html", `<a class=logout href="out.php">Sign out</a>`+text)
	}
}
