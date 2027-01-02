package standin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"
)

// HelperVersion is what the helper says about itself.
const HelperVersion = "3.5.2"

// Helper is the program that passes a bot check in a real browser. This one has none. Other
// paths have what else can be at an address that an operator enters.
type Helper struct {
	*Server

	sites *Indexer
}

// NewHelperFor starts a helper that passes the checks of these sites.
func NewHelperFor(ctx context.Context, host string, sites *Indexer) (*Helper, error) {
	helper, err := NewHelper(ctx, host)
	if err == nil {
		helper.sites = sites
	}
	return helper, err
}

// open answers as the real one does after it has passed the check of a page.
func (h *Helper) open(w http.ResponseWriter, address string) {
	page, err := url.Parse(address)
	if err != nil || h.sites == nil {
		w.WriteHeader(http.StatusInternalServerError)
		writeJSON(w, Object{"status": "error", "message": "Error: " + address, "version": HelperVersion})
		return
	}
	cookie := func(name, value string) Object {
		return Object{"name": name, "value": value, "domain": page.Hostname(), "path": "/", "httpOnly": true, "secure": false, "expiry": time.Now().Add(30 * time.Minute).Unix()}
	}
	writeJSON(w, Object{
		"status": "ok", "message": "Challenge solved!", "startTimestamp": 1, "endTimestamp": 2, "version": HelperVersion,
		"solution": Object{
			"url": address, "status": 200, "userAgent": PassBrowser,
			"cookies": []Object{cookie("cf_clearance", h.sites.newPass()), cookie("session", "of-a-guest-of-the-site")},
		},
	})
}

// NewHelper starts a helper on a private address.
func NewHelper(ctx context.Context, host string) (*Helper, error) {
	routes, helper := http.NewServeMux(), &Helper{}
	routes.HandleFunc("POST /v1", func(w http.ResponseWriter, r *http.Request) {
		var question struct{ Cmd, URL string }
		if err := json.NewDecoder(r.Body).Decode(&question); err == nil && question.Cmd == "request.get" {
			helper.open(w, question.URL)
			return
		}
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
	var err error
	helper.Server, err = serve(ctx, host, routes)
	return helper, err
}
