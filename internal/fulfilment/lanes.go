package fulfilment

import (
	"context"
	"sync"

	"github.com/BonzTM/bloom/internal/core"
)

// lanes works on the requests of each download manager separately, with at most
// one batch for each manager at a time. A manager that hangs then holds up its
// own requests and no others. Only one goroutine may start batches.
type lanes struct {
	// again asks for another pass, for requests that found their lane busy.
	again func()
	// report receives what went wrong in a batch.
	report func(context.Context, error)

	mu sync.Mutex
	// busy has an entry for each running lane. It is true when a pass left
	// requests behind for it.
	busy    map[string]bool
	running sync.WaitGroup
}

func newLanes(again func(), report func(context.Context, error)) *lanes {
	return &lanes{again: again, report: report, busy: make(map[string]bool)}
}

// working returns the managers that have a batch now. Take it before reading
// requests: a batch that ends after the read leaves outdated requests in it.
func (l *lanes) working() map[string]bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	managers := make(map[string]bool, len(l.busy))
	for id := range l.busy {
		managers[id] = true
	}
	return managers
}

// start gives each manager its batch and does not wait for the work. A manager
// that was working before the requests were read gets them in a later pass.
func (l *lanes) start(
	ctx context.Context, working map[string]bool, batches map[string][]core.MediaRequest,
	work func([]core.MediaRequest) error,
) {
	for id, batch := range batches {
		if working[id] {
			l.postpone(id)
			continue
		}
		l.mu.Lock()
		l.busy[id] = false
		l.mu.Unlock()
		l.running.Go(func() {
			defer l.finish(id)
			if err := work(batch); err != nil {
				l.report(ctx, err)
			}
		})
	}
}

func (l *lanes) postpone(id string) {
	l.mu.Lock()
	_, working := l.busy[id]
	if working {
		l.busy[id] = true
	}
	l.mu.Unlock()
	if !working {
		l.again()
	}
}

func (l *lanes) finish(id string) {
	l.mu.Lock()
	postponed := l.busy[id]
	delete(l.busy, id)
	l.mu.Unlock()
	if postponed {
		l.again()
	}
}

func (l *lanes) wait() { l.running.Wait() }
