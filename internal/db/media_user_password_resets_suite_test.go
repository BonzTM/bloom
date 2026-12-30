package db_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func runPasswordResetEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	now := core.NormalizeTime(time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC))
	account := core.Account{ID: mustID(t), Username: "resetter-" + mustID(t), CreatedAt: now}
	if err := accounts.CreateAccount(t.Context(), account); err != nil {
		t.Fatalf("create account: %v", err)
	}
	fixture := newExpiryFixture(t, pool, driver)
	store, err := db.NewMediaUserPasswordResetStore(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaUserPasswordResetStore: %v", err)
	}
	reset := core.MediaUserPasswordReset{
		MediaServerID: fixture.serverID, MediaUserID: mustID(t), Username: "sam", CreatedBy: account.ID,
		CreatedAt: now, ExpiresAt: now.Add(core.MediaUserPasswordResetLifetime),
	}
	t.Run("password reset is replaced, claimed once, and never revived", func(t *testing.T) {
		testPasswordResetLifecycle(t, store, reset)
	})
	t.Run("concurrent password reset redemptions have one winner", func(t *testing.T) {
		testPasswordResetSingleUse(t, store, reset)
	})
	t.Run("password reset stores only a digest", func(t *testing.T) {
		testPasswordResetDigest(t, pool, store, reset)
	})
}

func resetCode(t *testing.T) (string, [sha256.Size]byte) {
	t.Helper()
	code, hash, err := core.NewInviteCode()
	if err != nil {
		t.Fatal(err)
	}
	return code, hash
}

func testPasswordResetLifecycle(t *testing.T, store db.MediaUserPasswordResetStore, reset core.MediaUserPasswordReset) {
	t.Helper()
	_, first := resetCode(t)
	_, second := resetCode(t)
	for _, hash := range [][sha256.Size]byte{first, second} {
		if err := store.ReplaceMediaUserPasswordReset(t.Context(), reset, hash); err != nil {
			t.Fatalf("replace: %v", err)
		}
	}
	if _, err := store.FindMediaUserPasswordReset(t.Context(), first, reset.CreatedAt); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("superseded link = %v, want not found", err)
	}
	got, err := store.FindMediaUserPasswordReset(t.Context(), second, reset.ExpiresAt.Add(-time.Microsecond))
	if err != nil || got != reset {
		t.Fatalf("find = %+v, %v; want %+v", got, err, reset)
	}
	token := mustID(t)
	if _, findErr := store.FindMediaUserPasswordReset(t.Context(), second, reset.ExpiresAt); !errors.Is(findErr, core.ErrNotFound) {
		t.Fatalf("find at expiry = %v", findErr)
	}
	if claimErr := store.ClaimMediaUserPasswordReset(t.Context(), second, token, reset.ExpiresAt); !errors.Is(claimErr, core.ErrNotFound) {
		t.Fatalf("claim at expiry = %v", claimErr)
	}
	claim := func(hash [sha256.Size]byte) error {
		return store.ClaimMediaUserPasswordReset(t.Context(), hash, token, reset.CreatedAt)
	}
	settle := func(hash [sha256.Size]byte, used bool) {
		t.Helper()
		if settleErr := store.SettleMediaUserPasswordReset(t.Context(), hash, token, used); settleErr != nil {
			t.Fatalf("settle: %v", settleErr)
		}
	}
	if claimErr := claim(second); claimErr != nil {
		t.Fatalf("claim: %v", claimErr)
	}
	if claimErr := claim(second); !errors.Is(claimErr, core.ErrNotFound) {
		t.Fatalf("second claim = %v", claimErr)
	}
	settle(second, false)
	if claimErr := claim(second); claimErr != nil {
		t.Fatalf("claim after release: %v", claimErr)
	}
	// Link two is issued and used while link one is still being redeemed.
	// Releasing link one afterwards must not bring it back.
	if replaceErr := store.ReplaceMediaUserPasswordReset(t.Context(), reset, first); replaceErr != nil {
		t.Fatalf("replace: %v", replaceErr)
	}
	settle(second, false)
	if claimErr := claim(second); !errors.Is(claimErr, core.ErrNotFound) {
		t.Fatalf("claim of a voided link = %v", claimErr)
	}
	if claimErr := claim(first); claimErr != nil {
		t.Fatalf("claim of the newer link: %v", claimErr)
	}
	settle(first, true)
	settle(second, false)
	for _, hash := range [][sha256.Size]byte{first, second} {
		if claimErr := claim(hash); !errors.Is(claimErr, core.ErrNotFound) {
			t.Fatalf("claim after use = %v", claimErr)
		}
	}
	tooLong := reset
	tooLong.ExpiresAt = reset.ExpiresAt.Add(time.Second)
	if replaceErr := store.ReplaceMediaUserPasswordReset(t.Context(), tooLong, second); !errors.Is(replaceErr, core.ErrInvalidArgument) {
		t.Fatalf("replace beyond the lifetime = %v", replaceErr)
	}
}

func testPasswordResetSingleUse(t *testing.T, store db.MediaUserPasswordResetStore, reset core.MediaUserPasswordReset) {
	t.Helper()
	_, hash := resetCode(t)
	if err := store.ReplaceMediaUserPasswordReset(t.Context(), reset, hash); err != nil {
		t.Fatalf("replace: %v", err)
	}
	var winners atomic.Int32
	var group sync.WaitGroup
	tokens := make([]string, 6)
	for index := range tokens {
		tokens[index] = mustID(t)
	}
	for index := range tokens {
		group.Go(func() {
			err := store.ClaimMediaUserPasswordReset(context.Background(), hash, tokens[index], reset.CreatedAt)
			if err == nil {
				winners.Add(1)
			} else if !errors.Is(err, core.ErrNotFound) {
				t.Errorf("claim: %v", err)
			}
		})
	}
	group.Wait()
	if winners.Load() != 1 {
		t.Fatalf("%d redemptions won, want 1", winners.Load())
	}
}

func testPasswordResetDigest(
	t *testing.T, pool *sql.DB, store db.MediaUserPasswordResetStore, reset core.MediaUserPasswordReset,
) {
	t.Helper()
	code, hash := resetCode(t)
	if err := store.ReplaceMediaUserPasswordReset(t.Context(), reset, hash); err != nil {
		t.Fatalf("replace: %v", err)
	}
	var stored []byte
	if err := pool.QueryRowContext(t.Context(),
		"SELECT code_hash FROM media_user_password_resets WHERE media_user_id = $1", reset.MediaUserID,
	).Scan(&stored); err != nil {
		t.Fatalf("read digest: %v", err)
	}
	if string(stored) != string(hash[:]) || string(stored) == code {
		t.Fatal("stored value is not the code's digest")
	}
	// Making any link drops the expired ones.
	later := reset
	later.MediaUserID, later.CreatedAt, later.ExpiresAt = mustID(t), reset.ExpiresAt, reset.ExpiresAt.Add(time.Hour)
	_, next := resetCode(t)
	if err := store.ReplaceMediaUserPasswordReset(t.Context(), later, next); err != nil {
		t.Fatalf("replace: %v", err)
	}
	var rows int
	if err := pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM media_user_password_resets").Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("rows = %d, %v; want 1", rows, err)
	}
}
