package db_test

import (
	"bytes"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/importer"
)

// bloomSite is one media server of an installation. Watches are matched by media
// server, so each fixture stands for an installation of its own.
type bloomSite struct {
	importFixture
	pool   *sql.DB
	driver config.Driver
}

func runBloomExportEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	site := func(t *testing.T) bloomSite {
		t.Helper()
		return bloomSite{importFixture: deletionFixture(t, pool, driver), pool: pool, driver: driver}
	}
	t.Run("an export adds nothing where it came from", func(t *testing.T) { testExportIntoItself(t, site(t)) })
	t.Run("an export moves every watch once", func(t *testing.T) {
		testExportMovesOnce(t, site(t), site(t), site(t))
	})
	t.Run("an export and its first source add a play once", func(t *testing.T) {
		long := importedRecord(strings.Repeat("a", core.MaxImportRecordIDBytes), "long-id", site(t).now.Add(-40*time.Hour))
		sources := append(firstSources(site(t)), firstSource{"a record ID that does not fit", core.ImportSourceStatisticsBackup, long})
		for _, source := range sources {
			t.Run(source.name, func(t *testing.T) { testExportWithFirstSource(t, site(t), site(t), site(t), source) })
		}
	})
	t.Run("an export of an earlier version is recognized by its start", func(t *testing.T) {
		for _, source := range firstSources(site(t))[:3] {
			t.Run(source.name, func(t *testing.T) { testEarlierExport(t, site(t), site(t), site(t), source) })
		}
	})
	t.Run("an old double stays, and moves as one play", func(t *testing.T) {
		testOldDouble(t, site(t), site(t), site(t))
	})
	t.Run("a moved played mark yields to a real watch", func(t *testing.T) { testMovedMarkYields(t, site(t), site(t)) })
	t.Run("plays that differ only in an invalid device ID stay", func(t *testing.T) { testInvalidDeviceIDsStay(t, site(t), site(t)) })
	t.Run("plays close together stay", func(t *testing.T) { testClosePlaysStay(t, site(t), site(t)) })
	t.Run("another server's record IDs do not hide a play", func(t *testing.T) { testForeignRecordIDs(t, site(t), site(t)) })
	t.Run("a deleted watch stays deleted", func(t *testing.T) { testDeletedStaysDeleted(t, site(t), site(t)) })
}

type firstSource struct {
	name   string
	source core.ImportSource
	record core.ImportedWatch
}

func firstSources(site bloomSite) []firstSource {
	copied := importedRecord("activity-77", "backup-copied", site.now.Add(-20*time.Hour))
	copied.OriginRecordID = "77"
	return []firstSource{
		{"Playback Reporting", core.ImportSourcePlaybackReporting, importedRecord("12", "reported", site.now.Add(-30*time.Hour))},
		{"statistics backup", core.ImportSourceStatisticsBackup, importedRecord("activity-1", "backup-native", site.now.Add(-25*time.Hour))},
		{"statistics backup of a plugin row", core.ImportSourceStatisticsBackup, copied},
		{"Jellyfin user data", core.ImportSourceJellyfinUserData, playedMark("played-mark", site.now.Add(-15*time.Hour))},
	}
}

// collect stores ended watches as the collector does.
func (s bloomSite) collect(t *testing.T, watches ...core.PlaybackWatch) {
	t.Helper()
	if err := newPlaybackTestStore(t, s.pool, s.driver).SaveWatches(t.Context(), playbackMutations(watches...)); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
}

// fill gives the site one watch from every source, also from an earlier export.
func (s bloomSite) fill(t *testing.T) {
	t.Helper()
	s.collect(t, finishedWatch(t, s.importFixture, "collected", s.now.Add(-10*time.Hour), s.now.Add(-9*time.Hour)))
	for _, source := range firstSources(s) {
		if !importOnce(t, s.importFixture, source.source, source.record) {
			t.Fatalf("%s was not stored", source.name)
		}
	}
	if !importOnce(t, s.importFixture, core.ImportSourceBloomExport, importedRecord(mustID(t), "moved", s.now.Add(-5*time.Hour))) {
		t.Fatal("the earlier export was not stored")
	}
}

func (s bloomSite) watches(t *testing.T) []core.PlaybackWatch {
	t.Helper()
	found, err := newPlaybackTestStore(t, s.pool, s.driver).ListWatches(t.Context(), core.PlaybackQuery{
		Mode: core.PlaybackQueryHistory, MediaServerID: s.serverID, PageSize: 50,
	})
	if err != nil {
		t.Fatalf("ListWatches: %v", err)
	}
	return found
}

