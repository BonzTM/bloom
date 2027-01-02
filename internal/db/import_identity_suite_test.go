package db_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// runImportIdentityEngineTests: two records that are not certainly the same play both
// stay. A double count can be seen and corrected, a lost play cannot.
func runImportIdentityEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	site := func(t *testing.T) bloomSite {
		t.Helper()
		return bloomSite{importFixture: deletionFixture(t, pool, driver), pool: pool, driver: driver}
	}
	t.Run("identity: a backup ID that looks like a played mark", func(t *testing.T) { testForgedMark(t, site(t), site(t)) })
	t.Run("identity: a copied backup ID that looks like a native one", func(t *testing.T) { testForgedBackupID(t, site(t), site(t)) })
	t.Run("identity: long backup IDs on two devices", func(t *testing.T) { testLongBackupIDs(t, site(t), site(t)) })
	t.Run("identity: an origin of an earlier version that looks like a new one", func(t *testing.T) {
		testForgedStoredOrigin(t, site(t))
	})
	t.Run("identity: a plugin that starts counting again", func(t *testing.T) { testReusedRowNumber(t, site(t), site(t)) })
	t.Run("identity: a deleted play stays deleted after a transfer", func(t *testing.T) {
		testTransferAfterDeletion(t, site(t), site(t))
	})
	t.Run("identity: both forms of an item ID", func(t *testing.T) {
		for _, source := range firstSources(site(t)) {
			t.Run(source.name, func(t *testing.T) { testItemIDForms(t, site(t), site(t), source) })
		}
	})
	t.Run("identity: a backup and a plugin row with one number", func(t *testing.T) {
		for _, play := range numberedPlays() {
			t.Run(play.name, func(t *testing.T) { testNumberedPlay(t, site(t), site(t), site(t), play) })
		}
	})
	t.Run("identity: each spelling of an item and a person", func(t *testing.T) { testSpellings(t, site) })
	t.Run("identity: a play that Bloom recorded, in another spelling", func(t *testing.T) { testRecordedSpelling(t, site(t)) })
	t.Run("identity: an import replaces a mark of another spelling in the catalog too", func(t *testing.T) {
		testReplacedMarkTotals(t, site(t), func(site bloomSite, itemID string, started time.Time) {
			importOnce(t, site.importFixture, core.ImportSourcePlaybackReporting, importedRecord("3", itemID, started))
		})
	})
	t.Run("identity: a recorded play replaces a mark of another spelling in the catalog too", func(t *testing.T) {
		testReplacedMarkTotals(t, site(t), func(site bloomSite, itemID string, started time.Time) {
			site.collect(t, finishedWatch(t, site.importFixture, itemID, started, started.Add(time.Hour)))
		})
	})
	t.Run("identity: a played mark of the longest item ID", func(t *testing.T) { testLongItemMark(t, site(t), site(t)) })
	t.Run("identity: a batch beside 80,000 watches of one person", func(t *testing.T) { testLargeHistory(t, site(t), site(t)) })
}

func playedMark(itemID string, started time.Time) core.ImportedWatch {
	mark := userDataRecord("media-user", itemID, started)
	// Jellyfin tells no playing time, and the catalog has no name for the library.
	mark.Duration, mark.LibraryID = 0, "library-1"
	return mark
}

func backupCopy(id, itemID string, started time.Time) core.ImportedWatch {
	record := importedRecord(id, itemID, started)
	record.OriginRecordID = id // A backup marks the rows that it took from the plugin.
	return record
}

func (s bloomSite) wantWatches(t *testing.T, want int) {
	t.Helper()
	if found := s.watches(t); len(found) != want {
		t.Errorf("the site has %d watches, want %d: %+v", len(found), want, found)
	}
}

func testForgedMark(t *testing.T, origin, target bloomSite) {
	t.Helper()
	started := origin.now.Add(-48 * time.Hour)
	for _, id := range []string{"jellyfin_userdata:movie", "bloom:1:m:=movie", "bloom:1:m:movie"} {
		importOnce(t, origin.importFixture, core.ImportSourceStatisticsBackup, backupCopy(id, "movie", started))
		started = started.Add(time.Hour)
	}
	target.load(t, "empty site", origin.export(t), 3)
	importOnce(t, target.importFixture, core.ImportSourcePlaybackReporting, importedRecord("5", "movie", started.Add(9*time.Hour)))
	target.wantWatches(t, 4)
}

