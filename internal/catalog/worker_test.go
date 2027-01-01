package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

const catalogWorkerServerID = "91000000-0000-4000-8000-000000000001"

type fakeCatalogStore struct {
	sync         core.LibrarySync
	claimed      bool
	committed    []core.LibraryItem
	commitSizes  []int
	cursor       string
	cursors      []string
	finished     bool
	failedWith   string
	libraryCalls int
	genreCalls   int
	requested    bool
	libraries    []core.CatalogLibrarySummary
	genres       []core.CatalogGenreSummary
	missingIDs   []string
	archivedIDs  []string
	finishErr    error
	detail       core.CatalogItemDetail
	detailErr    error
	childQueries []core.CatalogChildQuery
	finishBudget time.Duration
	walked       []string
	walkErr      error
}

func (f *fakeCatalogStore) ClaimLibrarySync(
	_ context.Context, lease core.LibrarySyncLease, _, _ time.Time,
) (core.LibrarySync, error) {
	if f.claimed {
		return core.LibrarySync{}, core.ErrNotFound
	}
	f.claimed = true
	f.sync.LeaseToken, f.sync.LeaseExpiresAt = lease.Token, &lease.ExpiresAt
	return f.sync, nil
}

func (f *fakeCatalogStore) CommitLibrarySyncPage(
	_ context.Context, sync core.LibrarySync, items []core.LibraryItem, cursor string, _ time.Time,
) (core.LibrarySync, error) {
	f.committed = append(f.committed, items...)
	f.commitSizes = append(f.commitSizes, len(items))
	f.cursor = cursor
	f.cursors = append(f.cursors, cursor)
	sync.Cursor = cursor
	sync.Seen += int64(len(items))
	sync.Upserted += int64(len(items))
	return sync, nil
}

func (f *fakeCatalogStore) ListLibrarySyncMissingIDs(
	_ context.Context, _ core.LibrarySync, after string, _ int,
) ([]string, error) {
	if after != "" {
		return nil, nil
	}
	return f.missingIDs, nil
}

func (f *fakeCatalogStore) CommitLibrarySyncArchives(
	_ context.Context, sync core.LibrarySync, itemIDs []string, cursor string, _ time.Time,
) (core.LibrarySync, error) {
	f.archivedIDs = append(f.archivedIDs, itemIDs...)
	f.cursor, sync.Cursor = cursor, cursor
	sync.Archived += int64(len(itemIDs))
	return sync, nil
}

type revalidationCatalogSource struct{ present []string }

func (revalidationCatalogSource) Libraries(context.Context, string) ([]core.Library, error) {
	return []core.Library{{ID: "library", Name: "Library"}}, nil
}

func (revalidationCatalogSource) CatalogItems(
	_ context.Context, _, libraryID string, start, _ int,
) (core.LibraryCatalogPage, error) {
	return core.LibraryCatalogPage{StartIndex: start, Total: 1, Items: []core.LibraryItem{{
		ItemID: "seen", LibraryID: libraryID, ItemType: "Movie", Name: "Seen", Genres: []string{},
	}}}, nil
}

func (s revalidationCatalogSource) CatalogItemIDs(
	_ context.Context, _ string, _ []string,
) (core.Listing[string], error) {
	return core.NewListing(s.present, nil), nil
}

func TestIncompleteAnswerArchivesNothing(t *testing.T) {
	t.Parallel()
	requested := []string{"a", "b"}
	if got := absentCatalogIDs(requested, core.NewListing([]string{"a"}, []string{""})); len(got) != 0 {
		t.Errorf("archived %v after an incomplete answer, want none", got)
	}
	if got := absentCatalogIDs(requested, core.NewListing([]string{"a"}, nil)); !slices.Equal(got, []string{"b"}) {
		t.Errorf("archived %v after a complete answer, want b", got)
	}
}

func TestWorkerArchivesOnlyRevalidatedMissingItems(t *testing.T) {
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	store.missingIDs = []string{"still-present", "deleted"}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: revalidationCatalogSource{present: []string{"still-present"}},
		Clock: testutil.NewFakeClock(now), Metrics: &fakeCatalogMetrics{}, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	if !store.finished || !slices.Equal(store.archivedIDs, []string{"deleted"}) {
		t.Fatalf("archive result = finished %t, ids %v", store.finished, store.archivedIDs)
	}
}

type leaseBoundaryCatalogSource struct {
	clock             *testutil.FakeClock
	cancel            context.CancelFunc
	libraryCalls      int
	revalidationCalls int
}

