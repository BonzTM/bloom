package db_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

// testInviteAccountDuration proves that the end of a timed account is stored
// with its redemption, by a normal signup and by a recovered one.
func testInviteAccountDuration(
	t *testing.T, pool *sql.DB, driver config.Driver, store core.InviteStore, accountID, serverID string, now time.Time,
) {
	t.Helper()
	expiries, err := db.NewMediaUserExpiryStore(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaUserExpiryStore: %v", err)
	}
	invite := timedInvite(t, serverID, accountID, now)
	_, hash, err := core.NewInviteCode()
	if err != nil {
		t.Fatal(err)
	}
	if createErr := store.CreateInvite(t.Context(), invite, hash); createErr != nil {
		t.Fatalf("CreateInvite: %v", createErr)
	}
	signedUp := now.Add(time.Hour)
	redemption := core.InviteRedemption{
		ID: mustID(t), InviteID: invite.ID, MediaServerID: serverID,
		MediaUserID: mustID(t), Username: "timed-user", RedeemedAt: signedUp,
	}
	if _, redeemErr := store.RedeemInvite(t.Context(), inviteSignup(hash), testutil.NewFakeClock(signedUp),
		func(context.Context, core.Invite, core.InviteUserLock) (core.InviteRedemption, error) {
			return redemption, nil
		}); redeemErr != nil {
		t.Fatalf("RedeemInvite: %v", redeemErr)
	}
	assertInviteExpiry(t, expiries, serverID, redemption.MediaUserID, signedUp.AddDate(0, 0, 30))

	// A redemption that does not commit leaves no end date behind.
	lost := redemption
	lost.MediaUserID = mustID(t)
	if _, redeemErr := store.RedeemInvite(t.Context(), inviteSignup(hash), testutil.NewFakeClock(signedUp),
		func(context.Context, core.Invite, core.InviteUserLock) (core.InviteRedemption, error) {
			return lost, nil
		}); redeemErr == nil {
		t.Fatal("RedeemInvite accepted a duplicate redemption id")
	}
	assertNoInviteExpiry(t, expiries, serverID, lost.MediaUserID)
	testRecoveredInviteAccess(t, expiries, store, invite, signedUp)
}

func testRecoveredInviteAccess(
	t *testing.T, expiries db.MediaUserExpiryStore, store core.InviteStore, invite core.Invite, signedUp time.Time,
) {
	t.Helper()
	failures, ok := store.(core.InviteProvisioningFailureStore)
	if !ok {
		t.Fatal("invite store lacks provisioning failure lease support")
	}
	failure := provisioningFailureFixture(t, invite, signedUp)
	failure.Reason = core.InviteProvisioningCreateAmbiguous
	if err := store.RecordInviteProvisioningFailure(t.Context(), failure); err != nil {
		t.Fatalf("record failure: %v", err)
	}
	provisioner := &inviteReconcileProvisioner{
		user: core.MediaUser{ID: failure.MediaUserID, Name: failure.Username}, found: true,
	}
	runInviteReconcilerPass(t, failures, provisioner, signedUp.Add(48*time.Hour))
	limits := provisioner.policy.Limits
	if provisioner.policy.Libraries == nil || provisioner.policy.Libraries.All || len(provisioner.policy.Libraries.IDs) != 1 ||
		limits.AllowDownloads == nil || *limits.AllowDownloads || limits.MaxActiveSessions == nil || *limits.MaxActiveSessions != 2 ||
		limits.AllowLiveTV != nil || limits.RemoteBitrateLimit != nil {
		t.Fatalf("recovered policy = %+v", provisioner.policy)
	}
	// The days count from the signup, not from its recovery two days later.
	assertInviteExpiry(t, expiries, invite.MediaServerID, failure.MediaUserID, signedUp.AddDate(0, 0, 30))
}

func timedInvite(t *testing.T, serverID, accountID string, now time.Time) core.Invite {
	t.Helper()
	return core.Invite{
		ID: mustID(t), MediaServerID: serverID, CreatedBy: accountID, Label: "Timed",
		LibraryIDs:  []string{"f137a2dd21bbc1b99aa5c0f6bf02a805"},
		Limits:      core.MediaUserLimits{AllowDownloads: new(false), MaxActiveSessions: new(2)},
		AccountDays: new(30), CreatedAt: now, UpdatedAt: now,
	}
}

func findInviteExpiry(
	t *testing.T, store core.MediaUserExpiryReader, serverID, userID string,
) (core.MediaUserExpiry, error) {
	t.Helper()
	expiries, err := store.ListMediaUserExpiries(t.Context(), serverID)
	if err != nil {
		t.Fatalf("ListMediaUserExpiries: %v", err)
	}
	for _, expiry := range expiries {
		if expiry.MediaUserID == userID {
			return expiry, nil
		}
	}
	return core.MediaUserExpiry{}, core.ErrNotFound
}

func assertInviteExpiry(t *testing.T, store core.MediaUserExpiryReader, serverID, userID string, want time.Time) {
	t.Helper()
	expiry, err := findInviteExpiry(t, store, serverID, userID)
	if err != nil || !expiry.ExpiresAt.Equal(want) || expiry.Action != core.MediaUserExpiryDisable ||
		expiry.State != core.MediaUserExpiryScheduled {
		t.Fatalf("expiry = %+v, %v; want %v", expiry, err, want)
	}
}

func assertNoInviteExpiry(t *testing.T, store core.MediaUserExpiryReader, serverID, userID string) {
	t.Helper()
	if expiry, err := findInviteExpiry(t, store, serverID, userID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expiry = %+v, %v; want none", expiry, err)
	}
}
