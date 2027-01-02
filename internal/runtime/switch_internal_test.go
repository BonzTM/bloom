package runtime

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/BonzTM/bloom/internal/core"
)

// switchStore is the store that the processes of a test share.
type switchStore struct {
	mu      sync.Mutex
	on      bool
	change  int64
	failure error
	delay   time.Duration
	reads   int
}

func (s *switchStore) ModuleState(_ context.Context, name string) (core.ModuleState, error) {
	if name != "trial" {
		return core.ModuleState{}, errors.New("unknown module " + name)
	}
	s.mu.Lock()
	state, failure, delay := core.ModuleState{On: s.on, Change: s.change}, s.failure, s.delay
	s.reads++
	s.mu.Unlock()
	time.Sleep(delay)
	return state, failure
}

func (s *switchStore) set(on bool, failure error, delay time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on != s.on {
		s.change++
	}
	s.on, s.failure, s.delay = on, failure, delay
}

func trialGate(states core.ModuleStateReader) *moduleGate {
	return newModuleGate("trial", states, defaultSwitchTimings())
}

// startTrial runs the workers of a module with a switch in a group as serve does, so a
// failure ends the context of all. It returns how to stop them without an error, and
// the error that they end with by themselves.
func startTrial(t *testing.T, gate *moduleGate, workers ...worker) (stop func(), failed <-chan error) {
	t.Helper()
	list := moduleWorkers([]module{{name: "trial", gate: gate, workers: workers}}, discardLogger())
	if len(list) != 1 {
		t.Fatalf("a module with a switch has %d workers for serve, want its supervisor", len(list))
	}
	ctx, cancel := context.WithCancel(t.Context())
	_, done := startGroup(ctx, list)
	synctest.Wait() // for the first reading
	return func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("stop = %v", err)
		}
	}, done
}

// startGroup returns the context of the group, and how it ended.
func startGroup(ctx context.Context, workers []worker) (groupCtx context.Context, ended <-chan error) {
	group, groupCtx := errgroup.WithContext(ctx)
	for _, worker := range workers {
		group.Go(func() error { return worker.run(groupCtx) })
	}
	done := make(chan error, 1)
	go func() { done <- group.Wait() }()
	return groupCtx, done
}

// runCounter is a worker that only runs until its context ends.
type runCounter struct{ running, starts atomic.Int32 }

func (c *runCounter) run(ctx context.Context) error {
	c.starts.Add(1)
	c.running.Add(1)
	defer c.running.Add(-1)
	<-ctx.Done()
	return nil
}

func TestModuleWorkersLeavesAModuleWithoutASwitchAlone(t *testing.T) {
	parts := indexersParts{gate: trialGate(&switchStore{})}
	switched := []string{}
	for _, module := range listModules(serviceWiring{indexers: parts, downloaders: downloadersParts{gate: parts.gate}}) {
		if module.gate != nil {
			switched = append(switched, module.name)
		}
	}
	if !slices.Equal(switched, []string{"indexers", "downloaders"}) {
		t.Errorf("modules with a switch = %q, want indexers and downloaders", switched)
	}
	failure := errors.New("the store is gone")
	plain := module{name: "plain", workers: []worker{{name: "a", run: func(context.Context) error { return failure }}, {name: "b"}}}
	got := moduleWorkers([]module{plain}, discardLogger())
	if len(got) != 2 || got[0].name != "a" || got[1].name != "b" {
		t.Fatalf("workers = %+v, want a and b themselves", got)
	}
	if err := got[0].run(t.Context()); !errors.Is(err, failure) {
		t.Errorf("run = %v, want the worker's own error", err)
	}
}

func TestSwitchStartsAndStopsTheWorkersWithoutARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{}
		gate := trialGate(store)
		counter := &runCounter{}
		stop, _ := startTrial(t, gate, worker{name: "count", run: counter.run})
		expect := func(when string, running, starts int32) {
			t.Helper()
			synctest.Wait()
			if counter.running.Load() != running || counter.starts.Load() != starts {
				t.Fatalf("%s: running %d, starts %d; want %d and %d",
					when, counter.running.Load(), counter.starts.Load(), running, starts)
			}
		}
		time.Sleep(10 * time.Minute)
		expect("off since the start", 0, 0)
		store.set(true, nil, 0)
		time.Sleep(gate.timings.settle)
		expect("turned on", 1, 1)
		store.set(false, nil, 0)
		time.Sleep(gate.timings.settle)
		expect("turned off", 0, 1)
		store.set(true, nil, 0)
		time.Sleep(gate.timings.settle)
		expect("turned on again", 1, 2)
		store.set(true, errors.New("the database is gone"), 0)
		time.Sleep(gate.timings.settle)
		expect("unreadable", 0, 2)
		store.set(true, nil, 0)
		time.Sleep(gate.timings.settle)
		expect("readable again", 1, 3)
		stop()
		expect("Bloom stops", 0, 3)
	})
}

