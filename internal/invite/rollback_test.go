package invite_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func (p *fakeProvisioner) ListManagedUsers(context.Context) (core.ManagedMediaUsers, error) {
	return p.listed, p.listErr
}

func (*fakeProvisioner) FindManagedUser(context.Context, string) (core.ManagedMediaUser, bool, error) {
	return core.ManagedMediaUser{}, false, nil
}

// A rollback whose delete is answered "not found" is finished only when the
// media server's user list proves the user is gone.
func TestRollbackConfirmsANotFoundDelete(t *testing.T) {
	const created = "55555555-5555-4555-8555-555555555555"
	other := core.ManagedMediaUser{ID: "66666666-6666-4666-8666-666666666666", Name: "root"}
	for name, testCase := range map[string]struct {
		listed  core.ManagedMediaUsers
		listErr error
		pending bool
	}{
		"still listed":   {listed: core.ManagedMediaUsers{Users: []core.ManagedMediaUser{other, {ID: created}}}, pending: true},
		"unreadable row": {listed: core.ManagedMediaUsers{Users: []core.ManagedMediaUser{other}, Skipped: 1}, pending: true},
		"list fails":     {listErr: errors.New("404 everywhere"), pending: true},
		"proven absent":  {listed: core.ManagedMediaUsers{Users: []core.ManagedMediaUser{other}}},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
			store := &fakeStore{invite: activeInvite(now)}
			provisioner := &fakeProvisioner{
				policyErr: errors.New("policy failed"), deleteErr: core.ErrNotFound, listed: testCase.listed, listErr: testCase.listErr,
			}
			_, err := newService(t, store, defaultServers(), provisioner, now).
				Accept(t.Context(), "", validCode(t), "new-user", "Th1s-is-a-unique-password!")
			if err == nil || (len(store.failures) == 1) != testCase.pending {
				t.Fatalf("Accept = %v with %d durable failures, want pending %t", err, len(store.failures), testCase.pending)
			}
		})
	}
}

// Without the lock, another writer may be changing the user. So the signup neither
// writes nor deletes, and leaves the cleanup to the reconciler.
func TestSignupLocksTheUserBeforeItsPolicy(t *testing.T) {
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	store := &fakeStore{invite: activeInvite(now), lockErr: core.NewMediaUserBusyError()}
	provisioner := &fakeProvisioner{}
	_, err := newService(t, store, defaultServers(), provisioner, now).
		Accept(t.Context(), "", validCode(t), "new-user", "Th1s-is-a-unique-password!")
	if !errors.Is(err, core.ErrInviteProvisioningPending) || provisioner.policies != 0 || provisioner.deleted != 0 || len(store.failures) != 1 {
		t.Fatalf("Accept = %v, %d policy writes, %d deletes, %d stored cleanups; want only the stored cleanup",
			err, provisioner.policies, provisioner.deleted, len(store.failures))
	}
}
