//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
)

// trailRoute is the route of a version that records the steps of requests.
const trailRoute = "/titles/{kind}/{provider}/{provider_id}/trail"

// trail describes the steps of the newest request for a title, as somebody gets them.
// A question mark is a step whose time Bloom has not recorded.
func (s *site) trail(ctx context.Context, t *testing.T, person *harness.Client, number int) string {
	t.Helper()
	kind := "movie"
	if isShow(number) {
		kind = "series"
	}
	var answer struct {
		Items []struct {
			Steps []struct {
				Step       string
				At         *time.Time
				Failure    string
				Connection struct{ Name string }
			}
		}
	}
	err := person.Expect(ctx, http.StatusOK, fmt.Sprint("trail-", number), http.MethodGet, fmt.Sprintf("/titles/%s/tmdb/%d/trail", kind, number), nil, &answer)
	if err != nil || len(answer.Items) == 0 {
		return fmt.Sprintf("no trail: %v", err)
	}
	var steps []string
	for _, step := range answer.Items[0].Steps {
		line := step.Step
		if step.At == nil {
			line += " ?"
		}
		if step.Failure != "" {
			line += " " + step.Failure
		}
		if step.Connection.Name != "" {
			line += " at " + step.Connection.Name
		}
		steps = append(steps, line)
	}
	return strings.Join(steps, ", ")
}

func (s *site) trails(ctx context.Context, t *testing.T, person *harness.Client, want map[int]string) {
	t.Helper()
	for number, steps := range want {
		if got := s.trail(ctx, t, person, number); got != steps {
			t.Errorf("the trail of %d is %q, want %q", number, got, steps)
		}
	}
}

// checkOlderTrail: a request from before the trail shows the times that it has, and
// says where Bloom has none (OP-1 in spec 0006).
func checkOlderTrail(ctx context.Context, t *testing.T, s *site, _ *upgrade) {
	t.Helper()
	if olderHas(t, trailRoute) {
		t.Log("the older version records the steps itself; back-trail covers that")
		return
	}
	s.trails(ctx, t, s.api, map[int]string{
		3001: "requested", 3002: "requested, declined", 3003: "requested, cancelled",
		3004: "requested, approved ?, sent ?, closed", 3005: "requested, approved, send_failed",
		3006: "requested, approved, sent", 3007: "requested, approved, sent ?, available",
		// The older version left this one. The newer one sent it.
		approvedUnsent: "requested, approved, sent at radarr",
	})
	checkOlderArrival(ctx, t, s)
}

// checkOlderArrival: a request that was on its way during the upgrade arrives, and keeps
// the time at which the older version sent it.
func checkOlderArrival(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	const onItsWay = 3006
	s.jellyfin.AddMovie(s.jellyfin.AddLibrary("Late arrivals", "movies"), "Title 3006", onItsWay)
	s.wait(ctx, t, minutePass, "the request arrives", func(ctx context.Context) error {
		if got, want := s.trail(ctx, t, s.api, onItsWay), "requested, approved, sent, available"; got != want {
			return fmt.Errorf("the trail is %q, want %q", got, want)
		}
		return nil
	})
}

// checkTrailBack: an older version leaves the recorded steps alone, and takes those of
// a request that it deletes along (OP-18 in spec 0006).
func checkTrailBack(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	deleted := state.requests[movieDeclined]
	s.do(ctx, t, http.StatusNoContent, "back-delete", http.MethodDelete, "/requests/"+deleted, nil, nil)
	s.sameSteps(t, state, s.stoppedAfter(ctx, t))
	if err := s.bloom.Start(ctx, *older); err != nil {
		t.Fatal(err)
	}
}

// sameSteps compares every step from before the step back with all its values. Only those
// of the deleted request are gone. An older version that records steps itself adds its
// own, and one without trails adds none.
func (s *site) sameSteps(t *testing.T, state *rollback, now records.Snapshot) {
	t.Helper()
	const table = "trail_steps"
	before, deleted := state.before[table], 0
	before.Rows = maps.Clone(before.Rows)
	maps.DeleteFunc(before.Rows, func(_ string, row records.Row) bool {
		gone := text(row["request_id"]) == state.requests[movieDeclined]
		if gone {
			deleted++
		}
		return gone
	})
	if deleted != 2 || len(before.Rows) == 0 {
		t.Errorf("%d steps of the deleted request and %d others, want 2 and some", deleted, len(before.Rows))
	}
	if left := find(now[table], "request_id", state.requests[movieDeclined]); left != nil {
		t.Errorf("a step of the deleted request is still there: %v", left)
	}
	for _, difference := range records.Compare(records.Snapshot{table: before}, records.Snapshot{table: now[table]}) {
		if difference.What != records.NewRow || !olderHas(t, trailRoute) {
			t.Errorf("unexpected: %s", difference)
		}
	}
}

// checkTrailForward: after the second upgrade the recorded steps show again, and what
// the older version did has the times that the request holds.
func checkTrailForward(ctx context.Context, t *testing.T, s *site, _ *rollback) {
	t.Helper()
	unsent := "requested, approved, sent"
	if olderHas(t, trailRoute) {
		unsent += " at radarr" // It recorded the step itself, with the connection.
	}
	s.trails(ctx, t, s.api, map[int]string{
		movieFinished: "requested, approved, sent at radarr, available",
		movieUnsent:   unsent,
		movieWaits:    "requested",
	})
	s.trails(ctx, t, s.member, map[int]string{movieFinished: "requested, approved, sent, available"})
}