func testForgedBackupID(t *testing.T, direct, target bloomSite) {
	t.Helper()
	for index, id := range []string{"jellystat:42", "bloom:1:s:=42", "42"} {
		record := backupCopy(id, "movie", direct.now.Add(time.Duration(-48*(index+1))*time.Hour))
		if id == "42" {
			record.OriginRecordID = ""
		}
		if !importOnce(t, direct.importFixture, core.ImportSourceStatisticsBackup, record) {
			t.Errorf("the play %q was not stored", id)
		}
	}
	target.load(t, "empty site", direct.export(t), 3)
}

func testLongBackupIDs(t *testing.T, origin, target bloomSite) {
	t.Helper()
	started := origin.now.Add(-48 * time.Hour)
	for _, length := range []int{119, 128, core.MaxImportRecordIDBytes} {
		for _, device := range []string{"phone", "television"} {
			record := importedRecord(strings.Repeat("x", length-len(device))+device, "movie", started)
			record.DeviceID, record.DeviceName = device, device
			importOnce(t, origin.importFixture, core.ImportSourceStatisticsBackup, record)
		}
	}
	file := origin.export(t)
	target.load(t, "empty site", file, 6)
	target.load(t, "empty site again", file, 0)
}

func testForgedStoredOrigin(t *testing.T, site bloomSite) {
	t.Helper()
	started := site.now.Add(-48 * time.Hour)
	importOnce(t, site.importFixture, core.ImportSourceBloomExport, importedRecord(mustID(t), "movie", started))
	for index, origin := range []string{"bloom:1:m:=movie", "bloom:1:s:=42", "bloom:1:p:=42", "jellystat:42"} {
		if _, err := site.pool.ExecContext(t.Context(), `UPDATE watches SET import_origin_record_id = $1
            WHERE media_server_id = $2 AND import_source = 'bloom_export'`, origin, site.serverID); err != nil {
			t.Fatalf("store the origin of an earlier version: %v", err)
		}
		later := started.Add(time.Duration(index+1) * time.Hour)
		for _, source := range []core.ImportSource{core.ImportSourcePlaybackReporting, core.ImportSourceStatisticsBackup} {
			id := "42"
			if index > 0 {
				id = fmt.Sprintf("other-%d", index)
			}
			if !importOnce(t, site.importFixture, source, importedRecord(id, "movie", later)) {
				t.Errorf("%s beside %q was not stored", source, origin)
			}
		}
	}
	site.wantWatches(t, 9)
}

// A new installation of the plugin numbers its rows from 1 again.
func testReusedRowNumber(t *testing.T, origin, target bloomSite) {
	t.Helper()
	importOnce(t, origin.importFixture, core.ImportSourcePlaybackReporting, importedRecord("1", "movie", origin.now.Add(-90*time.Hour)))
	again := importedRecord("1", "movie", origin.now.Add(-40*time.Hour))
	importOnce(t, target.importFixture, core.ImportSourcePlaybackReporting, again)
	file := origin.export(t)
	target.load(t, "file after the new plugin", file, 1)
	target.load(t, "same file again", file, 0)
	// A backup names row 1 of the old plugin, and the new plugin has another row 1.
	importOnce(t, origin.importFixture, core.ImportSourceStatisticsBackup, backupCopy("2", "movie", origin.now.Add(-70*time.Hour)))
	importOnce(t, target.importFixture, core.ImportSourcePlaybackReporting, importedRecord("2", "movie", origin.now.Add(-30*time.Hour)))
	target.load(t, "file with the backup of the old plugin", origin.export(t), 1)
}

func (s bloomSite) deleteAll(t *testing.T) {
	t.Helper()
	for _, watch := range s.watches(t) {
		deleteFixtureWatches(t, s.pool, s.driver, s.now, watch.ID)
	}
}

