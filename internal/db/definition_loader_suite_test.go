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
	"slices"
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
		"SD-1 another source, and a source that is wrong": testDefinitionsAnotherSource,
		"SD-1 trying again keeps the newest source":       testDefinitionsRetry,
		"SD-1 an upload is used and never replaced":       testDefinitionsUpload,
		"SD-7 a newer set is found once a day":            testDefinitionsDailyLook,
		"SD-7 a look that fails":                          testDefinitionsFailedLook,
		"SD-7 the set before":                             testDefinitionsSetBefore,
		"SD-7 going back to an upload":                    testDefinitionsBackToUpload,
		"SD-7 a process loads when somebody goes back":    testDefinitionsBackDuringLoad,
		"one upload at a time is in memory":               testDefinitionsTwoUploads,
		"the page shows one moment":                       testDefinitionsOneMoment,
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
	return setVersion(t, "1")
}

// setVersion is another archive for each version, with the same files.
func setVersion(t *testing.T, version string) []byte {
	t.Helper()
	good, err := os.ReadFile("../indexer/definition/testdata/api.yml")
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for name, text := range map[string]string{
		"Sets/LICENSE": "The Test License\n", "Sets/VERSION": version, "Sets/definitions/v11/api.yml": string(good), "Sets/definitions/v11/broken.yml": "id: [",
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

func (s *loaderSuite) manager(t *testing.T) *sets.Manager {
	t.Helper()
	manager, err := sets.NewManager(s.store, s, s.clock, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

func testDefinitionsAnotherSource(t *testing.T, s *loaderSuite) {
	t.Helper()
	loader, manager := s.loader(t), s.manager(t)
	if err := loader.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	first := s.state(t).SetID
	for name, test := range map[string]struct {
		address, field string
		hosts          []string
	}{
		"this computer": {"http://127.0.0.1/set.zip", "address", nil}, "cloud metadata": {"http://169.254.169.254/set.zip", "address", nil},
		"a file": {"file:///etc/passwd", "address", nil}, "a password in it": {"https://me:secret@sets.test/set.zip", "address", nil},
		"a key in it": {"https://sets.test/set.zip?key=secret", "address", nil}, "a whole address as a host": {"https://sets.test/set.zip", "allowed_hosts", []string{"https://files.test"}},
		"hosts for the public one": {"", "allowed_hosts", []string{"files.test"}},
	} {
		_, err := manager.SetSource(t.Context(), test.address, test.hosts)
		if wrong, ok := errors.AsType[*core.InvalidArgumentError](err); !ok || wrong.Field != test.field || strings.Contains(wrong.Message, "secret") {
			t.Errorf("%s: %v, want a refusal of %s", name, err, test.field)
		}
	}
	if state := s.state(t); state.Wanted || state.Address != "http://sets.test/set.zip" {
		t.Errorf("a refused source changed the state: %+v", state)
	}
	// Another process loads from the old source when the operator names a new one.
	late := s.claim(t)
	state, err := manager.SetSource(t.Context(), "http://new.test/other.zip", []string{"files.test"})
	if err != nil || state.IsDefault || state.Source.Address != "http://new.test/other.zip" || !state.Source.Wanted || state.Set == nil {
		t.Errorf("the new source: %+v, %v", state, err)
	}
	if err = s.store.UseDefinitionSet(t.Context(), late, s.definitionSet(t, "late")); !errors.Is(err, core.ErrDefinitionLeaseLost) {
		t.Errorf("the set of the old source is used: %v", err)
	}
	// It is away first, and the set in use stays until it works.
	s.respond(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	if err = loader.RunOnce(t.Context()); err == nil || s.state(t).SetID != first || s.state(t).Failures != 1 {
		t.Errorf("after a failure of the new source: %+v, %v", s.state(t), err)
	}
	// Saving it again ends the wait.
	s.serve(goodSet(t))
	if _, err = manager.SetSource(t.Context(), "http://new.test/other.zip", nil); err != nil {
		t.Fatal(err)
	}
	if err = loader.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	state, err = manager.State(t.Context())
	if err != nil || state.Set == nil || state.Set.Set.Address != "http://new.test/other.zip" || state.Source.Wanted || state.Source.SetID == first ||
		state.Set.Definitions != 2 || state.Set.Unreadable != 1 || len(state.Set.Problems) != 1 || state.Set.Problems[0].SiteID != "broken" {
		t.Errorf("after the new source worked: %+v, %v", state, err)
	}
	// The public source again, by its name or by its address.
	for _, address := range []string{"", sets.DefaultAddress} {
		if state, err := manager.SetSource(t.Context(), address, nil); err != nil || !state.IsDefault || state.Source.Address != sets.DefaultAddress || len(state.Source.Hosts) != 1 {
			t.Errorf("the public source: %+v, %v", state, err)
		}
		s.wantTexts(t, map[string]string{"SELECT address FROM definition_source": ""})
	}
}

// Two administrators: one still sees that the old source failed, and the other has entered
// a new one, which failed too. The first one chooses "Try again now".
func testDefinitionsRetry(t *testing.T, s *loaderSuite) {
	t.Helper()
	loader, manager := s.loader(t), s.manager(t)
	if _, err := manager.Retry(t.Context()); err != nil {
		t.Errorf("without a failure: %v", err)
	}
	away := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	s.respond(away)
	if err := loader.RunOnce(t.Context()); err == nil {
		t.Fatal("the source is not away")
	}
	if _, err := manager.SetSource(t.Context(), "http://new.test/other.zip", []string{"files.test"}); err != nil {
		t.Fatal(err)
	}
	if err := loader.RunOnce(t.Context()); err == nil || s.state(t).RetryAt == nil {
		t.Fatalf("%+v, %v, want a wait", s.state(t), err)
	}
	s.takeCalls()
	s.serve(goodSet(t))
	if err := loader.RunOnce(t.Context()); err != nil || s.takeCalls() != 0 {
		t.Errorf("a call during the wait, %v", err)
	}
	state, err := manager.Retry(t.Context())
	if err != nil || state.Source.Failures != 0 || state.Source.Failure != "" || state.Source.RetryAt != nil || !state.Source.Wanted ||
		state.Source.Address != "http://new.test/other.zip" || !slices.Equal(state.Source.Hosts, []string{"files.test"}) {
		t.Errorf("after trying again: %+v, %v", state, err)
	}
	// A process that loads meanwhile keeps its turn, so the source gets no second call.
	busy := s.claim(t)
	if _, err = manager.Retry(t.Context()); err != nil || s.claim(t) != "" {
		t.Errorf("trying again ends the load of another process: %v", err)
	}
	if err = s.store.ReleaseDefinitionSource(t.Context(), busy, s.state(t)); err != nil {
		t.Fatal(err)
	}
	if err = loader.RunOnce(t.Context()); err != nil || s.takeCalls() != 1 {
		t.Errorf("the load after trying again: %v", err)
	}
	s.wantTexts(t, map[string]string{"SELECT address FROM definition_sets": "http://new.test/other.zip"})
	// With a set, there is nothing to try again.
	if state, err := manager.Retry(t.Context()); err != nil || state.Source.Wanted {
		t.Errorf("with a set: %+v, %v", state, err)
	}
}

func archiveOf(data []byte) func() ([]byte, error) {
	return func() ([]byte, error) { return data, nil }
}

func testDefinitionsUpload(t *testing.T, s *loaderSuite) {
	t.Helper()
	manager := s.manager(t)
	// Bloom has no connection, and the operator has no set yet.
	s.exec(t, "DELETE FROM definition_source")
	if _, err := manager.Upload(t.Context(), archiveOf([]byte("<html>"))); err == nil || err.Error() != "the file is not a whole .zip archive" {
		t.Errorf("a web page: %v", err)
	}
	state, err := manager.Upload(t.Context(), archiveOf(goodSet(t)))
	if err != nil || state.Set == nil || state.Set.Set.Address != "" || state.Set.Set.Version != setCommit || state.Set.Definitions != 2 || state.Source.Wanted {
		t.Fatalf("the upload: %+v, %v", state, err)
	}
	for range 3 {
		s.clock.Advance(time.Hour)
		if err = s.loader(t).RunOnce(t.Context()); err != nil {
			t.Error(err)
		}
	}
	if calls := s.takeCalls(); calls != 0 || s.state(t).SetID != state.Source.SetID {
		t.Errorf("%d calls after an upload, want none", calls)
	}
	// The operator asks for the public source, sees that it cannot be reached, and uploads.
	if _, err = manager.SetSource(t.Context(), "", nil); err != nil {
		t.Fatal(err)
	}
	if again, err := manager.Upload(t.Context(), archiveOf(goodSet(t))); err != nil || again.Source.SetID == state.Source.SetID || again.Source.Wanted {
		t.Errorf("the second upload: %+v, %v", again, err)
	}
	s.wantTexts(t, map[string]string{"SELECT COUNT(*) FROM definition_sets": "2", "SELECT previous_set_id FROM definition_source": state.Source.SetID})
}

// Two people upload at once. The second archive is received only when the first is stored.
func testDefinitionsTwoUploads(t *testing.T, s *loaderSuite) {
	t.Helper()
	manager, archive := s.manager(t), goodSet(t)
	received, goOn, second := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var running sync.WaitGroup
	running.Go(func() {
		if _, err := manager.Upload(t.Context(), func() ([]byte, error) {
			close(received)
			<-goOn
			return archive, nil
		}); err != nil {
			t.Error(err)
		}
	})
	<-received
	running.Go(func() {
		if _, err := manager.Upload(t.Context(), func() ([]byte, error) {
			close(second)
			return archive, nil
		}); err != nil {
			t.Error(err)
		}
	})
	// A third person gives up while they wait, and nothing of theirs arrives.
	left, leave := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer leave()
	if _, err := manager.Upload(left, func() ([]byte, error) {
		t.Error("the third archive is received")
		return archive, nil
	}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("who gives up gets %v", err)
	}
	select {
	case <-second:
		t.Error("two archives are in memory")
	default:
	}
	close(goOn)
	running.Wait()
}

// An operator looks at the page while sets change. What they see belongs together.
func testDefinitionsOneMoment(t *testing.T, s *loaderSuite) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for count := range 60 {
			set := s.definitionSet(t, strconv.Itoa(count%5+2))
			for number := range count % 5 {
				set.Definitions = append(set.Definitions, core.SiteDefinition{SiteID: "more-" + strconv.Itoa(number), Format: 11, Problem: "x"})
			}
			if err := s.store.UploadDefinitionSet(t.Context(), set); err != nil {
				t.Error(err)
			}
		}
	}()
	defer func() { <-done }()
	for looking := true; looking; {
		select {
		case <-done:
			looking = false
		default:
		}
		source, set, err := s.store.DefinitionState(t.Context(), 100)
		if err != nil {
			t.Fatal(err)
		}
		if set != nil && (source.SetID != set.Set.ID || set.Set.Version != strconv.Itoa(set.Definitions) || len(set.Problems) != set.Unreadable || set.Unreadable != set.Definitions-1) {
			t.Fatalf("mixed: %+v, %+v", source, set)
		}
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

func (fullDisk) KeepDefinitionSet(context.Context, string, time.Time) error { return errFullDisk }

func (fullDisk) UseDefinitionSet(context.Context, string, core.DefinitionSet) error {
	return errFullDisk
}

// look runs the loader until nothing is due, and returns the calls at the source.
func (s *loaderSuite) look(t *testing.T) int {
	t.Helper()
	for range 3 {
		if err := s.loader(t).RunOnce(t.Context()); err != nil {
			t.Error(err)
		}
	}
	return s.takeCalls()
}

func testDefinitionsDailyLook(t *testing.T, s *loaderSuite) {
	t.Helper()
	s.look(t)
	first := s.state(t).SetID
	s.clock.Advance(23*time.Hour + 59*time.Minute)
	if calls := s.look(t); calls != 0 {
		t.Errorf("%d calls within the first day", calls)
	}
	s.clock.Advance(time.Hour + time.Minute)
	if calls := s.look(t); calls != 1 || s.state(t).SetID != first {
		t.Errorf("%d calls after a day, and the set is another one: %t", calls, s.state(t).SetID != first)
	}
	s.serve(setVersion(t, "2"))
	s.clock.Advance(25 * time.Hour)
	if calls := s.look(t); calls != 1 || s.state(t).SetID == first {
		t.Errorf("%d calls for a newer set, and it is used: %t", calls, s.state(t).SetID != first)
	}
	s.wantTexts(t, map[string]string{"SELECT previous_set_id FROM definition_source": first, "SELECT COUNT(*) FROM definition_sets": "2"})
	// Saving the source again asks for its set at once. The same one is not stored twice,
	// because then the set before would be the same too.
	if _, err := s.manager(t).SetSource(t.Context(), "http://sets.test/set.zip", nil); err != nil {
		t.Fatal(err)
	}
	if calls := s.look(t); calls != 1 || s.state(t).Wanted {
		t.Errorf("%d calls after saving the source again, %+v", calls, s.state(t))
	}
	s.wantTexts(t, map[string]string{"SELECT previous_set_id FROM definition_source": first})
	// A version without the daily look stored this set.
	s.exec(t, "UPDATE definition_source SET next_look_at = NULL")
	if calls := s.look(t); calls != 1 {
		t.Errorf("%d calls after an upgrade", calls)
	}
	// Nobody replaces an upload.
	if _, err := s.manager(t).Upload(t.Context(), archiveOf(goodSet(t))); err != nil {
		t.Fatal(err)
	}
	s.clock.Advance(72 * time.Hour)
	if calls := s.look(t); calls != 0 {
		t.Errorf("%d calls after an upload", calls)
	}
}

// The source is away for two tries. The set in use stays, and nothing says "loading".
func testDefinitionsFailedLook(t *testing.T, s *loaderSuite) {
	t.Helper()
	s.look(t)
	first := s.state(t).SetID
	s.clock.Advance(25 * time.Hour)
	s.respond(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	for try, wait := range []time.Duration{time.Minute, 5 * time.Minute} {
		if err := s.loader(t).RunOnce(t.Context()); err == nil {
			t.Error("the source is not away")
		}
		if state := s.state(t); s.takeCalls() != 1 || state.Failures != try+1 || state.Wanted || state.SetID != first {
			t.Errorf("after try %d: %+v", try+1, state)
		}
		if calls := s.look(t); calls != 0 {
			t.Errorf("%d calls during the wait", calls)
		}
		s.clock.Advance(wait)
	}
	// The page shows the failure until the result of the next look is known.
	for _, answer := range []struct {
		before bool
		do     func() error
	}{{false, func() error { return nil }}, {true, func() error { _, err := s.manager(t).Retry(t.Context()); return err }}} {
		s.exec(t, "UPDATE definition_source SET retry_at = '2999-01-01T00:00:00.000000Z'")
		if err := answer.do(); err != nil {
			t.Fatal(err)
		}
		if state, err := s.manager(t).State(t.Context()); err != nil || state.IsLooking != answer.before {
			t.Errorf("looking: %t, %v, want %t", state.IsLooking, err, answer.before)
		}
	}
	s.serve(goodSet(t))
	if calls := s.look(t); calls != 1 || s.state(t).Failures != 0 || s.state(t).Failure != "" || s.state(t).RetryAt != nil {
		t.Errorf("%d calls when it is back, %+v", calls, s.state(t))
	}
}

// The newest set is bad, and the operator goes back. Bloom leaves that one alone, and takes
// the next.
func testDefinitionsSetBefore(t *testing.T, s *loaderSuite) {
	t.Helper()
	manager := s.manager(t)
	s.look(t)
	first := s.state(t).SetID
	if state, err := manager.State(t.Context()); err != nil || state.Before != nil {
		t.Errorf("with one set: %+v, %v", state.Before, err)
	}
	if _, err := manager.UseBefore(t.Context(), first); !errors.Is(err, core.ErrDefinitionSetChanged) {
		t.Errorf("going back without a set before: %v", err)
	}
	s.serve(setVersion(t, "2"))
	s.clock.Advance(25 * time.Hour)
	s.look(t)
	second := s.state(t).SetID
	state, err := manager.State(t.Context())
	if err != nil || state.Before == nil || state.Before.Set.ID != first || state.Before.Set.Version != setCommit || state.Before.Set.Address != "http://sets.test/set.zip" {
		t.Fatalf("with two sets: %+v, %v", state.Before, err)
	}
	if _, err = manager.UseBefore(t.Context(), second); !errors.Is(err, core.ErrDefinitionSetChanged) {
		t.Errorf("going back to the set in use: %v", err)
	}
	if state, err = manager.UseBefore(t.Context(), first); err != nil || state.Source.SetID != first || state.Before == nil || state.Before.Set.ID != second {
		t.Errorf("going back: %+v, %v", state, err)
	}
	// Another administrator sent the same, and does not go forward again.
	if _, err = manager.UseBefore(t.Context(), first); !errors.Is(err, core.ErrDefinitionSetChanged) || s.state(t).SetID != first {
		t.Errorf("the second one: %v", err)
	}
	s.clock.Advance(25 * time.Hour)
	if calls := s.look(t); calls != 1 || s.state(t).SetID != first {
		t.Errorf("%d calls, and the bad set is used again: %t", calls, s.state(t).SetID != first)
	}
	// Who names a source wants its set, also the one that was skipped.
	if _, err = manager.SetSource(t.Context(), "http://new.test/other.zip", nil); err != nil {
		t.Fatal(err)
	}
	if calls := s.look(t); calls != 1 || s.state(t).SetAddress != "http://new.test/other.zip" {
		t.Errorf("%d calls after another source with that set, %+v", calls, s.state(t))
	}
	s.serve(setVersion(t, "3"))
	s.clock.Advance(25 * time.Hour)
	if calls := s.look(t); calls != 1 || slices.Contains([]string{first, second}, s.state(t).SetID) {
		t.Errorf("%d calls, and the next set is used: %t", calls, s.state(t).SetID != first)
	}
}

func testDefinitionsBackDuringLoad(t *testing.T, s *loaderSuite) {
	t.Helper()
	s.look(t)
	first := s.state(t).SetID
	s.serve(setVersion(t, "2"))
	s.clock.Advance(25 * time.Hour)
	s.look(t)
	late := s.claim(t)
	if _, err := s.manager(t).UseBefore(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UseDefinitionSet(t.Context(), late, s.definitionSet(t, "late")); !errors.Is(err, core.ErrDefinitionLeaseLost) || s.state(t).SetID != first {
		t.Errorf("the set that was under way: %v", err)
	}
}

// An upload, then a source that works, then one that is away. The operator goes back to the
// upload, and no source replaces it, also when the last one answers again.
func testDefinitionsBackToUpload(t *testing.T, s *loaderSuite) {
	t.Helper()
	manager := s.manager(t)
	state, err := manager.Upload(t.Context(), archiveOf(setVersion(t, "own")))
	if err != nil {
		t.Fatal(err)
	}
	uploaded := state.Source.SetID
	if _, err = manager.SetSource(t.Context(), "http://sets.test/set.zip", nil); err != nil {
		t.Fatal(err)
	}
	s.look(t)
	downloaded := s.state(t).SetID
	s.respond(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	if _, err = manager.SetSource(t.Context(), "http://new.test/other.zip", nil); err != nil {
		t.Fatal(err)
	}
	if err = s.loader(t).RunOnce(t.Context()); err == nil {
		t.Fatal("the source is not away")
	}
	if state, err = manager.UseBefore(t.Context(), uploaded); err != nil || state.Source.SetID != uploaded || state.Source.Wanted || state.IsLooking || state.Source.Failures != 0 {
		t.Errorf("going back: %+v, %v", state, err)
	}
	s.takeCalls()
	s.serve(setVersion(t, "2"))
	s.clock.Advance(72 * time.Hour)
	if calls := s.look(t); calls != 0 || s.state(t).SetID != uploaded {
		t.Errorf("%d calls, and the upload is replaced: %t", calls, s.state(t).SetID != uploaded)
	}
	// Forward again, to a set of a source. The daily look goes on, at the address of now.
	if _, err = manager.UseBefore(t.Context(), downloaded); err != nil {
		t.Fatal(err)
	}
	if calls := s.look(t); calls != 1 || s.state(t).SetAddress != "http://new.test/other.zip" {
		t.Errorf("%d calls, and the set is from %s", calls, s.state(t).SetAddress)
	}
}
