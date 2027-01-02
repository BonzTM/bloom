package standin

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// ownAccounts are the sessions of the own sites that take a name and a password.
type ownAccounts struct {
	mu       sync.Mutex
	sessions int
	known    map[string]string // The session of each site.
}

// ownSession is in each session, which a site gives for a name and a password.
const ownSession = "a-session-of-the-stand-in-"

// OwnSitePID is a number that five sites want besides the password.
const OwnSitePID = "a-pid-of-the-stand-in"

// EndOwnSessions makes these sites forget every session.
func (i *Indexer) EndOwnSessions() {
	i.ownAccounts.mu.Lock()
	defer i.ownAccounts.mu.Unlock()
	i.ownAccounts.known = nil
}

func (a *ownAccounts) begin(site string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessions++
	if a.known == nil {
		a.known = map[string]string{}
	}
	a.known[site] = fmt.Sprint(ownSession, a.sessions)
	return a.known[site]
}

// knowsToken is for a site whose session is a token.
func (a *ownAccounts) knowsToken(r *http.Request, site string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.known[site] != "" && r.Header.Get("Authorization") == "Bearer "+a.known[site]
}

func (a *ownAccounts) knows(r *http.Request, site string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cookie := r.Header.Get("Cookie")
	return a.known[site] != "" && cookie == "session="+a.known[site] || cookie == "uid=7; pass="+IndexerKey
}

// addOwnAccounts are four sites with the same software as the ones for music. They take a name
// and a password, and two of them also the cookie of a browser. Strangers end at the form.
func addOwnAccounts(mux *http.ServeMux, sites *Indexer) {
	accounts := &sites.ownAccounts
	const form = `<html><form id="loginform" action="login.php"><input name="username"><input type="password" name="password"></form></html>`
	for site, row := range map[string]string{
		"alpharatio":      `{"groupId":3,"torrentId":79,"groupName":"Own film 1080p","category":"MovieHD","groupTime":"1798679045","size":1500,"seeders":5,"leechers":2}`,
		"brokenstones":    `{"groupId":3,"torrentId":80,"groupName":"Own film 1080p","category":"iOS Apps","groupTime":"1798679045","size":1500,"seeders":5,"leechers":2}`,
		"dicmusic":        `{"groupId":3,"groupName":"Own film 1080p","torrents":[{"torrentId":82,"time":"2026-12-31 01:04:05","size":1500,"seeders":5,"leechers":2}]}`,
		"greatposterwall": `{"groupId":3,"groupName":"A film","torrents":[{"torrentId":83,"fileName":"Own film 1080p","time":"2026-12-31 09:04:05","size":1500,"seeders":5,"leechers":2}]}`,
	} {
		path := "/own/" + site + "/"
		mux.HandleFunc("GET "+path+"login.php", func(w http.ResponseWriter, _ *http.Request) { writeText(w, "text/html", form) })
		mux.HandleFunc("POST "+path+"login.php", func(w http.ResponseWriter, r *http.Request) {
			if r.PostFormValue("username") != OwnSiteUser || r.PostFormValue("password") != IndexerKey || r.PostFormValue("keeplogged") != "1" {
				writeText(w, "text/html", strings.Replace(form, "<form", "Wrong name or password.<form", 1))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: accounts.begin(site), Path: path, HttpOnly: true}) //nolint:gosec // The stand-in has no HTTPS.
			http.Redirect(w, r, path+"index.php", http.StatusFound)
		})
		forAccounts := func(answer http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				if !accounts.knows(r, site) {
					http.Redirect(w, r, path+"login.php", http.StatusFound)
					return
				}
				answer(w, r)
			}
		}
		mux.HandleFunc("GET "+path+"index.php", forAccounts(func(w http.ResponseWriter, _ *http.Request) {
			writeText(w, "text/html", `<html><a href="logout.php">Sign out</a></html>`)
		}))
		mux.HandleFunc("GET "+path+"torrents.php", forAccounts(func(w http.ResponseWriter, r *http.Request) {
			writeText(w, "application/x-bittorrent", string(TorrentOf(r.URL.Query().Get("id"))))
		}))
		mux.HandleFunc("GET "+path+"ajax.php", forAccounts(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("action") == "index" {
				writeText(w, "application/json", `{"status":"success","response":{"username":"`+OwnSiteUser+`"}}`)
				return
			}
			answerWords(w, r.URL.Query().Get("searchstr"), `{"status":"success","response":{"results":[]}}`, `{"status":"success","response":{"results":[`+row+`]}}`)
		}))
	}
}

// addOwnTokenSites are five sites that give a token for a name, a password, and a PID. Only the
// first one wants it for a file too. The others have a key in the link, which nobody enters.
func addOwnTokenSites(mux *http.ServeMux, sites *Indexer) {
	accounts := &sites.ownAccounts
	for index, site := range []string{"animez", "avistaz", "cinemaz", "exoticaz", "privatehd"} {
		path, number := "/own/"+site+"/", strconv.Itoa(84+index)
		mux.HandleFunc("POST "+path+"api/v1/jackett/auth", func(w http.ResponseWriter, r *http.Request) {
			if r.PostFormValue("username") != OwnSiteUser || r.PostFormValue("password") != IndexerKey || r.PostFormValue("pid") != OwnSitePID {
				w.WriteHeader(http.StatusUnauthorized)
				writeText(w, "application/json", `{"message":"Wrong login"}`)
				return
			}
			writeText(w, "application/json", `{"token":"`+accounts.begin(site)+`"}`)
		})
		mux.HandleFunc("GET "+path+"api/v1/jackett/torrents", func(w http.ResponseWriter, r *http.Request) {
			words := r.URL.Query().Get("search")
			switch {
			case !accounts.knowsToken(r, site):
				w.WriteHeader(http.StatusPreconditionFailed)
			case strings.Contains(words, "nothing"):
				w.WriteHeader(http.StatusNotFound)
			default:
				answerWords(w, words, "", `{"data":[{"url":"http://`+r.Host+path+`torrent/`+number+`","download":"http://`+r.Host+path+`rss/`+number+`?key=`+ownLinkKey+`","file_name":"Own film 1080p","type":"MOVIE","format":"MOVIE","category":{"1":"Video"},"created_at_iso":"2026-12-31T01:04:05+00:00","file_size":1500,"seed":5,"leech":2}]}`)
			}
		})
		mux.HandleFunc("GET "+path+"rss/"+number, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("key") != ownLinkKey || accounts.knowsToken(r, site) != (site == "animez") {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			writeText(w, "application/x-bittorrent", string(TorrentOf(number)))
		})
	}
}
