// Package userlock lets one writer at a time change a media user, across every
// replica of the service.
package userlock

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// waitLimit bounds how long a writer queues behind another one. It leaves
	// room for the change itself in an HTTP request's budget.
	waitLimit = 2 * time.Second
	pollEvery = 50 * time.Millisecond
	// holdLimit bounds the work done under a lock; leaseTime outlives it, so a
	// lock never lapses under a writer that is still working.
	holdLimit      = 20 * time.Second
	leaseTime      = 30 * time.Second
	releaseTimeout = 5 * time.Second
)

// Locker serializes changes to one media user.
type Locker struct {
	store core.MediaUserLockStore
	clock core.Clock
}

// New validates dependencies.
func New(store core.MediaUserLockStore, clock core.Clock) (*Locker, error) {
	if store == nil || clock == nil {
		return nil, errors.New("media user locker: all dependencies are required")
	}
	return &Locker{store: store, clock: clock}, nil
}

// Do runs work while no other writer can change the user. It gives up with a
// transient busy error when the user stays taken.
func (l *Locker) Do(ctx context.Context, serverID, userID string, work func(context.Context) error) (retErr error) {
	token, err := core.NewID()
	if err != nil {
		return fmt.Errorf("create media user lock: %w", err)
	}
	lock := core.MediaUserLock{MediaServerID: serverID, MediaUserID: core.CanonicalMediaID(userID), Token: token}
	if err := l.acquire(ctx, &lock); err != nil {
		return core.NotAsked(err)
	}
	defer func() {
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		defer cancel()
		// The work is done either way; an unreleased lock only lapses later.
		if releaseErr := l.store.ReleaseMediaUserLock(releaseCtx, lock); releaseErr != nil && retErr != nil {
			retErr = errors.Join(retErr, releaseErr)
		}
	}()
	workCtx, cancel := context.WithTimeout(ctx, holdLimit)
	defer cancel()
	return work(workCtx)
}

func (l *Locker) acquire(ctx context.Context, lock *core.MediaUserLock) error {
	waitCtx, cancel := context.WithTimeout(ctx, waitLimit)
	defer cancel()
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	for {
		now := core.NormalizeTime(l.clock.Now())
		lock.ExpiresAt = now.Add(leaseTime)
		acquired, err := l.store.AcquireMediaUserLock(waitCtx, *lock, now)
		switch {
		case acquired:
			return nil
		case ctx.Err() != nil:
			return fmt.Errorf("wait for media user lock: %w", ctx.Err())
		case waitCtx.Err() != nil:
			return core.NewMediaUserBusyError()
		case err != nil:
			return fmt.Errorf("acquire media user lock: %w", err)
		}
		select {
		case <-waitCtx.Done():
		case <-ticker.C:
		}
	}
}