// callLog is the outside service: it notes when each call arrives.
type callLog struct {
	mu      sync.Mutex
	last    time.Time
	n       int
	refused int
}

func (l *callLog) arrive() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last = time.Now()
	l.n++
}

func (l *callLog) refuse() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refused++
}

// IX-2 and DL-14, the part of the workers: after the answer, no process starts a
// call. Each round turns the switch at another moment between two readings, while
// each reading takes as long as it may.
func TestNoProcessStartsACallAfterTheAnswer(t *testing.T) {
	timings := defaultSwitchTimings()
	for moment := range 20 {
		synctest.Test(t, func(t *testing.T) {
			store := &switchStore{on: true, delay: timings.readLimit}
			log := &callLog{}
			for range 2 {
				gate := trialGate(store)
				stop, _ := startTrial(t, gate, worker{name: "busy", run: func(ctx context.Context) error {
					for ctx.Err() == nil {
						if err := gate.Do(ctx, func(context.Context) error { log.arrive(); return nil }); err != nil {
							log.refuse()
						}
						time.Sleep(7 * time.Millisecond)
					}
					return nil
				}})
				defer stop()
				time.Sleep(350 * time.Millisecond)
			}
			time.Sleep(10*time.Second + time.Duration(moment)*150*time.Millisecond)
			store.set(false, nil, timings.readLimit)
			time.Sleep(timings.settle)
			answered := time.Now()
			time.Sleep(10 * time.Minute)
			log.mu.Lock()
			defer log.mu.Unlock()
			if log.n == 0 || log.refused == 0 || log.last.After(answered) {
				t.Errorf("%d calls, the last one %s after the answer; want some, and none after it", log.n, log.last.Sub(answered))
			}
		})
	}
}

func TestGateRefuses(t *testing.T) {
	gone, left := errors.New("the database is gone"), errors.New("the caller left")
	limit := defaultSwitchTimings().readLimit
	cases := map[string]struct {
		on      bool
		failure error
		delay   time.Duration
		leaves  time.Duration // when the caller leaves, or never
		want    []error
	}{
		"a module that is off":           {want: []error{core.ErrModuleOff}},
		"a switch that it cannot read":   {on: true, failure: gone, want: []error{core.ErrModuleOff, gone}},
		"an answer that came too late":   {on: true, delay: limit + time.Millisecond, want: []error{core.ErrModuleOff, errSwitchReadLate}},
		"a caller that left before":      {on: true, leaves: time.Nanosecond, want: []error{left}},
		"a caller that left in between":  {on: true, delay: time.Second, leaves: 500 * time.Millisecond, want: []error{left}},
		"a caller that left a slow read": {on: true, delay: limit, leaves: 500 * time.Millisecond, want: []error{left}},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &switchStore{on: true}
				gate := trialGate(store)
				stop, _ := startTrial(t, gate)
				defer stop()
				time.Sleep(100 * time.Millisecond)
				store.set(test.on, test.failure, test.delay)
				ctx, leave := context.WithCancelCause(t.Context())
				defer leave(nil)
				if test.leaves > 0 {
					time.AfterFunc(test.leaves, func() { leave(left) })
					time.Sleep(time.Nanosecond)
					synctest.Wait()
				}
				err := gate.Do(ctx, func(context.Context) error { t.Error("the call ran"); return nil })
				for _, want := range test.want {
					if !errors.Is(err, want) {
						t.Errorf("Do = %v, want %v", err, want)
					}
				}
			})
		})
	}
}

// underway starts one call of a worker that ends after length, turns the module off
// in the middle, and returns how the call ended and when, counted from the answer.
func underway(t *testing.T, length time.Duration) (after time.Duration, starts int32, ended error) {
	t.Helper()
	store := &switchStore{on: true}
	gate := trialGate(store)
	counter := atomic.Int32{}
	result := make(chan error, 1)
	stop, _ := startTrial(t, gate, worker{name: "slow", run: func(ctx context.Context) error {
		if counter.Add(1) > 1 {
			<-ctx.Done()
			return nil
		}
		return gate.Do(ctx, func(ctx context.Context) error {
			select {
			case <-time.After(length):
			case <-ctx.Done():
			}
			result <- context.Cause(ctx)
			return nil
		})
	}})
	time.Sleep(time.Second)
	store.set(false, nil, 0)
	time.Sleep(gate.timings.settle)
	answered := time.Now()
	store.set(true, nil, 0) // the next start must wait for the earlier one
	time.Sleep(time.Second)
	starts = counter.Load()
	ended = <-result
	after = time.Since(answered)
	time.Sleep(2 * time.Second)
	if got := counter.Load(); got != 2 {
		t.Errorf("starts after the call ended = %d, want 2", got)
	}
	stop()
	return after, starts, ended
}

