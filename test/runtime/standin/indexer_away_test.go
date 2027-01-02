package standin

import (
	"net/http"
	"testing"
	"time"
)

func TestIndexerIsAwayAsAWhole(t *testing.T) {
	t.Parallel()
	sites, err := newIndexer(t.Context(), listenOn("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sites.Close(); err != nil {
			t.Error(err)
		}
	})
	want := func(when string, status int, wait string) {
		t.Helper()
		for _, path := range []string{"/newznab", "/empty", "/three"} {
			request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, sites.URL+path+"/api?t=caps", nil)
			if err != nil {
				t.Fatal(err)
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			if err := response.Body.Close(); err != nil {
				t.Error(err)
			}
			if got := response.Header.Get("Retry-After"); response.StatusCode != status || got != wait {
				t.Errorf("%s: %s answers %d and asks for %q, want %d and %q", when, path, response.StatusCode, got, status, wait)
			}
		}
	}
	want("at first", http.StatusOK, "")
	sites.Away(0)
	want("away", http.StatusServiceUnavailable, "")
	sites.Away(24 * time.Hour)
	want("away for a day", http.StatusServiceUnavailable, "86400")
	sites.Back()
	want("back", http.StatusOK, "")
}
