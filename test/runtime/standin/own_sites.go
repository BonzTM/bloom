package standin

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// OwnSiteUser is the user name that each site with an interface of its own accepts, together
// with IndexerKey.
const OwnSiteUser = "stand-in-user"

// OwnSiteLogin is the login of a site that takes it in the header Authorization.
var OwnSiteLogin = base64.StdEncoding.EncodeToString([]byte(OwnSiteUser + ":" + IndexerKey))

// ownLinkKey is in the links that BroadcastheNet and some others name themselves. Nobody enters it at Bloom.
const ownLinkKey = "a-key-in-a-link-of-the-stand-in"

// addOwnSites gives Indexer the sites that Bloom knows without a definition, each below /own/.
// A search for "nothing" finds nothing, and one for "limit" is one too many. The answers have
// the form of the real ones, and nothing else of them.
func addOwnSites(mux *http.ServeMux, sites *Indexer) {
	addOwnPostSites(mux)
	addOwnMusicSites(mux)
	addOwnGames(mux)
	addOwnPage(mux)
	addOwnAccounts(mux, sites)
	addOwnTokenSites(mux, sites)
	mux.HandleFunc("GET /own/filelist/{page}", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch page := r.PathValue("page"); {
		case r.Header.Get("Authorization") != "Basic "+OwnSiteLogin || page == "download.php" && query.Get("passkey") != IndexerKey:
			writeText(w, "application/json", `{"error":"Something about the account"}`)
		case page == "download.php":
			writeText(w, "application/x-bittorrent", string(TorrentOf(query.Get("id"))))
		default:
			answerWords(w, query.Get("query"), `[]`,
				`[{"id":71,"name":"Own film 1080p","size":1500,"seeders":5,"leechers":2,"upload_date":"2026-12-31 03:04:05","category":"Movies HD"}]`)
		}
	})
	mux.HandleFunc("GET /own/passthepopcorn/torrents.php", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch {
		case r.Header.Get("ApiUser") != OwnSiteUser || r.Header.Get("ApiKey") != IndexerKey:
			http.Error(w, "no", http.StatusForbidden)
		case query.Get("action") == "download":
			writeText(w, "application/x-bittorrent", string(TorrentOf(query.Get("id"))))
		default:
			answerWords(w, query.Get("searchstr"), `{"TotalResults":"0","Movies":[]}`,
				`{"TotalResults":"1","Movies":[{"GroupId":"3","Torrents":[{"Id":72,"ReleaseName":"Own film 1080p","Size":"1500","Seeders":"5","Leechers":"2","UploadTime":"2026-12-31 01:04:05"}]}]}`)
		}
	})
}

