package core

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func growthWindow(t *testing.T, from, to, zone string) StatsWindow {
	t.Helper()
	window, err := NewStatsRangeWindow(from, to, "94000000-0000-4000-8000-000000000001", zone, windowNow)
	if err != nil {
		t.Fatal(err)
	}
	return window
}

func growthBucket(date string, total, added, removed int64) LibraryGrowthBucket {
	return LibraryGrowthBucket{Date: date, Total: &total, Added: added, Removed: &removed}
}

// AC-11: totals at the end of each day, and additions only before the record began.
func TestLibraryGrowthCountsTitlesAtTheEndOfEachDay(t *testing.T) {
	t.Parallel()
	at := func(day, hour int) time.Time { return time.Date(2026, 9, day, hour, 0, 0, 0, time.UTC) }
	recorded := at(3, 12)
	// The title that left on the 3rd did so an hour before the record began.
	slots := []LibraryTitleSlot{
		{At: at(2, 9), Arrived: 5, Added: 4},
		{At: at(3, 11), Departed: 1},
		{At: at(4, 10), Arrived: 2, Added: 2},
		{At: at(5, 10), Departed: 1, Removed: 1},
		{At: at(6, 23), Arrived: 1, Added: 1},
	}
	for name, test := range map[string]struct {
		zone     string
		recorded *time.Time
		slots    []LibraryTitleSlot
		want     []LibraryGrowthBucket
	}{
		"recorded from day 3": {"UTC", &recorded, slots, []LibraryGrowthBucket{
			{Date: "2026-09-02", Added: 4},
			growthBucket("2026-09-03", 10, 0, 0), growthBucket("2026-09-04", 12, 2, 0),
			growthBucket("2026-09-05", 11, 0, 1), growthBucket("2026-09-06", 12, 1, 0),
		}},
		"two hours east, the last one comes a day later": {"Etc/GMT-2", &recorded, slots[:4], []LibraryGrowthBucket{
			{Date: "2026-09-02", Added: 4},
			growthBucket("2026-09-03", 10, 0, 0), growthBucket("2026-09-04", 12, 2, 0),
			growthBucket("2026-09-05", 11, 0, 1), growthBucket("2026-09-06", 11, 0, 0),
		}},
		"never walked": {"UTC", nil, nil, []LibraryGrowthBucket{
			{Date: "2026-09-02"}, {Date: "2026-09-03"}, {Date: "2026-09-04"}, {Date: "2026-09-05"}, {Date: "2026-09-06"},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			window := growthWindow(t, "2026-09-02", "2026-09-06", test.zone)
			if got := NewLibraryGrowth(window, test.recorded, 6, test.slots); !reflect.DeepEqual(got.Buckets, test.want) {
				t.Errorf("buckets = %s, want %s", growthText(got.Buckets), growthText(test.want))
			}
		})
	}
}

func growthText(buckets []LibraryGrowthBucket) string {
	text, err := json.Marshal(buckets)
	if err != nil {
		return err.Error()
	}
	return string(text)
}

func TestRollingWindowBecomesWholeDays(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 10, 1, 30, 0, 0, time.UTC)
	window, err := NewStatsWindow(2, "", "America/New_York", now)
	if err != nil {
		t.Fatal(err)
	}
	// It is still the evening of the 9th in New York.
	got := window.WholeDays()
	if !got.Start.Equal(time.Date(2026, 9, 8, 4, 0, 0, 0, time.UTC)) || !got.End.Equal(time.Date(2026, 9, 10, 4, 0, 0, 0, time.UTC)) ||
		len(got.BucketDates()) != 2 || !got.valid() {
		t.Fatalf("whole days = %s to %s", got.Start, got.End)
	}
}
