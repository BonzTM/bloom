package standin

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// The files of the sites. NZB and Torrent are whole ones, and as small as they can be.
const (
	NZB     = `<?xml version="1.0" encoding="UTF-8"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file poster="a" date="1" subject="b"><groups><group>c</group></groups><segments><segment bytes="1" number="1">d</segment></segments></file></nzb>`
	Torrent = "d4:infod6:lengthi1e4:name1:a12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaaee"
	Magnet  = "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=linked"
	// LargestFile is the limit of Bloom for a file.
	LargestFile = 32 << 20
)

// addFiles adds /files for Usenet and /torrents, whose results lead to files of each kind, by
// their title. As at most real sites, each link has the key.
func addFiles(mux *http.ServeMux) {
	for site, titles := range map[string][]string{"files": {"whole", "page", "gone", "large", "elsewhere", "largest"}, "torrents": {"torrent", "linked"}} {
		mux.HandleFunc("GET /"+site+"/api", func(w http.ResponseWriter, r *http.Request) {
			var items strings.Builder
			for index, title := range titles {
				items.WriteString(fileItem(r.Host, title, index))
			}
			answerIndexer(w, r, items.String())
		})
	}
	mux.HandleFunc("GET /file/{name}", sendFile)
}

func fileItem(host, title string, index int) string {
	link := "http://" + host + "/file/" + title + "?apikey=" + encodedIndexerKey
	if title == "linked" {
		link = strings.ReplaceAll(Magnet, "&", "&amp;")
	}
	return fmt.Sprintf(`<item><title>%s</title><guid>%s</guid><pubDate>Fri, 01 Jan 2027 12:%02d:00 +0000</pubDate><link>%s</link><enclosure url="%[4]s" length="1000" type="application/x-nzb"/></item>`,
		title, title, index, link)
}

func sendFile(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("apikey") != IndexerKey {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	switch r.PathValue("name") {
	case "whole":
		writeText(w, "application/x-nzb", NZB)
	case "torrent":
		writeText(w, "application/x-bittorrent", Torrent)
	case "page":
		writeText(w, "text/html", "<!doctype html><html><body>Sign in</body></html>")
	case "largest":
		sendSized(w, LargestNZB())
	case "large":
		sendSized(w, sizedNZB(LargestFile+1))
	case "elsewhere": // With the key in the address of somebody else.
		http.Redirect(w, r, "https://elsewhere.example.com/file?apikey="+encodedIndexerKey, http.StatusFound)
	default: // As some real sites, with the address that was asked for.
		http.Error(w, "no file at "+r.URL.RequestURI(), http.StatusNotFound)
	}
}

// LargestNZB is NZB with spaces behind it, as large as Bloom takes a file.
var LargestNZB = sync.OnceValue(func() []byte { return sizedNZB(LargestFile) })

// sizedNZB copies, and sets no single byte: under the race detector each one costs time.
func sizedNZB(size int) []byte {
	return append([]byte(NZB), bytes.Repeat([]byte(" "), size-len(NZB))...)
}

func sendSized(w http.ResponseWriter, file []byte) {
	w.Header().Set("Content-Type", "application/x-nzb")
	w.Header().Set("Content-Length", strconv.Itoa(len(file)))
	if _, err := w.Write(file); err != nil {
		return // Bloom leaves before the end of one that is too large.
	}
}
