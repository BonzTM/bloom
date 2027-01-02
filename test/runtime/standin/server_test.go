package standin

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A check that waited too long must see whether the stand-in was the slow part.
func TestCallSaysWhenItsAnswerLeft(t *testing.T) {
	const delay = 20 * time.Millisecond
	server := &Server{}
	handler := server.record(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls := server.Calls("", "/Users"); len(calls) != 1 || !calls[0].Ended.IsZero() {
			t.Errorf("before the answer the calls are %+v, want one without an end", calls)
		}
		time.Sleep(delay)
		w.WriteHeader(http.StatusNoContent)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/Users", nil))
	if calls := server.Calls("", "/Users"); len(calls) != 1 || calls[0].Ended.Sub(calls[0].At) < delay {
		t.Errorf("the calls are %+v, want one that ended %s after its begin or later", calls, delay)
	}
}
