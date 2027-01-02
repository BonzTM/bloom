package sonarr

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Spec 0006, OP-1: what the manager has for a series that did not arrive. Each episode
// has its own download.
func TestQueuedItemsAndFiles(t *testing.T) {
	season := func(number, files int) map[string]any {
		return map[string]any{"seasonNumber": number, "statistics": map[string]any{"episodeCount": 8, "episodeFileCount": files}}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/queue":
			writeTestJSON(t, w, map[string]any{"totalRecords": 2, "records": []map[string]any{{"id": 7, "seriesId": 20}, {"id": 8, "seriesId": 20}}})
		case "/api/v3/series/20":
			writeTestJSON(t, w, map[string]any{"id": 20, "seasons": []map[string]any{season(1, 0), season(2, 3)}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := newTestClient(t, server)
	queue, err := client.QueuedItems(t.Context())
	if _, loading := queue.Items["20"]; err != nil || !loading || !queue.Complete || len(queue.Items) != 1 {
		t.Errorf("queue = %+v, %v", queue, err)
	}
	for season, want := range map[int]bool{1: false, 2: true} {
		if got, err := client.HasFiles(t.Context(), "20", []int{season}); err != nil || got != want {
			t.Errorf("season %d has files = %t, %v, want %t", season, got, err, want)
		}
	}
}
