package nzbget

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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

const testPassword = "plum-orbit-lantern-77"

// standin answers as NZBGet does. answers has one for each method.
type standin struct {
	t       *testing.T
	server  *httptest.Server
	answers map[string]http.HandlerFunc

	mu    sync.Mutex
	calls []request
}

type request struct {
	Method string
	Params []any
	raw    string
	uri    string
	auth   string
}

func newStandin(t *testing.T) *standin {
	t.Helper()
	s := &standin{t: t, answers: map[string]http.HandlerFunc{
		"version": result(`"26.3"`), "config": result(`[{"Name":"ControlPassword","Value":"` + testPassword + `"},{"Name":"Category1.Name","Value":"bloom-tv"},{"Name":"Category1.Unpack","Value":"yes"},{"Name":"Category2.Name","Value":"plain"},{"Name":"Category3.Name","Value":""}]`),
		"status": result(`{"DownloadPaused":false}`), "listgroups": result(`[]`), "history": result(`[]`), "editqueue": result(`true`), "append": result(`7`),
	}}
	s.server = httptest.NewServer(s)
	t.Cleanup(s.server.Close)
	return s
}

func answer(status int, body string, headers ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for index := 0; index+1 < len(headers); index += 2 {
			w.Header().Set(headers[index], headers[index+1])
		}
		w.WriteHeader(status)
		if _, err := io.WriteString(w, body); err != nil {
			return // Bloom is gone.
		}
	}
}

func result(value string) http.HandlerFunc {
	return answer(http.StatusOK, "{\n\"version\" : \"1.1\",\n\"result\" : "+value+"\n}")
}

// refuses has the form of each error of NZBGet.
func refuses(code, message string) http.HandlerFunc {
	return answer(http.StatusOK, `{"version":"1.1","error":{"name":"JSONRPCError","code":`+code+`,"message":"`+message+`"}}`)
}

func lost(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }

func (s *standin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	one := request{raw: string(body), uri: r.RequestURI, auth: r.Header.Get("Authorization")}
	if err = errors.Join(err, json.Unmarshal(body, &one)); err != nil {
		s.t.Errorf("read the call: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, one)
	if one.auth != "Basic "+base64.StdEncoding.EncodeToString([]byte("bloom:"+testPassword)) {
		answer(http.StatusUnauthorized, "", "Server", "nzbget-26.3", "WWW-Authenticate", `Basic realm="NZBGet"`)(w, r)
		return
	}
	s.answers[one.Method](w, r)
}

func (s *standin) received(method string) []request {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []request
	for _, one := range s.calls {
		if method == "" || one.Method == method {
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

func (s *standin) client() *Client { return s.clientWith(testPassword) }

func (s *standin) clientWith(password string) *Client {
	s.t.Helper()
	client, err := New(Config{Address: "http://nzbget.test:6789/", Username: "bloom", Password: core.NewSecretText(password), Resolver: s, Dialer: s})
	if err != nil {
		s.t.Fatal(err)
	}
	return client
}

func recorded(t *testing.T, name string) http.HandlerFunc {
	t.Helper()
	body, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return answer(http.StatusOK, string(body))
}

func mark(letter string) core.DownloadMark {
	return core.DownloadMark("bloom-" + strings.Repeat(letter, 26))
}

// record is a finished job in the history.
func record(t *testing.T, fields map[string]any) string {
	t.Helper()
	one := map[string]any{
		"NZBID": 7, "Kind": "NZB", "NZBName": "Film [" + string(mark("a")) + "]", "Status": "SUCCESS/UNPACK", "Category": "bloom-tv",
		"DestDir": "/dst/Film", "FinalDir": "", "ParStatus": "NONE", "UnpackStatus": "SUCCESS", "DeleteStatus": "NONE",
		"FileSizeLo": 10, "FileSizeHi": 0, "HistoryTime": 1798844213,
	}
	maps.Copy(one, fields)
	body, err := json.Marshal([]any{one})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
