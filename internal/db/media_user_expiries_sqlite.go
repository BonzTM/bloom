package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteMediaUserExpiries struct {
	pool *sql.DB
	q    *sqlite.Queries
}

var _ MediaUserExpiryStore = (*sqliteMediaUserExpiries)(nil)

func newSQLiteMediaUserExpiries(pool *sql.DB) *sqliteMediaUserExpiries {
	return &sqliteMediaUserExpiries{pool: pool, q: sqliteQueries(pool)}
}

func (s *sqliteMediaUserExpiries) ListMediaUserExpiries(
	ctx context.Context, mediaServerID string,
) ([]core.MediaUserExpiry, error) {
	if !core.ValidID(mediaServerID) {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.q.ListMediaUserExpiries(ctx, sqlite.ListMediaUserExpiriesParams{
		MediaServerID: mediaServerID, PageSize: core.MaxMediaServerAccountLinks,
	})
	if err != nil {
		return nil, fmt.Errorf("list media user expiries: %w", err)
	}
	expiries := make([]core.MediaUserExpiry, 0, len(rows))
	for _, row := range rows {
		expiry, mapErr := mapSQLiteMediaUserExpiry(row)
		if mapErr != nil {
			return nil, mapErr
		}
		expiries = append(expiries, expiry)
	}
	return expiries, nil
}

func (s *sqliteMediaUserExpiries) SetMediaUserExpiry(ctx context.Context, expiry core.MediaUserExpiry) error {
	return setSQLiteMediaUserExpiry(ctx, s.q, expiry)
}

func setSQLiteMediaUserExpiry(ctx context.Context, q *sqlite.Queries, expiry core.MediaUserExpiry) error {
	if err := expiry.Validate(); err != nil {
		return fmt.Errorf("set media user expiry: %w", err)
	}
	rows, err := q.SetMediaUserExpiry(ctx, sqlite.SetMediaUserExpiryParams{
		ID: expiry.ID, MediaServerID: expiry.MediaServerID, MediaUserID: core.CanonicalMediaID(expiry.MediaUserID),
		Username: expiry.Username, ExpiresAt: formatSQLiteTime(expiry.ExpiresAt), Action: string(expiry.Action),
		NextAttemptAt: formatSQLiteTime(expiry.NextAttemptAt),
		CreatedAt:     formatSQLiteTime(expiry.CreatedAt), UpdatedAt: formatSQLiteTime(expiry.UpdatedAt),
	})
	return expirySetResult(rows, sqliteServerError(ctx, q, expiry.MediaServerID, err))
}

func (s *sqliteMediaUserExpiries) ClearMediaUserExpiry(
	ctx context.Context, mediaServerID, mediaUserID string, at time.Time,
) error {
	if err := validateExpiryKey(mediaServerID, mediaUserID); err != nil {
		return err
	}
	userID := core.CanonicalMediaID(mediaUserID)
	rows, err := s.q.ClearMediaUserExpiry(ctx, sqlite.ClearMediaUserExpiryParams{
		MediaServerID: mediaServerID, MediaUserID: userID, ClearedAt: sqliteNullableTime(&at),
	})
	return expiryClearResult(ctx, rows, err, func(ctx context.Context) (bool, error) {
		return s.q.MediaUserExpiryExists(ctx, sqlite.MediaUserExpiryExistsParams{
			MediaServerID: mediaServerID, MediaUserID: userID,
		})
	})
}

func (s *sqliteMediaUserExpiries) ForgetMediaUserExpiry(
	ctx context.Context, mediaServerID, mediaUserID string, dueBy time.Time,
) error {
	err := validateExpiryKey(mediaServerID, mediaUserID)
	if err != nil {
		return err
	}
	userID := core.CanonicalMediaID(mediaUserID)
	if dueBy.IsZero() {
		err = s.q.ForgetMediaUserExpiry(ctx, sqlite.ForgetMediaUserExpiryParams{
			MediaServerID: mediaServerID, MediaUserID: userID,
		})
	} else {
		err = s.q.ForgetDueMediaUserExpiry(ctx, sqlite.ForgetDueMediaUserExpiryParams{
			MediaServerID: mediaServerID, MediaUserID: userID, DueBy: formatSQLiteTime(dueBy),
		})
	}
	return wrapDB("forget media user expiry", err)
}

func (s *sqliteMediaUserExpiries) ClaimMediaUserExpiry(
	ctx context.Context, lease core.MediaUserExpiryLease, at time.Time,
) (core.MediaUserExpiry, error) {
	if err := validateExpiryLease(lease, at); err != nil {
		return core.MediaUserExpiry{}, err
	}
	var expiry core.MediaUserExpiry
	err := withSQLiteWriteTransaction(ctx, s.pool, func(conn *sql.Conn) error {
		q := sqlite.New(conn)
		id, err := q.LockDueMediaUserExpiry(ctx, formatSQLiteTime(at))
		if err != nil {
			return mapNotFound("lock due media user expiry", err)
		}
		row, err := q.ClaimMediaUserExpiry(ctx, sqlite.ClaimMediaUserExpiryParams{
			LeaseToken: lease.Token, LeaseExpiresAt: sqliteNullableTime(&lease.ExpiresAt),
			UpdatedAt: formatSQLiteTime(at), ID: id,
		})
		if err != nil {
			return mapNotFound("claim media user expiry", err)
		}
		expiry, err = mapSQLiteMediaUserExpiry(row)
		return err
	})
	return expiry, err
}

func (s *sqliteMediaUserExpiries) SettleMediaUserExpiry(
	ctx context.Context, settlement core.MediaUserExpirySettlement,
) error {
	if settlement.Outcome == core.MediaUserExpiryOutcomeRemoved {
		return expirySettleResult(s.q.RemoveClaimedMediaUserExpiry(ctx, sqlite.RemoveClaimedMediaUserExpiryParams{
			ID: settlement.ID, LeaseToken: settlement.LeaseToken,
		}))
	}
	state, err := settledExpiryState(settlement)
	if err != nil {
		return fmt.Errorf("settle media user expiry: %w", err)
	}
	return expirySettleResult(s.q.SettleMediaUserExpiry(ctx, sqlite.SettleMediaUserExpiryParams{
		State: string(state), NextAttemptAt: formatSQLiteTime(settlement.NextAttemptAt),
		GivenBack: int64(givenBack(settlement)), LastError: settlement.LastError, UpdatedAt: formatSQLiteTime(settlement.At),
		ID: settlement.ID, LeaseToken: settlement.LeaseToken,
	}))
}

func mapSQLiteMediaUserExpiry(row sqlite.MediaUserExpiry) (core.MediaUserExpiry, error) {
	expiry := core.MediaUserExpiry{
		ID: row.ID, MediaServerID: row.MediaServerID, MediaUserID: row.MediaUserID, Username: row.Username,
		Action: core.MediaUserExpiryAction(row.Action), State: core.MediaUserExpiryState(row.State),
		Attempts: int(row.Attempts), LeaseToken: row.LeaseToken, LastError: row.LastError,
	}
	for _, field := range []struct {
		text   string
		target *time.Time
	}{
		{row.ExpiresAt, &expiry.ExpiresAt},
		{row.NextAttemptAt, &expiry.NextAttemptAt},
		{row.CreatedAt, &expiry.CreatedAt},
		{row.UpdatedAt, &expiry.UpdatedAt},
	} {
		parsed, err := parseSQLiteTime(field.text)
		if err != nil {
			return core.MediaUserExpiry{}, fmt.Errorf("map media user expiry: %w", err)
		}
		*field.target = parsed
	}
	lease, err := parseSQLiteNullableTime(row.LeaseExpiresAt)
	if err != nil {
		return core.MediaUserExpiry{}, fmt.Errorf("map media user expiry: %w", err)
	}
	expiry.LeaseExpiresAt = lease
	return expiry, nil
}

func (s *sqliteMediaUserExpiries) HoldsMediaUserExpiry(ctx context.Context, id, leaseToken string) (bool, error) {
	held, err := s.q.HoldsMediaUserExpiry(ctx, sqlite.HoldsMediaUserExpiryParams{ID: id, LeaseToken: leaseToken})
	return held && leaseToken != "", wrapDB("check media user expiry claim", err)
}
