package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// NewWatchDeletionStore returns the history-deletion store for the configured engine.
func NewWatchDeletionStore(pool *sql.DB, driver config.Driver) (core.WatchDeletionStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("build watch deletion store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return &sqliteWatchDeletionStore{pool: pool}, nil
	case config.DriverPostgres:
		return &postgresWatchDeletionStore{pool: pool}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

type deletableWatch struct {
	id, serverID, userID, itemID string
	state                        core.WatchState
	source                       core.WatchSource
	endedAt                      *time.Time
}

// activeAfter reports whether the collector may still write this watch.
func (w deletableWatch) activeAfter(limit time.Time) bool {
	if w.source == core.WatchSourceImport {
		return false
	}
	return w.state != core.WatchStopped || w.endedAt == nil || !w.endedAt.Before(limit)
}

// watchDeletionTx is one engine's open transaction.
type watchDeletionTx interface {
	find(ctx context.Context, id string) (deletableWatch, error)
	lock(ctx context.Context, keys []string) error
	remove(ctx context.Context, id string, now time.Time) (bool, error)
	rollups() catalogRollupQueries
}

func deleteWatches(
	ctx context.Context, tx watchDeletionTx, deletion core.WatchDeletion,
) (core.WatchDeletionResult, error) {
	result, finished, err := sortDeletions(ctx, tx, deletion)
	if err != nil {
		return result, err
	}
	// The same locks as imports take, so none can slip a copy in between.
	keys := make([]string, 0, len(finished))
	for _, watch := range finished {
		keys = append(keys, watchDedupKey(watch.serverID, watch.userID, watch.itemID))
	}
	slices.Sort(keys)
	if err = tx.lock(ctx, slices.Compact(keys)); err != nil {
		return result, playbackStoreError("lock watch deduplication key", err)
	}
	changed := make([]catalogRollupKey, 0, len(finished))
	for _, watch := range finished {
		removed, removeErr := tx.remove(ctx, watch.id, deletion.Now)
		if removeErr != nil {
			return result, playbackStoreError("delete watch", removeErr)
		}
		if !removed {
			result.Missing = append(result.Missing, watch.id)
			continue
		}
		result.Deleted = append(result.Deleted, core.DeletedWatch{ID: watch.id, MediaServerID: watch.serverID})
		changed = append(changed, catalogRollupKey{watch.serverID, watch.itemID})
	}
	// Last, after the deduplication locks: the order imports and the collector
	// use, so none of them can wait for each other in a circle.
	if err = refreshCatalogRollups(ctx, tx.rollups(), changed); err != nil {
		return result, playbackStoreError("refresh catalog rollups", err)
	}
	return result, nil
}

func sortDeletions(
	ctx context.Context, tx watchDeletionTx, deletion core.WatchDeletion,
) (core.WatchDeletionResult, []deletableWatch, error) {
	var result core.WatchDeletionResult
	finished := make([]deletableWatch, 0, len(deletion.WatchIDs))
	for _, id := range deletion.WatchIDs {
		watch, err := tx.find(ctx, id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			result.Missing = append(result.Missing, id)
		case err != nil:
			return result, nil, playbackStoreError("find watch for deletion", err)
		case watch.activeAfter(deletion.ActiveAfter):
			result.Active = append(result.Active, id)
		default:
			finished = append(finished, watch)
		}
	}
	return result, finished, nil
}

// deletedLookup reads the tombstones of one media server.
type deletedLookup struct {
	plays  func() ([]storedPlay, error) // of the same person and item
	record func(source core.ImportSource, recordID string) (bool, error)
	origin func(source core.ImportSource, originID string) (bool, error)
	watch  func(watchID string) (bool, error)
}

// importWasDeleted reports whether an operator deleted the play this record
// describes, under whichever identity it was known.
func importWasDeleted(batch core.ImportBatch, record core.ImportedWatch, lookup deletedLookup) (bool, error) {
	plays, err := lookup.plays()
	if err != nil {
		return false, importStoreError("list deleted watches", err)
	}
	if deletedPlay(batch, record, plays) {
		return true, nil
	}
	checks := []func() (bool, error){
		func() (bool, error) { return lookup.record(batch.Source, record.RecordID) },
	}
	switch batch.Source {
	case core.ImportSourceStatisticsBackup:
		if record.OriginRecordID != "" {
			checks = append(checks, func() (bool, error) {
				return lookup.record(core.ImportSourcePlaybackReporting, record.OriginRecordID)
			})
		}
	case core.ImportSourcePlaybackReporting:
		checks = append(checks, func() (bool, error) {
			return lookup.origin(core.ImportSourceStatisticsBackup, record.RecordID)
		})
	case core.ImportSourceBloomExport:
		checks = append(checks, func() (bool, error) { return lookup.watch(record.RecordID) })
	case core.ImportSourceJellyfinUserData:
	}
	for _, check := range checks {
		if deleted, err := check(); deleted || err != nil {
			return deleted, importStoreError("find deleted watch", err)
		}
	}
	return false, nil
}

// deletedPlay compares the record with the deleted plays of the same person and item.
func deletedPlay(batch core.ImportBatch, record core.ImportedWatch, plays []storedPlay) bool {
	identity := recordIdentity(batch.Source, record)
	if batch.Source == core.ImportSourceJellyfinUserData || identity.playedMark() {
		return len(plays) > 0 // A played mark only repeats what other sources said about the item.
	}
	return slices.ContainsFunc(plays, func(play storedPlay) bool {
		apart := identity.facts.started.Sub(play.facts.started).Abs()
		return apart <= batch.ResumeWindow || identity.sharesRecord(play.identity())
	})
}
