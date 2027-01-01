package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

const beforeLibraryGrowth = 43

// growthFixture is one media server whose catalog is synced as the worker does.
type growthFixture struct {
	pool     *sql.DB
	driver   config.Driver
	store    core.LibraryCatalogStore
	serverID string
}

// growthTitle is one item that a sync finds.
type growthTitle struct{ id, library, kind string }

func runLibraryGrowthEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	for name, test := range map[string]func(*testing.T, growthFixture){
		"AC-11 library growth over days":                         testLibraryGrowthDays,
		"AC-11 library growth before the upgrade":                testLibraryGrowthUpgrade,
		"AC-11 library growth counts titles only":                testLibraryGrowthTitlesOnly,
		"AC-14 library growth after an older binary":             testLibraryGrowthOlderBinary,
		"library growth of a title that moves":                   testLibraryGrowthMove,
		"library growth of a removed server":                     testLibraryGrowthServerRemoved,
		"library growth when an episode becomes a movie":         testLibraryGrowthTypeChange,
		"library growth of the week of the upgrade":              testLibraryGrowthUpgradeWeek,
		"library growth keeps its totals after a failed walk":    testLibraryGrowthFailedWalk,
		"library growth of a first walk across midnight":         testLibraryGrowthMidnight,
		"library growth right after the first walk":              testLibraryGrowthSecondWalk,
		"library growth of the last microsecond of a day":        testLibraryGrowthLastMicrosecond,
		"library growth of a library that had no title":          testLibraryGrowthWithoutTitles,
		"library growth of a walk from before the upgrade":       testLibraryGrowthResumedWalk,
		"library growth of a library left out halfway":           testLibraryGrowthLeftOutHalfway,
		"library growth when only a failed walk saw the library": testLibraryGrowthFailedBeforeUpgrade,
		"library growth of a first walk after the upgrade":       testLibraryGrowthFirstWalkAfterUpgrade,
		"library growth when a failed walk moved a title":        testLibraryGrowthMovedBeforeUpgrade,
		"library growth of an excluded library stays":            testLibraryGrowthExcluded,
		"library growth of a library included during the walk":   testLibraryGrowthIncludedDuringWalk,
		"library growth of a title that leaves an excluded one":  testLibraryGrowthMoveOutOfExcluded,
		"library growth of a library that is empty now":          testLibraryGrowthEmptied,
		"library growth record needs the lease of the walk":      testLibraryGrowthLease,
		"library growth of a first walk that failed":             testLibraryGrowthFirstWalkFailed,
	} {
		t.Run(name, func(t *testing.T) { test(t, newGrowthFixture(t, pool, driver)) })
	}
}

func newGrowthFixture(t *testing.T, pool *sql.DB, driver config.Driver) growthFixture {
	t.Helper()
	store, err := db.NewLibraryCatalogStore(pool, driver)
	if err != nil {
		t.Fatalf("NewLibraryCatalogStore: %v", err)
	}
	server := createPlaybackTestServer(t, pool, driver, "Library growth "+mustID(t))
	return growthFixture{pool: pool, driver: driver, store: store, serverID: server.ID}
}

// growthDay is noon UTC on a day of March 2026.
func growthDay(day int) time.Time { return time.Date(2026, 3, day, 12, 0, 0, 0, time.UTC) }

func growthTitles(library string, from, to int) []growthTitle {
	titles := make([]growthTitle, 0, to-from+1)
	for number := from; number <= to; number++ {
		kind := "Movie"
		if number%2 == 0 {
			kind = "Series"
		}
		titles = append(titles, growthTitle{fmt.Sprintf("title-%d", number), library, kind})
	}
	return titles
}

// sync walks the whole server at one time: it stores what it finds, archives the
// rest, and completes.
func (f growthFixture) sync(t *testing.T, at time.Time, titles ...growthTitle) {
	t.Helper()
	f.walk(t, at, at, titles...)
}

// walk is a sync that starts at one time and completes at another.
func (f growthFixture) walk(t *testing.T, started, completed time.Time, titles ...growthTitle) {
	t.Helper()
	f.complete(t, f.storeItems(t, started, titles...), completed)
}

