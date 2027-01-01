package standin

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// ManagerKey is the API key that each download manager accepts.
const ManagerKey = "stand-in-manager-key"

// Manager is a download manager, Radarr or Sonarr. It knows each title by its
// TMDB number, and keeps what Bloom added. Tests can start several.
type Manager struct {
	*Server

	resource string
	mu       sync.Mutex
	titles   []Object
}

// NewManager starts a download manager without titles. Its kind is "radarr" or "sonarr".
func NewManager(ctx context.Context, host, kind string) (*Manager, error) {
	m := &Manager{resource: "movie"}
	if kind == "sonarr" {
		m.resource = "series"
	}
	mux := http.NewServeMux()
	fixed := func(path string, answer any) {
		mux.HandleFunc("GET /api/v3/"+path, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, answer) })
	}
	fixed("system/status", Object{"appName": kind, "instanceName": kind, "version": "5.0.0"})
	fixed("qualityprofile", []Object{{"id": 7, "name": "Any quality"}})
	fixed("rootfolder", []Object{{"id": 1, "path": "/media"}})
	fixed("tag", []Object{})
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

// Added returns each accepted addition of a title, as Bloom sent it. Two entries
// mean that Bloom added the title twice.
func (m *Manager) Added(tmdbID int) []Object {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.matching("tmdbId", text(tmdbID))
}

// Searches returns the search commands. An addition carries its own search and is not one.
func (m *Manager) Searches() []Call { return m.Calls(http.MethodPost, "/api/v3/command") }

func (m *Manager) matching(field, value string) []Object {
	found := []Object{}
	for _, title := range m.titles {
		if value == "" || text(title[field]) == value {
			found = append(found, title)
		}
	}
	return slices.Clip(found)
}

func (m *Manager) list(w http.ResponseWriter, r *http.Request) {
	field := "tmdbId"
	if m.resource == "series" {
		field = "tvdbId"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	writeJSON(w, m.matching(field, r.URL.Query().Get(field)))
}

func (m *Manager) get(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	titles := m.matching("id", r.PathValue("id"))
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
	if err := decoder.Decode(&title); err != nil || title["qualityProfileId"] != json.Number("7") || title["rootFolderPath"] != "/media" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	title["id"] = len(m.titles) + 1
	m.titles = append(m.titles, title)
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, title)
}

// NewWebhook starts a message channel. Its calls are the messages.
func NewWebhook(ctx context.Context, host string) (*Server, error) {
	return serve(ctx, host, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
}
