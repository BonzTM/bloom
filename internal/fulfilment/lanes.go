package fulfilment

import (
	"context"
	"slices"
	"sync"

	"github.com/BonzTM/bloom/internal/core"
)

// lanes works on the requests of each download manager one after the other, and
// on the managers side by side. A manager that hangs then holds up its own
// requests and no others.
type lanes struct {
	work func(context.Context, core.MediaRequest) error
	// report receives what went wrong with a request.
	report func(context.Context, error)

	mu sync.Mutex
	// queues has an entry for each manager with work. The first request of a
	// queue is the one in progress.
	queues  map[string][]core.MediaRequest
	running sync.WaitGroup
}

func newLanes(work func(context.Context, core.MediaRequest) error, report func(context.Context, error)) *lanes {
	return &lanes{work: work, report: report, queues: make(map[string][]core.MediaRequest)}
}

// add queues a request and does not wait for the work. A request that is in the
// queue already stays there once, so a queue is never longer than the number of
// open requests at its manager. It gets the newer data, because it can have been
// sent again since.
func (l *lanes) add(ctx context.Context, managerID string, request core.MediaRequest) {
	l.mu.Lock()
	defer l.mu.Unlock()
	queue, running := l.queues[managerID]
	if index := slices.IndexFunc(queue, func(queued core.MediaRequest) bool { return queued.ID == request.ID }); index >= 0 {
		queue[index] = request
		return
	}
	l.queues[managerID] = append(queue, request)
	if !running {
		l.running.Go(func() { l.run(ctx, managerID) })
	}
}

// run works until the queue is empty. After ctx ends it only empties the queue.
func (l *lanes) run(ctx context.Context, managerID string) {
	for request, ok := l.first(managerID); ok; request, ok = l.next(managerID) {
		if ctx.Err() != nil {
			continue
		}
		if err := l.work(ctx, request); err != nil {
			l.report(ctx, err)
		}
	}
}

func (l *lanes) first(managerID string) (core.MediaRequest, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	queue := l.queues[managerID]
	if len(queue) == 0 {
		return core.MediaRequest{}, false
	}
	return queue[0], true
}

// next removes the finished request and returns the one after it. A queue that
// is then empty ends together with its goroutine, so that add starts a new one.
func (l *lanes) next(managerID string) (core.MediaRequest, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	queue := l.queues[managerID][1:]
	if len(queue) == 0 {
		delete(l.queues, managerID)
		return core.MediaRequest{}, false
	}
	l.queues[managerID] = queue
	return queue[0], true
}

func (l *lanes) wait() { l.running.Wait() }
