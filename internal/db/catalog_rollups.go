package db

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// catalogRollupKey names one catalog item whose watches changed.
type catalogRollupKey struct{ serverID, itemID string }

// catalogRollupQueries is the engine seam for incremental rollup rebuilds.
type catalogRollupQueries interface {
	lock(ctx context.Context, serverID string) error
	ancestors(ctx context.Context, key catalogRollupKey) (seasonID, seriesID string, err error)
	rebuild(ctx context.Context, key catalogRollupKey) error
}

// refreshCatalogRollups rebuilds the rollup of every changed item and of the
// season and series above it, each once. Call it last in the transaction that
// changed the watches: it takes the server's rollup lock until commit.
func refreshCatalogRollups(ctx context.Context, q catalogRollupQueries, changed []catalogRollupKey) error {
	changed = uniqueCatalogRollupKeys(changed)
	for index, key := range changed {
		if index > 0 && changed[index-1].serverID == key.serverID {
			continue
		}
		if err := q.lock(ctx, key.serverID); err != nil {
			return fmt.Errorf("lock catalog rollups: %w", err)
		}
	}
	targets, err := catalogRollupTargets(ctx, q, changed)
	if err != nil {
		return err
	}
	for _, target := range targets {
		if err := q.rebuild(ctx, target); err != nil {
			return fmt.Errorf("rebuild catalog item rollup: %w", err)
		}
	}
	return nil
}

func catalogRollupTargets(
	ctx context.Context, q catalogRollupQueries, changed []catalogRollupKey,
) ([]catalogRollupKey, error) {
	targets := make([]catalogRollupKey, 0, 3*len(changed))
	for _, key := range changed {
		seasonID, seriesID, err := q.ancestors(ctx, key)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("find catalog item ancestors: %w", err)
		}
		targets = append(targets, key)
		for _, ancestorID := range []string{seasonID, seriesID} {
			if ancestorID != "" {
				targets = append(targets, catalogRollupKey{key.serverID, ancestorID})
			}
		}
	}
	return uniqueCatalogRollupKeys(targets), nil
}

func uniqueCatalogRollupKeys(keys []catalogRollupKey) []catalogRollupKey {
	sorted := slices.Clone(keys)
	slices.SortFunc(sorted, func(left, right catalogRollupKey) int {
		return cmp.Or(cmp.Compare(left.serverID, right.serverID), cmp.Compare(left.itemID, right.itemID))
	})
	return slices.Compact(sorted)
}

func playbackRollupKeys(mutations []core.PlaybackMutation) []catalogRollupKey {
	keys := make([]catalogRollupKey, 0, len(mutations))
	for _, mutation := range mutations {
		keys = appendRollupKeys(keys, mutation.Watch.MediaServerID, mutation.Watch.ItemID)
	}
	return keys
}

func importRollupKeys(batch core.ImportBatch) []catalogRollupKey {
	keys := make([]catalogRollupKey, 0, len(batch.Records))
	for _, record := range batch.Records {
		keys = appendRollupKeys(keys, batch.MediaServerID, record.ItemID)
	}
	return keys
}

// appendRollupKeys adds the item in each spelling: a new watch can replace a played mark
// that has another one. An item outside the catalog is skipped later.
func appendRollupKeys(keys []catalogRollupKey, serverID, itemID string) []catalogRollupKey {
	for _, spelling := range spellingsOf(itemID).distinct() {
		keys = append(keys, catalogRollupKey{serverID, spelling})
	}
	return keys
}

type sqliteCatalogRollups struct{ q *sqlite.Queries }

// SQLite has one writer at a time, so the open write transaction is the lock.
func (sqliteCatalogRollups) lock(context.Context, string) error { return nil }

func (r sqliteCatalogRollups) ancestors(ctx context.Context, key catalogRollupKey) (string, string, error) {
	row, err := r.q.GetLibraryItemAncestors(ctx, sqlite.GetLibraryItemAncestorsParams{
		MediaServerID: key.serverID, ItemID: key.itemID,
	})
	return row.SeasonID, row.SeriesID, err
}

func (r sqliteCatalogRollups) rebuild(ctx context.Context, key catalogRollupKey) error {
	return r.q.RebuildLibraryItemRollup(ctx, sqlite.RebuildLibraryItemRollupParams{
		ServerKey: key.serverID, CatalogKey: key.itemID,
	})
}

func (r sqliteCatalogRollups) rebuildAll(ctx context.Context, serverID string) error {
	_, err := r.q.RebuildLibraryItemRollups(ctx, serverID)
	return err
}

type postgresCatalogRollups struct{ q *postgres.Queries }

// lock serializes rollup writers per server. Two sessions that watch different
// episodes update the same series; without the lock, the second writer would
// count from a snapshot that misses the first writer's watch.
func (r postgresCatalogRollups) lock(ctx context.Context, serverID string) error {
	return r.q.LockWatchDedup(ctx, "catalog-rollup:"+serverID)
}

func (r postgresCatalogRollups) ancestors(ctx context.Context, key catalogRollupKey) (string, string, error) {
	row, err := r.q.GetLibraryItemAncestors(ctx, postgres.GetLibraryItemAncestorsParams{
		MediaServerID: key.serverID, ItemID: key.itemID,
	})
	return row.SeasonID, row.SeriesID, err
}

func (r postgresCatalogRollups) rebuild(ctx context.Context, key catalogRollupKey) error {
	return r.q.RebuildLibraryItemRollup(ctx, postgres.RebuildLibraryItemRollupParams{
		ServerKey: key.serverID, CatalogKey: key.itemID,
	})
}

func (r postgresCatalogRollups) rebuildAll(ctx context.Context, serverID string) error {
	if err := r.lock(ctx, serverID); err != nil {
		return fmt.Errorf("lock catalog rollups: %w", err)
	}
	if err := r.q.PreferSetBasedPlans(ctx); err != nil {
		return fmt.Errorf("set catalog rollup plan: %w", err)
	}
	_, err := r.q.RebuildLibraryItemRollups(ctx, serverID)
	return err
}
