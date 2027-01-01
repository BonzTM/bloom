package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	defaultStoreTimeout = 5 * time.Second
	// defaultLease covers the slowest steps between two renewals: the renewal, one
	// call to the media server, and the three store calls that follow it.
	defaultLease      = core.MaxBackgroundMediaCall + 5*defaultStoreTimeout
	maxServersPerPass = 1000
	// catalogCommitChunk bounds the items one store transaction writes. Each
	// item rewrites every catalog index, so a full page can outlast the store
	// deadline on a slow database while a chunk stays well inside it.
	catalogCommitChunk = 50
)

// Source supplies libraries and bounded item pages through a registered adapter.
type Source interface {
	Libraries(context.Context, string) ([]core.Library, error)
	CatalogItems(context.Context, string, string, int, int) (core.LibraryCatalogPage, error)
	CatalogItemIDs(context.Context, string, []string) (core.Listing[string], error)
}

// Metrics observes finite catalog sync outcomes.
type Metrics interface {
	ObserveLibraryCatalogSync(outcome string, seconds float64)
	AddLibraryCatalogItems(count int64)
	AddLibraryCatalogArchived(count int64)
	AddLibraryCatalogSkipped(count int64)
	SetLibraryCatalogRunning(count int)
}

// WorkerConfig bounds scheduling, persistence, and lease ownership.
type WorkerConfig struct {
	Interval, StoreTimeout, LeaseDuration time.Duration
}

// WorkerDependencies contains the worker's explicit boundaries.
type WorkerDependencies struct {
	Store      core.LibraryCatalogStore
	Source     Source
	Clock      core.Clock
	Metrics    Metrics
	Logger     *slog.Logger
	Wake       <-chan struct{}
	Wait       func(context.Context, time.Duration, <-chan struct{}) error
	Exclusions core.ExclusionReader
}

// Worker performs resumable full catalog walks.
type Worker struct {
	config WorkerConfig
	deps   WorkerDependencies
}

// NewWorker validates and constructs a catalog worker.
func NewWorker(config WorkerConfig, deps WorkerDependencies) (*Worker, error) {
	if config.StoreTimeout == 0 {
		config.StoreTimeout = defaultStoreTimeout
	}
	if config.LeaseDuration == 0 {
		config.LeaseDuration = defaultLease
	}
	if config.Interval < 5*time.Minute || config.Interval > 24*time.Hour || config.StoreTimeout <= 0 ||
		config.StoreTimeout > 30*time.Second || config.LeaseDuration <= config.StoreTimeout*2 || deps.Store == nil ||
		deps.Source == nil || deps.Clock == nil || deps.Metrics == nil || deps.Logger == nil {
		return nil, core.ErrInvalidArgument
	}
	if deps.Wait == nil {
		deps.Wait = waitWorker
	}
	return &Worker{config: config, deps: deps}, nil
}

// Run processes due servers until cancellation.
func (w *Worker) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		if err := w.runOnce(ctx); err != nil && ctx.Err() == nil {
			w.deps.Logger.WarnContext(ctx, "library catalog sync pass failed", "error", err)
		}
		if ctx.Err() != nil {
			break
		}
		if err := w.deps.Wait(ctx, w.config.Interval, w.deps.Wake); err != nil {
			if ctx.Err() != nil {
				break
			}
			return fmt.Errorf("wait for library catalog sync: %w", err)
		}
	}
	return cleanWorkerShutdown()
}

func cleanWorkerShutdown() error { return nil }