func TestCallsUnderWayEndWithin30Seconds(t *testing.T) {
	t.Run("one that is quick enough is finished and recorded", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			_, starts, ended := underway(t, 15*time.Second)
			if ended != nil || starts != 1 {
				t.Errorf("the call ended with %v and %d starts; want its own end, and no second copy beside it", ended, starts)
			}
		})
	})
	t.Run("one without an answer is ended", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			after, starts, ended := underway(t, time.Hour)
			if !errors.Is(ended, core.ErrModuleCallEnded) || after > 30*time.Second || starts != 1 {
				t.Errorf("the call ended with %v after %s and %d starts", ended, after, starts)
			}
		})
	})
}

// A person waits for this call, so no worker and no context tells it about the switch.
func TestACallOfARequestEndsToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		stop, _ := startTrial(t, gate)
		defer stop()
		results := make(chan error, 2)
		wait := func(ctx context.Context) {
			results <- gate.Do(ctx, func(ctx context.Context) error {
				<-ctx.Done()
				return context.Cause(ctx)
			})
		}
		left := errors.New("the person left")
		request, leave := context.WithCancelCause(t.Context())
		go wait(request)
		time.Sleep(time.Second)
		leave(left)
		if got := <-results; !errors.Is(got, left) {
			t.Errorf("the call ended with %v, want %v", got, left)
		}
		go wait(t.Context())
		time.Sleep(time.Second)
		store.set(false, nil, 0)
		time.Sleep(gate.timings.settle + 30*time.Second)
		select {
		case got := <-results:
			if !errors.Is(got, core.ErrModuleCallEnded) {
				t.Errorf("the call ended with %v", got)
			}
		default:
			t.Error("the call goes on 30 seconds after the answer")
		}
	})
}

// A short time off must not end the calls that start after it.
func TestACallAfterTheNextStartKeepsItsTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		stop, _ := startTrial(t, gate)
		defer stop()
		hour := func() error {
			return gate.Do(t.Context(), func(ctx context.Context) error {
				select {
				case <-time.After(time.Hour):
				case <-ctx.Done():
				}
				return context.Cause(ctx)
			})
		}
		earlier, later := make(chan error, 1), make(chan error, 1)
		go func() { earlier <- hour() }()
		time.Sleep(time.Second)
		store.set(false, nil, 0)
		time.Sleep(gate.timings.settle + time.Millisecond) // not at the moment of a reading
		store.set(true, nil, 0)
		time.Sleep(gate.timings.settle)
		go func() { later <- hour() }()
		if err := <-earlier; !errors.Is(err, core.ErrModuleCallEnded) {
			t.Errorf("the earlier call ended with %v", err)
		}
		if err := <-later; err != nil {
			t.Errorf("the later call ended with %v, want its own end", err)
		}
	})
}

func TestAFailedWorkerOfASwitchedModuleStopsBloom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failure := errors.New("the store is gone")
		other := &runCounter{}
		_, failed := startTrial(t, trialGate(&switchStore{on: true}),
			worker{name: "steady", run: other.run},
			worker{name: "search", run: func(context.Context) error { time.Sleep(time.Minute); return failure }})
		err := <-failed
		if !errors.Is(err, failure) || !strings.Contains(err.Error(), "worker search: ") {
			t.Errorf("run = %v, want the failure of the worker search", err)
		}
		if other.starts.Load() != 1 || other.running.Load() != 0 {
			t.Errorf("the other worker: starts %d, running %d", other.starts.Load(), other.running.Load())
		}
	})
}

// A worker can meet the switch before the supervisor does, and can fail while it
// stops. Neither may take Bloom down.
func TestAStoppedWorkerDoesNotStopBloom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		starts := atomic.Int32{}
		stop, failed := startTrial(t, gate,
			worker{name: "asks", run: func(ctx context.Context) error {
				starts.Add(1)
				for {
					if err := gate.Do(ctx, func(context.Context) error { return nil }); err != nil {
						return err
					}
					time.Sleep(10 * time.Millisecond)
				}
			}},
			worker{name: "interrupted", run: func(ctx context.Context) error { <-ctx.Done(); return errors.New("interrupted (9)") }})
		for range 3 {
			time.Sleep(5*time.Second + 300*time.Millisecond)
			store.set(false, nil, 0)
			time.Sleep(gate.timings.settle)
			store.set(true, nil, 0)
		}
		time.Sleep(5 * time.Second)
		select {
		case err := <-failed:
			t.Fatalf("Bloom stopped: %v", err)
		default:
		}
		if got := starts.Load(); got != 4 {
			t.Errorf("starts = %d, want 4", got)
		}
		store.set(false, nil, 0)
		time.Sleep(gate.timings.settle)
		stop()
	})
}

// Bloom stops as today: a call under way ends at once, also when the module went off
// just before.
func TestTheEndOfBloomEndsACallUnderWay(t *testing.T) {
	for name, off := range map[string]bool{"on": false, "just turned off": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &switchStore{on: true}
				gate := trialGate(store)
				stop, _ := startTrial(t, gate, worker{name: "slow", run: func(ctx context.Context) error {
					return gate.Do(ctx, func(ctx context.Context) error { <-ctx.Done(); return nil })
				}})
				time.Sleep(time.Second)
				store.set(!off, nil, 0)
				time.Sleep(gate.timings.settle)
				began := time.Now()
				stop()
				if took := time.Since(began); took != 0 {
					t.Errorf("the stop took %s", took)
				}
			})
		})
	}
}

