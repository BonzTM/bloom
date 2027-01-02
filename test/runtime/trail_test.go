//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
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
				LastAt     *time.Time `json:"last_at"`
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
		if step.LastAt != nil && step.LastAt.After(*step.At) {
			line += " until later"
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

// The requests of TestStuckRequests by their TMDB number, each with what happens to it.
const (
	refusedFilm, waitingFilm, loadingFilm = 9001, 9002, 9003 // at radarr
	strandedFilm, unsentFilm              = 9004, 9005       // at the other manager, which goes away
)

// stuckSteps are the lines of the page for an approver, by title. The other manager is
// away meanwhile, and no title at radarr says so.
var stuckSteps = map[int][]string{
	refusedFilm:  {"Requested", "Approved", "Could not be sent to radarr", "It refused the title."},
	waitingFilm:  {"Requested", "Approved", "Sent to radarr", "No download at radarr", "It has the title, but nothing is downloading and there is no file."},
	loadingFilm:  {"Requested", "Approved", "Sent to radarr", "downloading, 60% done"},
	strandedFilm: {"Requested", "Approved", "Sent to other", "other could not say whether it is there", "It did not answer. Bloom asks again."},
	unsentFilm:   {"Requested", "Approved", "Could not be sent to other", "It did not answer."},
}

// TestStuckRequests is the proof for OP-1 and OP-2 of spec 0006 in a browser: approved
// requests did not arrive, and the page of each says where it stopped.
func TestStuckRequests(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	checks := []struct {
		name string
		run  func(context.Context, *testing.T, *outageSite)
	}{{"stuck", checkStuckRequests}, {"steps-page", checkStepsPage}, {"a-month-later", checkStepsLater}}
	ctx := expect(t, len(checks)*len(strings.Split(*engines, ",")), 8*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newOutageSite(ctx, t, engine, engine+"-stuck")
			for _, check := range checks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s)
				})
			}
		})
	}
}

func checkStuckRequests(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	s.radarr.Refuse(refusedFilm)
	s.radarr.Download(loadingFilm)
	for _, film := range []int{refusedFilm, waitingFilm, loadingFilm} {
		s.approve(ctx, t, s.ask(ctx, t, "movie", film))
	}
	s.waitStatus(ctx, t, s.askOther(ctx, t, strandedFilm), "processing")
	if err := s.other.TakeDown(); err != nil {
		t.Fatal(err)
	}
	s.askOther(ctx, t, unsentFilm)
	want := map[int]string{
		refusedFilm: "requested, approved, send_failed refused at radarr", waitingFilm: "requested, approved, sent at radarr, no_download at radarr",
		loadingFilm: "requested, approved, sent at radarr", strandedFilm: "requested, approved, sent at other, check_failed unreachable at other",
		unsentFilm: "requested, approved, send_failed unreachable at other",
	}
	// The checks of a title that waits come once a minute here.
	s.wait(ctx, t, 2*minutePass, "each title says where it stopped", func(ctx context.Context) error {
		for film, steps := range want {
			if got := strings.ReplaceAll(s.trail(ctx, t, s.api, film), " until later", ""); got != steps {
				return fmt.Errorf("the trail of %d is %q, want %q", film, got, steps)
			}
		}
		return nil
	})
}

// onStepsPage opens the page of a title and checks the lines in their order.
func (s *outageSite) onStepsPage(ctx context.Context, t *testing.T, person *harness.Client, film int, want []string) []string {
	t.Helper()
	document, _, err := s.browse(ctx, t, person.Cookie(), fmt.Sprintf("/requests/movies/%d/steps", film), "--dump-dom")
	text := visibleText(document)
	rest := text
	for _, line := range want {
		index := slices.Index(rest, line)
		if index < 0 {
			t.Errorf("the page of %d has no %q in its place (%v): %q", film, line, err, text)
			return text
		}
		rest = rest[index+1:]
	}
	return text
}