func (w *Worker) runOnce(ctx context.Context) error {
	var result error
	for range maxServersPerPass {
		sync, err := w.claim(ctx)
		if errors.Is(err, core.ErrNotFound) {
			break
		}
		if err != nil {
			return errors.Join(result, err)
		}
		if err := w.walk(ctx, sync); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

func (w *Worker) claim(ctx context.Context) (core.LibrarySync, error) {
	now := core.NormalizeTime(w.deps.Clock.Now())
	token, err := core.NewID()
	if err != nil {
		return core.LibrarySync{}, fmt.Errorf("create library sync lease: %w", err)
	}
	storeCtx, cancel := context.WithTimeout(ctx, w.config.StoreTimeout)
	defer cancel()
	return w.deps.Store.ClaimLibrarySync(storeCtx, core.LibrarySyncLease{
		Token: token, ExpiresAt: now.Add(w.config.LeaseDuration),
	}, now, now.Add(-w.config.Interval))
}

func (w *Worker) walk(ctx context.Context, sync core.LibrarySync) error {
	started := time.Now()
	w.deps.Metrics.SetLibraryCatalogRunning(1)
	defer w.deps.Metrics.SetLibraryCatalogRunning(0)
	cursor, err := decodeCursor(sync.Cursor)
	if err == nil && cursor.Phase != syncPhaseRevalidation {
		var libraries []core.Library
		err = w.whileBusy(ctx, &sync, func(ctx context.Context) (callErr error) {
			libraries, callErr = w.deps.Source.Libraries(ctx, sync.MediaServerID)
			return callErr
		})
		if err == nil {
			libraries = orderedLibraries(libraries)
			err = w.walkLibraries(ctx, &sync, libraries)
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		w.deps.Metrics.ObserveLibraryCatalogSync("failed", time.Since(started).Seconds())
		return w.fail(ctx, sync, err)
	}
	finished, err := w.finish(ctx, sync)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		w.deps.Metrics.ObserveLibraryCatalogSync("failed", time.Since(started).Seconds())
		return w.fail(ctx, sync, err)
	}
	w.deps.Metrics.AddLibraryCatalogArchived(finished.Archived)
	w.deps.Metrics.ObserveLibraryCatalogSync("completed", time.Since(started).Seconds())
	return nil
}

func (w *Worker) walkLibraries(ctx context.Context, sync *core.LibrarySync, libraries []core.Library) error {
	if len(libraries) > core.MaxMediaServerLibraries {
		return errors.New("library count exceeds bound")
	}
	cursor, err := decodeCursor(sync.Cursor)
	if err != nil {
		return err
	}
	index, err := cursorLibraryIndex(cursor, libraries)
	if err != nil {
		return err
	}
	for index < len(libraries) {
		index, err = w.walkLibrary(ctx, sync, libraries[index], 0, libraries, index)
		if err != nil {
			return err
		}
	}
	return nil
}

// whileBusy makes one call to the media server, and repeats it while Bloom is at its
// own limit of calls. The sync stays owned, and its progress stays where it is.
func (w *Worker) whileBusy(ctx context.Context, sync *core.LibrarySync, call func(context.Context) error) error {
	if err := w.keepSync(ctx, sync); err != nil {
		return err
	}
	return core.MediaBusyRetry{
		Wait:  func(ctx context.Context, pause time.Duration) error { return w.deps.Wait(ctx, pause, nil) },
		Renew: func(ctx context.Context) error { return w.renewLease(ctx, sync) },
	}.Do(ctx, call)
}

func (w *Worker) renewLease(ctx context.Context, sync *core.LibrarySync) error {
	cursor, err := decodeCursor(sync.Cursor)
	if err != nil {
		return err
	}
	return w.commitPage(ctx, sync, "", nil, cursor)
}

// keepSync renews a lease that could end before the steps that follow: one call to
// the media server, which can wait for its place, and the store calls after it.
func (w *Worker) keepSync(ctx context.Context, sync *core.LibrarySync) error {
	needed := core.MaxBackgroundMediaCall + 4*w.config.StoreTimeout
	if sync.LeaseExpiresAt != nil && sync.LeaseExpiresAt.Sub(w.deps.Clock.Now()) >= needed {
		return nil
	}
	return w.renewLease(ctx, sync)
}

func orderedLibraries(libraries []core.Library) []core.Library {
	ordered := slices.Clone(libraries)
	slices.SortFunc(ordered, func(left, right core.Library) int { return strings.Compare(left.ID, right.ID) })
	return slices.CompactFunc(ordered, func(left, right core.Library) bool { return left.ID == right.ID })
}

func (w *Worker) walkLibrary(
	ctx context.Context, sync *core.LibrarySync, library core.Library, start int, libraries []core.Library, libraryIndex int,
) (int, error) {
	for pageNumber := start / core.CatalogPageSize; pageNumber < core.MaxCatalogPagesPerLibrary; pageNumber++ {
		nextIndex, excluded, err := w.stopExcludedLibrary(ctx, sync, libraries, libraryIndex)
		if err != nil || excluded {
			return nextIndex, err
		}
		var page core.LibraryCatalogPage
		err = w.whileBusy(ctx, sync, func(ctx context.Context) (callErr error) {
			page, callErr = w.deps.Source.CatalogItems(ctx, sync.MediaServerID, library.ID, start, core.CatalogPageSize)
			return callErr
		})
		if err != nil {
			return libraryIndex, err
		}
		err = validatePage(page, start)
		if err != nil {
			return libraryIndex, err
		}
		w.reportRejected(sync.MediaServerID, library.ID, page.Rejected)
		next := start + page.Consumed()
		nextIndex, excluded, err = w.stopExcludedLibrary(ctx, sync, libraries, libraryIndex)
		if err != nil || excluded {
			return nextIndex, err
		}
		if next >= page.Total {
			if err := w.recordWalk(ctx, *sync, library.ID); err != nil {
				return libraryIndex, err
			}
		}
		if err := w.commitChunks(ctx, sync, libraries, libraryIndex, start, page); err != nil {
			return libraryIndex, err
		}
		if next >= page.Total {
			return libraryIndex + 1, nil
		}
		start = next
	}
	return libraryIndex, errors.New("library page bound exceeded")
}

// recordWalk notes a library that is read to its end, before the cursor leaves it.
// An empty library stores no item, so nothing else says that it was read.
func (w *Worker) recordWalk(ctx context.Context, sync core.LibrarySync, libraryID string) error {
	storeCtx, cancel := context.WithTimeout(ctx, w.config.StoreTimeout)
	defer cancel()
	return w.deps.Store.RecordLibraryWalk(storeCtx, sync, libraryID)
}

func (w *Worker) stopExcludedLibrary(
	ctx context.Context, sync *core.LibrarySync, libraries []core.Library, index int,
) (int, bool, error) {
	cursor, next, excluded, err := w.excludedLibraryCursor(ctx, sync.MediaServerID, libraries, index)
	if err != nil || !excluded {
		return index, false, err
	}
	err = w.commitPage(ctx, sync, libraries[index].ID, nil, cursor)
	return next, true, err
}

func (w *Worker) excludedLibraryCursor(
	ctx context.Context, serverID string, libraries []core.Library, index int,
) (syncCursor, int, bool, error) {
	if w.deps.Exclusions == nil {
		return syncCursor{}, index, false, nil
	}
	exclusions, err := w.deps.Exclusions.GetExclusions(ctx, serverID)
	if err != nil {
		return syncCursor{}, index, false, fmt.Errorf("load catalog exclusions: %w", err)
	}
	if !exclusions.ExcludesLibrary(libraries[index].ID) {
		return syncCursor{}, index, false, nil
	}
	next := nextVisibleLibrary(exclusions, libraries, index+1)
	if next < len(libraries) {
		return syncCursor{LibraryID: libraries[next].ID}, next, true, nil
	}
	return syncCursor{Phase: syncPhaseRevalidation}, next, true, nil
}

func nextVisibleLibrary(exclusions core.MediaServerExclusions, libraries []core.Library, start int) int {
	for index := start; index < len(libraries); index++ {
		if !exclusions.ExcludesLibrary(libraries[index].ID) {
			return index
		}
	}
	return len(libraries)
}

// commitChunks persists one page in bounded transactions, each checkpointing
// the cursor just past its last item.
func (w *Worker) commitChunks(
	ctx context.Context, sync *core.LibrarySync, libraries []core.Library, libraryIndex, start int,
	page core.LibraryCatalogPage,
) error {
	libraryID := libraries[libraryIndex].ID
	if len(page.Items) == 0 {
		return w.commitPage(ctx, sync, libraryID, nil, nextCursor(libraries, libraryIndex, start+page.Consumed(), page.Total))
	}
	for offset := 0; offset < len(page.Items); offset += catalogCommitChunk {
		end := min(offset+catalogCommitChunk, len(page.Items))
		cursor := nextCursor(libraries, libraryIndex, chunkCursorStart(page, start, end), page.Total)
		if err := w.commitPage(ctx, sync, libraryID, page.Items[offset:end], cursor); err != nil {
			return err
		}
	}
	return nil
}

// chunkCursorStart is the upstream position to resume from after the chunk
// ending at item offset end. Rejected items are absent from Items, so an inner
// chunk's offset can trail its real position; resuming there only replays
// idempotent upserts. The last chunk resumes past the whole page.
func chunkCursorStart(page core.LibraryCatalogPage, start, end int) int {
	if end == len(page.Items) {
		return start + page.Consumed()
	}
	return start + end
}

// reportRejected logs each item Bloom skipped, with why, so the operator can
// fix it on the media server; one bad item never stops the walk.
func (w *Worker) reportRejected(serverID, libraryID string, rejected []core.LibraryItemRejection) {
	for _, item := range rejected {
		w.deps.Logger.Warn("library catalog item skipped", "media_server_id", serverID, "library_id", libraryID,
			"item_id", item.ItemID, "item_type", item.ItemType, "name", strconv.QuoteToASCII(item.Name),
			"series_name", strconv.QuoteToASCII(item.SeriesName), "reason", item.Reason)
	}
	w.deps.Metrics.AddLibraryCatalogSkipped(int64(len(rejected)))
}

func (w *Worker) commitPage(
	ctx context.Context, sync *core.LibrarySync, libraryID string, items []core.LibraryItem, cursor syncCursor,
) error {
	now := core.NormalizeTime(w.deps.Clock.Now())
	for index := range items {
		items[index].MediaServerID = sync.MediaServerID
		items[index].LibraryID = libraryID
		items[index].Archived = false
		items[index].FirstSeenAt, items[index].LastSeenAt, items[index].UpdatedAt = *sync.StartedAt, now, now
	}
	encoded, err := encodeCursor(cursor)
	if err != nil {
		return err
	}
	expires := now.Add(w.config.LeaseDuration)
	sync.LeaseExpiresAt = &expires
	storeCtx, cancel := context.WithTimeout(ctx, w.config.StoreTimeout)
	updated, err := w.deps.Store.CommitLibrarySyncPage(storeCtx, *sync, items, encoded, now)
	cancel()
	if err != nil {
		return err
	}
	*sync = updated
	w.deps.Metrics.AddLibraryCatalogItems(int64(len(items)))
	return nil
}

func (w *Worker) finish(ctx context.Context, sync core.LibrarySync) (core.LibrarySync, error) {
	updated, err := w.revalidateMissing(ctx, sync)
	if err != nil {
		return core.LibrarySync{}, err
	}
	now := core.NormalizeTime(w.deps.Clock.Now())
	// Completion rebuilds every watched item's rollup in one transaction, so
	// its cost grows with watch history rather than with one chunk. The lease
	// the last revalidation checkpoint renewed bounds it instead, without the time of
	// that checkpoint and of the last look for missing items.
	storeCtx, cancel := context.WithTimeout(ctx, w.config.LeaseDuration-2*w.config.StoreTimeout)
	defer cancel()
	return w.deps.Store.FinishLibrarySync(storeCtx, updated, now)
}

func (w *Worker) revalidateMissing(ctx context.Context, sync core.LibrarySync) (core.LibrarySync, error) {
	cursor, err := decodeCursor(sync.Cursor)
	if err != nil {
		return sync, err
	}
	if cursor.Phase != syncPhaseRevalidation {
		sync, err = w.checkpointRevalidation(ctx, sync, nil, "")
		if err != nil {
			return sync, err
		}
		cursor = syncCursor{Phase: syncPhaseRevalidation}
	}
	after := cursor.AfterItemID
	for range core.MaxCatalogPagesPerLibrary {
		ids, err := w.missingIDs(ctx, sync, after)
		if err != nil || len(ids) == 0 {
			return sync, err
		}
		var present core.Listing[string]
		err = w.whileBusy(ctx, &sync, func(ctx context.Context) (callErr error) {
			present, callErr = w.deps.Source.CatalogItemIDs(ctx, sync.MediaServerID, ids)
			return callErr
		})
		if err != nil {
			return sync, err
		}
		absent := absentCatalogIDs(ids, present)
		after = ids[len(ids)-1]
		sync, err = w.checkpointRevalidation(ctx, sync, absent, after)
		if err != nil {
			return sync, err
		}
	}
	return sync, errors.New("catalog archival revalidation bound exceeded")
}

func (w *Worker) missingIDs(ctx context.Context, sync core.LibrarySync, after string) ([]string, error) {
	storeCtx, cancel := context.WithTimeout(ctx, w.config.StoreTimeout)
	defer cancel()
	return w.deps.Store.ListLibrarySyncMissingIDs(storeCtx, sync, after, core.CatalogUserDataBatchSize)
}

func (w *Worker) checkpointRevalidation(
	ctx context.Context, sync core.LibrarySync, ids []string, after string,
) (core.LibrarySync, error) {
	now := core.NormalizeTime(w.deps.Clock.Now())
	expires := now.Add(w.config.LeaseDuration)
	sync.LeaseExpiresAt = &expires
	cursor, err := encodeCursor(syncCursor{Phase: syncPhaseRevalidation, AfterItemID: after})
	if err != nil {
		return core.LibrarySync{}, err
	}
	storeCtx, cancel := context.WithTimeout(ctx, w.config.StoreTimeout)
	defer cancel()
	return w.deps.Store.CommitLibrarySyncArchives(storeCtx, sync, ids, cursor, now)
}

// absentCatalogIDs returns the items that are proven gone. An incomplete answer proves
// nothing, and the next sync asks again.
func absentCatalogIDs(requested []string, listing core.Listing[string]) []string {
	if !listing.Complete() {
		return nil
	}
	present := listing.Present()
	found := make(map[string]struct{}, len(present))
	for _, id := range present {
		found[id] = struct{}{}
	}
	absent := make([]string, 0, len(requested)-len(present))
	for _, id := range requested {
		if _, ok := found[id]; !ok {
			absent = append(absent, id)
		}
	}
	return absent
}

func (w *Worker) fail(ctx context.Context, sync core.LibrarySync, cause error) error {
	w.deps.Logger.ErrorContext(ctx, "library catalog sync failed", "media_server_id", sync.MediaServerID, "error", cause)
	now := core.NormalizeTime(w.deps.Clock.Now())
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.config.StoreTimeout)
	defer cancel()
	recordErr := w.deps.Store.FailLibrarySync(storeCtx, sync, "catalog sync failed; see server logs", now)
	return errors.Join(cause, recordErr)
}

type syncCursor struct {
	Phase       string `json:"phase,omitempty"`
	LibraryID   string `json:"library_id,omitempty"`
	AfterItemID string `json:"after_item_id,omitempty"`
	Start       int    `json:"start,omitempty"`
}

const syncPhaseRevalidation = "revalidation"

func decodeCursor(value string) (syncCursor, error) {
	if value == "" {
		return syncCursor{}, nil
	}
	var cursor syncCursor
	if len(value) > core.MaxCatalogCursorBytes || json.Unmarshal([]byte(value), &cursor) != nil ||
		!validSyncCursor(cursor) || cursor.Start < 0 ||
		cursor.Start > core.MaxCatalogPagesPerLibrary*core.CatalogPageSize {
		return syncCursor{}, errors.New("library sync cursor is invalid")
	}
	return cursor, nil
}

func encodeCursor(cursor syncCursor) (string, error) {
	if cursor == (syncCursor{}) {
		return "", nil
	}
	encoded, err := json.Marshal(cursor)
	if err != nil || len(encoded) > core.MaxCatalogCursorBytes {
		return "", errors.New("library sync cursor exceeds bound")
	}
	return string(encoded), nil
}

func validSyncCursor(cursor syncCursor) bool {
	switch cursor.Phase {
	case "":
		return core.ValidLibraryID(cursor.LibraryID) && cursor.AfterItemID == ""
	case syncPhaseRevalidation:
		return cursor.LibraryID == "" && cursor.Start == 0 &&
			(cursor.AfterItemID == "" || core.ValidCatalogID(cursor.AfterItemID))
	default:
		return false
	}
}

func cursorLibraryIndex(cursor syncCursor, libraries []core.Library) (int, error) {
	if cursor.LibraryID == "" {
		return 0, nil
	}
	for index, library := range libraries {
		if library.ID == cursor.LibraryID {
			return index, nil
		}
	}
	return 0, errors.New("library sync cursor library is no longer available")
}

func nextCursor(libraries []core.Library, index, next, total int) syncCursor {
	if next < total {
		return syncCursor{LibraryID: libraries[index].ID, Start: next}
	}
	if index+1 < len(libraries) {
		return syncCursor{LibraryID: libraries[index+1].ID}
	}
	return syncCursor{Phase: syncPhaseRevalidation}
}

func validatePage(page core.LibraryCatalogPage, start int) error {
	consumed := page.Consumed()
	if page.StartIndex != start || page.Total < 0 || page.Total > core.MaxCatalogPagesPerLibrary*core.CatalogPageSize ||
		consumed > core.CatalogPageSize || start+consumed > page.Total || (consumed == 0 && start < page.Total) {
		return errors.New("catalog page metadata is invalid")
	}
	for _, item := range page.Items {
		if !item.ValidUpstream() {
			return errors.New("catalog page item is invalid")
		}
	}
	return nil
}

func waitWorker(ctx context.Context, duration time.Duration, wake <-chan struct{}) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	case <-wake:
		return nil
	}
}