func testTransferAfterDeletion(t *testing.T, origin, target bloomSite) {
	t.Helper()
	started := origin.now.Add(-48 * time.Hour)
	importOnce(t, target.importFixture, core.ImportSourcePlaybackReporting, importedRecord("77", "marked", started))
	importOnce(t, target.importFixture, core.ImportSourcePlaybackReporting, importedRecord("78", "copied", started))
	target.deleteAll(t)

	importOnce(t, origin.importFixture, core.ImportSourceJellyfinUserData, playedMark("marked", started.Add(time.Hour)))
	copied := backupCopy("78", "copied", started.Add(6*time.Hour))
	importOnce(t, origin.importFixture, core.ImportSourceStatisticsBackup, copied)
	other := importedRecord("79", "copied", started.Add(12*time.Hour))
	importOnce(t, origin.importFixture, core.ImportSourceStatisticsBackup, other)
	target.load(t, "only the play that was not deleted", origin.export(t), 1)
	// The other way round: the watch of the file is deleted, then its source comes.
	target.deleteAll(t)
	if importOnce(t, target.importFixture, core.ImportSourceStatisticsBackup, copied) {
		t.Error("the backup copy of a deleted plugin row came back")
	}
}

func testItemIDForms(t *testing.T, origin, target bloomSite, source firstSource) {
	t.Helper()
	const hyphenated = "0123abcd-4567-89ab-cdef-0123456789ab"
	compact := strings.ReplaceAll(hyphenated, "-", "")
	first, second := source.record, source.record
	first.ItemID, second.ItemID = hyphenated, compact
	importOnce(t, origin.importFixture, source.source, first)
	importOnce(t, target.importFixture, source.source, second)
	file := origin.export(t)
	target.load(t, "file with the other form", file, 0)
	target.deleteAll(t)
	target.load(t, "file with the other form after the deletion", file, 0)
}

type numberedPlay struct {
	name string
	edit func(*core.ImportedWatch) // from the plugin row to the backup row
	same bool
}

func numberedPlays() []numberedPlay {
	return []numberedPlay{
		{"exact copy", func(*core.ImportedWatch) {}, true},
		{"stored with its end", func(r *core.ImportedWatch) { r.StartedAt = r.StartedAt.Add(-r.Duration) }, true},
		{"another time zone", func(r *core.ImportedWatch) { r.StartedAt = r.StartedAt.Add(-14 * time.Hour) }, true},
		{"duration one interval of the plugin apart", func(r *core.ImportedWatch) { r.Duration += 20 * time.Second }, true},
		{"names in another case", func(r *core.ImportedWatch) { r.DeviceName, r.Client = "DEVICE ", "Client" }, true},
		{"no device, client, or duration", func(r *core.ImportedWatch) { r.DeviceName, r.Client, r.Duration = "", "", 0 }, true},
		{"another device", func(r *core.ImportedWatch) { r.DeviceName = "television" }, false},
		{"another client", func(r *core.ImportedWatch) { r.Client = "another client" }, false},
		{"another duration", func(r *core.ImportedWatch) { r.Duration += 21 * time.Second }, false},
		{"two days later", func(r *core.ImportedWatch) { r.StartedAt = r.StartedAt.Add(48 * time.Hour) }, false},
	}
}

// A backup names the plugin row that it copied. A plugin that was installed again uses
// the number for another play.
func testNumberedPlay(t *testing.T, backupSite, pluginSite, pluginFirst bloomSite, play numberedPlay) {
	t.Helper()
	plugin := importedRecord("1", "movie", backupSite.now.Add(-90*time.Hour))
	plugin.Duration = 90 * time.Minute
	backup := plugin
	play.edit(&backup)
	backup.OriginRecordID = backup.RecordID
	importOnce(t, backupSite.importFixture, core.ImportSourceStatisticsBackup, backup)
	importOnce(t, pluginSite.importFixture, core.ImportSourcePlaybackReporting, plugin)
	importOnce(t, pluginFirst.importFixture, core.ImportSourcePlaybackReporting, plugin)
	want := int64(1)
	if play.same {
		want = 0
	}
	backupFile, pluginFile := backupSite.export(t), pluginSite.export(t)
	pluginFirst.load(t, "file of the backup after the plugin", backupFile, want)
	backupSite.load(t, "file of the plugin after the backup", pluginFile, want)
}