func (s *leaseBoundaryCatalogSource) Libraries(context.Context, string) ([]core.Library, error) {
	s.libraryCalls++
	return []core.Library{{ID: "library", Name: "Library"}}, nil
}

func (*leaseBoundaryCatalogSource) CatalogItems(
	_ context.Context, _, _ string, start, _ int,
) (core.LibraryCatalogPage, error) {
	return core.LibraryCatalogPage{StartIndex: start}, nil
}

func (s *leaseBoundaryCatalogSource) CatalogItemIDs(
	ctx context.Context, _ string, itemIDs []string,
) (core.Listing[string], error) {
	s.revalidationCalls++
	if s.revalidationCalls == 4 {
		s.cancel()
		return core.Listing[string]{}, ctx.Err()
	}
	s.clock.Advance(20 * time.Second)
	return core.NewListing(itemIDs, nil), nil
}

func TestWorkerRenewsAndResumesArchivalRevalidationWithRealStore(t *testing.T) {
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	pool, store := catalogWorkerRealStore(t, now)
	clock := testutil.NewFakeClock(now.Add(time.Second))
	firstCtx, cancel := context.WithCancel(t.Context())
	source := &leaseBoundaryCatalogSource{clock: clock, cancel: cancel}
	worker := newLeaseBoundaryWorker(t, store, source, clock)
	if err := worker.runOnce(firstCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("first runOnce = %v, want context cancellation", err)
	}
	assertRevalidationCheckpoint(t, pool, now.Add(91*time.Second))
	clock.Advance(31 * time.Second)
	worker = newLeaseBoundaryWorker(t, store, source, clock)
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatalf("resumed runOnce: %v", err)
	}
	if source.libraryCalls != 1 || source.revalidationCalls != 5 {
		t.Fatalf("source calls = libraries %d, revalidation %d; want 1/5",
			source.libraryCalls, source.revalidationCalls)
	}
	var state, cursor string
	if err := pool.QueryRowContext(t.Context(),
		"SELECT state,cursor FROM library_syncs WHERE media_server_id=$1", catalogWorkerServerID,
	).Scan(&state, &cursor); err != nil || state != string(core.LibrarySyncCompleted) || cursor != "" {
		t.Fatalf("completed sync = %q/%q, %v", state, cursor, err)
	}
}

