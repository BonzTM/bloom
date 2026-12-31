package db_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func runWatchDeletionEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	t.Run("deleting a collected watch updates rollups and keeps active ones", func(t *testing.T) {
		testDeleteCollectedWatches(t, pool, driver, deletionFixture(t, pool, driver))
	})
	t.Run("a deleted import does not return from any source", func(t *testing.T) {
		testDeletedImportStaysDeleted(t, pool, driver, deletionFixture(t, pool, driver))
	})
	t.Run("a deleted Playback Reporting row blocks its statistics backup copy", func(t *testing.T) {
		testDeletedOriginBlocksStatisticsBackup(t, pool, driver, deletionFixture(t, pool, driver))
	})
	t.Run("a deleted collected watch blocks its export and user data", func(t *testing.T) {
		testDeletedCollectedBlocksImports(t, pool, driver, deletionFixture(t, pool, driver))
	})
	t.Run("deleting the only watch of an episode clears its season and series", func(t *testing.T) {
		testDeleteOnlyEpisodeWatch(t, pool, driver)
	})
	t.Run("deleting one of two episode watches corrects the series", func(t *testing.T) {
		testDeleteOneOfTwoEpisodeWatches(t, pool, driver)
	})
	t.Run("a deletion and a collector write on one series both count", func(t *testing.T) {
		testConcurrentEpisodeDeletion(t, pool, driver)
	})
	t.Run("deletion rejects bad requests", func(t *testing.T) {
		testDeletionValidation(t, pool, driver)
	})
}

// deletionFixture takes its watches away again: other suites count every watch.
func deletionFixture(t *testing.T, pool *sql.DB, driver config.Driver) importFixture {
	t.Helper()
	fixture := newImportFixture(t, pool, driver)
	deleteServerAfterTest(t, pool, driver, fixture.serverID)
	return fixture
}

