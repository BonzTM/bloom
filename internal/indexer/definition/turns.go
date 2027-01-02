package definition

import (
	"context"
	"sync"
)

// turns lets a few pieces of work run at a time. Short ones go before long ones, and
// those of the same kind in the order in which they came.
type turns struct {
	mu          sync.Mutex
	free        int
	short, long []chan struct{}
}

func newTurns(count int) *turns { return &turns{free: count} }

// take waits for a turn, which give ends.
func (t *turns) take(ctx context.Context, long bool) error {
	queue := &t.short
	if long {
		queue = &t.long
	}
	t.mu.Lock()
	if t.free > 0 {
		t.free--
		t.mu.Unlock()
		return nil
	}
	mine := make(chan struct{}, 1)
	*queue = append(*queue, mine)
	t.mu.Unlock()
	select {
	case <-mine:
		return nil
	case <-ctx.Done():
		t.leave(queue, mine)
		return ctx.Err()
	}
}

// leave takes a place out of the queue, or passes on a turn that came at the same moment.
func (t *turns) leave(queue *[]chan struct{}, mine chan struct{}) {
	t.mu.Lock()
	for index, place := range *queue {
		if place == mine {
			*queue = append((*queue)[:index], (*queue)[index+1:]...)
			t.mu.Unlock()
			return
		}
	}
	t.mu.Unlock()
	t.give()
}

func (t *turns) give() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, queue := range []*[]chan struct{}{&t.short, &t.long} {
		if len(*queue) > 0 {
			(*queue)[0] <- struct{}{}
			*queue = (*queue)[1:]
			return
		}
	}
	t.free++
}

func (t *turns) waiting() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.short) + len(t.long)
}
