package core

import (
	"fmt"
	"math"
	"time"
)

const (
	// MaxStatsRangeDays bounds a chosen range and the all-time window to thirty years.
	MaxStatsRangeDays = 30*365 + 8
	// maxDailyBucketDays is the longest window charted by day, a leap year.
	maxDailyBucketDays = 366
	// maxWeeklyBucketDays is the longest window charted by week, five years.
	maxWeeklyBucketDays = 5*365 + 2
)

// StatsWindowKind says how a window was chosen.
type StatsWindowKind string

const (
	// StatsWindowRolling ends now and covers whole 24-hour days.
	StatsWindowRolling StatsWindowKind = ""
	// StatsWindowRange covers whole local calendar days chosen by the caller.
	StatsWindowRange StatsWindowKind = "range"
	// StatsWindowAllTime starts at the earliest recorded watch.
	StatsWindowAllTime StatsWindowKind = "all"
)

// StatsBucket is the length of one point in a series over time.
type StatsBucket string

const (
	// StatsBucketDay is one local calendar day.
	StatsBucketDay StatsBucket = "day"
	// StatsBucketWeek is one local calendar week starting on Monday.
	StatsBucketWeek StatsBucket = "week"
	// StatsBucketMonth is one local calendar month.
	StatsBucketMonth StatsBucket = "month"
)

// NewStatsRangeWindow covers the local calendar days from through to, both
// included. A range that reaches past today ends today.
func NewStatsRangeWindow(from, to, mediaServerID, zone string, now time.Time) (StatsWindow, error) {
	base, err := NewStatsWindow(MinStatsDays, mediaServerID, zone, now)
	if err != nil {
		return StatsWindow{}, err
	}
	first, firstErr := time.Parse(time.DateOnly, from)
	last, lastErr := time.Parse(time.DateOnly, to)
	if firstErr != nil || lastErr != nil {
		return StatsWindow{}, fmt.Errorf("statistics range: %w", ErrInvalidArgument)
	}
	year, month, day := base.End.In(base.Location).Date()
	if today := time.Date(year, month, day, 0, 0, 0, 0, time.UTC); last.After(today) {
		last = today
	}
	days := int(last.Sub(first)/(24*time.Hour)) + 1
	if last.Before(first) || days > MaxStatsRangeDays {
		return StatsWindow{}, fmt.Errorf("statistics range: %w", ErrInvalidArgument)
	}
	base.Kind, base.Days = StatsWindowRange, days
	base.Start = NormalizeTime(localDayStart(first, base.Location))
	base.End = NormalizeTime(localDayStart(last.AddDate(0, 0, 1), base.Location))
	return base, nil
}

// NewStatsAllTimeWindow ends now. Its start is a lower bound until the reader
// moves it to the earliest watch with StartingAt.
func NewStatsAllTimeWindow(mediaServerID, zone string, now time.Time) (StatsWindow, error) {
	window, err := NewStatsWindow(MinStatsDays, mediaServerID, zone, now)
	if err != nil {
		return StatsWindow{}, err
	}
	window.Kind, window.Days = StatsWindowAllTime, MaxStatsRangeDays
	window.Start = window.End.Add(-MaxStatsRangeDays * 24 * time.Hour)
	return window, nil
}

// StartingAt moves an all-time window to the earliest watch. A window without
// any watch covers the last day.
func (w StatsWindow) StartingAt(earliest *time.Time) StatsWindow {
	if w.Kind != StatsWindowAllTime {
		return w
	}
	start := w.End.Add(-24 * time.Hour)
	if earliest != nil && earliest.Before(start) {
		start = *earliest
	}
	if start.After(w.Start) {
		w.Start = NormalizeTime(start)
	}
	w.Days = int(math.Ceil(w.End.Sub(w.Start).Hours() / 24))
	return w
}

