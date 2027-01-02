package standin

import (
	"context"
	"encoding/json"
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

	clientJobs
}

// NewDownloadClients starts the clients.
func NewDownloadClients(ctx context.Context, host string) (*DownloadClients, error) {
	d := &DownloadClients{
		password: ClientPassword, session: "first",
		faults: map[string]AddFault{}, away: map[string]bool{}, before: map[string]func() bool{}, taken: map[string]func(){},
		changeFaults: map[string]AddFault{}, listed: map[string]func() bool{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sabnzbd/api", func(w http.ResponseWriter, r *http.Request) { d.answerSABnzbd(w, r, "5.2.1") })
	mux.HandleFunc("POST /old/api", func(w http.ResponseWriter, r *http.Request) { d.answerSABnzbd(w, r, "4.1.0") })
	mux.HandleFunc("POST /nzbget/jsonrpc", d.answerNZBGet)
	mux.HandleFunc("POST /qbittorrent/api/v2/auth/login", d.login)
	mux.HandleFunc("/qbittorrent/api/v2/", d.answerQBittorrent)
	server, err := serve(ctx, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if kind, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/"); d.isAway(kind) {
			http.Error(w, "<html><body>502 Bad Gateway</body></html>", http.StatusBadGateway)
			return
		}
		mux.ServeHTTP(w, r)
	}))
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

func (d *DownloadClients) isAway(kind string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.away[kind]
}

func (d *DownloadClients) answerSABnzbd(w http.ResponseWriter, r *http.Request, version string) {
	// The file is the one part with a name, and the next line begins with the boundary.
	boundary, _, _ := strings.Cut(strings.TrimPrefix(r.Header.Get("Content-Type"), "multipart/form-data; boundary="), ";")
	file, err := takeFile(r, "Content-Type: application/octet-stream\r\n\r\n", "\r\n--"+boundary)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	mode, key := r.FormValue("mode"), r.FormValue("apikey")
	switch {
	case mode == "version":
		writeText(w, "application/json", `{"version":"`+version+`"}`)
	case mode == "addfile" && (key == ClientKey || key == ClientNZBKey):
		d.addSABnzbd(w, r, file)
	case key != ClientKey:
		answerStatus(w, http.StatusForbidden, "API Key Incorrect")
	case mode == "get_cats":
		d.categories("sabnzbd")
		writeText(w, "application/json", `{"categories":["*","`+ClientCategory+`"]}`)
	case (mode == "queue" || mode == "history") && r.FormValue("name") == "delete":
		d.deleteSABnzbd(w, r, mode)
	case mode == "fullstatus":
		writeText(w, "application/json", `{"status":{"downloaddir":"/downloads/incomplete"}}`)
	case mode == "queue" || mode == "history":
		d.listSABnzbd(w, mode)
	default:
		writeText(w, "application/json", `{"status":false,"error":"not implemented"}`)
	}
}

func (d *DownloadClients) answerNZBGet(w http.ResponseWriter, r *http.Request) {
	ended := func() {
		w.Header().Set("WWW-Authenticate", `Basic realm="NZBGet"`)
		answerStatus(w, http.StatusUnauthorized, "")
	}
	if user, password, _ := r.BasicAuth(); user != ClientUser || password != ClientPassword {
		ended()
		return
	}
	var call struct {
		Method string
		Params []json.RawMessage
	}
	file, err := takeFile(r, `.nzb","`, `"`)
	if err == nil {
		err = json.NewDecoder(r.Body).Decode(&call)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d.callNZBGet(w, call.Method, call.Params, file, ended)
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
	signedIn := r.Header.Get("Cookie") == "QBT_SID_8080="+d.session
	d.mu.Unlock()
	if !signedIn {
		answerStatus(w, http.StatusForbidden, "Forbidden")
		return
	}
	switch r.Method + " " + strings.TrimPrefix(r.URL.Path, "/qbittorrent/api/v2/") {
	case "GET app/version":
		answerStatus(w, http.StatusOK, "v5.3.2")
	case "GET app/preferences":
		writeText(w, "application/json", d.preferences())
	case "GET torrents/categories":
		d.categories("qbittorrent")
		writeText(w, "application/json", `{"`+ClientCategory+`":{"name":"`+ClientCategory+`","savePath":""}}`)
	case "GET torrents/info":
		d.listQBittorrent(w, r)
	case "GET app/getDirectoryContent":
		d.folderQBittorrent(w)
	case "GET torrents/files":
		d.filesQBittorrent(w, r)
	case "POST torrents/add":
		d.addQBittorrent(w, r)
	case "POST torrents/delete":
		d.deleteQBittorrent(w, r)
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