// Each spelling is stored once and comes once, in both directions.
func testSpellings(t *testing.T, site func(*testing.T) bloomSite) {
	t.Helper()
	const canonical = "0123abcd-4567-89ab-cdef-0123456789ab"
	compact := strings.ReplaceAll(canonical, "-", "")
	spellings := []string{canonical, compact, strings.ToUpper(canonical), strings.ToUpper(compact)}
	for _, stored := range spellings {
		for _, imported := range spellings {
			origin, target, deleted := site(t), site(t), site(t)
			record := importedRecord("7", imported, origin.now.Add(-48*time.Hour))
			record.MediaUserID = imported
			importOnce(t, origin.importFixture, core.ImportSourcePlaybackReporting, record)
			importOnce(t, origin.importFixture, core.ImportSourceJellyfinUserData, playedMark("other", origin.now))
			file := origin.export(t)
			record.ItemID, record.MediaUserID = stored, stored
			importOnce(t, target.importFixture, core.ImportSourcePlaybackReporting, record)
			target.load(t, stored+" is stored, "+imported+" comes", file, 1)
			importOnce(t, deleted.importFixture, core.ImportSourcePlaybackReporting, record)
			deleted.deleteAll(t)
			deleted.load(t, stored+" is deleted, "+imported+" comes", file, 1)
		}
	}
}

func testRecordedSpelling(t *testing.T, site bloomSite) {
	t.Helper()
	const canonical = "0123abcd-4567-89ab-cdef-0123456789ab"
	started := site.now.Add(-48 * time.Hour)
	site.collect(t, finishedWatch(t, site.importFixture, strings.ReplaceAll(canonical, "-", ""), started, started.Add(time.Hour)))
	for after, stored := range map[time.Duration]bool{0: false, 5 * time.Minute: false, 5*time.Minute + time.Second: true} {
		record := importedRecord("row-"+after.String(), canonical, started.Add(after))
		if importOnce(t, site.importFixture, core.ImportSourcePlaybackReporting, record) != stored {
			t.Errorf("a row %s after the recorded play: stored is %t, want %t", after, !stored, stored)
		}
	}
}

// The catalog and the mark have one spelling, the real watch has another.
func testReplacedMarkTotals(t *testing.T, site bloomSite, watch func(bloomSite, string, time.Time)) {
	t.Helper()
	const canonical = "0123abcd-4567-89ab-cdef-0123456789ab"
	compact := strings.ReplaceAll(canonical, "-", "")
	started := site.now.Add(-48 * time.Hour)
	seedImportCatalogItem(t, site.pool, site.driver, site.importFixture, compact)
	importOnce(t, site.importFixture, core.ImportSourceJellyfinUserData, playedMark(compact, started))
	assertLibraryItemRollup(t, site.pool, site.driver, site.serverID, compact, 1, 0, 1, started, started)
	watch(site, canonical, started.Add(time.Hour))
	site.wantWatches(t, 1)
	store, err := db.NewLibraryCatalogStore(site.pool, site.driver)
	if err != nil {
		t.Fatalf("NewLibraryCatalogStore: %v", err)
	}
	items, err := store.ListCatalogItems(t.Context(), core.CatalogItemQuery{
		MediaServerID: site.serverID, LibraryID: "library-1", Sort: core.CatalogSortName, Order: core.SortAscending, Limit: 10,
	})
	if err != nil || len(items) != 1 || items[0].Plays != 0 || items[0].UniqueUsers != 0 || items[0].LastPlayedAt != nil {
		t.Errorf("the catalog has %+v, %v; want the item without the play of the mark", items, err)
	}
}

func testLongItemMark(t *testing.T, origin, target bloomSite) {
	t.Helper()
	item := strings.Repeat("i", core.MaxLibraryIDBytes)
	importOnce(t, origin.importFixture, core.ImportSourceJellyfinUserData, playedMark(item, origin.now.Add(-48*time.Hour)))
	target.load(t, "empty site", origin.export(t), 1)
	importOnce(t, target.importFixture, core.ImportSourcePlaybackReporting, importedRecord("9", item, origin.now.Add(-20*time.Hour)))
	target.wantWatches(t, 1)
}

