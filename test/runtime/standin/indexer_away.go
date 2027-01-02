package standin

import (
	"net/http"
	"strconv"
	"time"
)

// Away makes every site answer 503, and ask for a wait when there is one. Back ends it.
func (i *Indexer) Away(wait time.Duration) { i.away.Store(&wait) }

// Back makes every site work again after Away.
func (i *Indexer) Back() { i.away.Store(nil) }

func (i *Indexer) orAway(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wait := i.away.Load()
		if wait == nil {
			next.ServeHTTP(w, r)
			return
		}
		if *wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	})
}
