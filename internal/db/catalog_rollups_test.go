package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

func runCatalogRollupTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	t.Run("episode watches count on the season and series", func(t *testing.T) {
		testSeriesRollupFromEpisodes(t, pool, driver)
	})
	t.Run("imported episode watches count on the season and series", func(t *testing.T) {
		testSeriesRollupFromImport(t, pool, driver)
	})
	t.Run("sync completion rebuilds season and series rollups", func(t *testing.T) {
		testSeriesRollupFromSync(t, pool, driver)
	})
	t.Run("exclusion changes rebuild season and series rollups", func(t *testing.T) {
		testSeriesRollupExclusions(t, pool, driver)
	})
	t.Run("concurrent sessions keep every play of a series", func(t *testing.T) {
		testSeriesRollupConcurrency(t, pool, driver)
	})
	t.Run("series genres count episode watches once", func(t *testing.T) {
		testSeriesGenrePlays(t, pool, driver)
	})
	t.Run("an item outside the catalog keeps its history", func(t *testing.T) {
		testHistoryWithoutCatalogItem(t, pool, driver)
	})
	t.Run("full rebuild of a large catalog writes only changed rows", func(t *testing.T) {
		testLargeRollupRebuild(t, pool, driver)
	})
}

const (
	rollupSeriesID = "rollup-series"
	rollupSeasonID = "rollup-season-1"
	rollupFirstID  = "rollup-episode-1"
	rollupSecondID = "rollup-episode-2"
	rollupOtherID  = "rollup-season-2-episode-1"
)

// rollupFixture is one library with a two-season series that is only ever
// watched through its episodes, plus an unwatched series.
type rollupFixture struct {
	store    core.LibraryCatalogStore
	playback core.PlaybackStore
	serverID string
	now      time.Time
}

func newRollupFixture(t *testing.T, pool *sql.DB, driver config.Driver, name string) rollupFixture {
	t.Helper()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	fixture := rollupFixture{playback: newPlaybackTestStore(t, pool, driver), serverID: mustID(t), now: now}
	createCatalogServer(t, pool, driver, fixture.serverID, name, now)
	store, err := db.NewLibraryCatalogStore(pool, driver)
	if err != nil {
		t.Fatalf("NewLibraryCatalogStore: %v", err)
	}
	fixture.store = store
	fixture.sync(t, rollupItems(fixture.serverID, now))
	return fixture
}

func (f rollupFixture) sync(t *testing.T, items []core.LibraryItem) {
	t.Helper()
	sync := claimCatalogSync(t, f.store, f.serverID, f.now)
	sync, err := f.store.CommitLibrarySyncPage(t.Context(), sync, items, "", f.now)
	if err != nil {
		t.Fatalf("CommitLibrarySyncPage: %v", err)
	}
	if _, err = f.store.FinishLibrarySync(t.Context(), sync, f.now); err != nil {
		t.Fatalf("FinishLibrarySync: %v", err)
	}
}

func rollupItems(serverID string, now time.Time) []core.LibraryItem {
	item := func(id, itemType, seriesID, seasonID string) core.LibraryItem {
		value := catalogSuiteItem(serverID, id, id, now)
		value.ItemType, value.SeriesID, value.SeasonID, value.Genres = itemType, seriesID, seasonID, nil
		return value
	}
	series := item(rollupSeriesID, "Series", "", "")
	series.Genres = []string{"Comedy", "Drama"}
	first := item(rollupFirstID, "Episode", rollupSeriesID, rollupSeasonID)
	first.Genres = []string{"Drama"}
	return []core.LibraryItem{
		series, first,
		item(rollupSeasonID, "Season", rollupSeriesID, ""),
		item("rollup-season-2", "Season", rollupSeriesID, ""),
		item(rollupSecondID, "Episode", rollupSeriesID, rollupSeasonID),
		item(rollupOtherID, "Episode", rollupSeriesID, "rollup-season-2"),
		item("rollup-unwatched", "Series", "", ""),
	}
}

func (f rollupFixture) watch(t *testing.T, itemID, userID string, after time.Duration) core.PlaybackMutation {
	t.Helper()
	watch := playbackStoreWatch(t, f.serverID, f.now.Add(after))
	watch.ItemID, watch.MediaUserID, watch.ActiveTime = itemID, userID, time.Minute
	watch.ServerSessionID = watch.ID
	return core.PlaybackMutation{Watch: watch}
}

