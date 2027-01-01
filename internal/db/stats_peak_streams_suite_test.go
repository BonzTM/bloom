package db_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// peakFixture is one media server with its own watches, so cases do not add up.
type peakFixture struct {
	serverID string
	reader   core.StatsReader
	store    core.PlaybackStore
	exclude  core.ExclusionStore
}

// interval is one stretch of uninterrupted play. An open one has no end yet.
type interval struct {
	from, to time.Time
	open     bool
}

func runPeakStreamsEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	for _, days := range []int{3, 30} {
		t.Run(fmt.Sprintf("AC-12 peak streams after a pause of %d days", days), func(t *testing.T) {
			testPeakStreamsAfterPause(t, newPeakFixture(t, pool, driver), days)
		})
	}
	t.Run("AC-12 peak streams at the edge of an overlap", func(t *testing.T) {
		testPeakStreamsOverlapEdge(t, newPeakFixture(t, pool, driver))
	})
	t.Run("AC-12 peak streams leave out excluded people", func(t *testing.T) {
		testPeakStreamsExclusion(t, newPeakFixture(t, pool, driver))
	})
	t.Run("peak streams count intervals longer than a day", func(t *testing.T) {
		testPeakStreamsLongIntervals(t, newPeakFixture(t, pool, driver))
	})
	t.Run("peak streams read no more than the window", func(t *testing.T) {
		testPeakStreamsUsesIndexes(t, pool, driver)
	})
}

