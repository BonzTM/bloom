package importer

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

func TestStatisticsBackupReaderMapsFixtureAndCountsEveryLine(t *testing.T) {
	payload, err := os.Open("testdata/statistics-backup.jsonl")
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer payload.Close()
	store := &workerStore{}
	staging, err := NewStaging(store, 10*time.Minute)
	if err != nil {
		t.Fatalf("NewStaging: %v", err)
	}
	id, err := staging.stage(t.Context(), payload, staticClock{time.Now()})
	if err != nil {
		t.Fatalf("stage fixture: %v", err)
	}
	cursor, err := encodeFileCursor(fileCursor{ID: id})
	if err != nil {
		t.Fatalf("encode cursor: %v", err)
	}
	reader := &statisticsBackupReader{staging: staging, storeTimeout: time.Second}
	records, _, skipped, err := reader.ReadImportBatch(t.Context(), core.ImportJob{Cursor: cursor})
	if err != nil {
		t.Fatalf("ReadImportBatch: %v", err)
	}
	if len(records) != 4 || skipped != 17 {
		t.Fatalf("fixture counters = records %d skipped %d, want 4/17", len(records), skipped)
	}
	assertStatisticsBackupMovie(t, records[0])
	assertStatisticsBackupEpisode(t, records[1])
	if records[2].MediaUserID != "missing-user" || records[2].Username != "not-used" ||
		records[2].ItemID != "missing-movie" || records[2].ItemName != "not-used" ||
		records[2].PlayMethod != core.PlayMethodUnknown {
		t.Fatalf("unknown identities = %+v", records[2])
	}
	if records[3].RecordID != "77" || records[3].OriginRecordID != "77" ||
		records[3].PlayMethod != core.PlayMethodTranscode {
		t.Fatalf("plugin provenance = %+v", records[3])
	}
}

func TestStatisticsBackupActivityKeepsNativeAndImportedRecordIDs(t *testing.T) {
	tests := []struct {
		name, id, origin string
		imported         bool
	}{
		{name: "imported", id: "77", origin: "77", imported: true},
		{name: "native", id: "native-activity"},
		{name: "native plugin prefix", id: "plugin:77"},
		{
			name: "imported at the origin bound", id: strings.Repeat("a", core.MaxImportOriginRecordIDBytes),
			origin: strings.Repeat("a", core.MaxImportOriginRecordIDBytes), imported: true,
		},
		{name: "imported over the origin bound", id: strings.Repeat("a", core.MaxImportOriginRecordIDBytes+1), imported: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			row := validStatisticsBackupActivityRow()
			row.ID, row.Imported = test.id, test.imported
			record, err := mapStatisticsBackupActivity(row, newStatisticsBackupLookups())
			if err != nil || record.RecordID != test.id || record.OriginRecordID != test.origin {
				t.Fatalf("mapStatisticsBackupActivity = %+v, %v", record, err)
			}
		})
	}
}

func TestValidateStatisticsBackupRejectsWrongFirstLine(t *testing.T) {
	store := &workerStore{}
	staging, err := NewStaging(store, 10*time.Minute)
	if err != nil {
		t.Fatalf("NewStaging: %v", err)
	}
	id, err := staging.stage(t.Context(), strings.NewReader(`{"id":"bloom-watch"}`+"\n"), staticClock{time.Now()})
	if err != nil {
		t.Fatalf("stage invalid backup: %v", err)
	}
	if err := validateStatisticsBackupUpload(t.Context(), staging, id, time.Second); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("validateStatisticsBackupUpload = %v, want invalid argument", err)
	}
}

func TestStatisticsBackupReaderEnforcesLineAndLookupBounds(t *testing.T) {
	line := bytes.Repeat([]byte{'x'}, maxJSONLLineBytes+1)
	oversizedReader := bufio.NewReaderSize(bytes.NewReader(line), maxJSONLLineBytes+1)
	if _, _, err := readStatisticsBackupLine(oversizedReader); err == nil {
		t.Fatal("oversized statistics backup line was accepted")
	}
	prefix, suffix := []byte(`{"type":"table","table":"`), []byte(`"}`)
	payload := append(bytes.Clone(prefix), bytes.Repeat([]byte{'x'}, maxJSONLLineBytes-len(prefix)-len(suffix))...)
	payload = append(payload, suffix...)
	boundary := append(bytes.Clone(payload), '\n')
	boundaryReader := bufio.NewReaderSize(bytes.NewReader(boundary), maxJSONLLineBytes+1)
	if got, _, err := readStatisticsBackupLine(boundaryReader); err != nil ||
		len(got) != len(boundary) {
		t.Fatalf("boundary statistics backup line = %d bytes, %v", len(got), err)
	}
	if _, err := decodeStatisticsBackupLine(payload); err != nil {
		t.Fatalf("decode boundary statistics backup payload: %v", err)
	}
	entryBound := statisticsBackupLookups{entries: maxStatisticsBackupLookupEntries}
	if err := entryBound.reserve("id"); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("entry bound = %v, want invalid argument", err)
	}
	byteBound := statisticsBackupLookups{bytes: maxStatisticsBackupLookupBytes}
	if err := byteBound.reserve("id"); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("byte bound = %v, want invalid argument", err)
	}
}