// seedWatches records three plays by two people. The watches carry no series
// ID: the catalog, not the watch, decides which series an episode belongs to.
func (f rollupFixture) seedWatches(t *testing.T) {
	t.Helper()
	if err := f.playback.SaveWatches(t.Context(), []core.PlaybackMutation{
		f.watch(t, rollupFirstID, "user-1", 0),
		f.watch(t, rollupSecondID, "user-1", time.Hour),
		f.watch(t, rollupOtherID, "user-2", 2*time.Hour),
	}); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
}

type rollupWant struct {
	plays, seconds, users int64
	first, last           time.Duration
}

// assertRollup checks the stored rollup the lists sort by and the totals the
// item page computes; the two must always agree.
func (f rollupFixture) assertRollup(t *testing.T, itemID string, want rollupWant) {
	t.Helper()
	items, err := f.store.ListCatalogItems(t.Context(), core.CatalogItemQuery{
		MediaServerID: f.serverID, LibraryID: "library-1", Sort: core.CatalogSortName,
		Order: core.SortAscending, Limit: 100,
	})
	index := slices.IndexFunc(items, func(item core.CatalogItemStats) bool { return item.Item.ItemID == itemID })
	if err != nil || index < 0 {
		t.Fatalf("list %s: index %d, %v", itemID, index, err)
	}
	detail, err := f.store.GetCatalogItem(t.Context(), f.serverID, itemID)
	if err != nil {
		t.Fatalf("GetCatalogItem(%s): %v", itemID, err)
	}
	f.assertStats(t, itemID+" stored", items[index], want)
	f.assertStats(t, itemID+" detail", detail.Item, want)
}

func (f rollupFixture) assertStats(t *testing.T, name string, got core.CatalogItemStats, want rollupWant) {
	t.Helper()
	if got.Plays != want.plays || got.WatchSeconds != want.seconds || got.UniqueUsers != want.users {
		t.Errorf("%s = %d plays, %d s, %d users; want %+v", name, got.Plays, got.WatchSeconds, got.UniqueUsers, want)
	}
	if want.plays == 0 {
		if got.FirstPlayedAt != nil || got.LastPlayedAt != nil {
			t.Errorf("%s has play times %v/%v; want none", name, got.FirstPlayedAt, got.LastPlayedAt)
		}
		return
	}
	if got.FirstPlayedAt == nil || got.LastPlayedAt == nil ||
		!got.FirstPlayedAt.Equal(f.now.Add(want.first)) || !got.LastPlayedAt.Equal(f.now.Add(want.last)) {
		t.Errorf("%s play times = %v/%v; want +%s/+%s", name, got.FirstPlayedAt, got.LastPlayedAt, want.first, want.last)
	}
}

func (f rollupFixture) assertSeededRollups(t *testing.T) {
	t.Helper()
	f.assertRollup(t, rollupSeriesID, rollupWant{3, 180, 2, 0, 2 * time.Hour})
	f.assertRollup(t, rollupSeasonID, rollupWant{2, 120, 1, 0, time.Hour})
	f.assertRollup(t, "rollup-season-2", rollupWant{1, 60, 1, 2 * time.Hour, 2 * time.Hour})
	f.assertRollup(t, rollupFirstID, rollupWant{plays: 1, seconds: 60, users: 1})
	f.assertRollup(t, "rollup-unwatched", rollupWant{})
}

func testSeriesRollupFromEpisodes(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, "Rollup Episodes")
	fixture.seedWatches(t)
	fixture.assertSeededRollups(t)
	fixture.assertStaleSeries(t)
	fixture.assertWindow(t)
}

// assertStaleSeries is the deletion hazard: a series watched only through its
// episodes must not be offered as unplayed.
func (f rollupFixture) assertStaleSeries(t *testing.T) {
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
	if !slices.Equal(ids, []string{"rollup-unwatched"}) {
		t.Errorf("stale items = %v; want only the unwatched series", ids)
	}
}

