package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// switchTimings are the limits that make the promise of ADR 0013 true in every
// process, without a message between them.
type switchTimings struct {
	// interval is the time between the starts of two readings by the supervisor.
	interval time.Duration
	// readLimit is how old an answer of the store can be when it is used.
	readLimit time.Duration
	// settle is how long the answer to a switch waits after the change is stored. By
	// then every process must know it. In the worst case a reading has just begun and
	// misses it, and the next one takes its whole time: the longer one of interval and
	// readLimit, and then readLimit.
	settle time.Duration
	// drain is how long a call under way can go on after its process has learned that
	// the module went off.
	drain time.Duration
}

func defaultSwitchTimings() switchTimings {
	return switchTimings{
		interval: time.Second, readLimit: 1500 * time.Millisecond, settle: 4 * time.Second, drain: 20 * time.Second,
	}
}

var errSwitchReadLate = errors.New("the answer came too late")

// callPeriod is the time between an on and the next off. Each call and each run of
// the workers belongs to one.
type callPeriod struct {
	// over closes when the time of its last calls ends.
	over chan struct{}
}

// moduleGate lets the calls of one module out while it is on.
type moduleGate struct {
	name    string
	states  core.ModuleStateReader
	timings switchTimings
	// bloomStops closes when Bloom stops.
	bloomStops chan struct{}

	mu sync.Mutex
	// latest is the newest state that this process has read.
	latest core.ModuleState
	// period is nil while the module is off or pauses.
	period *callPeriod
}

var _ core.ModuleGate = (*moduleGate)(nil)

func newModuleGate(name string, states core.ModuleStateReader, timings switchTimings) *moduleGate {
	return &moduleGate{name: name, states: states, timings: timings, bloomStops: make(chan struct{})}
}

// Do implements core.ModuleGate.
func (g *moduleGate) Do(ctx context.Context, call func(context.Context) error) error {
	state, err := g.read(ctx)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		return fmt.Errorf("module %q: %w: %w", g.name, core.ErrModuleOff, err)
	}
	period := g.join(state)
	if period == nil {
		return fmt.Errorf("module %q: %w", g.name, core.ErrModuleOff)
	}
	select {
	case <-g.bloomStops:
		return fmt.Errorf("module %q: Bloom stops: %w", g.name, context.Canceled)
	default:
	}
	callCtx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	go g.endCall(ctx, callCtx, cancel, period)
	return call(callCtx)
}

// read returns only an answer that is still fresh.
func (g *moduleGate) read(ctx context.Context) (core.ModuleState, error) {
	asked := time.Now()
	readCtx, cancel := context.WithTimeout(ctx, g.timings.readLimit)
	defer cancel()
	state, err := g.states.ModuleState(readCtx, g.name)
	if err == nil && time.Since(asked) > g.timings.readLimit {
		err = errSwitchReadLate
	}
	if err != nil {
		return core.ModuleState{}, fmt.Errorf("read the switch: %w", err)
	}
	return state, nil
}

// join returns the period of state, or nil when the module is off. An answer that is
// older than one that this process already has counts as off.
func (g *moduleGate) join(state core.ModuleState) *callPeriod {
	g.mu.Lock()
	defer g.mu.Unlock()
	if state.Change < g.latest.Change {
		return nil
	}
	if state != g.latest {
		g.endPeriodLocked()
		g.latest = state
	}
	if state.On && g.period == nil {
		g.period = &callPeriod{over: make(chan struct{})}
	}
	return g.period
}

// pause ends the period without an answer of the store.
func (g *moduleGate) pause() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.endPeriodLocked()
}

// endPeriodLocked gives the calls under way their last time.
func (g *moduleGate) endPeriodLocked() {
	if period := g.period; period != nil {
		g.period = nil
		time.AfterFunc(g.timings.drain, func() { close(period.over) })
	}
}

// endCall passes the end of the caller on to its call. Only a stop of the module
// leaves the call the time that is left in its period.
func (g *moduleGate) endCall(ctx, callCtx context.Context, cancel context.CancelCauseFunc, period *callPeriod) {
	callerLeft := ctx.Done()
	for {
		select {
		case <-callCtx.Done():
			return
		case <-period.over:
			cancel(core.ErrModuleCallEnded)
			return
		case <-g.bloomStops:
			cancel(context.Canceled)
			return
		case <-callerLeft:
			if cause := context.Cause(ctx); !errors.Is(cause, core.ErrModuleOff) {
				cancel(cause)
				return
			}
			callerLeft = nil
		}
	}
}