func deleteServerAfterTest(t *testing.T, pool *sql.DB, driver config.Driver, serverID string) {
	t.Helper()
	_, writer, err := db.NewMediaServerStores(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	t.Cleanup(func() {
		if deleteErr := writer.DeleteMediaServer(context.Background(), serverID); deleteErr != nil {
			t.Errorf("DeleteMediaServer: %v", deleteErr)
		}
	})
}

func deletionStore(t *testing.T, pool *sql.DB, driver config.Driver) core.WatchDeletionStore {
	t.Helper()
	store, err := db.NewWatchDeletionStore(pool, driver)
	if err != nil {
		t.Fatalf("NewWatchDeletionStore: %v", err)
	}
	return store
}

func deleteFixtureWatches(
	t *testing.T, pool *sql.DB, driver config.Driver, now time.Time, ids ...string,
) core.WatchDeletionResult {
	t.Helper()
	result, err := deletionStore(t, pool, driver).DeleteWatches(t.Context(), core.WatchDeletion{
		WatchIDs: ids, ActiveAfter: now.Add(-6 * time.Minute), Now: now,
	})
	if err != nil {
		t.Fatalf("DeleteWatches: %v", err)
	}
	return result
}

func finishedWatch(t *testing.T, fixture importFixture, itemID string, started, ended time.Time) core.PlaybackWatch {
	t.Helper()
	watch := playbackStoreWatch(t, fixture.serverID, started)
	watch.MediaUserID, watch.ItemID, watch.ServerSessionID = "media-user", itemID, "session-"+mustID(t)
	watch.State, watch.EndedAt, watch.LastSeenAt = core.WatchStopped, &ended, ended
	watch.ActiveTime = 90 * time.Second
	return watch
}

func testDeleteCollectedWatches(t *testing.T, pool *sql.DB, driver config.Driver, fixture importFixture) {
	t.Helper()
	const itemID = "deletion-item"
	seedImportCatalogItem(t, pool, driver, fixture, itemID)
	old := finishedWatch(t, fixture, itemID, fixture.now.Add(-3*time.Hour), fixture.now.Add(-2*time.Hour))
	kept := finishedWatch(t, fixture, itemID, fixture.now.Add(-30*time.Hour), fixture.now.Add(-29*time.Hour))
	recent := finishedWatch(t, fixture, itemID, fixture.now.Add(-time.Hour), fixture.now.Add(-time.Minute))
	recent.MediaUserID = "other-user"
	open := playbackStoreWatch(t, fixture.serverID, fixture.now.Add(-time.Minute))
	open.ItemID, open.ServerSessionID = "open-item", "open-session"
	store := newPlaybackTestStore(t, pool, driver)
	if err := store.SaveWatches(t.Context(), playbackMutations(old, kept, recent, open)); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
	missing := mustID(t)
	result := deleteFixtureWatches(t, pool, driver, fixture.now, old.ID, recent.ID, open.ID, missing)
	if len(result.Deleted) != 1 || result.Deleted[0] != (core.DeletedWatch{ID: old.ID, MediaServerID: fixture.serverID}) ||
		!slices.Equal(result.Active, []string{recent.ID, open.ID}) || !slices.Equal(result.Missing, []string{missing}) {
		t.Fatalf("result = %+v", result)
	}
	if _, err := store.GetWatch(t.Context(), old.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("deleted watch = %v, want not found", err)
	}
	assertLibraryItemRollup(t, pool, driver, fixture.serverID, itemID, 2, 180, 2, kept.StartedAt, recent.StartedAt)
	if again := deleteFixtureWatches(t, pool, driver, fixture.now, old.ID); !slices.Equal(again.Missing, []string{old.ID}) {
		t.Fatalf("second delete = %+v", again)
	}
}

func importedWatchID(t *testing.T, pool *sql.DB, serverID, recordID string) string {
	t.Helper()
	var id string
	err := pool.QueryRowContext(t.Context(),
		"SELECT id FROM watches WHERE media_server_id = $1 AND import_record_id = $2", serverID, recordID).Scan(&id)
	if err != nil {
		t.Fatalf("find imported watch %q: %v", recordID, err)
	}
	return id
}

// importOnce runs a whole job of one record and reports whether it was stored.
func importOnce(t *testing.T, fixture importFixture, source core.ImportSource, record core.ImportedWatch) bool {
	t.Helper()
	cursor := "{}"
	if source == core.ImportSourcePlaybackReporting {
		cursor = "0"
	}
	job := createClaimedImport(t, fixture, source, cursor)
	result := commitSingleImport(t, fixture, job, record)
	finishImportFixture(t, fixture, job)
	if result.Imported+result.Duplicate != 1 {
		t.Fatalf("import counters = %+v", result)
	}
	return result.Imported == 1
}

func testDeletedImportStaysDeleted(t *testing.T, pool *sql.DB, driver config.Driver, fixture importFixture) {
	t.Helper()
	record := importedRecord("row-1", "deleted-import", fixture.now)
	if !importOnce(t, fixture, core.ImportSourcePlaybackReporting, record) {
		t.Fatal("first import was not stored")
	}
	deleteFixtureWatches(t, pool, driver, fixture.now, importedWatchID(t, pool, fixture.serverID, "row-1"))
	moved := record
	moved.StartedAt = record.StartedAt.Add(48 * time.Hour)
	sameTime := record
	sameTime.RecordID = "other-row"
	for name, again := range map[string]core.ImportedWatch{
		"same record": record, "same record with another time": moved, "same play under another record": sameTime,
	} {
		if importOnce(t, fixture, core.ImportSourcePlaybackReporting, again) {
			t.Fatalf("%s came back", name)
		}
	}
	other := sameTime
	other.StartedAt = record.StartedAt.Add(24 * time.Hour)
	if !importOnce(t, fixture, core.ImportSourcePlaybackReporting, other) {
		t.Fatal("a different play of the same item was blocked")
	}
}

func testDeletedOriginBlocksStatisticsBackup(t *testing.T, pool *sql.DB, driver config.Driver, fixture importFixture) {
	t.Helper()
	reported := importedRecord("77", "origin-item", fixture.now)
	importOnce(t, fixture, core.ImportSourcePlaybackReporting, reported)
	deleteFixtureWatches(t, pool, driver, fixture.now, importedWatchID(t, pool, fixture.serverID, "77"))
	copied := importedRecord("activity-77", "origin-item", fixture.now.Add(6*time.Hour))
	copied.OriginRecordID = "77"
	if importOnce(t, fixture, core.ImportSourceStatisticsBackup, copied) {
		t.Fatal("the statistics backup copy of a deleted row came back")
	}
	native := importedRecord("activity-78", "origin-item", fixture.now.Add(12*time.Hour))
	native.OriginRecordID = "78"
	if !importOnce(t, fixture, core.ImportSourceStatisticsBackup, native) {
		t.Fatal("another statistics backup row was blocked")
	}
	deleteFixtureWatches(t, pool, driver, fixture.now, importedWatchID(t, pool, fixture.serverID, "activity-78"))
	if importOnce(t, fixture, core.ImportSourcePlaybackReporting,
		importedRecord("78", "origin-item", fixture.now.Add(18*time.Hour))) {
		t.Fatal("the Playback Reporting source of a deleted row came back")
	}
}

func testDeletedCollectedBlocksImports(t *testing.T, pool *sql.DB, driver config.Driver, fixture importFixture) {
	t.Helper()
	started := fixture.now.Add(-5 * time.Hour)
	watch := finishedWatch(t, fixture, "collected-item", started, started.Add(time.Hour))
	if err := newPlaybackTestStore(t, pool, driver).SaveWatches(t.Context(), playbackMutations(watch)); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
	deleteFixtureWatches(t, pool, driver, fixture.now, watch.ID)
	exported := importedRecord(watch.ID, watch.ItemID, started.Add(-time.Hour))
	if importOnce(t, fixture, core.ImportSourceBloomExport, exported) {
		t.Fatal("an export brought the deleted watch back")
	}
	if importOnce(t, fixture, core.ImportSourceJellyfinUserData,
		userDataRecord(watch.MediaUserID, watch.ItemID, fixture.now)) {
		t.Fatal("a played mark brought the deleted watch back")
	}
	if !importOnce(t, fixture, core.ImportSourceJellyfinUserData,
		userDataRecord("someone-else", watch.ItemID, fixture.now)) {
		t.Fatal("another person's played mark was blocked")
	}
}

func testDeletionValidation(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	id, now := mustID(t), time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	for name, ids := range map[string][]string{"empty": nil, "bad ID": {"x"}, "repeated": {id, id}} {
		_, err := deletionStore(t, pool, driver).DeleteWatches(t.Context(), core.WatchDeletion{
			WatchIDs: ids, ActiveAfter: now, Now: now,
		})
		if !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%s = %v, want ErrInvalidArgument", name, err)
		}
	}
}

