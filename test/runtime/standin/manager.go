package standin

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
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
	asked             map[int][]int
	downloading       map[string]bool // by TMDB number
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
	mux.HandleFunc("GET /api/v3/queue", m.queue)
	mux.HandleFunc("GET /api/v3/movie/lookup/tmdb", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, lookup(r.URL.Query().Get("tmdbId")))
	})
	mux.HandleFunc("GET /api/v3/series/lookup", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, []Object{lookup(strings.TrimPrefix(r.URL.Query().Get("term"), "tmdb:"))})
	})
	mux.HandleFunc("GET /api/v3/"+m.resource, m.list)
	mux.HandleFunc("POST /api/v3/"+m.resource, m.add)
	mux.HandleFunc("GET /api/v3/"+m.resource+"/{id}", m.get)
	mux.HandleFunc("PUT /api/v3/"+m.resource+"/{id}", m.update)
	mux.HandleFunc("GET /api/v3/episode", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, []Object{{"id": 1, "monitored": false}, {"id": 2, "monitored": false}})
	})
	mux.HandleFunc("PUT /api/v3/episode/monitor", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, []Object{}) })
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
	m := &Manager{resource: "movie", idField: "tmdbId", refused: map[string]bool{}, held: map[string]chan struct{}{}, asked: map[int][]int{}, downloading: map[string]bool{}}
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

// Save returns a function that brings the titles back.
func (m *Manager) Save() func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	titles := copyAll(m.titles)
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.titles = copyAll(titles)
	}
}

// Forget removes a title, as a person does in the manager.
func (m *Manager) Forget(tmdbID int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for index := range m.titles {
		if number(m.titles[index]["tmdbId"]) == tmdbID {
			// The others keep their numbers, which count from the length of this list.
			m.titles[index] = Object{"id": m.titles[index]["id"]}
		}
	}
}

// Refuse makes the manager refuse a title for good.
func (m *Manager) Refuse(tmdbID int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refused[text(tmdbID)] = true
}

// Download puts a download for a title into the queue.
func (m *Manager) Download(tmdbID int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.downloading[text(tmdbID)] = true
}

// queue answers with one page of the downloads, like the real manager.
func (m *Manager) queue(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	records := []Object{}
	for _, title := range m.titles {
		if m.downloading[text(title["tmdbId"])] {
			records = append(records, Object{"id": len(records) + 1, m.resource + "Id": title["id"], "status": "downloading", "size": 1000, "sizeleft": 400})
		}
	}
	writeJSON(w, Object{"page": 1, "pageSize": 100, "totalRecords": len(records), "records": records})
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

// UpdatedAt returns when Bloom changed a title that the manager already had.
func (m *Manager) UpdatedAt(tmdbID int) []time.Time {
	m.mu.Lock()
	titles := matching(m.titles, "tmdbId", text(tmdbID))
	m.mu.Unlock()
	var times []time.Time
	for _, title := range titles {
		for _, call := range m.Updates() {
			if call.Path == "/api/v3/"+m.resource+"/"+text(title["id"]) {
				times = append(times, call.At)
			}
		}
	}
	return times
}

// Sent is what a manager got for one title: additions, changes of the title that
// the manager already had, and searches for it. Wrong counts the additions and the
// changes that follow other seasons than people asked for, or have other tags.
type Sent struct{ Added, Updated, Searched, Wrong int }

// Ask tells the manager which seasons of a series people asked for. Without it, a
// search for a season counts for no title.
func (m *Manager) Ask(tmdbID int, seasons []int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked[tmdbID] = seasons
}

// Sent counts by TMDB number. The entry 0 has each search that fits no title, such
// as one with another command, another identifier or a season that nobody asked for.
func (m *Manager) Sent() map[int]Sent {
	counts := map[int]Sent{}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, title := range m.additions {
		count := counts[number(title["tmdbId"])]
		count.Added++
		if m.wrong(title) {
			count.Wrong++
		}
		counts[number(title["tmdbId"])] = count
	}
	for _, call := range m.Updates() {
		if id, ok := strings.CutPrefix(call.Path, "/api/v3/"+m.resource+"/"); ok {
			tmdbID := m.tmdbID(id)
			count := counts[tmdbID]
			count.Updated++
			changed := Object{}
			if err := json.Unmarshal([]byte(call.Body), &changed); err != nil || m.wrong(changed) {
				count.Wrong++
			}
			counts[tmdbID] = count
		}
	}
	for _, call := range m.Searches() {
		for _, tmdbID := range m.searched(call.Body) {
			count := counts[tmdbID]
			count.Searched++
			counts[tmdbID] = count
		}
	}
	return counts
}

// tmdbID returns 0 for an identifier that no title has.
func (m *Manager) tmdbID(id string) int {
	for _, title := range m.titles {
		if text(title["id"]) == id {
			return number(title["tmdbId"])
		}
	}
	return 0
}

// searched returns the titles of one search command. Radarr takes a list of movies
// and Sonarr one season of one series.
func (m *Manager) searched(body string) []int {
	var command struct {
		Name         string
		MovieIDs     []int `json:"movieIds"`
		SeriesID     int   `json:"seriesId"`
		SeasonNumber *int  `json:"seasonNumber"`
	}
	if err := json.Unmarshal([]byte(body), &command); err != nil {
		return []int{0}
	}
	found := []int{}
	switch {
	case m.resource == "movie" && command.Name == "MoviesSearch":
		for _, id := range command.MovieIDs {
			found = append(found, m.tmdbID(strconv.Itoa(id)))
		}
	case m.resource == "series" && command.Name == "SeasonSearch" && command.SeasonNumber != nil:
		if tmdbID := m.tmdbID(strconv.Itoa(command.SeriesID)); slices.Contains(m.asked[tmdbID], *command.SeasonNumber) {
			found = append(found, tmdbID)
		}
	}
	if len(found) == 0 {
		return []int{0}
	}
	return found
}

// wrong reports whether an addition or a change follows other seasons than people
// asked for, or lacks the tag of the request profile.
func (m *Manager) wrong(title Object) bool {
	tags, _ := title["tags"].([]any) //nolint:errcheck // No tags is the empty list.
	if len(tags) != 1 || number(tags[0]) != 3 {
		return true
	}
	followed := []int{}
	seasons, _ := title["seasons"].([]any) //nolint:errcheck // No seasons is the empty list.
	for _, value := range seasons {
		if season, ok := value.(Object); ok && season["monitored"] == true {
			followed = append(followed, number(season["seasonNumber"]))
		}
	}
	return m.resource == "series" && !slices.Equal(followed, m.asked[number(title["tmdbId"])])
}

// ItemID returns the identifier that the manager gave a title, or nothing.
func (m *Manager) ItemID(tmdbID int) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, title := range m.titles {
		if number(title["tmdbId"]) == tmdbID {
			return text(title["id"])
		}
	}
	return ""
}

