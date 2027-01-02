package standin

import (
	"encoding/base64"
	"net/http"
	"strings"
)

// OwnSiteUser is the user name that each site with an interface of its own accepts, together
// with IndexerKey.
const OwnSiteUser = "stand-in-user"

// OwnSiteLogin is the login of a site that takes it in the header Authorization.
var OwnSiteLogin = base64.StdEncoding.EncodeToString([]byte(OwnSiteUser + ":" + IndexerKey))

// addOwnSites gives Indexer the sites that Bloom knows without a definition, each below /own/.
// A search for "nothing" finds nothing, and one for "limit" is one too many. The answers have
// the form of the real ones, and nothing else of them.
func addOwnSites(mux *http.ServeMux) {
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

func answerWords(w http.ResponseWriter, words, empty, found string) {
	switch {
	case strings.Contains(words, "limit"):
		http.Error(w, "too many", http.StatusTooManyRequests)
	case strings.Contains(words, "nothing"):
		writeText(w, "application/json", empty)
	default:
		writeText(w, "application/json", found)
	}
}
