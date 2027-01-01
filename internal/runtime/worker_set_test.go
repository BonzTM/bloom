package runtime_test

import (
	"context"
	"io"
	"net"
	"regexp"
	goruntime "runtime"
	"slices"
	"strings"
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
		"catalog.(*Worker).Run",
		"fulfilment.(*Manager).Run",
		"importer.(*Worker).Run",
		"invite.(*Reconciler).Run",
		"mediauser.(*Expirer).Run",
		"notify.(*Worker).Run",
		"playback.(*Manager).run",
	}
	// An earlier test can leave a playback loop behind, when it stops Bloom before
	// that loop starts. It is not part of this run.
	earlier := runningWorkers()
	cfg := baseConfig(t, "127.0.0.1:0")
	cfg.Database.MigrateOnStartup = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	ready := make(chan net.Addr, 1)
	deps := runtime.Dependencies{ListenerReady: func(addr net.Addr) { ready <- addr }}
	go func() { done <- runtime.Run(ctx, cfg, runtime.Streams{Log: io.Discard, Audit: io.Discard}, deps) }()
	listenerAddress(t, ready, done)

	if got := settledWorkers(earlier, want); !slices.Equal(got, want) {
		t.Errorf("running workers = %v, want %v", got, want)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if after := settledWorkers(earlier, nil); len(after) != 0 {
		t.Errorf("workers still run after the stop: %v", after)
	}
}

// settledWorkers waits until want runs and nothing else, for at most 5 seconds.
// That must hold for 10 readings, so that a worker that starts late counts. It
// leaves out the goroutines of earlier, and names a worker once for each that runs.
func settledWorkers(earlier map[string]string, want []string) []string {
	deadline := time.Now().Add(5 * time.Second)
	for matches := 0; ; {
		var got []string
		for id, name := range runningWorkers() {
			if _, known := earlier[id]; !known {
				got = append(got, name)
			}
		}
		slices.Sort(got)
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

// runningWorkers maps the goroutine of each run loop to the name of its worker.
func runningWorkers() map[string]string {
	dump := make([]byte, 1<<20)
	dump = dump[:goruntime.Stack(dump, true)]
	workers := make(map[string]string)
	for stack := range strings.SplitSeq(string(dump), "\n\n") {
		if match := runningWorker.FindStringSubmatch(stack); match != nil {
			id, _, _ := strings.Cut(stack, " [")
			workers[id] = match[1]
		}
	}
	return workers
}
