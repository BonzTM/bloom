package arr

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// Spec 0006, OP-1: a manager that refuses a title differs from one that is broken.
func TestClassifyTellsARefusal(t *testing.T) {
	t.Parallel()
	for status, refused := range map[int]bool{
		http.StatusBadRequest: true, http.StatusConflict: true, http.StatusUnauthorized: false,
		http.StatusNotFound: false, http.StatusServiceUnavailable: false, http.StatusNotImplemented: false,
	} {
		client := &Client{now: time.Now}
		_, _, err := client.classify("add", &http.Response{StatusCode: status, Header: http.Header{}}, nil, time.Now())
		if err == nil || errors.Is(err, core.ErrDownloadRefused) != refused {
			t.Errorf("status %d: %v, want a refusal %t", status, err, refused)
		}
	}
}
