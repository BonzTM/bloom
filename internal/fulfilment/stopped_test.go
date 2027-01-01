package fulfilment

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// A dispatch that stopped halfway goes back to its manager, so it waits in the
// queue of that one and not in the queue of the manager that its profile names now.
func TestStoppedDispatchWaitsAtItsOwnManager(t *testing.T) {
	for name, test := range map[string]struct{ stoppedAt, profile string }{
		"the profile names one that hangs": {stoppedAt: healthyID, profile: hangingID},
		"the earlier one hangs":            {stoppedAt: hangingID, profile: healthyID},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &twoManagers{managerFixture: &managerFixture{}}
				f.add(1, healthyID, core.RequestApproved)
				f.add(1, test.profile, core.RequestApproved) // It is newer, so it comes first.
				f.requests[1].DownloadManagerID = test.stoppedAt
				f.requests[1].DispatchLeaseToken, f.requests[1].DispatchLeaseExpiresAt = "stopped", new(time.Now())
				f.add(1, hangingID, core.RequestApproved)
				f.start(t, time.Minute)
				time.Sleep(time.Second)
				if got := f.status(0); got != core.RequestAvailable {
					t.Errorf("the other request at the working manager is %q after 1 second", got)
				}
				if got := f.status(1); (got == core.RequestAvailable) != (test.stoppedAt == healthyID) {
					t.Errorf("the request that stopped at manager %s is %q after 1 second", test.stoppedAt, got)
				}
			})
		})
	}
}

func TestRequestThatChangedItsManagerInTheQueueMovesThere(t *testing.T) {
	f := newManagerFixture(t)
	manager := f.manager(t)
	queued := f.requests[0]
	queued.DownloadManagerID = hangingID
	if err := manager.dispatch(t.Context(), queued); err != nil || f.addCalls != 0 {
		t.Errorf("dispatch in the old queue = %v with %d additions, want none", err, f.addCalls)
	}
	if err := manager.dispatchBatch(t.Context()); err != nil || !slices.Equal(f.addManagerIDs, []string{testManagerID}) {
		t.Errorf("the next pass = %v, sent to %v", err, f.addManagerIDs)
	}
}

func TestQueueKeepsTheNewerDispatchOfARequest(t *testing.T) {
	release := make(chan struct{})
	var items []string
	queue := newLanes(func(_ context.Context, request core.MediaRequest) error {
		<-release
		items = append(items, request.DownloadManagerItemID)
		return nil
	}, nil)
	for _, request := range []core.MediaRequest{
		{ID: "a", DownloadManagerItemID: "1"}, {ID: "b", DownloadManagerItemID: "2"}, {ID: "b", DownloadManagerItemID: "3"},
	} {
		queue.add(t.Context(), healthyID, request)
	}
	close(release)
	queue.wait()
	if !slices.Equal(items, []string{"1", "3"}) {
		t.Errorf("checked the items %v, want 1 and then only the newer 3", items)
	}
}
