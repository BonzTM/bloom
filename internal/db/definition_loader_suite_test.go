package db_test

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/sets"
)

const setCommit = "0123456789abcdef0123456789abcdef01234567"

// loaderSuite is an installation with Indexers on and no set yet. Its source is at
// sets.test, in the network of the operator.
type loaderSuite struct {
	*definitionSuite

	log    *bytes.Buffer
	mu     sync.Mutex
	off    bool
	calls  int
	dialed []string
	answer http.HandlerFunc
	server *httptest.Server
}

func runDefinitionLoaderEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	for name, test := range map[string]func(*testing.T, *loaderSuite){
		"SD-1 the first set is loaded once":               testDefinitionsLoad,
		"SD-1 two processes load it once":                 testDefinitionsTwoProcesses,
		"SD-1 the other process was faster":               testDefinitionsLateProcess,
		"SD-1 a failed source is tried again after waits": testDefinitionsFailures,
		"SD-1 an address that Bloom never calls":          testDefinitionsRefusedAddress,
		"SD-1 no call while the module is off":            testDefinitionsModuleOff,
		"a restart in the middle is no failure":           testDefinitionsRestart,
		"a set that the database refuses":                 testDefinitionsNotStored,
	} {
		t.Run("definition loader: "+name, func(t *testing.T) { test(t, newLoaderSuite(t, pool, driver)) })
	}
}

func newLoaderSuite(t *testing.T, pool *sql.DB, driver config.Driver) *loaderSuite {
	t.Helper()
	s := &loaderSuite{definitionSuite: newDefinitionSuite(t, pool, driver), log: &bytes.Buffer{}}
	s.exec(t, "INSERT INTO definition_source (id, address, hosts) VALUES (1, 'http://sets.test/set.zip', 'files.test more.test')")
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.calls++
		answer := s.answer
		s.mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(s.server.Close)
	s.serve(goodSet(t))
	return s
}

// sendBytes ignores a failure: the loader has gone away, and its test says so.
func sendBytes(w http.ResponseWriter, data []byte) {
	if _, err := w.Write(data); err != nil {
		return
	}
}

func (s *loaderSuite) serve(archive []byte) {
	s.respond(func(w http.ResponseWriter, _ *http.Request) { sendBytes(w, archive) })
}

func (s *loaderSuite) respond(answer http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = answer
}

func (s *loaderSuite) takeCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	calls := s.calls
	s.calls = 0
	return calls
}

// Do is the switch of the module.
func (s *loaderSuite) Do(ctx context.Context, call func(context.Context) error) error {
	s.mu.Lock()
	off := s.off
	s.mu.Unlock()
	if off {
		return core.ErrModuleOff
	}
	return call(ctx)
}

func (s *loaderSuite) turn(off bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.off = off
}

func (s *loaderSuite) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if literal, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{literal}, nil
	}
	return map[string][]netip.Addr{
		"sets.test":  {netip.MustParseAddr("10.0.0.5")},
		"files.test": {netip.MustParseAddr("203.0.113.5")},
		"new.test":   {netip.MustParseAddr("203.0.113.9")},
		"local.test": {netip.MustParseAddr("127.0.0.1")},
	}[host], nil
}

func (s *loaderSuite) DialContext(ctx context.Context, _, address string) (net.Conn, error) {
	s.mu.Lock()
	s.dialed = append(s.dialed, address)
	s.mu.Unlock()
	return (&net.Dialer{}).DialContext(ctx, "tcp", s.server.Listener.Addr().String())
}

func (s *loaderSuite) loader(t *testing.T) *sets.Loader {
	t.Helper()
	loader, err := sets.NewLoader(sets.Dependencies{
		Source: s.store, Writer: s.store, Gate: s, Clock: s.clock, Logger: slog.New(slog.NewTextHandler(s.log, nil)),
		Resolver: s, Dialer: s,
	})
	if err != nil {
		t.Fatal(err)
	}
	return loader
}

