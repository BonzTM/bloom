package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// inviteUserLockTime only has to be in the future: a signup's lock lives and
// ends inside the signup's own transaction.
const inviteUserLockTime = time.Minute

// NewMediaUserLockStore returns shared media-user locks for one engine.
func NewMediaUserLockStore(pool *sql.DB, driver config.Driver) (core.MediaUserLockStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("media user lock store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSqliteUserLocks(pool), nil
	case config.DriverPostgres:
		return newPostgresUserLocks(pool), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

// redeemUnderUserLock runs a signup's external work and lets it lock the user
// it creates. The lock row is written through the signup's own transaction:
// PostgreSQL makes other writers wait for that transaction, and SQLite gives it
// the only write slot. It is removed before the commit, so it is never seen.
func redeemUnderUserLock(
	ctx context.Context, locks core.MediaUserLockStore, invite core.Invite, clock core.Clock, redeem core.InviteRedeemFunc,
) (redemption core.InviteRedemption, retErr error) {
	var held []core.MediaUserLock
	defer func() {
		for _, lock := range held {
			if err := locks.ReleaseMediaUserLock(context.WithoutCancel(ctx), lock); err != nil && retErr == nil {
				retErr = err
			}
		}
	}()
	return redeem(ctx, invite, func(lockCtx context.Context, userID string) error {
		token, err := core.NewID()
		if err != nil {
			return err
		}
		now := core.NormalizeTime(clock.Now())
		lock := core.MediaUserLock{
			MediaServerID: invite.MediaServerID, MediaUserID: core.CanonicalMediaID(userID),
			Token: token, ExpiresAt: now.Add(inviteUserLockTime),
		}
		acquired, err := locks.AcquireMediaUserLock(lockCtx, lock, now)
		if err != nil {
			return err
		}
		if !acquired {
			return core.NewMediaUserBusyError()
		}
		held = append(held, lock)
		return nil
	})
}