// export returns the watches of the site after the trip through the file.
func (s bloomSite) export(t *testing.T) []core.ImportedWatch {
	t.Helper()
	watches := s.watches(t)
	records := make([]core.ImportedWatch, 0, len(watches))
	for _, watch := range watches {
		var line bytes.Buffer
		if err := importer.EncodeWatchJSONL(&line, watch); err != nil {
			t.Fatalf("EncodeWatchJSONL: %v", err)
		}
		record, err := importer.DecodeWatchJSONL(line.Bytes())
		if err != nil {
			t.Fatalf("DecodeWatchJSONL: %v", err)
		}
		records = append(records, record)
	}
	return records
}

// load imports one file and checks how many of its watches are new.
func (s bloomSite) load(t *testing.T, what string, records []core.ImportedWatch, want int64) {
	t.Helper()
	job := createClaimedImport(t, s.importFixture, core.ImportSourceBloomExport, "{}")
	batch := singleImportBatch(s.importFixture, job, core.ImportedWatch{})
	batch.Records = records
	result, err := s.store.CommitImportBatch(t.Context(), batch)
	finishImportFixture(t, s.importFixture, job)
	if err != nil || result.Imported != want || result.Duplicate != int64(len(records))-want {
		t.Errorf("%s: %+v, %v; want %d of %d added", what, result, err, want, len(records))
	}
}

// testInvalidDeviceIDsStay: earlier versions stored any device ID. The import leaves an
// invalid one out, and the two plays are then equal but for their own IDs.
func testInvalidDeviceIDsStay(t *testing.T, from, to bloomSite) {
	t.Helper()
	first := playbackStoreWatch(t, from.serverID, from.now)
	first.State, first.EndedAt = core.WatchStopped, new(first.LastSeenAt)
	second := first
	second.ID, first.DeviceID, second.DeviceID = mustID(t), "tv\t1", strings.Repeat("x", core.MaxPlaybackDeviceIDBytes+1)
	if err := newPlaybackTestStore(t, from.pool, from.driver).SaveWatches(t.Context(), playbackMutations(first, second)); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
	file := from.export(t)
	from.load(t, "into itself", file, 0)
	to.load(t, "into another site", file, 2)
	to.load(t, "once more", file, 0)
	if kept := len(to.watches(t)); kept != 2 {
		t.Errorf("%d watches, want both", kept)
	}
}

func testExportIntoItself(t *testing.T, site bloomSite) {
	t.Helper()
	site.fill(t)
	before, file := site.watches(t), site.export(t)
	if len(before) != 6 {
		t.Fatalf("the site has %d watches, want one from each of 6 sources", len(before))
	}
	site.load(t, "first run", file, 0)
	site.load(t, "second run", file, 0)
	after := site.watches(t)
	for index := range min(len(before), len(after)) {
		if before[index].ID != after[index].ID || before[index].ImportSource != after[index].ImportSource {
			t.Errorf("watch %q became %+v", before[index].ItemID, after[index])
		}
	}
	if len(after) != len(before) {
		t.Errorf("the site has %d watches, want %d", len(after), len(before))
	}
}

// The file goes from the first site to the second and from there to a third one.
func testExportMovesOnce(t *testing.T, first, second, third bloomSite) {
	t.Helper()
	first.fill(t)
	file := first.export(t)
	second.load(t, "empty site", file, 6)
	second.load(t, "empty site again", file, 0)
	back := second.export(t)
	first.load(t, "back to the first site", back, 0)
	third.load(t, "third site", back, 6)
	third.load(t, "third site, file of the first", file, 0)
	onward := third.export(t)
	first.load(t, "from the third site to the first", onward, 0)
	second.load(t, "from the third site to the second", onward, 0)
}

func testExportWithFirstSource(t *testing.T, origin, fileFirst, sourceFirst bloomSite, source firstSource) {
	t.Helper()
	importOnce(t, origin.importFixture, source.source, source.record)
	file := origin.export(t)
	fileFirst.load(t, "file into an empty site", file, 1)
	if importOnce(t, fileFirst.importFixture, source.source, source.record) {
		t.Error("the first source added the play again after the file")
	}
	importOnce(t, sourceFirst.importFixture, source.source, source.record)
	sourceFirst.load(t, "file after the first source", file, 0)
	sourceFirst.load(t, "file of the other site after the first source", fileFirst.export(t), 0)
}

// An earlier version stored no source record with an imported export.
func (s bloomSite) forgetOrigins(t *testing.T) {
	t.Helper()
	if _, err := s.pool.ExecContext(t.Context(), `UPDATE watches SET import_origin_record_id = NULL
        WHERE media_server_id = $1 AND import_source = 'bloom_export'`, s.serverID); err != nil {
		t.Fatalf("forget origins: %v", err)
	}
}

