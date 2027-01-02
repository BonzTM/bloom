package mediaserver

import (
	"context"
	"slices"
	"time"
)

// callClass says how a call gets its slot. The calls of a lower class come first.
type callClass int

const (
	// personCall serves somebody who waits for one answer, such as a list or a click.
	personCall callClass = iota
	// imageCall is one of the dozens that a page asks for together. They give way, so a
	// list does not stand behind all the posters of another page.
	imageCall
	// backgroundCall is the work of Bloom itself. It gives way to everybody.
	backgroundCall
	// queuedClasses is the number of the classes above, which wait for a slot.
	queuedClasses
	// slotlessCall is outside the limit: it neither waits for a slot nor takes one.
	slotlessCall = queuedClasses
)

// maxWaitingCalls bounds the calls of each class that wait at one server. Each class has
// its own queue, so none takes a place in the one of another.
var maxWaitingCalls = [queuedClasses]int{personCall: 64, imageCall: 64, backgroundCall: 16}

// takeSlot takes a free slot. A call of a person or an image that waits would have it already.
func (l *serverLimiter) takeSlot() bool {
	if l.slots >= maxConcurrentCallsPerServer {
		return false
	}
	l.slots++
	return true
}

// grant gives the free slots to the calls that wait: by class, and the oldest of it first.
// Background work leaves one slot free, so the next call of a person does not have to wait.
func (l *serverLimiter) grant() {
	for class := range l.waiting {
		limit := maxConcurrentCallsPerServer
		if callClass(class) == backgroundCall {
			limit--
		}
		for len(l.waiting[class]) > 0 && l.slots < limit {
			call := l.waiting[class][0]
			l.waiting[class] = l.waiting[class][1:]
			l.slots++
			call.queued = false
			close(call.granted)
		}
	}
}

// queueLocked lets a call wait, unless it may not or its queue is full. The call pins the
// entry, so that it is not closed meanwhile.
func (c *adapterCache) queueLocked(build adapterBuild, call *adapterCall) (*adapterCall, error) {
	queue := &build.limiter.waiting[build.class]
	if build.wait <= 0 || len(*queue) >= maxWaitingCalls[build.class] {
		c.releaseLimiterLocked(build.id, build.limiter)
		return nil, saturationError(build.operation)
	}
	call.queued, call.granted = true, make(chan struct{})
	call.entry.active++
	*queue = append(*queue, call)
	return call, nil
}

// await returns a call that has its slot, or gives it up when the wait or the caller's
// context ends first. At the end of its wait, background work takes the last free slot too,
// so that it cannot starve.
func (c *adapterCache) await(
	ctx context.Context, call *adapterCall, operation string, wait time.Duration,
) (*adapterCall, error) {
	// A grant changes queued at any time, so a call that waited is known by its channel.
	if call.granted == nil {
		return call, nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-call.granted:
	case <-timer.C:
	case <-ctx.Done():
	}
	slot := c.settle(call, ctx.Err() == nil)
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

// settle ends the wait and reports whether the call has a slot.
func (c *adapterCache) settle(call *adapterCall, wanted bool) bool {
	c.mu.Lock()
	if !call.queued {
		c.mu.Unlock()
		return true
	}
	queue := &call.limiter.waiting[call.class]
	*queue = slices.DeleteFunc(*queue, func(other *adapterCall) bool { return other == call })
	call.queued = false
	if wanted && call.limiter.takeSlot() {
		c.mu.Unlock()
		return true
	}
	toClose := c.unpinLocked(call)
	c.mu.Unlock()
	closeRetired(toClose)
	return false
}
