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
	// pageLimit catches each page that waits for the manager: Bloom gives up on a
	// service after 5 or 10 seconds. The rest is for a machine with much to do.
	pageLimit = 4500 * time.Millisecond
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

	other                            *standin.Manager
	otherProfile, stoppedID, otherID string
	sent                             []string // at radarr before it stops
	waiting                          []string // approved for radarr when it stops
	stoppedAt                        time.Time
	// What the reads need: a person who watched a film, and a request at other.
	viewer, library, film, series, otherSent string
	addresses, routes                        []string
	reported                                 sync.Map // each path whose failure is already told
	// restarts makes this outage the one in which Bloom restarts.
	restarts bool
	// during counts the checks that need the outage. recovered closes after it.
	during    sync.WaitGroup
	recovered chan struct{}
	// running is held by each round of reads, and by the restart.
	running sync.RWMutex
}

// TestOutage is the proof for AC-3 of spec 0002: a download manager stops, by
// refusing each connection or by never answering, and then works again.
func TestOutage(t *testing.T) {
	t.Parallel()
	if *outageTime == 0 {
		t.Skip("no -outage")
	}
	ways := map[string]func(*standin.Server) error{
		"refuses": (*standin.Server).Close,
		"hangs":   func(server *standin.Server) error { server.Hang(); return nil },
	}
	databases := strings.Split(*engines, ",")
	// Five checks for each outage, and one restart.
	ctx := expect(t, 5*len(ways)*len(databases)+1, 6*time.Minute)
	for _, engine := range databases {
		for way, stop := range ways {
			t.Run(engine+"-"+way, func(t *testing.T) {
				t.Parallel()
				// The download manager then answers for availability, so the one that stops holds that up too.
				s := newOutageSite(ctx, t, engine, engine+"-"+way, "BLOOM_REQUEST_AVAILABILITY_SOURCE=download_manager")
				s.restarts = engine == databases[0] && way == "hangs"
				s.stop(ctx, t, stop)
				s.checkOutage(ctx, t)
			})
		}
	}
}

// checkOutage runs every check at the same time. The reads go on until the
// recovery, which begins when the checks that need the outage are done.
func (s *outageSite) checkOutage(ctx context.Context, t *testing.T) {
	t.Helper()
	run := func(name string, check func(context.Context, *testing.T, *outageSite)) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			t.Cleanup(func() { record(t, s.evidence) })
			check(ctx, t, s)
		})
	}
	needing := map[string]func(context.Context, *testing.T, *outageSite){
		"state": checkState, "requests": checkOtherRequests, "availability": checkOtherAvailability,
	}
	s.during.Add(len(needing))
	for name, check := range needing {
		run(name, func(ctx context.Context, t *testing.T, s *outageSite) {
			t.Helper()
			defer s.during.Done()
			check(ctx, t, s)
		})
	}
	run("pages", checkPages)
	run("recovery", func(ctx context.Context, t *testing.T, s *outageSite) {
		t.Helper()
		defer close(s.recovered)
		s.during.Wait()
		s.untilOutageEnds(ctx, 0)
		if s.restarts {
			t.Run("restart", func(t *testing.T) {
				t.Cleanup(func() { record(t, s.evidence) })
				checkRestart(ctx, t, s)
			})
		}
		checkRecovery(ctx, t, s)
	})
}

func newOutageSite(ctx context.Context, t *testing.T, engine, name string, more ...string) *outageSite {
	t.Helper()
	// The reads open the same invite and the same reset link again and again.
	more = append(more, "BLOOM_LOGIN_RATE_BURST=1000")
	s := &outageSite{site: newSite(ctx, t, engine, name, *binary, more...), recovered: make(chan struct{})}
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
		switch state.Name {
		case "radarr":
			s.stoppedID = state.ID
		case "other":
			s.otherID = state.ID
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
	s.addLibrary(ctx, t)
	s.otherSent = s.askOther(ctx, t, 3400)
	s.waitStatus(ctx, t, s.otherSent, "processing")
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
	s.prepareReads(ctx, t)
	// An older binary has no such page. The check of the state then says so.
	err := harness.Eventually(ctx, shortPass, func(ctx context.Context) error {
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
	s.stoppedAt = time.Now()
	if err := stop(s.radarr.Server); err != nil {
		t.Fatal(err)
	}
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
	s.wait(ctx, t, showLimit, "the failure shows", func(ctx context.Context) (err error) {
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
		s.wait(ctx, t, sendLimit, "the request at the other manager is sent", func(ctx context.Context) error { return s.isStatus(ctx, id, "processing") })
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
	s.wait(ctx, t, sendLimit, "the request at the other manager is sent", func(ctx context.Context) error { return s.isStatus(ctx, id, "processing") })
	s.other.Arrive(film)
	s.waitStatus(ctx, t, id, "available")
}

// nothingUnderWay waits until no approved request is left.
func (s *outageSite) nothingUnderWay(ctx context.Context, t *testing.T, limit time.Duration) {
	t.Helper()
	s.wait(ctx, t, limit, "every approved request is sent or has failed", func(ctx context.Context) error {
		var open struct{ Items []mediaRequest }
		err := s.api.Expect(ctx, http.StatusOK, "approved", http.MethodGet, "/requests?status=approved", nil, &open)
		if err == nil && len(open.Items) != 0 {
			err = fmt.Errorf("%d requests are approved and not settled", len(open.Items))
		}
		return err
	})
}

// checkRestart: a restart during the outage keeps the time of the failure.
func checkRestart(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	// A restart while a request is on its way would leave it alone for the 10
	// minutes of its lease. That is the subject of AC-2, not of this check.
	s.nothingUnderWay(ctx, t, minutePass)
	before, err := s.stoppedState(ctx, t, "before-restart")
	if err != nil {
		t.Fatal(err)
	}
	s.running.Lock()
	err = errors.Join(s.bloom.Stop(), s.bloom.Start(ctx, *binary))
	s.running.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if after, err := s.stoppedState(ctx, t, "after-restart"); err != nil || !after.FailedSince.Equal(before.FailedSince) {
		t.Errorf("the restart changed %+v to %+v: %v", before, after, err)
	}
}

// checkRecovery: the manager answers again, and the same Bloom notices it in
// time. No title was added twice.
func checkRecovery(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	if _, err := s.stoppedState(ctx, t, "before-recovery"); err != nil {
		t.Fatal(err)
	}
	t.Logf("the outage lasted %s", time.Since(s.stoppedAt).Round(time.Second))
	if err := s.radarr.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	resumed := time.Now()
	s.wait(ctx, t, clearLimit, "the failure clears", func(ctx context.Context) error {
		state, _ := s.stoppedState(ctx, t, "cleared") //nolint:errcheck // It fails while the state is good, which is wanted here.
		if state.Status != "ok" || !state.FailedSince.IsZero() {
			return fmt.Errorf("%+v", state)
		}
		return nil
	})
	t.Logf("cleared after %s", time.Since(resumed).Round(time.Second))
	s.nothingUnderWay(ctx, t, minutePass)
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
