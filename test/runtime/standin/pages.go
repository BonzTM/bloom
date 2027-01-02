package standin

import (
	"net/http"
	"strings"
	"sync/atomic"
)

// PageSite is a site without an API that everybody can read. Each has its own way to show a
// list, as real sites do.
type PageSite struct {
	// Rest is the part of its definition after the path of the search.
	Rest string
	// Encoding is the one of its page. It is empty for UTF-8.
	Encoding string
	Page     string
	// Want has each result: its title, size, date, and first category.
	Want []string
}

func (p PageSite) definition(id string) string {
	encoding := ""
	if p.Encoding != "" {
		encoding = "encoding: " + p.Encoding + "\n"
	}
	return `# Written for the tests of Bloom.
id: ` + id + `
name: Pages ` + id + `
type: public
language: en-US
` + encoding + `links: [https://` + id + `.invalid/]
caps:
  categorymappings: [{id: 1, cat: Movies}, {id: 2, cat: TV}]
  modes: {search: [q]}
search:
  paths:
    - path: forum/list.php
  inputs: {q: "{{ .Keywords }}"}
` + p.Rest
}

// PageSites are the sites below /pages/, by the ID of their definition.
var PageSites = map[string]PageSite{
	"pagetable": {
		Rest: `  rows:
    selector: table.list > tbody > tr:has(a[href^="get.php"]):not(:contains("Nuked"))
  fields:
    category: {selector: "a[href^=\"?cat=\"]", attribute: href, filters: [{name: querystring, args: cat}]}
    title: {selector: a.name, remove: span}
    download: {selector: "a[href^=\"get.php\"]", attribute: href}
    date: {selector: "td:nth-child(3)", filters: [{name: append, args: " +01:00"}, {name: dateparse, args: "dd.MM.yyyy HH:mm zzz"}]}
    size: {selector: "td:nth-last-child(1)"}
`,
		Page: `<!doctype html><title>List</title><table class=list><tr><th>Kind<th>Name<th>Added<th>Size` +
			`<tr><td><a href="?cat=1">M</a><td><a class=name href="show.php?id=1"><span>new</span> A Film &amp; More</a> <a href="get.php?name=torrent">get</a><td>01.01.2027 00:30<td>1,5 GB` +
			`<tr><td><a href="?cat=2">T</a><td><a class=name href="show.php?id=2">nuked, a Show</a> <a href="get.php?name=torrent">get</a><td>31.12.2026 12:00<td>700 MB` +
			`<tr><td><a href="?cat=2">T</a><td><a class=name href="show.php?id=3">Another Show</a> <b>Nuked</b> <a href="get.php?name=torrent">get</a><td>31.12.2026 12:00<td>1 MB</table>`,
		Want: []string{"A Film & More|1610612736|2026-12-31T23:30:00Z|2000", "nuked, a Show|734003200|2026-12-31T11:00:00Z|5000"},
	},
	"pageletters": {
		Encoding: "windows-1251",
		Rest: `  rows: {selector: "li:contains(\"Размер\")"}
  fields:
    category: {text: 1}
    title: {selector: a}
    download: {selector: a, attribute: href}
    size: {selector: i, filters: [{name: replace, args: ["ГБ", "GB"]}]}
    date: {selector: u, filters: [{name: dateparse, args: yyyy-MM-dd}]}
`,
		// "Фильм", "Размер", and "ГБ" in the encoding of the site.
		Page: "<ul><li><a href=get.php?name=torrent>\xd4\xe8\xeb\xfc\xec 2026</a> \xd0\xe0\xe7\xec\xe5\xf0: <i>2 \xc3\xc1</i> <u>2026-12-30</u><li>\xd4\xe8\xeb\xfc\xec</ul>",
		Want: []string{"Фильм 2026|2147483648|2026-12-30T00:00:00Z|2000"},
	},
	"pagerows": {
		Rest: `  rows: {selector: "dl > dt, dl > dd", after: 1}
  fields:
    category: {text: 2}
    title: {selector: a}
    download: {selector: a, attribute: href}
    size: {selector: p, filters: [{name: regexp, args: "Size: (.+?) \\|"}]}
    date: {selector: p, filters: [{name: regexp, args: "Date: (.+)$"}, {name: dateparse, args: yyyy-MM-dd}]}
`,
		Page: `<dl><dt><a href="get.php?name=torrent">One</a><dd><p>Size: 5 MB | Date: 2026-12-30</p><dt><a href="get.php?name=torrent">Two</a><dd><p>Size: 6 MB | Date: 2026-12-29</p></dl>`,
		Want: []string{"One|5242880|2026-12-30T00:00:00Z|5000", "Two|6291456|2026-12-29T00:00:00Z|5000"},
	},
	"pagedays": {
		Rest: `  rows:
    selector: tr:has(a)
    dateheaders: {selector: "td[colspan] > b", filters: [{name: replace, args: ["Added ", ""]}, {name: dateparse, args: yyyy-MM-dd}]}
  fields:
    category: {text: 1}
    title: {selector: a}
    download: {selector: a, attribute: href}
    size: {selector: i}
`,
		Page: `<table><tr><td colspan=2><b>Added 2026-12-31</b><tr><td><a href="get.php?name=torrent">New</a><td><i>1 GB</i>` +
			`<tr><td colspan=2><b>Added 2026-12-30</b><tr><td><a href="get.php?name=torrent">Old</a><td><i>2 GB</i></table>`,
		Want: []string{"New|1073741824|2026-12-31T00:00:00Z|2000", "Old|2147483648|2026-12-30T00:00:00Z|2000"},
	},
	"pagefile": {
		Rest: `  rows: {selector: "tr:has(a)"}
  fields:
    category: {text: 1}
    title: {selector: a}
    download: {selector: a, attribute: href}
    size: {selector: i}
    date: {text: now}
download:
  before: {path: "{{ .DownloadUri.AbsoluteUri }}&thanks=1", method: post}
  selectors:
    - {selector: "a.dead", attribute: href}
    - {selector: "a.get", attribute: href}
`,
		Page: `<table><tr><td><a href="show.php?id=1">Behind a page</a><td><i>4 GB</i></table>`,
		Want: []string{"Behind a page|4294967296|now|2000"},
	},
	"pagelinks": {
		Rest: `  rows: {selector: "a[href^=\"magnet:\"]"}
  fields:
    category: {text: 1}
    title: {selector: "a[href^=\"magnet:\"]"}
    download: {selector: a, attribute: href}
    size: {selector: a, attribute: title}
    date: {text: now}
`,
		Page: `<p><a href="` + strings.ReplaceAll(Magnet, "&", "&amp;") + `" title="3 GB">Linked</a></p>`,
		Want: []string{"Linked|3221225472|now|2000"},
	},
}