// deletionRollupFixture is a series catalog that leaves no watches behind.
func deletionRollupFixture(t *testing.T, pool *sql.DB, driver config.Driver, name string) rollupFixture {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, name)
	deleteServerAfterTest(t, pool, driver, fixture.serverID)
	return fixture
}

func (f rollupFixture) finishedPlay(t *testing.T, itemID, userID string, after time.Duration) core.PlaybackMutation {
	t.Helper()
	mutation := f.watch(t, itemID, userID, after)
	ended := mutation.Watch.StartedAt.Add(time.Minute)
	mutation.Watch.State, mutation.Watch.EndedAt, mutation.Watch.LastSeenAt = core.WatchStopped, &ended, ended
	return mutation
}

func (f rollupFixture) save(t *testing.T, mutations ...core.PlaybackMutation) {
	t.Helper()
	if err := f.playback.SaveWatches(t.Context(), mutations); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
}

func (f rollupFixture) staleItems(t *testing.T) []string {
	t.Helper()
	stale, err := f.store.ListStaleCatalogItems(t.Context(), core.CatalogStaleQuery{
		MediaServerID: f.serverID, LibraryID: "library-1", Before: f.now, Limit: 100,
	})
	if err != nil {
		t.Fatalf("ListStaleCatalogItems: %v", err)
	}
	ids := make([]string, 0, len(stale))
	for _, item := range stale {
		ids = append(ids, item.Item.ItemID)
	}
	return ids
}