func checkStepsPage(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	for film, steps := range stuckSteps {
		for _, line := range s.onStepsPage(ctx, t, s.api, film, steps) {
			if strings.Contains(line, "other") && film < strandedFilm {
				t.Errorf("the page of %d names the manager that it does not need: %q", film, line)
			}
		}
	}
	for _, line := range s.onStepsPage(ctx, t, s.member, refusedFilm, []string{"Could not be sent to the download manager", "It refused the title."}) {
		if strings.Contains(line, "radarr") || strings.Contains(line, "member") {
			t.Errorf("the page shows a name to a member: %q", line)
		}
	}
	s.screenshots(ctx, t, "steps", fmt.Sprintf("/requests/movies/%d/steps", waitingFilm), s.api)
}

// monthEarlier moves these times of each table back by 31 days. An empty one stays empty.
func (s *site) monthEarlier(ctx context.Context, t *testing.T, tables map[string][]string) {
	t.Helper()
	earlier := func(column string) string {
		if s.database.Driver == "sqlite" {
			return column + " = strftime('%Y-%m-%dT%H:%M:%f000Z', " + column + ", '-31 days')"
		}
		return column + " = " + column + " - INTERVAL '31 days'"
	}
	for table, columns := range tables {
		changes := make([]string, 0, len(columns))
		for _, column := range columns {
			changes = append(changes, earlier(column))
		}
		if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "UPDATE "+table+" SET "+strings.Join(changes, ", ")); err != nil {
			t.Fatal(err)
		}
	}
}

