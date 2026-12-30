package db_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// assertStatsSeries covers the reports over time: long windows, watch time per
// slot, transcode reasons, and simultaneous streams.
func assertStatsSeries(
	t *testing.T, pool *sql.DB, driver config.Driver, reader core.StatsReader, end time.Time,
) {
	t.Helper()
	serverID := seedSeriesFixture(t, pool, driver, end)
	assertStatsConcurrency(t, reader, serverID, end)
	assertStatsReasons(t, reader, serverID, end)
	assertStatsAllTime(t, reader, serverID, end)
	assertStatsHalfHourZone(t, reader, serverID, end)
}

func seedSeriesFixture(t *testing.T, pool *sql.DB, driver config.Driver, end time.Time) string {
	t.Helper()
	_, writer, err := db.NewMediaServerStores(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	server := mediaServerRecord(t, "Stats series "+mustID(t), "https://stats-series.example.test", end)
	if err = writer.CreateMediaServer(t.Context(), server); err != nil {
		t.Fatalf("CreateMediaServer: %v", err)
	}
	t.Cleanup(func() {
		if deleteErr := writer.DeleteMediaServer(context.Background(), server.ID); deleteErr != nil {
			t.Errorf("DeleteMediaServer: %v", deleteErr)
		}
	})
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 9, day, hour, minute, 0, 0, time.UTC) }
	imported := statsWatch(t, server.ID, "series-user", "series", end.AddDate(-2, 0, 0),
		"imported", "Imported", "Movie", "", "Web", "TV", core.PlayMethodDirectPlay, 60)
	mutations := []core.PlaybackMutation{
		// Two overlap late on the 22nd; the second crosses midnight and meets a third.
		seriesPlay(t, server.ID, "one", at(22, 22, 0), at(22, 23, 30), "A", "B"),
		seriesPlay(t, server.ID, "two", at(22, 23, 0), at(23, 0, 45), "B"),
		seriesPlay(t, server.ID, "three", at(23, 0, 30), at(23, 1, 0)),
		// One starts exactly when another ends: they never play together.
		seriesPlay(t, server.ID, "four", at(23, 1, 0), at(23, 2, 0)),
		{Watch: imported},
	}
	store := newPlaybackTestStore(t, pool, driver)
	if err = store.SaveWatches(t.Context(), mutations); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
	for index := range mutations {
		mutations[index].SegmentStart, mutations[index].SegmentSource = nil, ""
		mutations[index].SegmentEnd = mutations[index].Watch.EndedAt
	}
	// The imported watch never had an interval to close.
	if err = store.SaveWatches(t.Context(), mutations[:len(mutations)-1]); err != nil {
		t.Fatalf("close intervals: %v", err)
	}
	return server.ID
}

func seriesPlay(t *testing.T, serverID, item string, from, to time.Time, reasons ...string) core.PlaybackMutation {
	t.Helper()
	watch := statsWatch(t, serverID, "series-user", "series", from, item, item, "Movie", "",
		"Web", "TV", core.PlayMethodTranscode, int(to.Sub(from).Seconds()))
	watch.State, watch.EndedAt, watch.LastSeenAt = core.WatchStopped, &to, to
	watch.Stream = &core.StreamDetails{TranscodeReasons: reasons}
	return core.PlaybackMutation{
		Watch: watch, SegmentStart: &from, SegmentSource: core.WatchSourcePoll,
	}
}

// seriesRange ends on the last day the fixture has plays.
func seriesRange(t *testing.T, serverID, from, zone string, end time.Time) core.StatsWindow {
	t.Helper()
	window, err := core.NewStatsRangeWindow(from, "2026-09-23", serverID, zone, end)
	if err != nil {
		t.Fatal(err)
	}
	return window
}