func TestStatisticsBackupLookupPassRequiresPlaybackActivityTable(t *testing.T) {
	input := `{"type":"table","table":"jf_libraries"}` + "\n"
	_, err := scanStatisticsBackupLookups(t.Context(), bufio.NewReader(strings.NewReader(input)), 2, nil)
	if !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("scanStatisticsBackupLookups = %v, want invalid argument", err)
	}
}

func TestStatisticsBackupLookupPassEnforcesIndependentRowLimit(t *testing.T) {
	input := `{"type":"table","table":"jf_playback_activity"}` + "\n" +
		`{"type":"row","table":"ignored","data":{}}` + "\n"
	_, err := scanStatisticsBackupLookups(t.Context(), bufio.NewReader(strings.NewReader(input)), 1, nil)
	if !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("scanStatisticsBackupLookups = %v, want invalid argument", err)
	}
}

func TestStatisticsBackupLookupPassRenewsLeaseAcrossOriginalExpiry(t *testing.T) {
	start := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	clock := testutil.NewFakeClock(start)
	store := &workerStore{}
	staging, err := NewStaging(store, 10*time.Minute)
	if err != nil {
		t.Fatalf("NewStaging: %v", err)
	}
	payload := statisticsBackupMultiChunkLookupFixture()
	id, err := staging.stage(t.Context(), strings.NewReader(payload), staticClock{start})
	if err != nil {
		t.Fatalf("stage fixture: %v", err)
	}
	store.readChunkHook = func(int64) { clock.Advance(10 * time.Second) }
	job := runningStatisticsBackupJob(start.Add(30 * time.Second))
	store.job = job
	reader := statisticsBackupReader{
		staging: staging, store: store, clock: clock,
		leaseDuration: 30 * time.Second, storeTimeout: time.Second,
	}
	if err := reader.open(t.Context(), job, fileCursor{ID: id}); err != nil {
		t.Fatalf("open: %v", err)
	}
	if !clock.Now().After(*job.LeaseExpiresAt) || store.renewed == 0 ||
		store.job.LeaseExpiresAt == nil || !store.job.LeaseExpiresAt.After(clock.Now()) {
		t.Fatalf("clock = %v, renewals = %d, lease = %v", clock.Now(), store.renewed, store.job.LeaseExpiresAt)
	}
}

func TestStatisticsBackupLookupDuplicates(t *testing.T) {
	tests := []struct {
		name        string
		identical   []byte
		conflicting []byte
		collect     func([]byte, *statisticsBackupLookups) error
	}{
		{"user", []byte(`{"Id":"id","Name":"name"}`), []byte(`{"Name":"name","Id":"id"}`), collectStatisticsBackupUser},
		{"item", []byte(`{"Id":"id","Name":"name","Type":"Movie"}`), []byte(`{"Id":"id","Name":"other","Type":"Movie"}`), collectStatisticsBackupItem},
		{"episode", []byte(`{"EpisodeId":"id","Name":"name"}`), []byte(`{"EpisodeId":"id","Name":"other"}`), collectStatisticsBackupEpisode},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lookups := newStatisticsBackupLookups()
			if err := test.collect(test.identical, &lookups); err != nil {
				t.Fatalf("collect first row: %v", err)
			}
			if err := test.collect(test.identical, &lookups); err != nil || lookups.entries != 1 {
				t.Fatalf("collect identical duplicate = %v, entries %d", err, lookups.entries)
			}
			if err := test.collect(test.conflicting, &lookups); !errors.Is(err, core.ErrInvalidArgument) {
				t.Fatalf("collect conflicting duplicate = %v, want invalid argument", err)
			}
		})
	}
}

