package core

import (
	"maps"
	"sync"
	"time"
)

const (
	repeatInterval = time.Hour
	maxRepeatKeys  = 1024
)

// RepeatDecision says what to report of a fault.
type RepeatDecision int

const (
	// RepeatSilent reports nothing.
	RepeatSilent RepeatDecision = iota
	// RepeatReport reports the fault.
	RepeatReport
	// RepeatMore reports only that there are more faults than the guard remembers.
	RepeatMore
)

// RepeatGuard keeps a fault that every poll finds from filling the log: it is reported
// once an hour. A full memory drops only faults whose hour is over. The zero value is ready.
type RepeatGuard struct {
	mu       sync.Mutex
	reported map[string]time.Time
	more     time.Time
}

// Decide says what to report of the fault now.
func (g *RepeatGuard) Decide(key string, now time.Time) RepeatDecision {
	g.mu.Lock()
	defer g.mu.Unlock()
	maps.DeleteFunc(g.reported, func(_ string, at time.Time) bool { return now.Sub(at) >= repeatInterval })
	if _, known := g.reported[key]; known || len(g.reported) >= maxRepeatKeys && now.Sub(g.more) < repeatInterval {
		return RepeatSilent
	}
	if len(g.reported) >= maxRepeatKeys {
		g.more = now
		return RepeatMore
	}
	if g.reported == nil {
		g.reported = make(map[string]time.Time)
	}
	g.reported[key] = now
	return RepeatReport
}