// WholeDays turns a rolling window into the local calendar days it ends with,
// today included. A count at the end of a day needs days that are complete.
func (w StatsWindow) WholeDays() StatsWindow {
	if w.Kind != StatsWindowRolling {
		return w
	}
	year, month, day := w.End.In(w.Location).Date()
	today := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	w.Kind = StatsWindowRange
	w.Start = NormalizeTime(localDayStart(today.AddDate(0, 0, 1-w.Days), w.Location))
	w.End = NormalizeTime(localDayStart(today.AddDate(0, 0, 1), w.Location))
	return w
}

// Bucket returns the shortest bucket that keeps a chart of the window readable.
func (w StatsWindow) Bucket() StatsBucket {
	switch {
	case w.Days <= maxDailyBucketDays:
		return StatsBucketDay
	case w.Days <= maxWeeklyBucketDays:
		return StatsBucketWeek
	default:
		return StatsBucketMonth
	}
}

// SlotSeconds returns the longest epoch slot that never spans two local hours
// in this window: an hour, or less where the zone is offset by part of one.
func (w StatsWindow) SlotSeconds() int64 {
	const hour, halfHour, quarterHour = 3600, 1800, 900
	slot := int64(hour)
	for at := w.Start; at.Before(w.End.AddDate(0, 1, 0)); at = at.AddDate(0, 1, 0) {
		_, offset := at.In(w.Location).Zone()
		switch {
		case offset%hour == 0:
		case offset%halfHour == 0:
			slot = min(slot, halfHour)
		default:
			return quarterHour
		}
	}
	return slot
}

// BucketDate returns the local date that names the bucket holding value.
func (w StatsWindow) BucketDate(value time.Time) time.Time {
	year, month, day := value.In(w.Location).Date()
	date := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	switch w.Bucket() {
	case StatsBucketWeek:
		sinceMonday := (int(date.Weekday()) + 6) % 7
		return date.AddDate(0, 0, -sinceMonday)
	case StatsBucketMonth:
		return date.AddDate(0, 0, 1-day)
	default:
		return date
	}
}

// NextBucketDate returns the date that names the following bucket.
func (w StatsWindow) NextBucketDate(date time.Time) time.Time {
	switch w.Bucket() {
	case StatsBucketWeek:
		return date.AddDate(0, 0, 7)
	case StatsBucketMonth:
		return date.AddDate(0, 1, 0)
	default:
		return date.AddDate(0, 0, 1)
	}
}

// BucketDates names every bucket the window touches, in order, so a chart shows
// the quiet ones too. Bucket keeps the count under 370.
func (w StatsWindow) BucketDates() []time.Time {
	dates := make([]time.Time, 0, 370)
	last := w.BucketDate(w.End.Add(-time.Nanosecond))
	for date := w.BucketDate(w.Start); !date.After(last); date = w.NextBucketDate(date) {
		dates = append(dates, date)
	}
	return dates
}

// endOfBucket is when the bucket before next closes. The window can end first.
func (w StatsWindow) endOfBucket(next time.Time) time.Time {
	if end := localDayStart(next, w.Location); end.Before(w.End) {
		return end
	}
	return w.End
}

// localDayStart is the first instant of a civil date. Where the clocks skip
// midnight, time.Date can answer with the evening before.
func localDayStart(date time.Time, location *time.Location) time.Time {
	year, month, day := date.Date()
	start := time.Date(year, month, day, 0, 0, 0, 0, location)
	if start.Day() != day {
		start = start.Add(time.Hour)
	}
	return start
}

func (w StatsWindow) valid() bool {
	return w.validSpan() && w.Location != nil && w.Zone != "" && w.Zone != "Local" &&
		len(w.Zone) <= MaxStatsZoneBytes && w.Location.String() == w.Zone &&
		(w.MediaServerID == "" || ValidID(w.MediaServerID))
}

func (w StatsWindow) validSpan() bool {
	if w.Start.IsZero() || w.End.IsZero() || !w.Start.Before(w.End) || w.Days < MinStatsDays {
		return false
	}
	switch w.Kind {
	case StatsWindowRolling:
		return w.Days <= MaxStatsDays && w.End.Sub(w.Start) == time.Duration(w.Days)*24*time.Hour
	case StatsWindowRange, StatsWindowAllTime:
		return w.Days <= MaxStatsRangeDays
	default:
		return false
	}
}
