package standin

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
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
