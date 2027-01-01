//go:build runtime

package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

const (
	// The criterion gives the failure the 2 minutes of the outage to show, and
	// 2 minutes to clear.
	showLimit, clearLimit = 2 * time.Minute, 2 * time.Minute
	// sendLimit is for a request at the working manager. Bloom needs one call
	// for each step, and no answer of the other manager.
	sendLimit = 15 * time.Second
	// pageLimit is well below the 5 and 10 seconds that Bloom waits for a service.
	pageLimit = 3 * time.Second
)

// backlog is how many requests the manager gets that stops, sent and waiting.
// Each one takes 10 seconds while it hangs. In the full outage they take all of
// it, and in the short one they still take longer than sendLimit.
func backlog() int {
	if *outageTime >= showLimit {
		return 12
	}
	return 4
}

// outageSite has two download managers of the same kind: radarr stops, and other works.
type outageSite struct {
	*site

	other        *standin.Manager
	otherProfile string
	stoppedID    string
	sent         []string // at radarr before it stops
	waiting      []string // approved for radarr when it stops
	stoppedAt    time.Time
}

// TestOutage is the proof for AC-3 of spec 0002: a download manager stops, by
// refusing each connection or by never answering.
func TestOutage(t *testing.T) {
	t.Parallel()
	if *outageTime == 0 {
		t.Skip("no -outage")
	}
	checks := []struct {
		name string
		run  func(context.Context, *testing.T, *outageSite)
	}{{"state", checkState}, {"requests", checkOtherRequests}, {"availability", checkOtherAvailability}, {"pages", checkPages}}
	ways := map[string]func(*standin.Server) error{
		"refuses": (*standin.Server).Close,
		"hangs":   func(server *standin.Server) error { server.Hang(); return nil },
	}
	perOutage := len(checks) + 1
	ctx := expect(t, perOutage*len(ways)*len(strings.Split(*engines, ",")))
	for engine := range strings.SplitSeq(*engines, ",") {
		for way, stop := range ways {
			t.Run(engine+"-"+way, func(t *testing.T) {
				t.Parallel()
				s := newOutageSite(ctx, t, engine, engine+"-"+way)
				s.stop(ctx, t, stop)
				t.Run("during", func(t *testing.T) {
					for _, check := range checks {
						t.Run(check.name, func(t *testing.T) {
							t.Parallel()
							t.Cleanup(func() { record(t, s.evidence) })
							check.run(ctx, t, s)
						})
					}
				})
				t.Run("after", func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					checkRecovery(ctx, t, s)
				})
			})
		}
	}
}

func newOutageSite(ctx context.Context, t *testing.T, engine, name string) *outageSite {
	t.Helper()
	// The download manager then answers for availability, so the one that stops holds that up too.
	s := &outageSite{site: newSite(ctx, t, engine, name, "BLOOM_REQUEST_AVAILABILITY_SOURCE=download_manager")}
	var err error
	if s.other, err = standin.NewManager(ctx, *address, "radarr"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeIt(t, s.other.Close); s.keepCalls(t, "other-calls", s.other.Server) })
	var profile struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "other", http.MethodPost, "/download-managers", standin.Object{
		"kind": "radarr", "name": "other", "base_url": s.other.URL, "api_key": standin.ManagerKey, "allow_insecure": true,
	}, nil)
	s.do(ctx, t, http.StatusCreated, "other-profile", http.MethodPost, "/request-profiles", standin.Object{
		"name": "other", "kinds": []string{"movie"}, "download_manager_kind": "radarr", "download_manager_instance": "other",
		"quality_profile": "7", "root_folder": "/media", "tags": []string{},
	}, &profile)
	s.otherProfile = profile.ID
	for _, state := range s.managers(ctx, t) {
		if state.Name == "radarr" {
			s.stoppedID = state.ID
		}
	}
	return s
}

func (s *outageSite) managers(ctx context.Context, t *testing.T) []connection {
	t.Helper()
	var managers struct{ Items []connection }
	s.do(ctx, t, http.StatusOK, "managers", http.MethodGet, "/download-managers", nil, &managers)
	return managers.Items
}