// addOwnPostSites are the two whose searches come as a POST with the key in the body.
func addOwnPostSites(mux *http.ServeMux) {
	mux.HandleFunc("POST /own/broadcasthenet/{$}", func(w http.ResponseWriter, r *http.Request) {
		var asked struct {
			Method string `json:"method"`
			Params []any  `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil || asked.Method != "getTorrents" || len(asked.Params) != 4 {
			http.Error(w, "no call", http.StatusBadRequest)
			return
		}
		if asked.Params[0] != IndexerKey {
			writeText(w, "application/json", `{"id":"1","result":null,"error":{"code":-32001,"message":"Invalid API Key"}}`)
			return
		}
		answerWords(w, fmt.Sprint(asked.Params[1]), `{"id":"1","result":{"results":"0","torrents":[]}}`,
			`{"id":"1","result":{"results":"1","torrents":{"73":{"TorrentID":"73","GroupID":"3","ReleaseName":"Own film 1080p","Size":"1500","Seeders":"5","Leechers":"2","Time":"1798679045","DownloadURL":"http://`+r.Host+`/own/broadcasthenet/file?id=73&torrent_pass=`+ownLinkKey+`"}}}}`)
	})
	mux.HandleFunc("GET /own/broadcasthenet/file", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("torrent_pass") != ownLinkKey {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		writeText(w, "application/x-bittorrent", string(TorrentOf(r.URL.Query().Get("id"))))
	})
	mux.HandleFunc("POST /own/hdbits/api/torrents", func(w http.ResponseWriter, r *http.Request) {
		var asked struct{ Username, Passkey, Search string }
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil || asked.Username != OwnSiteUser || asked.Passkey != IndexerKey {
			writeText(w, "application/json", `{"status":5,"message":"Invalid authentication credentials"}`)
			return
		}
		answerWords(w, asked.Search, `{"status":0,"data":[]}`,
			`{"status":0,"data":[{"id":74,"name":"A film","filename":"Own film 1080p.torrent","size":1500,"seeders":5,"leechers":2,"utadded":1798679045,"type_category":1,"type_medium":3}]}`)
	})
	mux.HandleFunc("GET /own/hdbits/download.php", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("passkey") != IndexerKey {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		writeText(w, "application/x-bittorrent", string(TorrentOf(r.URL.Query().Get("id"))))
	})
}

// addOwnMusicSites are two with the same software. Each takes the key in its own way.
func addOwnMusicSites(mux *http.ServeMux) {
	for site, login := range map[string]string{"orpheus": "token " + IndexerKey, "redacted": IndexerKey, "desigaane": IndexerKey} {
		mux.HandleFunc("GET /own/"+site+"/ajax.php", func(w http.ResponseWriter, r *http.Request) {
			query := r.URL.Query()
			switch {
			case r.Header.Get("Authorization") != login:
				writeText(w, "application/json", `{"status":"failure","error":"bad credentials"}`)
			case query.Get("action") == "download":
				writeText(w, "application/x-bittorrent", string(TorrentOf(query.Get("id"))))
			default:
				number := map[string]string{"orpheus": "75", "redacted": "76", "desigaane": "81"}[site]
				answerWords(w, query.Get("searchstr"), `{"status":"success","response":{"results":[]}}`,
					`{"status":"success","response":{"results":[{"groupId":3,"groupName":"Own film 1080p","torrents":[{"torrentId":`+number+`,"time":"2026-12-31 01:04:05","size":1500,"seeders":5,"leechers":2}]}]}}`)
			}
		})
	}
}

// ownTicket is the passkey that GazelleGames gives for a file. It is not the key.
const ownTicket = "a-passkey-of-the-stand-in"

func addOwnGames(mux *http.ServeMux) {
	mux.HandleFunc("GET /own/gazellegames/api.php", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch {
		case r.Header.Get("X-Api-Key") != IndexerKey:
			http.Error(w, "no", http.StatusUnauthorized)
		case query.Get("request") == "quick_user":
			writeText(w, "application/json", `{"status":"success","response":{"username":"somebody","passkey":"`+ownTicket+`"}}`)
		default:
			answerWords(w, query.Get("searchstr"), `{"status":"success","response":[]}`,
				`{"status":"success","response":{"3":{"Torrents":{"77":{"CategoryId":1,"ReleaseTitle":"Own film 1080p","TorrentType":"Torrent","Time":"2026-12-31 01:04:05","Size":"1500","Seeders":"5","Leechers":"2"}}}}}`)
		}
	})
	mux.HandleFunc("GET /own/gazellegames/torrents.php", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("torrent_pass") != ownTicket {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		writeText(w, "application/x-bittorrent", string(TorrentOf(r.URL.Query().Get("id"))))
	})
}

// OwnSiteBrowser is the User-Agent that belongs to the cookie of IPTorrents.
const OwnSiteBrowser = OwnSiteUser

// addOwnPage is a site without an API. With another cookie, or from another browser, it shows
// its page for strangers.
func addOwnPage(mux *http.ServeMux) {
	const head = `<html><body><a href="/lout.php">Sign out</a><table id="torrents"><thead><tr><th>Type</th><th>Name</th><th>Sort by size</th><th>Sort by seeders</th><th>Sort by leechers</th></tr></thead><tbody>`
	isKnown := func(r *http.Request) bool {
		return r.Header.Get("Cookie") == "uid=7; pass="+IndexerKey && r.Header.Get("User-Agent") == OwnSiteBrowser
	}
	mux.HandleFunc("GET /own/iptorrents/t", func(w http.ResponseWriter, r *http.Request) {
		if !isKnown(r) {
			writeText(w, "text/html", `<html><form action="/take_login.php"></form></html>`)
			return
		}
		age := time.Since(time.Date(2026, 12, 31, 1, 4, 5, 0, time.UTC)).Seconds()
		answerWords(w, r.URL.Query().Get("q"), head+`<tr><td colspan="5">No Torrents Found!</td></tr></tbody></table></body></html>`,
			head+`<tr><td><a href="?48"><img></a></td><td><a class="hv" href="/t/78">Own film 1080p</a><a href="/download.php/78/own.torrent">get</a><div class="sub">Drama | `+
				strconv.Itoa(int(age))+` seconds ago by somebody</div></td><td>1500 B</td><td>5</td><td>2</td></tr></tbody></table></body></html>`)
	})
	mux.HandleFunc("GET /own/iptorrents/download.php/{number}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !isKnown(r) {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		writeText(w, "application/x-bittorrent", string(TorrentOf(r.PathValue("number"))))
	})
}

func answerWords(w http.ResponseWriter, words, empty, found string) {
	kind := "application/json"
	if strings.HasPrefix(empty, "<") {
		kind = "text/html"
	}
	switch {
	case strings.Contains(words, "limit"):
		http.Error(w, "too many", http.StatusTooManyRequests)
	case strings.Contains(words, "nothing"):
		writeText(w, kind, empty)
	default:
		writeText(w, kind, found)
	}
}
