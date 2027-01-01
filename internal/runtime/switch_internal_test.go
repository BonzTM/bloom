package runtime

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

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

// startTrial runs the workers of a module with a switch as serve does, and returns
// how to stop them without an error, and the error that they end with by themselves.
func startTrial(t *testing.T, gate *moduleGate, workers ...worker) (stop func(), failed <-chan error) {
	t.Helper()
	list := moduleWorkers([]module{{name: "trial", gate: gate, workers: workers}}, slog.New(slog.DiscardHandler))
	if len(list) != 1 {
		t.Fatalf("a module with a switch has %d workers for serve, want its supervisor", len(list))
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- list[0].run(ctx) }()
	return func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("stop = %v", err)
		}
	}, done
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
	for _, module := range listModules(serviceWiring{}) {
		if module.gate != nil {
			t.Errorf("module %q of today has a switch", module.name)
		}
	}
	failure := errors.New("the store is gone")
	plain := module{name: "plain", workers: []worker{{name: "a", run: func(context.Context) error { return failure }}, {name: "b"}}}
	got := moduleWorkers([]module{plain}, slog.New(slog.DiscardHandler))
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

// A process that was frozen between the reading and the call must ask again.
func TestGateRefusesAnAnswerThatCameTooLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := trialGate(&switchStore{on: true, delay: defaultSwitchTimings().readLimit + time.Millisecond})
		err := gate.Do(t.Context(), func(context.Context) error { t.Error("the call ran"); return nil })
		if !errors.Is(err, errSwitchReadLate) {
			t.Errorf("Do = %v, want %v", err, errSwitchReadLate)
		}
	})
}

func TestGateRefuses(t *testing.T) {
	gone := errors.New("the database is gone")
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	cases := map[string]struct {
		ctx   context.Context
		store *switchStore
		want  error
	}{
		"a module that is off":         {t.Context(), &switchStore{}, core.ErrModuleOff},
		"a switch that it cannot read": {t.Context(), &switchStore{on: true, failure: gone}, gone},
		"a caller that has left":       {stopped, &switchStore{on: true}, context.Canceled},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			err := trialGate(test.store).Do(test.ctx, func(context.Context) error { t.Error("the call ran"); return nil })
			if !errors.Is(err, test.want) {
				t.Errorf("Do = %v, want %v", err, test.want)
			}
			if off := errors.Is(err, core.ErrModuleOff); off != (test.ctx.Err() == nil) {
				t.Errorf("Do = %v: counts as off: %t", err, off)
			}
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
		want := []string{"module workers started", "module workers stopping", "module workers do not stop", "module workers stopped"}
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
func TestAFailedReadingInAWorkerPausesIt(t *testing.T) {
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
		if sent.Load() != 1 || other.starts.Load() != 1 {
			t.Errorf("the worker ran %d times before, and the other started %d times; want 1 and 1", sent.Load(), other.starts.Load())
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

func TestACallerThatLeavesDuringTheReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := trialGate(&switchStore{on: true, delay: time.Second})
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		err := gate.Do(ctx, func(context.Context) error { t.Error("the call ran"); return nil })
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Do = %v, want the reason of the caller", err)
		}
	})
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
