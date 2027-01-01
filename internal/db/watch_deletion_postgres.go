package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresWatchDeletionStore struct{ pool *sql.DB }

func (s *postgresWatchDeletionStore) DeleteWatches(
	ctx context.Context, deletion core.WatchDeletion,
) (result core.WatchDeletionResult, retErr error) {
	if !deletion.Valid() {
		return result, fmt.Errorf("delete watches: %w", core.ErrInvalidArgument)
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return result, playbackStoreError("begin watch deletion", err)
	}
	defer rollbackPlayback(tx, &retErr)
	result, err = deleteWatches(ctx, postgresWatchDeletionTx{q: postgres.New(tx)}, deletion)
	if err != nil {
		return core.WatchDeletionResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return core.WatchDeletionResult{}, playbackStoreError("commit watch deletion", err)
	}
	return result, nil
}

type postgresWatchDeletionTx struct{ q *postgres.Queries }

func (t postgresWatchDeletionTx) find(ctx context.Context, id string) (deletableWatch, error) {
	row, err := t.q.GetWatchForDeletion(ctx, id)
	if err != nil {
		return deletableWatch{}, err
	}
	ended := timeFromNull(row.EndedAt)
	return deletableWatch{
		id: id, serverID: row.MediaServerID, userID: row.MediaUserID, itemID: row.ItemID,
		state: core.WatchState(row.State), source: core.WatchSource(row.Source), endedAt: ended,
	}, nil
}

func (t postgresWatchDeletionTx) lock(ctx context.Context, serverIDs, keys []string) error {
	if err := lockPostgresServers(ctx, t.q, serverIDs...); err != nil {
		return err
	}
	for _, key := range keys {
		if err := t.q.LockWatchDedup(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

func (t postgresWatchDeletionTx) remove(ctx context.Context, id string, now time.Time) (bool, error) {
	err := t.q.RecordDeletedWatch(ctx, postgres.RecordDeletedWatchParams{ID: id, DeletedAt: now})
	if err != nil {
		return false, err
	}
	rows, err := t.q.DeleteWatch(ctx, id)
	return rows == 1, err
}

func (t postgresWatchDeletionTx) rollups() catalogRollupQueries { return postgresCatalogRollups(t) }

func postgresDeletedLookup(
	ctx context.Context, q *postgres.Queries, serverID string, record core.ImportedWatch,
) deletedLookup {
	return deletedLookup{
		plays: func() ([]storedPlay, error) {
			return postgresDeletedPlays(ctx, q, serverID, newPlayKey(record.MediaUserID, record.ItemID))
		},
		record: func(source core.ImportSource, recordID string) (bool, error) {
			return q.FindDeletedRecord(ctx, postgres.FindDeletedRecordParams{
				MediaServerID: serverID, ImportSource: source.Stored(), ImportRecordID: recordID,
				MediaUserID: record.MediaUserID,
			})
		},
		origin: func(source core.ImportSource, originID string) (bool, error) {
			return q.FindDeletedOrigin(ctx, postgres.FindDeletedOriginParams{
				MediaServerID: serverID, ImportSource: source.Stored(), ImportOriginRecordID: originID,
			})
		},
		watch: func(watchID string) (bool, error) {
			return q.DeletedWatchExists(ctx, postgres.DeletedWatchExistsParams{WatchID: watchID, MediaServerID: serverID})
		},
	}
}

func postgresDeletedPlays(ctx context.Context, q *postgres.Queries, serverID string, key playKey) ([]storedPlay, error) {
	rows, err := q.ListDeletedPlays(ctx, postgres.ListDeletedPlaysParams{
		MediaServerID: serverID, MediaUserID: key.user.asGiven, UserCompact: key.user.compact, UserHyphenated: key.user.hyphenated,
		UserUpperCompact: key.user.upperCompact, UserUpperHyphenated: key.user.upperHyphenated,
		ItemID: key.item.asGiven, ItemCompact: key.item.compact, ItemHyphenated: key.item.hyphenated,
		ItemUpperCompact: key.item.upperCompact, ItemUpperHyphenated: key.item.upperHyphenated,
	})
	if err != nil {
		return nil, err
	}
	plays := make([]storedPlay, 0, len(rows))
	for _, row := range rows {
		plays = append(plays, storedPlay{
			id: row.WatchID, source: row.ImportSource, recordID: row.ImportRecordID, origin: row.ImportOriginRecordID,
			facts: playFacts{started: core.NormalizeTime(row.StartedAt)},
		})
	}
	return plays, nil
}
