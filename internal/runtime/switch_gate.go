package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/moduleswitch"
)

// switchTimings are the limits that make the promise of ADR 0013 true in every
// process, without a message between them.
type switchTimings struct {
	// interval is the time between the starts of two readings by the supervisor.
	interval time.Duration
	// readLimit is how old an answer of the store can be when it is used.
	readLimit time.Duration
	// settle is how long the answer to a switch waits after the change is stored. It
	// must be longer than learn.
	settle time.Duration
	// drain is how long a call under way can go on after its period ended.
	drain time.Duration
}

func defaultSwitchTimings() switchTimings {
	return switchTimings{
		interval: time.Second, readLimit: 1500 * time.Millisecond, settle: 4 * time.Second, drain: 20 * time.Second,
	}
}

// learn is how long it takes at most until a process knows a change. In the worst case a
// reading has just begun and misses it, and the next one takes its whole time.
func (t switchTimings) learn() time.Duration { return max(t.interval, t.readLimit) + t.readLimit }

var errSwitchReadLate = errors.New("the answer came too late")

// moduleGate lets the calls of one module out during its periods.
type moduleGate struct {
	name    string
	states  core.ModuleStateReader
	timings switchTimings
	// current is the period that the supervisor opened, until its workers have ended.
	current atomic.Pointer[modulePeriod]
}

var _ core.ModuleGate = (*moduleGate)(nil)

func newModuleGate(name string, states core.ModuleStateReader, timings switchTimings) *moduleGate {
	return &moduleGate{name: name, states: states, timings: timings}
}

// currentPeriod is what this process does for the module now.
func (g *moduleGate) currentPeriod() moduleswitch.Period {
	period := g.current.Load()
	if period == nil {
		return moduleswitch.Period{}
	}
	return moduleswitch.Period{Change: period.change, Open: period.ended() == nil}
}

// periodKey finds the period of a worker, or of an outer call, in its context.
type periodKey struct{ gate *moduleGate }

// Do implements core.ModuleGate.
func (g *moduleGate) Do(ctx context.Context, call func(context.Context) error) error {
	// A worker stays in its own period. A request takes the one of this moment, before
	// the reading, so that the answer is never about an earlier period.
	period, own := ctx.Value(periodKey{g}).(*modulePeriod)
	if !own {
		period = g.current.Load()
	}
	if period == nil {
		return fmt.Errorf("module %q: %w", g.name, core.ErrModuleOff)
	}
	asked := time.Now()
	state, err := g.read(ctx)
	callCtx, release := g.callContext(ctx, period, own)
	defer release()
	// These checks are the last step before the call.
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err == nil && time.Since(asked) > g.timings.readLimit {
		err = errSwitchReadLate
	}
	period.judge(state, err)
	if ended := period.ended(); ended != nil {
		return fmt.Errorf("module %q: %w", g.name, errors.Join(ended, err))
	}
	return call(callCtx)
}

// callContext returns the context for a call, which ends with its caller and with its
// period. Only the end of its own period leaves it the time until the period is over.
func (g *moduleGate) callContext(ctx context.Context, period *modulePeriod, own bool) (callCtx context.Context, release func()) {
	base, stopDeadline := context.WithValue(context.WithoutCancel(ctx), periodKey{g}, period), func() {}
	if deadline, limited := ctx.Deadline(); limited {
		base, stopDeadline = context.WithDeadline(base, deadline)
	}
	callCtx, cancel := context.WithCancelCause(base)
	forgetPeriod := period.whenOver(func(cause error) {
		if !core.AllowedAfterStop(ctx) || errors.Is(cause, core.ErrModuleCallEnded) {
			cancel(cause)
		}
	})
	forgetCaller := context.AfterFunc(ctx, func() {
		if cause := context.Cause(ctx); !own || !errors.Is(cause, core.ErrModuleOff) {
			cancel(cause)
		}
	})
	return callCtx, func() {
		forgetCaller()
		forgetPeriod()
		cancel(nil)
		stopDeadline()
	}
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
		return core.ModuleState{}, fmt.Errorf("%w: %w", core.ErrModuleStateUnknown, err)
	}
	return state, nil
}
