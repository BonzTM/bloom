package db

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// statsShortInterval splits the playing intervals that overlap a window by how
// they are found. It drops none: an interval that began earlier and reached the
// window is longer than this, and the query reads those from an index of their
// own. That index starts at half a day, so its rounding cannot leave a gap.
const statsShortInterval = 24 * time.Hour

// statsConcurrencySlot is one slot in which streams started or ended. The
// first may stand for everything before the window and is dated long before it.
type statsConcurrencySlot struct {
	at   time.Time
	peak int64
	net  int64
}

func slotTime(slot, seconds int64) time.Time { return time.Unix(slot*seconds, 0).UTC() }

func (s *statsStore) readConcurrency(
	ctx context.Context, query core.StatsQuery, result *core.StatsResult,
) error {
	slots, err := s.streams.concurrencySlots(ctx, query)
	if err != nil {
		return err
	}
	result.Concurrency = concurrencyBuckets(query.Window, slots)
	result.UnmeasuredPlays, err = s.streams.unmeasuredPlays(ctx, query)
	return err
}

// concurrencyBuckets takes slots in time order. A stream that neither starts nor
// ends in a bucket still plays through it, so each bucket opens at the level the
// one before it closed with.
func concurrencyBuckets(window core.StatsWindow, slots []statsConcurrencySlot) []core.StatsConcurrencyBucket {
	dates := bucketDates(window)
	buckets := make([]core.StatsConcurrencyBucket, 0, len(dates))
	level := int64(0)
	for len(slots) > 0 && slots[0].at.Before(window.Start.Add(-time.Hour)) {
		level += slots[0].net
		slots = slots[1:]
	}
	for _, date := range dates {
		peak := level
		for len(slots) > 0 && window.BucketDate(slots[0].at).Format(time.DateOnly) <= date {
			peak = max(peak, slots[0].peak)
			level += slots[0].net
			slots = slots[1:]
		}
		buckets = append(buckets, core.StatsConcurrencyBucket{Date: date, Peak: peak})
	}
	return buckets
}

func dailyBuckets(window core.StatsWindow, rows []core.StatsBucketRow) []core.StatsDailyBucket {
	byDate := make(map[string]core.StatsDailyBucket)
	for _, row := range rows {
		date := window.BucketDate(row.StartedAt).Format(time.DateOnly)
		bucket := byDate[date]
		bucket.Plays += row.Plays
		bucket.WatchSeconds += row.WatchSeconds
		byDate[date] = bucket
	}
	dates := bucketDates(window)
	buckets := make([]core.StatsDailyBucket, 0, len(dates))
	for _, date := range dates {
		bucket := byDate[date]
		bucket.Date = date
		buckets = append(buckets, bucket)
	}
	return buckets
}

// bucketDates names every bucket the window touches, in order, so a chart shows
// the quiet ones too. StatsWindow.Bucket keeps the count under 370.
func bucketDates(window core.StatsWindow) []string {
	dates := make([]string, 0, 370)
	last := window.BucketDate(window.End.Add(-time.Nanosecond))
	for date := window.BucketDate(window.Start); !date.After(last); date = window.NextBucketDate(date) {
		dates = append(dates, date.Format(time.DateOnly))
	}
	return dates
}

func patternBuckets(location *time.Location, rows []core.StatsBucketRow) ([]core.StatsWeekdayBucket, []core.StatsHourBucket) {
	weekdays := make([]core.StatsWeekdayBucket, 7)
	hours := make([]core.StatsHourBucket, 24)
	for index := range weekdays {
		weekdays[index].Weekday = index
	}
	for index := range hours {
		hours[index].Hour = index
	}
	for _, row := range rows {
		local := row.StartedAt.In(location)
		weekday, hour := &weekdays[int(local.Weekday())], &hours[local.Hour()]
		weekday.Plays += row.Plays
		weekday.WatchSeconds += row.WatchSeconds
		hour.Plays += row.Plays
		hour.WatchSeconds += row.WatchSeconds
	}
	return weekdays, hours
}

// splitReasonGroups turns counts per stored list of reasons into counts per
// reason. A watch with two reasons counts once for each.
func splitReasonGroups(groups []core.StatsBreakdown) ([]core.StatsBreakdown, error) {
	totals := make(map[string]core.StatsBreakdown)
	for _, group := range groups {
		var reasons []string
		if err := json.Unmarshal([]byte(group.Name), &reasons); err != nil {
			return nil, statsStoreError("decode statistics transcode reasons", err)
		}
		slices.Sort(reasons)
		for _, reason := range slices.Compact(reasons) {
			total := totals[reason]
			total.Name = reason
			total.Plays += group.Plays
			total.WatchSeconds += group.WatchSeconds
			totals[reason] = total
		}
	}
	result := make([]core.StatsBreakdown, 0, len(totals))
	for _, total := range totals {
		result = append(result, total)
	}
	slices.SortFunc(result, func(left, right core.StatsBreakdown) int {
		return cmp.Or(cmp.Compare(right.Plays, left.Plays), cmp.Compare(left.Name, right.Name))
	})
	return result[:min(len(result), maxStatsReasons)], nil
}

// maxStatsReasons bounds the reasons of one report; a media server defines
// about thirty.
const maxStatsReasons = 64