// Only a call that is marked outlasts the stop of Bloom, and its caller ends it. The switch
// ends it as any other one.
func TestAMarkedCallOutlastsTheEndOfBloom(t *testing.T) {
	const own = 3 * time.Second
	for name, off := range map[string]bool{"Bloom stops": false, "the module goes off": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &switchStore{on: true}
				gate := trialGate(store)
				var took time.Duration
				stop, _ := startTrial(t, gate, worker{name: "sender", run: func(ctx context.Context) error {
					longer := core.AllowAfterStop(context.WithoutCancel(ctx))
					return gate.Do(longer, func(call context.Context) error {
						<-ctx.Done()
						began, limit := time.Now(), own
						if off {
							limit = time.Hour
						}
						select {
						case <-call.Done():
						case <-time.After(limit):
						}
						took = time.Since(began)
						return nil
					})
				}})
				time.Sleep(time.Second)
				if off {
					store.set(false, nil, 0)
					time.Sleep(gate.timings.settle + gate.timings.drain + time.Second)
				}
				stop()
				if want := map[bool]time.Duration{false: own, true: gate.timings.drain}[off]; took != want {
					t.Errorf("the call went on for %s, want %s", took, want)
				}
			})
		})
	}
}

// newestFirst is a context whose end reaches first what was derived from it last. Go
// promises no order.
type newestFirst struct {
	context.Context
	derived atomic.Int32
}

func (c *newestFirst) AfterFunc(do func()) func() bool {
	place := time.Duration(c.derived.Add(1))
	return context.AfterFunc(c.Context, func() { time.Sleep(time.Minute - place*time.Second); do() })
}

// Value hides the standard context, which would pass on its end without AfterFunc.
func (*newestFirst) Value(any) any { return nil }

// An operator stops Bloom while a worker makes a call. The worker returns what the ended
// call said, and that is no failure.
func TestTheEndOfBloomIsNoFailureOfAWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := trialGate(&switchStore{on: true})
		supervisor := superviseModule(module{name: "trial", gate: gate, workers: []worker{{name: "asks", run: func(ctx context.Context) error {
			return gate.Do(ctx, func(ctx context.Context) error { <-ctx.Done(); return context.Cause(ctx) })
		}}}}, discardLogger())
		ctx, signal := context.WithCancel(t.Context())
		ended := make(chan error, 1)
		go func() { ended <- supervisor.run(&newestFirst{Context: ctx}) }()
		time.Sleep(time.Second / 2)
		signal()
		if err := <-ended; err != nil {
			t.Errorf("Bloom ended with %v, want no error", err)
		}
		time.Sleep(time.Minute) // until every context has heard of the end
	})
}

func TestTheSupervisorNamesAWorkerSetThatDoesNotStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		records := &messages{}
		release := make(chan struct{})
		list := moduleWorkers([]module{{name: "trial", gate: gate, workers: []worker{
			{name: "deaf", run: func(context.Context) error { <-release; return nil }},
		}}}, slog.New(records))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- list[0].run(ctx) }()
		time.Sleep(time.Second)
		store.set(false, nil, 0)
		time.Sleep(time.Minute)
		close(release)
		time.Sleep(time.Second)
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run = %v", err)
		}
		want := []string{"module workers started", "module workers do not stop", "module workers stopped"}
		if got := records.snapshot(); !slices.Equal(got, want) {
			t.Errorf("log = %q, want %q", got, want)
		}
	})
}

// messages is a log handler that keeps the texts.
type messages struct {
	mu    sync.Mutex
	texts []string
}

func (*messages) Enabled(context.Context, slog.Level) bool { return true }
func (m *messages) WithAttrs([]slog.Attr) slog.Handler     { return m }
func (m *messages) WithGroup(string) slog.Handler          { return m }

func (m *messages) Handle(_ context.Context, record slog.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.texts = append(m.texts, record.Message)
	return nil
}

func (m *messages) snapshot() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.texts)
}

// The caller of this request never leaves, so only Bloom can end its call.
func TestBloomEndsTheCallsOfRequestsAndStartsNoMore(t *testing.T) {
	for _, reason := range []string{"a signal", "a failed worker"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				gate := trialGate(&switchStore{on: true})
				fail := make(chan struct{})
				stop, failed := startTrial(t, gate, worker{name: "search", run: func(ctx context.Context) error {
					select {
					case <-ctx.Done():
						return nil
					case <-fail:
						return errors.New("the store is gone")
					}
				}})
				ended := make(chan time.Time, 1)
				go func() {
					ended <- callUntilItEnds(t, gate)
				}()
				time.Sleep(time.Second)
				stopped := time.Now()
				if reason == "a signal" {
					stop()
				} else {
					close(fail)
					if err := <-failed; err == nil {
						t.Error("the failed worker did not stop Bloom")
					}
				}
				if late := (<-ended).Sub(stopped); late != 0 {
					t.Errorf("the call ended %s after Bloom", late)
				}
				if err := gate.Do(t.Context(), func(context.Context) error { t.Error("a call started after the end of Bloom"); return nil }); err == nil {
					t.Error("Do = nil after the end of Bloom")
				}
			})
		})
	}
}