func assertStatsConcurrency(t *testing.T, reader core.StatsReader, serverID string, end time.Time) {
	t.Helper()
	result, err := reader.ReadStats(t.Context(), core.StatsQuery{
		Window: seriesRange(t, serverID, "2026-09-21", "UTC", end), Report: core.StatsReportConcurrency,
	})
	want := []core.StatsConcurrencyBucket{{Date: "2026-09-21"}, {Date: "2026-09-22", Peak: 2}, {Date: "2026-09-23", Peak: 2}}
	if err != nil || !slices.Equal(result.Concurrency, want) || result.UnmeasuredPlays != 0 {
		t.Fatalf("concurrency = %+v with %d unmeasured, %v", result.Concurrency, result.UnmeasuredPlays, err)
	}
	// The stream that began the evening before still counts on the next day.
	result, err = reader.ReadStats(t.Context(), core.StatsQuery{
		Window: seriesRange(t, serverID, "2026-09-23", "UTC", end), Report: core.StatsReportConcurrency,
	})
	if err != nil || len(result.Concurrency) != 1 || result.Concurrency[0].Peak != 2 {
		t.Fatalf("concurrency across midnight = %+v, %v", result.Concurrency, err)
	}
	// Two hours west of UTC the last stream ends exactly at midnight, so the 23rd
	// has none, whether it opens the window or follows another day.
	for from, want := range map[string][]core.StatsConcurrencyBucket{
		"2026-09-22": {{Date: "2026-09-22", Peak: 2}, {Date: "2026-09-23"}},
		"2026-09-23": {{Date: "2026-09-23"}},
	} {
		result, err = reader.ReadStats(t.Context(), core.StatsQuery{
			Window: seriesRange(t, serverID, from, "Etc/GMT+2", end), Report: core.StatsReportConcurrency,
		})
		if err != nil || !slices.Equal(result.Concurrency, want) {
			t.Fatalf("concurrency from %s after a stream ended at midnight = %+v, %v; want %+v", from, result.Concurrency, err, want)
		}
	}
	// Fifteen minutes into the 23rd nothing has started or ended yet that day,
	// but the stream from the evening before is still playing.
	window, err := core.NewStatsWindow(1, serverID, "UTC", time.Date(2026, 9, 23, 0, 15, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	result, err = reader.ReadStats(t.Context(), core.StatsQuery{Window: window, Report: core.StatsReportConcurrency})
	want = []core.StatsConcurrencyBucket{{Date: "2026-09-22", Peak: 2}, {Date: "2026-09-23", Peak: 1}}
	if err != nil || !slices.Equal(result.Concurrency, want) {
		t.Fatalf("concurrency of a stream that is still playing = %+v, %v; want %+v", result.Concurrency, err, want)
	}
}

func assertStatsReasons(t *testing.T, reader core.StatsReader, serverID string, end time.Time) {
	t.Helper()
	result, err := reader.ReadStats(t.Context(), core.StatsQuery{
		Window: seriesRange(t, serverID, "2026-09-22", "UTC", end), Report: core.StatsReportOverview,
	})
	want := []core.StatsBreakdown{{Name: "B", Plays: 2, WatchSeconds: 11700}, {Name: "A", Plays: 1, WatchSeconds: 5400}}
	if err != nil || !slices.Equal(result.TranscodeReasons, want) {
		t.Fatalf("transcode reasons = %+v, %v", result.TranscodeReasons, err)
	}
}

func assertStatsAllTime(t *testing.T, reader core.StatsReader, serverID string, end time.Time) {
	t.Helper()
	window, err := core.NewStatsAllTimeWindow(serverID, "UTC", end)
	if err != nil {
		t.Fatal(err)
	}
	daily, err := reader.ReadStats(t.Context(), core.StatsQuery{Window: window, Report: core.StatsReportDaily})
	if err != nil || daily.Window.Bucket() != core.StatsBucketWeek || !daily.Window.Start.Equal(end.AddDate(-2, 0, 0)) {
		t.Fatalf("all-time window = %+v, %v", daily.Window, err)
	}
	first, last := daily.Daily[0], daily.Daily[len(daily.Daily)-1]
	if first.Plays != 1 || last.Date != "2026-09-21" || last.Plays != 4 || last.WatchSeconds != 5400+6300+1800+3600 {
		t.Fatalf("all-time weeks = %+v to %+v", first, last)
	}
	peaks, err := reader.ReadStats(t.Context(), core.StatsQuery{Window: window, Report: core.StatsReportConcurrency})
	if err != nil || peaks.UnmeasuredPlays != 1 || len(peaks.Concurrency) != len(daily.Daily) {
		t.Fatalf("all-time concurrency = %d buckets, %d unmeasured, %v", len(peaks.Concurrency), peaks.UnmeasuredPlays, err)
	}
	user, err := reader.ReadStats(t.Context(), core.StatsQuery{
		Window: window, Report: core.StatsReportUser, UserServerID: serverID, MediaUserID: "nobody",
	})
	if err != nil || user.Window.Days != 1 || user.Totals.Plays != 0 {
		t.Fatalf("all time without watches = %+v, %v", user.Window, err)
	}
}

func assertStatsHalfHourZone(t *testing.T, reader core.StatsReader, serverID string, end time.Time) {
	t.Helper()
	result, err := reader.ReadStats(t.Context(), core.StatsQuery{
		Window: seriesRange(t, serverID, "2026-09-23", "Asia/Kolkata", end), Report: core.StatsReportPatterns,
	})
	// 22:00, 23:00, 00:30 and 01:00 UTC are 03:30, 04:30, 06:00 and 06:30.
	if err != nil || result.Hours[3].Plays != 1 || result.Hours[4].Plays != 1 || result.Hours[6].Plays != 2 ||
		result.Hours[6].WatchSeconds != 1800+3600 || result.Weekdays[3].WatchSeconds != 5400+6300+1800+3600 {
		t.Fatalf("half-hour zone hours = %+v, weekdays %+v, %v", result.Hours, result.Weekdays, err)
	}
}
