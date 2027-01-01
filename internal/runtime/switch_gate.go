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
	// interval is the time between two readings by the supervisor.
	interval time.Duration
	// readLimit is how old an answer of the store can be when a call starts.
	readLimit time.Duration
	// settle is how long the answer to a switch waits after it is stored. By then
	// every process has read it, and every call that an earlier reading allowed has
	// started. It must be longer than interval and readLimit together.
	settle time.Duration
	// drain is how long a call under way can go on after its process has read that
	// the module is off.
	drain time.Duration
}

func defaultSwitchTimings() switchTimings {
	return switchTimings{
		interval: time.Second, readLimit: 2 * time.Second, settle: 4 * time.Second, drain: 20 * time.Second,
	}
}

var errSwitchReadLate = errors.New("the answer came too late")

// moduleGate lets the calls of one module out while it is on.
type moduleGate struct {
	name    string
	states  core.ModuleStateReader
	timings switchTimings
	// bloomStops closes when Bloom stops.
	bloomStops chan struct{}

	mu sync.Mutex
	// period closes when the time of its calls ends. It holds the calls since the
	// module was last seen off, and is nil without one.
	period chan struct{}
}

var _ core.ModuleGate = (*moduleGate)(nil)

func newModuleGate(name string, states core.ModuleStateReader, timings switchTimings) *moduleGate {
	return &moduleGate{name: name, states: states, timings: timings, bloomStops: make(chan struct{})}
}

// Do implements core.ModuleGate.
func (g *moduleGate) Do(ctx context.Context, call func(context.Context) error) error {
	// The period comes before the reading, so that a call that an old reading allowed
	// counts as one from before the stop.
	period := g.currentPeriod()
	if err := g.confirm(ctx); err != nil {
		return err
	}
	callCtx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	go g.endCall(ctx, callCtx, cancel, period)
	return call(callCtx)
}

// confirm returns nil only for an answer of the store that is on and still fresh.
func (g *moduleGate) confirm(ctx context.Context) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	asked := time.Now()
	readCtx, cancel := context.WithTimeout(ctx, g.timings.readLimit)
	defer cancel()
	on, err := g.states.ModuleOn(readCtx, g.name)
	switch {
	case err != nil:
		return fmt.Errorf("read the switch of module %q: %w", g.name, err)
	case !on:
		return fmt.Errorf("module %q: %w", g.name, core.ErrModuleOff)
	case time.Since(asked) > g.timings.readLimit:
		return fmt.Errorf("read the switch of module %q: %w", g.name, errSwitchReadLate)
	}
	return nil
}

// endCall passes the end of the caller on to its call. Only a stop of the module
// leaves the call the time that is left in its period.
func (g *moduleGate) endCall(ctx, callCtx context.Context, cancel context.CancelCauseFunc, period <-chan struct{}) {
	select {
	case <-callCtx.Done():
		return
	case <-period:
		cancel(core.ErrModuleCallEnded)
		return
	case <-ctx.Done():
	}
	if cause := context.Cause(ctx); !errors.Is(cause, core.ErrModuleOff) {
		cancel(cause)
		return
	}
	select {
	case <-callCtx.Done():
	case <-period:
		cancel(core.ErrModuleCallEnded)
	case <-g.bloomStops:
		cancel(context.Canceled)
	}
}

func (g *moduleGate) currentPeriod() <-chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.period == nil {
		g.period = make(chan struct{})
	}
	return g.period
}

// endPeriod gives the calls under way their last time. Later calls get a new period.
// A call that starts at the moment of the reading, because the module just went on,
// can be among the earlier ones. It then ends early, and never late.
func (g *moduleGate) endPeriod() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.period == nil {
		return
	}
	period := g.period
	g.period = nil
	time.AfterFunc(g.timings.drain, func() { close(period) })
}
