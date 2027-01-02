package standin

import (
	"net/http"
	"strings"
)

// CheckedPath is a site that everybody can read, like one of the PageSites, with a bot check
// before it while BotCheck is on.
const CheckedPath = "/checked"

// BotCheck puts the check before the site, or takes it away.
func (i *Indexer) BotCheck(on bool) { i.checking.Store(on) }

// addCheckedSite answers as Cloudflare does in place of a site: with the header that it
// documents, and a page for a browser.
func addCheckedSite(mux *http.ServeMux, sites *Indexer) {
	checked := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !sites.checking.Load() {
				next(w, r)
				return
			}
			w.Header().Set("Cf-Mitigated", "challenge")
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			w.WriteHeader(http.StatusForbidden)
			if _, err := w.Write([]byte("<html><title>Just a moment...</title><p>Checking your browser</p></html>")); err != nil {
				return // Bloom has enough.
			}
		}
	}
	mux.HandleFunc("GET "+CheckedPath+"/forum/list.php", checked(func(w http.ResponseWriter, _ *http.Request) {
		writeText(w, "text/html", PageSites["pagetable"].Page)
	}))
	mux.HandleFunc("GET "+CheckedPath+"/forum/get.php", checked(func(w http.ResponseWriter, _ *http.Request) {
		writeText(w, "application/x-bittorrent", Torrent)
	}))
}

// checkOwnSites puts the same check before every site below /own/.
func (i *Indexer) checkOwnSites(sites http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if i.checking.Load() && strings.HasPrefix(r.URL.Path, "/own/") {
			w.Header().Set("Cf-Mitigated", "challenge")
			w.WriteHeader(http.StatusForbidden)
			writeText(w, "text/html", "<html><title>Just a moment...</title></html>")
			return
		}
		sites.ServeHTTP(w, r)
	})
}
