package db_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/fulfilment"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/testutil"
)

// dispatchFixture runs the real worker on the real stores. Only the services
// outside Bloom are stand-ins. The worker sees no requests of other tests.
type dispatchFixture struct {
	availabilityStore
	core.RequestReader

	writer        core.RequestWriter
	profiles      core.RequestProfileReader
	profileWriter core.RequestProfileWriter
	managers      core.DownloadManagerReader
	managerWriter core.DownloadManagerWriter
	trail         core.TrailRecorder
	accountID     string
	now           time.Time

	titles int
	own    []string
	// sends is off where the test acts as the replica that sends.
	sends bool
	// paused runs once, between the decision of the worker and its claim.
	paused func()
	check  func(core.MediaRequest) (bool, error)
	sent   core.RequestDispatchSnapshot
	events chan core.RequestEvent
}

func runStaleDispatchEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	f := newDispatchFixture(t, pool, driver, accounts, "stale")
	t.Run("a stopped dispatch keeps its manager", func(t *testing.T) { testStoppedDispatch(t, f) })
	t.Run("a paused claim does not use old data", func(t *testing.T) { testPausedClaim(t, f) })
	t.Run("a check ends only its own dispatch", func(t *testing.T) { testStaleCheck(t, f) })
}

func newDispatchFixture(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore, prefix string) *dispatchFixture {
	t.Helper()
	now := core.NormalizeTime(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	f := &dispatchFixture{now: now, accountID: requestTestAccount(t, accounts, now, prefix).ID}
	var requestErr, profileErr, managerErr error
	f.RequestReader, f.writer, _, _, _, requestErr = db.NewRequestStores(pool, driver)
	f.profiles, f.profileWriter, profileErr = db.NewRequestProfileStores(pool, driver)
	f.managers, f.managerWriter, managerErr = db.NewDownloadManagerStores(pool, driver)
	var trailErr error
	f.trail, trailErr = db.NewTrailStore(pool, driver)
	must(t, errors.Join(requestErr, profileErr, managerErr, trailErr))
	f.availabilityStore = f.writer.(availabilityStore) //nolint:errcheck // A panic fails the test.
	return f
}

// Spec 0002, AC-2: one request ends up at its manager once, also when Bloom
// stops between the addition and its record.
func testStoppedDispatch(t *testing.T, f *dispatchFixture) {
	t.Helper()
	for _, test := range []struct {
		name                     string
		repoint, deleted, failed bool // What the operator did, or what Bloom recorded, since.
		current                  bool // The current profile decides, and not the stopped dispatch.
	}{
		{name: "profile unchanged"},
		{name: "profile names another manager", repoint: true},
		{name: "first manager deleted", repoint: true, deleted: true, current: true},
		{name: "failure recorded and approved again", repoint: true, failed: true, current: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			first, second := f.addManager(t), f.addManager(t)
			profile := f.addProfile(t, first)
			id := f.addRequest(t, profile.ID)
			want := core.RequestDispatchSnapshot{DownloadManagerID: first.ID, QualityProfile: "first", RootFolder: "/first", Tags: []string{"first"}, Anime: test.repoint}
			lease := requestDispatchLease(mustID(t), f.now)
			_, err := f.ClaimRequestDispatch(t.Context(), id, want, lease, f.now)
			must(t, err)
			if test.repoint {
				must(t, f.pointProfile(t.Context(), profile, second))
			}
			if test.deleted {
				must(t, f.managerWriter.DeleteDownloadManager(t.Context(), first.ID))
			}
			if test.failed {
				must(t, f.failAndApprove(t.Context(), id, lease.Token, 1))
			}
			if test.current {
				want = secondSnapshot(second)
			}
			f.expectSent(t, id, want)
		})
	}
}

