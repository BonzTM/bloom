package standin

import (
	"context"
	"net/http"
)

// Collector takes the traces of Bloom. Its calls have them as they came.
type Collector struct{ *Server }

// NewCollector starts one.
func NewCollector(ctx context.Context, host string) (*Collector, error) {
	server, err := serve(ctx, host, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	return &Collector{server}, err
}
