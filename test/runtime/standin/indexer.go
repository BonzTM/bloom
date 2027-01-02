package standin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
)

// IndexerKey is the key that each site of Indexer accepts. In an address, some of its
// characters are written another way, as those of many real keys.
const IndexerKey = "stand-in-indexer-key+7f3a="

var encodedIndexerKey = url.QueryEscape(IndexerKey)

// HasIndexerKey finds the key in a text, as it is or as it is in an address.
func HasIndexerKey(text string) bool {
	return strings.Contains(text, IndexerKey) || strings.Contains(strings.ToUpper(text), strings.ToUpper(encodedIndexerKey))
}

// Indexer has several sites that list releases, each below its own path: /newznab,
// /torznab, /empty without any release, /page with a web page, and /moved, which sends
// every call to a host that nobody allowed. As most real sites, they tell what they offer without a key.
// /files and /torrents lead to files of each kind. /three has three results. /ids has one, and can search by ID. /busy, /picky, /broken, and /silent work until Trouble.
type Indexer struct {
	*Server

	trouble atomic.Bool
}

// Trouble makes /busy ask for a wait of 10 minutes, /picky refuse its key, /broken fail, and
// /silent give no answer, or ends all that.
func (i *Indexer) Trouble(on bool) { i.trouble.Store(on) }

// NewIndexer starts the sites.
func NewIndexer(ctx context.Context, host string) (*Indexer, error) {
	mux := http.NewServeMux()
	usenet := `<item><title>Release</title><guid>1</guid><link>http://{host}/file/whole?apikey=` + encodedIndexerKey + `</link><enclosure url="http://{host}/file/whole?apikey=` + encodedIndexerKey + `" length="1000" type="application/x-nzb"/></item>`
	torrent := `<item><title>Release</title><guid>1</guid><link>http://{host}/file/torrent?apikey=` + encodedIndexerKey + `</link><enclosure url="http://{host}/file/torrent?apikey=` + encodedIndexerKey + `" length="1000" type="application/x-bittorrent"/></item>`
	for path, items := range map[string]string{"newznab": usenet, "torznab": torrent, "empty": ""} {
		mux.HandleFunc("GET /"+path+"/api", func(w http.ResponseWriter, r *http.Request) { answerIndexer(w, r, items) })
	}
	mux.HandleFunc("GET /page/api", func(w http.ResponseWriter, _ *http.Request) {
		writeText(w, "text/html", "<!doctype html><html><body>Welcome</body></html>")
	})
	mux.HandleFunc("GET /moved/api", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example.com/api", http.StatusFound)
	})
	sites := &Indexer{}
	mux.HandleFunc("GET /busy/api", func(w http.ResponseWriter, r *http.Request) {
		if sites.trouble.Load() {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		answerIndexer(w, r, usenet)
	})
	mux.HandleFunc("GET /picky/api", func(w http.ResponseWriter, r *http.Request) {
		if sites.trouble.Load() && r.URL.Query().Get("t") != "caps" {
			writeText(w, "application/xml", refusedKey)
			return
		}
		answerIndexer(w, r, usenet)
	})
	for _, path := range []string{"broken", "silent"} {
		mux.HandleFunc("GET /"+path+"/api", func(w http.ResponseWriter, r *http.Request) {
			switch {
			case !sites.trouble.Load():
				answerIndexer(w, r, usenet)
			case path == "silent":
				<-r.Context().Done()
			default:
				http.Error(w, "no answer to "+r.URL.RawQuery, http.StatusInternalServerError)
			}
		})
	}
	addFiles(mux)
	var three strings.Builder
	for number := 1; number <= 3; number++ {
		fmt.Fprintf(&three, `<item><title>Release %[1]d</title><guid>%[1]d?apikey=%[2]s</guid><pubDate>Fri, 0%[1]d Jan 2027 12:00:00 +0000</pubDate>`+
			`<link>http://files.test/%[1]d?apikey=%[2]s</link><enclosure url="http://files.test/%[1]d?apikey=%[2]s" length="1000" type="application/x-nzb"/></item>`, number, encodedIndexerKey)
	}
	mux.HandleFunc("GET /ids/api", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") == "caps" {
			writeText(w, "application/xml", capabilities(`<search available="yes" supportedParams="q"/><movie-search available="yes" supportedParams="q,tmdbid"/>`+
				`<tv-search available="yes" supportedParams="q,tvdbid,season,ep"/>`))
			return
		}
		answerIndexer(w, r, torrent)
	})
	mux.HandleFunc("GET /three/api", func(w http.ResponseWriter, r *http.Request) { answerIndexer(w, r, three.String()) })
	addTracker(mux)
	server, err := serve(ctx, host, mux)
	if err != nil {
		return nil, err
	}
	sites.Server = server
	return sites, nil
}

const refusedKey = `<?xml version="1.0" encoding="UTF-8"?><error code="100" description="Incorrect user credentials"/>`

func capabilities(searches string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><caps><searching>` + searches +
		`</searching><categories><category id="2000" name="Movies"/><category id="5000" name="TV"/></categories></caps>`
}

func answerIndexer(w http.ResponseWriter, r *http.Request, items string) {
	query := r.URL.Query()
	switch {
	case query.Get("t") == "caps":
		writeText(w, "application/xml", capabilities(`<search available="yes" supportedParams="q"/>`))
	case query.Get("apikey") != IndexerKey:
		writeText(w, "application/xml", refusedKey)
	default:
		writeText(w, "application/rss+xml", `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Site</title>`+strings.ReplaceAll(items, "{host}", r.Host)+`</channel></rss>`)
	}
}

func writeText(w http.ResponseWriter, kind, text string) {
	w.Header().Set("Content-Type", kind)
	if _, err := fmt.Fprint(w, text); err != nil { //nolint:gosec // The links name the host that Bloom called.
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// WithKey counts the calls that carried the key.
func (i *Indexer) WithKey() int {
	count := 0
	for _, call := range i.Calls(http.MethodGet, "/") {
		if strings.Contains(call.Query, "apikey="+encodedIndexerKey) {
			count++
		}
	}
	return count
}