// A replica decides what to send and then pauses. Another one records a failure
// meanwhile, and the operator corrects the profile and approves again.
func testPausedClaim(t *testing.T, f *dispatchFixture) {
	t.Helper()
	for name, stopped := range map[string]bool{"first try": false, "after a stopped dispatch": true} {
		t.Run(name, func(t *testing.T) {
			first, second := f.addManager(t), f.addManager(t)
			profile := f.addProfile(t, first)
			id := f.addRequest(t, profile.ID)
			snapshot := core.RequestDispatchSnapshot{DownloadManagerID: first.ID, QualityProfile: "first", RootFolder: "/first", Tags: []string{"first"}}
			if stopped {
				_, err := f.ClaimRequestDispatch(t.Context(), id, snapshot, requestDispatchLease(mustID(t), f.now), f.now)
				must(t, err)
			}
			at := f.now.Add(2 * time.Minute)
			other := requestDispatchLease(mustID(t), at)
			f.paused = func() {
				_, err := f.availabilityStore.ClaimRequestDispatch(t.Context(), id, snapshot, other, at)
				err = errors.Join(err, f.failAndApprove(t.Context(), id, other.Token, 121), f.pointProfile(t.Context(), profile, second))
				if err != nil {
					t.Error(err) // This is the goroutine of the worker, so Fatal is not allowed.
				}
			}
			f.expectSent(t, id, secondSnapshot(second))
		})
	}
}

func secondSnapshot(manager core.DownloadManager) core.RequestDispatchSnapshot {
	return core.RequestDispatchSnapshot{DownloadManagerID: manager.ID, QualityProfile: "second", RootFolder: "/second", Tags: []string{"second"}}
}

// expectSent runs the worker until it has sent the request.
func (f *dispatchFixture) expectSent(t *testing.T, id string, want core.RequestDispatchSnapshot) {
	t.Helper()
	f.sends = true
	f.own, f.check = []string{id}, func(core.MediaRequest) (bool, error) { return false, nil }
	f.sent = core.RequestDispatchSnapshot{}
	f.run(t, func() { await(t, "the request is sent", f.events) })
	if !reflect.DeepEqual(f.sent, want) {
		t.Errorf("sent with %+v, want %+v", f.sent, want)
	}
	got, err := f.GetRequest(t.Context(), id)
	if err != nil || got.Status != core.RequestProcessing || got.DownloadManagerID != want.DownloadManagerID {
		t.Errorf("request = %+v, %v", got, err)
	}
}

// await keeps a broken worker from stopping the suite for good.
func await[T any](t *testing.T, what string, signal <-chan T) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(10 * time.Second):
		t.Errorf("waited 10 seconds until %s", what)
	}
}

func testStaleCheck(t *testing.T, f *dispatchFixture) {
	t.Helper()
	// These run in the goroutine of the worker, so they return their errors.
	unchanged := func(context.Context, string) error { return nil }
	sendAgain := func(item string) func(context.Context, string) error {
		return func(ctx context.Context, id string) error {
			return errors.Join(
				f.transition(ctx, id, core.RequestProcessing, core.RequestFailed, 2),
				f.transition(ctx, id, core.RequestFailed, core.RequestApproved, 3),
				f.send(ctx, id, item, 4))
		}
	}
	closed := func(ctx context.Context, id string) error {
		_, err := f.CloseRequest(ctx, id, f.accountID, "Not wanted", f.now.Add(2*time.Second))
		return err
	}
	for _, test := range []struct {
		name      string
		meanwhile func(context.Context, string) error
		result    error // Without an error, the title is there.
		status    core.RequestStatus
		item      string
	}{
		{"failure of the current dispatch", unchanged, core.ErrDownloadItemMissing, core.RequestFailed, "1"},
		{"arrival of the current dispatch", unchanged, nil, core.RequestAvailable, "1"},
		{"failure after a new dispatch", sendAgain("2"), core.ErrDownloadItemMissing, core.RequestProcessing, "2"},
		{"failure after a new dispatch of the same item", sendAgain("1"), core.ErrDownloadItemMissing, core.RequestProcessing, "1"},
		{"arrival after a new dispatch", sendAgain("2"), nil, core.RequestProcessing, "2"},
		{"failure after a close", closed, core.ErrDownloadItemMissing, core.RequestDeclined, "1"},
		{"arrival after a close", closed, nil, core.RequestDeclined, "1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			profile := f.addProfile(t, f.addManager(t))
			f.sends = false
			f.own = []string{f.addRequest(t, profile.ID), f.addRequest(t, profile.ID)}
			must(t, f.send(t.Context(), f.own[0], "1", 0))
			must(t, f.send(t.Context(), f.own[1], "9", 1))
			done := make(chan struct{})
			f.check = func(r core.MediaRequest) (bool, error) {
				if r.ID == f.own[1] { // Its turn comes when the other check is over.
					close(done)
					return false, nil
				}
				if err := test.meanwhile(t.Context(), r.ID); err != nil {
					t.Error(err)
				}
				return test.result == nil, test.result
			}
			f.run(t, func() { await(t, "both checks are over", done) })
			got, err := f.GetRequest(t.Context(), f.own[0])
			if err != nil || got.Status != test.status || got.DownloadManagerItemID != test.item {
				t.Errorf("request is %s with item %s, %v, want %s with item %s", got.Status, got.DownloadManagerItemID, err, test.status, test.item)
			}
			ended := test.status == core.RequestFailed || test.status == core.RequestAvailable
			if told := len(f.events) == 1; told != ended {
				t.Errorf("%d events, want one only for a result that counts", len(f.events))
			}
		})
	}
}

