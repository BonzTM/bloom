package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresUserLocks struct{ q *postgres.Queries }

var _ core.MediaUserLockStore = (*postgresUserLocks)(nil)

func newPostgresUserLocks(pool *sql.DB) *postgresUserLocks {
	return &postgresUserLocks{q: postgres.New(pool)}
}

func (s *postgresUserLocks) AcquireMediaUserLock(ctx context.Context, lock core.MediaUserLock, at time.Time) (bool, error) {
	if err := lock.Validate(at); err != nil {
		return false, fmt.Errorf("acquire media user lock: %w", err)
	}
	rows, err := s.q.AcquireMediaUserLock(ctx, postgres.AcquireMediaUserLockParams{
		MediaServerID: lock.MediaServerID, MediaUserID: lock.MediaUserID, Token: lock.Token,
		ExpiresAt: core.NormalizeTime(lock.ExpiresAt), AcquiredAt: core.NormalizeTime(at),
	})
	return rows == 1 && err == nil, wrapDB("acquire media user lock", postgresServerError(err))
}

func (s *postgresUserLocks) ReleaseMediaUserLock(ctx context.Context, lock core.MediaUserLock) error {
	return wrapDB("release media user lock", s.q.ReleaseMediaUserLock(ctx, postgres.ReleaseMediaUserLockParams{
		MediaServerID: lock.MediaServerID, MediaUserID: lock.MediaUserID, Token: lock.Token,
	}))
}
