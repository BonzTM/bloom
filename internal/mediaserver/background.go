package mediaserver

import (
	"context"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// Background is the service as the workers use it. A call that finds every slot
// busy waits for one behind the calls of people, and longer than those. The methods
// of Service that only workers call wait in the same way.
type Background struct{ *Service }

// Background returns the view of the service for workers.
func (s *Service) Background() Background { return Background{Service: s} }

// Libraries lists libraries through the configured adapter.
func (b Background) Libraries(ctx context.Context, id string) ([]core.Library, error) {
	return b.libraries(ctx, id, b.backgroundAdapter)
}

// Users lists media-server users in binary name and identifier order.
func (b Background) Users(ctx context.Context, id string) ([]core.MediaUser, error) {
	return b.users(ctx, id, b.backgroundAdapter)
}

// AcquireUserProvisioner resolves and reserves one per-server adapter slot.
// The caller must invoke the returned release function exactly once.
func (b Background) AcquireUserProvisioner(
	ctx context.Context, id string,
) (core.MediaUserProvisioner, func(), error) {
	return b.acquireUserProvisioner(ctx, id, b.backgroundAdapter)
}

// backgroundAdapter resolves a call that may wait for a slot behind the calls of
// people. It keeps time for the call itself when the caller has a deadline.
func (s *Service) backgroundAdapter(ctx context.Context, id, operation string) (*adapterCall, error) {
	build := s.adapters.begin(id, operation, backgroundCall, s.backgroundSlotWait)
	call, err := s.resolveAdapter(ctx, build)
	if err == nil {
		call, err = s.adapters.await(ctx, call, operation, s.remainingWait(ctx))
	}
	return call, core.NotAsked(err)
}

// remainingWait is asked when the wait begins: the lookup of the key may have taken
// a part of the caller's time.
func (s *Service) remainingWait(ctx context.Context) time.Duration {
	deadline, ok := ctx.Deadline()
	if !ok {
		return s.backgroundSlotWait
	}
	return max(0, min(s.backgroundSlotWait, time.Until(deadline)-dependencyCallTime))
}