func newPeakFixture(t *testing.T, pool *sql.DB, driver config.Driver) peakFixture {
	t.Helper()
	_, writer, err := db.NewMediaServerStores(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	server := mediaServerRecord(t, "Peak streams "+mustID(t), "https://peak.example.test", peakTime(1, "00:00:00"))
	if err = writer.CreateMediaServer(t.Context(), server); err != nil {
		t.Fatalf("CreateMediaServer: %v", err)
	}
	t.Cleanup(func() {
		if deleteErr := writer.DeleteMediaServer(context.Background(), server.ID); deleteErr != nil {
			t.Errorf("DeleteMediaServer: %v", deleteErr)
		}
	})
	reader, err := db.NewStatsReader(pool, driver)
	if err != nil {
		t.Fatalf("NewStatsReader: %v", err)
	}
	exclude, err := db.NewExclusionStore(pool, driver)
	if err != nil {
		t.Fatalf("NewExclusionStore: %v", err)
	}
	return peakFixture{
		serverID: server.ID, reader: reader, store: newPlaybackTestStore(t, pool, driver), exclude: exclude,
	}
}

// peakTime is a time on a day counted from 1 January 2026.
func peakTime(day int, clock string) time.Time {
	parsed, err := time.Parse("15:04:05.999999", clock)
	if err != nil {
		panic(err)
	}
	return parsed.AddDate(2026-parsed.Year(), 0, day-1)
}

// play stores one watch the way the collector does: it opens and closes each
// interval in turn, and the watch keeps its first start through every pause.
func (f peakFixture) play(t *testing.T, user string, intervals ...interval) {
	t.Helper()
	first, last := intervals[0], intervals[len(intervals)-1]
	watch := statsWatch(t, f.serverID, user, user, first.from, user+"-item", "Film", "Movie", "",
		"Web", "TV", core.PlayMethodDirectPlay, 60)
	for _, played := range intervals {
		watch.State, watch.EndedAt, watch.LastSeenAt = core.WatchPlaying, nil, played.from
		f.save(t, core.PlaybackMutation{
			Watch: watch, SegmentStart: &played.from, SegmentSource: core.WatchSourcePoll,
		})
		if played.open {
			watch.LastSeenAt = played.to
			f.save(t, core.PlaybackMutation{Watch: watch})
			return
		}
		watch.State, watch.LastSeenAt = core.WatchPaused, played.to
		f.save(t, core.PlaybackMutation{Watch: watch, SegmentEnd: &played.to})
	}
	watch.State, watch.EndedAt = core.WatchStopped, &last.to
	f.save(t, core.PlaybackMutation{Watch: watch})
}

func (f peakFixture) save(t *testing.T, mutation core.PlaybackMutation) {
	t.Helper()
	if err := f.store.SaveWatches(t.Context(), []core.PlaybackMutation{mutation}); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
}

// wantPeak reads the report for a single day, as the chart of that day does.
func (f peakFixture) wantPeak(t *testing.T, day int, want int64) {
	t.Helper()
	date := peakTime(day, "00:00:00").Format(time.DateOnly)
	window, err := core.NewStatsRangeWindow(date, date, f.serverID, "UTC", peakTime(300, "00:00:00"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.reader.ReadStats(t.Context(), core.StatsQuery{Window: window, Report: core.StatsReportConcurrency})
	if err != nil || len(result.Concurrency) != 1 || result.Concurrency[0].Peak != want {
		t.Errorf("peak on day %d = %+v, %v; want %d", day, result.Concurrency, err, want)
	}
}

func testPeakStreamsAfterPause(t *testing.T, fixture peakFixture, pausedDays int) {
	t.Helper()
	resumed, within := 10+pausedDays, 10+pausedDays-1
	fixture.play(t, "paused",
		interval{from: peakTime(10, "20:00:00"), to: peakTime(10, "21:00:00")},
		interval{from: peakTime(resumed, "20:00:00"), to: peakTime(resumed, "21:00:00")})
	fixture.play(t, "together", interval{from: peakTime(resumed, "20:30:00"), to: peakTime(resumed, "21:30:00")})
	fixture.play(t, "alone", interval{from: peakTime(within, "20:00:00"), to: peakTime(within, "21:00:00")})
	fixture.wantPeak(t, 10, 1)
	fixture.wantPeak(t, within, 1)
	fixture.wantPeak(t, resumed, 2)
	fixture.wantPeak(t, resumed+1, 0)
}

func testPeakStreamsOverlapEdge(t *testing.T, fixture peakFixture) {
	t.Helper()
	// On day 10 the second starts at the exact moment when the first ends.
	fixture.play(t, "first", interval{from: peakTime(10, "20:00:00"), to: peakTime(10, "21:00:00")})
	fixture.play(t, "second", interval{from: peakTime(10, "21:00:00"), to: peakTime(10, "22:00:00")})
	fixture.wantPeak(t, 10, 1)
	// On day 20 they share 0.8 seconds, inside one second of the clock.
	fixture.play(t, "third", interval{from: peakTime(20, "20:00:00"), to: peakTime(20, "21:00:00.9")})
	fixture.play(t, "fourth", interval{from: peakTime(20, "21:00:00.1"), to: peakTime(20, "22:00:00")})
	fixture.wantPeak(t, 20, 2)
	// From day 30 to 31 they share 0.8 seconds, half of it on each side of midnight.
	fixture.play(t, "fifth", interval{from: peakTime(30, "23:00:00"), to: peakTime(31, "00:00:00.4")})
	fixture.play(t, "sixth", interval{from: peakTime(30, "23:59:59.6"), to: peakTime(31, "01:00:00")})
	fixture.wantPeak(t, 30, 2)
	fixture.wantPeak(t, 31, 2)
}

func testPeakStreamsExclusion(t *testing.T, fixture peakFixture) {
	t.Helper()
	pause := []interval{
		{from: peakTime(10, "20:00:00"), to: peakTime(10, "21:00:00")},
		{from: peakTime(40, "20:00:00"), to: peakTime(40, "21:00:00")},
	}
	fixture.play(t, "left-out", pause...)
	fixture.play(t, "counted", pause...)
	fixture.wantPeak(t, 40, 2)
	err := fixture.exclude.ReplaceExclusions(t.Context(), core.MediaServerExclusions{
		MediaServerID: fixture.serverID, MediaUserIDs: []string{"left-out"},
	})
	if err != nil {
		t.Fatalf("ReplaceExclusions: %v", err)
	}
	fixture.wantPeak(t, 40, 1)
}

// testPeakStreamsLongIntervals plays without any pause across whole days, once
// with an end and once while the stream is still on. Day 12 has no start or end.
func testPeakStreamsLongIntervals(t *testing.T, fixture peakFixture) {
	t.Helper()
	fixture.play(t, "marathon", interval{from: peakTime(10, "20:00:00"), to: peakTime(14, "21:00:00")})
	fixture.play(t, "still-on", interval{from: peakTime(10, "22:00:00"), to: peakTime(16, "21:00:00"), open: true})
	for day, want := range map[int]int64{9: 0, 10: 2, 12: 2, 14: 2, 15: 1, 16: 1, 17: 0} {
		fixture.wantPeak(t, day, want)
	}
}

// testPeakStreamsUsesIndexes keeps the report quick on a large history, where a
// query that reads every watch or interval takes seconds.
func testPeakStreamsUsesIndexes(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	engine, prefix := "sqlite", "EXPLAIN QUERY PLAN "
	indexes := []string{"watch_segments_started_idx", "watch_segments_open_idx", "watch_segments_long_idx"}
	if driver == config.DriverPostgres {
		// On a table this small PostgreSQL finds long intervals by their start too.
		engine, prefix, indexes = "postgres", "EXPLAIN ", indexes[:2]
	}
	source, err := os.ReadFile("queries/stats_" + engine + ".sql")
	if err != nil {
		t.Fatalf("read query: %v", err)
	}
	_, query, found := strings.Cut(string(source), "-- name: StatsConcurrencySlots :many\n")
	if !found {
		t.Fatal("the peak streams query has another name")
	}
	query, _, _ = strings.Cut(query, ";\n")
	query = strings.NewReplacer(
		"sqlc.arg(short_start)", "'2026-01-09T00:00:00.000000Z'", "sqlc.arg(window_start)", "'2026-01-10T00:00:00.000000Z'",
		"sqlc.arg(window_end)", "'2026-01-11T00:00:00.000000Z'", "sqlc.arg(slot_seconds)", "3600", "sqlc.arg(row_limit)", "100",
		"sqlc.arg(media_server_filter)", "''", "sqlc.arg(library_filter)", "''",
		"sqlc.arg(user_server_filter)", "''", "sqlc.arg(media_user_filter)", "''",
	).Replace(query)
	plan := explainPlan(t, pool, driver, prefix+query)
	for _, index := range indexes {
		if !strings.Contains(plan, index) {
			t.Errorf("plan does not use %s:\n%s", index, plan)
		}
	}
}
