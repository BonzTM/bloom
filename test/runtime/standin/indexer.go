package standin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// IndexerKey is the key that each site of Indexer accepts. In an address, some of its
// characters are written another way, as those of many real keys.
const IndexerKey = "stand-in-indexer-key+7f3a="

var encodedIndexerKey = url.QueryEscape(IndexerKey)

// HasIndexerKey finds the key in a text, as it is, as it is in an address, or in a header. It
// also finds those that a site puts into its links or gives for a file.
func HasIndexerKey(text string) bool {
	return strings.Contains(text, OwnSitePID) || strings.Contains(text, ownSession) || strings.Contains(text, ownTicket) || strings.Contains(text, ownLinkKey) || strings.Contains(text, OwnSiteLogin) || strings.Contains(text, IndexerKey) || strings.Contains(strings.ToUpper(text), strings.ToUpper(encodedIndexerKey))
}

// Indexer has several sites that list releases, each below its own path: /newznab,
// /torznab, /empty without any release, /page with a web page, and /moved, which sends
// every call to a host that nobody allowed. As most real sites, they tell what they offer without a key.
// /files and /torrents lead to files of each kind. /three has three results. /ids has one, and can search by ID. /busy, /picky, /broken, and /silent work until Trouble.
type Indexer struct {
	*Server

	away    atomic.Pointer[time.Duration]
	trouble atomic.Bool
	fetched atomic.Pointer[func()]
	size    atomic.Int64
	// session is the number of the session that /cookies knows.
	session atomic.Int64
	// ownAccounts are the sessions of four sites below /own/.
	ownAccounts ownAccounts
	// HoldTracker keeps the answers of /tracker back until the caller has gone.
	HoldTracker atomic.Bool
	// visit is the number of the cookie that /rotating-cookies takes next.
	rotating  sync.Mutex
	visit     int
	oldVisits atomic.Int64
	// passwords is the site /passwords.
	passwords passwords
	// forms are the sites below /forms.
	forms forms
	// pictures is the site /pictures.
	pictures pictures
	// checks are the bot checks before some of the sites.
	checks struct {
		mu    sync.Mutex
		paths map[string]bool
		// passes counts them, and those up to ended are worth nothing.
		passes, ended int
	}
}

// Trouble makes /busy ask for a wait of 10 minutes, /picky refuse its key, /broken fail, and
// /silent give no answer, or ends all that.
func (i *Indexer) Trouble(on bool) { i.trouble.Store(on) }

// NewIndexer starts the sites.
func NewIndexer(ctx context.Context, host string) (*Indexer, error) {
	return newIndexer(ctx, serveOn(host))
}

func newIndexer(ctx context.Context, start starter) (*Indexer, error) {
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
	addOwnSites(mux, sites)
	mux.HandleFunc("GET /many-nzb/api", func(w http.ResponseWriter, r *http.Request) { answerIndexer(w, r, many(r, "application/x-nzb")) })
	mux.HandleFunc("GET /many-torrents/api", func(w http.ResponseWriter, r *http.Request) { answerIndexer(w, r, many(r, "application/x-bittorrent")) })
	mux.HandleFunc("GET /file/{kind}/{number}", sites.file)
	addAnswerSites(mux)
	addPageSites(mux)
	addCookieSite(mux, sites)
	addTracker(mux, &sites.HoldTracker)
	addPasswordSite(mux, sites)
	addCheckedSite(mux)
	addFormSites(mux, sites)
	addPictureSite(mux, sites)
	server, err := start(ctx, sites.orAway(sites.behindChecks(mux)))
	if err != nil {
		return nil, err
	}
	sites.Server = server
	return sites, nil
}

// ManyReleases is how many results /many-nzb and /many-torrents have, from "Release 1" on.
const ManyReleases = 90

// many lists releases whose files the site has itself.
func many(r *http.Request, kind string) string {
	var items strings.Builder
	folder, wish := "nzb", ""
	if kind == "application/x-bittorrent" {
		folder = "torrent"
		wish = `<torznab:attr name="minimumseedtime" value="259200"/><torznab:attr name="minimumratio" value="1"/>` // 72 hours.
	}
	for number := 1; number <= ManyReleases; number++ {
		link := fmt.Sprintf("http://%s/file/%s/%d?apikey=%s", r.Host, folder, number, IndexerKey)
		fmt.Fprintf(&items, `<item><title>Release %[1]d</title><guid>%[1]d</guid><link>%[2]s</link><enclosure url="%[2]s" length="1000" type="%[3]s"/>%[4]s</item>`, number, link, kind, wish)
	}
	return items.String()
}

// TrackerKey is the secret of a person in the address of the tracker, as private sites write it
// into each torrent. Who has it downloads in the name of this person.
const TrackerKey = "9c41d7e05ab84f6e8d2b730f1e6a5c98"

const trackerAddress = "https://tracker.test/" + TrackerKey + "/announce"

// TorrentOf is the file of a release of /many-torrents.
func TorrentOf(number string) []byte {
	name := "release-" + number
	return fmt.Appendf(nil, "d8:announce%d:%s4:infod6:lengthi16384e4:name%d:%s12:piece lengthi16384e6:pieces20:%see", len(trackerAddress), trackerAddress, len(name), name, strings.Repeat("x", 20))
}

// Fetched runs once, while the site has the question for a file and has not answered.
func (i *Indexer) Fetched(run func()) { i.fetched.Store(&run) }

// FileSize makes each file about this large.
func (i *Indexer) FileSize(size int64) { i.size.Store(size) }

func (i *Indexer) file(w http.ResponseWriter, r *http.Request) {
	if run := i.fetched.Swap(nil); run != nil {
		(*run)()
	}
	if r.URL.Query().Get("apikey") != IndexerKey {
		http.Error(w, "no key", http.StatusForbidden)
		return
	}
	number := r.PathValue("number")
	if r.PathValue("kind") == "torrent" {
		writeText(w, "application/x-bittorrent", string(TorrentOf(number)))
		return
	}
	writeText(w, "application/x-nzb", `<?xml version="1.0" encoding="UTF-8"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file subject="Release `+number+`"><segments><segment number="1">`+
		strings.Repeat("a", int(i.size.Load()))+`@x</segment></segments></file></nzb>`)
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
		if strings.Contains(call.Query, "key="+encodedIndexerKey) {
			count++
		}
	}
	return count
}