// callUntilItEnds returns when the gate ended the call, or an hour later.
func callUntilItEnds(t *testing.T, gate *moduleGate) (end time.Time) {
	t.Helper()
	err := gate.Do(t.Context(), func(ctx context.Context) error {
		select {
		case <-ctx.Done():
		case <-time.After(time.Hour):
		}
		end = time.Now()
		return nil
	})
	if err != nil {
		t.Errorf("Do = %v", err)
	}
	return end
}

// Only the worker meets this failure. The supervisor reads before and after it.
func TestAFailedReadingInAWorkerPausesTheModule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		sent, other := atomic.Int32{}, &runCounter{}
		stop, failed := startTrial(t, gate, worker{name: "other", run: other.run}, worker{name: "send", run: func(ctx context.Context) error {
			time.Sleep(300 * time.Millisecond)
			if sent.Load() == 0 {
				store.set(true, errors.New("the database is gone"), 0)
				defer store.set(true, nil, 0)
			}
			defer sent.Add(1)
			if err := gate.Do(ctx, func(context.Context) error { return nil }); err != nil {
				return err
			}
			<-ctx.Done()
			return nil
		}})
		time.Sleep(10 * time.Second)
		select {
		case err := <-failed:
			t.Fatalf("Bloom stopped: %v", err)
		default:
		}
		if sent.Load() != 1 || other.starts.Load() != 2 || other.running.Load() != 1 {
			t.Errorf("the worker ended %d times, and the other started %d times; want 1, and 2 with the next period", sent.Load(), other.starts.Load())
		}
		stop()
		if sent.Load() != 2 {
			t.Errorf("the worker ran %d times, want it again after the failure", sent.Load())
		}
	})
}

func TestAnOffThatNobodyReadIsSeen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		counter := &runCounter{}
		stop, _ := startTrial(t, gate, worker{name: "count", run: counter.run})
		defer stop()
		ended := make(chan time.Time, 1)
		go func() { ended <- callUntilItEnds(t, gate) }()
		time.Sleep(time.Second + 200*time.Millisecond)
		off := time.Now()
		store.set(false, nil, 0)
		time.Sleep(500 * time.Millisecond)
		store.set(true, nil, 0)
		time.Sleep(gate.timings.settle)
		if counter.starts.Load() != 2 || counter.running.Load() != 1 {
			t.Errorf("starts %d, running %d; want a second start", counter.starts.Load(), counter.running.Load())
		}
		if after := (<-ended).Sub(off); after > 30*time.Second {
			t.Errorf("the earlier call ended %s after the off", after)
		}
	})
}

// The supervisor learns of the switch within 3 seconds, and the answer comes after 4. Also when a
// reading had just begun, and each one takes as long as it may.
func TestTheWorkersHaveStoppedAtTheAnswer(t *testing.T) {
	if settle := defaultSwitchTimings().settle; settle != 4*time.Second {
		t.Errorf("the answer comes after %s, want the 4 seconds of ADR 0013", settle)
	}
	for moment := range 60 {
		synctest.Test(t, func(t *testing.T) {
			delay := defaultSwitchTimings().readLimit
			store := &switchStore{on: true, delay: delay}
			gate := trialGate(store)
			counter := &runCounter{}
			stop, _ := startTrial(t, gate, worker{name: "count", run: counter.run})
			defer stop()
			time.Sleep(10*time.Second + time.Duration(moment)*50*time.Millisecond)
			if counter.running.Load() != 1 {
				t.Fatal("the worker does not run")
			}
			store.set(false, nil, delay)
			time.Sleep(3*time.Second + time.Millisecond) // the table in ADR 0013
			if counter.running.Load() != 0 {
				t.Errorf("the worker runs 3 seconds after the change, at moment %d", moment)
			}
		})
	}
}

// The call has an answer from before the change, and its process already knows better.
func TestAnAnswerFromBeforeTheChangeStartsNoCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		stop, _ := startTrial(t, gate)
		defer stop()
		time.Sleep(500 * time.Millisecond)
		store.set(true, nil, 1400*time.Millisecond)
		result := make(chan error, 1)
		go func() {
			result <- gate.Do(t.Context(), func(context.Context) error { t.Error("the call ran"); return nil })
		}()
		synctest.Wait()
		store.set(false, nil, 0)
		if err := <-result; !errors.Is(err, core.ErrModuleOff) {
			t.Errorf("Do = %v, want %v", err, core.ErrModuleOff)
		}
	})
}

