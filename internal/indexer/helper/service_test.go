package helper_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/helper"
	"github.com/BonzTM/bloom/internal/testutil"
)

const (
	home  = "http://helper.test:8191"
	ready = `{"status":"ok","message":"","sessions":[],"startTimestamp":1,"endTimestamp":2,"version":"3.5.2"}`
)

// fixture is a service whose network leads every address to one server.
type fixture struct {
	*helper.Service

	names  map[string][]string
	on     bool
	closed error

	stored *core.IndexerHelper
	server *httptest.Server

	mu        sync.Mutex // Guards what the goroutines of the server and the client write.
	connected []string
	received  []string
}

func newFixture(t *testing.T, answer http.HandlerFunc) *fixture {
	t.Helper()
	f := &fixture{names: map[string][]string{"helper.test": {"10.0.0.5"}}, on: true}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		f.mu.Lock()
		f.received = append(f.received, r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type")+" "+string(body))
		f.mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(f.server.Close)
	service, err := helper.NewService(helper.Dependencies{
		Store: f, Clock: testutil.NewFakeClock(time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)), Gate: f,
		Enabled: func(context.Context) (bool, error) { return f.on, nil }, Resolver: f, Dialer: f,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.Service = service
	return f
}

func says(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		if _, err := io.WriteString(w, body); err != nil {
			return // Bloom reads only the beginning of a large page.
		}
	}
}

// calls are the requests that the server has got so far.
func (f *fixture) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.received)
}

// dialed are the addresses of the connections so far.
func (f *fixture) dialed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.connected)
}

func (f *fixture) Do(ctx context.Context, call func(context.Context) error) error {
	if f.closed != nil {
		return f.closed
	}
	return call(ctx)
}

func (f *fixture) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if literal, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{literal}, nil
	}
	var found []netip.Addr
	for _, address := range f.names[host] {
		found = append(found, netip.MustParseAddr(address))
	}
	return found, nil
}

func (f *fixture) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	f.mu.Lock()
	f.connected = append(f.connected, address)
	f.mu.Unlock()
	return (&net.Dialer{}).DialContext(ctx, network, f.server.Listener.Addr().String())
}

func (f *fixture) IndexerHelper(context.Context) (core.IndexerHelper, error) {
	if f.stored == nil {
		return core.IndexerHelper{}, core.ErrNotFound
	}
	return *f.stored, nil
}

func (f *fixture) SaveIndexerHelper(_ context.Context, one core.IndexerHelper) error {
	f.stored = &one
	return nil
}

func (f *fixture) DeleteIndexerHelper(context.Context) error {
	f.stored = nil
	return nil
}

func reasonOf(err error) string {
	if failed, ok := errors.AsType[*core.IndexerHelperError](err); ok {
		return string(failed.Reason)
	}
	if wrong, ok := errors.AsType[*core.InvalidArgumentError](err); ok {
		return wrong.Field + " " + wrong.Code
	}
	return ""
}

func TestSaveStoresAHelperThatAnswers(t *testing.T) {
	t.Parallel()
	f := newFixture(t, says(http.StatusOK, ready))
	first, version, err := f.Save(t.Context(), home)
	if err != nil || version != "3.5.2" || f.stored == nil || *f.stored != first || first.Address != home || !core.ValidID(first.ID) {
		t.Fatalf("saved %+v, %q, %v, and %+v is stored", first, version, err, f.stored)
	}
	if want := []string{`POST /v1 application/json {"cmd":"sessions.list"}`}; !slices.Equal(f.calls(), want) {
		t.Errorf("the helper got %q, want %q", f.calls(), want)
	}
	again, _, err := f.Save(t.Context(), home)
	if err != nil || again != first {
		t.Errorf("the same address again gave %+v, %v", again, err)
	}
	other, _, err := f.Save(t.Context(), home+"/v1/")
	if err != nil || other.ID == first.ID || !strings.HasPrefix(f.calls()[2], "POST /v1 ") {
		t.Errorf("another address gave %+v, %v, and the calls %q", other, err, f.calls())
	}
}

