package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresPasswordResets struct {
	pool *sql.DB
	q    *postgres.Queries
}

var _ MediaUserPasswordResetStore = (*postgresPasswordResets)(nil)

func newPostgresPasswordResets(pool *sql.DB) *postgresPasswordResets {
	return &postgresPasswordResets{pool: pool, q: postgres.New(pool)}
}

func (s *postgresPasswordResets) FindMediaUserPasswordReset(
	ctx context.Context, codeHash [sha256.Size]byte, at time.Time,
) (core.MediaUserPasswordReset, error) {
	return mapPostgresPasswordReset(s.q.FindMediaUserPasswordReset(ctx, postgres.FindMediaUserPasswordResetParams{
		CodeHash: codeHash[:], At: core.NormalizeTime(at),
	}))
}

func (s *postgresPasswordResets) ReplaceMediaUserPasswordReset(
	ctx context.Context, reset core.MediaUserPasswordReset, codeHash [sha256.Size]byte,
) error {
	params, err := s.params(reset, codeHash)
	if err != nil {
		return err
	}
	return withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		if err := keepPostgresServer(ctx, tx, reset.MediaServerID); err != nil {
			return err
		}
		q := postgres.New(tx)
		if err := q.ReplaceMediaUserPasswordReset(ctx, params); err != nil {
			return wrapDB("replace media user password reset", postgresServerError(err))
		}
		// Last, so that it holds no reset of others while it waits for the account.
		return wrapDB("delete expired media user password resets", q.DeleteExpiredMediaUserPasswordResets(ctx, params.CreatedAt))
	})
}

func (s *postgresPasswordResets) ClaimMediaUserPasswordReset(
	ctx context.Context, codeHash [sha256.Size]byte, token string, at time.Time,
) error {
	if !core.ValidID(token) {
		return core.ErrInvalidArgument
	}
	rows, err := s.q.ClaimMediaUserPasswordReset(ctx, postgres.ClaimMediaUserPasswordResetParams{
		ClaimToken: token, CodeHash: codeHash[:], At: core.NormalizeTime(at),
	})
	return provisioningRows("claim media user password reset", rows, err)
}

func (s *postgresPasswordResets) SettleMediaUserPasswordReset(
	ctx context.Context, codeHash [sha256.Size]byte, token string, used bool,
) error {
	if !core.ValidID(token) {
		return core.ErrInvalidArgument
	}
	if used {
		return wrapDB("complete media user password reset", s.q.CompleteMediaUserPasswordReset(ctx,
			postgres.CompleteMediaUserPasswordResetParams{CodeHash: codeHash[:], ClaimToken: token}))
	}
	return wrapDB("release media user password reset", s.q.ReleaseMediaUserPasswordReset(ctx,
		postgres.ReleaseMediaUserPasswordResetParams{CodeHash: codeHash[:], ClaimToken: token}))
}

func (*postgresPasswordResets) params(
	reset core.MediaUserPasswordReset, codeHash [sha256.Size]byte,
) (postgres.ReplaceMediaUserPasswordResetParams, error) {
	if err := reset.Validate(); err != nil {
		return postgres.ReplaceMediaUserPasswordResetParams{}, fmt.Errorf("store media user password reset: %w", err)
	}
	return postgres.ReplaceMediaUserPasswordResetParams{
		MediaServerID: reset.MediaServerID, MediaUserID: core.CanonicalMediaID(reset.MediaUserID),
		Username: reset.Username, CodeHash: codeHash[:], CreatedByAccountID: reset.CreatedBy,
		ExpiresAt: core.NormalizeTime(reset.ExpiresAt), CreatedAt: core.NormalizeTime(reset.CreatedAt),
	}, nil
}

func mapPostgresPasswordReset(row postgres.MediaUserPasswordReset, err error) (core.MediaUserPasswordReset, error) {
	if err != nil {
		return core.MediaUserPasswordReset{}, mapNotFound("read media user password reset", err)
	}
	return core.MediaUserPasswordReset{
		MediaServerID: row.MediaServerID, MediaUserID: row.MediaUserID, Username: row.Username,
		CreatedBy: row.CreatedByAccountID, ExpiresAt: core.NormalizeTime(row.ExpiresAt), CreatedAt: core.NormalizeTime(row.CreatedAt),
	}, nil
}