// The worker gives one batch 5 seconds, so its time must not grow with the history of
// the person. The same computer shows what a batch takes beside a small one. A query that
// reads all watches of the person or of the server takes 18 times as long or more.
func testLargeHistory(t *testing.T, small, site bloomSite) {
	t.Helper()
	beside := fastestBatch(t, small)
	fillHistory(t, site)
	took := fastestBatch(t, site)
	t.Logf("one batch took %s, and %s beside a small history", took, beside)
	if took > 10*beside {
		t.Errorf("one batch took %s, want at most 10 times the %s beside a small history", took, beside)
	}
}

// fillHistory gives one person 80,000 watches.
func fillHistory(t *testing.T, site bloomSite) {
	t.Helper()
	importOnce(t, site.importFixture, core.ImportSourceStatisticsBackup, backupCopy("seed", "seed-item", site.now))
	series := "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 80000)"
	started := "strftime('%Y-%m-%dT%H:%M:%S.000000Z', w.started_at, '-' || n.i || ' minutes')"
	if site.driver == config.DriverPostgres {
		started = "w.started_at - n.i * INTERVAL '1 minute'"
	}
	if _, err := site.pool.ExecContext(t.Context(), series+`
        INSERT INTO watches (id, media_server_id, media_user_id, username, device_id, device_name, client, server_session_id,
            item_id, item_name, item_type, series_name, library_id, library_name, play_method, state, started_at, last_seen_at,
            ended_at, active_seconds, last_position_ms, source, created_at, updated_at, import_source, import_record_id, import_origin_record_id)
        SELECT w.id || '-' || n.i, w.media_server_id, w.media_user_id, w.username, w.device_id, w.device_name, w.client, '',
            'item-' || (n.i % 3000), w.item_name, w.item_type, w.series_name, w.library_id, w.library_name, w.play_method, w.state, `+started+`, w.last_seen_at,
            w.ended_at, w.active_seconds, w.last_position_ms, w.source, w.created_at, w.updated_at, w.import_source, 'many-' || n.i, 'many-' || n.i
        FROM watches w CROSS JOIN n WHERE w.media_server_id = $1`, site.serverID); err != nil {
		t.Fatalf("fill the history: %v", err)
	}
	if site.driver == config.DriverPostgres { // As autovacuum does for a history that grew.
		if _, err := site.pool.ExecContext(t.Context(), "ANALYZE watches"); err != nil {
			t.Fatalf("collect statistics: %v", err)
		}
	}
}

// fastestBatch commits three batches, because a computer can stop one of them for a while.
func fastestBatch(t *testing.T, site bloomSite) time.Duration {
	t.Helper()
	return min(commitLargestBatch(t, site, 0), commitLargestBatch(t, site, 1), commitLargestBatch(t, site, 2))
}

func commitLargestBatch(t *testing.T, site bloomSite, round int) time.Duration {
	t.Helper()
	job := createClaimedImport(t, site.importFixture, core.ImportSourceBloomExport, "{}")
	batch := singleImportBatch(site.importFixture, job, core.ImportedWatch{})
	batch.Records = nil
	for index := range core.ImportBatchSize {
		index += round * core.ImportBatchSize // Other plays each time.
		record := importedRecord(mustID(t), fmt.Sprintf("item-%d", index), site.now.Add(time.Duration(-index)*time.Hour))
		record.PriorSource, record.PriorRecordID = core.ImportSourceStatisticsBackup, fmt.Sprintf("new-%d", index)
		record.OriginRecordID = record.PriorRecordID
		batch.Records = append(batch.Records, record)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	began := time.Now()
	result, err := site.store.CommitImportBatch(ctx, batch)
	took := time.Since(began)
	if err != nil || result.Imported != core.ImportBatchSize {
		t.Fatalf("batch = %+v, %v after %s", result, err, took)
	}
	finishImportFixture(t, site.importFixture, job)
	return took
}
