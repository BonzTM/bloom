package fulfilment

import (
	"context"
	"errors"
	"sync"

	"github.com/BonzTM/bloom/internal/core"
)

// The helpers below run one pass and wait for its work, as Run does not. Run
// also checks a request as soon as it is sent. Here pollAvailability does that.

func (m *Manager) runOnce(ctx context.Context) (bool, error) {
	dispatchErr := m.dispatchBatch(ctx)
	processing, err := m.pollAvailability(ctx)
	return processing, errors.Join(dispatchErr, err)
}

func (m *Manager) dispatchBatch(ctx context.Context) error {
	m.sent = func(context.Context, core.MediaRequest) {}
	failures := collect(m.dispatching)
	err := m.startDispatch(ctx)
	m.dispatching.wait()
	return errors.Join(err, failures(), ctx.Err())
}

func (m *Manager) pollAvailability(ctx context.Context) (bool, error) {
	failures := collect(m.checking)
	processing, err := m.startAvailability(ctx)
	m.checking.wait()
	return processing, errors.Join(err, failures())
}

func collect(l *lanes) func() error {
	var mu sync.Mutex
	var failures []error
	l.report = func(_ context.Context, err error) {
		mu.Lock()
		defer mu.Unlock()
		failures = append(failures, err)
	}
	return func() error { return errors.Join(failures...) }
}
