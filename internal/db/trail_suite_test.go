package db_test

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// trailFixture reads what the changes of a request left in its trail.
type trailFixture struct {
	*dispatchFixture

	pool    *sql.DB
	reader  core.TrailReader
	closer  core.RequestCloser
	profile core.RequestProfile
}

// runTrailEngineTests: spec 0006, OP-1, the part of the record.
func runTrailEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	reader, err := db.NewTrailStore(pool, driver)
	must(t, err)
	f := newDispatchFixture(t, pool, driver, accounts, "trail")
	trail := trailFixture{dispatchFixture: f, pool: pool, reader: reader, closer: f.writer.(core.RequestCloser)} //nolint:errcheck // A panic fails the test.
	f.titles = 500                                                                                               // The other user of the fixture has the titles before.
	trail.profile = f.addProfile(t, f.addManager(t))
	t.Run("OP-1 each change leaves a step", func(t *testing.T) { testTrailChanges(t, trail) })
	t.Run("OP-1 a refused change leaves none", func(t *testing.T) { testTrailRefusedChange(t, trail) })
	t.Run("OP-1 a request that was on its way during the upgrade", func(t *testing.T) { testTrailAcrossUpgrade(t, trail) })
	t.Run("OP-1 the worker names the manager", func(t *testing.T) { testTrailWorker(t, trail) })
	t.Run("OP-1 a step that goes on has a first and a last time", func(t *testing.T) { testTrailObservation(t, trail) })
	t.Run("steps go with their request", func(t *testing.T) { testTrailDeletion(t, trail) })
	t.Run("OP-18 steps of the newer version after a step back", func(t *testing.T) { testTrailLaterVersion(t, trail) })
	t.Run("requests for one title", func(t *testing.T) { testRequestsForTitle(t, trail) })
}