// What is not a helper is never stored, and the operator reads why.
func TestSaveRefusesWhatIsNoHelper(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		answer http.HandlerFunc
		want   string
	}{
		"a web page":                 {says(http.StatusOK, "<html><title>Router</title></html>"), "not_a_helper"},
		"a page that is not there":   {says(http.StatusNotFound, "<html>404</html>"), "not_a_helper"},
		"another program with JSON":  {says(http.StatusOK, `{"status":"ok","version":"1.0"}`), "not_a_helper"},
		"a text for the version":     {says(http.StatusOK, strings.Replace(ready, "3.5.2", strings.Repeat("long ", 20), 1)), "not_a_helper"},
		"a list":                     {says(http.StatusOK, `[]`), "not_a_helper"},
		"a proxy that wants a login": {says(http.StatusUnauthorized, ready), "not_a_helper"},
		"a redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/login", http.StatusFound)
		}, "not_a_helper"},
		"a broken helper": {says(http.StatusInternalServerError, `{"status":"error","message":"Error: no browser","version":"3.5.2"}`), "helper_failed"},
		"no answer": {func(w http.ResponseWriter, _ *http.Request) {
			connection, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				err = connection.Close()
			}
			if err != nil {
				t.Error(err)
			}
		}, "unreachable"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, test.answer)
			if _, _, err := f.Save(t.Context(), home); reasonOf(err) != test.want || f.stored != nil || len(f.calls()) != 1 {
				t.Errorf("the error is %v, %+v is stored, and %d calls arrived", err, f.stored, len(f.calls()))
			}
		})
	}
}

// An answer has at most 1 MiB. Both are good answers of a helper, and only their size differs.
func TestTheLimitOfAnAnswer(t *testing.T) {
	t.Parallel()
	for size, want := range map[int]string{1 << 20: "", 1<<20 + 1: "not_a_helper"} {
		body := strings.Replace(ready, `"message":""`, `"message":"`+strings.Repeat("x", size-len(ready))+`"`, 1)
		if len(body) != size || !json.Valid([]byte(body)) {
			t.Fatalf("the answer has %d bytes, want JSON of %d", len(body), size)
		}
		f := newFixture(t, says(http.StatusOK, body))
		if _, _, err := f.Save(t.Context(), home); reasonOf(err) != want || (err == nil) != (want == "") {
			t.Errorf("an answer of %d bytes: %v, want %q", size, err, want)
		}
	}
}

// The machine of the helper is busy, and no answer comes. That is its failure, and the list of
// connections says so.
func TestAHelperThatDoesNotAnswerInTime(t *testing.T) {
	t.Parallel()
	f := newFixture(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	f.stored = &core.IndexerHelper{ID: "one", Address: home}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := f.CheckConnection(ctx, "one"); reasonOf(err) != "timeout" {
		t.Errorf("the check: %v, want timeout", err)
	}
}

// IX-10 for the address of the helper: 0 connections at each refused one.
func TestSaveKeepsTheAddressRules(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		address  string
		resolved []string
		want     string
	}{
		"a private address":               {address: "http://10.0.0.5:8191"},
		"a name with a private address":   {address: home, resolved: []string{"10.0.0.5"}},
		"a name with a public address":    {address: home, resolved: []string{"203.0.113.5"}},
		"loopback":                        {address: "http://127.0.0.1:8191", want: "address forbidden_address"},
		"loopback as IPv6":                {address: "http://[::1]:8191", want: "address forbidden_address"},
		"loopback inside of IPv6":         {address: "http://[::ffff:127.0.0.1]:8191", want: "address forbidden_address"},
		"localhost":                       {address: "http://localhost:8191", resolved: []string{"127.0.0.1"}, want: "address forbidden_address"},
		"a name of this machine":          {address: home, resolved: []string{"127.0.1.1"}, want: "address forbidden_address"},
		"a name with two addresses":       {address: home, resolved: []string{"10.0.0.5", "127.0.0.1"}, want: "address forbidden_address"},
		"link-local":                      {address: "http://169.254.10.10:8191", want: "address forbidden_address"},
		"the metadata of a cloud":         {address: home, resolved: []string{"100.100.100.200"}, want: "address forbidden_address"},
		"a user in the address":           {address: "http://me:secret@10.0.0.5:8191", want: "address invalid"},
		"a query":                         {address: home + "/?a=b", want: "address invalid"},
		"no address":                      {address: "", want: "address invalid"},
		"an address without http":         {address: "10.0.0.5:8191", want: "address invalid"},
		"a name that does not exist here": {address: "http://nowhere.test:8191", want: "unreachable"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, says(http.StatusOK, ready))
			f.names["helper.test"], f.names["localhost"] = test.resolved, test.resolved
			_, _, err := f.Save(t.Context(), test.address)
			if reasonOf(err) != test.want || (err == nil) != (test.want == "") {
				t.Errorf("the error is %v, want %q", err, test.want)
			}
			if connected := len(f.dialed()) != 0; connected != (test.want == "") || connected != (f.stored != nil) {
				t.Errorf("connections to %q, and %+v is stored", f.dialed(), f.stored)
			}
		})
	}
}

