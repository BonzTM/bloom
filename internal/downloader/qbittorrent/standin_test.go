package qbittorrent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	testPassword = "plum-orbit-lantern-77"
	testKey      = "qbt_0123456789abcdef"
	hashA        = "5343dc696f712db32bfbc7e7f873c49b4bed2dd1" // multi1.torrent
)

// standin answers as one version of qBittorrent does. answers replaces single answers.
type standin struct {
	t       *testing.T
	server  *httptest.Server
	version string
	open    bool // It lets this address in without a login.
	banned  bool
	hosts   bool // It refuses the host name.
	gateway bool // Something before it wants a sign-in of its own.
	answers map[string]http.HandlerFunc

	mu       sync.Mutex
	session  string
	sessions int
	calls    []request
	torrents []map[string]any
}

type request struct {
	path   string
	values url.Values
	file   string
	uri    string
	auth   string
}

func newStandin(t *testing.T, version string) *standin {
	t.Helper()
	s := &standin{t: t, version: version, answers: map[string]http.HandlerFunc{}}
	s.server = httptest.NewServer(s)
	t.Cleanup(s.server.Close)
	return s
}

func (s *standin) since52() bool { return s.version >= "5.2" }

func text(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		if _, err := io.WriteString(w, body); err != nil {
			return // Bloom is gone.
		}
	}
}

func (s *standin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	one := request{path: strings.TrimPrefix(r.URL.Path, "/api/v2/"), uri: r.RequestURI, auth: r.Header.Get("Authorization") + r.Header.Get("Cookie")}
	if err := r.ParseMultipartForm(1 << 20); err != nil && r.Form == nil {
		s.t.Errorf("read the call: %v", err)
	}
	one.values = r.Form
	if r.MultipartForm != nil && len(r.MultipartForm.File["torrents"]) == 1 {
		file, err := r.MultipartForm.File["torrents"][0].Open()
		if err == nil {
			content, readErr := io.ReadAll(file)
			one.file, err = string(content), readErr
		}
		if err != nil {
			s.t.Error(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, one)
	s.answer(one)(w, r)
}

func (s *standin) answer(one request) http.HandlerFunc {
	signedIn := s.open || s.session != "" && strings.Contains(one.auth, s.session) || s.since52() && one.auth == "Bearer "+testKey
	switch {
	case s.gateway:
		return text(http.StatusForbidden, "<html>Sign in")
	case s.hosts:
		return text(http.StatusUnauthorized, "Unauthorized")
	case one.path == "auth/login":
		return s.login(one)
	case !signedIn:
		return text(http.StatusForbidden, "Forbidden")
	case s.answers[one.path] != nil:
		return s.answers[one.path]
	}
	switch one.path {
	case "app/version":
		return text(http.StatusOK, "v"+s.version)
	case "app/preferences":
		return text(http.StatusOK, `{"merge_trackers":false,"save_path":"/downloads","torrent_content_remove_option":"Delete","proxy_password":"somebody's"}`)
	case "torrents/categories":
		return text(http.StatusOK, `{"bloom-tv":{"name":"bloom-tv","savePath":"/downloads/tv"},"plain":{"name":"plain","savePath":""}}`)
	case "torrents/info":
		return s.info(one)
	case "app/getDirectoryContent": // A deletion works, and the folder is empty then.
		return text(http.StatusNotFound, "Directory does not exist")
	case "torrents/delete":
		return text(http.StatusOK, "")
	default:
		return text(http.StatusNotFound, "Not Found")
	}
}

func (s *standin) login(one request) http.HandlerFunc {
	switch {
	case s.banned:
		return text(http.StatusForbidden, "Your IP address has been banned after too many failed authentication attempts.")
	case one.values.Get("username") == "admin" && one.values.Get("password") == testPassword:
		s.sessions++
		s.session = strings.Repeat("s", s.sessions) + "/+="
		name := "SID"
		if s.since52() {
			name = "QBT_SID_8080"
		}
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Set-Cookie", name+"="+s.session+"; HttpOnly; SameSite=Strict; path=/")
			text(http.StatusOK, "Ok.")(w, r)
		}
	case s.since52():
		return text(http.StatusUnauthorized, "Unauthorized")
	default:
		return text(http.StatusOK, "Fails.")
	}
}

// info filters as qBittorrent does.
func (s *standin) info(one request) http.HandlerFunc {
	found := []map[string]any{}
	for _, torrent := range s.torrents {
		id := fmt.Sprint(torrent["hash"])
		if hashes := one.values.Get("hashes"); hashes == "" || strings.Contains("|"+hashes+"|", "|"+id+"|") {
			found = append(found, torrent)
		}
	}
	body, err := json.Marshal(found)
	if err != nil {
		s.t.Error(err)
	}
	return text(http.StatusOK, string(body))
}

func (s *standin) received(path string) []request {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []request
	for _, one := range s.calls {
		if path == "" || one.path == path {
			found = append(found, one)
		}
	}
	return found
}

func (*standin) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
}

func (s *standin) DialContext(ctx context.Context, network, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, s.server.Listener.Addr().String())
}

func (s *standin) client(change ...func(*Config)) *Client {
	s.t.Helper()
	config := Config{Address: "http://qbt.test:8080/", Username: "admin", Password: core.NewSecretText(testPassword), Resolver: s, Dialer: s}
	for _, one := range change {
		one(&config)
	}
	client, err := New(config)
	if err != nil {
		s.t.Fatal(err)
	}
	return client
}

func withKey(key string) func(*Config) {
	return func(config *Config) {
		config.APIKey, config.Username, config.Password = core.NewSecretText(key), "", core.SecretText{}
	}
}

func wrongPassword(config *Config) { config.Password = core.NewSecretText("wrong") }

func recorded(t *testing.T, name string) []byte {
	t.Helper()
	answer, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

func mark(letter string) core.DownloadMark {
	return core.DownloadMark("bloom-" + strings.Repeat(letter, 26))
}

func record(fields ...map[string]any) map[string]any {
	one := map[string]any{
		"hash": hashA, "name": "Film", "state": "stalledDL", "tags": "keep, " + string(mark("a")), "category": "bloom-tv", "size": 10,
		"amount_left": 5, "content_path": "/downloads/tv/x/Film", "save_path": "/downloads/tv/x", "completion_on": -1,
	}
	for _, more := range fields {
		maps.Copy(one, more)
	}
	return one
}