func testDeleteOnlyEpisodeWatch(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := deletionRollupFixture(t, pool, driver, "Deletion Only Watch")
	only := fixture.finishedPlay(t, rollupFirstID, "user-1", time.Hour)
	fixture.save(t, only)
	fixture.assertRollup(t, rollupSeriesID, rollupWant{1, 60, 1, time.Hour, time.Hour})
	if got := fixture.staleItems(t); slices.Contains(got, rollupSeriesID) || slices.Contains(got, rollupSeasonID) {
		t.Fatalf("stale before deletion = %v; want no watched series or season", got)
	}
	deleteFixtureWatches(t, pool, driver, fixture.now.Add(24*time.Hour), only.Watch.ID)
	for _, itemID := range []string{rollupFirstID, rollupSeasonID, rollupSeriesID} {
		fixture.assertRollup(t, itemID, rollupWant{})
	}
	if got := fixture.staleItems(t); !slices.Contains(got, rollupSeriesID) || !slices.Contains(got, rollupSeasonID) ||
		!slices.Contains(got, rollupFirstID) {
		t.Fatalf("stale after deletion = %v; want episode, season, and series", got)
	}
}

func testDeleteOneOfTwoEpisodeWatches(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := deletionRollupFixture(t, pool, driver, "Deletion One Of Two")
	kept := fixture.finishedPlay(t, rollupFirstID, "user-1", time.Hour)
	wrong := fixture.finishedPlay(t, rollupFirstID, "user-2", 3*time.Hour)
	fixture.save(t, kept, wrong)
	ancestry := []string{rollupFirstID, rollupSeasonID, rollupSeriesID}
	for _, itemID := range ancestry {
		fixture.assertRollup(t, itemID, rollupWant{2, 120, 2, time.Hour, 3 * time.Hour})
	}
	deleteFixtureWatches(t, pool, driver, fixture.now.Add(24*time.Hour), wrong.Watch.ID)
	for _, itemID := range ancestry {
		fixture.assertRollup(t, itemID, rollupWant{1, 60, 1, time.Hour, time.Hour})
	}
}

// testConcurrentEpisodeDeletion runs deletions against collector writes of other
// episodes of one series. A wrong lock order would deadlock, a missing lock would
// leave a total that lost one side.
func testConcurrentEpisodeDeletion(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	const rounds = 12
	fixture := deletionRollupFixture(t, pool, driver, "Deletion Concurrency")
	wrong, added := make([]core.PlaybackMutation, rounds), make([]core.PlaybackMutation, rounds)
	for index := range rounds {
		at := time.Duration(index) * time.Hour
		wrong[index] = fixture.finishedPlay(t, rollupFirstID, "user-1", at)
		added[index] = fixture.finishedPlay(t, rollupSecondID, "user-1", at)
	}
	fixture.save(t, wrong...)
	store, now := deletionStore(t, pool, driver), fixture.now.Add(48*time.Hour)
	errs := make(chan error, 2*rounds)
	var group sync.WaitGroup
	for index := range rounds {
		group.Go(func() {
			_, err := store.DeleteWatches(t.Context(), core.WatchDeletion{
				WatchIDs: []string{wrong[index].Watch.ID}, ActiveAfter: now, Now: now,
			})
			errs <- err
		})
		group.Go(func() { errs <- fixture.playback.SaveWatches(t.Context(), added[index:index+1]) })
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent write: %v", err)
		}
	}
	fixture.assertRollup(t, rollupSeriesID, rollupWant{rounds, rounds * 60, 1, 0, (rounds - 1) * time.Hour})
}
