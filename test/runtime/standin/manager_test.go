package standin

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// A manager that accepts what the real one refuses would hide a broken request.
func TestManagerRefusesWhatTheRealOneRefuses(t *testing.T) {
	t.Parallel()
	complete := Object{"title": "A", "tmdbId": 1, "tvdbId": 2, "qualityProfileId": 7, "rootFolderPath": "/media"}
	tests := []struct {
		kind, without string
		status        int
	}{
		{"radarr", "", http.StatusCreated},
		{"radarr", "title", http.StatusCreated}, // Radarr looks the title up.
		{"radarr", "tmdbId", http.StatusBadRequest},
		{"radarr", "qualityProfileId", http.StatusBadRequest},
		{"radarr", "rootFolderPath", http.StatusBadRequest},
		{"sonarr", "", http.StatusCreated},
		{"sonarr", "title", http.StatusBadRequest},
		{"sonarr", "tvdbId", http.StatusBadRequest},
		{"sonarr", "qualityProfileId", http.StatusBadRequest},
		{"sonarr", "rootFolderPath", http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.kind+" without "+test.without, func(t *testing.T) {
			t.Parallel()
			title := maps.Clone(complete)
			delete(title, test.without)
			manager := newManager(test.kind)
			answer := post(t, manager, title)
			if answer.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", answer.Code, test.status, answer.Body)
			}
			if test.status == http.StatusBadRequest &&
				(!strings.Contains(answer.Body.String(), `"propertyName":"`+test.without+`"`) || len(manager.additions) != 0) {
				t.Fatalf("answer = %s with %d additions, want the field and none", answer.Body, len(manager.additions))
			}
		})
	}
}

func TestManagerRefusesAndCountsASecondAddition(t *testing.T) {
	t.Parallel()
	manager := newManager("radarr")
	title := Object{"title": "A", "tmdbId": 1, "qualityProfileId": 7, "rootFolderPath": "/media"}
	first, second := post(t, manager, title), post(t, manager, title)
	if first.Code != http.StatusCreated || second.Code != http.StatusBadRequest {
		t.Fatalf("statuses = %d, %d, want 201, 400", first.Code, second.Code)
	}
	if added := len(manager.Added(1)); added != 2 || len(manager.titles) != 1 {
		t.Fatalf("additions = %d of %d titles, want 2 of 1", added, len(manager.titles))
	}
}

func post(t *testing.T, manager *Manager, title Object) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(title)
	if err != nil {
		t.Fatal(err)
	}
	answer := httptest.NewRecorder()
	manager.add(answer, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(string(body))))
	return answer
}

// Checks read the titles while Bloom changes them. `make race` finds a shared map.
func TestManagerCanBeReadDuringAnUpdate(t *testing.T) {
	t.Parallel()
	manager := newManager("radarr")
	manager.Server = &Server{}
	post(t, manager, Object{"title": "A", "tmdbId": 1, "qualityProfileId": 7, "rootFolderPath": "/media"})
	var group sync.WaitGroup
	group.Go(func() {
		for range 200 {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/", strings.NewReader(`{"id":1,"monitored":true}`))
			request.SetPathValue("id", "1")
			manager.update(httptest.NewRecorder(), request)
		}
	})
	for range 200 {
		if added := manager.Sent()[1].Added; added != 1 || len(manager.UpdatedAt(1)) != 0 {
			t.Errorf("added = %d, want 1", added)
		}
	}
	group.Wait()
}

// A search counts only for what it names: the command, the exact identifier, also
// within a list, and the season.
func TestManagerCountsASearchOnlyForItsTitle(t *testing.T) {
	t.Parallel()
	// The manager follows both seasons here, and people asked for the second one only.
	season := func(number int, followed bool) Object { return Object{"seasonNumber": number, "monitored": followed} }
	base := Object{"title": "A", "qualityProfileId": 7, "rootFolderPath": "/media", "seasons": []Object{season(1, true), season(2, true)}}
	tests := []struct {
		kind, body string
		want       map[int]int
	}{
		{"radarr", `{"name":"MoviesSearch","movieIds":[1]}`, map[int]int{101: 1}},
		{"radarr", `{"name":"MoviesSearch","movieIds":[2,1]}`, map[int]int{101: 1, 102: 1}},
		{"radarr", `{"name":"MoviesSearch","movieIds":[12]}`, map[int]int{0: 1}},
		{"radarr", `{"name":"RefreshMovie","movieIds":[1]}`, map[int]int{0: 1}},
		{"sonarr", `{"name":"SeasonSearch","seriesId":1,"seasonNumber":2}`, map[int]int{101: 1}},
		{"sonarr", `{"name":"SeasonSearch","seriesId":1,"seasonNumber":1}`, map[int]int{0: 1}},
		{"sonarr", `{"name":"SeasonSearch","seriesId":12,"seasonNumber":2}`, map[int]int{0: 1}},
		{"sonarr", `{"name":"SeriesSearch","seriesId":1}`, map[int]int{0: 1}},
	}
	for _, test := range tests {
		t.Run(test.kind+test.body, func(t *testing.T) {
			t.Parallel()
			manager := newManager(test.kind)
			manager.Server = &Server{calls: []Call{{Method: http.MethodPost, Path: "/api/v3/command", Body: test.body}}}
			for _, number := range []int{101, 102} {
				title := maps.Clone(base)
				title["tmdbId"], title["tvdbId"] = number, number
				manager.Ask(number, []int{2})
				post(t, manager, title)
			}
			got := map[int]int{}
			for number, sent := range manager.Sent() {
				if sent.Searched > 0 {
					got[number] = sent.Searched
				}
			}
			if !maps.Equal(got, test.want) {
				t.Fatalf("searches = %v, want %v", got, test.want)
			}
		})
	}
}

func TestArriveChangesTheTitleThatBloomReads(t *testing.T) {
	t.Parallel()
	manager := newManager("radarr")
	post(t, manager, Object{"title": "A", "tmdbId": 1, "qualityProfileId": 7, "rootFolderPath": "/media"})
	manager.Arrive(1)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.SetPathValue("id", "1")
	answer := httptest.NewRecorder()
	manager.get(answer, request)
	if !strings.Contains(answer.Body.String(), `"hasFile":true`) {
		t.Fatalf("title = %s, want its file", answer.Body)
	}
}

func TestManagerFindsWrongSeasonsAndTags(t *testing.T) {
	t.Parallel()
	season := func(number int, followed bool) Object { return Object{"seasonNumber": number, "monitored": followed} }
	tests := map[string]struct {
		tags    []int
		seasons []Object
		wrong   int
	}{
		"as asked":       {[]int{3}, []Object{season(1, false), season(2, true)}, 0},
		"another season": {[]int{3}, []Object{season(1, true), season(2, false)}, 1},
		"one too many":   {[]int{3}, []Object{season(1, true), season(2, true)}, 1},
		"no tag":         {[]int{}, []Object{season(1, false), season(2, true)}, 1},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			manager := newManager("sonarr")
			manager.Server = &Server{}
			manager.Ask(1, []int{2})
			post(t, manager, Object{
				"title": "A", "tmdbId": 1, "tvdbId": 1, "qualityProfileId": 7, "rootFolderPath": "/media", "tags": test.tags, "seasons": test.seasons,
			})
			if got := manager.Sent()[1].Wrong; got != test.wrong {
				t.Fatalf("wrong = %d, want %d", got, test.wrong)
			}
		})
	}
}
