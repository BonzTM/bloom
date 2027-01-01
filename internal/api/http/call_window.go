package http

import (
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// maxIdleCallWindows is the number of windows at which the ended ones are removed.
// Only a valid key gets a window, so there are never more than keys.
const maxIdleCallWindows = 1024

type callWindow struct {
	began time.Time
	calls int
}

// callWindows counts the calls of each key in a window that its first call opens.
type callWindows struct {
	clock  core.Clock
	length time.Duration
	limit  int

	mu   sync.Mutex
	open map[string]*callWindow
}

func newCallWindows(clock core.Clock, length time.Duration, limit int) *callWindows {
	return &callWindows{clock: clock, length: length, limit: limit, open: make(map[string]*callWindow)}
}

// allow counts a call, or returns how long the caller must wait.
func (c *callWindows) allow(key string) (bool, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock.Now()
	window := c.open[key]
	if window == nil || c.ended(window, now) {
		c.removeEnded(now)
		window = &callWindow{began: now}
		c.open[key] = window
	}
	if window.calls >= c.limit {
		return false, c.length - now.Sub(window.began)
	}
	window.calls++
	return true, 0
}

// ended also closes a window from the future, after the clock went back.
func (c *callWindows) ended(window *callWindow, now time.Time) bool {
	age := now.Sub(window.began)
	return age < 0 || age >= c.length
}

func (c *callWindows) removeEnded(now time.Time) {
	if len(c.open) < maxIdleCallWindows {
		return
	}
	for key, window := range c.open {
		if c.ended(window, now) {
			delete(c.open, key)
		}
	}
}