// goodSet has one site, and one file that Bloom cannot read.
func goodSet(t *testing.T) []byte {
	t.Helper()
	good, err := os.ReadFile("../indexer/definition/testdata/api.yml")
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for name, text := range map[string]string{
		"Sets/LICENSE": "The Test License\n", "Sets/definitions/v11/api.yml": string(good), "Sets/definitions/v11/broken.yml": "id: [",
	} {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: name, Modified: time.Date(2026, 12, 29, 11, 12, 40, 0, time.UTC)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(writer.SetComment(setCommit), writer.Close()); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func testDefinitionsLoad(t *testing.T, s *loaderSuite) {
	t.Helper()
	loader := s.loader(t)
	for range 3 {
		if err := loader.RunOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if calls := s.takeCalls(); calls != 1 {
		t.Errorf("%d calls, want one", calls)
	}
	s.wantTexts(t, map[string]string{
		"SELECT COUNT(*) FROM definition_sets":       "1",
		"SELECT address FROM definition_sets":        "http://sets.test/set.zip",
		"SELECT version FROM definition_sets":        setCommit,
		"SELECT license FROM definition_sets":        "The Test License",
		"SELECT length(sha256) FROM definition_sets": "64",
		"SELECT COUNT(*) FROM definition_sets WHERE published_at > '2026-12-29' AND published_at < '2026-12-30'": "1",
		"SELECT COUNT(*) FROM definitions":                                               "2",
		"SELECT format FROM definitions WHERE site_id = 'api' AND problem = ''":          "11",
		"SELECT name FROM definitions WHERE site_id = 'api' AND length(content) > 99":    "Api",
		"SELECT problem FROM definitions WHERE site_id = 'broken'":                       "line 1, file: the file is not valid YAML",
		"SELECT COUNT(*) FROM definition_source WHERE lease_token = '' AND failures = 0": "1",
	})
	if !strings.Contains(s.log.String(), "definitions=2 unreadable=1") {
		t.Errorf("the log says %s", s.log)
	}
}

func testDefinitionsTwoProcesses(t *testing.T, s *loaderSuite) {
	t.Helper()
	archive := goodSet(t)
	s.respond(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(50 * time.Millisecond)
		sendBytes(w, archive)
	})
	var running sync.WaitGroup
	for range 2 {
		loader := s.loader(t)
		running.Go(func() {
			for range 20 {
				if err := loader.RunOnce(t.Context()); err != nil {
					t.Error(err)
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
	running.Wait()
	if calls := s.takeCalls(); calls != 1 {
		t.Errorf("%d calls, want one", calls)
	}
	s.wantTexts(t, map[string]string{"SELECT COUNT(*) FROM definition_sets": "1"})
}

// lateProcess has read that there is no set, and then the other process is done before
// it claims the work.
type lateProcess struct {
	core.DefinitionSourceStore

	other sync.Once
	first func()
}

func (p *lateProcess) DefinitionSource(ctx context.Context) (core.DefinitionSourceState, error) {
	state, err := p.DefinitionSourceStore.DefinitionSource(ctx)
	p.other.Do(p.first)
	return state, err
}

func testDefinitionsLateProcess(t *testing.T, s *loaderSuite) {
	t.Helper()
	other := s.loader(t)
	late, err := sets.NewLoader(sets.Dependencies{
		Source: &lateProcess{DefinitionSourceStore: s.store, first: func() {
			if err := other.RunOnce(t.Context()); err != nil {
				t.Error(err)
			}
		}},
		Writer: s.store, Gate: s, Clock: s.clock, Logger: slog.New(slog.DiscardHandler), Resolver: s, Dialer: s,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := late.RunOnce(t.Context()); err != nil || s.takeCalls() != 1 {
		t.Errorf("the set was loaded again: %v", err)
	}
}

func testDefinitionsFailures(t *testing.T, s *loaderSuite) {
	t.Helper()
	loader, whole := s.loader(t), goodSet(t)
	status := func(code int, header ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			if len(header) > 0 {
				w.Header().Set("Retry-After", header[0])
			}
			w.WriteHeader(code)
		}
	}
	// One failure after the other, so the waits of spec 0004 grow.
	for index, step := range []struct {
		name   string
		answer http.HandlerFunc
		want   string
		wait   time.Duration
	}{
		{"the source is away", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, "the source cannot be reached", time.Minute},
		{"a cut archive", func(w http.ResponseWriter, _ *http.Request) { sendBytes(w, whole[:len(whole)/2]) }, "the file is not a whole .zip archive", 5 * time.Minute},
		{"a cut connection", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(whole)))
			sendBytes(w, whole[:len(whole)/2])
		}, "the source cannot be reached", 10 * time.Minute},
		{"another host", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://new.test/set.zip", http.StatusFound)
		}, "the source sends Bloom to the host new.test, which is not allowed", 20 * time.Minute},
		{"a moved archive", status(http.StatusNotFound), "the source answered with status 404", 40 * time.Minute},
		{"a limit", status(http.StatusTooManyRequests, "7200"), "the source answered with status 429", 2 * time.Hour},
		{"a web page", func(w http.ResponseWriter, _ *http.Request) { sendBytes(w, []byte("<html>")) }, "the file is not a whole .zip archive", time.Hour},
	} {
		s.respond(step.answer)
		if err := loader.RunOnce(t.Context()); err == nil {
			t.Errorf("%s: no error for the log", step.name)
		}
		state := s.state(t)
		if state.Failure != step.want || state.Failures != index+1 || state.SetID != "" ||
			state.RetryAt == nil || !state.RetryAt.Equal(s.clock.Now().Add(step.wait)) {
			t.Errorf("%s: %+v, want %q and a wait of %s", step.name, state, step.want, step.wait)
		}
		s.takeCalls()
		s.clock.Advance(step.wait - time.Second)
		if err := loader.RunOnce(t.Context()); err != nil || s.takeCalls() != 0 {
			t.Errorf("%s: a call before the wait is over, %v", step.name, err)
		}
		s.clock.Advance(time.Second)
	}
	if got := strings.Join(s.dialed, " "); strings.Contains(got, "203.0.113.9") {
		t.Errorf("connections to %s, and one is the refused host", got)
	}
	// The source is back, and its archive is at a host that the operator allowed.
	s.respond(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "sets.test" {
			http.Redirect(w, r, "http://files.test/set.zip", http.StatusFound)
			return
		}
		sendBytes(w, whole)
	})
	if err := loader.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if state := s.state(t); state.SetID == "" || state.Failures != 0 || state.Failure != "" || state.RetryAt != nil {
		t.Errorf("after the good answer: %+v", state)
	}
}

func testDefinitionsRefusedAddress(t *testing.T, s *loaderSuite) {
	t.Helper()
	for address, want := range map[string]string{
		"http://127.0.0.1/set.zip":              "Bloom cannot use the address of the source",
		"http://169.254.169.254/latest/set.zip": "Bloom cannot use the address of the source",
		"http://local.test/set.zip":             "the address of the source is one that Bloom never calls",
		"file:///etc/passwd":                    "Bloom cannot use the address of the source",
	} {
		s.exec(t, "UPDATE definition_source SET failures = 0, retry_at = NULL, address = '"+address+"'")
		if err := s.loader(t).RunOnce(t.Context()); err == nil {
			t.Errorf("%s: no error for the log", address)
		}
		if got := s.state(t).Failure; got != want {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
	if len(s.dialed) != 0 {
		t.Errorf("connections to %v, want none", s.dialed)
	}
}

func testDefinitionsModuleOff(t *testing.T, s *loaderSuite) {
	t.Helper()
	loader := s.loader(t)
	s.turn(true)
	for range 3 {
		if err := loader.RunOnce(t.Context()); err != nil {
			t.Error(err)
		}
	}
	if calls, state := s.takeCalls(), s.state(t); calls != 0 || state.Failures != 0 || state.RetryAt != nil {
		t.Errorf("%d calls while it is off, and %+v", calls, state)
	}
	// It goes off while the source answers with a redirect. That is a call of its own, and
	// does not start any more.
	s.turn(false)
	s.respond(func(w http.ResponseWriter, r *http.Request) {
		s.turn(true)
		http.Redirect(w, r, "http://files.test/set.zip", http.StatusFound)
	})
	if err := loader.RunOnce(t.Context()); err != nil {
		t.Error(err)
	}
	if calls, state := s.takeCalls(), s.state(t); calls != 1 || state.Failures != 0 || state.SetID != "" {
		t.Errorf("%d calls to both hosts, and %+v", calls, state)
	}
	s.serve(goodSet(t))
	s.turn(false)
	// The claim was given back, so the next process does not wait for the lease.
	if err := s.loader(t).RunOnce(t.Context()); err != nil || s.state(t).SetID == "" {
		t.Errorf("no set after the module went on: %v", err)
	}
}

func testDefinitionsRestart(t *testing.T, s *loaderSuite) {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	s.respond(func(_ http.ResponseWriter, r *http.Request) {
		stop()
		<-r.Context().Done()
	})
	if err := s.loader(t).RunOnce(ctx); err != nil {
		t.Error(err)
	}
	if state := s.state(t); state.Failures != 0 || state.Failure != "" || state.SetID != "" {
		t.Errorf("after the stop: %+v", state)
	}
	s.serve(goodSet(t))
	if err := s.loader(t).RunOnce(t.Context()); err != nil || s.state(t).SetID == "" {
		t.Errorf("no set after the restart: %v", err)
	}
	// A process that was killed leaves its lease behind, and the next one waits for its end.
	s.exec(t, "UPDATE definition_source SET current_set_id = NULL, load_wanted = TRUE")
	s.claim(t)
	s.takeCalls()
	if err := s.loader(t).RunOnce(t.Context()); err != nil || s.takeCalls() != 0 {
		t.Errorf("a call during the lease of another process: %v", err)
	}
	s.clock.Advance(3 * time.Minute)
	if err := s.loader(t).RunOnce(t.Context()); err != nil || s.state(t).SetID == "" {
		t.Errorf("no set after the lease: %v", err)
	}
}

// A full disk or a lost database must not make Bloom download the set every 15 seconds.
func testDefinitionsNotStored(t *testing.T, s *loaderSuite) {
	t.Helper()
	loader, err := sets.NewLoader(sets.Dependencies{
		Source: s.store, Writer: fullDisk{}, Gate: s, Clock: s.clock, Logger: slog.New(slog.DiscardHandler), Resolver: s, Dialer: s,
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := loader.RunOnce(t.Context()); err != nil && !errors.Is(err, errFullDisk) {
			t.Error(err)
		}
	}
	state := s.state(t)
	if calls := s.takeCalls(); calls != 1 || state.Failures != 1 || state.Failure != "Bloom could not store the set, and its log says why" {
		t.Errorf("%d calls, and %+v", calls, state)
	}
}

var errFullDisk = errors.New("database or disk is full")

type fullDisk struct{}

func (fullDisk) UseDefinitionSet(context.Context, string, core.DefinitionSet) error {
	return errFullDisk
}