// The operator who enters localhost reads what to enter in its place.
func TestTheMessageForLocalhostSaysWhatToEnter(t *testing.T) {
	t.Parallel()
	f := newFixture(t, says(http.StatusOK, ready))
	_, _, err := f.Save(t.Context(), "http://127.0.0.1:8191")
	wrong, ok := errors.AsType[*core.InvalidArgumentError](err)
	if !ok || !strings.Contains(wrong.Message, "in your network, such as http://192.168.1.20:8191") {
		t.Errorf("the error is %+v", err)
	}
}

func TestTheConnectionIsThereWhileTheModuleIsOn(t *testing.T) {
	t.Parallel()
	f := newFixture(t, says(http.StatusOK, ready))
	connections := func() []core.Connection {
		t.Helper()
		found, err := f.Connections(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	if got := connections(); len(got) != 0 {
		t.Errorf("without a helper there are %+v", got)
	}
	saved, _, err := f.Save(t.Context(), home)
	if err != nil {
		t.Fatal(err)
	}
	if got := connections(); len(got) != 1 || got[0] != (core.Connection{Kind: core.ConnectionIndexerHelper, ID: saved.ID, Name: "Bot-check helper"}) {
		t.Errorf("the connections are %+v", got)
	}
	if err := f.CheckConnection(t.Context(), saved.ID); err != nil {
		t.Errorf("a good helper: %v", err)
	}
	if err := f.CheckConnection(t.Context(), "another"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("the helper from before: %v", err)
	}
	f.on = false
	if got := connections(); len(got) != 0 {
		t.Errorf("while the module is off there are %+v", got)
	}
}

// Somebody turns the module off while Bloom checks the helper. That is no failure of it.
func TestNoCallWhileTheModuleIsOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t, says(http.StatusOK, ready))
	f.stored = &core.IndexerHelper{ID: "one", Address: home}
	f.closed = core.ErrModuleOff
	if err := f.CheckConnection(t.Context(), "one"); !errors.Is(err, core.ErrModuleOff) || reasonOf(err) != "" {
		t.Errorf("the check: %v", err)
	}
	if _, _, err := f.Save(t.Context(), "http://10.0.0.6:8191"); !errors.Is(err, core.ErrModuleOff) || f.stored.ID != "one" || len(f.dialed()) != 0 {
		t.Errorf("the save: %v, stored %+v, connections to %q", err, f.stored, f.dialed())
	}
}

func TestRemoveTurnsItOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t, says(http.StatusOK, ready))
	f.stored = &core.IndexerHelper{ID: "one", Address: home}
	for range 2 {
		if err := f.Remove(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Get(t.Context()); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("after the removal: %v", err)
		}
	}
}