// checkStepsLater: after 31 days the messages about a request are deleted, and its page
// still has every step with its time.
func checkStepsLater(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	before := s.snapshot(ctx, t)
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	s.monthEarlier(ctx, t, map[string][]string{
		"requests": {"created_at", "decided_at", "updated_at"}, "trail_steps": {"occurred_at", "last_seen_at"},
		"notification_events": {"occurred_at", "created_at", "fanned_at"}, "notification_outbox": {"updated_at"},
	})
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	s.wait(ctx, t, minutePass, "the messages are deleted", func(ctx context.Context) error {
		if left := len(s.snapshot(ctx, t)["notification_events"].Rows); left > 0 {
			return fmt.Errorf("%d of %d are left", left, len(before["notification_events"].Rows))
		}
		return nil
	})
	day := time.Now().AddDate(0, 0, -31).Format("Jan 2, 2006")
	for film, steps := range stuckSteps {
		dated := 0
		for _, line := range s.onStepsPage(ctx, t, s.api, film, steps) {
			if strings.HasPrefix(line, day) {
				dated++
			}
		}
		if dated < 3 {
			t.Errorf("the page of %d has %d steps from %s, want at least 3", film, dated, day)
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
	for number, want := range map[int]string{
		3001: "requested", 3002: "requested, declined", 3003: "requested, cancelled",
		3004: "requested, approved ?, sent ?, closed", 3005: "requested, approved, send_failed",
		3006: "requested, approved, sent", 3007: "requested, approved, sent ?, available",
		// The older version left this one. The newer one sent it.
		approvedUnsent: "requested, approved, sent at radarr",
	} {
		if got := withoutWaiting(s.trail(ctx, t, s.api, number)); got != want {
			t.Errorf("the trail of %d is %q, want %q", number, got, want)
		}
	}
	checkOlderArrival(ctx, t, s)
}

// checkOlderArrival: a request that was on its way during the upgrade arrives, and keeps
// the time at which the older version sent it.
func checkOlderArrival(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	const onItsWay = 3006
	s.jellyfin.AddMovie(s.jellyfin.AddLibrary("Late arrivals", "movies"), "Title 3006", onItsWay)
	s.wait(ctx, t, minutePass, "the request arrives", func(ctx context.Context) error {
		if got, want := withoutWaiting(s.trail(ctx, t, s.api, onItsWay)), "requested, approved, sent, available"; got != want {
			return fmt.Errorf("the trail is %q, want %q", got, want)
		}
		return nil
	})
}

// observation is the step that leaveObservation stores.
const observation = "00000000-0000-4000-8000-0000000000ee"

// leaveObservation stores that the movie had no download from its dispatch until it
// arrived. Bloom would need hours to see that twice.
func (s *site) leaveObservation(ctx context.Context, t *testing.T, requestID string) {
	t.Helper()
	changed, err := records.Exec(ctx, s.database.Driver, s.database.DSN, `INSERT INTO trail_steps (id, request_id, step, occurred_at, last_seen_at)
		SELECT '`+observation+`', sent.request_id, 'no_download', sent.occurred_at, arrived.occurred_at
		FROM trail_steps AS sent JOIN trail_steps AS arrived ON arrived.request_id = sent.request_id AND arrived.step = 'available'
		WHERE sent.step = 'sent' AND sent.request_id = '`+requestID+`'`)
	if err != nil || changed != 1 {
		t.Fatalf("stored %d steps (%v), want 1", changed, err)
	}
}

// goesOn tells a step that Bloom saw again: its last time moved forward.
func goesOn(before, after records.Row) bool {
	if text(before["step"]) != "no_download" {
		return false
	}
	last := "last_seen_at"
	if before[last] == "NULL" {
		last = "occurred_at"
	}
	return text(after["last_seen_at"]) > text(before[last])
}

var waitingStep = regexp.MustCompile(`, no_download( until later)?( at \w+)?`)

// withoutWaiting leaves out that a title had no download. When Bloom sees that depends on
// how long the checks before take.
func withoutWaiting(steps string) string { return waitingStep.ReplaceAllString(steps, "") }

// checkTrailBack: an older version leaves the recorded steps alone, and takes those of
// a request that it deletes along (OP-18 in spec 0006).
func checkTrailBack(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	deleted := state.requests[movieDeclined]
	s.do(ctx, t, http.StatusNoContent, "back-delete", http.MethodDelete, "/requests/"+deleted, nil, nil)
	s.sameSteps(t, state, s.stoppedAfter(ctx, t), olderHas(t, trailRoute))
	if err := s.bloom.Start(ctx, *older); err != nil {
		t.Fatal(err)
	}
}

// sameSteps compares every step from before the step back with all its values. Only those
// of the deleted request are gone. An older version that records steps itself adds its
// own, and one without trails adds none. recording tells whether a version that records
// steps ran since. It can also see again that a title has no download.
func (s *site) sameSteps(t *testing.T, state *rollback, now records.Snapshot, recording bool) {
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
	if find(before, "id", observation) == nil {
		t.Error("there was no step with a last time, so nothing is proven about it")
	}
	if deleted != 2 || len(before.Rows) == 0 {
		t.Errorf("%d steps of the deleted request and %d others, want 2 and some", deleted, len(before.Rows))
	}
	if left := find(now[table], "request_id", state.requests[movieDeclined]); left != nil {
		t.Errorf("a step of the deleted request is still there: %v", left)
	}
	for _, difference := range records.Compare(records.Snapshot{table: before}, records.Snapshot{table: now[table]}) {
		added := difference.What == records.NewRow
		again := difference.What == records.Changed && difference.Column == "last_seen_at" && goesOn(difference.Before, difference.After)
		if !added && !again || !recording {
			t.Errorf("unexpected: %s", difference)
		}
	}
}

// checkTrailForward: after the second upgrade the recorded steps show again, and what
// the older version did has the times that the request holds.
func checkTrailForward(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	s.sameSteps(t, state, s.snapshot(ctx, t), true)
	unsent := "requested, approved, sent"
	if olderHas(t, trailRoute) {
		unsent += " at radarr" // It recorded the step itself, with the connection.
	}
	s.trails(ctx, t, s.api, map[int]string{
		movieFinished: "requested, approved, sent at radarr, no_download until later, available",
		movieWaits:    "requested",
	})
	if got := withoutWaiting(s.trail(ctx, t, s.api, movieUnsent)); got != unsent {
		t.Errorf("the trail of %d is %q, want %q", movieUnsent, got, unsent)
	}
	s.trails(ctx, t, s.member, map[int]string{movieFinished: "requested, approved, sent, no_download until later, available"})
}
