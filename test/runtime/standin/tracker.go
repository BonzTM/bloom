package standin

import (
	"net/http"
	"sync/atomic"
	"time"
)

const (
	// TrackerID is the definition of /tracker, which takes IndexerKey in a header.
	TrackerID = "tracker"
	// PublicTrackerID is the definition of /open-tracker, which everybody can search.
	PublicTrackerID = "opentracker"
)

const publicTrackerDefinition = `# Written for the tests of Bloom.
id: opentracker
name: Open tracker
type: public
language: en-US
links: [https://open-tracker.invalid/]
caps:
  categorymappings: [{id: 1, cat: Movies}]
  modes: {search: [q]}
search:
  paths:
    - path: api/torrents
      response: {type: json}
  inputs: {name: "{{ .Keywords }}"}
  rows: {selector: data}
  fields:
    title: {selector: name}
    download: {selector: file}
    size: {selector: size}
`

const trackerDefinition = `# Written for the tests of Bloom.
id: tracker
name: Tracker
type: private
language: en-US
links: [https://tracker.invalid/]
settings:
  - {name: apikey, type: text, label: API key}
  - {name: sort, type: select, label: Sort, default: new, options: {new: Newest, big: Largest}}
caps:
  categorymappings: [{id: 1, cat: Movies}, {id: 2, cat: TV}]
  modes: {search: [q]}
login:
  path: api/me
  method: get
  error:
    - selector: ":root:contains(\"Unauthenticated\")"
search:
  paths:
    - path: api/torrents
      response: {type: json}
  headers: {Authorization: ["Bearer {{ .Config.apikey }}"]}
  inputs: {name: "{{ .Keywords }}", sort: "{{ .Config.sort }}"}
  rows: {selector: data}
  fields:
    title: {selector: name}
    download: {selector: file}
    size: {selector: size}
`

const trackerReleases = `{"data":[{"name":"Release","file":"dl/1","size":1000}]}`

// addTracker gives Indexer two sites without its API, which the definitions above describe. It
// answers as many trackers do: a wrong key has status 200 and a message.
func addTracker(mux *http.ServeMux, hold *atomic.Bool) {
	answer := func(text string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+IndexerKey {
				writeText(w, "application/json", `{"message":"Unauthenticated."}`)
				return
			}
			for hold.Load() {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
			writeText(w, "application/json", text)
		}
	}
	mux.HandleFunc("GET /tracker/api/me", answer(`{"user":"me"}`))
	mux.HandleFunc("GET /tracker/api/torrents", answer(trackerReleases))
	mux.HandleFunc("GET /tracker/api/page", func(w http.ResponseWriter, _ *http.Request) {
		writeText(w, "text/html", "<html>We have moved on</html>")
	})
	mux.HandleFunc("GET /open-tracker/api/torrents", func(w http.ResponseWriter, _ *http.Request) {
		writeText(w, "application/json", trackerReleases)
	})
}