// stop gives radarr requests that are sent and requests that wait, and stops it.
func (s *outageSite) stop(ctx context.Context, t *testing.T, stop func(*standin.Server) error) {
	t.Helper()
	for number := range backlog() {
		s.sent = append(s.sent, s.ask(ctx, t, "movie", 3000+number))
		s.waiting = append(s.waiting, s.ask(ctx, t, "movie", 3100+number))
	}
	for _, id := range s.sent {
		s.approve(ctx, t, id)
	}
	for _, id := range s.sent {
		s.waitStatus(ctx, t, id, "processing")
	}
	// An older binary has no such page. The check of the state then says so.
	err := harness.Eventually(ctx, shortPass, func() error {
		states, err := s.connections(ctx, "before")
		if err != nil && strings.Contains(err.Error(), "answered 404") {
			return nil
		}
		for _, state := range states {
			if state.Status != "ok" {
				err = errors.Join(err, fmt.Errorf("before the outage: %+v", state))
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := stop(s.radarr.Server); err != nil {
		t.Fatal(err)
	}
	s.stoppedAt = time.Now()
	for _, id := range s.waiting {
		s.approve(ctx, t, id)
	}
}

// askOther asks for a movie at the manager that works, and approves it.
func (s *outageSite) askOther(ctx context.Context, t *testing.T, tmdbID int) string {
	t.Helper()
	var request mediaRequest
	input := standin.Object{"kind": "movie", "provider_id": strconv.Itoa(tmdbID), "profile_id": s.otherProfile, "seasons": []int{}}
	if err := s.member.Expect(ctx, http.StatusCreated, fmt.Sprint("ask-", tmdbID), http.MethodPost, "/requests", input, &request); err != nil {
		t.Fatal(err)
	}
	s.approve(ctx, t, request.ID)
	return request.ID
}

// untilOutageEnds waits for the part of the outage that is left.
func (s *outageSite) untilOutageEnds(ctx context.Context, before time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(time.Until(s.stoppedAt.Add(*outageTime - before))):
	}
}

type connection struct {
	Kind, ID, Name, Status, Failure string
	CheckedAt                       time.Time `json:"checked_at"`
	FailedSince                     time.Time `json:"failed_since"`
}

func (s *outageSite) connections(ctx context.Context, name string) ([]connection, error) {
	var answer struct{ Items []connection }
	err := s.api.Expect(ctx, http.StatusOK, "connections-"+name, http.MethodGet, "/connections", nil, &answer)
	if err == nil && len(answer.Items) != 4 {
		err = fmt.Errorf("%d connections, want 3 download managers and 1 media server", len(answer.Items))
	}
	return answer.Items, err
}

// stoppedState reads the state. It returns an error while radarr does not
// show as failed, and stops the check when another connection does.
func (s *outageSite) stoppedState(ctx context.Context, t *testing.T, name string) (connection, error) {
	t.Helper()
	states, err := s.connections(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	var stopped connection
	for _, state := range states {
		if state.ID == s.stoppedID {
			stopped = state
		} else if state.Status != "ok" || !state.FailedSince.IsZero() {
			t.Fatalf("a connection that works shows a failure: %+v", state)
		}
	}
	if stopped.Status != "failed" {
		err = fmt.Errorf("the connection that stopped is %q", stopped.Status)
	}
	return stopped, err
}

// checkState: only the connection that stopped shows a failure, with its time.
func checkState(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	var failed connection
	s.wait(ctx, t, showLimit, "the failure shows", func() (err error) {
		failed, err = s.stoppedState(ctx, t, "failed")
		return err
	})
	t.Logf("showed after %s", time.Since(s.stoppedAt).Round(time.Second))
	// A check can be on its way when the manager stops, so its start can be a moment earlier.
	if delay := failed.FailedSince.Sub(s.stoppedAt); delay < -10*time.Second || delay > 40*time.Second || failed.Failure != "unreachable" {
		t.Errorf("failed as %q, %s after the stop, want unreachable within one check", failed.Failure, delay)
	}
	for ctx.Err() == nil && time.Since(s.stoppedAt) < *outageTime-5*time.Second {
		time.Sleep(time.Second)
		if now, err := s.stoppedState(ctx, t, "failed"); err != nil || !now.FailedSince.Equal(failed.FailedSince) {
			t.Fatalf("the failure changed from %+v to %+v: %v", failed, now, err)
		}
	}
	if err := s.member.Expect(ctx, http.StatusForbidden, "connections-member", http.MethodGet, "/connections", nil, nil); err != nil {
		t.Error(err)
	}
}

// checkOtherRequests: the manager that works gets an approved request in time,
// at the start, in the middle and at the end of the outage.
func checkOtherRequests(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	for index, before := range []time.Duration{*outageTime, *outageTime / 2, sendLimit + 5*time.Second} {
		s.untilOutageEnds(ctx, before)
		film := 3200 + index
		id, asked := s.askOther(ctx, t, film), time.Now()
		s.wait(ctx, t, sendLimit, "the request at the other manager is sent", func() error { return s.isStatus(ctx, id, "processing") })
		t.Logf("sent after %s", time.Since(asked).Round(100*time.Millisecond))
		if added := s.other.Added(film); len(added) != 1 {
			t.Errorf("added the movie %d times, want once", len(added))
		}
	}
}

// checkOtherAvailability: a movie at the manager that works becomes available.
func checkOtherAvailability(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	const film = 3300
	id := s.askOther(ctx, t, film)
	s.wait(ctx, t, sendLimit, "the request at the other manager is sent", func() error { return s.isStatus(ctx, id, "processing") })
	s.other.Arrive(film)
	s.waitStatus(ctx, t, id, "available")
}

// pages are the reads behind the pages that do not need radarr. The answers for
// one title come from TMDB.
var pages = []string{
	"/auth/me", "/accounts", "/roles", "/invites", "/invites/servers", "/people/servers", "/me/account", "/me/sessions",
	"/media-servers", "/media-servers/{server}", "/media-servers/{server}/libraries", "/media-servers/{server}/users",
	"/media-servers/{server}/libraries/catalog", "/people/servers/{server}/users", "/library/recently-added",
	"/download-managers", "/download-managers/{other}/options", "/request-profiles", "/requests", "/requests/quota", "/requests/requesters",
	"/requests/{stopped request}", "/notification-channels", "/me/notification-preferences", "/imports", "/activity",
	"/playback/now", "/playback/history", "/stats/overview", "/stats/daily", "/stats/libraries", "/stats/users", "/stats/titles?kind=movie",
	"/stats/patterns", "/stats/concurrency", "/metadata/movies/3000", "/metadata/movies/3000/ratings", "/metadata/series/2001", "/metadata/providers/tmdb/key",
}

// checkPages: each page that does not need the manager answers as usual, and /readyz stays 200.
func checkPages(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	otherID := ""
	for _, manager := range s.managers(ctx, t) {
		if manager.Name == "other" {
			otherID = manager.ID
		}
	}
	fill := strings.NewReplacer("{server}", s.serverID, "{other}", otherID, "{stopped request}", s.sent[0])
	rounds := 0
	for done := false; !done && ctx.Err() == nil; rounds++ {
		done = rounds > 0 && time.Since(s.stoppedAt) > *outageTime-20*time.Second
		var calls sync.WaitGroup
		for index, page := range pages {
			calls.Go(func() { s.quick(ctx, t, fmt.Sprint("page-", index), http.StatusOK, "/api/v1"+fill.Replace(page)) })
		}
		for _, path := range []string{"/readyz", "/", "/admin/download-managers"} {
			calls.Go(func() { s.quick(ctx, t, "", http.StatusOK, path) })
		}
		calls.Wait()
		time.Sleep(2 * time.Second)
	}
	t.Logf("%d rounds over %d pages", rounds, len(pages))
	// The control: a page that needs the manager does not work.
	if err := s.api.Expect(ctx, http.StatusOK, "stopped-options", http.MethodGet, "/download-managers/"+s.stoppedID+"/options", nil, nil); err == nil {
		t.Error("the manager that stopped still gives its options, so this proves nothing")
	}
}

// quick reads a path as the administrator and reports a wrong or a late answer.
func (s *outageSite) quick(ctx context.Context, t *testing.T, name string, status int, path string) {
	t.Helper()
	asked := time.Now()
	var err error
	if name == "" {
		err = s.bloom.Get(ctx, status, path)
	} else {
		err = s.api.Expect(ctx, status, name, http.MethodGet, strings.TrimPrefix(path, "/api/v1"), nil, nil)
	}
	if took := time.Since(asked); err != nil || took > pageLimit {
		t.Errorf("%s: after %s: %v", path, took.Round(time.Millisecond), err)
	}
}

// checkRecovery: a restart keeps the time of the failure, the failure clears in
// time, and no title was added twice.
func checkRecovery(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	s.untilOutageEnds(ctx, 0)
	// A restart while a request is on its way would leave it alone for the 10
	// minutes of its lease. That is the subject of AC-2, not of this check.
	s.wait(ctx, t, minutePass, "no request is on its way", func() error {
		var open struct{ Items []mediaRequest }
		err := s.api.Expect(ctx, http.StatusOK, "approved", http.MethodGet, "/requests?status=approved", nil, &open)
		if err == nil && len(open.Items) != 0 {
			err = fmt.Errorf("%d requests are approved and not settled", len(open.Items))
		}
		return err
	})
	before, err := s.stoppedState(ctx, t, "before-restart")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.bloom.Stop(), s.bloom.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
	if after, err := s.stoppedState(ctx, t, "after-restart"); err != nil || !after.FailedSince.Equal(before.FailedSince) {
		t.Errorf("the restart changed %+v to %+v: %v", before, after, err)
	}
	t.Logf("the outage lasted %s", time.Since(s.stoppedAt).Round(time.Second))
	if err := s.radarr.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	resumed := time.Now()
	s.wait(ctx, t, clearLimit, "the failure clears", func() error {
		states, err := s.connections(ctx, "cleared")
		for _, state := range states {
			if state.Status != "ok" || !state.FailedSince.IsZero() {
				err = errors.Join(err, fmt.Errorf("%+v", state))
			}
		}
		return err
	})
	t.Logf("cleared after %s", time.Since(resumed).Round(time.Second))
	s.checkSentOnce(ctx, t)
	s.checkLog(t)
}

// checkSentOnce approves what failed again, as the guide says, and counts.
func (s *outageSite) checkSentOnce(ctx context.Context, t *testing.T) {
	t.Helper()
	failed := 0
	for _, id := range s.waiting {
		if s.isStatus(ctx, id, "failed") == nil {
			failed++
			s.approve(ctx, t, id)
		}
	}
	t.Logf("%d of %d requests failed during the outage", failed, len(s.waiting))
	for number, id := range append(slices.Clip(s.sent), s.waiting...) {
		film := 3000 + number
		if number >= len(s.sent) {
			film = 3100 + number - len(s.sent)
		}
		s.waitStatus(ctx, t, id, "processing")
		if added := s.radarr.Added(film); len(added) != 1 {
			t.Errorf("the manager that stopped got movie %d %d times, want once", film, len(added))
		}
	}
}

// checkLog: one line for the failure and one for its end, without key or address.
func (s *outageSite) checkLog(t *testing.T) {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(s.evidence, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for line := range strings.Lines(string(log)) {
		var entry struct {
			Time time.Time
			Msg  string
		}
		// A reused evidence folder still has the log of an earlier run.
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Time.After(s.stoppedAt) {
			counts[entry.Msg]++
		}
	}
	if counts["connection failed"] != 1 || counts["connection works again"] != 1 {
		t.Errorf("the log has %d failures and %d ends, want one of each", counts["connection failed"], counts["connection works again"])
	}
	for _, secret := range []string{standin.ManagerKey, strings.TrimPrefix(s.radarr.URL, "http://")} {
		if strings.Contains(string(log), secret) {
			t.Errorf("the log has %q", secret)
		}
	}
}
