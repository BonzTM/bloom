package mediauser_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/mediauser"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// The media server replaces the whole user on every write. An operator who
// saves limits while the worker disables the same person must not undo it.
func TestSavingLimitsDoesNotUndoAnExpiry(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	f.clock.Advance(time.Hour)
	var worker sync.WaitGroup
	var once sync.Once
	f.servers.duringWrite = func() {
		once.Do(func() {
			// The operator has read the user and not yet written it back.
			worker.Go(func() { f.pass(t) })
			time.Sleep(50 * time.Millisecond)
		})
	}
	change := core.MediaUserPolicyChange{Limits: core.MediaUserLimits{MaxActiveSessions: new(2)}}
	if err := f.people.Update(t.Context(), accountID, sam, change); err != nil {
		t.Fatalf("Update: %v", err)
	}
	worker.Wait()
	if got := f.servers.users[samID]; !got.Disabled || got.MaxActiveSessions != 2 {
		t.Fatalf("user = %+v, want both changes", got)
	}
	if state := f.expiries.rows[samID].State; state != core.MediaUserExpiryApplied {
		t.Fatalf("expiry state = %s", state)
	}
}

func TestExpirerSettlesOnlyAfterSeeingTheUserDisabled(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	f.clock.Advance(time.Hour)
	f.servers.keepEnabled = true
	f.pass(t)
	if row := f.expiries.rows[samID]; row.State != core.MediaUserExpiryScheduled || row.LastError != "the media server did not keep the user disabled" {
		t.Fatalf("row = %+v, want a retry", row)
	}
	f.servers.keepEnabled = false
	f.clock.Advance(time.Hour)
	f.pass(t)
	if !f.servers.users[samID].Disabled || f.expiries.rows[samID].State != core.MediaUserExpiryApplied {
		t.Fatalf("user = %+v, row = %+v", f.servers.users[samID], f.expiries.rows[samID])
	}
}

func TestDeleteAnsweredNotFoundKeepsTheExpiry(t *testing.T) {
	f := newExpirerFixture(t)
	f.servers.skipped = 0
	f.schedule(t, core.MediaUserExpiryDelete)
	f.servers.deny404 = true
	if err := f.people.Delete(t.Context(), accountID, sam); !errors.Is(err, core.ErrMediaUserRemovalUnconfirmed) {
		t.Fatalf("Delete = %v, want unconfirmed", err)
	}
	f.clock.Advance(time.Hour)
	f.pass(t)
	if row := f.expiries.rows[samID]; row.State != core.MediaUserExpiryScheduled || row.LastError == "" {
		t.Fatalf("row = %+v, want a retry", row)
	}
	f.assertAudit(t, telemetry.AuditFailure, "not_confirmed")
	f.servers.deny404, f.audits = false, nil
	f.clock.Advance(time.Hour)
	f.pass(t)
	if _, exists := f.servers.users[samID]; exists || len(f.expiries.rows) != 0 {
		t.Fatalf("users = %+v, expiries = %+v", f.servers.users, f.expiries.rows)
	}
	f.assertAudit(t, telemetry.AuditSuccess, "deleted")
	// Deleting someone the full list proves absent is done, not an error.
	if err := f.people.Delete(t.Context(), accountID, sam); err != nil {
		t.Fatalf("Delete of an absent user = %v", err)
	}
}

func TestEnablingAnswersAnExpiryWhoseSettlementWasLost(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	f.clock.Advance(time.Hour)
	f.expiries.settleErr = errors.New("database restarted")
	f.pass(t)
	f.expiries.settleErr = nil
	enable := core.MediaUserPolicyChange{Disabled: new(false)}
	if err := f.people.Update(t.Context(), accountID, sam, enable); err != nil {
		t.Fatalf("enable: %v", err)
	}
	f.clock.Advance(24 * time.Hour)
	f.pass(t)
	if f.servers.users[samID].Disabled {
		t.Fatal("the next pass disabled a person an operator had enabled")
	}
}

func TestEnablingWinsOverAWorkerThatIsStillWaiting(t *testing.T) {
	f := newExpirerFixture(t)
	f.schedule(t, core.MediaUserExpiryDisable)
	f.clock.Advance(time.Hour)
	f.expiries.beforeHolds = func() { delete(f.expiries.rows, samID) }
	f.pass(t)
	if f.servers.users[samID].Disabled || len(f.servers.writes) != 0 || len(f.audits) != 0 {
		t.Fatalf("user = %+v, writes = %v, audits = %+v", f.servers.users[samID], f.servers.writes, f.audits)
	}
}

func TestVoidedResetLinkIsNotRevivedByItsOwnFailure(t *testing.T) {
	f := newExpirerFixture(t)
	first := f.newReset(t)
	replaced := make(chan mediauser.CreatedReset, 1)
	f.servers.duringWrite = func() {
		f.servers.duringWrite = nil
		go func() {
			created, err := f.people.CreatePasswordReset(context.WithoutCancel(t.Context()), sam, core.SessionProof{AccountID: accountID})
			if err != nil {
				t.Errorf("CreatePasswordReset: %v", err)
			}
			replaced <- created
		}()
		// A new link handed out now would not stop the write in progress.
		select {
		case created := <-replaced:
			replaced <- created
			t.Error("a new link was created while an older one was setting a password")
		case <-time.After(50 * time.Millisecond):
		}
	}
	f.servers.writeErr = &core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "set_user_password"}
	if _, err := f.people.RedeemPasswordReset(t.Context(), first, newPassword); err == nil {
		t.Fatal("redeem against a failing server succeeded")
	}
	second := (<-replaced).Code
	f.servers.writeErr = nil
	if _, err := f.people.RedeemPasswordReset(t.Context(), first, newPassword); !errors.Is(err, core.ErrPasswordResetUnavailable) {
		t.Fatalf("voided link = %v, want unavailable", err)
	}
	if _, err := f.people.RedeemPasswordReset(t.Context(), second, newPassword); err != nil {
		t.Fatalf("newer link = %v", err)
	}
	if _, err := f.people.RedeemPasswordReset(t.Context(), first, newPassword); !errors.Is(err, core.ErrPasswordResetUnavailable) {
		t.Fatalf("voided link after use of the newer one = %v", err)
	}
}

func TestLibraryChangeIsRefusedForABlockList(t *testing.T) {
	f := newExpirerFixture(t)
	blocked := f.servers.users[samID]
	blocked.BlockedLibraryIDs = []string{movies}
	f.servers.users[samID] = blocked
	change := core.MediaUserPolicyChange{Libraries: &core.MediaUserLibraryAccess{All: true}}
	if err := f.people.Update(t.Context(), accountID, sam, change); !errors.Is(err, core.ErrMediaUserLibrariesBlocked) {
		t.Fatalf("Update = %v", err)
	}
	if len(f.servers.writes) != 0 {
		t.Fatalf("writes = %v", f.servers.writes)
	}
}
