package standin

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

// What the download clients accept. ClientNZBKey is the key of SABnzbd that can only add.
const (
	ClientKey      = "stand-in-client-key-51c8"
	ClientNZBKey   = "stand-in-nzb-key-9d20"
	ClientUser     = "bloom"
	ClientPassword = "stand-in-client-password-e4b7"
	ClientCategory = "bloom-tv"
)

// loginsUntilBan is how many wrong passwords qBittorrent takes from one address.
const loginsUntilBan = 5

// loginTime is how long a sign-in takes, so that two at once overlap.
const loginTime = 300 * time.Millisecond

// DownloadClients has one of each kind, each below its own path: /sabnzbd, /nzbget, and
// /qbittorrent, and /old with a SABnzbd that is too old. They answer as the real programs do.
type DownloadClients struct {
	*Server

	mu sync.Mutex
	// password is the one of qBittorrent now, and session belongs to it.
	password, session string
	wrong, logins     int
}

// NewDownloadClients starts the clients.
func NewDownloadClients(ctx context.Context, host string) (*DownloadClients, error) {
	d := &DownloadClients{password: ClientPassword, session: "first"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sabnzbd/api", func(w http.ResponseWriter, r *http.Request) { answerSABnzbd(w, r, "5.2.1") })
	mux.HandleFunc("POST /old/api", func(w http.ResponseWriter, r *http.Request) { answerSABnzbd(w, r, "4.1.0") })
	mux.HandleFunc("POST /nzbget/jsonrpc", answerNZBGet)
	mux.HandleFunc("POST /qbittorrent/api/v2/auth/login", d.login)
	mux.HandleFunc("GET /qbittorrent/api/v2/", d.answerQBittorrent)
	server, err := serve(ctx, host, mux)
	if err != nil {
		return nil, err
	}
	d.Server = server
	return d, nil
}

func answerStatus(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(status)
	if _, err := w.Write([]byte(text)); err != nil {
		return // Bloom is gone.
	}
}

func answerSABnzbd(w http.ResponseWriter, r *http.Request, version string) {
	mode, key := r.FormValue("mode"), r.FormValue("apikey")
	switch {
	case mode == "version":
		writeText(w, "application/json", `{"version":"`+version+`"}`)
	case mode == "addfile" && (key == ClientKey || key == ClientNZBKey):
		writeText(w, "application/json", `{"status":false,"error":"expects one parameter"}`)
	case key != ClientKey:
		answerStatus(w, http.StatusForbidden, "API Key Incorrect")
	case mode == "get_cats":
		writeText(w, "application/json", `{"categories":["*","`+ClientCategory+`"]}`)
	default:
		writeText(w, "application/json", `{"status":false,"error":"not implemented"}`)
	}
}

func answerNZBGet(w http.ResponseWriter, r *http.Request) {
	user, password, _ := r.BasicAuth()
	if user != ClientUser || password != ClientPassword {
		w.Header().Set("WWW-Authenticate", `Basic realm="NZBGet"`)
		answerStatus(w, http.StatusUnauthorized, "")
		return
	}
	body := make([]byte, 4096)
	length, err := r.Body.Read(body)
	result := `"26.3"`
	if call := string(body[:length]); strings.Contains(call, `"config"`) {
		result = `[{"Name":"Category1.Name","Value":"` + ClientCategory + `"}]`
	} else if !strings.Contains(call, `"version"`) {
		http.Error(w, "not implemented", http.StatusNotImplemented)
		return
	}
	if err != nil && length == 0 {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeText(w, "application/json", `{"version" : "1.1","result" : `+result+`}`)
}

func (d *DownloadClients) login(w http.ResponseWriter, r *http.Request) {
	time.Sleep(loginTime)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.logins++
	switch {
	case d.wrong >= loginsUntilBan:
		answerStatus(w, http.StatusForbidden, "Your IP address has been banned after too many failed authentication attempts.")
	case r.FormValue("username") != ClientUser || r.FormValue("password") != d.password:
		d.wrong++
		answerStatus(w, http.StatusUnauthorized, "Unauthorized")
	default:
		d.wrong = 0
		w.Header().Set("Set-Cookie", "QBT_SID_8080="+d.session+"; HttpOnly; SameSite=Strict; path=/")
		answerStatus(w, http.StatusOK, "Ok.")
	}
}

func (d *DownloadClients) answerQBittorrent(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.Header.Get("Cookie") != "QBT_SID_8080="+d.session {
		answerStatus(w, http.StatusForbidden, "Forbidden")
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/qbittorrent/api/v2/") {
	case "app/version":
		answerStatus(w, http.StatusOK, "v5.3.2")
	case "app/preferences":
		writeText(w, "application/json", `{"merge_trackers":false,"save_path":"/downloads"}`)
	case "torrents/categories":
		writeText(w, "application/json", `{"`+ClientCategory+`":{"name":"`+ClientCategory+`","savePath":""}}`)
	default:
		http.NotFound(w, r)
	}
}

// ChangePassword changes the one of qBittorrent, and ends its sessions.
func (d *DownloadClients) ChangePassword(password string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.password, d.session = password, password+" session"
}

// Logins counts how often somebody signed in to qBittorrent.
func (d *DownloadClients) Logins() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.logins
}
