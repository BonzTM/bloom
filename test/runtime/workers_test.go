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
	binary    = flag.String("binary", "", "the Bloom binary to check")
	realLease = flag.Bool("real-lease", false, "wait the ten minutes of a dispatch lease after the step back")
	router    = flag.String("router", "", "the file with the pages of the older version")
	routes    = flag.String("routes", "", "the API contract of the older version")
	browser   = flag.String("browser", "", "a Chrome binary, for the pages after an upgrade")
	older     = flag.String("older", "", "an older Bloom binary: check the upgrade from it, not the workers")
	address   = flag.String("address", "", "private address of this machine for the stand-ins")
	evidence  = flag.String("evidence", "", "folder for the evidence")
	memory    = flag.String("memory", "", "folder in memory for the databases, so that the disk does not decide how fast Bloom answers")
	// Binaries before 57ac91a need it. A current one must pass without it.
	repeatSync = flag.Bool("repeat-sync", false, "ask for the library sync again when it fails")
	manyTitles = flag.Bool("many-titles", false, "only the calendar, with 1,001 titles: takes about 5 minutes")
	outageTime = flag.Duration("outage", 0, "how long an outage lasts at least; it ends when every check is done")
	repository = flag.String("repo", ".", "checkout of Bloom, for its route table and the router of its web app")
	later      = flag.String("later", "", "a Bloom binary with one more migration, for a restore into a later version")
	backupSize = flag.Int64("backup-size", 64, "how large the database of the backup check is at least, in MB")
	engines    = flag.String("engines", "sqlite,postgres", "databases to check")
	// Without an operator, as versions since #251 do.
	moduleOff    = flag.Duration("module-off", 65*time.Second, "how long a module stays off without a call")
	olderSettles = flag.Bool("older-settles", false, "the older version settles an interrupted signup itself")
)

// workers has one check for each kind of background work.
var workers = []struct {
	name string
	run  func(context.Context, *testing.T, *site)
}{
	{"catalog", checkCatalog},
	{"playback", checkPlayback},
	{"imports", checkImports},
	{"access-expirer", checkAccessExpirer},
	{"invite-reconciler", checkInviteReconciler},
	{"fulfilment-dispatch", checkDispatch},
	{"fulfilment-availability", checkAvailability},
	{"notifications", checkNotifications},
	{"alerts", checkAlerts},
}

// Settings with the shortest intervals that Bloom accepts.
var settings = []string{
	"BLOOM_LOGIN_RATE_BURST=1000", "BLOOM_STATS_CACHE_TTL=0", "BLOOM_PLAYBACK_POLL_ACTIVE=1s", "BLOOM_PLAYBACK_POLL_IDLE=5s",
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
	if strings.Contains(*engines, "postgres") {
		if err := fetchDatabaseImage(); err != nil {
			fmt.Fprintln(os.Stderr, "verify-workers:", err)
			os.Exit(2)
		}
	}
	code := m.Run()
	fmt.Printf("%d of %d checks ran\n", results.finished, results.expected)
	if results.broken || results.finished != results.expected || results.expected == 0 {
		code = 2
	}
	os.Exit(code)
}

func fetchDatabaseImage() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	return harness.FetchImage(ctx)
}

// expect adds checks that must run, and returns the limit of the whole run. An
// interrupt and a closed terminal end every wait too, so the cleanup always runs.
func expect(t *testing.T, checks int, limit time.Duration) context.Context {
	t.Helper()
	results.Lock()
	results.expected += checks
	results.Unlock()
	ctx, cancel := signal.NotifyContext(t.Context(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	t.Cleanup(cancel)
	ctx, cancel = context.WithTimeout(ctx, limit)
	t.Cleanup(cancel)
	return ctx
}

func TestWorkers(t *testing.T) {
	if *older != "" || *manyTitles {
		return // TestUpgrade or TestCalendar is the one that runs.
	}
	t.Parallel()
	ctx := expect(t, len(workers)*len(strings.Split(*engines, ",")), 8*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, engine, *binary)
			s.runWorkers(ctx, t)
		})
	}
}