func number(value any) int {
	parsed, err := strconv.Atoi(text(value))
	if err != nil {
		return 0
	}
	return parsed
}

// Updates returns the changes of titles that the manager already had.
func (m *Manager) Updates() []Call { return m.Calls(http.MethodPut, "/api/v3/") }

// Arrive gives a title its file.
func (m *Manager) Arrive(tmdbID int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, title := range m.titles {
		if number(title["tmdbId"]) == tmdbID {
			title["hasFile"] = true
		}
	}
}

// Searches returns the search commands. An addition carries its own search and is not one.
func (m *Manager) Searches() []Call { return m.Calls(http.MethodPost, "/api/v3/command") }

func matching(titles []Object, field, value string) []Object {
	found := []Object{}
	for _, title := range titles {
		if value == "" || text(title[field]) == value {
			found = append(found, maps.Clone(title)) // A caller can read it without the lock.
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

// update replaces a title, as Bloom sends it back with its own fields changed.
func (m *Manager) update(w http.ResponseWriter, r *http.Request) {
	decoder := json.NewDecoder(r.Body)
	decoder.UseNumber()
	var changed Object
	if err := decoder.Decode(&changed); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, title := range m.titles {
		if text(title["id"]) != r.PathValue("id") {
			continue
		}
		delete(changed, "id") // The address names the title.
		maps.Copy(title, changed)
		w.WriteHeader(http.StatusAccepted)
		writeJSON(w, title)
		return
	}
	http.NotFound(w, r)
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
	m.titles = append(m.titles, maps.Clone(title)) // The answer uses the other one.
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

// Webhook is a message channel that a check can make slow.
type Webhook struct {
	*Server

	next atomic.Pointer[func()]
}

// Next runs during once, when the channel has the next message and before it answers.
func (w *Webhook) Next(during func()) { w.next.Store(&during) }

// NewSlowWebhook starts a message channel for checks that need the moment of a message.
func NewSlowWebhook(ctx context.Context, host string) (*Webhook, error) {
	channel := &Webhook{}
	server, err := serve(ctx, host, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if during := channel.next.Swap(nil); during != nil {
			(*during)()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	channel.Server = server
	return channel, err
}
