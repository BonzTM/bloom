package invite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

type listingProvisioner struct {
	*reconcilerProvisioner
	users core.ManagedMediaUsers
	err   error
}

func (p listingProvisioner) ListManagedUsers(context.Context) (core.ManagedMediaUsers, error) {
	return p.users, p.err
}

func (listingProvisioner) FindManagedUser(context.Context, string) (core.ManagedMediaUser, bool, error) {
	return core.ManagedMediaUser{}, false, nil
}

type listingAcquirer struct{ provisioner listingProvisioner }

func (a listingAcquirer) AcquireUserProvisioner(context.Context, string) (core.MediaUserProvisioner, func(), error) {
	return a.provisioner, func() {}, nil
}

// A signup that stopped before Bloom knew its user gives the use back only when
// the media server proves that nobody has the name.
func TestReconcilerSettlesASignupWithoutAKnownUser(t *testing.T) {
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	other := core.ManagedMediaUser{ID: "88888888-8888-4888-8888-888888888888", Name: "root"}
	for name, testCase := range map[string]struct {
		users              core.ManagedMediaUsers
		err                error
		released, terminal bool
		message            string
	}{
		"nobody has the name": {users: core.ManagedMediaUsers{Users: []core.ManagedMediaUser{other}}, released: true},
		"somebody has the name, in another case": {
			users:    core.ManagedMediaUsers{Users: []core.ManagedMediaUser{other, {Name: "New-User"}}, Skipped: 1},
			terminal: true, message: errManualResolution.Error(),
		},
		"a record is unreadable": {
			users: core.ManagedMediaUsers{Users: []core.ManagedMediaUser{other}, Skipped: 1}, message: errUserListIncomplete.Error(),
		},
		"the list is empty":  {message: errUserListIncomplete.Error()},
		"the server is down": {err: errors.New("down"), message: "media server reconciliation failed"},
	} {
		t.Run(name, func(t *testing.T) {
			failure := reconciliationFixture(now, core.InviteProvisioningCreateAmbiguous)
			failure.MediaUserID, failure.MediaUserOwned = "", false
			store := &reconcilerStore{failure: failure}
			provisioner := listingProvisioner{&reconcilerProvisioner{}, testCase.users, testCase.err}
			worker := newTestReconciler(t, now, store, provisioner.reconcilerProvisioner, &reconcilerMetrics{})
			worker.deps.Provisioners = listingAcquirer{provisioner}
			if err := worker.runOnce(t.Context()); (err == nil) != testCase.released {
				t.Fatalf("runOnce = %v, want released %t", err, testCase.released)
			}
			if store.cleanupDone != testCase.released || store.terminal != testCase.terminal ||
				store.lastError != testCase.message || provisioner.deleted != 0 {
				t.Fatalf("store = %+v, deletes = %d", store, provisioner.deleted)
			}
		})
	}
}

// slowClaim returns a claim only after its lease has ended.
type slowClaim struct{ *reconcilerStore }

func (s slowClaim) ClaimInviteProvisioningFailure(
	ctx context.Context, lease core.InviteProvisioningLease, at time.Time,
) (core.InviteProvisioningFailure, error) {
	failure, err := s.reconcilerStore.ClaimInviteProvisioningFailure(ctx, lease, at)
	time.Sleep(60 * time.Millisecond)
	return failure, err
}

func TestReconcilerDeletesNobodyAfterItsClaimEnded(t *testing.T) {
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	store := &reconcilerStore{failure: reconciliationFixture(now, core.InviteProvisioningCleanupFailed)}
	provisioner := &reconcilerProvisioner{}
	worker := newTestReconcilerWithConfig(t, now, store, provisioner, &reconcilerMetrics{}, ReconcilerConfig{
		Interval: time.Second, OperationTime: 10 * time.Millisecond, StoreTimeout: 10 * time.Millisecond, LeaseDuration: 50 * time.Millisecond,
	})
	worker.deps.Store = slowClaim{store}
	if err := worker.runOnce(t.Context()); err == nil || provisioner.deleted != 0 || store.cleanupDone {
		t.Fatalf("runOnce = %v with %d deletes, want none after the claim ended", err, provisioner.deleted)
	}
}

// Bloom found no free place to ask who has the name. That is no attempt, and it
// says nothing about the user.
func TestReconcilerGivesTheAttemptBackForAnUnknownUser(t *testing.T) {
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	failure := reconciliationFixture(now, core.InviteProvisioningCreateAmbiguous)
	failure.MediaUserID, failure.MediaUserOwned = "", false
	failure.Attempts = core.MaxInviteProvisioningAttempts
	store := &reconcilerStore{failure: failure}
	worker := newTestReconciler(t, now, store, &reconcilerProvisioner{}, &reconcilerMetrics{})
	worker.deps.Provisioners = refusingAcquirer{core.NotAsked(errors.New("no free place"))}
	if err := worker.runOnce(t.Context()); err == nil {
		t.Fatal("runOnce succeeded")
	}
	if !store.postponed || store.rescheduled || store.cleanupDone {
		t.Fatalf("store = %+v, want the attempt given back and the use still reserved", store)
	}
}
