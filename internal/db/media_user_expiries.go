package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// MediaUserExpiryStore is the complete access-expiry persistence boundary.
type MediaUserExpiryStore interface {
	core.MediaUserExpiryReader
	core.MediaUserExpiryWriter
	core.MediaUserExpiryQueue
}

// NewMediaUserExpiryStore returns access-expiry persistence for one engine.
func NewMediaUserExpiryStore(pool *sql.DB, driver config.Driver) (MediaUserExpiryStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("media user expiry store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSQLiteMediaUserExpiries(pool), nil
	case config.DriverPostgres:
		return newPostgresMediaUserExpiries(pool), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func validateExpiryKey(serverID, userID string) error {
	if !core.ValidID(serverID) || !core.ValidMediaItemID(userID) {
		return core.ErrInvalidArgument
	}
	return nil
}

func validateExpiryLease(lease core.MediaUserExpiryLease, at time.Time) error {
	if !core.ValidID(lease.Token) || at.IsZero() || !lease.ExpiresAt.After(at) {
		return core.ErrInvalidArgument
	}
	return nil
}

// settledExpiryState maps an outcome that keeps the record to its next state.
// givenBack is the attempt of a claim that never reached the media server.
func givenBack(settlement core.MediaUserExpirySettlement) int32 {
	if settlement.NotAsked {
		return 1
	}
	return 0
}

func settledExpiryState(settlement core.MediaUserExpirySettlement) (core.MediaUserExpiryState, error) {
	if !core.ValidID(settlement.ID) || !core.ValidID(settlement.LeaseToken) || settlement.At.IsZero() ||
		settlement.NotAsked && settlement.Outcome != core.MediaUserExpiryOutcomeRetry ||
		settlement.NextAttemptAt.IsZero() || len(settlement.LastError) > core.MaxMediaUserExpiryErrorBytes {
		return "", core.ErrInvalidArgument
	}
	switch settlement.Outcome {
	case core.MediaUserExpiryOutcomeApplied:
		return core.MediaUserExpiryApplied, nil
	case core.MediaUserExpiryOutcomeSkipped:
		return core.MediaUserExpirySkipped, nil
	case core.MediaUserExpiryOutcomeRetry:
		return core.MediaUserExpiryScheduled, nil
	case core.MediaUserExpiryOutcomeRemoved:
		return "", core.ErrInvalidArgument
	default:
		return "", core.ErrInvalidArgument
	}
}

// expirySetResult reports a refused upsert: the only reason a valid row is not
// written is a worker's live lease on the existing one.
func expirySetResult(rows int64, err error) error {
	if err != nil {
		return fmt.Errorf("set media user expiry: %w", err)
	}
	if rows != 1 {
		return core.ErrMediaUserExpiryLeased
	}
	return nil
}

func expiryClearResult(ctx context.Context, rows int64, err error, exists func(context.Context) (bool, error)) error {
	if err != nil {
		return fmt.Errorf("clear media user expiry: %w", err)
	}
	if rows > 0 {
		return nil
	}
	leased, err := exists(ctx)
	if err != nil {
		return fmt.Errorf("inspect media user expiry: %w", err)
	}
	if leased {
		return core.ErrMediaUserExpiryLeased
	}
	return nil
}

func expirySettleResult(rows int64, err error) error {
	if err != nil {
		return fmt.Errorf("settle media user expiry: %w", err)
	}
	if rows != 1 {
		return core.ErrNotFound
	}
	return nil
}