// addPageSites answers the search and the files of each of them.
func addPageSites(mux *http.ServeMux) {
	addResultPage(mux)
	mux.HandleFunc("GET /pages/{id}/forum/list.php", func(w http.ResponseWriter, r *http.Request) {
		page := PageSites[r.PathValue("id")].Page
		if r.URL.Query().Get("q") == NewLook {
			page = strings.NewReplacer("table", "section", "<tr", "<div", "<li", "<div", "<d", "<p", "magnet:", "link:").Replace(page)
		}
		writeText(w, "text/html", page)
	})
	mux.HandleFunc("GET /pages/{id}/forum/get.php", func(w http.ResponseWriter, _ *http.Request) {
		writeText(w, "application/x-bittorrent", Torrent)
	})
}

// addResultPage is the page of a result of pagefile. It shows the way to the file only after
// somebody said thank you, as some real sites do.
func addResultPage(mux *http.ServeMux) {
	var thanked atomic.Bool
	mux.HandleFunc("POST /pages/pagefile/forum/show.php", func(w http.ResponseWriter, r *http.Request) {
		thanked.Store(true)
		http.Redirect(w, r, "show.php?id=1", http.StatusFound)
	})
	mux.HandleFunc("GET /pages/pagefile/forum/show.php", func(w http.ResponseWriter, _ *http.Request) {
		if !thanked.Load() {
			writeText(w, "text/html", "<p>Say thank you first</p>")
			return
		}
		writeText(w, "text/html", `<h1>Behind a page</h1><a class=get href="get.php?name=torrent">Download</a>`)
	})
}

// NewLook is a search to which these sites answer with the same list in another form.
const NewLook = "new look"
