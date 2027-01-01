package runtime

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// modulePeriod is the time between an on and the next off of a module in one process.
// The workers that started with it and all its calls belong to it. It ends once, and
// the end of Bloom ends it too.
type modulePeriod struct {
	change int64
	// end stops the workers, and lets no more call start. Every end goes through it.
	end context.CancelCauseFunc
	// ended is why the period ended, or nil.
	ended func() error
	// whenOver runs its argument with the reason when no call may go on: some time
	// after the end, or at once when Bloom stops. It returns how to forget that.
	whenOver func(func(error)) func() bool
	// finished gets one result when all workers have ended: a failure from before the
	// end of the period, which must stop Bloom, or nil.
	finished chan error
}

// newPeriod returns a period of ctx, which is the context of Bloom, and the context
// for its workers.
func (g *moduleGate) newPeriod(ctx context.Context, change int64) (*modulePeriod, context.Context) {
	work, end := context.WithCancelCause(ctx)
	// The calls end only after work, also when Bloom stops. Two contexts that hang on
	// ctx end in any order, and a worker that returns with its ended call before the
	// period ended counts as failed.
	calls, endCalls := context.WithCancelCause(context.WithoutCancel(ctx))
	context.AfterFunc(work, func() {
		forgetBloom := context.AfterFunc(ctx, func() { endCalls(context.Cause(ctx)) })
		time.AfterFunc(g.timings.drain, func() {
			forgetBloom()
			endCalls(core.ErrModuleCallEnded)
		})
	})
	period := &modulePeriod{
		change: change, end: end, finished: make(chan error, 1),
		ended: func() error { return context.Cause(work) },
		whenOver: func(stop func(error)) func() bool {
			return context.AfterFunc(calls, func() { stop(context.Cause(calls)) })
		},
	}
	return period, context.WithValue(work, periodKey{g}, period)
}

// judge ends the period unless the answer of the store is about it and says on. The
// reading must have begun in the period.
func (p *modulePeriod) judge(state core.ModuleState, err error) {
	switch {
	case err != nil: // Later calls of this period get the reason too.
		p.end(fmt.Errorf("%w: %w", core.ErrModuleOff, err))
	case !state.On || state.Change != p.change:
		p.end(core.ErrModuleOff)
	}
}