// complete archives what the walk did not find and ends it.
func (f growthFixture) complete(t *testing.T, sync core.LibrarySync, completed time.Time) {
	t.Helper()
	missing, err := f.store.ListLibrarySyncMissingIDs(t.Context(), sync, "", core.CatalogUserDataBatchSize)
	if err != nil {
		t.Fatalf("ListLibrarySyncMissingIDs: %v", err)
	}
	if sync, err = f.store.CommitLibrarySyncArchives(t.Context(), sync, missing, "", completed); err != nil {
		t.Fatalf("CommitLibrarySyncArchives: %v", err)
	}
	if _, err = f.store.FinishLibrarySync(t.Context(), sync, completed); err != nil {
		t.Fatalf("FinishLibrarySync: %v", err)
	}
}

// failedWalk stores what it finds and then stops.
func (f growthFixture) failedWalk(t *testing.T, at time.Time, titles ...growthTitle) {
	t.Helper()
	if err := f.store.FailLibrarySync(t.Context(), f.storeItems(t, at, titles...), "stopped", at); err != nil {
		t.Fatalf("FailLibrarySync: %v", err)
	}
}

func (f growthFixture) storeItems(t *testing.T, at time.Time, titles ...growthTitle) core.LibrarySync {
	t.Helper()
	sync := f.storePages(t, at, titles...)
	for _, library := range growthLibraries(titles) {
		if err := f.store.RecordLibraryWalk(t.Context(), sync, library); err != nil {
			t.Fatalf("RecordLibraryWalk: %v", err)
		}
	}
	return sync
}

// storePages walks as an older version does: it notes no library that it read.
func (f growthFixture) storePages(t *testing.T, at time.Time, titles ...growthTitle) core.LibrarySync {
	t.Helper()
	sync := claimCatalogSync(t, f.store, f.serverID, at)
	for start := 0; start < len(titles); start += core.CatalogPageSize {
		items := make([]core.LibraryItem, 0, core.CatalogPageSize)
		for _, title := range titles[start:min(start+core.CatalogPageSize, len(titles))] {
			item := catalogSuiteItem(f.serverID, title.id, title.id, at)
			item.LibraryID, item.ItemType, item.Genres = title.library, title.kind, nil
			items = append(items, item)
		}
		var err error
		if sync, err = f.store.CommitLibrarySyncPage(t.Context(), sync, items, "", at); err != nil {
			t.Fatalf("CommitLibrarySyncPage: %v", err)
		}
	}
	return sync
}

// growthLibraries names the libraries that a walk reads: those with items, and
// the two that a test may leave empty.
func growthLibraries(titles []growthTitle) []string {
	libraries := []string{"movies", "empty"}
	for _, title := range titles {
		if !slices.Contains(libraries, title.library) {
			libraries = append(libraries, title.library)
		}
	}
	return libraries
}

// want compares the days from first on with "total added removed" for each.
func (f growthFixture) want(t *testing.T, library, zone string, first int, want ...string) {
	t.Helper()
	day := func(number int) string { return growthDay(number).Format(time.DateOnly) }
	window, err := core.NewStatsRangeWindow(day(first), day(first+len(want)-1), f.serverID, zone, growthDay(30))
	if err != nil {
		t.Fatal(err)
	}
	buckets := f.read(t, library, window)
	if len(buckets) != len(want) {
		t.Fatalf("ReadLibraryGrowth = %d buckets, want %d", len(buckets), len(want))
	}
	for index, bucket := range buckets {
		got := growthBucketText(bucket)
		if bucket.Date != day(first+index) || got != want[index] {
			t.Errorf("%s on %s = %q, want %q", library, bucket.Date, got, want[index])
		}
	}
}

func (f growthFixture) read(t *testing.T, library string, window core.StatsWindow) []core.LibraryGrowthBucket {
	t.Helper()
	growth, err := f.store.ReadLibraryGrowth(t.Context(), core.LibraryGrowthQuery{Window: window, LibraryID: library})
	if err != nil {
		t.Fatalf("ReadLibraryGrowth: %v", err)
	}
	return growth.Buckets
}

func growthBucketText(bucket core.LibraryGrowthBucket) string {
	return fmt.Sprintf("%s %d %s", growthNumber(bucket.Total), bucket.Added, growthNumber(bucket.Removed))
}

func growthNumber(value *int64) string {
	if value == nil {
		return "-"
	}
	return strconv.FormatInt(*value, 10)
}

