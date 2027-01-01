package runtime

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/BonzTM/bloom/internal/core"
)

// moduleSupervisor runs the workers of one module with a switch while it is on. One
// goroutine owns it.
type moduleSupervisor struct {
	gate    *moduleGate
	workers []worker
	logger  *slog.Logger
	// current is what runs now, or stops. It is nil while the module is off.
	current *workerSet
	// unreadable keeps one failure of the store from a message each second.
	unreadable bool
}

// workerSet is one run of all workers of a module.
type workerSet struct {
	cancel context.CancelCauseFunc
	// done gets one result: when a worker fails, or when all ended after a stop.
	done chan error
	// overdue says in the log that the set does not stop. It is nil before the stop.
	overdue *time.Timer
}

func superviseModule(module module, logger *slog.Logger) worker {
	supervisor := &moduleSupervisor{
		gate: module.gate, workers: module.workers, logger: logger.With("module", module.name),
	}
	return worker{name: module.name + " switch", run: supervisor.run}
}

// run follows the switch until ctx ends or a worker fails. A set that stops must end
// before the next one starts, so no worker runs twice in one process.
func (s *moduleSupervisor) run(ctx context.Context) error {
	for {
		s.follow(ctx, s.gate.confirm(ctx))
		var done <-chan error
		if s.current != nil {
			done = s.current.done
		}
		select {
		case err := <-done:
			if failure := s.ended(err); failure != nil {
				return failure
			}
		case <-time.After(s.gate.timings.interval):
		case <-ctx.Done():
			close(s.gate.bloomStops)
			return s.finish()
		}
	}
}

// follow compares what runs with the answer of the store. Without an answer the
// module counts as off, because another process may have turned it off.
func (s *moduleSupervisor) follow(ctx context.Context, off error) {
	if ctx.Err() != nil {
		return
	}
	s.noteUnreadable(off)
	switch {
	case off != nil:
		s.gate.endPeriod()
		if s.current != nil && s.current.overdue == nil {
			s.stop()
		}
	case s.current == nil:
		s.start(ctx)
	}
}

func (s *moduleSupervisor) noteUnreadable(off error) {
	unreadable := off != nil && !errors.Is(off, core.ErrModuleOff)
	if unreadable && !s.unreadable {
		s.logger.Warn("module pauses without an answer about its switch", "error", off)
	}
	s.unreadable = unreadable
}

func (s *moduleSupervisor) start(ctx context.Context) {
	setCtx, cancel := context.WithCancelCause(ctx)
	set := &workerSet{cancel: cancel, done: make(chan error, 1)}
	s.current = set
	s.logger.Info("module workers started")
	go func() {
		group, groupCtx := errgroup.WithContext(setCtx)
		for _, worker := range s.workers {
			group.Go(func() error { return worker.runNamed(groupCtx) })
		}
		err := group.Wait()
		if err == nil {
			<-setCtx.Done() // workers that end by themselves start again with the next switch
		}
		set.done <- err
	}()
}

func (s *moduleSupervisor) stop() {
	s.logger.Info("module workers stopping")
	s.current.cancel(core.ErrModuleOff)
	s.current.overdue = time.AfterFunc(s.gate.timings.drain+s.gate.timings.settle, func() {
		s.logger.Error("module workers do not stop")
	})
}

// ended clears the set. It returns only a failure that must stop Bloom: after a stop,
// an interrupted worker can end with any error.
func (s *moduleSupervisor) ended(err error) error {
	set := s.current
	s.current = nil
	set.cancel(nil)
	if set.overdue != nil {
		set.overdue.Stop()
	} else if !errors.Is(err, core.ErrModuleOff) {
		return err
	}
	if err != nil {
		s.logger.Info("module workers stopped", "error", err)
		return nil
	}
	s.logger.Info("module workers stopped")
	return nil
}

func (s *moduleSupervisor) finish() error {
	if s.current == nil {
		return nil
	}
	return s.ended(<-s.current.done)
}
