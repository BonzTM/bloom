package runtime_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/runtime"
)

func TestSwitchAcrossTwoProcessesSQLite(t *testing.T) {
	t.Parallel()
	cfg := baseConfig(t, "127.0.0.1:0")
	runSwitchSuite(t, cfg)
}

const trialJobs = 150

// runSwitchSuite is the part of IX-2 and DL-14 that every module with a switch gets
// from the runtime: two Blooms, each in its own process of the operating system, share
// a database and a list of jobs. The module goes off in the middle, stays off over a restart, and goes on again.
func runSwitchSuite(t *testing.T, cfg config.Config) {
	t.Helper()
	pool := trialDatabase(t, cfg)
	service := &outsideService{calls: make(map[string]int)}
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	start := func() [2]*trialProcess {
		return [2]*trialProcess{
			startTrialProcess(t, cfg, server.URL+"/first", time.Minute),
			startTrialProcess(t, cfg, server.URL+"/second", time.Minute),
		}
	}

	addJobs(t, pool, 0, 5)
	blooms := start()
	blooms[0].awaitRunning(t)
	blooms[1].awaitRunning(t)
	time.Sleep(2 * time.Second)
	if got := service.count("/"); got != 0 {
		t.Fatalf("%d calls before the module was ever on", got)
	}
	blooms[0].switchTrial(t, true)
	addJobs(t, pool, 5, trialJobs)
	eventually(t, "both Blooms send jobs", func() bool { return service.count("/first/") > 2 && service.count("/second/") > 2 })

	release := service.holdNext()
	eventually(t, "a call is under way", service.holds)
	blooms[1].switchTrial(t, false)
	answered := service.count("/")
	done := jobsIn(t, pool, "done")
	release()
	eventually(t, "the call under way is recorded", func() bool { return jobsIn(t, pool, "done") == done+1 })
	time.Sleep(3 * time.Second)
	for _, bloom := range blooms {
		bloom.stop(t)
	}
	blooms = start()
	blooms[0].awaitRunning(t)
	blooms[1].awaitRunning(t)
	time.Sleep(3 * time.Second)
	if got := service.count("/"); got != answered {
		t.Errorf("%d calls after the answer", got-answered)
	}
	// The switch can stop a worker between its claim of a job and the answer of the database.
	// Such a job was not sent, and waits for the end of its lease.
	claimed := jobsWithLease(t, pool)
	if waiting := jobsIn(t, pool, "waiting"); waiting == 0 || claimed > len(blooms) || waiting+claimed+done+1 != trialJobs {
		t.Errorf("jobs: %d wait, %d have a lease and %d are done, want some waiting, one lease for each Bloom at most, and %d together",
			waiting, claimed, done+1, trialJobs)
	}

	blooms[0].switchTrial(t, true)
	eventually(t, "every job is done", func() bool { return jobsIn(t, pool, "done") == trialJobs })
	service.assertEachJobOnce(t)
	for _, bloom := range blooms {
		bloom.stop(t)
	}
}