func testLibraryGrowthDays(t *testing.T, f growthFixture) {
	t.Helper()
	all := growthTitles("movies", 1, 12)
	f.sync(t, growthDay(1), all[:10]...)
	f.sync(t, growthDay(3), all...)
	f.sync(t, growthDay(4), all[1:]...)
	f.sync(t, growthDay(5), all...)
	f.sync(t, growthDay(6), all...)
	f.want(t, "movies", "UTC", 2, "10 0 0", "12 2 0", "11 0 1", "12 1 0", "12 0 0")
	// Thirteen hours east it is already the next day.
	f.want(t, "movies", "Etc/GMT-13", 3, "10 0 0", "12 2 0", "11 0 1", "12 1 0")
	f.want(t, "empty", "UTC", 3, "0 0 0")
	f.want(t, "unknown", "UTC", 3, "- 0 -")
}

// testLibraryGrowthUpgrade checks the days around an upgrade. The first walk after
// it completes on day 6.
func testLibraryGrowthUpgrade(t *testing.T, f growthFixture) {
	t.Helper()
	all := growthTitles("movies", 1, 14)
	f.upgrade(t, all)
	f.want(t, "movies", "UTC", 1, "- 0 -", "- 0 -", "- 2 -", "- 0 -", "- 0 -", "- 0 -")
	f.sync(t, growthDay(6), all[1:12]...)
	f.sync(t, growthDay(7), all[1:14]...)
	f.want(t, "movies", "UTC", 1, "- 0 -", "- 0 -", "- 2 -", "- 0 -", "- 0 -", "11 0 0", "13 2 0")
}

// upgrade fills the catalog as the version before did: 10 titles on day 1, 2 more
// on day 3, and the first one gone on day 4. Then it applies the migration.
func (f growthFixture) upgrade(t *testing.T, all []growthTitle) {
	t.Helper()
	f.sync(t, growthDay(1), all[:10]...)
	f.sync(t, growthDay(3), all[:12]...)
	f.sync(t, growthDay(4), all[1:12]...)
	f.reapplyGrowthMigration(t)
}

// The week from 2 March has the removal of day 4, before the record, and the first
// walk after the upgrade on day 6. Both can be on day 4 too.
func testLibraryGrowthUpgradeWeek(t *testing.T, f growthFixture) {
	t.Helper()
	all := growthTitles("movies", 1, 12)
	f.upgrade(t, all)
	f.sync(t, growthDay(6), all[1:]...)
	window, err := core.NewStatsRangeWindow("2025-01-01", "2026-03-14", f.serverID, "UTC", growthDay(30))
	if err != nil || window.Bucket() != core.StatsBucketWeek {
		t.Fatalf("window by week = %s, %v", window.Bucket(), err)
	}
	buckets := f.read(t, "movies", window)
	before, week, after := buckets[len(buckets)-3], buckets[len(buckets)-2], buckets[len(buckets)-1]
	if growthBucketText(before) != "- 0 -" || growthBucketText(week) != "11 2 0" || growthBucketText(after) != "11 0 0" {
		t.Errorf("weeks = %q, %q, %q", growthBucketText(before), growthBucketText(week), growthBucketText(after))
	}
	// On one day, the record starts an hour after the title left.
	if _, err = f.pool.ExecContext(t.Context(), `UPDATE library_title_records SET recorded_from = $1 WHERE media_server_id = $2`,
		growthStamp(f.driver, growthDay(4).Add(time.Hour)), f.serverID); err != nil {
		t.Fatalf("set the start of the record: %v", err)
	}
	f.want(t, "movies", "UTC", 3, "- 2 -", "11 0 0", "11 0 0")
}

func growthStamp(driver config.Driver, at time.Time) any {
	if driver == config.DriverSQLite {
		return at.Format("2006-01-02T15:04:05.000000Z")
	}
	return at
}

func (f growthFixture) reapplyGrowthMigration(t *testing.T) {
	t.Helper()
	if err := db.MigrateDownTo(t.Context(), f.pool, f.driver, beforeLibraryGrowth); err != nil {
		t.Fatalf("MigrateDownTo: %v", err)
	}
	if err := db.Migrate(t.Context(), f.pool, f.driver); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
}

