package db_test

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
	"github.com/BonzTM/bloom/internal/userlock"
)

func runMediaUserLockEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	store, err := db.NewMediaUserLockStore(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaUserLockStore: %v", err)
	}
	fixture := newExpiryFixture(t, pool, driver)
	t.Run("media user lock is exclusive, released, and lapses", func(t *testing.T) {
		testUserLockLifecycle(t, store, fixture)
	})
	t.Run("replicas never change one media user together", func(t *testing.T) {
		testUserLockReplicas(t, store, fixture)
	})
	t.Run("a signup locks the user it creates until it commits", func(t *testing.T) {
		testSignupUserLock(t, pool, driver, accounts, store, fixture)
	})
}

func testUserLockLifecycle(t *testing.T, store core.MediaUserLockStore, f expiryFixture) {
	t.Helper()
	userID := mustID(t)
	lock := func(at time.Time) core.MediaUserLock {
		return core.MediaUserLock{MediaServerID: f.serverID, MediaUserID: userID, Token: mustID(t), ExpiresAt: at.Add(time.Minute)}
	}
	acquire := func(value core.MediaUserLock, at time.Time, want bool) {
		t.Helper()
		if got, err := store.AcquireMediaUserLock(t.Context(), value, at); err != nil || got != want {
			t.Fatalf("acquire = %t, %v; want %t", got, err, want)
		}
	}
	first, second := lock(f.now), lock(f.now)
	acquire(first, f.now, true)
	acquire(second, f.now.Add(59*time.Second), false)
	// Another writer's token releases nothing.
	if err := store.ReleaseMediaUserLock(t.Context(), second); err != nil {
		t.Fatalf("release: %v", err)
	}
	acquire(second, f.now, false)
	if err := store.ReleaseMediaUserLock(t.Context(), first); err != nil {
		t.Fatalf("release: %v", err)
	}
	acquire(second, f.now, true)
	// A crashed writer's lock lapses.
	acquire(lock(f.now.Add(time.Minute)), f.now.Add(time.Minute), true)
	if _, err := store.AcquireMediaUserLock(t.Context(), core.MediaUserLock{}, f.now); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("invalid lock = %v", err)
	}
}

func testUserLockReplicas(t *testing.T, store core.MediaUserLockStore, f expiryFixture) {
	t.Helper()
	userID := mustID(t)
	var inside, overlaps, done atomic.Int32
	var group sync.WaitGroup
	for range 4 {
		// Each replica has its own locker over the shared database.
		locker, err := userlock.New(store, testutil.NewFakeClock(f.now))
		if err != nil {
			t.Fatalf("userlock.New: %v", err)
		}
		group.Go(func() {
			err := locker.Do(context.Background(), f.serverID, userID, func(context.Context) error {
				if inside.Add(1) > 1 {
					overlaps.Add(1)
				}
				time.Sleep(20 * time.Millisecond)
				inside.Add(-1)
				done.Add(1)
				return nil
			})
			if err != nil {
				t.Errorf("Do: %v", err)
			}
		})
	}
	group.Wait()
	if overlaps.Load() != 0 || done.Load() != 4 {
		t.Fatalf("%d overlaps, %d done; want 0 and 4", overlaps.Load(), done.Load())
	}
}

func testSignupUserLock(
	t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore, locks core.MediaUserLockStore, f expiryFixture,
) {
	t.Helper()
	account := core.Account{ID: mustID(t), Username: "locker-" + mustID(t), CreatedAt: f.now}
	if err := accounts.CreateAccount(t.Context(), account); err != nil {
		t.Fatalf("create account: %v", err)
	}
	_, store, err := db.NewInviteStores(pool, driver)
	if err != nil {
		t.Fatalf("NewInviteStores: %v", err)
	}
	invite, hash := createInviteFixture(t, store, account.ID, f.serverID, "Locked signup", f.now)
	userID := mustID(t)
	other := core.MediaUserLock{MediaServerID: f.serverID, MediaUserID: userID, Token: mustID(t), ExpiresAt: f.now.Add(time.Minute)}
	redeem := func(ctx context.Context, _ core.Invite, lock core.InviteUserLock) (core.InviteRedemption, error) {
		if lockErr := lock(ctx, userID); lockErr != nil {
			return core.InviteRedemption{}, lockErr
		}
		waitCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if acquired, _ := locks.AcquireMediaUserLock(waitCtx, other, f.now); acquired { //nolint:errcheck // waiting until the deadline is the expected answer.
			t.Error("another writer took a user whose signup is running")
		}
		return core.InviteRedemption{
			ID: mustID(t), InviteID: invite.ID, MediaServerID: f.serverID,
			MediaUserID: userID, Username: "locked-user", RedeemedAt: f.now,
		}, nil
	}
	if _, err := store.RedeemInvite(t.Context(), inviteSignup(hash), testutil.NewFakeClock(f.now), redeem); err != nil {
		t.Fatalf("RedeemInvite: %v", err)
	}
	// The server may still finish the attempt that gave up waiting, once the
	// signup commits. Only that attempt's token is released here, so a lock that
	// the signup left behind would still fail the test.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if err := locks.ReleaseMediaUserLock(t.Context(), other); err != nil {
			t.Fatalf("release the abandoned attempt: %v", err)
		}
		acquired, err := locks.AcquireMediaUserLock(t.Context(), other, f.now)
		if err != nil {
			t.Fatalf("acquire after the signup: %v", err)
		}
		if acquired {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the signup kept its lock")
		}
	}
}
