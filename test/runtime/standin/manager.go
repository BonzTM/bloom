package standin

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

// ManagerKey is the API key that each download manager accepts.
const ManagerKey = "stand-in-manager-key"

// Manager is a download manager, Radarr or Sonarr. It knows each title by its
// TMDB number, and keeps what Bloom added. Tests can start several.
type Manager struct {
	*Server

	resource, idField string
	mu                sync.Mutex
	titles            []Object
	additions         []Object
	refused           map[string]bool
	held              map[string]chan struct{}
}

// NewManager starts a download manager without titles. Its kind is "radarr" or "sonarr".
func NewManager(ctx context.Context, host, kind string) (*Manager, error) {
	m := newManager(kind)
	mux := http.NewServeMux()
	fixed := func(path string, answer any) {
		mux.HandleFunc("GET /api/v3/"+path, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, answer) })
	}
	fixed("system/status", Object{"appName": kind, "instanceName": kind, "version": "5.0.0"})
	fixed("qualityprofile", []Object{{"id": 7, "name": "Any quality"}})
	fixed("rootfolder", []Object{{"id": 1, "path": "/media"}})
	fixed("tag", []Object{{"id": 3, "label": "bloom"}})
	fixed("queue", Object{"records": []Object{}})
	mux.HandleFunc("GET /api/v3/movie/lookup/tmdb", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, lookup(r.URL.Query().Get("tmdbId")))
	})
	mux.HandleFunc("GET /api/v3/series/lookup", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, []Object{lookup(strings.TrimPrefix(r.URL.Query().Get("term"), "tmdb:"))})
	})
	mux.HandleFunc("GET /api/v3/"+m.resource, m.list)
	mux.HandleFunc("POST /api/v3/"+m.resource, m.add)
	mux.HandleFunc("GET /api/v3/"+m.resource+"/{id}", m.get)
	mux.HandleFunc("POST /api/v3/command", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, Object{"id": 1, "status": "queued"})
	})
	server, err := serve(ctx, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != ManagerKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	m.Server = server
	return m, err
}

func newManager(kind string) *Manager {
	m := &Manager{resource: "movie", idField: "tmdbId", refused: map[string]bool{}, held: map[string]chan struct{}{}}
	if kind == "sonarr" {
		m.resource, m.idField = "series", "tvdbId"
	}
	return m
}

// lookup answers for a title with this TMDB number and seasons 1 and 2.
func lookup(tmdbID string) Object {
	season := func(number int) Object {
		return Object{"seasonNumber": number, "statistics": Object{"episodeCount": 2, "episodeFileCount": 0, "totalEpisodeCount": 2}}
	}
	return Object{
		"tmdbId": json.Number(tmdbID), "tvdbId": json.Number(tmdbID), "title": "Title " + tmdbID, "hasFile": false,
		"seasons": []Object{season(1), season(2)},
	}
}

// Added returns each complete addition of a title that Bloom sent. It has the
// ones that the manager refused because it had the title already, so two entries
// mean that Bloom added the title twice.
func (m *Manager) Added(tmdbID int) []Object {
	m.mu.Lock()
	defer m.mu.Unlock()
	return matching(m.additions, "tmdbId", text(tmdbID))
}

// Refuse makes the manager refuse a title for good.
func (m *Manager) Refuse(tmdbID int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refused[text(tmdbID)] = true
}

// Hold makes the manager accept a title without an answer. The channel closes
// when the manager has the title, and Bloom does not know it yet. Bloom gives up
// after 5 seconds.
func (m *Manager) Hold(tmdbID int) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	accepted := make(chan struct{})
	m.held[text(tmdbID)] = accepted
	return accepted
}

// Updates returns the changes of titles that the manager already had.
func (m *Manager) Updates() []Call { return m.Calls(http.MethodPut, "/api/v3/") }

// Searches returns the search commands. An addition carries its own search and is not one.
func (m *Manager) Searches() []Call { return m.Calls(http.MethodPost, "/api/v3/command") }

func matching(titles []Object, field, value string) []Object {
	found := []Object{}
	for _, title := range titles {
		if value == "" || text(title[field]) == value {
			found = append(found, title)
		}
	}
	return found
}

func (m *Manager) list(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	writeJSON(w, matching(m.titles, m.idField, r.URL.Query().Get(m.idField)))
}

func (m *Manager) get(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	titles := matching(m.titles, "id", r.PathValue("id"))
	if len(titles) == 0 {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, titles[0])
}

func (m *Manager) add(w http.ResponseWriter, r *http.Request) {
	decoder := json.NewDecoder(r.Body)
	decoder.UseNumber()
	var title Object
	if err := decoder.Decode(&title); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if missing := m.missing(title); len(missing) > 0 {
		refuse(w, missing)
		return
	}
	failures, accepted := m.store(title)
	if len(failures) > 0 {
		refuse(w, failures)
		return
	}
	if accepted != nil {
		close(accepted)
		<-r.Context().Done()
		return
	}
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, title)
}

// store keeps a complete title. It returns the reasons for a refusal, or the
// channel of a title whose answer a test holds back.
func (m *Manager) store(title Object) ([]Object, chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	number := text(title["tmdbId"])
	m.additions = append(m.additions, title)
	if m.refused[number] {
		return []Object{failure("path", "The path is not writable")}, nil
	}
	if len(matching(m.titles, m.idField, text(title[m.idField]))) > 0 {
		return []Object{failure(m.idField, "This title has already been added")}, nil
	}
	title["id"] = len(m.titles) + 1
	m.titles = append(m.titles, title)
	accepted := m.held[number]
	delete(m.held, number)
	return nil, accepted
}

// missing follows the rules of MovieController in Radarr and SeriesController in
// Sonarr. Radarr needs no title beside a TMDB number, because it looks it up.
func (m *Manager) missing(title Object) []Object {
	failures := []Object{}
	if number, ok := title[m.idField].(json.Number); !ok || strings.Trim(number.String(), "-0") == "" || number[0] == '-' {
		failures = append(failures, failure(m.idField, "must be greater than 0"))
	}
	if m.resource == "series" && (title["title"] == nil || title["title"] == "") {
		failures = append(failures, failure("title", "must not be empty"))
	}
	if title["qualityProfileId"] != json.Number("7") {
		failures = append(failures, failure("qualityProfileId", "Quality Profile does not exist"))
	}
	if title["rootFolderPath"] != "/media" {
		failures = append(failures, failure("rootFolderPath", "Root folder does not exist"))
	}
	return failures
}

func failure(field, reason string) Object {
	return Object{"propertyName": field, "errorMessage": reason, "severity": "error"}
}

// refuse answers as both managers do: 400 with a list of failures.
func refuse(w http.ResponseWriter, failures []Object) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	writeJSON(w, failures)
}

// NewWebhook starts a message channel. Its calls are the messages.
func NewWebhook(ctx context.Context, host string) (*Server, error) {
	return serve(ctx, host, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
}
