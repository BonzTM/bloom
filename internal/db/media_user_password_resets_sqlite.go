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
	return &sqlitePasswordResets{pool: pool, q: sqliteQueries(pool)}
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
		err := q.ReplaceMediaUserPasswordReset(ctx, params)
		return wrapDB("replace media user password reset", sqliteServerError(ctx, q, params.MediaServerID, err))
	})
}

func (s *sqlitePasswordResets) ClaimMediaUserPasswordReset(
	ctx context.Context, codeHash [sha256.Size]byte, token string, at time.Time,
) error {
	if !core.ValidID(token) {
		return core.ErrInvalidArgument
	}
	rows, err := s.q.ClaimMediaUserPasswordReset(ctx, sqlite.ClaimMediaUserPasswordResetParams{
		ClaimToken: token, CodeHash: codeHash[:], At: formatSQLiteTime(at),
	})
	return provisioningRows("claim media user password reset", rows, err)
}

func (s *sqlitePasswordResets) SettleMediaUserPasswordReset(
	ctx context.Context, codeHash [sha256.Size]byte, token string, used bool,
) error {
	if !core.ValidID(token) {
		return core.ErrInvalidArgument
	}
	if used {
		return wrapDB("complete media user password reset", s.q.CompleteMediaUserPasswordReset(ctx,
			sqlite.CompleteMediaUserPasswordResetParams{CodeHash: codeHash[:], ClaimToken: token}))
	}
	return wrapDB("release media user password reset", s.q.ReleaseMediaUserPasswordReset(ctx,
		sqlite.ReleaseMediaUserPasswordResetParams{CodeHash: codeHash[:], ClaimToken: token}))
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