func TestStatisticsBackupActivityValidatesAndUsesFallbackNames(t *testing.T) {
	row := validStatisticsBackupActivityRow()
	record, err := mapStatisticsBackupActivity(row, newStatisticsBackupLookups())
	if err != nil || record.Username != "activity user" || record.ItemName != "activity item" ||
		record.SeriesName != "activity series" {
		t.Fatalf("mapStatisticsBackupActivity = %+v, %v", record, err)
	}
	lookups := newStatisticsBackupLookups()
	lookups.users[row.UserID] = "lookup user"
	lookups.episodes[valueOrEmpty(row.EpisodeID)] = statisticsBackupEpisode{
		Name: "lookup item", SeriesID: "lookup-series-id", SeriesName: "lookup series",
	}
	record, err = mapStatisticsBackupActivity(row, lookups)
	if err != nil || record.SeriesID != "lookup-series-id" {
		t.Fatalf("mapStatisticsBackupActivity series id = %q, %v", record.SeriesID, err)
	}
	invalid := "bad\nname"
	for _, mutate := range []func(*statisticsBackupActivityRow){
		func(value *statisticsBackupActivityRow) { value.UserName = &invalid },
		func(value *statisticsBackupActivityRow) { value.NowPlayingItemName = &invalid },
		func(value *statisticsBackupActivityRow) { value.SeriesName = &invalid },
	} {
		candidate := row
		mutate(&candidate)
		if _, err := mapStatisticsBackupActivity(candidate, lookups); !errors.Is(err, core.ErrInvalidArgument) {
			t.Fatalf("mapStatisticsBackupActivity accepted invalid fallback: %v", err)
		}
	}
}

func TestStatisticsBackupActivityDropsOversizedEpisodeSeriesID(t *testing.T) {
	row := validStatisticsBackupActivityRow()
	lookups := newStatisticsBackupLookups()
	lookups.episodes[valueOrEmpty(row.EpisodeID)] = statisticsBackupEpisode{
		Name: "lookup item", SeriesID: strings.Repeat("s", core.MaxLibraryIDBytes+1),
	}
	record, err := mapStatisticsBackupActivity(row, lookups)
	if err != nil || record.SeriesID != "" || record.ItemID != valueOrEmpty(row.EpisodeID) {
		t.Fatalf("mapStatisticsBackupActivity = %+v, %v", record, err)
	}
}

func TestStatisticsBackupActivityFallsBackToRawIDs(t *testing.T) {
	row := validStatisticsBackupActivityRow()
	row.UserName, row.NowPlayingItemName, row.SeriesName = nil, nil, nil
	record, err := mapStatisticsBackupActivity(row, newStatisticsBackupLookups())
	if err != nil || record.Username != row.UserID || record.ItemName != valueOrEmpty(row.EpisodeID) ||
		record.SeriesName != "" {
		t.Fatalf("mapStatisticsBackupActivity = %+v, %v", record, err)
	}
}

func TestStatisticsBackupActivityDurationAndTimestampBounds(t *testing.T) {
	ended := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		duration  int64
		ended     time.Time
		wantStart time.Time
		wantError bool
	}{
		{"negative", -1, ended, time.Time{}, true},
		{
			"accepted boundary", core.MaxImportPlaybackSeconds, ended,
			ended.Add(-time.Duration(core.MaxImportPlaybackSeconds) * time.Second), false,
		},
		{"just over boundary", core.MaxImportPlaybackSeconds + 1, ended, time.Time{}, true},
		{"multi-year", 3 * 365 * 24 * 60 * 60, ended, time.Time{}, true},
		{"before supported range", 2, time.Date(1, 1, 1, 0, 0, 1, 0, time.UTC), time.Time{}, true},
		{"timezone offset", 90, time.Date(2026, 9, 27, 12, 1, 30, 0, time.FixedZone("EDT", -4*60*60)), time.Date(2026, 9, 27, 16, 0, 0, 0, time.UTC), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			row := validStatisticsBackupActivityRow()
			row.PlaybackDuration.Value = test.duration
			row.ActivityDateInserted = test.ended
			record, err := mapStatisticsBackupActivity(row, newStatisticsBackupLookups())
			if errors.Is(err, core.ErrInvalidArgument) != test.wantError {
				t.Fatalf("mapStatisticsBackupActivity error = %v, want error %t", err, test.wantError)
			}
			if !test.wantError && !record.StartedAt.Equal(test.wantStart) {
				t.Fatalf("started at = %v, want %v", record.StartedAt, test.wantStart)
			}
		})
	}
}

func TestStatisticsBackupActivityRejectsDurationBeyondResolvedRuntime(t *testing.T) {
	runtime := 30 * time.Minute
	lookups := newStatisticsBackupLookups()
	lookups.episodes["episode-id"] = statisticsBackupEpisode{Runtime: &runtime}
	row := validStatisticsBackupActivityRow()
	limit := 3*runtime + time.Hour
	row.PlaybackDuration.Value = int64(limit / time.Second)
	if _, err := mapStatisticsBackupActivity(row, lookups); err != nil {
		t.Fatalf("mapStatisticsBackupActivity rejected runtime-relative boundary: %v", err)
	}
	row.PlaybackDuration.Value = int64((limit + time.Second) / time.Second)
	if _, err := mapStatisticsBackupActivity(row, lookups); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("mapStatisticsBackupActivity accepted duration beyond runtime allowance: %v", err)
	}
}

