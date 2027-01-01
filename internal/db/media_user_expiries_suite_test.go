package db_test

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

type expiryFixture struct {
	store    db.MediaUserExpiryStore
	serverID string
	now      time.Time
}

func newExpiryFixture(t *testing.T, pool *sql.DB, driver config.Driver) expiryFixture {
	t.Helper()
	now := core.NormalizeTime(time.Date(2026, 11, 1, 12, 0, 0, 123456789, time.UTC))
	_, writer, err := db.NewMediaServerStores(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	server := mediaServerRecord(t, "Expiry "+mustID(t), "https://expiry.example.test", now)
	if createErr := writer.CreateMediaServer(t.Context(), server); createErr != nil {
		t.Fatalf("create server: %v", createErr)
	}
	store, err := db.NewMediaUserExpiryStore(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaUserExpiryStore: %v", err)
	}
	return expiryFixture{store: store, serverID: server.ID, now: now}
}

func (f expiryFixture) schedule(t *testing.T, userID string, expiresAt time.Time) core.MediaUserExpiry {
	t.Helper()
	expiry, err := core.NewMediaUserExpiry(f.serverID, userID, "sam", core.MediaUserExpiryDisable, expiresAt, f.now)
	if err != nil {
		t.Fatalf("NewMediaUserExpiry: %v", err)
	}
	if err := f.store.SetMediaUserExpiry(t.Context(), expiry); err != nil {
		t.Fatalf("SetMediaUserExpiry: %v", err)
	}
	return expiry
}

func (f expiryFixture) claim(t *testing.T, at time.Time) (core.MediaUserExpiry, error) {
	t.Helper()
	return f.store.ClaimMediaUserExpiry(t.Context(), core.MediaUserExpiryLease{Token: mustID(t), ExpiresAt: at.Add(time.Minute)}, at)
}

func (f expiryFixture) only(t *testing.T) core.MediaUserExpiry {
	t.Helper()
	expiries, err := f.store.ListMediaUserExpiries(t.Context(), f.serverID)
	if err != nil || len(expiries) != 1 {
		t.Fatalf("expiries = %+v, %v; want one", expiries, err)
	}
	return expiries[0]
}

func runMediaUserExpiryEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	t.Run("media user expiry is claimed once, retried, and settled", func(t *testing.T) {
		testExpiryLifecycle(t, newExpiryFixture(t, pool, driver))
	})
	t.Run("media user expiry change waits for a live lease", func(t *testing.T) {
		testExpiryLeaseConflicts(t, newExpiryFixture(t, pool, driver))
	})
	t.Run("media user expiry records are forgotten", func(t *testing.T) {
		testExpiryForget(t, newExpiryFixture(t, pool, driver))
	})
	t.Run("concurrent workers never share a media user expiry", func(t *testing.T) {
		testExpiryConcurrentClaims(t, newExpiryFixture(t, pool, driver))
	})
	t.Run("deleting a media server removes its expiries", func(t *testing.T) {
		fixture := newExpiryFixture(t, pool, driver)
		fixture.schedule(t, mustID(t), fixture.now)
		_, writer, err := db.NewMediaServerStores(pool, driver)
		if err != nil {
			t.Fatalf("NewMediaServerStores: %v", err)
		}
		if err := writer.DeleteMediaServer(t.Context(), fixture.serverID); err != nil {
			t.Fatalf("DeleteMediaServer: %v", err)
		}
		if _, err := fixture.claim(t, fixture.now); !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("claim after server deletion = %v", err)
		}
	})
}

