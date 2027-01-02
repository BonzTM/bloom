package standin

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const (
	// CheckedPath is a site that everybody can read, like one of the PageSites.
	CheckedPath = "/checked"
	// PassBrowser is the browser of the helper. The check lets only this one through, with the
	// cookie that it got.
	PassBrowser = "Mozilla/5.0 (Stand-in) Chrome/143.0.0.0" //nolint:gosec // The name of a browser.
	// passProof is in each cookie of a pass.
	passProof = "stand-in-proof-90fa-"
)

// HasPass finds the proof of a pass in a text.
func HasPass(text string) bool { return strings.Contains(text, passProof) }

// BotCheck puts a check before everything below a path, such as CheckedPath, or takes it away.
func (i *Indexer) BotCheck(path string, on bool) {
	i.checks.mu.Lock()
	defer i.checks.mu.Unlock()
	if i.checks.paths == nil {
		i.checks.paths = map[string]bool{}
	}
	i.checks.paths[path] = on
}

// EndPasses makes every pass of before worthless.
func (i *Indexer) EndPasses() {
	i.checks.mu.Lock()
	defer i.checks.mu.Unlock()
	i.checks.ended = i.checks.passes
}

// newPass is what a browser has after the check. The ones of before stay good.
func (i *Indexer) newPass() string {
	i.checks.mu.Lock()
	defer i.checks.mu.Unlock()
	i.checks.passes++
	return fmt.Sprint(passProof, i.checks.passes)
}

func (i *Indexer) isGood(proof string) bool {
	number, err := strconv.Atoi(strings.TrimPrefix(proof, passProof))
	return err == nil && number > i.checks.ended && number <= i.checks.passes
}

func (i *Indexer) isChecked(r *http.Request) bool {
	i.checks.mu.Lock()
	defer i.checks.mu.Unlock()
	for path, on := range i.checks.paths {
		if on && strings.HasPrefix(r.URL.Path, path+"/") {
			cookie, err := r.Cookie("cf_clearance")
			return err != nil || !i.isGood(cookie.Value) || r.UserAgent() != PassBrowser
		}
	}
	return false
}

// behindChecks answers as Cloudflare does in place of a site: with the header that it documents,
// and a page for a browser.
func (i *Indexer) behindChecks(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !i.isChecked(r) {
			// The site itself does not see the cookie of the check.
			cookies := slices.DeleteFunc(strings.Split(r.Header.Get("Cookie"), "; "), func(one string) bool { return one == "" || strings.HasPrefix(one, "cf_clearance=") })
			r.Header.Del("Cookie")
			if len(cookies) > 0 {
				r.Header.Set("Cookie", strings.Join(cookies, "; "))
			}
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cf-Mitigated", "challenge")
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.WriteHeader(http.StatusForbidden)
		if _, err := w.Write([]byte("<html><title>Just a moment...</title><p>Checking your browser</p></html>")); err != nil {
			return // Bloom has enough.
		}
	})
}

func addCheckedSite(mux *http.ServeMux) {
	mux.HandleFunc("GET "+CheckedPath+"/forum/list.php", func(w http.ResponseWriter, _ *http.Request) {
		// The link has a key that only the site knows as one.
		writeText(w, "text/html", strings.ReplaceAll(PageSites["pagetable"].Page, "get.php?name=torrent", "get.php?passkey="+SitePasskey))
	})
	mux.HandleFunc("GET "+CheckedPath+"/forum/get.php", func(w http.ResponseWriter, _ *http.Request) {
		writeText(w, "application/x-bittorrent", Torrent)
	})
}

// SitePasskey is in the links of /checked. Bloom does not know that it is a key.
const SitePasskey = "stand-in-passkey-3b77"