func newLeaseBoundaryWorker(
	t *testing.T, store core.LibraryCatalogStore, source Source, clock core.Clock,
) *Worker {
	t.Helper()
	// Leases follow the fake clock. The store timeout is wall-clock time for
	// real SQLite work, which a race-instrumented CI runner can stretch past
	// a second, so it stays well clear of the lease bound instead.
	worker, err := NewWorker(WorkerConfig{
		Interval: time.Hour, StoreTimeout: 10 * time.Second, LeaseDuration: 30 * time.Second,
	}, WorkerDependencies{
		Store: store, Source: source, Clock: clock, Metrics: &fakeCatalogMetrics{},
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	return worker
}

func assertRevalidationCheckpoint(t *testing.T, pool *sql.DB, wantExpiry time.Time) {
	t.Helper()
	var cursor, expiry string
	if err := pool.QueryRowContext(t.Context(),
		"SELECT cursor,lease_expires_at FROM library_syncs WHERE media_server_id=$1", catalogWorkerServerID,
	).Scan(&cursor, &expiry); err != nil {
		t.Fatalf("read revalidation checkpoint: %v", err)
	}
	gotExpiry, err := time.Parse("2006-01-02T15:04:05.000000Z", expiry)
	if err != nil || cursor != `{"phase":"revalidation","after_item_id":"old-299"}` || !gotExpiry.Equal(wantExpiry) {
		t.Fatalf("revalidation checkpoint = %q/%q, %v; want cursor through old-299 and expiry %s",
			cursor, expiry, err, wantExpiry)
	}
}

func catalogWorkerRealStore(t *testing.T, now time.Time) (*sql.DB, core.LibraryCatalogStore) {
	t.Helper()
	pool, err := db.Open(t.Context(), config.DatabaseConfig{
		Driver: config.DriverSQLite, DSN: "file:catalog-worker-lease?mode=memory&cache=shared",
		MaxOpenConns: 1, MaxIdleConns: 1, ConnMaxLifetime: time.Hour, ConnMaxIdleTime: time.Hour,
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("open catalog worker store: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err = db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatalf("migrate catalog worker store: %v", err)
	}
	seedCatalogWorkerServer(t, pool, now)
	store, err := db.NewLibraryCatalogStore(pool, config.DriverSQLite)
	if err != nil {
		t.Fatalf("NewLibraryCatalogStore: %v", err)
	}
	seedCatalogWorkerItems(t, store, now)
	return pool, store
}

func seedCatalogWorkerServer(t *testing.T, pool *sql.DB, now time.Time) {
	t.Helper()
	_, writer, err := db.NewMediaServerStores(pool, config.DriverSQLite)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	record := core.MediaServerRecord{
		ID: catalogWorkerServerID, Kind: core.MediaServerKindJellyfin, Name: "Catalog Worker",
		BaseURL: "https://catalog-worker.invalid", CreatedAt: now, UpdatedAt: now, CredentialCiphertext: []byte("encrypted"),
	}
	if err := writer.CreateMediaServer(t.Context(), record); err != nil {
		t.Fatalf("CreateMediaServer: %v", err)
	}
}

func seedCatalogWorkerItems(t *testing.T, store core.LibraryCatalogStore, now time.Time) {
	t.Helper()
	if _, err := store.RequestLibrarySync(t.Context(), catalogWorkerServerID); err != nil {
		t.Fatalf("request seed sync: %v", err)
	}
	sync, err := store.ClaimLibrarySync(t.Context(), core.LibrarySyncLease{
		Token: "seed-lease", ExpiresAt: now.Add(time.Minute),
	}, now, now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("claim seed sync: %v", err)
	}
	items := make([]core.LibraryItem, 350)
	for index := range items {
		items[index] = core.LibraryItem{
			MediaServerID: catalogWorkerServerID, ItemID: fmt.Sprintf("old-%03d", index),
			LibraryID: "library", ItemType: "Movie", Name: fmt.Sprintf("Old %03d", index),
			Genres: []string{}, FirstSeenAt: now, LastSeenAt: now, UpdatedAt: now,
		}
	}
	sync = commitCatalogWorkerSeedPage(t, store, sync, items[:core.CatalogPageSize], now)
	sync = commitCatalogWorkerSeedPage(t, store, sync, items[core.CatalogPageSize:], now)
	if _, err = store.FinishLibrarySync(t.Context(), sync, now); err != nil {
		t.Fatalf("finish seed sync: %v", err)
	}
	if _, err = store.RequestLibrarySync(t.Context(), catalogWorkerServerID); err != nil {
		t.Fatalf("request worker sync: %v", err)
	}
}

func commitCatalogWorkerSeedPage(
	t *testing.T, store core.LibraryCatalogStore, sync core.LibrarySync, items []core.LibraryItem, now time.Time,
) core.LibrarySync {
	t.Helper()
	updated, err := store.CommitLibrarySyncPage(t.Context(), sync, items, "", now)
	if err != nil {
		t.Fatalf("commit seed page: %v", err)
	}
	return updated
}

func (f *fakeCatalogStore) FinishLibrarySync(
	ctx context.Context, sync core.LibrarySync, now time.Time,
) (core.LibrarySync, error) {
	if deadline, ok := ctx.Deadline(); ok {
		f.finishBudget = time.Until(deadline)
	}
	if f.finishErr != nil {
		return core.LibrarySync{}, f.finishErr
	}
	f.finished = true
	sync.State = core.LibrarySyncCompleted
	sync.LeaseToken, sync.Cursor = "", ""
	sync.LeaseExpiresAt, sync.FinishedAt = nil, &now
	return sync, nil
}

func (f *fakeCatalogStore) FailLibrarySync(_ context.Context, _ core.LibrarySync, message string, _ time.Time) error {
	f.failedWith = message
	return nil
}

func (f *fakeCatalogStore) RequestLibrarySync(context.Context, string) (core.LibrarySync, error) {
	f.requested = true
	return core.LibrarySync{}, nil
}

func (f *fakeCatalogStore) ListCatalogLibraries(context.Context, string, core.CatalogWindow) ([]core.CatalogLibrarySummary, error) {
	f.libraryCalls++
	return f.libraries, nil
}

func (f *fakeCatalogStore) ListCatalogItems(context.Context, core.CatalogItemQuery) ([]core.CatalogItemStats, error) {
	return nil, nil
}

func (f *fakeCatalogStore) GetCatalogItem(context.Context, string, string) (core.CatalogItemDetail, error) {
	return f.detail, f.detailErr
}

func (f *fakeCatalogStore) ListCatalogChildren(_ context.Context, query core.CatalogChildQuery) ([]core.CatalogItemStats, error) {
	f.childQueries = append(f.childQueries, query)
	return []core.CatalogItemStats{{Item: core.LibraryItem{ItemID: "child"}}}, nil
}

func (f *fakeCatalogStore) ListCatalogHistory(context.Context, core.CatalogHistoryQuery) ([]core.PlaybackWatch, error) {
	return nil, nil
}

func (f *fakeCatalogStore) ListRecentCatalogItems(context.Context, string, string, int) ([]core.CatalogItemStats, error) {
	return nil, nil
}

func (f *fakeCatalogStore) ListCatalogGenres(context.Context, string, string, core.CatalogWindow) ([]core.CatalogGenreSummary, error) {
	f.genreCalls++
	return f.genres, nil
}

func (f *fakeCatalogStore) RecordLibraryWalk(_ context.Context, _ core.LibrarySync, libraryID string) error {
	f.walked = append(f.walked, libraryID)
	return f.walkErr
}

func (f *fakeCatalogStore) ReadLibraryGrowth(_ context.Context, query core.LibraryGrowthQuery) (core.LibraryGrowth, error) {
	return core.NewLibraryGrowth(query.Window, nil, 0, nil), nil
}

func (f *fakeCatalogStore) ListStaleCatalogItems(context.Context, core.CatalogStaleQuery) ([]core.CatalogItemStats, error) {
	return nil, nil
}

func (f *fakeCatalogStore) ListCatalogImportItems(context.Context, string, string, int) ([]core.CatalogImportItem, error) {
	return nil, nil
}

type fakeCatalogSource struct{ err error }

func (fakeCatalogSource) CatalogItemIDs(_ context.Context, _ string, itemIDs []string) (core.Listing[string], error) {
	return core.NewListing(itemIDs, nil), nil
}

func (f fakeCatalogSource) Libraries(context.Context, string) ([]core.Library, error) {
	if f.err != nil {
		return nil, f.err
	}
	return []core.Library{{ID: "library", Name: "Library"}}, nil
}

type recordingCatalogSource struct{ starts []int }

func (*recordingCatalogSource) CatalogItemIDs(_ context.Context, _ string, itemIDs []string) (core.Listing[string], error) {
	return core.NewListing(itemIDs, nil), nil
}

func (*recordingCatalogSource) Libraries(context.Context, string) ([]core.Library, error) {
	return []core.Library{{ID: "library", Name: "Library"}}, nil
}

func (s *recordingCatalogSource) CatalogItems(
	_ context.Context, _, libraryID string, start, _ int,
) (core.LibraryCatalogPage, error) {
	s.starts = append(s.starts, start)
	return core.LibraryCatalogPage{StartIndex: start, Total: start + 1, Items: []core.LibraryItem{{
		ItemID: "resumed-item", LibraryID: libraryID, ItemType: "Episode", Name: "Resumed", Genres: []string{},
	}}}, nil
}

func (f fakeCatalogSource) CatalogItems(
	_ context.Context, _, libraryID string, start, _ int,
) (core.LibraryCatalogPage, error) {
	return core.LibraryCatalogPage{StartIndex: start, Total: 1, Items: []core.LibraryItem{{
		ItemID: "item", LibraryID: libraryID, ItemType: "FutureType", Name: "Name", Genres: []string{},
	}}}, nil
}

type fakeCatalogMetrics struct {
	items, skipped int64
	outcomes       []string
}

func (f *fakeCatalogMetrics) ObserveLibraryCatalogSync(outcome string, _ float64) {
	f.outcomes = append(f.outcomes, outcome)
}
func (f *fakeCatalogMetrics) AddLibraryCatalogItems(count int64)   { f.items += count }
func (*fakeCatalogMetrics) AddLibraryCatalogArchived(int64)        {}
func (f *fakeCatalogMetrics) AddLibraryCatalogSkipped(count int64) { f.skipped += count }
func (*fakeCatalogMetrics) SetLibraryCatalogRunning(int)           {}

func TestWorkerCompletesFullWalkAndFillsPersistenceFields(t *testing.T) {
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	metrics := &fakeCatalogMetrics{}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: fakeCatalogSource{}, Clock: testutil.NewFakeClock(now), Metrics: metrics,
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	if !store.finished || len(store.committed) != 1 || metrics.items != 1 {
		t.Fatalf("walk = finished %t, items %d, metric %d", store.finished, len(store.committed), metrics.items)
	}
	item := store.committed[0]
	if item.MediaServerID != catalogWorkerServerID || item.FirstSeenAt != now || !item.Valid() {
		t.Fatalf("committed item = %+v", item)
	}
}

type fullPageCatalogSource struct{ fakeCatalogSource }

func (fullPageCatalogSource) CatalogItems(
	_ context.Context, _, libraryID string, start, limit int,
) (core.LibraryCatalogPage, error) {
	items := make([]core.LibraryItem, 0, limit)
	for index := range limit {
		items = append(items, core.LibraryItem{
			ItemID: fmt.Sprintf("item-%03d", start+index), LibraryID: libraryID,
			ItemType: "Episode", Name: "Episode", Genres: []string{},
		})
	}
	return core.LibraryCatalogPage{StartIndex: start, Total: core.CatalogPageSize, Items: items}, nil
}

// A full page is too much work for one store deadline on a slow database, so
// it commits in bounded chunks, each with its own durable cursor.
func TestWorkerCommitsFullPageInBoundedChunks(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: fullPageCatalogSource{}, Clock: testutil.NewFakeClock(now),
		Metrics: &fakeCatalogMetrics{}, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	wantSizes := []int{catalogCommitChunk, catalogCommitChunk, catalogCommitChunk, catalogCommitChunk}
	if !slices.Equal(store.commitSizes, wantSizes) || len(store.committed) != core.CatalogPageSize {
		t.Fatalf("commit sizes = %v (items %d), want %v", store.commitSizes, len(store.committed), wantSizes)
	}
	wantCursors := []string{
		`{"library_id":"library","start":50}`, `{"library_id":"library","start":100}`,
		`{"library_id":"library","start":150}`, `{"phase":"revalidation"}`,
	}
	if !slices.Equal(store.cursors[:len(wantCursors)], wantCursors) || !store.finished {
		t.Fatalf("cursors = %v, finished = %t", store.cursors, store.finished)
	}
}

type rejectingCatalogSource struct{ fakeCatalogSource }

// CatalogItems returns one full page whose sixth item the adapter rejected.
func (rejectingCatalogSource) CatalogItems(
	ctx context.Context, serverID, libraryID string, start, limit int,
) (core.LibraryCatalogPage, error) {
	page, err := fullPageCatalogSource{}.CatalogItems(ctx, serverID, libraryID, start, limit)
	page.Items = slices.Delete(page.Items, 5, 6)
	page.Rejected = []core.LibraryItemRejection{{
		ItemID: "item-005", ItemType: "Episode", Name: "Burtmizvah \u0096\u00a0The Musical", SeriesName: "Raising Hope",
		Reason: "name contains control character U+0096 at byte 11",
	}}
	return page, err
}

// One item Bloom cannot store is skipped and reported; the walk still
// finishes the page and the library.
func TestWorkerSkipsAndReportsRejectedItem(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	metrics := &fakeCatalogMetrics{}
	var logs bytes.Buffer
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: rejectingCatalogSource{}, Clock: testutil.NewFakeClock(now),
		Metrics: metrics, Logger: slog.New(slog.NewJSONHandler(&logs, nil)),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	wantSizes := []int{catalogCommitChunk, catalogCommitChunk, catalogCommitChunk, catalogCommitChunk - 1}
	if !slices.Equal(store.commitSizes, wantSizes) || !store.finished || metrics.skipped != 1 {
		t.Fatalf("commit sizes = %v, finished = %t, skipped = %d", store.commitSizes, store.finished, metrics.skipped)
	}
	if got := store.cursors[len(wantSizes)-1]; got != `{"phase":"revalidation"}` {
		t.Fatalf("last page cursor = %s, want revalidation", got)
	}
	for _, want := range []string{
		`"msg":"library catalog item skipped"`, `"item_id":"item-005"`, `"series_name":"\"Raising Hope\""`,
		`"name":"\"Burtmizvah \\u0096\\u00a0The Musical\""`, `"reason":"name contains control character U+0096 at byte 11"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs missing %s:\n%s", want, logs.String())
		}
	}
}

type allRejectedCatalogSource struct{ fakeCatalogSource }

func (allRejectedCatalogSource) CatalogItems(
	_ context.Context, _, _ string, start, _ int,
) (core.LibraryCatalogPage, error) {
	rejected := make([]core.LibraryItemRejection, 3)
	for index := range rejected {
		rejected[index] = core.LibraryItemRejection{ItemID: fmt.Sprintf("item-%d", index), Reason: "name is empty"}
	}
	return core.LibraryCatalogPage{StartIndex: start, Total: len(rejected), Rejected: rejected}, nil
}

// A last page holding only rejected items still checkpoints past the library,
// so a restart does not replay it.
func TestWorkerCheckpointsPastAllRejectedPage(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	metrics := &fakeCatalogMetrics{}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: allRejectedCatalogSource{}, Clock: testutil.NewFakeClock(now),
		Metrics: metrics, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	if len(store.cursors) == 0 || store.cursors[0] != `{"phase":"revalidation"}` || metrics.skipped != 3 {
		t.Fatalf("cursors = %v, skipped = %d", store.cursors, metrics.skipped)
	}
}

func TestWorkerDoesNotWalkExcludedLibrary(t *testing.T) {
	now := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	source := &excludingCatalogSource{}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: source, Clock: testutil.NewFakeClock(now), Metrics: &fakeCatalogMetrics{},
		Logger: slog.New(slog.DiscardHandler), Exclusions: catalogExclusions{value: core.MediaServerExclusions{
			MediaServerID: catalogWorkerServerID, LibraryIDs: []string{"excluded"},
		}},
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err = worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	if !slices.Equal(source.walked, []string{"included"}) {
		t.Fatalf("walked libraries = %v, want [included]", source.walked)
	}
}

type excludingCatalogSource struct{ walked []string }

func (*excludingCatalogSource) Libraries(context.Context, string) ([]core.Library, error) {
	return []core.Library{{ID: "included", Name: "Included"}, {ID: "excluded", Name: "Excluded"}}, nil
}

func (s *excludingCatalogSource) CatalogItems(
	_ context.Context, _, libraryID string, start, _ int,
) (core.LibraryCatalogPage, error) {
	s.walked = append(s.walked, libraryID)
	return core.LibraryCatalogPage{StartIndex: start, Total: 0}, nil
}

func (*excludingCatalogSource) CatalogItemIDs(_ context.Context, _ string, itemIDs []string) (core.Listing[string], error) {
	return core.NewListing(itemIDs, nil), nil
}

type catalogExclusions struct{ value core.MediaServerExclusions }

func (e catalogExclusions) GetExclusions(context.Context, string) (core.MediaServerExclusions, error) {
	return e.value, nil
}

type changingCatalogExclusions struct {
	calls        int
	excludeAfter int
}

func (e *changingCatalogExclusions) GetExclusions(
	context.Context, string,
) (core.MediaServerExclusions, error) {
	e.calls++
	value := core.MediaServerExclusions{MediaServerID: catalogWorkerServerID}
	if e.calls > e.excludeAfter {
		value.LibraryIDs = []string{"library"}
	}
	return value, nil
}

type twoPageCatalogSource struct{ starts []int }

func (*twoPageCatalogSource) Libraries(context.Context, string) ([]core.Library, error) {
	return []core.Library{{ID: "library", Name: "Library"}}, nil
}

func (s *twoPageCatalogSource) CatalogItems(
	_ context.Context, _, libraryID string, start, _ int,
) (core.LibraryCatalogPage, error) {
	s.starts = append(s.starts, start)
	return core.LibraryCatalogPage{StartIndex: start, Total: 2, Items: []core.LibraryItem{{
		ItemID: fmt.Sprintf("item-%d", start), LibraryID: libraryID,
		ItemType: "Movie", Name: "Item", Genres: []string{},
	}}}, nil
}

func (*twoPageCatalogSource) CatalogItemIDs(
	_ context.Context, _ string, itemIDs []string,
) (core.Listing[string], error) {
	return core.NewListing(itemIDs, nil), nil
}

func TestWorkerStopsLibraryExcludedBetweenPages(t *testing.T) {
	now := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	source := &twoPageCatalogSource{}
	exclusions := &changingCatalogExclusions{excludeAfter: 2}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: source, Clock: testutil.NewFakeClock(now), Metrics: &fakeCatalogMetrics{},
		Logger: slog.New(slog.DiscardHandler), Exclusions: exclusions,
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err = worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	if !store.finished || !slices.Equal(source.starts, []int{0}) || len(store.committed) != 1 {
		t.Fatalf("excluded between pages = finished %t, starts %v, committed %d",
			store.finished, source.starts, len(store.committed))
	}
}

func TestWorkerResumesPastNewlyExcludedCursorLibrary(t *testing.T) {
	now := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	store.sync.Cursor = `{"library_id":"excluded","start":200}`
	source := &excludingCatalogSource{}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: source, Clock: testutil.NewFakeClock(now), Metrics: &fakeCatalogMetrics{},
		Logger: slog.New(slog.DiscardHandler), Exclusions: catalogExclusions{value: core.MediaServerExclusions{
			MediaServerID: catalogWorkerServerID, LibraryIDs: []string{"excluded"},
		}},
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err = worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	if !store.finished || !slices.Equal(source.walked, []string{"included"}) ||
		len(store.cursors) == 0 || store.cursors[0] != `{"library_id":"included"}` {
		t.Fatalf("excluded cursor resume = finished %t, walked %v, cursors %v",
			store.finished, source.walked, store.cursors)
	}
}

// The growth of a library starts with the first walk that read all of it, also when
// it is empty. A library that is left out, or left out halfway, was not read.
func TestWorkerRecordsLibrariesThatItReadToTheEnd(t *testing.T) {
	t.Parallel()
	excluded := core.MediaServerExclusions{MediaServerID: catalogWorkerServerID, LibraryIDs: []string{"excluded"}}
	for name, test := range map[string]struct {
		source     Source
		exclusions core.ExclusionReader
		want       []string
	}{
		"empty library, and one left out": {&excludingCatalogSource{}, catalogExclusions{value: excluded}, []string{"included"}},
		"two pages":                       {&twoPageCatalogSource{}, nil, []string{"library"}},
		"left out between two pages":      {&twoPageCatalogSource{}, &changingCatalogExclusions{excludeAfter: 2}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			now := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
			store := catalogWorkerStore(now)
			if err := walkRecordWorker(t, store, test.source, test.exclusions, now).runOnce(t.Context()); err != nil {
				t.Fatalf("runOnce: %v", err)
			}
			if !store.finished || !slices.Equal(store.walked, test.want) {
				t.Errorf("finished %t, libraries read = %v, want %v", store.finished, store.walked, test.want)
			}
		})
	}
}

// When the store cannot note the walk, the cursor must not leave the library.
func TestWorkerStopsWhenALibraryWalkIsNotRecorded(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	store.walkErr = core.ErrLibrarySyncLeaseLost
	err := walkRecordWorker(t, store, fakeCatalogSource{}, nil, now).runOnce(t.Context())
	if !errors.Is(err, core.ErrLibrarySyncLeaseLost) || store.finished || len(store.cursors) != 0 {
		t.Fatalf("walk = %v, finished %t, cursors %v", err, store.finished, store.cursors)
	}
}

func walkRecordWorker(
	t *testing.T, store *fakeCatalogStore, source Source, exclusions core.ExclusionReader, now time.Time,
) *Worker {
	t.Helper()
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: source, Clock: testutil.NewFakeClock(now), Metrics: &fakeCatalogMetrics{},
		Logger: slog.New(slog.DiscardHandler), Exclusions: exclusions,
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	return worker
}

func TestWorkerFailureDoesNotArchive(t *testing.T) {
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: fakeCatalogSource{err: errors.New("upstream unavailable")},
		Clock: testutil.NewFakeClock(now), Metrics: &fakeCatalogMetrics{},
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); err == nil || store.finished || store.failedWith == "" {
		t.Fatalf("failure = %v, finished %t, recorded %q", err, store.finished, store.failedWith)
	}
}

// Production: completion timed out rebuilding rollups and the sync stayed
// running, so nothing recorded the failure and no later pass could start over.
func TestWorkerRecordsFinishFailure(t *testing.T) {
	now := time.Date(2026, 11, 2, 19, 33, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	store.finishErr = errors.New("rebuild catalog rollups: timeout: context deadline exceeded")
	metrics := &fakeCatalogMetrics{}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: fakeCatalogSource{}, Clock: testutil.NewFakeClock(now), Metrics: metrics,
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); !errors.Is(err, store.finishErr) || store.failedWith == "" || store.finished {
		t.Fatalf("finish failure = %v, recorded %q, finished %t", err, store.failedWith, store.finished)
	}
}

func TestWorkerBoundsFinishByLeaseNotStoreStep(t *testing.T) {
	now := time.Date(2026, 11, 2, 19, 33, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	worker, err := NewWorker(WorkerConfig{
		Interval: time.Hour, StoreTimeout: time.Second, LeaseDuration: time.Minute,
	}, WorkerDependencies{
		Store: store, Source: fakeCatalogSource{}, Clock: testutil.NewFakeClock(now), Metrics: &fakeCatalogMetrics{},
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); err != nil || !store.finished {
		t.Fatalf("runOnce = %v, finished %t", err, store.finished)
	}
	if store.finishBudget <= 30*time.Second || store.finishBudget > time.Minute {
		t.Fatalf("finish budget = %s, want the one-minute lease", store.finishBudget)
	}
}

func TestWorkerResumesAtDurableCursor(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	store.sync.Cursor = `{"library_id":"library","start":200}`
	source := &recordingCatalogSource{}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: source, Clock: testutil.NewFakeClock(now), Metrics: &fakeCatalogMetrics{},
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	if len(source.starts) != 1 || source.starts[0] != 0 || !store.finished {
		t.Fatalf("resumed starts = %v, finished = %t", source.starts, store.finished)
	}
}

type cancelAfterCheckpointSource struct {
	cancel context.CancelFunc
	starts []int
}

func (*cancelAfterCheckpointSource) CatalogItemIDs(_ context.Context, _ string, itemIDs []string) (core.Listing[string], error) {
	return core.NewListing(itemIDs, nil), nil
}

func (*cancelAfterCheckpointSource) Libraries(context.Context, string) ([]core.Library, error) {
	return []core.Library{{ID: "library", Name: "Library"}}, nil
}

func (s *cancelAfterCheckpointSource) CatalogItems(
	ctx context.Context, _, libraryID string, start, _ int,
) (core.LibraryCatalogPage, error) {
	s.starts = append(s.starts, start)
	if start > 0 {
		s.cancel()
		return core.LibraryCatalogPage{}, ctx.Err()
	}
	return core.LibraryCatalogPage{StartIndex: 0, Total: core.CatalogPageSize + 1, Items: []core.LibraryItem{{
		ItemID: "checkpointed", LibraryID: libraryID, ItemType: "Episode", Name: "Checkpointed", Genres: []string{},
	}}}, nil
}

func TestWorkerShutdownAfterCheckpointLeavesLeaseRecoverable(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	ctx, cancel := context.WithCancel(t.Context())
	source := &cancelAfterCheckpointSource{cancel: cancel}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: source, Clock: testutil.NewFakeClock(now), Metrics: &fakeCatalogMetrics{},
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("runOnce = %v, want context cancellation", err)
	}
	if store.failedWith != "" || store.finished || store.cursor == "" || store.sync.StartedAt == nil {
		t.Fatalf("shutdown mutated recovery state: failed=%q finished=%t cursor=%q", store.failedWith, store.finished, store.cursor)
	}
}

func TestWorkerSortsAndDeduplicatesLibrariesBeforeResume(t *testing.T) {
	t.Parallel()
	libraries := []core.Library{{ID: "z"}, {ID: "a"}, {ID: "z"}, {ID: "m"}}
	got := orderedLibraries(libraries)
	if len(got) != 3 || got[0].ID != "a" || got[1].ID != "m" || got[2].ID != "z" {
		t.Fatalf("orderedLibraries = %+v", got)
	}
}

type reorderedRecoverySource struct{ starts []int }

func (*reorderedRecoverySource) CatalogItemIDs(_ context.Context, _ string, itemIDs []string) (core.Listing[string], error) {
	return core.NewListing(itemIDs, nil), nil
}

func (*reorderedRecoverySource) Libraries(context.Context, string) ([]core.Library, error) {
	return []core.Library{{ID: "library-z"}, {ID: "library-a"}, {ID: "library-z"}}, nil
}

func (s *reorderedRecoverySource) CatalogItems(
	_ context.Context, _, libraryID string, start, _ int,
) (core.LibraryCatalogPage, error) {
	s.starts = append(s.starts, start)
	items := []core.LibraryItem{
		{ItemID: "item-second", LibraryID: libraryID, ItemType: "Movie", Name: "Second", Genres: []string{}},
		{ItemID: "item-first", LibraryID: libraryID, ItemType: "Movie", Name: "First", Genres: []string{}},
	}
	return core.LibraryCatalogPage{StartIndex: start, Total: len(items), Items: items[start : start+1]}, nil
}

func TestWorkerRecoveryReplaysReorderedCurrentLibraryBeforeArchival(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	store := catalogWorkerStore(now)
	store.sync.Cursor = `{"library_id":"library-z","start":1}`
	source := &reorderedRecoverySource{}
	worker, err := NewWorker(WorkerConfig{Interval: time.Hour}, WorkerDependencies{
		Store: store, Source: source, Clock: testutil.NewFakeClock(now), Metrics: &fakeCatalogMetrics{},
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	if err := worker.runOnce(t.Context()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	if !store.finished || len(store.committed) != 2 || len(source.starts) != 2 || source.starts[0] != 0 {
		t.Fatalf("recovery = finished %t committed %d starts %v", store.finished, len(store.committed), source.starts)
	}
}

func catalogWorkerStore(now time.Time) *fakeCatalogStore {
	expires := now.Add(time.Minute)
	return &fakeCatalogStore{sync: core.LibrarySync{
		MediaServerID: catalogWorkerServerID, State: core.LibrarySyncRunning,
		LeaseToken: "lease", LeaseExpiresAt: &expires, StartedAt: &now,
	}}
}
