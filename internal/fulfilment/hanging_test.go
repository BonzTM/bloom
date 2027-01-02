package fulfilment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	hangingID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	healthyID = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	// The titles at these two are not there yet. Their checks take 100 and 150 milliseconds.
	slowID   = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	slowerID = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	// callLimit is how long a real call to a manager that hangs takes.
	callLimit = 10 * time.Second
)

// twoManagers has one download manager that takes calls and never answers, and
// one that works. The profile of a request names its manager.
type twoManagers struct {
	*managerFixture

	sent, checked []string
	pages         int
	// sending is how long an addition takes at the manager that works.
	sending time.Duration
}

func (f *twoManagers) GetRequestProfile(_ context.Context, id string) (core.RequestProfile, error) {
	return core.RequestProfile{ID: id, DownloadManagerInstance: id, QualityProfile: "1", RootFolder: "/movies"}, nil
}

func (f *twoManagers) Resolve(_ context.Context, name string) (core.DownloadManager, error) {
	return core.DownloadManager{ID: name, Kind: core.DownloadManagerKindRadarr}, nil
}

func (f *twoManagers) ListRequests(ctx context.Context, filter core.RequestListFilter) ([]core.MediaRequest, error) {
	all, err := f.managerFixture.ListRequests(ctx, filter)
	f.mu.Lock()
	f.pages++
	f.mu.Unlock()
	slices.SortFunc(all, func(a, b core.MediaRequest) int { return b.CreatedAt.Compare(a.CreatedAt) })
	if filter.After != nil {
		all = slices.DeleteFunc(all, func(r core.MediaRequest) bool { return !r.CreatedAt.Before(filter.After.CreatedAt) })
	}
	return all[:min(len(all), filter.PageSize)], err
}

func (f *twoManagers) Add(ctx context.Context, managerID string, title core.DownloadTitle, _ core.DownloadOptions) (string, error) {
	f.mu.Lock()
	f.sent = append(f.sent, title.ProviderID)
	f.mu.Unlock()
	if managerID == healthyID && f.sending > 0 {
		return "82", waitContext(ctx, f.sending)
	}
	return "82", answer(ctx, managerID)
}

func (f *twoManagers) Available(ctx context.Context, request core.MediaRequest) (bool, error) {
	f.mu.Lock()
	f.checked = append(f.checked, request.ProviderID)
	f.mu.Unlock()
	err := answer(ctx, request.DownloadManagerID)
	return request.DownloadManagerID != slowID && request.DownloadManagerID != slowerID, err
}

func answer(ctx context.Context, managerID string) error {
	switch managerID {
	case slowID:
		return waitContext(ctx, 100*time.Millisecond)
	case slowerID:
		return waitContext(ctx, 150*time.Millisecond)
	case healthyID:
		return nil
	}
	return &core.DownloadManagerError{Kind: core.DownloadManagerUnavailable, Err: waitContext(ctx, callLimit)}
}

func (f *twoManagers) add(count int, managerID string, status core.RequestStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for range count {
		number := len(f.requests) + 1
		f.requests = append(f.requests, core.MediaRequest{
			ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", number), ProviderID: strconv.Itoa(number),
			Kind: core.MediaKindMovie, Title: "Film", Status: status, ProfileID: managerID, DownloadManagerID: managerID,
			CreatedAt: time.Date(2026, 9, 23, 10, 0, number, 0, time.UTC),
		})
	}
}

func (f *twoManagers) status(index int) core.RequestStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[index].Status
}

// count returns the length of a list, and how many different entries it has.
func (f *twoManagers) count(list *[]string) (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(*list), len(slices.Compact(slices.Sorted(slices.Values(*list))))
}

func (f *twoManagers) start(t *testing.T, interval time.Duration) *Manager {
	t.Helper()
	manager, err := New(Config{BatchSize: 50, AvailabilityInterval: interval}, Dependencies{
		Requests: f, Writer: f, Dispatch: f, AvailabilityRequests: f, Profiles: f, Download: f, Queue: f, Trail: f, OwnDownloads: f, Managers: f, Available: f,
		Clock: wallClock{}, Events: f, Audit: f, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
	return manager
}

// wallClock reads the virtual time of the test.
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// Spec 0002, AC-3: the working manager takes an approved request during the outage.
func TestHangingManagerDoesNotHoldUpDispatchToAnother(t *testing.T) {
	for name, healthyFirst := range map[string]bool{"newer than the others": false, "older than a full page": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &twoManagers{managerFixture: &managerFixture{}}
				healthy := 60
				if healthyFirst {
					healthy = 0
					f.add(1, healthyID, core.RequestPending)
				}
				f.add(60, hangingID, core.RequestApproved)
				if !healthyFirst {
					f.add(1, healthyID, core.RequestPending)
				}
				manager := f.start(t, time.Minute)
				time.Sleep(time.Second)
				f.mu.Lock()
				f.requests[healthy].Status = core.RequestApproved
				f.mu.Unlock()
				manager.Enqueue("")
				time.Sleep(time.Second)
				if got := f.status(healthy); got != core.RequestAvailable {
					t.Errorf("after 1 second the request at the working manager is %q, want sent and checked", got)
				}
				time.Sleep(61 * callLimit)
				if all, different := f.count(&f.sent); all != 61 || different != 61 {
					t.Errorf("sent %d requests %d times, want each of 61 once", different, all)
				}
			})
		})
	}
}