// The off and the on fall between two readings of the supervisor, and the old worker
// calls before the next one.
func TestAnOldWorkerCannotCallAfterTheNextOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		starts := atomic.Int32{}
		stop, _ := startTrial(t, gate, worker{name: "send", run: func(ctx context.Context) error {
			if starts.Add(1) == 1 {
				time.Sleep(800 * time.Millisecond)
				if err := gate.Do(ctx, func(context.Context) error { t.Error("the old worker sent a call"); return nil }); !errors.Is(err, core.ErrModuleOff) {
					t.Errorf("Do = %v, want %v", err, core.ErrModuleOff)
				}
			}
			<-ctx.Done()
			return nil
		}})
		defer stop()
		time.Sleep(200 * time.Millisecond)
		store.set(false, nil, 0)
		time.Sleep(500 * time.Millisecond)
		store.set(true, nil, 0)
		time.Sleep(gate.timings.settle)
		if got := starts.Load(); got != 2 {
			t.Errorf("starts = %d, want the next worker", got)
		}
	})
}

// The signal and the request come at once, so no goroutine of Bloom has run between.
func TestNoCallStartsRightAfterTheSignal(t *testing.T) {
	for range 50 {
		synctest.Test(t, func(t *testing.T) {
			gate := trialGate(&switchStore{on: true})
			list := moduleWorkers([]module{{name: "trial", gate: gate}}, discardLogger())
			ctx, signal := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- list[0].run(ctx) }()
			time.Sleep(100 * time.Millisecond)
			signal()
			err := gate.Do(t.Context(), func(context.Context) error { t.Error("a call started after the signal"); return nil })
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Do = %v, want the end of Bloom", err)
			}
			if err := <-done; err != nil {
				t.Errorf("run = %v", err)
			}
		})
	}
}

// The worker fails while the supervisor waits for the answer that says off.
func TestAFailureFromBeforeTheOffStopsBloom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		failure := errors.New("the store is gone")
		stop, failed := startTrial(t, trialGate(store), worker{name: "search", run: func(context.Context) error {
			time.Sleep(1200 * time.Millisecond)
			return failure
		}})
		time.Sleep(900 * time.Millisecond)
		store.set(false, nil, 900*time.Millisecond)
		time.Sleep(time.Minute)
		select {
		case err := <-failed:
			if !errors.Is(err, failure) {
				t.Errorf("run = %v, want %v", err, failure)
			}
		default:
			t.Error("Bloom goes on without the failed worker")
			stop()
		}
	})
}

// Only the second request meets the failure. The first call must still get its limit.
func TestAFailedReadingOfARequestEndsThePeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		stop, _ := startTrial(t, gate)
		defer stop()
		time.Sleep(200 * time.Millisecond)
		ended := make(chan time.Time, 1)
		go func() { ended <- callUntilItEnds(t, gate) }()
		time.Sleep(200 * time.Millisecond)
		store.set(true, errors.New("the database is gone"), 0)
		failed := time.Now()
		if err := gate.Do(t.Context(), func(context.Context) error { t.Error("the call ran"); return nil }); err == nil {
			t.Error("Do = nil without an answer")
		}
		store.set(true, nil, 0)
		if after := (<-ended).Sub(failed); after != gate.timings.drain {
			t.Errorf("the earlier call ended %s after the failed reading, want %s", after, gate.timings.drain)
		}
	})
}

// The connection needs longer than the answer to the switch, so the other side sees the
// request after it. It counts as a call under way, because it began to connect before.
func TestACallWithASlowConnectionEndsInTime(t *testing.T) {
	for name, connects := range map[string]time.Duration{"before the limit": 4500 * time.Millisecond, "never": time.Hour} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &switchStore{on: true}
				gate := trialGate(store)
				stop, _ := startTrial(t, gate)
				defer stop()
				arrived := make(chan time.Time, 1)
				client := slowClient(t, connects, arrived)
				time.Sleep(100 * time.Millisecond)
				ended := make(chan error, 1)
				go func() {
					ended <- gate.Do(t.Context(), func(ctx context.Context) error {
						request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://site.example/", http.NoBody)
						if err != nil {
							return err
						}
						response, err := client.Do(request)
						if err != nil {
							return errors.Join(err, context.Cause(ctx))
						}
						return response.Body.Close()
					})
				}()
				synctest.Wait()
				store.set(false, nil, 0)
				time.Sleep(gate.timings.settle)
				answered := time.Now()
				if err := <-ended; !errors.Is(err, core.ErrModuleCallEnded) {
					t.Errorf("the call ended with %v, want %v", err, core.ErrModuleCallEnded)
				}
				if after := time.Since(answered); after > 30*time.Second {
					t.Errorf("the call ended %s after the answer", after)
				}
				if connects < time.Minute && !(<-arrived).After(answered) {
					t.Error("the request arrived before the answer, so this shows nothing")
				}
			})
		})
	}
}

