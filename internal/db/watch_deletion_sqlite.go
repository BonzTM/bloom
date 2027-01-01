package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteWatchDeletionStore struct{ pool *sql.DB }

func (s *sqliteWatchDeletionStore) DeleteWatches(
	ctx context.Context, deletion core.WatchDeletion,
) (result core.WatchDeletionResult, _ error) {
	if !deletion.Valid() {
		return result, fmt.Errorf("delete watches: %w", core.ErrInvalidArgument)
	}
	err := withSQLiteWriteTransaction(ctx, s.pool, func(conn *sql.Conn) error {
		var deleteErr error
		result, deleteErr = deleteWatches(ctx, sqliteWatchDeletionTx{q: sqlite.New(conn)}, deletion)
		return deleteErr
	})
	if err != nil {
		return core.WatchDeletionResult{}, playbackStoreError("delete watches", err)
	}
	return result, nil
}

type sqliteWatchDeletionTx struct{ q *sqlite.Queries }

func (t sqliteWatchDeletionTx) find(ctx context.Context, id string) (deletableWatch, error) {
	row, err := t.q.GetWatchForDeletion(ctx, id)
	if err != nil {
		return deletableWatch{}, err
	}
	ended, err := sqliteOptionalTime(row.EndedAt)
	if err != nil {
		return deletableWatch{}, err
	}
	return deletableWatch{
		id: id, serverID: row.MediaServerID, userID: row.MediaUserID, itemID: row.ItemID,
		state: core.WatchState(row.State), source: core.WatchSource(row.Source), endedAt: ended,
	}, nil
}

func (t sqliteWatchDeletionTx) lock(context.Context, []string, []string) error {
	return nil // SQLite has one writer at a time.
}

func (t sqliteWatchDeletionTx) remove(ctx context.Context, id string, now time.Time) (bool, error) {
	err := t.q.RecordDeletedWatch(ctx, sqlite.RecordDeletedWatchParams{ID: id, DeletedAt: formatSQLiteTime(now)})
	if err != nil {
		return false, err
	}
	rows, err := t.q.DeleteWatch(ctx, id)
	return rows == 1, err
}

func (t sqliteWatchDeletionTx) rollups() catalogRollupQueries { return sqliteCatalogRollups(t) }

func sqliteDeletedLookup(
	ctx context.Context, q *sqlite.Queries, serverID string, record core.ImportedWatch,
) deletedLookup {
	return deletedLookup{
		plays: func() ([]storedPlay, error) {
			return sqliteDeletedPlays(ctx, q, serverID, newPlayKey(record.MediaUserID, record.ItemID))
		},
		record: func(source core.ImportSource, recordID string) (bool, error) {
			return q.FindDeletedRecord(ctx, sqlite.FindDeletedRecordParams{
				MediaServerID: serverID, ImportSource: source.Stored(), ImportRecordID: recordID,
				MediaUserID: record.MediaUserID,
			})
		},
		origin: func(source core.ImportSource, originID string) (bool, error) {
			return q.FindDeletedOrigin(ctx, sqlite.FindDeletedOriginParams{
				MediaServerID: serverID, ImportSource: source.Stored(), ImportOriginRecordID: originID,
			})
		},
		watch: func(watchID string) (bool, error) {
			return q.DeletedWatchExists(ctx, sqlite.DeletedWatchExistsParams{WatchID: watchID, MediaServerID: serverID})
		},
	}
}

func sqliteDeletedPlays(ctx context.Context, q *sqlite.Queries, serverID string, key playKey) ([]storedPlay, error) {
	rows, err := q.ListDeletedPlays(ctx, sqlite.ListDeletedPlaysParams{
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
		started, err := parseSQLiteTime(row.StartedAt)
		if err != nil {
			return nil, err
		}
		plays = append(plays, storedPlay{
			id: row.WatchID, source: row.ImportSource, recordID: row.ImportRecordID, origin: row.ImportOriginRecordID,
			facts: playFacts{started: started},
		})
	}
	return plays, nil
}