func testExpiryLifecycle(t *testing.T, f expiryFixture) {
	t.Helper()
	due := f.now.Add(24 * time.Hour)
	scheduled := f.schedule(t, "5B1C2D3E00004000800000000000ABCD", due)
	stored := f.only(t)
	if stored.MediaUserID != "5b1c2d3e-0000-4000-8000-00000000abcd" || !stored.ExpiresAt.Equal(due) ||
		stored.State != core.MediaUserExpiryScheduled || stored.Action != core.MediaUserExpiryDisable || stored.ID != scheduled.ID {
		t.Fatalf("stored expiry = %+v", stored)
	}
	if _, err := f.claim(t, due.Add(-time.Microsecond)); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("claim before the date = %v", err)
	}
	first, err := f.claim(t, due)
	if err != nil || first.ID != scheduled.ID || first.Attempts != 1 {
		t.Fatalf("claim = %+v, %v", first, err)
	}
	if _, claimErr := f.claim(t, due.Add(30*time.Second)); !errors.Is(claimErr, core.ErrNotFound) {
		t.Fatalf("claim under a live lease = %v", claimErr)
	}
	// A crashed worker's lease lapses, and its late settlement is refused.
	second, err := f.claim(t, due.Add(time.Minute))
	if err != nil || second.Attempts != 2 {
		t.Fatalf("claim after the lease = %+v, %v", second, err)
	}
	retry := core.MediaUserExpirySettlement{
		ID: first.ID, LeaseToken: first.LeaseToken, Outcome: core.MediaUserExpiryOutcomeRetry,
		LastError: "media server get_user: unavailable", At: due, NextAttemptAt: due.Add(time.Hour),
	}
	if settleErr := f.store.SettleMediaUserExpiry(t.Context(), retry); !errors.Is(settleErr, core.ErrNotFound) {
		t.Fatalf("settlement with a lapsed lease = %v", settleErr)
	}
	retry.LeaseToken = second.LeaseToken
	if settleErr := f.store.SettleMediaUserExpiry(t.Context(), retry); settleErr != nil {
		t.Fatalf("settle retry: %v", settleErr)
	}
	if stored = f.only(t); stored.State != core.MediaUserExpiryScheduled || stored.LastError != retry.LastError || stored.LeaseToken != "" {
		t.Fatalf("after retry = %+v", stored)
	}
	if _, claimErr := f.claim(t, due.Add(59*time.Minute)); !errors.Is(claimErr, core.ErrNotFound) {
		t.Fatalf("claim before the retry = %v", claimErr)
	}
	third, err := f.claim(t, due.Add(time.Hour))
	if err != nil {
		t.Fatalf("claim retry: %v", err)
	}
	busy := core.MediaUserExpirySettlement{
		ID: third.ID, LeaseToken: third.LeaseToken, Outcome: core.MediaUserExpiryOutcomeRetry, NotAsked: true,
		LastError: "busy", At: due.Add(time.Hour), NextAttemptAt: due.Add(time.Hour),
	}
	if busyErr := f.store.SettleMediaUserExpiry(t.Context(), busy); busyErr != nil {
		t.Fatalf("settle an attempt that never started: %v", busyErr)
	}
	attempts := third.Attempts
	if third, err = f.claim(t, due.Add(time.Hour)); err != nil || third.Attempts != attempts {
		t.Fatalf("claim after it = %+v, %v, want attempt %d again", third, err, attempts)
	}
	applied := core.MediaUserExpirySettlement{
		ID: third.ID, LeaseToken: third.LeaseToken, Outcome: core.MediaUserExpiryOutcomeApplied, At: due, NextAttemptAt: due,
	}
	if err := f.store.SettleMediaUserExpiry(t.Context(), applied); err != nil {
		t.Fatalf("settle applied: %v", err)
	}
	if stored = f.only(t); stored.State != core.MediaUserExpiryApplied || stored.LastError != "" {
		t.Fatalf("after applying = %+v", stored)
	}
	if _, err := f.claim(t, due.AddDate(1, 0, 0)); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("claim of an applied expiry = %v", err)
	}
	// Extending an applied expiry schedules it again under the same record.
	f.schedule(t, stored.MediaUserID, due.AddDate(0, 1, 0))
	if extended := f.only(t); extended.State != core.MediaUserExpiryScheduled || extended.Attempts != 0 || extended.ID != scheduled.ID {
		t.Fatalf("extended = %+v", extended)
	}
}

func testExpiryLeaseConflicts(t *testing.T, f expiryFixture) {
	t.Helper()
	userID := mustID(t)
	f.schedule(t, userID, f.now)
	if _, err := f.claim(t, f.now); err != nil {
		t.Fatalf("claim: %v", err)
	}
	later, err := core.NewMediaUserExpiry(f.serverID, userID, "sam", core.MediaUserExpiryDelete, f.now.Add(time.Hour), f.now.Add(time.Second))
	if err != nil {
		t.Fatalf("NewMediaUserExpiry: %v", err)
	}
	if err := f.store.SetMediaUserExpiry(t.Context(), later); !errors.Is(err, core.ErrMediaUserExpiryLeased) {
		t.Fatalf("set under a lease = %v", err)
	}
	if err := f.store.ClearMediaUserExpiry(t.Context(), f.serverID, userID, f.now.Add(time.Second)); !errors.Is(err, core.ErrMediaUserExpiryLeased) {
		t.Fatalf("clear under a lease = %v", err)
	}
	if err := f.store.ClearMediaUserExpiry(t.Context(), f.serverID, userID, f.now.Add(time.Minute)); err != nil {
		t.Fatalf("clear after the lease: %v", err)
	}
	if err := f.store.ClearMediaUserExpiry(t.Context(), f.serverID, userID, f.now); err != nil {
		t.Fatalf("clear again: %v", err)
	}
}

