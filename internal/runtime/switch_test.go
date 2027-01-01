package runtime_test

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/runtime"
)

func TestSwitchAcrossTwoProcessesSQLite(t *testing.T) {
	t.Parallel()
	cfg := baseConfig(t, "127.0.0.1:0")
	cfg.Database.MigrateOnStartup = true
	runSwitchSuite(t, cfg)
}

const trialJobs = 150

// runSwitchSuite is the part of IX-2 and DL-14 that every module with a switch gets
// from the runtime: two Blooms share a database and a list of jobs, and the module
// goes off in the middle, stays off over a restart, and goes on again.
func runSwitchSuite(t *testing.T, cfg config.Config) {
	t.Helper()
	pool := trialDatabase(t, cfg)
	service := &outsideService{calls: make(map[string]int)}
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	start := func() [2]*runtimeProcess {
		return [2]*runtimeProcess{startTrialRuntime(t, cfg, server.URL+"/first"), startTrialRuntime(t, cfg, server.URL+"/second")}
	}

	blooms := start()
	time.Sleep(2 * time.Second)
	if got := service.count("/"); got != 0 {
		t.Fatalf("%d calls before the module was ever on", got)
	}
	turn(t, pool, 1)
	eventually(t, "both Blooms send jobs", func() bool { return service.count("/first/") > 2 && service.count("/second/") > 2 })

	release := service.holdNext()
	eventually(t, "a call is under way", service.holds)
	turn(t, pool, 0)
	time.Sleep(runtime.TrialSettle())
	answered := service.count("/")
	done := jobsIn(t, pool, "done")
	release()
	eventually(t, "the call under way is recorded", func() bool { return jobsIn(t, pool, "done") == done+1 })
	time.Sleep(3 * time.Second)
	for _, bloom := range blooms {
		bloom.stop(t)
	}
	blooms = start()
	time.Sleep(3 * time.Second)
	if got := service.count("/"); got != answered {
		t.Errorf("%d calls after the answer", got-answered)
	}
	if waiting := jobsIn(t, pool, "waiting"); waiting == 0 || waiting+done+1 != trialJobs {
		t.Errorf("jobs: %d wait and %d are done, want some waiting and %d together", waiting, done+1, trialJobs)
	}

	turn(t, pool, 1)
	eventually(t, "every job is done", func() bool { return jobsIn(t, pool, "done") == trialJobs })
	service.assertEachJobOnce(t)
	for _, bloom := range blooms {
		bloom.stop(t)
	}
}

func trialDatabase(t *testing.T, cfg config.Config) *sql.DB {
	t.Helper()
	pool, err := db.Open(t.Context(), cfg.Database, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("open the database: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	statements := strings.Split(runtime.TrialSchema, ";")
	for job := range trialJobs {
		statements = append(statements, fmt.Sprintf("INSERT INTO trial_jobs VALUES (%d, 'waiting', 0)", job))
	}
	for _, statement := range statements {
		if _, err := pool.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("prepare the trial module: %v", err)
		}
	}
	return pool
}

// startTrialRuntime gives each Bloom its own connections, as a process has.
func startTrialRuntime(t *testing.T, cfg config.Config, address string) *runtimeProcess {
	t.Helper()
	pool, err := db.Open(t.Context(), cfg.Database, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("open the database: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	done, ready := make(chan error, 1), make(chan net.Addr, 1)
	deps := runtime.TrialDependencies(pool, address, func(addr net.Addr) { ready <- addr })
	go func() { done <- runtime.Run(ctx, cfg, runtime.Streams{Log: io.Discard, Audit: io.Discard}, deps) }()
	process := &runtimeProcess{cancel: cancel, done: done, url: "http://" + listenerAddress(t, ready, done)}
	t.Cleanup(func() { process.stop(t) })
	return process
}

func turn(t *testing.T, pool *sql.DB, on int) {
	t.Helper()
	if _, err := pool.ExecContext(t.Context(), `UPDATE trial_switch SET is_on = $1`, on); err != nil {
		t.Fatalf("turn the module: %v", err)
	}
}

func jobsIn(t *testing.T, pool *sql.DB, state string) int {
	t.Helper()
	var count int
	if err := pool.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM trial_jobs WHERE state = $1`, state).Scan(&count); err != nil {
		t.Fatalf("count jobs: %v", err)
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
	holding bool
}

func (s *outsideService) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.calls[r.URL.Path]++
	hold := s.hold
	s.hold = nil
	s.holding = s.holding || hold != nil
	s.mu.Unlock()
	if hold != nil {
		<-hold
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