func testLibraryGrowthTitlesOnly(t *testing.T, f growthFixture) {
	t.Helper()
	all := []growthTitle{
		{"show", "shows", "Series"},
		{"season", "shows", "Season"},
		{"episode", "shows", "Episode"},
		{"box", "shows", "BoxSet"},
	}
	f.sync(t, growthDay(1), all[:2]...)
	f.sync(t, growthDay(3), all...)
	f.want(t, "shows", "UTC", 2, "1 0 0", "1 0 0")
}

// testLibraryGrowthOlderBinary lets a version that does not know the stays sync the
// catalog: it stores and archives titles and writes nothing else.
func testLibraryGrowthOlderBinary(t *testing.T, f growthFixture) {
	t.Helper()
	all := growthTitles("movies", 1, 11)
	f.sync(t, growthDay(1), all[:10]...)
	stays := f.rows(t, "SELECT COUNT(*) FROM library_title_stays WHERE media_server_id = $1")
	f.syncWithoutStays(t, growthDay(3), all[1:])
	if got := f.rows(t, "SELECT COUNT(*) FROM library_title_stays WHERE media_server_id = $1"); got != stays {
		t.Fatalf("the older version wrote stays: %d, want %d", got, stays)
	}
	f.want(t, "movies", "UTC", 2, "10 0 0", "10 0 0", "10 0 0")
	// The newer version is back. It learns of both changes in its first walk, and the
	// days that it has shown stay.
	f.sync(t, growthDay(6), all[1:]...)
	f.want(t, "movies", "UTC", 2, "10 0 0", "10 0 0", "10 0 0", "10 0 0", "10 1 1")
}

// syncWithoutStays undoes what this version adds to a completed sync.
func (f growthFixture) syncWithoutStays(t *testing.T, at time.Time, titles []growthTitle) {
	t.Helper()
	execTestSQL(t, f.pool, "CREATE TABLE stays_before AS SELECT * FROM library_title_stays")
	f.sync(t, at, titles...)
	execTestSQL(t, f.pool, "DELETE FROM library_title_stays")
	execTestSQL(t, f.pool, "INSERT INTO library_title_stays SELECT * FROM stays_before")
	execTestSQL(t, f.pool, "DROP TABLE stays_before")
}

func (f growthFixture) rows(t *testing.T, query string) int {
	t.Helper()
	var count int
	if err := f.pool.QueryRowContext(t.Context(), query, f.serverID).Scan(&count); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return count
}

func testLibraryGrowthMove(t *testing.T, f growthFixture) {
	t.Helper()
	stay, move := growthTitles("movies", 1, 2), growthTitle{"mover", "movies", "Movie"}
	f.sync(t, growthDay(1), append(growthTitles("kids", 3, 3), append(stay, move)...)...)
	move.library = "kids"
	f.sync(t, growthDay(3), append(growthTitles("kids", 3, 3), append(stay, move)...)...)
	f.want(t, "movies", "UTC", 2, "3 0 0", "2 0 1")
	f.want(t, "kids", "UTC", 2, "1 0 0", "2 1 0")
}

