package core

import (
	"errors"
	"testing"
	"time"
)

var windowNow = time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)

func TestStatsRangeWindowCoversWholeLocalDays(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, from, to, zone string
		days                 int
		start, end           time.Time
	}{
		{
			"spring forward", "2026-03-07", "2026-03-08", "America/New_York", 2,
			time.Date(2026, 3, 7, 5, 0, 0, 0, time.UTC), time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC),
		},
		{
			"ends today at the latest", "2026-09-22", "2027-01-01", "UTC", 2,
			time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 24, 0, 0, 0, 0, time.UTC),
		},
		{
			"midnight does not exist", "2025-09-07", "2025-09-07", "America/Santiago", 1,
			time.Date(2025, 9, 7, 4, 0, 0, 0, time.UTC), time.Date(2025, 9, 8, 3, 0, 0, 0, time.UTC),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			window, err := NewStatsRangeWindow(test.from, test.to, "", test.zone, windowNow)
			if err != nil {
				t.Fatal(err)
			}
			if window.Days != test.days || !window.Start.Equal(test.start) || !window.End.Equal(test.end) {
				t.Fatalf("window = %d days %s to %s", window.Days, window.Start, window.End)
			}
			if err := (StatsQuery{Window: window, Report: StatsReportDaily}).Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
		})
	}
}

func TestStatsRangeWindowRejectsBadRanges(t *testing.T) {
	t.Parallel()
	for _, test := range [][2]string{
		{"2026-09-02", "2026-09-01"},
		{"2026-13-01", "2026-13-02"},
		{"", "2026-09-01"},
		{"1990-01-01", "2026-09-01"},
		{"2026-10-01", "2026-10-02"},
	} {
		if _, err := NewStatsRangeWindow(test[0], test[1], "", "UTC", windowNow); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("range %v = %v, want ErrInvalidArgument", test, err)
		}
	}
}

func TestStatsAllTimeWindowStartsAtTheEarliestWatch(t *testing.T) {
	t.Parallel()
	window, err := NewStatsAllTimeWindow("", "UTC", windowNow)
	if err != nil {
		t.Fatal(err)
	}
	earliest := windowNow.Add(-36 * time.Hour)
	if got := window.StartingAt(&earliest); !got.Start.Equal(earliest) || got.Days != 2 {
		t.Fatalf("window = %+v", got)
	}
	if got := window.StartingAt(nil); got.Days != 1 || !got.Start.Equal(windowNow.Add(-24*time.Hour)) {
		t.Fatalf("empty window = %+v", got)
	}
	ancient := time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := window.StartingAt(&ancient); got.Days != MaxStatsRangeDays {
		t.Fatalf("bounded window = %+v", got)
	}
}

func TestStatsWindowBucketsStayReadable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		days   int
		bucket StatsBucket
		date   string
	}{
		{366, StatsBucketDay, "2026-09-23"},
		{367, StatsBucketWeek, "2026-09-21"},
		{1827, StatsBucketWeek, "2026-09-21"},
		{1828, StatsBucketMonth, "2026-09-01"},
	}
	for _, test := range tests {
		window := StatsWindow{Days: test.days, Location: time.UTC}
		if window.Bucket() != test.bucket || window.BucketDate(windowNow).Format(time.DateOnly) != test.date {
			t.Errorf("%d days = %s from %s", test.days, window.Bucket(), window.BucketDate(windowNow))
		}
	}
}

func TestStatsWindowSlotsFitTheZone(t *testing.T) {
	t.Parallel()
	for zone, want := range map[string]int64{
		"UTC": 3600, "America/New_York": 3600, "Asia/Kolkata": 1800, "Asia/Kathmandu": 900,
		// Lord Howe moves by half an hour, so only part of the year is offset.
		"Australia/Lord_Howe": 1800,
	} {
		window, err := NewStatsWindow(365, "", zone, windowNow)
		if err != nil {
			t.Fatal(err)
		}
		if got := window.SlotSeconds(); got != want {
			t.Errorf("%s slot = %d, want %d", zone, got, want)
		}
	}
}