func (f rollupFixture) assertWindow(t *testing.T) {
	t.Helper()
	items, err := f.store.ListCatalogItems(t.Context(), core.CatalogItemQuery{
		MediaServerID: f.serverID, LibraryID: "library-1", ItemType: "Series", Sort: core.CatalogSortPlays,
		Order: core.SortDescending, Limit: 100,
		Window: core.CatalogWindow{Enabled: true, Start: f.now.Add(time.Minute), End: f.now.Add(24 * time.Hour)},
	})
	if err != nil || len(items) != 2 || items[0].Item.ItemID != rollupSeriesID {
		t.Fatalf("windowed series = %+v, %v", items, err)
	}
	f.assertStats(t, "windowed series", items[0], rollupWant{2, 120, 2, time.Hour, 2 * time.Hour})
}

func testSeriesRollupFromImport(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	imports := newImportFixture(t, pool, driver)
	store, err := db.NewLibraryCatalogStore(pool, driver)
	if err != nil {
		t.Fatalf("NewLibraryCatalogStore: %v", err)
	}
	fixture := rollupFixture{store: store, serverID: imports.serverID, now: imports.now}
	fixture.sync(t, rollupItems(fixture.serverID, fixture.now))
	job := createClaimedImport(t, imports, core.ImportSourcePlaybackReporting, "0")
	batch := singleImportBatch(imports, job, importedRecord("rollup-1", rollupFirstID, fixture.now))
	batch.Records = append(batch.Records, importedRecord("rollup-2", rollupOtherID, fixture.now.Add(24*time.Hour)))
	result, err := imports.store.CommitImportBatch(t.Context(), batch)
	if err != nil || result.Imported != 2 {
		t.Fatalf("CommitImportBatch = %+v, %v", result, err)
	}
	fixture.assertRollup(t, rollupSeriesID, rollupWant{2, 180, 1, 0, 24 * time.Hour})
	fixture.assertRollup(t, rollupSeasonID, rollupWant{plays: 1, seconds: 90, users: 1})
}

func testSeriesRollupFromSync(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, "Rollup Sync")
	fixture.seedWatches(t)
	execTestSQL(t, pool, `UPDATE library_items SET plays=0,watch_seconds=0,unique_users=0,
first_played_at=NULL,last_played_at=NULL WHERE media_server_id=$1`, fixture.serverID)
	execTestSQL(t, pool, `UPDATE library_items SET plays=9 WHERE media_server_id=$1 AND item_id='rollup-unwatched'`,
		fixture.serverID)
	fixture.sync(t, nil)
	fixture.assertSeededRollups(t)

	// An episode that moves to another season takes its plays along.
	moved := rollupItems(fixture.serverID, fixture.now)
	moved[4].SeasonID = "rollup-season-2"
	fixture.sync(t, moved)
	fixture.assertRollup(t, rollupSeasonID, rollupWant{plays: 1, seconds: 60, users: 1})
	fixture.assertRollup(t, "rollup-season-2", rollupWant{2, 120, 2, time.Hour, 2 * time.Hour})
	fixture.assertRollup(t, rollupSeriesID, rollupWant{3, 180, 2, 0, 2 * time.Hour})
}

func testSeriesRollupExclusions(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, "Rollup Exclusions")
	fixture.seedWatches(t)
	store, err := db.NewExclusionStore(pool, driver)
	if err != nil {
		t.Fatalf("NewExclusionStore: %v", err)
	}
	replace := func(value core.MediaServerExclusions) {
		t.Helper()
		value.MediaServerID = fixture.serverID
		if replaceErr := store.ReplaceExclusions(t.Context(), value); replaceErr != nil {
			t.Fatalf("ReplaceExclusions: %v", replaceErr)
		}
	}
	replace(core.MediaServerExclusions{MediaUserIDs: []string{"user-1"}})
	fixture.assertRollup(t, rollupSeriesID, rollupWant{1, 60, 1, 2 * time.Hour, 2 * time.Hour})
	fixture.assertRollup(t, rollupSeasonID, rollupWant{})
	// A new watch by an excluded person changes nothing.
	if err = fixture.playback.SaveWatches(t.Context(), []core.PlaybackMutation{
		fixture.watch(t, rollupFirstID, "user-1", 3*time.Hour),
	}); err != nil {
		t.Fatalf("SaveWatches(excluded): %v", err)
	}
	fixture.assertRollup(t, rollupSeriesID, rollupWant{1, 60, 1, 2 * time.Hour, 2 * time.Hour})
	replace(core.MediaServerExclusions{LibraryIDs: []string{"library-1"}})
	fixture.assertRollup(t, rollupSeriesID, rollupWant{})
	replace(core.MediaServerExclusions{})
	fixture.assertRollup(t, rollupSeriesID, rollupWant{4, 240, 2, 0, 3 * time.Hour})
}