// slowClient connects after a time to a service that reads and never answers.
func slowClient(t *testing.T, connects time.Duration, arrived chan<- time.Time) *http.Client {
	t.Helper()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		select {
		case <-time.After(connects):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		client, service := net.Pipe()
		go func() {
			first := make([]byte, 1)
			if _, err := service.Read(first); err == nil {
				arrived <- time.Now()
			}
			if _, err := io.Copy(io.Discard, service); err != nil {
				t.Errorf("read the request: %v", err)
			}
		}()
		return client, nil
	}}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport}
}

// A worker left something behind that no longer listens to its context.
func TestTheRestOfAnOldWorkerCannotCallInTheNextPeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		left := make(chan context.Context, 2)
		stop, _ := startTrial(t, gate, worker{name: "send", run: func(ctx context.Context) error {
			left <- context.WithoutCancel(ctx)
			<-ctx.Done()
			return nil
		}})
		defer stop()
		store.set(false, nil, 0)
		time.Sleep(gate.timings.settle)
		store.set(true, nil, 0)
		time.Sleep(gate.timings.settle)
		err := gate.Do(<-left, func(context.Context) error { t.Error("a call of the earlier period started"); return nil })
		if !errors.Is(err, core.ErrModuleOff) {
			t.Errorf("Do = %v, want %v", err, core.ErrModuleOff)
		}
		if err := gate.Do(<-left, func(context.Context) error { return nil }); err != nil {
			t.Errorf("Do = %v in the period of the worker", err)
		}
	})
}

// slowRegistration is a context that needs time to take a callback, except for the
// first one, which belongs to the reading.
type slowRegistration struct {
	context.Context
	delay time.Duration
	taken atomic.Int32
}

func (c *slowRegistration) AfterFunc(do func()) func() bool {
	if c.taken.Add(1) > 1 {
		time.Sleep(c.delay)
	}
	return context.AfterFunc(c.Context, do)
}

// Value hides the standard context, which would take the callback without AfterFunc.
func (*slowRegistration) Value(any) any { return nil }

// Whatever happens before the call, the last step is the check of the period, the
// caller, and the age of the reading.
func TestTheLastStepBeforeACallIsTheCheck(t *testing.T) {
	cases := map[string]struct {
		delay time.Duration
		turn  func(store *switchStore, leave context.CancelCauseFunc)
		want  error
	}{
		"the module went off": {1400 * time.Millisecond, func(store *switchStore, _ context.CancelCauseFunc) { store.set(false, nil, 0) }, core.ErrModuleOff},
		"the caller left":     {time.Second, func(_ *switchStore, leave context.CancelCauseFunc) { leave(nil) }, context.Canceled},
		"the reading is old":  {5 * time.Second, func(*switchStore, context.CancelCauseFunc) {}, errSwitchReadLate},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &switchStore{on: true}
				gate := trialGate(store)
				stop, _ := startTrial(t, gate)
				defer stop()
				ctx, leave := context.WithCancelCause(t.Context())
				defer leave(nil)
				result := make(chan error, 1)
				go func() {
					slow := &slowRegistration{Context: ctx, delay: test.delay}
					result <- gate.Do(slow, func(context.Context) error { t.Error("the call ran"); return nil })
					if slow.taken.Load() != 2 {
						t.Errorf("%d callbacks, want the one of the reading and the one of the call", slow.taken.Load())
					}
				}()
				time.Sleep(100 * time.Millisecond)
				test.turn(store, leave)
				if err := <-result; !errors.Is(err, test.want) {
					t.Errorf("Do = %v, want %v", err, test.want)
				}
			})
		})
	}
}

// slowError needs time to become text.
type slowError struct{ delay time.Duration }

func (e slowError) Error() string {
	time.Sleep(e.delay)
	return "the store is gone"
}

func TestAFailureRightBeforeTheOffStopsBloomWhateverItsText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		failure := slowError{2 * time.Millisecond}
		stop, failed := startTrial(t, trialGate(store), worker{name: "search", run: func(context.Context) error {
			time.Sleep(999 * time.Millisecond)
			return failure
		}})
		time.Sleep(900 * time.Millisecond)
		store.set(false, nil, 0) // read at 1 second
		time.Sleep(time.Minute)
		select {
		case err := <-failed:
			if !errors.Is(err, failure) {
				t.Errorf("run = %v, want the failure", err)
			}
		default:
			t.Error("Bloom goes on without the failed worker")
			stop()
		}
	})
}

// A module can have only requests, and a worker can end by itself.
func TestWorkersThatHaveEndedAreNotOverdue(t *testing.T) {
	ends := worker{name: "once", run: func(context.Context) error { return nil }}
	for name, workers := range map[string][]worker{"no workers": nil, "a worker that ended": {ends}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				records := &messages{}
				list := moduleWorkers([]module{{name: "trial", gate: trialGate(&switchStore{on: true}), workers: workers}}, slog.New(records))
				ctx, cancel := context.WithCancel(t.Context())
				_, done := startGroup(ctx, list)
				time.Sleep(time.Hour)
				cancel()
				if err := <-done; err != nil {
					t.Errorf("run = %v", err)
				}
				if got, want := records.snapshot(), []string{"module workers started", "module workers stopped"}; !slices.Equal(got, want) {
					t.Errorf("log = %q, want %q", got, want)
				}
			})
		})
	}
}

func TestACallKeepsTheDeadlineOfItsWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		took, ended := make(chan time.Duration, 1), make(chan error, 1)
		stop, _ := startTrial(t, gate, worker{name: "send", run: func(ctx context.Context) error {
			began := time.Now()
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return gate.Do(ctx, func(ctx context.Context) error {
				<-ctx.Done()
				took <- time.Since(began)
				ended <- ctx.Err()
				return nil
			})
		}})
		defer stop()
		time.Sleep(time.Second)
		store.set(false, nil, 0)
		if got := <-took; got != 5*time.Second {
			t.Errorf("the call ended after %s, want its 5 seconds", got)
		}
		if err := <-ended; !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the call ended with %v, want its deadline", err)
		}
	})
}

func TestALateAnswerStartsNoWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true, delay: defaultSwitchTimings().readLimit + time.Millisecond}
		counter := &runCounter{}
		stop, _ := startTrial(t, trialGate(store), worker{name: "count", run: counter.run})
		defer stop()
		time.Sleep(time.Minute)
		if got := counter.starts.Load(); got != 0 {
			t.Errorf("starts = %d, want none", got)
		}
		store.set(true, nil, 0)
		time.Sleep(5 * time.Second)
		if got := counter.running.Load(); got != 1 {
			t.Errorf("running = %d with answers in time, want 1", got)
		}
	})
}

// A page must not say that a module is off when Bloom only could not read the switch.
func TestARefusalTellsAFailedReadingFromAnOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &switchStore{on: true}
		gate := trialGate(store)
		stop, _ := startTrial(t, gate, worker{name: "slow to end", run: func(ctx context.Context) error {
			<-ctx.Done()
			time.Sleep(10 * time.Second)
			return nil
		}})
		defer stop()
		refusal := func() error {
			return gate.Do(t.Context(), func(context.Context) error { t.Error("the call ran"); return nil })
		}
		store.set(true, errors.New("the database is gone"), 0)
		first := refusal()
		store.set(true, nil, 0)
		for name, err := range map[string]error{"the call with the failed reading": first, "a later call of the same period": refusal()} {
			if !errors.Is(err, core.ErrModuleOff) || !errors.Is(err, core.ErrModuleStateUnknown) {
				t.Errorf("%s = %v, want both reasons", name, err)
			}
		}
		if got := gate.currentPeriod(); got.Open || got.Change != 0 && got.Change != store.change {
			t.Errorf("the period is %+v, want it closed", got)
		}
		time.Sleep(time.Minute)
		store.set(false, nil, 0)
		if err := refusal(); !errors.Is(err, core.ErrModuleOff) || errors.Is(err, core.ErrModuleStateUnknown) {
			t.Errorf("after an off = %v, want only that", err)
		}
	})
}

// The real gate of Downloaders asks for Indexers too: an older version can turn that off.
func TestDownloadersMakesNoCallWithoutIndexers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &namedSwitches{states: map[string]core.ModuleState{moduleIndexers: {On: true, Change: 1}, moduleDownloaders: {On: true, Change: 1}}}
		gate := downloadersGate(store)
		startTrial(t, gate)
		call := func() error { return gate.Do(t.Context(), func(context.Context) error { return nil }) }
		time.Sleep(2 * time.Second)
		if err := call(); err != nil {
			t.Fatalf("both are on: %v", err)
		}
		store.set(moduleIndexers, core.ModuleState{Change: 2})
		if err := call(); !errors.Is(err, core.ErrModuleOff) {
			t.Errorf("indexers went off: %v", err)
		}
		time.Sleep(time.Minute)
		if err := call(); !errors.Is(err, core.ErrModuleOff) {
			t.Errorf("a minute later: %v", err)
		}
		store.set(moduleIndexers, core.ModuleState{On: true, Change: 3})
		time.Sleep(time.Minute)
		if err := call(); err != nil {
			t.Errorf("indexers is on again: %v", err)
		}
	})
}

// namedSwitches are the stored switches of several modules.
type namedSwitches struct {
	mu     sync.Mutex
	states map[string]core.ModuleState
}

func (s *namedSwitches) set(name string, state core.ModuleState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states[name] = state
}

func (s *namedSwitches) ModuleState(_ context.Context, name string) (core.ModuleState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.states[name], nil
}

func (s *namedSwitches) ListModuleSwitches(context.Context) ([]core.ModuleSwitch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := make([]core.ModuleSwitch, 0, len(s.states))
	for name, state := range s.states {
		all = append(all, core.ModuleSwitch{Name: name, State: state})
	}
	return all, nil
}

func (*namedSwitches) SwitchModule(context.Context, core.ModuleChange) (core.ModuleState, bool, error) {
	return core.ModuleState{}, false, errors.New("nobody switches here")
}
