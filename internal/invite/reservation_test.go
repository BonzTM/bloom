package invite_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// After a failed last write, the store gives the signup back. The service undoes
// what it may, tells the store the result, and adds no record of its own.
func TestFailedLastWriteLeavesTheRecordToTheStore(t *testing.T) {
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	cause := errors.New("write failed")
	for name, testCase := range map[string]struct {
		handsOff  bool
		deleteErr error
		deletes   int
		settled   bool
		pending   bool
	}{
		"user removed":           {deletes: 1, settled: true},
		"user stays":             {deleteErr: errors.New("refused"), deletes: 1, settled: true, pending: true},
		"reservation not proven": {handsOff: true},
	} {
		t.Run(name, func(t *testing.T) {
			var result error
			left := &core.InviteReservationError{Err: cause}
			if !testCase.handsOff {
				left.Settle = func(_ context.Context, err error) error { result = err; return err }
			}
			store := &fakeStore{invite: activeInvite(now), failCommit: left}
			provisioner := &fakeProvisioner{deleteErr: testCase.deleteErr}
			_, err := newService(t, store, defaultServers(), provisioner, now).
				Accept(t.Context(), "", validCode(t), "new-user", "Th1s-is-a-unique-password!")
			_, pending := errors.AsType[*core.InviteProvisioningError](result)
			if !errors.Is(err, cause) || (result != nil) != testCase.settled || pending != testCase.pending {
				t.Fatalf("Accept = %v, settled with %v", err, result)
			}
			if provisioner.deleted != testCase.deletes || len(store.failures) != 0 || store.recordAttempts != 0 {
				t.Fatalf("%d deletes, %d records; want %d and none", provisioner.deleted, store.recordAttempts, testCase.deletes)
			}
		})
	}
}
