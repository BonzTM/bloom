package sabnzbd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	testKey = "k3y0123456789abcdef"
	nzbKey  = "nzb0123456789abcdef"
	address = "http://sab.test:8080/"
)

// standin answers as SABnzbd does. answers has the answer for each mode, and for a mode
// with a name as "mode/name".
type standin struct {
	t       *testing.T
	server  *httptest.Server
	answers map[string]func(http.ResponseWriter, request)

	mu    sync.Mutex
	calls []request
}

type request struct {
	values map[string]string
	file   string
	uri    string
	header http.Header
}

func newStandin(t *testing.T) *standin {
	t.Helper()
	s := &standin{t: t, answers: map[string]func(http.ResponseWriter, request){
		"version": says(`{"version":"5.2.1"}`), "get_cats": says(`{"categories":["*","bloom-tv"]}`),
		"queue":   says(`{"queue":{"status":"Idle","paused":false,"noofslots":0,"slots":[]}}`),
		"history": says(`{"history":{"noofslots":0,"slots":[]}}`),
	}}
	s.server = httptest.NewServer(s)
	t.Cleanup(s.server.Close)
	return s
}

func says(body string) func(http.ResponseWriter, request) { return answers(http.StatusOK, body) }

func answers(status int, body string) func(http.ResponseWriter, request) {
	return func(w http.ResponseWriter, _ request) {
		w.WriteHeader(status)
		if _, err := io.WriteString(w, body); err != nil {
			return // Bloom is gone.
		}
	}
}

func (s *standin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		s.t.Errorf("read the call: %v", err)
	}
	one := request{values: map[string]string{}, uri: r.RequestURI, header: r.Header.Clone()}
	for name, values := range r.MultipartForm.Value {
		one.values[name] = values[0]
	}
	if files := r.MultipartForm.File["name"]; len(files) == 1 {
		file, err := files[0].Open()
		if err != nil {
			s.t.Error(err)
			return
		}
		content, err := io.ReadAll(file)
		if err = errors.Join(err, file.Close()); err != nil {
			s.t.Error(err)
		}
		one.file = files[0].Filename + ":" + string(content)
	}
	s.mu.Lock()
	s.calls = append(s.calls, one)
	s.mu.Unlock()
	s.answer(w, one)
}

// answer checks the key as SABnzbd does: the NZB key may only add.
func (s *standin) answer(w http.ResponseWriter, one request) {
	mode, key := one.values["mode"], one.values["apikey"]
	handler := s.answers[mode]
	if named := s.answers[mode+"/"+one.values["name"]]; named != nil {
		handler = named
	}
	switch {
	case mode != "version" && key == "":
		answers(http.StatusForbidden, "API Key Required")(w, one)
	case mode != "version" && key != testKey && (key != nzbKey || mode != "addfile"):
		answers(http.StatusForbidden, "API Key Incorrect")(w, one)
	case mode == "addfile" && one.file == "":
		says(`{"status":false,"error":"expects one parameter"}`)(w, one)
	case handler == nil:
		says(`{"status":false,"error":"not implemented"}`)(w, one)
	default:
		handler(w, one)
	}
}

func (s *standin) received(mode string) []request {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []request
	for _, one := range s.calls {
		if mode == "" || one.values["mode"] == mode {
			found = append(found, one)
		}
	}
	return found
}

// The client may not reach this machine, so the name has a private address, and the
// dialer goes to the stand-in.
func (*standin) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
}

func (s *standin) DialContext(ctx context.Context, network, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, s.server.Listener.Addr().String())
}

func (s *standin) client(key string) *Client {
	s.t.Helper()
	client, err := New(Config{Address: address, APIKey: core.NewSecretText(key), Resolver: s, Dialer: s})
	if err != nil {
		s.t.Fatal(err)
	}
	return client
}

// recorded is a real answer of this version, without what names the machine.
func recorded(t *testing.T, version, name string) func(http.ResponseWriter, request) {
	t.Helper()
	answer, err := os.ReadFile("testdata/" + version + "-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return says(string(answer))
}

func mark(letter string) core.DownloadMark {
	return core.DownloadMark("bloom-" + strings.Repeat(letter, 26))
}

func named(title, letter string) string { return title + " [" + string(mark(letter)) + "]" }

// slot is one record, with more or other fields.
func slot(fields ...map[string]any) map[string]any {
	record := map[string]any{"nzo_id": "id", "filename": named("Film", "a"), "name": named("Film", "a"), "cat": "bloom-tv", "category": "bloom-tv", "mb": "2.00", "mbleft": "1.00", "priority": "Normal", "bytes": 5}
	for _, more := range fields {
		maps.Copy(record, more)
	}
	return record
}

func list(t *testing.T, mode string, head map[string]any, slots ...any) string {
	t.Helper()
	body := map[string]any{"noofslots": len(slots), "slots": append([]any{}, slots...)}
	maps.Copy(body, head)
	text, err := json.Marshal(map[string]any{mode: body})
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func reasonOf(t *testing.T, err error) core.DownloadClientReason {
	t.Helper()
	if err == nil {
		return ""
	}
	failed, ok := errors.AsType[*core.DownloadClientError](err)
	if !ok {
		t.Fatalf("error %T: %v", err, err)
	}
	return failed.Reason
}

func (r request) String() string {
	return fmt.Sprintf("%v %s %s %v", r.values, r.file, r.uri, r.header)
}
