package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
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
	// drain is how long a call under way can go on after its period ended.
	drain time.Duration
}

func defaultSwitchTimings() switchTimings {
	return switchTimings{
		interval: time.Second, readLimit: 1500 * time.Millisecond, settle: 4 * time.Second, drain: 20 * time.Second,
	}
}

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
	state, err := g.read(ctx)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	period.judge(state, err)
	if ended := period.ended(); ended != nil {
		return fmt.Errorf("module %q: %w", g.name, errors.Join(ended, err))
	}
	callCtx, cancel := context.WithCancelCause(context.WithValue(context.WithoutCancel(ctx), periodKey{g}, period))
	defer cancel(nil)
	defer period.whenOver(cancel)()
	defer context.AfterFunc(ctx, func() {
		// The end of its own period leaves a call the time until the period is over.
		if cause := context.Cause(ctx); !own || !errors.Is(cause, core.ErrModuleOff) {
			cancel(cause)
		}
	})()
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
