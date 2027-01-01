package runtime

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// TestSwitchInvariants drives one process through random changes of the switch, failed
// and slow readings, failed workers, and restarts of Bloom. Most things happen on a grid
// of 100 milliseconds, so they often meet in one moment.
func TestSwitchInvariants(t *testing.T) {
	for seed := range uint64(300) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				trial := &randomTrial{t: t, random: rand.New(rand.NewPCG(seed, 0)), timings: defaultSwitchTimings()}
				trial.run()
			})
		})
	}
}

var (
	errTrialFatal = errors.New("the worker failed by itself")
	errTrialLeft  = errors.New("the person left")
)

// readerKey marks the readings of one Do. The supervisor has none.
type readerKey struct{}

// trialReading is what one Do learned.
type trialReading struct {
	change     int64
	afterStop  bool
	fromWorker bool
}

// trialCall is one call under way. end is when it must be over, if that is known.
type trialCall struct {
	began time.Time
	end   time.Time
}

// randomTrial is the store, the outside service, and the observer of the invariants.
type randomTrial struct {
	t       *testing.T
	timings switchTimings

	mu     sync.Mutex
	random *rand.Rand
	state  core.ModuleState
	offAt  time.Time
	// calm ends the failures, so that the last on can be checked.
	calm    bool
	stopped bool // Bloom got its signal, or a worker failed
	fatal   bool // a worker failed by itself
	// opened is the change that the supervisor last read as on.
	opened  int64
	calls   map[*trialCall]bool
	running [2]int
	sent    int
}

func (r *randomTrial) run() {
	r.calls = make(map[*trialCall]bool)
	for life := range 4 {
		r.runBloom(life%2 == 1)
	}
	if r.sent == 0 {
		r.t.Error("nothing was sent, so this shows nothing")
	}
}

// runBloom is one life of the process. It ends with a stop at a random moment, or with
// a stable on, after which the workers of this same process must run again.
func (r *randomTrial) runBloom(settles bool) {
	r.locked(func() { r.stopped, r.fatal, r.calm = false, false, false })
	gate := newModuleGate("trial", r, r.timings)
	ctx, signal := context.WithCancel(r.t.Context())
	list := []module{{name: "trial", gate: gate, workers: []worker{
		{name: "first", run: func(ctx context.Context) error { return r.work(ctx, gate, 0) }},
		{name: "second", run: func(ctx context.Context) error { return r.work(ctx, gate, 1) }},
	}}}
	failed, done := startGroup(ctx, moduleWorkers(list, discardLogger()))
	var requests sync.WaitGroup
	for range 60 {
		time.Sleep(r.upTo(15) * 100 * time.Millisecond)
		r.assertCallsInTime()
		if r.chance(4) {
			r.locked(func() { r.turn(!r.state.On) })
		}
		if r.chance(3) {
			requests.Go(func() { r.request(gate) })
		}
		if failed.Err() != nil {
			break
		}
	}
	if settles && failed.Err() == nil {
		r.settle(failed)
	}
	r.stop(signal, gate)
	r.assertEnd(<-done)
	requests.Wait()
}

// settle turns the module off and on for the last time, and ends the failures.
func (r *randomTrial) settle(failed context.Context) {
	r.locked(func() { r.turn(false) })
	time.Sleep(r.upTo(50) * 100 * time.Millisecond)
	r.locked(func() { r.calm = true; r.turn(true) })
	time.Sleep(r.timings.drain + 2*r.timings.settle)
	r.assertCallsInTime()
	if failed.Err() == nil { // a worker can have failed just before
		r.assertWorkersRun()
	}
}

// stop sends the signal, and a request at the same moment.
func (r *randomTrial) stop(signal context.CancelFunc, gate *moduleGate) {
	signal()
	r.locked(func() {
		r.stopped = true
		for call := range r.calls {
			call.end = time.Now()
		}
	})
	r.request(gate)
}

func (r *randomTrial) assertEnd(err error) {
	time.Sleep(time.Nanosecond)
	r.assertCallsInTime()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fatal != errors.Is(err, errTrialFatal) || (!r.fatal && err != nil) {
		r.t.Errorf("Bloom ended with %v; a worker had failed by itself: %t", err, r.fatal)
	}
	if r.running != [2]int{} || len(r.calls) != 0 {
		r.t.Errorf("after the end of Bloom %v workers and %d calls go on", r.running, len(r.calls))
	}
}

func (r *randomTrial) assertWorkersRun() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running != [2]int{1, 1} {
		r.t.Errorf("after the last on %v workers run, want one of each", r.running)
	}
}

// assertCallsInTime checks every call against the time when it must be over.
func (r *randomTrial) assertCallsInTime() {
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	for call := range r.calls {
		if !call.end.IsZero() && time.Now().After(call.end) {
			r.t.Errorf("a call goes on %s after its limit", time.Since(call.end))
			call.end = time.Time{}
		}
	}
}