func testSeriesRollupConcurrency(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, "Rollup Concurrency")
	const writers = 4
	episodes := []string{rollupFirstID, rollupSecondID, rollupOtherID}
	batches := make([][]core.PlaybackMutation, writers)
	for writer := range batches {
		for round := range 8 {
			batches[writer] = append(batches[writer],
				fixture.watch(t, episodes[(writer+round)%len(episodes)], fmt.Sprintf("viewer-%d", writer), 0))
		}
	}
	failures := make(chan error, writers)
	var group sync.WaitGroup
	for _, batch := range batches {
		group.Go(func() {
			for _, mutation := range batch {
				if err := fixture.playback.SaveWatches(t.Context(), []core.PlaybackMutation{mutation}); err != nil {
					failures <- err
					return
				}
			}
		})
	}
	group.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("SaveWatches: %v", err)
	}
	fixture.assertRollup(t, rollupSeriesID, rollupWant{plays: 32, seconds: 32 * 60, users: writers})
}

func testSeriesGenrePlays(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, "Rollup Genres")
	fixture.seedWatches(t)
	assertGenres := func(window core.CatalogWindow, want []core.CatalogGenreSummary) {
		t.Helper()
		got, err := fixture.store.ListCatalogGenres(t.Context(), fixture.serverID, "library-1", window)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ListCatalogGenres(%v) = %+v, %v; want %+v", window.Enabled, got, err, want)
		}
	}
	// Episode 1 carries Drama as well as its series; its play counts once.
	assertGenres(core.CatalogWindow{}, []core.CatalogGenreSummary{
		{Genre: "Comedy", Items: 1, Plays: 3, WatchSeconds: 180},
		{Genre: "Drama", Items: 2, Plays: 3, WatchSeconds: 180},
	})
	assertGenres(core.CatalogWindow{
		Enabled: true, Start: fixture.now.Add(90 * time.Minute), End: fixture.now.Add(24 * time.Hour),
	}, []core.CatalogGenreSummary{
		{Genre: "Comedy", Items: 1, Plays: 1, WatchSeconds: 60},
		{Genre: "Drama", Items: 2, Plays: 1, WatchSeconds: 60},
	})
}

// The catalog worker gives the store 5 s for a rebuild by default.
const largeRollupBudget = 5 * time.Second

type largeRollupSize struct{ series, episodes, watched, watches int }

// newLargeRollupSize is production scale on PostgreSQL, where a past rebuild
// timed out. SQLite proves the same rules on a tenth of it, because the race
// detector slows its pure-Go engine many times over.
func newLargeRollupSize(driver config.Driver) largeRollupSize {
	if driver == config.DriverPostgres {
		return largeRollupSize{series: 300, episodes: 30000, watched: 10000, watches: 40000}
	}
	return largeRollupSize{series: 30, episodes: 3000, watched: 1000, watches: 4000}
}