// runWorkers checks all of them together, because most of them wait for a minute.
func (s *site) runWorkers(ctx context.Context, t *testing.T) {
	t.Helper()
	for _, worker := range workers {
		t.Run(worker.name, func(t *testing.T) {
			t.Parallel()
			t.Cleanup(func() { record(t, s.evidence) })
			worker.run(ctx, t, s)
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
	name := t.Name()
	for _, suite := range []string{"TestWorkers/", "TestUpgrade/", "TestRollback/", "TestSignup/", "TestBackup/", "TestRestore/", "TestCalendar/", "TestDefinitions/", "Test"} {
		name = strings.TrimPrefix(name, suite)
	}
	line := fmt.Sprintf("%s\t%s\t%s\n", outcome, name, folder)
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
	// binary is the version that fills the installation.
	binary          string
	evidence        string
	database        *harness.Database
	bloom           *harness.Bloom
	api             *harness.Client
	jellyfin        *standin.Jellyfin
	serverID        string
	indexer         *standin.Indexer
	downloadClients *standin.DownloadClients
	helper          *standin.Helper
	// proxy has the settings with which Bloom reaches the stand-ins.
	proxy []string
	// repeatSync allows a second library sync, which a binary before 57ac91a needs.
	repeatSync bool
	requestSite
}

// databaseFolder is a new folder for a SQLite database, in memory when the run has one.
func databaseFolder(t *testing.T) string {
	t.Helper()
	if *memory == "" {
		return t.TempDir()
	}
	folder, err := os.MkdirTemp(*memory, "database") //nolint:usetesting // t.TempDir cannot make its folder below the one in memory.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeIt(t, func() error { return os.RemoveAll(folder) }) })
	return folder
}

// newSite starts a binary with everything around it and registers the media server. A failure here
// means that nothing was proven.
func newSite(ctx context.Context, t *testing.T, engine, name, binary string, more ...string) *site {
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
	s := &site{binary: binary, evidence: filepath.Join(*evidence, name), repeatSync: *repeatSync || (*older != "" && binary == *older)}
	must(os.MkdirAll(s.evidence, 0o700))
	database, err := harness.NewDatabase(ctx, engine, databaseFolder(t), *memory != "")
	t.Cleanup(func() { closeIt(t, database.Close) }) // A check can give the site another one.
	s.database = database
	must(err)
	s.jellyfin, err = standin.NewJellyfin(ctx, *address)
	must(err)
	t.Cleanup(func() { closeIt(t, s.jellyfin.Close); s.keepCalls(t, "jellyfin-calls", s.jellyfin.Server) })
	s.indexer, err = standin.NewIndexer(ctx, *address)
	must(err)
	t.Cleanup(func() { closeIt(t, s.indexer.Close); s.keepCalls(t, "indexer-calls", s.indexer.Server) })
	s.downloadClients, err = standin.NewDownloadClients(ctx, *address)
	must(err)
	t.Cleanup(func() {
		closeIt(t, s.downloadClients.Close)
		s.keepCalls(t, "download-client-calls", s.downloadClients.Server)
	})
	s.helper, err = standin.NewHelperFor(ctx, *address, s.indexer)
	must(err)
	t.Cleanup(func() { closeIt(t, s.helper.Close); s.keepCalls(t, "helper-calls", s.helper.Server) })
	proxy, err := s.startRequestServices(ctx, t)
	must(err)
	s.proxy = proxy
	s.bloom, err = harness.NewBloom(ctx, s.database, s.evidence, slices.Concat(proxy, settings, more)...)
	must(err)
	t.Cleanup(func() { closeIt(t, s.bloom.Stop) })
	s.bloom.Prepare = s.holdDefinitions
	must(s.bloom.Start(ctx, binary))
	s.api, err = s.bloom.SignIn(ctx, "admin", harness.OwnerPassword)
	must(err)
	var registered struct{ Server struct{ ID string } }
	must(s.api.Expect(ctx, http.StatusCreated, "media-server", http.MethodPost, "/media-servers", standin.Object{
		"kind": "jellyfin", "name": "Stand-in", "base_url": s.jellyfin.URL,
		"api_key": standin.JellyfinKey, "allow_insecure": true,
	}, &registered))
	s.serverID = registered.Server.ID
	must(s.setUpRequests(ctx))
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
