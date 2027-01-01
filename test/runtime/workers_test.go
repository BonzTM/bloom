//go:build runtime

// Package runtime_test proves that the background work of the built binary goes
// on. It is a black box: it uses the API as an operator does, and reads each
// result from the stand-in of the outside service or from the API.
// scripts/verify-workers.sh builds and starts it.
package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

var (
	binary   = flag.String("binary", "", "the Bloom binary to check")
	address  = flag.String("address", "", "private address of this machine for the stand-ins")
	evidence = flag.String("evidence", "", "folder for the evidence")
	// Binaries before 57ac91a need it. A current one must pass without it.
	repeatSync = flag.Bool("repeat-sync", false, "ask for the library sync again when it fails")
	outageTime = flag.Duration("outage", 0, "how long an outage lasts at least; it ends when every check is done")
	repository = flag.String("repo", ".", "checkout of Bloom, for its route table and the router of its web app")
	engines    = flag.String("engines", "sqlite,postgres", "databases to check")
)

// workers has one check for each kind of background work.
var workers = []struct {
	name string
	run  func(context.Context, *testing.T, *site)
}{
	{"playback", checkPlayback},
	{"catalog", checkCatalog},
	{"imports", checkImports},
	{"access-expirer", checkAccessExpirer},
	{"invite-reconciler", checkInviteReconciler},
	{"fulfilment-dispatch", checkDispatch},
	{"fulfilment-availability", checkAvailability},
	{"notifications", checkNotifications},
}

// Settings with the shortest intervals that Bloom accepts.
var settings = []string{
	"BLOOM_PLAYBACK_POLL_ACTIVE=1s", "BLOOM_PLAYBACK_POLL_IDLE=5s",
	"BLOOM_IMPORT_WORKER_INTERVAL=1s", "BLOOM_LIBRARY_SYNC_INTERVAL=5m", "BLOOM_INVITE_RECONCILE_INTERVAL=1s",
	"BLOOM_REQUEST_AVAILABILITY_INTERVAL=1m", "BLOOM_NOTIFY_WORKER_INTERVAL=1s",
}

// Two intervals are fixed at one minute: the access expirer, and the search for
// new media servers by the playback manager. One minute is also the shortest
// interval for availability. The rest is time for the work itself.
const (
	minutePass = time.Minute + 20*time.Second
	shortPass  = 40 * time.Second
)

// results counts the finished checks. A check that never ran must not look like a pass.
var results struct {
	sync.Mutex
	expected int
	finished int
	broken   bool
}

func TestMain(m *testing.M) {
	flag.Parse()
	if *binary == "" || *evidence == "" || standin.CheckAddress(*address) != nil {
		fmt.Fprintln(os.Stderr, "verify-workers: start it with scripts/verify-workers.sh; it needs -binary, -evidence and a private -address")
		os.Exit(2)
	}
	code := m.Run()
	fmt.Printf("%d of %d checks ran\n", results.finished, results.expected)
	if results.broken || results.finished != results.expected || results.expected == 0 {
		code = 2
	}
	os.Exit(code)
}

// expect adds checks that must run, and returns the limit of the whole run. An
// interrupt and a closed terminal end every wait too, so the cleanup always runs.
func expect(t *testing.T, checks int) context.Context {
	t.Helper()
	results.Lock()
	results.expected += checks
	results.Unlock()
	ctx, cancel := signal.NotifyContext(t.Context(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	t.Cleanup(cancel)
	ctx, cancel = context.WithTimeout(ctx, 6*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func TestWorkers(t *testing.T) {
	t.Parallel()
	ctx := expect(t, len(workers)*len(strings.Split(*engines, ",")))
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, engine)
			for _, worker := range workers {
				t.Run(worker.name, func(t *testing.T) {
					t.Parallel()
					t.Cleanup(func() { record(t, s.evidence) })
					worker.run(ctx, t, s)
				})
			}
		})
	}
}

func record(t *testing.T, folder string) {
	t.Helper()
	outcome := "PASS"
	if t.Failed() {
		outcome = "FAIL"
	}
	results.Lock()
	defer results.Unlock()
	results.finished++
	line := fmt.Sprintf("%s\t%s\t%s\n", outcome, strings.TrimPrefix(strings.TrimPrefix(t.Name(), "TestWorkers/"), "Test"), folder)
	fmt.Print(line)
	file, err := os.OpenFile(filepath.Join(*evidence, "results.tsv"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = file.WriteString(line)
		err = errors.Join(err, file.Close())
	}
	if err != nil {
		t.Errorf("keep the result: %v", err)
	}
}

// site is one installation with the outside services that it uses.
type site struct {
	evidence string
	bloom    *harness.Bloom
	api      *harness.Client
	jellyfin *standin.Jellyfin
	serverID string
	requestSite
}

// newSite starts everything and registers the media server. A failure here
// means that nothing was proven.
func newSite(ctx context.Context, t *testing.T, engine, name string, more ...string) *site {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			results.Lock()
			results.broken = true
			results.Unlock()
			t.Fatal(err)
		}
	}
	s := &site{evidence: filepath.Join(*evidence, name)}
	must(os.MkdirAll(s.evidence, 0o700))
	database, err := harness.NewDatabase(ctx, engine, t.TempDir())
	t.Cleanup(func() { closeIt(t, database.Close) })
	must(err)
	s.jellyfin, err = standin.NewJellyfin(ctx, *address)
	must(err)
	t.Cleanup(func() { closeIt(t, s.jellyfin.Close); s.keepCalls(t, "jellyfin-calls", s.jellyfin.Server) })
	proxy, err := s.startRequestServices(ctx, t)
	must(err)
	bloom, err := harness.NewBloom(ctx, database, s.evidence, slices.Concat(proxy, settings, more)...)
	must(err)
	t.Cleanup(func() { closeIt(t, bloom.Stop) })
	s.bloom = bloom
	must(bloom.Start(ctx, *binary))
	s.api, err = bloom.SignIn(ctx, "admin", harness.OwnerPassword)
	must(err)
	var registered struct{ Server struct{ ID string } }
	must(s.api.Expect(ctx, http.StatusCreated, "media-server", http.MethodPost, "/media-servers", standin.Object{
		"kind": "jellyfin", "name": "Stand-in", "base_url": s.jellyfin.URL,
		"api_key": standin.JellyfinKey, "allow_insecure": true,
	}, &registered))
	s.serverID = registered.Server.ID
	must(s.setUpRequests(ctx, bloom))
	return s
}

func closeIt(t *testing.T, stop func() error) {
	t.Helper()
	if err := stop(); err != nil {
		t.Error(err)
	}
}

func (s *site) keepCalls(t *testing.T, name string, server *standin.Server) {
	t.Helper()
	calls, err := json.MarshalIndent(server.Calls("", ""), "", " ")
	if err == nil {
		err = os.WriteFile(filepath.Join(s.evidence, name+".json"), calls, 0o600)
	}
	if err != nil {
		t.Errorf("keep the calls: %v", err)
	}
}

// do sends one request and stops the check when the answer has another status.
func (s *site) do(ctx context.Context, t *testing.T, status int, name, method, path string, input, output any) {
	t.Helper()
	if err := s.api.Expect(ctx, status, name, method, path, input, output); err != nil {
		t.Fatal(err)
	}
}

// wait stops the check when its condition does not become true in time.
func (s *site) wait(ctx context.Context, t *testing.T, limit time.Duration, what string, check func(context.Context) error) {
	t.Helper()
	if err := harness.Eventually(ctx, limit, check); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}