// testLargeRollupRebuild seeds tens of thousands of episodes and proves the
// rebuild fits the worker's store deadline and leaves settled rows alone.
func testLargeRollupRebuild(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	serverID := mustID(t)
	createCatalogServer(t, pool, driver, serverID, "Rollup Large", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	size := newLargeRollupSize(driver)
	seedLargeRollupCatalog(t, pool, driver, serverID, size)
	analyzeCatalogPlanTables(t, pool, driver)
	started := time.Now()
	changed := rebuildAllRollups(t, pool, driver, serverID)
	first := time.Since(started)
	// The watches cover a third of the episodes, across every series. The other
	// episodes must not be written.
	if want := int64(size.watched + size.series); changed != want {
		t.Errorf("first rebuild wrote %d rows; want %d", changed, want)
	}
	started = time.Now()
	if changed = rebuildAllRollups(t, pool, driver, serverID); changed != 0 {
		t.Errorf("settled rebuild wrote %d rows; want none", changed)
	}
	settled := time.Since(started)
	t.Logf("%s rebuild of %d items and %d watches: first %s, settled %s",
		driver, size.series+size.episodes, size.watches, first, settled)
	if settled > largeRollupBudget {
		t.Errorf("settled rebuild took %s; want under %s", settled, largeRollupBudget)
	}
	// Later plan tests read planner statistics, so none may describe this data.
	execTestSQL(t, pool, "DELETE FROM media_servers WHERE id=$1", serverID)
	analyzeCatalogPlanTables(t, pool, driver)
}

func seedLargeRollupCatalog(
	t *testing.T, pool *sql.DB, driver config.Driver, serverID string, size largeRollupSize,
) {
	t.Helper()
	sequence := func(count int) string {
		if driver == config.DriverPostgres {
			return fmt.Sprintf("WITH seq AS (SELECT n FROM generate_series(1,%d) AS n)", count)
		}
		return fmt.Sprintf("WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<%d)", count)
	}
	stamp := migrationTimestamp(driver, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	execTestSQL(t, pool, `INSERT INTO library_items
(media_server_id,item_id,library_id,item_type,name,first_seen_at,last_seen_at,updated_at) `+
		sequence(size.series)+` SELECT $1,'series-'||n,'large','Series','Series '||n,$2,$2,$2 FROM seq`, serverID, stamp)
	execTestSQL(t, pool, fmt.Sprintf(`INSERT INTO library_items
(media_server_id,item_id,library_id,item_type,name,series_id,first_seen_at,last_seen_at,updated_at) %s
SELECT $1,'episode-'||n,'large','Episode','Episode '||n,'series-'||(n%%%d+1),$2,$2,$2 FROM seq`,
		sequence(size.episodes), size.series), serverID, stamp)
	execTestSQL(t, pool, fmt.Sprintf(`INSERT INTO watches
(id,media_server_id,media_user_id,username,device_id,device_name,client,server_session_id,item_id,item_name,
 item_type,series_name,play_method,state,started_at,last_seen_at,ended_at,active_seconds,last_position_ms,
 source,created_at,updated_at) %s
SELECT $1||'-'||n,$1,'user-'||(n%%7),'u','d','d','c','s-'||n,'episode-'||(n%%%d+1),'e',
 'Episode','s','direct_play','stopped',$2,$2,$2,60,0,'poll',$2,$2 FROM seq`, sequence(size.watches), size.watched), serverID, stamp)
}

func rebuildAllRollups(t *testing.T, pool *sql.DB, driver config.Driver, serverID string) int64 {
	t.Helper()
	if driver == config.DriverPostgres {
		return rebuildAllPostgresRollups(t, pool, serverID)
	}
	changed, err := sqlite.New(pool).RebuildLibraryItemRollups(t.Context(), serverID)
	if err != nil {
		t.Fatalf("RebuildLibraryItemRollups: %v", err)
	}
	return changed
}

func rebuildAllPostgresRollups(t *testing.T, pool *sql.DB, serverID string) int64 {
	t.Helper()
	tx, err := pool.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin rollup rebuild: %v", err)
	}
	t.Cleanup(func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			t.Errorf("roll back rollup rebuild: %v", rollbackErr)
		}
	})
	queries := postgres.New(tx)
	if err = queries.PreferSetBasedPlans(t.Context()); err != nil {
		t.Fatalf("PreferSetBasedPlans: %v", err)
	}
	changed, err := queries.RebuildLibraryItemRollups(t.Context(), serverID)
	if err != nil {
		t.Fatalf("RebuildLibraryItemRollups: %v", err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatalf("commit rollup rebuild: %v", err)
	}
	return changed
}

// capturingDB runs generated queries and keeps the last statement, so plan
// tests explain the SQL that ships.
type capturingDB struct {
	*sql.DB
	query string
	args  []any
}

func (c *capturingDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	c.query, c.args = query, args
	return c.DB.ExecContext(ctx, query, args...)
}

func (c *capturingDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	c.query, c.args = query, args
	return c.DB.QueryContext(ctx, query, args...)
}

