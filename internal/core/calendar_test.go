package core_test

import (
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func TestCalendarRange(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, from, to string
		ok             bool
	}{
		{"one day", "2027-03-01", "2027-03-01", true},
		{"a leap day", "2028-02-29", "2028-03-01", true},
		{"the longest range", "2027-01-01", "2027-03-03", true},
		{"one day more", "2027-01-01", "2027-03-04", false},
		{"backwards", "2027-03-02", "2027-03-01", false},
		{"a day that does not exist", "2027-02-29", "2027-03-01", false},
		{"with a time", "2027-03-01T00:00:00Z", "2027-03-02", false},
		{"short form", "2027-3-1", "2027-03-02", false},
		{"empty", "", "2027-03-02", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			days, err := core.NewCalendarRange(test.from, test.to)
			if test.ok != (err == nil) || (!test.ok && !errors.Is(err, core.ErrInvalidArgument)) {
				t.Fatalf("error = %v, want ok=%t", err, test.ok)
			}
			if test.ok && (string(days.From) != test.from || string(days.To) != test.to) {
				t.Fatalf("range = %+v", days)
			}
		})
	}
}

// OP-3: the day does not depend on the time zone of the machine.
func TestCalendarDayIgnoresTheTimeZone(t *testing.T) {
	t.Parallel()
	date := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	for _, hours := range []int{-12, -5, 0, 14} {
		if day := core.NewCalendarDay(date.In(time.FixedZone("zone", hours*3600))); day != "2027-03-01" {
			t.Errorf("the day is %s at UTC%+d, want 2027-03-01", day, hours)
		}
	}
}