func testLibraryGrowthServerRemoved(t *testing.T, f growthFixture) {
	t.Helper()
	f.sync(t, growthDay(1), growthTitles("movies", 1, 2)...)
	server := createCatalogServerForRemoval(t, f)
	removed := growthFixture{pool: f.pool, driver: f.driver, store: f.store, serverID: server}
	removed.sync(t, growthDay(1), growthTitles("movies", 1, 3)...)
	_, writer, err := db.NewMediaServerStores(f.pool, f.driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	if err = writer.DeleteMediaServer(context.Background(), server); err != nil {
		t.Fatalf("DeleteMediaServer: %v", err)
	}
	if left := removed.rows(t, "SELECT COUNT(*) FROM library_title_stays WHERE media_server_id = $1"); left != 0 {
		t.Errorf("stays of the removed server = %d, want 0", left)
	}
	removed.want(t, "movies", "UTC", 1, "- 0 -")
	f.want(t, "movies", "UTC", 1, "2 0 0")
}

func createCatalogServerForRemoval(t *testing.T, f growthFixture) string {
	t.Helper()
	_, writer, err := db.NewMediaServerStores(f.pool, f.driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	server := mediaServerRecord(t, "Growth removed "+mustID(t), "https://growth.example.test", growthDay(1))
	if err = writer.CreateMediaServer(t.Context(), server); err != nil {
		t.Fatalf("CreateMediaServer: %v", err)
	}
	return server.ID
}

// An item keeps its first sighting when its type changes. It is a title only from
// the walk that finds the new type.
func testLibraryGrowthTypeChange(t *testing.T, f growthFixture) {
	t.Helper()
	items := []growthTitle{{"film", "movies", "Movie"}, {"special", "movies", "Episode"}}
	f.sync(t, growthDay(1), items...)
	items[1].kind = "Movie"
	f.sync(t, growthDay(4), items...)
	f.want(t, "movies", "UTC", 1, "1 0 0", "1 0 0", "1 0 0", "2 1 0")
}

func testLibraryGrowthFailedWalk(t *testing.T, f growthFixture) {
	t.Helper()
	all := growthTitles("movies", 1, 11)
	f.sync(t, growthDay(1), all[:10]...)
	f.failedWalk(t, growthDay(3), all...)
	f.want(t, "movies", "UTC", 3, "10 0 0")
	f.sync(t, growthDay(5), all...)
	f.want(t, "movies", "UTC", 3, "10 0 0", "10 0 0", "11 1 0")
}

func testLibraryGrowthMidnight(t *testing.T, f growthFixture) {
	t.Helper()
	midnight := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	all := growthTitles("movies", 1, 4)
	f.walk(t, midnight.Add(-10*time.Minute), midnight.Add(10*time.Minute), all[:3]...)
	f.want(t, "movies", "UTC", 1, "- 0 -", "3 0 0")
	f.walk(t, midnight.Add(48*time.Hour-10*time.Minute), midnight.Add(48*time.Hour+10*time.Minute), all...)
	f.want(t, "movies", "UTC", 2, "3 0 0", "3 0 0", "4 1 0")
}

func testLibraryGrowthSecondWalk(t *testing.T, f growthFixture) {
	t.Helper()
	first, all := time.Date(2026, 3, 1, 23, 0, 0, 0, time.UTC), growthTitles("movies", 1, 12)
	f.sync(t, first, all[:10]...)
	f.sync(t, first.Add(2*time.Hour), all...)
	f.want(t, "movies", "UTC", 1, "10 0 0", "12 2 0")
}

// A library that held only episodes, or nothing, was read before its first title.
// A change in the last microsecond belongs to that day. SQLite must not round
// the time up to the next midnight.
func testLibraryGrowthLastMicrosecond(t *testing.T, f growthFixture) {
	t.Helper()
	last := func(day int) time.Time { return time.Date(2026, 3, day, 23, 59, 59, 999_999_000, time.UTC) }
	f.sync(t, growthDay(1), growthTitles("lib", 1, 10)...)
	f.sync(t, last(1), growthTitles("lib", 1, 12)...)
	f.sync(t, last(2), growthTitles("lib", 1, 11)...)
	f.want(t, "lib", "UTC", 1, "12 2 0", "11 0 1", "11 0 0")
}

func testLibraryGrowthWithoutTitles(t *testing.T, f growthFixture) {
	t.Helper()
	episode := growthTitle{"episode", "shows", "Episode"}
	f.sync(t, growthDay(1), episode)
	f.sync(t, growthDay(3), episode, growthTitle{"show", "shows", "Series"}, growthTitle{"film", "empty", "Movie"})
	f.want(t, "shows", "UTC", 1, "0 0 0", "0 0 0", "1 1 0")
	f.want(t, "empty", "UTC", 1, "0 0 0", "0 0 0", "1 1 0")
}

// Only a completed walk ends the starting stock. This one stops halfway, and the
// next one finds all of a large library.
func testLibraryGrowthFirstWalkFailed(t *testing.T, f growthFixture) {
	t.Helper()
	const titles = 3000
	all := growthTitles("movies", 1, titles+1)
	f.failedWalk(t, growthDay(1), all[:titles/2]...)
	f.want(t, "movies", "UTC", 1, "- 0 -")
	f.sync(t, growthDay(3), all[:titles]...)
	f.sync(t, growthDay(4), all...)
	f.want(t, "movies", "UTC", 1, "- 0 -", "- 0 -", "3000 0 0", "3001 1 0")
}

// A worker that lost its lease must not say that it read a library.
func testLibraryGrowthLease(t *testing.T, f growthFixture) {
	t.Helper()
	sync := f.storeItems(t, growthDay(1), growthTitles("movies", 1, 2)...)
	stale := sync
	stale.LeaseToken = "another-worker"
	if err := f.store.RecordLibraryWalk(t.Context(), stale, "shows"); !errors.Is(err, core.ErrLibrarySyncLeaseLost) {
		t.Fatalf("RecordLibraryWalk(stale lease) = %v, want ErrLibrarySyncLeaseLost", err)
	}
	if err := f.store.RecordLibraryWalk(t.Context(), sync, ""); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("RecordLibraryWalk(no library) = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.store.FinishLibrarySync(t.Context(), sync, growthDay(1)); err != nil {
		t.Fatalf("FinishLibrarySync: %v", err)
	}
	f.want(t, "movies", "UTC", 1, "2 0 0")
	f.want(t, "shows", "UTC", 1, "- 0 -")
}

// A walk that an older version began, and this one completes, starts the record.
func testLibraryGrowthResumedWalk(t *testing.T, f growthFixture) {
	t.Helper()
	all := growthTitles("movies", 1, 3)
	sync := f.storePages(t, growthDay(1), all[:2]...)
	f.reapplyGrowthMigration(t)
	f.complete(t, sync, growthDay(3))
	f.sync(t, growthDay(4), all...)
	f.want(t, "movies", "UTC", 1, "- 0 -", "- 0 -", "2 0 0", "3 1 0")
}

// The walk stored a part of the library and then passed over it, so it is not read.
func testLibraryGrowthLeftOutHalfway(t *testing.T, f growthFixture) {
	t.Helper()
	all := growthTitles("movies", 1, 4)
	sync := f.storePages(t, growthDay(1), all[:1]...)
	f.exclude(t, "movies")
	f.complete(t, sync, growthDay(1))
	f.exclude(t)
	f.sync(t, growthDay(3), all[:3]...)
	f.sync(t, growthDay(4), all...)
	f.want(t, "movies", "UTC", 1, "- 0 -", "- 0 -", "3 0 0", "4 1 0")
}

// Before the upgrade, one library was read, and the first walk of another one
// failed after one title. A stored title does not make it a library that was read.
func testLibraryGrowthFailedBeforeUpgrade(t *testing.T, f growthFixture) {
	t.Helper()
	movies, kids := growthTitles("movies", 1, 3), growthTitles("kids", 11, 15)
	f.sync(t, growthDay(1), movies...)
	f.failedWalk(t, growthDay(2), append(slices.Clone(movies), kids[0])...)
	f.reapplyGrowthMigration(t)
	f.sync(t, growthDay(4), append(slices.Clone(movies), kids[:4]...)...)
	f.sync(t, growthDay(5), append(slices.Clone(movies), kids...)...)
	f.want(t, "kids", "UTC", 1, "- 0 -", "- 0 -", "- 0 -", "4 0 0", "5 1 0")
	f.want(t, "movies", "UTC", 1, "- 0 -", "- 0 -", "- 0 -", "3 0 0", "3 0 0")
}

// The first walk after the upgrade fails, and the next one completes. What that one
// finds to be new or gone is the starting stock: no addition and no removal.
func testLibraryGrowthFirstWalkAfterUpgrade(t *testing.T, f growthFixture) {
	t.Helper()
	all := growthTitles("movies", 1, 15)
	f.upgrade(t, all)
	days := []string{"- 0 -", "- 0 -", "- 2 -", "- 0 -", "- 0 -", "12 0 0", "12 1 1"}
	f.failedWalk(t, growthDay(5), all[1:13]...)
	f.want(t, "movies", "UTC", 1, days[:5]...)
	f.sync(t, growthDay(6), all[2:14]...)
	f.sync(t, growthDay(7), all[3:15]...)
	f.want(t, "movies", "UTC", 1, days...)
}

// A failed walk before the upgrade moved a title into a library that no walk had
// read to the end. The title keeps its first sighting.
func testLibraryGrowthMovedBeforeUpgrade(t *testing.T, f growthFixture) {
	t.Helper()
	movies, kids := growthTitles("movies", 1, 3), growthTitles("kids", 11, 13)
	f.sync(t, growthDay(1), movies...)
	moved := growthTitle{movies[0].id, "kids", movies[0].kind}
	f.failedWalk(t, growthDay(2), movies[1], movies[2], moved)
	f.reapplyGrowthMigration(t)
	f.sync(t, growthDay(4), append(slices.Clone(kids), movies[1], movies[2], moved)...)
	f.want(t, "kids", "UTC", 1, "- 0 -", "- 0 -", "- 0 -", "4 0 0")
	f.want(t, "movies", "UTC", 1, "- 0 -", "- 0 -", "- 0 -", "2 0 0")
}

// exclude replaces the libraries that are left out. Without any, all are read.
func (f growthFixture) exclude(t *testing.T, libraries ...string) {
	t.Helper()
	exclusions, err := db.NewExclusionStore(f.pool, f.driver)
	if err != nil {
		t.Fatalf("NewExclusionStore: %v", err)
	}
	settings := core.MediaServerExclusions{MediaServerID: f.serverID, LibraryIDs: libraries}
	if err := exclusions.ReplaceExclusions(t.Context(), settings); err != nil {
		t.Fatalf("ReplaceExclusions: %v", err)
	}
}

// completeWithout ends a walk that passed over a library. The media server still
// has the items of that library, so none is archived.
func (f growthFixture) completeWithout(t *testing.T, sync core.LibrarySync, completed time.Time) {
	t.Helper()
	if _, err := f.store.FinishLibrarySync(t.Context(), sync, completed); err != nil {
		t.Fatalf("FinishLibrarySync: %v", err)
	}
}

// A failed walk stored an eleventh title. It is gone before a walk reads the
// library again, so it never counts.
func testLibraryGrowthExcluded(t *testing.T, f growthFixture) {
	t.Helper()
	all, kids := growthTitles("movies", 1, 11), growthTitles("kids", 21, 22)
	f.sync(t, growthDay(1), all[:10]...)
	f.failedWalk(t, growthDay(2), all...)
	f.exclude(t, "movies")
	f.completeWithout(t, f.storePages(t, growthDay(3), kids...), growthDay(3))
	f.want(t, "movies", "UTC", 1, "10 0 0", "10 0 0", "10 0 0")
	f.exclude(t)
	f.sync(t, growthDay(4), append(slices.Clone(kids), all[:10]...)...)
	f.want(t, "movies", "UTC", 1, "10 0 0", "10 0 0", "10 0 0", "10 0 0")
	f.want(t, "kids", "UTC", 2, "- 0 -", "2 0 0", "2 0 0")
}

// The library is included again just before the walk that passed over it completes.
func testLibraryGrowthIncludedDuringWalk(t *testing.T, f growthFixture) {
	t.Helper()
	all, kids := growthTitles("movies", 1, 11), growthTitles("kids", 21, 22)
	f.sync(t, growthDay(1), all[:10]...)
	f.failedWalk(t, growthDay(2), all...)
	f.exclude(t, "movies")
	sync := f.storePages(t, growthDay(3), kids...)
	f.exclude(t)
	f.completeWithout(t, sync, growthDay(3))
	f.sync(t, growthDay(4), append(slices.Clone(kids), all[:10]...)...)
	f.want(t, "movies", "UTC", 1, "10 0 0", "10 0 0", "10 0 0", "10 0 0")
}

// A title moves out of a library while that one is left out. The other library gets
// it at once, and the first one loses it with the first walk that reads it again.
func testLibraryGrowthMoveOutOfExcluded(t *testing.T, f growthFixture) {
	t.Helper()
	movies, kids := growthTitles("movies", 1, 3), growthTitles("kids", 21, 22)
	f.sync(t, growthDay(1), append(slices.Clone(kids), movies...)...)
	f.exclude(t, "movies")
	kids = append(kids, growthTitle{movies[0].id, "kids", movies[0].kind})
	f.completeWithout(t, f.storePages(t, growthDay(3), kids...), growthDay(3))
	f.exclude(t)
	f.sync(t, growthDay(4), append(slices.Clone(kids), movies[1:]...)...)
	f.want(t, "kids", "UTC", 2, "2 0 0", "3 1 0", "3 0 0")
	f.want(t, "movies", "UTC", 2, "3 0 0", "3 0 0", "2 0 1")
}

func testLibraryGrowthEmptied(t *testing.T, f growthFixture) {
	t.Helper()
	f.sync(t, growthDay(1), growthTitles("movies", 1, 3)...)
	f.sync(t, growthDay(3))
	f.want(t, "movies", "UTC", 2, "3 0 0", "0 0 3")
}
