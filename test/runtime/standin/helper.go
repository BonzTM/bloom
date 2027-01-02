package standin

import (
	"context"
	"net/http"
)

// HelperVersion is what the helper says about itself.
const HelperVersion = "3.5.2"

// Helper is the program that passes a bot check in a real browser. This one has none. Other
// paths have what else can be at an address that an operator enters.
type Helper struct{ *Server }

// NewHelper starts a helper on a private address.
func NewHelper(ctx context.Context, host string) (*Helper, error) {
	routes := http.NewServeMux()
	routes.HandleFunc("POST /v1", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, Object{"status": "ok", "message": "", "sessions": []string{}, "startTimestamp": 1, "endTimestamp": 2, "version": HelperVersion})
	})
	routes.HandleFunc("POST /broken/v1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		writeJSON(w, Object{"status": "error", "message": "Error: no browser", "version": HelperVersion})
	})
	routes.HandleFunc("POST /other/v1", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, Object{"status": "ok", "version": "1.0"})
	})
	routes.HandleFunc("POST /page/v1", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write([]byte("<html><title>Router</title></html>")); err != nil {
			return // Bloom has stopped.
		}
	})
	routes.HandleFunc("POST /moved/v1", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
	})
	server, err := serve(ctx, host, routes)
	return &Helper{server}, err
}
