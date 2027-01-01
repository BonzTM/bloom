package outbound

import (
	"net/http"
	"strconv"
	"time"
)

const maxRetryAfter = 24 * time.Hour

// RetryAfter is how long the other side wants to be left alone, up to 24 hours. It reads
// seconds or a date, and returns 0 without a valid value.
func RetryAfter(header http.Header, now time.Time) time.Duration {
	value := header.Get("Retry-After")
	if seconds, err := strconv.ParseUint(value, 10, 31); err == nil {
		return min(time.Duration(seconds)*time.Second, maxRetryAfter)
	}
	if at, err := http.ParseTime(value); err == nil {
		return min(max(at.Sub(now), 0), maxRetryAfter)
	}
	return 0
}
