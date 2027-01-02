package harness

import (
	"testing"
	"time"
)

func TestUntilNewDay(t *testing.T) {
	newYork := time.FixedZone("UTC-5", -5*60*60)
	at := func(zone *time.Location, hour, minute int) time.Time {
		return time.Date(2027, 1, 31, hour, minute, 0, 0, zone)
	}
	for name, test := range map[string]struct {
		now  time.Time
		want time.Duration
	}{
		"at noon":                {at(time.UTC, 12, 0), 0},
		"well before midnight":   {at(time.UTC, 23, 54), 0},
		"right before midnight":  {at(time.UTC, 23, 56), 4 * time.Minute},
		"right after midnight":   {at(time.UTC, 0, 0), 0},
		"before midnight in UTC": {at(newYork, 18, 58), 2 * time.Minute},
		"before midnight here":   {at(newYork, 23, 57), 3 * time.Minute},
	} {
		if got := untilNewDay(test.now, 5*time.Minute); got != test.want {
			t.Errorf("%s: wait %s, want %s", name, got, test.want)
		}
	}
}
