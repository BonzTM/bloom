package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqlitePasswordResets struct {
	pool *sql.DB
	q    *sqlite.Queries
}

var _ MediaUserPasswordResetStore = (*sqlitePasswordResets)(nil)

func newSQLitePasswordResets(pool *sql.DB) *sqlitePasswordResets {
	return &sqlitePasswordResets{pool: pool, q: sqlite.New(pool)}
}

func (s *sqlitePasswordResets) FindMediaUserPasswordReset(
	ctx context.Context, codeHash [sha256.Size]byte, at time.Time,
) (core.MediaUserPasswordReset, error) {
	return mapSQLitePasswordReset(s.q.FindMediaUserPasswordReset(ctx, sqlite.FindMediaUserPasswordResetParams{
		CodeHash: codeHash[:], At: formatSQLiteTime(at),
	}))
}

func (s *sqlitePasswordResets) ReplaceMediaUserPasswordReset(
	ctx context.Context, reset core.MediaUserPasswordReset, codeHash [sha256.Size]byte,
) error {
	params, err := s.params(reset, codeHash)
	if err != nil {
		return err
	}
	return withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		q := sqlite.New(tx)
		if err := q.DeleteExpiredMediaUserPasswordResets(ctx, params.CreatedAt); err != nil {
			return fmt.Errorf("delete expired media user password resets: %w", err)
		}
		return wrapDB("replace media user password reset", q.ReplaceMediaUserPasswordReset(ctx, params))
	})
}

func (s *sqlitePasswordResets) ConsumeMediaUserPasswordReset(
	ctx context.Context, codeHash [sha256.Size]byte, at time.Time,
) (core.MediaUserPasswordReset, error) {
	return mapSQLitePasswordReset(s.q.ConsumeMediaUserPasswordReset(ctx, sqlite.ConsumeMediaUserPasswordResetParams{
		CodeHash: codeHash[:], At: formatSQLiteTime(at),
	}))
}

func (s *sqlitePasswordResets) RestoreMediaUserPasswordReset(
	ctx context.Context, reset core.MediaUserPasswordReset, codeHash [sha256.Size]byte,
) error {
	params, err := s.params(reset, codeHash)
	if err != nil {
		return err
	}
	return wrapDB("restore media user password reset",
		s.q.RestoreMediaUserPasswordReset(ctx, sqlite.RestoreMediaUserPasswordResetParams(params)))
}

func (*sqlitePasswordResets) params(
	reset core.MediaUserPasswordReset, codeHash [sha256.Size]byte,
) (sqlite.ReplaceMediaUserPasswordResetParams, error) {
	if err := reset.Validate(); err != nil {
		return sqlite.ReplaceMediaUserPasswordResetParams{}, fmt.Errorf("store media user password reset: %w", err)
	}
	return sqlite.ReplaceMediaUserPasswordResetParams{
		MediaServerID: reset.MediaServerID, MediaUserID: core.CanonicalMediaID(reset.MediaUserID),
		Username: reset.Username, CodeHash: codeHash[:], CreatedByAccountID: reset.CreatedBy,
		ExpiresAt: formatSQLiteTime(reset.ExpiresAt), CreatedAt: formatSQLiteTime(reset.CreatedAt),
	}, nil
}

func mapSQLitePasswordReset(row sqlite.MediaUserPasswordReset, err error) (core.MediaUserPasswordReset, error) {
	if err != nil {
		return core.MediaUserPasswordReset{}, mapNotFound("read media user password reset", err)
	}
	expiresAt, err := parseSQLiteTime(row.ExpiresAt)
	if err != nil {
		return core.MediaUserPasswordReset{}, fmt.Errorf("map media user password reset: %w", err)
	}
	createdAt, err := parseSQLiteTime(row.CreatedAt)
	if err != nil {
		return core.MediaUserPasswordReset{}, fmt.Errorf("map media user password reset: %w", err)
	}
	return core.MediaUserPasswordReset{
		MediaServerID: row.MediaServerID, MediaUserID: row.MediaUserID, Username: row.Username,
		CreatedBy: row.CreatedByAccountID, ExpiresAt: expiresAt, CreatedAt: createdAt,
	}, nil
}