// run keeps the worker going until the work is done. Each lease has ended by then.
func (f *dispatchFixture) run(t *testing.T, work func()) {
	t.Helper()
	f.events = make(chan core.RequestEvent, 10)
	manager, err := fulfilment.New(fulfilment.Config{
		BatchSize: 100, AvailabilityInterval: time.Hour, ScanInterval: 10 * time.Millisecond,
	}, fulfilment.Dependencies{
		Requests: f, Writer: f.writer.(fulfilment.RequestWriter), Dispatch: f, AvailabilityRequests: f, Profiles: f.profiles, //nolint:errcheck // A panic fails the test.
		Download: f, Available: f, Events: f, Audit: f, Clock: testutil.NewFakeClock(f.now.Add(time.Hour)), Logger: slog.New(slog.DiscardHandler),
		Managers: f.managers, Queue: f, Trail: f.trail, OwnDownloads: f,
	})
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- manager.Run(ctx) }()
	work()
	cancel()
	await(t, "the worker stops", stopped)
}

func (f *dispatchFixture) addManager(t *testing.T) core.DownloadManager {
	t.Helper()
	id := mustID(t)
	record := core.DownloadManagerRecord{
		ID: id, Kind: core.DownloadManagerKindRadarr, Name: "Stale " + id, BaseURL: "https://radarr.example",
		CreatedAt: f.now, UpdatedAt: f.now, CredentialCiphertext: []byte("ciphertext"), KeyID: "key-1",
	}
	must(t, f.managerWriter.CreateDownloadManager(t.Context(), record))
	return record.DownloadManager
}

func (f *dispatchFixture) addProfile(t *testing.T, manager core.DownloadManager) core.RequestProfile {
	t.Helper()
	id := mustID(t)
	profile := core.RequestProfile{
		ID: id, Name: "Stale " + id, Kinds: []core.MediaKind{core.MediaKindMovie}, DownloadManagerKind: string(manager.Kind),
		DownloadManagerInstance: manager.Name, QualityProfile: "first", RootFolder: "/first", Tags: []string{"first"}, CreatedAt: f.now, UpdatedAt: f.now,
	}
	must(t, f.profileWriter.CreateRequestProfile(t.Context(), profile))
	return profile
}

// addRequest adds an approved request for a new title.
func (f *dispatchFixture) addRequest(t *testing.T, profileID string) string {
	t.Helper()
	f.titles++
	at := f.now.Add(time.Duration(f.titles) * time.Millisecond)
	return approvedRequestFixture(t, f.writer, f.accountID, profileID, strconv.Itoa(90000+f.titles), at).ID
}

func (f *dispatchFixture) pointProfile(ctx context.Context, profile core.RequestProfile, manager core.DownloadManager) error {
	profile.DownloadManagerInstance, profile.QualityProfile = manager.Name, "second"
	profile.RootFolder, profile.Tags = "/second", []string{"second"}
	return f.profileWriter.UpdateRequestProfile(ctx, profile)
}