func testEarlierExport(t *testing.T, origin, moved, sourceFirst bloomSite, source firstSource) {
	t.Helper()
	importOnce(t, origin.importFixture, source.source, source.record)
	file := origin.export(t)
	moved.load(t, "file into an empty site", file, 1)
	moved.forgetOrigins(t)
	moved.load(t, "same file again", file, 0)
	if importOnce(t, moved.importFixture, source.source, source.record) {
		t.Error("the first source added the play again")
	}
	importOnce(t, sourceFirst.importFixture, source.source, source.record)
	sourceFirst.load(t, "file without a source record", moved.export(t), 0)
}

// An earlier version left the watch of the source and the one of the file side by side.
func testOldDouble(t *testing.T, doubled, earlier, empty bloomSite) {
	t.Helper()
	source := firstSources(doubled)[0]
	importOnce(t, doubled.importFixture, source.source, source.record)
	earlier.load(t, "file as an earlier version took it", doubled.export(t), 1)
	earlier.forgetOrigins(t)
	if _, err := doubled.pool.ExecContext(t.Context(), `UPDATE watches SET media_server_id = $1
        WHERE media_server_id = $2`, doubled.serverID, earlier.serverID); err != nil {
		t.Fatalf("make the double: %v", err)
	}
	file := doubled.export(t)
	doubled.load(t, "into itself", file, 0)
	if left := len(doubled.watches(t)); left != 2 {
		t.Errorf("%d watches are left, want both", left)
	}
	empty.load(t, "empty site", file, 1)
}

func testMovedMarkYields(t *testing.T, origin, target bloomSite) {
	t.Helper()
	started := origin.now.Add(-20 * time.Hour)
	for _, item := range []string{"imported-later", "collected-later"} {
		importOnce(t, origin.importFixture, core.ImportSourceJellyfinUserData, playedMark(item, started))
	}
	file := origin.export(t)
	target.load(t, "empty site", file, 2)
	importOnce(t, target.importFixture, core.ImportSourcePlaybackReporting, importedRecord("31", "imported-later", started.Add(time.Hour)))
	target.collect(t, finishedWatch(t, target.importFixture, "collected-later", started.Add(time.Hour), started.Add(2*time.Hour)))
	target.load(t, "file after the real watches", file, 0)
	for _, watch := range target.watches(t) {
		if watch.ImportSource == core.ImportSourceBloomExport {
			t.Errorf("the played mark of %q is counted beside the real watch", watch.ItemID)
		}
	}
}

func testClosePlaysStay(t *testing.T, origin, target bloomSite) {
	t.Helper()
	started := origin.now.Add(-8 * time.Hour)
	// One poll can see the same title on two devices, so both have one start time.
	television := finishedWatch(t, origin.importFixture, "twice", started, started.Add(time.Hour))
	phone := finishedWatch(t, origin.importFixture, "twice", started, started.Add(time.Hour))
	phone.DeviceID = "phone"
	later := finishedWatch(t, origin.importFixture, "twice", started.Add(time.Minute), started.Add(time.Hour))
	later.DeviceID = "tablet"
	origin.collect(t, television, phone, later)
	for _, source := range []core.ImportSource{core.ImportSourcePlaybackReporting, core.ImportSourceStatisticsBackup} {
		for _, id := range []string{"201", "202"} {
			importOnce(t, origin.importFixture, source, importedRecord(id, "twice-"+string(source), started))
		}
	}
	file := origin.export(t)
	if len(file) != 7 {
		t.Fatalf("the file has %d watches, want 7", len(file))
	}
	origin.load(t, "into itself", file, 0)
	target.load(t, "empty site", file, 7)
	target.load(t, "empty site again", file, 0)
}

func testForeignRecordIDs(t *testing.T, origin, target bloomSite) {
	t.Helper()
	importOnce(t, origin.importFixture, core.ImportSourcePlaybackReporting, importedRecord("1", "old-item", origin.now.Add(-90*time.Hour)))
	importOnce(t, target.importFixture, core.ImportSourcePlaybackReporting, importedRecord("1", "new-item", target.now.Add(-2*time.Hour)))
	target.load(t, "file with the same row number", origin.export(t), 1)
}

func testDeletedStaysDeleted(t *testing.T, origin, target bloomSite) {
	t.Helper()
	origin.fill(t)
	file := origin.export(t)
	target.load(t, "empty site", file, 6)
	back := target.export(t)
	for _, site := range []bloomSite{origin, target} {
		for _, watch := range site.watches(t) {
			deleteFixtureWatches(t, site.pool, site.driver, site.now, watch.ID)
		}
		site.load(t, "own file after the deletion", file, 0)
		site.load(t, "file of the other site after the deletion", back, 0)
		for _, source := range firstSources(site) {
			if importOnce(t, site.importFixture, source.source, source.record) {
				t.Errorf("%s brought a deleted watch back", source.name)
			}
		}
	}
}
