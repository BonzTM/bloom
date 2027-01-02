package core_test

import (
	"math"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// DL-12: what a site asks for, in the forms that sites use, and nothing for anything else.
func TestSeedingWish(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		seconds, ratio string
		want           core.Seeding
	}{
		"both":                     {"259200", "1.1", core.Seeding{Time: 72 * time.Hour, Percent: 110}},
		"only the time":            {"172800.0", "", core.Seeding{Time: 48 * time.Hour}},
		"only the ratio":           {"", " 1 ", core.Seeding{Percent: 100}},
		"parts are rounded up":     {"61", "0.333", core.Seeding{Time: 2 * time.Minute, Percent: 34}},
		"nothing":                  {"", "", core.Seeding{}},
		"zero":                     {"0", "0", core.Seeding{}},
		"less than nothing":        {"-1", "-1", core.Seeding{}},
		"words":                    {"two days", "NaN", core.Seeding{}},
		"more than any real rule":  {"1e300", "Inf", core.Seeding{}},
		"one of them is a mistake": {"86400", "one", core.Seeding{Time: 24 * time.Hour}},
	} {
		if got := core.SeedingWish(test.seconds, test.ratio); got != test.want {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}

func TestSeedingDone(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		seconds int64
		ratio   float64
		want    core.Seeding
	}{
		"rounded down": {59, 0.999, core.Seeding{Time: 59 * time.Second, Percent: 99}},
		"exact":        {3600, 1.1, core.Seeding{Time: time.Hour, Percent: 110}},
		"not known":    {-1, -1, core.Seeding{}},
		"no number":    {0, math.NaN(), core.Seeding{}},
		"no end":       {math.MaxInt64, math.Inf(1), core.Seeding{Time: 10 * 365 * 24 * time.Hour, Percent: 100_000}},
	} {
		if got := core.SeedingDone(test.seconds, test.ratio); got != test.want {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}
