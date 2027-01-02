package runtime_test

import (
	"context"
	"io"
	"net"
	"regexp"
	goruntime "runtime"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/runtime"
)

// runningWorker matches the run loop of a worker in a goroutine dump.
var runningWorker = regexp.MustCompile(`bloom/internal/(\w+\.\(\*\w+\)\.[Rr]un)\(`)

// TestRunStartsEveryWorker reads the goroutines of the real wiring, so it sees a
// worker that nobody starts, one that starts twice, and one without an entry here.
// It is not parallel: the workers of another running Bloom would count too.
func TestRunStartsEveryWorker(t *testing.T) {
	want := []string{
		"alert.(*Worker).Run",
		"backup.(*Schedule).Run",
		"calendar.(*Worker).Run",
		"catalog.(*Worker).Run",
		"connection.(*Monitor).Run",
		"fulfilment.(*Manager).Run",
		"importer.(*Worker).Run",
		"invite.(*Reconciler).Run",
		"mediauser.(*Expirer).Run",
		"notify.(*Worker).Run",
		"playback.(*Manager).run",
		"runtime.(*moduleSupervisor).run", // Indexers is off, so its worker does not run.
		"runtime.(*moduleSupervisor).run", // Downloaders
	}
	if before := settledWorkers(nil); len(before) != 0 {
		t.Fatalf("an earlier Bloom left workers behind: %v", before)
	}
	cfg := baseConfig(t, "127.0.0.1:0")
	cfg.Database.MigrateOnStartup = true
	cfg.BackupDirectory = t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	ready := make(chan net.Addr, 1)
	deps := runtime.Dependencies{ListenerReady: func(addr net.Addr) { ready <- addr }}
	go func() { done <- runtime.Run(ctx, cfg, runtime.Streams{Log: io.Discard, Audit: io.Discard}, deps) }()
	listenerAddress(t, ready, done)

	if got := settledWorkers(want); !slices.Equal(got, want) {
		t.Errorf("running workers = %v, want %v", got, want)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if after := settledWorkers(nil); len(after) != 0 {
		t.Errorf("workers still run after the stop: %v", after)
	}
}

// settledWorkers waits until want runs and nothing else, for at most 5 seconds.
// That must hold for 10 readings, so that a worker that starts late counts.
func settledWorkers(want []string) []string {
	deadline := time.Now().Add(5 * time.Second)
	for matches := 0; ; {
		got := runningWorkers()
		if slices.Equal(got, want) {
			matches++
		} else {
			matches = 0
		}
		if matches == 10 || time.Now().After(deadline) {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// runningWorkers names the worker of each run loop, twice if it runs twice.
func runningWorkers() []string {
	dump := make([]byte, 1<<20)
	dump = dump[:goruntime.Stack(dump, true)]
	matches := runningWorker.FindAllSubmatch(dump, -1)
	names := make([]string, 0, len(matches))
	for _, match := range matches {
		names = append(names, string(match[1]))
	}
	slices.Sort(names)
	return names
}
