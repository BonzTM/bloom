package radarr

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Spec 0006, OP-1: what the manager has for a title that did not arrive.
func TestQueuedItemsAndFiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/queue":
			writeTestJSON(t, w, map[string]any{"totalRecords": 1, "records": []map[string]any{{"id": 7, "movieId": 18, "status": "downloading"}}})
		case "/api/v3/movie/18":
			writeTestJSON(t, w, map[string]any{"id": 18, "hasFile": false})
		case "/api/v3/movie/19":
			writeTestJSON(t, w, map[string]any{"id": 19, "hasFile": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := newTestClient(t, server)
	queue, err := client.QueuedItems(t.Context())
	if _, loading := queue.Items["18"]; err != nil || !loading || !queue.Complete || len(queue.Items) != 1 {
		t.Errorf("queue = %+v, %v", queue, err)
	}
	for id, want := range map[string]bool{"18": false, "19": true} {
		if got, err := client.HasFiles(t.Context(), id, nil); err != nil || got != want {
			t.Errorf("movie %s has files = %t, %v, want %t", id, got, err, want)
		}
	}
	if _, err := client.HasFiles(t.Context(), "20", nil); err == nil {
		t.Error("a deleted movie gives no error")
	}
}
