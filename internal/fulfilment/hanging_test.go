package fulfilment

import (
	"context"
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
	// callLimit is how long a real call to a manager that hangs takes.
	callLimit = 10 * time.Second
)

// twoManagers has one download manager that takes calls and never answers, and
// one that works. The profile of a request names its manager.
type twoManagers struct {
	*managerFixture

	sent, checked []string
}

func (f *twoManagers) GetRequestProfile(_ context.Context, id string) (core.RequestProfile, error) {
	return core.RequestProfile{ID: id, DownloadManagerInstance: id, QualityProfile: "1", RootFolder: "/movies"}, nil
}

func (f *twoManagers) Resolve(_ context.Context, name string) (core.DownloadManager, error) {
	return core.DownloadManager{ID: name, Kind: core.DownloadManagerKindRadarr}, nil
}

func (f *twoManagers) ListRequests(ctx context.Context, filter core.RequestListFilter) ([]core.MediaRequest, error) {
	all, err := f.managerFixture.ListRequests(ctx, filter)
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
	return "82", answer(ctx, managerID)
}

func (f *twoManagers) Available(ctx context.Context, request core.MediaRequest) (bool, error) {
	f.mu.Lock()
	f.checked = append(f.checked, request.ProviderID)
	f.mu.Unlock()
	return true, answer(ctx, request.DownloadManagerID)
}

func answer(ctx context.Context, managerID string) error {
	if managerID != hangingID {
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

func (f *twoManagers) start(t *testing.T) *Manager {
	t.Helper()
	manager, err := New(Config{BatchSize: 50, AvailabilityInterval: time.Minute}, Dependencies{
		Requests: f, Writer: f, Dispatch: f, AvailabilityRequests: f, Profiles: f, Download: f, Available: f,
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
				manager := f.start(t)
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
		f.start(t)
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

func TestLanesPostponeUntilTheManagerIsFree(t *testing.T) {
	passes := 0
	l := newLanes(func() { passes++ }, nil)
	batches := map[string][]core.MediaRequest{"one": {{}}}
	release := make(chan struct{})
	blocked := func([]core.MediaRequest) error { <-release; return nil }
	l.start(t.Context(), l.working(), batches, blocked)

	working := l.working()
	l.start(t.Context(), working, batches, func([]core.MediaRequest) error {
		t.Error("a second batch ran beside the first")
		return nil
	})
	close(release)
	l.wait()
	if passes != 1 {
		t.Errorf("asked %d times for another pass after the first batch, want once", passes)
	}
	// The requests were read while the manager still worked, so they are outdated.
	l.start(t.Context(), working, batches, func([]core.MediaRequest) error {
		t.Error("an outdated batch ran")
		return nil
	})
	if passes != 2 {
		t.Errorf("asked %d times for another pass, want a second time", passes)
	}
}

// Another replica, or one that stopped halfway, can still have sent the request.
func TestDispatchLeavesLeasedRequestsUntilTheLeaseEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &twoManagers{managerFixture: &managerFixture{}}
		f.add(1, healthyID, core.RequestApproved)
		f.requests[0].DispatchLeaseToken = "other"
		f.requests[0].DispatchLeaseExpiresAt = new(time.Now().Add(5 * time.Minute))
		f.start(t)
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
