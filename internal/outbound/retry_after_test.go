package outbound

import (
	"net/http"
	"testing"
	"time"
)

func TestRetryAfter(t *testing.T) {
	t.Parallel()
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Duration{
		"600": 10 * time.Minute, "90000": 24 * time.Hour, "99999999999": 0, "-1": 0, "": 0, "soon": 0,
		"Fri, 01 Jan 2027 12:05:00 GMT": 5 * time.Minute, "Fri, 01 Jan 2027 11:00:00 GMT": 0,
	} {
		if got := RetryAfter(http.Header{"Retry-After": {value}}, now); got != want {
			t.Errorf("RetryAfter(%q) = %s, want %s", value, got, want)
		}
	}
}
