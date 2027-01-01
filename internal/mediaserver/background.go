package mediaserver

import (
	"context"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// Background is the service as the workers use it. A call that finds every slot
// busy waits for one, where the same call for a person fails at once. The methods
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
	build := s.adapters.begin(id, operation, s.backgroundSlotWait)
	build.class = backgroundCall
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

// takeSlot takes a free slot. Background work leaves it to a person who waits.
func (l *serverLimiter) takeSlot(class callClass) bool {
	if class == backgroundCall && l.queued > 0 {
		return false
	}
	select {
	case l.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

// grantBackground gives slots to the background calls that wait, oldest first. It
// leaves one slot free: a page call does not wait, so it would fail if the queue
// took each slot at the moment when it becomes free.
func (l *serverLimiter) grantBackground() {
	for len(l.background) > 0 && len(l.slots) < cap(l.slots)-1 && l.takeSlot(backgroundCall) {
		call := l.background[0]
		l.background = l.background[1:]
		call.queued = false
		close(call.granted)
	}
}

func (c *adapterCache) queueBackgroundLocked(build adapterBuild, call *adapterCall) (*adapterCall, error) {
	if build.wait <= 0 || len(build.limiter.background) >= maxQueuedBackgroundCallsPerServer {
		c.releaseLimiterLocked(build.id, build.limiter)
		return nil, saturationError(build.operation)
	}
	call.queued, call.granted = true, make(chan struct{})
	call.entry.active++
	build.limiter.background = append(build.limiter.background, call)
	return call, nil
}

// awaitBackground waits for a grant. At the end of the wait the call takes the last
// free slot too, as a new call does, so that it cannot starve.
func (c *adapterCache) awaitBackground(
	ctx context.Context, call *adapterCall, operation string, wait time.Duration,
) (*adapterCall, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-call.granted:
	case <-timer.C:
	case <-ctx.Done():
	}
	slot := c.settleBackground(call, ctx.Err() == nil)
	if ctx.Err() != nil {
		if slot {
			c.release(call)
		}
		return nil, waitError(ctx, operation)
	}
	if !slot {
		return nil, saturationError(operation)
	}
	return c.refuseDeleted(call)
}

// settleBackground ends the wait and reports whether the call has a slot.
func (c *adapterCache) settleBackground(call *adapterCall, wanted bool) bool {
	c.mu.Lock()
	if !call.queued {
		c.mu.Unlock()
		return true
	}
	call.limiter.background = slices.DeleteFunc(call.limiter.background, func(other *adapterCall) bool { return other == call })
	call.queued = false
	if wanted && call.limiter.takeSlot(backgroundCall) {
		c.mu.Unlock()
		return true
	}
	toClose := c.unpinLocked(call)
	c.mu.Unlock()
	closeRetired(toClose)
	return false
}