func trialDatabase(t *testing.T, cfg config.Config) *sql.DB {
	t.Helper()
	// As in a deployment, one process migrates before several start.
	if err := runtime.Migrate(t.Context(), cfg, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := db.Open(t.Context(), cfg.Database, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("open the database: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if _, err := pool.ExecContext(t.Context(), runtime.TrialSchema); err != nil {
		t.Fatalf("prepare the trial module: %v", err)
	}
	return pool
}

// addJobs adds the jobs from first up to the last one.
func addJobs(t *testing.T, pool *sql.DB, first, last int) {
	t.Helper()
	for job := first; job < last; job++ {
		if _, err := pool.ExecContext(t.Context(), fmt.Sprintf("INSERT INTO trial_jobs VALUES (%d, 'waiting', 0)", job)); err != nil {
			t.Fatalf("add a job: %v", err)
		}
	}
}

// trialProcess is a Bloom with the trial module in a process of its own.
type trialProcess struct {
	command *exec.Cmd
	output  *lockedBuffer
	done    chan struct{}
	err     error
}

const trialEnvironment = "BLOOM_TEST_TRIAL"

type trialSettings struct {
	Driver  config.Driver
	DSN     string
	Address string
	Lease   time.Duration
}

// TestTrialProcess is the program of a trialProcess. It checks nothing by itself.
func TestTrialProcess(t *testing.T) {
	encoded := os.Getenv(trialEnvironment)
	if encoded == "" {
		return
	}
	var settings trialSettings
	if err := json.Unmarshal([]byte(encoded), &settings); err != nil {
		t.Fatal(err)
	}
	cfg := baseConfig(t, "127.0.0.1:0")
	cfg.Database.Driver, cfg.Database.DSN = settings.Driver, settings.DSN
	cfg.Bootstrap.Password = config.NewSecret([]byte(sessionRestartPassword))
	pool, err := db.Open(t.Context(), cfg.Database, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pool.Close() }()
	ctx, stop := signal.NotifyContext(t.Context(), syscall.SIGTERM)
	defer stop()
	deps := runtime.TrialDependencies(pool, settings.Address, settings.Lease)
	if err := runtime.Run(ctx, cfg, runtime.Streams{Log: os.Stdout, Audit: io.Discard}, deps); err != nil {
		t.Fatal(err)
	}
}

func startTrialProcess(t *testing.T, cfg config.Config, address string, lease time.Duration) *trialProcess {
	t.Helper()
	settings, err := json.Marshal(trialSettings{Driver: cfg.Database.Driver, DSN: cfg.Database.DSN, Address: address, Lease: lease})
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	process := &trialProcess{output: &lockedBuffer{}, done: make(chan struct{})}
	process.command = exec.CommandContext(t.Context(), program, "-test.run=^TestTrialProcess$")
	process.command.Env = append(os.Environ(), trialEnvironment+"="+string(settings))
	process.command.Stdout, process.command.Stderr = process.output, process.output
	if err := process.command.Start(); err != nil {
		t.Fatalf("start a Bloom: %v", err)
	}
	go func() {
		process.err = process.command.Wait()
		close(process.done)
	}()
	t.Cleanup(func() {
		if err := process.command.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("kill a Bloom: %v", err)
		}
		<-process.done
	})
	return process
}

func (p *trialProcess) awaitRunning(t *testing.T) {
	t.Helper()
	eventually(t, "a Bloom runs", func() bool {
		select {
		case <-p.done:
			t.Fatalf("a Bloom did not start: %v\n%s", p.err, p.output.String())
		default:
		}
		return strings.Contains(p.output.String(), "http listening")
	})
}

func (p *trialProcess) stop(t *testing.T) {
	t.Helper()
	if err := p.command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Errorf("stop a Bloom: %v", err)
	}
	p.wait(t)
	if p.err != nil {
		t.Errorf("a Bloom ended with %v:\n%s", p.err, p.output.String())
	}
}

func (p *trialProcess) wait(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
	case <-time.After(30 * time.Second):
		t.Fatalf("a Bloom did not end:\n%s", p.output.String())
	}
}

// lockedBuffer takes the output of a process while the test reads it.
type lockedBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *lockedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(data)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// A worker that panics ends its own Bloom at once, as the workers of today do. The
// other Bloom goes on, and takes over the job when its lease ends.
func TestAPanicOfASwitchedWorkerLosesNoWork(t *testing.T) {
	t.Parallel()
	cfg := baseConfig(t, "127.0.0.1:0")
	pool := trialDatabase(t, cfg)
	service := &outsideService{calls: make(map[string]int), panicAt: "/first/"}
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	first := startTrialProcess(t, cfg, server.URL+"/first", 2*time.Second)
	first.awaitRunning(t)
	second := startTrialProcess(t, cfg, server.URL+"/second", 2*time.Second)
	second.awaitRunning(t)

	second.switchTrial(t, true)
	addJobs(t, pool, 0, trialJobs)
	first.wait(t)
	if first.err == nil || !strings.Contains(first.output.String(), "panic: the trial module panics") {
		t.Fatalf("the first Bloom ended with %v:\n%s", first.err, first.output.String())
	}
	eventually(t, "the other Bloom does every job", func() bool { return jobsIn(t, pool, "done") == trialJobs })
	if got := service.count("/first/"); got != 1 {
		t.Errorf("the first Bloom sent %d jobs, want the one of the panic", got)
	}
	if got := service.count("/second/"); got != trialJobs {
		t.Errorf("the second Bloom sent %d jobs, want %d", got, trialJobs)
	}
	second.stop(t)
}

