package invite_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/invite"
	"github.com/BonzTM/bloom/internal/testutil"
)

// reservingStore fails the last write of a signup and keeps its reservation.
type reservingStore struct {
	*fakeStore
	released []string
}

func (s *reservingStore) CompleteInviteProvisioningCleanup(_ context.Context, id, token string) error {
	s.released = append(s.released, id+"/"+token)
	return nil
}

// The use goes back only after the user is gone, or after the record of the user
// that stays is stored.
func TestFailedLastWriteReleasesTheUseAfterTheUndo(t *testing.T) {
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	for name, testCase := range map[string]struct {
		deleteErr, recordErr error
		failures, released   int
	}{
		"user removed":          {released: 1},
		"user stays, recorded":  {deleteErr: errors.New("refused"), failures: 1, released: 1},
		"user stays, no record": {deleteErr: errors.New("refused"), recordErr: errors.New("database down")},
	} {
		t.Run(name, func(t *testing.T) {
			held := &core.InviteReservationError{ID: "reservation", Token: "token", Err: errors.New("write failed")}
			store := &reservingStore{fakeStore: &fakeStore{invite: activeInvite(now), failCommit: held, failureErr: testCase.recordErr}}
			provisioner := &fakeProvisioner{deleteErr: testCase.deleteErr}
			service, err := invite.NewService(store, store, defaultServers(), fakeAcquirer{provisioner},
				testutil.NewFakeClock(now), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Accept(t.Context(), "", validCode(t), "new-user", "Th1s-is-a-unique-password!")
			if !errors.Is(err, held) || errors.Is(err, core.ErrInviteProvisioningPending) != (testCase.deleteErr != nil) {
				t.Fatalf("Accept = %v", err)
			}
			if len(store.failures) != testCase.failures || len(store.released) != testCase.released {
				t.Fatalf("failures = %d, released = %v; want %d and %d", len(store.failures), store.released, testCase.failures, testCase.released)
			}
			if testCase.released == 1 && store.released[0] != "reservation/token" {
				t.Fatalf("released %v", store.released)
			}
		})
	}
}
