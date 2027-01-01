package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteUserLocks struct{ q *sqlite.Queries }

var _ core.MediaUserLockStore = (*sqliteUserLocks)(nil)

func newSqliteUserLocks(pool *sql.DB) *sqliteUserLocks {
	return &sqliteUserLocks{q: sqliteQueries(pool)}
}

func (s *sqliteUserLocks) AcquireMediaUserLock(ctx context.Context, lock core.MediaUserLock, at time.Time) (bool, error) {
	if err := lock.Validate(at); err != nil {
		return false, fmt.Errorf("acquire media user lock: %w", err)
	}
	rows, err := s.q.AcquireMediaUserLock(ctx, sqlite.AcquireMediaUserLockParams{
		MediaServerID: lock.MediaServerID, MediaUserID: lock.MediaUserID, Token: lock.Token,
		ExpiresAt: formatSQLiteTime(lock.ExpiresAt), AcquiredAt: formatSQLiteTime(at),
	})
	if isSQLiteBusy(err) {
		return false, nil
	}
	return rows == 1 && err == nil, wrapDB("acquire media user lock", sqliteServerError(ctx, s.q, lock.MediaServerID, err))
}

func (s *sqliteUserLocks) ReleaseMediaUserLock(ctx context.Context, lock core.MediaUserLock) error {
	return wrapDB("release media user lock", s.q.ReleaseMediaUserLock(ctx, sqlite.ReleaseMediaUserLockParams{
		MediaServerID: lock.MediaServerID, MediaUserID: lock.MediaUserID, Token: lock.Token,
	}))
}
