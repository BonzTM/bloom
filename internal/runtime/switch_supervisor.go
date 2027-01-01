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
	period *callPeriod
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
		next := time.Now().Add(s.gate.timings.interval)
		s.follow(ctx)
		var done <-chan error
		if s.current != nil {
			done = s.current.done
		}
		select {
		case err := <-done:
			if failure := s.ended(err); failure != nil {
				close(s.gate.bloomStops)
				return failure
			}
		case <-time.After(time.Until(next)):
		case <-ctx.Done():
			close(s.gate.bloomStops)
			if s.current == nil {
				return nil
			}
			return s.ended(<-s.current.done)
		}
	}
}

// follow compares what runs with the answer of the store. Without an answer the
// module counts as off, because another process may have turned it off. A set of an
// earlier period stops too, when the off between them was too short to be seen.
func (s *moduleSupervisor) follow(ctx context.Context) {
	state, err := s.gate.read(ctx)
	if ctx.Err() != nil {
		return
	}
	s.noteUnreadable(err)
	var period *callPeriod
	if err != nil {
		s.gate.pause()
	} else {
		period = s.gate.join(state)
	}
	switch {
	case s.current == nil && period != nil:
		s.start(ctx, period)
	case s.current != nil && s.current.period != period && s.current.overdue == nil:
		s.stop()
	}
}

func (s *moduleSupervisor) noteUnreadable(err error) {
	if err != nil && !s.unreadable {
		s.logger.Warn("module pauses without an answer about its switch", "error", err)
	}
	s.unreadable = err != nil
}

func (s *moduleSupervisor) start(ctx context.Context, period *callPeriod) {
	setCtx, cancel := context.WithCancelCause(ctx)
	set := &workerSet{period: period, cancel: cancel, done: make(chan error, 1)}
	s.current = set
	s.logger.Info("module workers started")
	go func() {
		group, groupCtx := errgroup.WithContext(setCtx)
		for _, worker := range s.workers {
			group.Go(func() error { return s.keepRunning(groupCtx, worker) })
		}
		err := group.Wait()
		if err == nil {
			<-setCtx.Done() // workers that end by themselves start again with the next switch
		}
		set.done <- err
	}()
}

// keepRunning starts a worker again that the gate refused. The supervisor then finds
// the reason itself, and stops the worker if it lasts.
func (s *moduleSupervisor) keepRunning(ctx context.Context, worker worker) error {
	for {
		err := worker.runNamed(ctx)
		if !errors.Is(err, core.ErrModuleOff) {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(s.gate.timings.interval):
		}
	}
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
	if set.overdue == nil {
		return err
	}
	set.overdue.Stop()
	if err != nil {
		s.logger.Info("module workers stopped", "error", err)
		return nil
	}
	s.logger.Info("module workers stopped")
	return nil
}