func TestStatisticsBackupActivityIgnoresUnknownEnvelopeFields(t *testing.T) {
	line := []byte(`{"type":"row","table":"jf_playback_activity","future_envelope":true,"data":{"Id":"id","UserId":"user","EpisodeId":"episode","PlaybackDuration":90,"ActivityDateInserted":"2026-09-27T12:01:30Z"}}`)
	if record, ok := decodeStatisticsBackupActivity(line, newStatisticsBackupLookups()); !ok || record.RecordID != "id" {
		t.Fatalf("activity with additive envelope field = %+v, %t", record, ok)
	}
}

func TestStatisticsBackupActivityIgnoresUnknownRowFields(t *testing.T) {
	line := []byte(`{"type":"row","table":"jf_playback_activity","data":{"Id":"id","UserId":"user","EpisodeId":"episode","PlaybackDuration":90,"ActivityDateInserted":"2026-09-27T12:01:30Z","future_row":true}}`)
	if record, ok := decodeStatisticsBackupActivity(line, newStatisticsBackupLookups()); !ok || record.RecordID != "id" {
		t.Fatalf("activity with additive row field = %+v, %t", record, ok)
	}
}

func TestStatisticsBackupDecodeRejectsInvalidKnownFieldAndTrailingValue(t *testing.T) {
	invalidKnown := []byte(`{"type":"row","table":"jf_playback_activity","data":{"PlaybackDuration":{}}}`)
	if _, ok := decodeStatisticsBackupActivity(invalidKnown, newStatisticsBackupLookups()); ok {
		t.Fatal("activity with invalid known field was accepted")
	}
	trailing := []byte(`{"type":"table","table":"jf_playback_activity"} {}`)
	if _, err := decodeStatisticsBackupLine(trailing); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("decodeStatisticsBackupLine trailing value = %v, want invalid argument", err)
	}
}

func statisticsBackupMultiChunkLookupFixture() string {
	marker := `{"type":"table","table":"jf_playback_activity"}` + "\n"
	padding := strings.Repeat("x", 60<<10)
	row := `{"type":"row","table":"ignored","data":{"padding":"` + padding + `"}}` + "\n"
	return marker + strings.Repeat(row, 52)
}

func runningStatisticsBackupJob(expiresAt time.Time) core.ImportJob {
	return core.ImportJob{
		ID: "11111111-1111-4111-8111-111111111111", Source: core.ImportSourceStatisticsBackup,
		State: core.ImportRunning, LeaseToken: "lease-token",
		LeaseExpiresAt: &expiresAt,
	}
}

func validStatisticsBackupActivityRow() statisticsBackupActivityRow {
	username, itemName, seriesName := "activity user", "activity item", "activity series"
	episodeID := "episode-id"
	return statisticsBackupActivityRow{
		ID: "activity-id", UserID: "user-id", UserName: &username,
		NowPlayingItemName: &itemName, SeriesName: &seriesName, EpisodeID: &episodeID,
		PlaybackDuration:     statisticsBackupInt64{Value: 90, Valid: true},
		ActivityDateInserted: time.Date(2026, 9, 27, 12, 1, 30, 0, time.UTC),
	}
}

func assertStatisticsBackupMovie(t *testing.T, record core.ImportedWatch) {
	t.Helper()
	wantEnd := time.Date(2026, 9, 25, 12, 1, 30, 0, time.UTC)
	if record.RecordID != "activity-movie" || record.Username != "Alice" ||
		record.ItemID != "movie-1" || record.ItemName != "Fixture Movie" || record.ItemType != "Movie" ||
		record.Runtime == nil || *record.Runtime != 2*time.Hour || record.Duration != 90*time.Second ||
		record.EndedAt == nil || !record.EndedAt.Equal(wantEnd) ||
		!record.StartedAt.Equal(wantEnd.Add(-90*time.Second)) || record.PlayMethod != core.PlayMethodDirectPlay {
		t.Fatalf("movie = %+v", record)
	}
}

func assertStatisticsBackupEpisode(t *testing.T, record core.ImportedWatch) {
	t.Helper()
	if record.ItemID != "episode-1" || record.ItemName != "Fixture Episode" ||
		record.ItemType != "Episode" || record.SeriesID != "series-1" || record.SeriesName != "Fixture Series" ||
		record.SeasonNumber == nil || *record.SeasonNumber != 2 ||
		record.EpisodeNumber == nil || *record.EpisodeNumber != 3 ||
		record.Runtime == nil || *record.Runtime != 30*time.Minute ||
		record.PlayMethod != core.PlayMethodDirectStream {
		t.Fatalf("episode = %+v", record)
	}
}
