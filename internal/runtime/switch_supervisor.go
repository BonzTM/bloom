package runtime

import (
	"context"
	"log/slog"
	"time"

	"golang.org/x/sync/errgroup"
)

// moduleSupervisor opens the periods of one module with a switch, and runs its workers
// in them. One goroutine owns it.
type moduleSupervisor struct {
	gate    *moduleGate
	workers []worker
	logger  *slog.Logger
	// unreadable keeps one failure of the store from a message each second.
	unreadable bool
}

func superviseModule(module module, logger *slog.Logger) worker {
	supervisor := &moduleSupervisor{
		gate: module.gate, workers: module.workers, logger: logger.With("module", module.name),
	}
	return worker{name: module.name + " switch", run: supervisor.run}
}

// run follows the switch until ctx ends or a worker fails. The workers of a period
// must end before the next one opens, so no worker runs twice in one process.
func (s *moduleSupervisor) run(ctx context.Context) error {
	for {
		tick := time.After(s.gate.timings.interval)
		s.follow(ctx)
		var finished <-chan error
		if period := s.gate.current.Load(); period != nil {
			finished = period.finished
		}
		select {
		case <-tick:
			continue
		case failure := <-finished:
			s.gate.current.Store(nil)
			if failure != nil {
				return failure
			}
		case <-ctx.Done():
			if finished != nil {
				return <-finished
			}
		}
		select {
		case <-tick:
		case <-ctx.Done():
			return nil
		}
	}
}

// follow compares the period with the answer of the store. Without an answer the
// module counts as off, because another process may have turned it off.
func (s *moduleSupervisor) follow(ctx context.Context) {
	state, err := s.gate.read(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil && !s.unreadable {
		s.logger.Warn("module pauses without an answer about its switch", "error", err)
	}
	s.unreadable = err != nil
	if period := s.gate.current.Load(); period != nil {
		period.judge(state, err)
	} else if state.On {
		s.open(ctx, state.Change)
	}
}

func (s *moduleSupervisor) open(ctx context.Context, change int64) {
	period, work := s.gate.newPeriod(ctx, change)
	s.gate.current.Store(period)
	s.logger.Info("module workers started")
	go func() { period.finished <- s.runWorkers(work) }()
}

// runWorkers returns when all workers have ended and the period too. Its error is a
// failure of a worker from before the end.
func (s *moduleSupervisor) runWorkers(ctx context.Context) error {
	group, groupCtx := errgroup.WithContext(ctx)
	for _, worker := range s.workers {
		group.Go(func() error {
			err := worker.run(groupCtx)
			if ctx.Err() == nil { // first, because the text of an error can take time
				return worker.named(err)
			}
			s.noteLate(worker.named(err))
			return nil
		})
	}
	stopWarning := s.warnWhenOverdue(groupCtx)
	err := group.Wait()
	stopWarning()
	if err == nil {
		<-ctx.Done() // workers that end by themselves start again with the next period
	}
	s.logger.Info("module workers stopped")
	return err
}

// noteLate keeps what a worker said after the end of its period.
func (s *moduleSupervisor) noteLate(err error) {
	if err != nil {
		s.logger.Info("module worker interrupted", "error", err)
	}
}

// warnWhenOverdue says in the log that workers go on long after ctx ended.
func (s *moduleSupervisor) warnWhenOverdue(ctx context.Context) (stop func()) {
	stopped := make(chan struct{})
	go func() {
		select {
		case <-stopped:
			return
		case <-ctx.Done():
		}
		select {
		case <-stopped:
		case <-time.After(s.gate.timings.drain + s.gate.timings.settle):
			s.logger.Error("module workers do not stop")
		}
	}()
	return func() { close(stopped) }
}