func (c *capturingDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	c.query, c.args = query, args
	return c.DB.QueryRowContext(ctx, query, args...)
}

// catalogTargetReads lists the statements that touch one item's watches.
func catalogTargetReads(driver config.Driver) map[string]func(context.Context, *capturingDB) error {
	const server, series = catalogPlanServerID, catalogPlanSeriesID
	late := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	if driver == config.DriverPostgres {
		return map[string]func(context.Context, *capturingDB) error{
			"detail": func(ctx context.Context, c *capturingDB) error {
				_, err := postgres.New(c).CatalogItemPlaySummary(ctx, postgres.CatalogItemPlaySummaryParams{
					ServerKey: server, CatalogKey: series,
				})
				return err
			},
			"history": func(ctx context.Context, c *capturingDB) error {
				_, err := postgres.New(c).ListCatalogItemHistory(ctx, postgres.ListCatalogItemHistoryParams{
					ServerKey: server, CatalogKey: series, AfterStartedAt: late, AfterID: "z", PageSize: 10,
				})
				return err
			},
			"rollup": func(ctx context.Context, c *capturingDB) error {
				return postgres.New(c).RebuildLibraryItemRollup(ctx, postgres.RebuildLibraryItemRollupParams{
					ServerKey: server, CatalogKey: series,
				})
			},
		}
	}
	return map[string]func(context.Context, *capturingDB) error{
		"detail": func(ctx context.Context, c *capturingDB) error {
			_, err := sqlite.New(c).CatalogItemPlaySummary(ctx, sqlite.CatalogItemPlaySummaryParams{
				ServerKey: server, CatalogKey: series,
			})
			return err
		},
		"history": func(ctx context.Context, c *capturingDB) error {
			_, err := sqlite.New(c).ListCatalogItemHistory(ctx, sqlite.ListCatalogItemHistoryParams{
				ServerKey: server, CatalogKey: series, AfterStartedAt: late.Format("2006-01-02T15:04:05.000000Z"),
				AfterID: "z", PageSize: 10,
			})
			return err
		},
		"rollup": func(ctx context.Context, c *capturingDB) error {
			return sqlite.New(c).RebuildLibraryItemRollup(ctx, sqlite.RebuildLibraryItemRollupParams{
				ServerKey: server, CatalogKey: series,
			})
		},
	}
}

func testDescendantRollupMigration(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("prepare descendant rollup migration: %v", err)
	}
	fixture := newRollupFixture(t, pool, driver, "Rollup Migration")
	fixture.seedWatches(t)
	if err := db.MigrateDownTo(ctx, pool, driver, 32); err != nil {
		t.Fatalf("roll back descendant rollup migration: %v", err)
	}
	// An older binary stored the episodes' plays and nothing above them.
	execTestSQL(t, pool, `UPDATE library_items SET plays=0,watch_seconds=0,unique_users=0,
first_played_at=NULL,last_played_at=NULL WHERE media_server_id=$1 AND item_type<>'Episode'`, fixture.serverID)
	if err := db.Migrate(ctx, pool, driver); err != nil {
		t.Fatalf("apply descendant rollup migration: %v", err)
	}
	fixture.assertSeededRollups(t)
	execTestSQL(t, pool, "DELETE FROM media_servers WHERE id=$1", fixture.serverID)
	if err := db.MigrateDownAll(ctx, pool, driver); err != nil {
		t.Fatalf("clean descendant rollup migration fixture: %v", err)
	}
}

func testHistoryWithoutCatalogItem(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	fixture := newRollupFixture(t, pool, driver, "Rollup Missing Item")
	gone := fixture.watch(t, "gone-from-library", "user-1", time.Hour)
	if err := fixture.playback.SaveWatches(t.Context(), []core.PlaybackMutation{gone}); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
	watches, err := fixture.store.ListCatalogHistory(t.Context(), core.CatalogHistoryQuery{
		MediaServerID: fixture.serverID, ItemID: "gone-from-library", Limit: 10,
	})
	if err != nil || len(watches) != 1 || watches[0].ID != gone.Watch.ID {
		t.Fatalf("history of a missing item = %+v, %v", watches, err)
	}
}