func TestHangingManagerDoesNotHoldUpAvailabilityOfAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &twoManagers{managerFixture: &managerFixture{}}
		f.add(30, hangingID, core.RequestProcessing)
		f.start(t, time.Minute)
		time.Sleep(time.Second)
		f.add(1, healthyID, core.RequestProcessing)
		time.Sleep(time.Minute)
		if got := f.status(30); got != core.RequestAvailable {
			t.Errorf("after one interval the title at the working manager is %q, want available", got)
		}
		// The first batch of the other manager still runs, three intervals later.
		time.Sleep(3 * time.Minute)
		if all, different := f.count(&f.checked); all != different || different < 20 {
			t.Errorf("checked %d requests %d times, want each once while the first batch runs", different, all)
		}
	})
}

// A claim puts a time on a request, so a request that is then not checked looks
// checked and goes to the end of the order.
func TestEveryClaimedRequestIsChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &twoManagers{managerFixture: &managerFixture{}}
		f.add(100, hangingID, core.RequestProcessing)
		f.start(t, 5*time.Minute)
		time.Sleep(101 * callLimit)
		if _, different := f.count(&f.checked); different != 100 {
			t.Errorf("checked %d of 100 requests in the time that 100 checks take", different)
		}
	})
}

func TestChecksKeepTheirInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &twoManagers{managerFixture: &managerFixture{}}
		f.add(1, slowID, core.RequestProcessing)
		f.add(1, slowerID, core.RequestProcessing)
		manager := f.start(t, 5*time.Minute)
		time.Sleep(50 * time.Millisecond)
		f.add(1, healthyID, core.RequestApproved) // Sent while both checks run.
		manager.Enqueue("")
		time.Sleep(4 * time.Minute)
		if got := f.status(2); got != core.RequestAvailable {
			t.Errorf("the sent request is %q, want one check at once", got)
		}
		if all, _ := f.count(&f.checked); all != 3 {
			t.Errorf("%d checks of 3 requests within one interval, want one for each", all)
		}
		time.Sleep(2 * time.Minute)
		if all, _ := f.count(&f.checked); all != 5 {
			t.Errorf("%d checks after the interval, want one more for the 2 open requests", all)
		}
	})
}

func TestRequestThatWasClosedInTheQueueIsLeftAlone(t *testing.T) {
	f := newManagerFixture(t)
	manager := f.manager(t)
	queued := f.requests[0]
	queued.Status = core.RequestProcessing // As it was when it was queued.
	f.requests[0].Status = core.RequestDeclined
	f.progress.HasFile = true
	if err := errors.Join(manager.check(t.Context(), queued), manager.dispatch(t.Context(), queued)); err != nil {
		t.Errorf("a closed request is reported as a failure: %v", err)
	}
	f.progressErr = core.ErrNotFound
	if err := manager.check(t.Context(), queued); err != nil {
		t.Errorf("a closed request is reported as a failure: %v", err)
	}
	if f.requests[0].Status != core.RequestDeclined || f.addCalls != 0 || len(f.events) != 0 {
		t.Errorf("request = %+v, %d additions, events %v, want nothing changed", f.requests[0], f.addCalls, f.events)
	}
}

// The lease keeps other replicas away for 10 minutes. A dispatch that takes
// longer would be sent a second time by one of them.
func TestDispatchEndsBeforeItsLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &twoManagers{managerFixture: &managerFixture{}, sending: 15 * time.Minute}
		f.add(1, healthyID, core.RequestApproved)
		f.start(t, time.Minute)
		f.start(t, time.Minute)
		time.Sleep(20 * time.Minute)
		if all, _ := f.count(&f.sent); all != 1 {
			t.Errorf("two replicas sent the request %d times, want once", all)
		}
		if got := f.status(0); got != core.RequestFailed {
			t.Errorf("the request is %q, want failed, so that a person can approve it again", got)
		}
	})
}

func TestDispatchPassReadsALimitedBacklog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &twoManagers{managerFixture: &managerFixture{}}
		f.add(2000, hangingID, core.RequestApproved)
		f.start(t, time.Minute)
		time.Sleep(time.Second)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.pages > 10 {
			t.Errorf("one pass read %d pages, want at most 10", f.pages)
		}
	})
}

// Another replica, or one that stopped halfway, can still have sent the request.
func TestDispatchLeavesLeasedRequestsUntilTheLeaseEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &twoManagers{managerFixture: &managerFixture{}}
		f.add(1, healthyID, core.RequestApproved)
		f.requests[0].DispatchLeaseToken = "other"
		f.requests[0].DispatchLeaseExpiresAt = new(time.Now().Add(5 * time.Minute))
		f.start(t, time.Minute)
		time.Sleep(5*time.Minute - time.Second)
		if all, _ := f.count(&f.sent); all != 0 {
			t.Fatalf("sent a leased request %d times", all)
		}
		time.Sleep(defaultScanInterval + 2*time.Second)
		if all, _ := f.count(&f.sent); all != 1 {
			t.Errorf("after the lease the request was sent %d times, want once", all)
		}
	})
}