func (f *dispatchFixture) failAndApprove(ctx context.Context, id, token string, second int) error {
	_, err := f.FailRequestDispatch(ctx, id, token, "rejected", f.now.Add(time.Duration(second)*time.Second))
	return errors.Join(err, f.transition(ctx, id, core.RequestFailed, core.RequestApproved, second+1))
}

func (f *dispatchFixture) transition(ctx context.Context, id string, from, to core.RequestStatus, second int) error {
	actor := ""
	if to == core.RequestApproved {
		actor = f.accountID
	}
	_, err := f.writer.TransitionRequest(ctx, id, from, to, actor, "", f.now.Add(time.Duration(second)*time.Second))
	return err
}

// send records a dispatch as another process does.
func (f *dispatchFixture) send(ctx context.Context, id, item string, second int) error {
	at := f.now.Add(time.Duration(second) * time.Second)
	token, idErr := core.NewID()
	snapshot := core.RequestDispatchSnapshot{DownloadManagerID: availabilityServerID, QualityProfile: "first", RootFolder: "/first"}
	_, claimErr := f.ClaimRequestDispatch(ctx, id, snapshot, requestDispatchLease(token, at), at)
	_, err := f.RecordRequestDispatch(ctx, id, token, item, at)
	return errors.Join(idErr, claimErr, err)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f *dispatchFixture) ClaimRequestDispatch(
	ctx context.Context, id string, snapshot core.RequestDispatchSnapshot, lease core.RequestDispatchLease, at time.Time,
) (core.MediaRequest, error) {
	if paused := f.paused; paused != nil {
		f.paused = nil
		paused()
	}
	return f.availabilityStore.ClaimRequestDispatch(ctx, id, snapshot, lease, at)
}

func (f *dispatchFixture) ListRequests(ctx context.Context, filter core.RequestListFilter) ([]core.MediaRequest, error) {
	if !f.sends {
		return nil, nil
	}
	all, err := f.RequestReader.ListRequests(ctx, filter)
	return f.ownOf(all), err
}

func (f *dispatchFixture) ClaimRequestsForAvailability(ctx context.Context, size int, at time.Time) ([]core.MediaRequest, error) {
	all, err := f.availabilityStore.ClaimRequestsForAvailability(ctx, size, at)
	return f.ownOf(all), err
}

func (f *dispatchFixture) ownOf(all []core.MediaRequest) []core.MediaRequest {
	return slices.DeleteFunc(all, func(r core.MediaRequest) bool { return !slices.Contains(f.own, r.ID) })
}

func (f *dispatchFixture) Resolve(ctx context.Context, name string) (core.DownloadManager, error) {
	record, err := f.managers.GetDownloadManagerByName(ctx, name)
	return record.DownloadManager, err
}

func (f *dispatchFixture) Add(_ context.Context, managerID string, _ core.DownloadTitle, options core.DownloadOptions) (string, error) {
	f.sent = core.RequestDispatchSnapshot{
		DownloadManagerID: managerID, QualityProfile: options.QualityProfile, RootFolder: options.RootFolder, Tags: options.Tags, Anime: options.Anime,
	}
	return "81", nil
}

func (f *dispatchFixture) Progress(context.Context, string, string, []int) (core.DownloadProgress, error) {
	return core.DownloadProgress{}, nil
}

// Queued has no download for any title.
func (f *dispatchFixture) Queued(context.Context, string) (core.DownloadQueue, error) {
	return core.DownloadQueue{Complete: true}, nil
}

func (f *dispatchFixture) Loads(context.Context, core.TrailTitle, []int) (bool, error) {
	return false, nil
}

func (f *dispatchFixture) HasFiles(context.Context, string, string, []int) (bool, error) {
	return false, nil
}

func (f *dispatchFixture) Available(_ context.Context, request core.MediaRequest) (bool, error) {
	return f.check(request)
}

func (f *dispatchFixture) PublishRequestEvent(_ context.Context, event core.RequestEvent) {
	f.events <- event
}

func (f *dispatchFixture) Emit(context.Context, telemetry.AuditEvent) error { return nil }
