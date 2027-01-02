package harness

import (
	"context"
	"time"
)

// WaitPastMidnight waits when a day ends within span, so that what follows is on one day.
// The checks read pages of Bloom that show the day of the browser, and the API has the day
// in UTC.
func WaitPastMidnight(ctx context.Context, span time.Duration) error {
	wait := untilNewDay(time.Now(), span)
	if wait == 0 {
		return nil
	}
	select {
	case <-time.After(wait):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// untilNewDay returns how long the last midnight within span is away, here and in UTC,
// or 0 without one.
func untilNewDay(now time.Time, span time.Duration) time.Duration {
	wait := time.Duration(0)
	for _, zone := range []*time.Location{now.Location(), time.UTC} {
		year, month, day := now.In(zone).Date()
		if left := time.Date(year, month, day+1, 0, 0, 0, 0, zone).Sub(now); left <= span {
			wait = max(wait, left)
		}
	}
	return wait
}