func testExpiryForget(t *testing.T, f expiryFixture) {
	t.Helper()
	userID := mustID(t)
	f.schedule(t, userID, f.now)
	if err := f.store.ForgetMediaUserExpiry(t.Context(), f.serverID, userID, f.now.Add(-time.Microsecond)); err != nil {
		t.Fatalf("forget before the date: %v", err)
	}
	f.only(t)
	claimed, err := f.claim(t, f.now)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	for token, want := range map[string]bool{claimed.LeaseToken: true, mustID(t): false, "": false} {
		if held, holdErr := f.store.HoldsMediaUserExpiry(t.Context(), claimed.ID, token); holdErr != nil || held != want {
			t.Fatalf("holds %q = %t, %v; want %t", token, held, holdErr, want)
		}
	}
	removed := core.MediaUserExpirySettlement{ID: claimed.ID, LeaseToken: claimed.LeaseToken, Outcome: core.MediaUserExpiryOutcomeRemoved}
	if settleErr := f.store.SettleMediaUserExpiry(t.Context(), removed); settleErr != nil {
		t.Fatalf("settle removed: %v", settleErr)
	}
	// A due record goes even under a live lease: its worker then finds the claim gone.
	f.schedule(t, userID, f.now)
	leased, err := f.claim(t, f.now)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if forgetErr := f.store.ForgetMediaUserExpiry(t.Context(), f.serverID, userID, f.now); forgetErr != nil {
		t.Fatalf("forget due: %v", forgetErr)
	}
	if held, holdErr := f.store.HoldsMediaUserExpiry(t.Context(), leased.ID, leased.LeaseToken); holdErr != nil || held {
		t.Fatalf("holds a forgotten record = %t, %v", held, holdErr)
	}
	f.schedule(t, userID, f.now.Add(time.Hour))
	if forgetErr := f.store.ForgetMediaUserExpiry(t.Context(), f.serverID, userID, time.Time{}); forgetErr != nil {
		t.Fatalf("forget: %v", forgetErr)
	}
	expiries, err := f.store.ListMediaUserExpiries(t.Context(), f.serverID)
	if err != nil || len(expiries) != 0 {
		t.Fatalf("expiries = %+v, %v; want none", expiries, err)
	}
}

func testExpiryConcurrentClaims(t *testing.T, f expiryFixture) {
	t.Helper()
	const rows, workers = 4, 8
	for range rows {
		f.schedule(t, mustID(t), f.now)
	}
	leases := make([]string, workers)
	for index := range leases {
		leases[index] = mustID(t)
	}
	claims := make(chan string, workers)
	var group sync.WaitGroup
	for _, token := range leases {
		group.Go(func() {
			lease := core.MediaUserExpiryLease{Token: token, ExpiresAt: f.now.Add(time.Minute)}
			claimed, err := f.store.ClaimMediaUserExpiry(context.Background(), lease, f.now)
			if err == nil {
				claims <- claimed.ID
			} else if !errors.Is(err, core.ErrNotFound) {
				t.Errorf("claim: %v", err)
			}
		})
	}
	group.Wait()
	close(claims)
	seen := make(map[string]bool, rows)
	for id := range claims {
		if seen[id] {
			t.Fatalf("expiry %s was claimed twice", id)
		}
		seen[id] = true
	}
	if len(seen) != rows {
		t.Fatalf("claimed %d expiries, want %d", len(seen), rows)
	}
	expiries, err := f.store.ListMediaUserExpiries(t.Context(), f.serverID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, expiry := range expiries {
		if err := f.store.ForgetMediaUserExpiry(t.Context(), f.serverID, expiry.MediaUserID, time.Time{}); err != nil {
			t.Fatalf("clean up: %v", err)
		}
	}
}