// steps describes the trail with the seconds since the fixture began.
func (f trailFixture) steps(t *testing.T, id string) string {
	t.Helper()
	recorded, err := f.reader.RecordedSteps(t.Context(), []string{mustID(t), id})
	must(t, err)
	if len(recorded) > 1 {
		t.Errorf("read steps of %d requests, want 1", len(recorded))
	}
	lines := make([]string, 0, len(recorded[id]))
	for _, step := range recorded[id] {
		line := fmt.Sprintf("%s %d", step.Name, int(step.At.Sub(f.now).Seconds()))
		if step.LastAt != nil {
			line += fmt.Sprintf("-%d", int(step.LastAt.Sub(f.now).Seconds()))
		}
		if step.Failure != "" {
			line += " " + string(step.Failure)
		}
		if step.Connection != nil {
			line += " at " + step.Connection.Name
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, ", ")
}

func (f trailFixture) want(t *testing.T, id, want string) {
	t.Helper()
	if got := f.steps(t, id); got != want {
		t.Errorf("steps = %s\nwant    %s", got, want)
	}
}

func testTrailChanges(t *testing.T, f trailFixture) {
	t.Helper()
	ctx := t.Context()
	later := func(second int) time.Time { return f.now.Add(time.Duration(second) * time.Second) }
	pending := func(t *testing.T) string {
		t.Helper()
		f.titles++
		request := requestFixture(t, f.accountID, f.profile.ID, strconv.Itoa(95000+f.titles), f.now)
		must(t, f.writer.CreateRequest(ctx, request, f.now, core.RequestAdmission{QuotaExempt: true}))
		return request.ID
	}
	t.Run("declined", func(t *testing.T) {
		id := pending(t)
		_, err := f.writer.TransitionRequest(ctx, id, core.RequestPending, core.RequestDeclined, f.accountID, "", later(5))
		must(t, err)
		f.want(t, id, "requested 0, declined 5")
	})
	t.Run("cancelled without a message", func(t *testing.T) {
		id := pending(t)
		_, err := f.closer.CancelRequest(ctx, id, f.accountID, later(5))
		must(t, err)
		f.want(t, id, "requested 0, cancelled 5")
	})
	t.Run("sent and closed", func(t *testing.T) {
		id := f.addRequest(t, f.profile.ID)
		must(t, f.send(ctx, id, "9", 5))
		_, err := f.closer.CloseRequest(ctx, id, f.accountID, "Gone", later(8))
		must(t, err)
		f.want(t, id, "requested 0, approved 0, sent 5, closed 8")
	})
	t.Run("a new approval keeps the earlier attempt", func(t *testing.T) {
		id := f.addRequest(t, f.profile.ID)
		must(t, f.send(ctx, id, "9", 5))
		must(t, errors.Join(f.transition(ctx, id, core.RequestProcessing, core.RequestFailed, 6),
			f.transition(ctx, id, core.RequestFailed, core.RequestApproved, 7)))
		must(t, f.send(ctx, id, "10", 8))
		must(t, f.transition(ctx, id, core.RequestProcessing, core.RequestAvailable, 9))
		f.want(t, id, "requested 0, approved 0, sent 5, failed 6, approved 7, sent 8, available 9")
	})
}

// A step is there only when the change is.
func testTrailRefusedChange(t *testing.T, f trailFixture) {
	t.Helper()
	id := f.addRequest(t, f.profile.ID)
	if err := f.transition(t.Context(), id, core.RequestProcessing, core.RequestAvailable, 3); !errors.Is(err, core.ErrInvalidTransition) {
		t.Fatalf("transition = %v", err)
	}
	f.want(t, id, "requested 0, approved 0")
}

// The older version made and sent these requests, so they have no steps. Their end must
// not take the times along that they still hold.
func testTrailAcrossUpgrade(t *testing.T, f trailFixture) {
	t.Helper()
	ctx := t.Context()
	sent := func(t *testing.T) string {
		t.Helper()
		id := f.addRequest(t, f.profile.ID)
		must(t, f.send(ctx, id, "9", 5))
		_, err := f.pool.ExecContext(ctx, "DELETE FROM trail_steps WHERE request_id = '"+id+"'")
		must(t, err)
		return id
	}
	arrived, closed := sent(t), sent(t)
	must(t, f.transition(ctx, arrived, core.RequestProcessing, core.RequestAvailable, 9))
	_, err := f.closer.CloseRequest(ctx, closed, f.accountID, "Gone", f.now.Add(9*time.Second))
	must(t, err)
	f.want(t, arrived, "requested 0, approved 0, sent 5, available 9")
	f.want(t, closed, "requested 0, approved 0, sent 5, closed 9")
}

func testTrailWorker(t *testing.T, f trailFixture) {
	t.Helper()
	manager := f.addManager(t)
	profile := f.addProfile(t, manager)
	id := f.addRequest(t, profile.ID)
	f.sends, f.own = true, []string{id}
	f.check = func(core.MediaRequest) (bool, error) { return false, core.ErrDownloadItemMissing }
	f.run(t, func() {
		await(t, "the request is sent", f.events)
		await(t, "the request failed", f.events)
	})
	f.want(t, id, fmt.Sprintf("requested 0, approved 0, sent 3600 at %[1]s, failed 3600 not_found at %[1]s", manager.Name))
}

// The media server is down for the night while a title has no download. Then the operator
// sends the title again.
func testTrailObservation(t *testing.T, f trailFixture) {
	t.Helper()
	ctx, id := t.Context(), f.addRequest(t, f.profile.ID)
	home := &core.Connection{Kind: core.ConnectionMediaServer, ID: mustID(t), Name: "Home"}
	see := func(second int, step core.TrailStep) {
		at := f.now.Add(time.Duration(second) * time.Second)
		step.At = &at
		must(t, f.trail.ObserveStep(ctx, id, step))
	}
	waits := core.TrailStep{Name: core.StepNoDownload}
	away := core.TrailStep{Name: core.StepCheckFailed, Failure: core.TrailUnreachable, Connection: home}
	must(t, f.send(ctx, id, "9", 5))
	see(10, waits)
	see(20, away)
	see(30, away)
	see(40, waits)
	see(35, waits) // A slower process is late with what it saw.
	must(t, errors.Join(f.transition(ctx, id, core.RequestProcessing, core.RequestFailed, 50),
		f.transition(ctx, id, core.RequestFailed, core.RequestApproved, 60)))
	must(t, f.send(ctx, id, "10", 70))
	see(80, waits)
	f.want(t, id, "requested 0, approved 0, sent 5, no_download 10-40, check_failed 20-30 unreachable at Home, "+
		"failed 50, approved 60, sent 70, no_download 80")
}

// An older binary deletes a request without a word about its steps.
func testTrailDeletion(t *testing.T, f trailFixture) {
	t.Helper()
	id := f.addRequest(t, f.profile.ID)
	before := f.countSteps(t)
	_, err := f.pool.ExecContext(t.Context(), "DELETE FROM requests WHERE id = '"+id+"'")
	must(t, err)
	if after := f.countSteps(t); before-after != 2 {
		t.Errorf("%d steps went with the request, want 2", before-after)
	}
}

func (f trailFixture) countSteps(t *testing.T) (count int) {
	t.Helper()
	must(t, f.pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM trail_steps").Scan(&count))
	return count
}

// After one step back, the database has steps of the newer version: a kind of step and
// a reason that this one does not know. It leaves out the first and keeps the second.
func testTrailLaterVersion(t *testing.T, f trailFixture) {
	t.Helper()
	id := f.addRequest(t, f.profile.ID)
	for second, step := range []string{"'grabbed', ''", "'failed', 'disk_full'"} {
		at := f.now.Add(time.Duration(second+1) * time.Second).Format("2006-01-02T15:04:05.000000Z")
		_, err := f.pool.ExecContext(t.Context(), fmt.Sprintf(
			"INSERT INTO trail_steps (id, request_id, occurred_at, step, failure) VALUES ('%s', '%s', '%s', %s)", mustID(t), id, at, step))
		must(t, err)
	}
	f.want(t, id, "requested 0, approved 0, failed 2 internal")
}

func testRequestsForTitle(t *testing.T, f trailFixture) {
	t.Helper()
	wanted, other := f.addRequest(t, f.profile.ID), f.addRequest(t, f.profile.ID)
	request, err := f.GetRequest(t.Context(), wanted)
	must(t, err)
	series := core.MediaKindSeries
	for name, test := range map[string]struct {
		filter core.RequestListFilter
		want   int
	}{
		"the title":                     {core.RequestListFilter{Kind: &request.Kind}, 1},
		"a series with the same number": {core.RequestListFilter{Kind: &series}, 0},
		"of somebody else":              {core.RequestListFilter{Kind: &request.Kind, RequesterID: mustID(t)}, 0},
		"oldest first":                  {core.RequestListFilter{Kind: &request.Kind, OldestFirst: true}, 1},
	} {
		test.filter.Provider, test.filter.ProviderID, test.filter.PageSize = request.Provider, request.ProviderID, 10
		got, err := f.RequestReader.ListRequests(t.Context(), test.filter)
		must(t, err)
		if len(got) != test.want || test.want == 1 && got[0].ID != wanted {
			t.Errorf("%s: %d requests, want %d without %s", name, len(got), test.want, other)
		}
	}
}