// work calls again and again. Sometimes it fails by itself, or ends with what the gate
// says. Its failure is off the grid, so that it is clear what came first.
func (r *randomTrial) work(ctx context.Context, gate *moduleGate, number int) error {
	var opened int64
	r.locked(func() {
		r.running[number]++
		opened = r.opened
		if r.running[number] > 1 {
			r.t.Errorf("worker %d runs %d times", number, r.running[number])
		}
	})
	defer r.locked(func() { r.running[number]-- })
	for ctx.Err() == nil {
		if r.chance(150) {
			time.Sleep(7 * time.Millisecond)
			if ctx.Err() == nil {
				r.locked(func() { r.fatal = true })
				return errTrialFatal
			}
			return nil
		}
		err := r.call(ctx, gate, &trialReading{fromWorker: true, change: opened})
		if err != nil && r.chance(2) {
			return err
		}
		time.Sleep(r.upTo(8) * 100 * time.Millisecond)
	}
	return nil
}

// request is a call of a person, who may leave, and never on the grid.
func (r *randomTrial) request(gate *moduleGate) {
	ctx, leave := context.WithCancelCause(r.t.Context())
	defer leave(nil)
	defer time.AfterFunc(r.upTo(600)*100*time.Millisecond+3*time.Millisecond, func() { leave(errTrialLeft) }).Stop()
	_ = r.call(ctx, gate, &trialReading{}) //nolint:errcheck // a request can be refused or cut, and call checks which
}

// call sends one call through the gate, and checks how it started.
func (r *randomTrial) call(ctx context.Context, gate *moduleGate, reading *trialReading) error {
	opened := reading.change
	return gate.Do(context.WithValue(ctx, readerKey{}, reading), func(ctx context.Context) error {
		call := &trialCall{began: time.Now()}
		r.locked(func() {
			r.sent++
			r.calls[call] = true
			if reading.afterStop {
				r.t.Error("a call started after the end of Bloom")
			}
			if reading.fromWorker && reading.change != opened {
				r.t.Errorf("a worker of change %d sent a call in change %d", opened, reading.change)
			}
			if !r.state.On {
				if late := time.Since(r.offAt); late > r.timings.readLimit {
					r.t.Errorf("a call started %s after the off", late)
				}
				call.end = r.offAt.Add(r.limit())
			}
		})
		select {
		case <-time.After(r.upTo(600) * 100 * time.Millisecond):
		case <-ctx.Done():
		}
		r.locked(func() { delete(r.calls, call) })
		return context.Cause(ctx)
	})
}

// ModuleState can be slow, late, or fail. A failed one limits the calls that were under
// way when it began.
func (r *randomTrial) ModuleState(ctx context.Context, _ string) (core.ModuleState, error) {
	r.mu.Lock()
	began, state := time.Now(), r.state
	delay, failure := time.Duration(0), error(nil)
	if !r.calm && r.random.IntN(3) == 0 {
		delay = time.Duration(r.random.IntN(17)) * 100 * time.Millisecond
	}
	if !r.calm && r.random.IntN(25) == 0 {
		failure = errors.New("the database is gone")
	}
	r.mu.Unlock()
	select {
	case <-time.After(delay):
	case <-ctx.Done():
		failure = context.Cause(ctx)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	reading, called := ctx.Value(readerKey{}).(*trialReading)
	if called {
		reading.change, reading.afterStop = state.Change, r.stopped
	} else if state.On && failure == nil {
		r.opened = state.Change
	}
	callerLeft := ctx.Err() != nil && !errors.Is(context.Cause(ctx), context.DeadlineExceeded)
	if failure != nil && !callerLeft {
		r.limitCalls(began, time.Now().Add(r.timings.drain))
	}
	return state, failure
}

// limitCalls sets the limit of the calls that began before a moment.
func (r *randomTrial) limitCalls(before, end time.Time) {
	for call := range r.calls {
		if call.began.Before(before) && (call.end.IsZero() || end.Before(call.end)) {
			call.end = end
		}
	}
}

// limit is how long after an off the last call ends: see the table in ADR 0013.
func (r *randomTrial) limit() time.Duration { return 2*r.timings.readLimit + r.timings.drain }

func (r *randomTrial) turn(on bool) {
	if on == r.state.On {
		return
	}
	r.state = core.ModuleState{On: on, Change: r.state.Change + 1}
	if !on {
		r.offAt = time.Now()
		r.limitCalls(r.offAt.Add(1), r.offAt.Add(r.limit()))
	}
}

func (r *randomTrial) locked(do func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	do()
}

// chance is true once in n times.
func (r *randomTrial) chance(n int) (hit bool) {
	r.locked(func() { hit = !r.calm && r.random.IntN(n) == 0 })
	return hit
}

func (r *randomTrial) upTo(n int) (number time.Duration) {
	r.locked(func() { number = time.Duration(r.random.IntN(n) + 1) })
	return number
}
