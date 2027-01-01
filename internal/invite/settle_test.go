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
