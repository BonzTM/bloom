package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresMediaUserExpiries struct {
	pool *sql.DB
	q    *postgres.Queries
}

var _ MediaUserExpiryStore = (*postgresMediaUserExpiries)(nil)

func newPostgresMediaUserExpiries(pool *sql.DB) *postgresMediaUserExpiries {
	return &postgresMediaUserExpiries{pool: pool, q: postgres.New(pool)}
}

func (s *postgresMediaUserExpiries) ListMediaUserExpiries(
	ctx context.Context, mediaServerID string,
) ([]core.MediaUserExpiry, error) {
	if !core.ValidID(mediaServerID) {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.q.ListMediaUserExpiries(ctx, postgres.ListMediaUserExpiriesParams{
		MediaServerID: mediaServerID, PageSize: core.MaxMediaServerAccountLinks,
	})
	if err != nil {
		return nil, fmt.Errorf("list media user expiries: %w", err)
	}
	expiries := make([]core.MediaUserExpiry, 0, len(rows))
	for _, row := range rows {
		expiries = append(expiries, mapPostgresMediaUserExpiry(row))
	}
	return expiries, nil
}

func (s *postgresMediaUserExpiries) SetMediaUserExpiry(ctx context.Context, expiry core.MediaUserExpiry) error {
	return setPostgresMediaUserExpiry(ctx, s.q, expiry)
}

func setPostgresMediaUserExpiry(ctx context.Context, q *postgres.Queries, expiry core.MediaUserExpiry) error {
	if err := expiry.Validate(); err != nil {
		return fmt.Errorf("set media user expiry: %w", err)
	}
	rows, err := q.SetMediaUserExpiry(ctx, postgres.SetMediaUserExpiryParams{
		ID: expiry.ID, MediaServerID: expiry.MediaServerID, MediaUserID: core.CanonicalMediaID(expiry.MediaUserID),
		Username: expiry.Username, ExpiresAt: core.NormalizeTime(expiry.ExpiresAt), Action: string(expiry.Action),
		NextAttemptAt: core.NormalizeTime(expiry.NextAttemptAt),
		CreatedAt:     core.NormalizeTime(expiry.CreatedAt), UpdatedAt: core.NormalizeTime(expiry.UpdatedAt),
	})
	return expirySetResult(rows, postgresServerError(err))
}

func (s *postgresMediaUserExpiries) ClearMediaUserExpiry(
	ctx context.Context, mediaServerID, mediaUserID string, at time.Time,
) error {
	if err := validateExpiryKey(mediaServerID, mediaUserID); err != nil {
		return err
	}
	userID := core.CanonicalMediaID(mediaUserID)
	rows, err := s.q.ClearMediaUserExpiry(ctx, postgres.ClearMediaUserExpiryParams{
		MediaServerID: mediaServerID, MediaUserID: userID, ClearedAt: postgresNullableTime(&at),
	})
	return expiryClearResult(ctx, rows, err, func(ctx context.Context) (bool, error) {
		return s.q.MediaUserExpiryExists(ctx, postgres.MediaUserExpiryExistsParams{
			MediaServerID: mediaServerID, MediaUserID: userID,
		})
	})
}

func (s *postgresMediaUserExpiries) ForgetMediaUserExpiry(
	ctx context.Context, mediaServerID, mediaUserID string, dueBy time.Time,
) error {
	err := validateExpiryKey(mediaServerID, mediaUserID)
	if err != nil {
		return err
	}
	userID := core.CanonicalMediaID(mediaUserID)
	if dueBy.IsZero() {
		err = s.q.ForgetMediaUserExpiry(ctx, postgres.ForgetMediaUserExpiryParams{
			MediaServerID: mediaServerID, MediaUserID: userID,
		})
	} else {
		err = s.q.ForgetDueMediaUserExpiry(ctx, postgres.ForgetDueMediaUserExpiryParams{
			MediaServerID: mediaServerID, MediaUserID: userID, DueBy: core.NormalizeTime(dueBy),
		})
	}
	return wrapDB("forget media user expiry", err)
}

func (s *postgresMediaUserExpiries) ClaimMediaUserExpiry(
	ctx context.Context, lease core.MediaUserExpiryLease, at time.Time,
) (core.MediaUserExpiry, error) {
	if err := validateExpiryLease(lease, at); err != nil {
		return core.MediaUserExpiry{}, err
	}
	var expiry core.MediaUserExpiry
	err := withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		q := postgres.New(tx)
		id, err := q.LockDueMediaUserExpiry(ctx, core.NormalizeTime(at))
		if err != nil {
			return mapNotFound("lock due media user expiry", err)
		}
		row, err := q.ClaimMediaUserExpiry(ctx, postgres.ClaimMediaUserExpiryParams{
			LeaseToken: lease.Token, LeaseExpiresAt: postgresNullableTime(&lease.ExpiresAt),
			UpdatedAt: core.NormalizeTime(at), ID: id,
		})
		if err != nil {
			return mapNotFound("claim media user expiry", err)
		}
		expiry = mapPostgresMediaUserExpiry(row)
		return nil
	})
	return expiry, err
}

func (s *postgresMediaUserExpiries) SettleMediaUserExpiry(
	ctx context.Context, settlement core.MediaUserExpirySettlement,
) error {
	if settlement.Outcome == core.MediaUserExpiryOutcomeRemoved {
		return expirySettleResult(s.q.RemoveClaimedMediaUserExpiry(ctx, postgres.RemoveClaimedMediaUserExpiryParams{
			ID: settlement.ID, LeaseToken: settlement.LeaseToken,
		}))
	}
	state, err := settledExpiryState(settlement)
	if err != nil {
		return fmt.Errorf("settle media user expiry: %w", err)
	}
	return expirySettleResult(s.q.SettleMediaUserExpiry(ctx, postgres.SettleMediaUserExpiryParams{
		State: string(state), NextAttemptAt: core.NormalizeTime(settlement.NextAttemptAt),
		GivenBack: givenBack(settlement), LastError: settlement.LastError, UpdatedAt: core.NormalizeTime(settlement.At),
		ID: settlement.ID, LeaseToken: settlement.LeaseToken,
	}))
}

func mapPostgresMediaUserExpiry(row postgres.MediaUserExpiry) core.MediaUserExpiry {
	return core.MediaUserExpiry{
		ID: row.ID, MediaServerID: row.MediaServerID, MediaUserID: row.MediaUserID, Username: row.Username,
		ExpiresAt: core.NormalizeTime(row.ExpiresAt), Action: core.MediaUserExpiryAction(row.Action),
		State: core.MediaUserExpiryState(row.State), Attempts: int(row.Attempts),
		NextAttemptAt: core.NormalizeTime(row.NextAttemptAt), LeaseToken: row.LeaseToken,
		LeaseExpiresAt: pointerTime(row.LeaseExpiresAt), LastError: row.LastError,
		CreatedAt: core.NormalizeTime(row.CreatedAt), UpdatedAt: core.NormalizeTime(row.UpdatedAt),
	}
}

func (s *postgresMediaUserExpiries) HoldsMediaUserExpiry(ctx context.Context, id, leaseToken string) (bool, error) {
	held, err := s.q.HoldsMediaUserExpiry(ctx, postgres.HoldsMediaUserExpiryParams{ID: id, LeaseToken: leaseToken})
	return held && leaseToken != "", wrapDB("check media user expiry claim", err)
}