// Another program, such as a backup of the file, keeps the database locked for longer than
// Bloom waits. Bloom and its workers go on afterwards, and send each job once.
func TestALockedDatabaseStopsNoWorker(t *testing.T) {
	t.Parallel()
	cfg := baseConfig(t, "127.0.0.1:0")
	pool := trialDatabase(t, cfg)
	service := &outsideService{calls: make(map[string]int)}
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	bloom := startTrialProcess(t, cfg, server.URL+"/first", time.Minute)
	bloom.awaitRunning(t)
	bloom.switchTrial(t, true)
	addJobs(t, pool, 0, trialJobs)
	eventually(t, "Bloom sends jobs", func() bool { return service.count("/") > 2 })

	unlock := lockDatabase(t, cfg)
	select {
	case <-bloom.done:
		t.Fatalf("Bloom ended with a locked database: %v\n%s", bloom.err, bloom.output.String())
	case <-time.After(7 * time.Second): // The busy timeout is 5 seconds.
	}
	if waiting := jobsIn(t, pool, "waiting"); waiting == 0 {
		t.Fatal("no job waits behind the lock, so this proves nothing")
	}
	unlock()
	eventually(t, "every job is done", func() bool { return jobsIn(t, pool, "done") == trialJobs })
	service.assertEachJobOnce(t)
	bloom.stop(t)
}

// lockDatabase is the other program.
func lockDatabase(t *testing.T, cfg config.Config) (unlock func()) {
	t.Helper()
	other, err := sql.Open("sqlite", cfg.Database.DSN)
	if err != nil {
		t.Fatalf("open the other program: %v", err)
	}
	t.Cleanup(func() { _ = other.Close() })
	conn, err := other.Conn(t.Context())
	if err != nil {
		t.Fatalf("connect the other program: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("lock the database: %v", err)
	}
	return func() {
		if _, err := conn.ExecContext(t.Context(), "ROLLBACK"); err != nil {
			t.Fatalf("unlock the database: %v", err)
		}
	}
}

// switchTrial does what an administrator does, and returns when Bloom answers.
func (p *trialProcess) switchTrial(t *testing.T, on bool) {
	t.Helper()
	client := &http.Client{}
	_, cookie := loginRuntime(t, client, p.url(t))
	began := time.Now()
	response := requestRuntime(t, client, http.MethodPut, p.url(t)+"/api/v1/modules/trial", fmt.Sprintf(`{"enabled":%t}`, on), cookie, http.StatusOK)
	var module struct{ Enabled bool }
	if err := json.Unmarshal(response.body, &module); err != nil || module.Enabled != on {
		t.Fatalf("switch to %t = %s (%v)", on, response.body, err)
	}
	if took := time.Since(began); took < 4*time.Second {
		t.Errorf("Bloom answered after %s, want at least the 4 seconds of ADR 0013", took)
	}
}

// url reads the address from the log.
func (p *trialProcess) url(t *testing.T) string {
	t.Helper()
	for line := range strings.Lines(p.output.String()) {
		var entry struct{ Msg, Addr string }
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Msg == "http listening" {
			return "http://" + entry.Addr
		}
	}
	t.Fatalf("no address in the log:\n%s", p.output.String())
	return ""
}

func jobsIn(t *testing.T, pool *sql.DB, state string) int {
	t.Helper()
	var count int
	if err := pool.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM trial_jobs WHERE state = $1`, state).Scan(&count); err != nil {
		t.Fatalf("count jobs: %v", err)
	}
	return count
}

func jobsWithLease(t *testing.T, pool *sql.DB) int {
	t.Helper()
	var count int
	if err := pool.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM trial_jobs WHERE state = 'running' AND lease_until > $1`, time.Now().UnixMilli()).Scan(&count); err != nil {
		t.Fatalf("count jobs with a lease: %v", err)
	}
	return count
}

func eventually(t *testing.T, what string, holds func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !holds(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not within a minute: %s", what)
		}
	}
}

// outsideService counts the calls for each path, and can keep one waiting.
type outsideService struct {
	mu      sync.Mutex
	calls   map[string]int
	hold    chan struct{}
	panicAt string // the start of the paths that make the worker panic
	holding bool
}

func (s *outsideService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.calls[r.URL.Path]++
	hold := s.hold
	s.hold = nil
	s.holding = s.holding || hold != nil
	s.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if s.panicAt != "" && strings.HasPrefix(r.URL.Path, s.panicAt) {
		w.WriteHeader(http.StatusTeapot)
	}
}

func (s *outsideService) holdNext() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hold := make(chan struct{})
	s.hold = hold
	return func() { close(hold) }
}

func (s *outsideService) holds() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.holding
}

func (s *outsideService) count(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for path, calls := range s.calls {
		if strings.HasPrefix(path, prefix) {
			total += calls
		}
	}
	return total
}

func (s *outsideService) assertEachJobOnce(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for job := range trialJobs {
		name := fmt.Sprintf("/jobs/%d", job)
		if got := s.calls["/first"+name] + s.calls["/second"+name]; got != 1 {
			t.Errorf("job %d arrived %d times, want once", job, got)
		}
	}
}
