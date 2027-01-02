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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// mediaServerChecks run one after the other on an installation of their own, because
// they keep every place for calls to the media server in use.
var mediaServerChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *site)
}{
	{"busy-media-server", checkBusyServer(10 * time.Second)},
	// Longer than one call waits for a place, so the work has to try again.
	{"very-busy-media-server", checkBusyServer(35 * time.Second)},
	{"signup-while-busy", checkSignupWhileBusy},
	{"unknown-media-server", checkUnknownServer}, // After a sync, so the known server has records.
	{"stop-while-busy", checkStopWhileBusy},
}

func TestMediaServer(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	ctx := expect(t, len(mediaServerChecks)*len(strings.Split(*engines, ",")), 6*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, "media-server-"+engine, *binary)
			for _, check := range mediaServerChecks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s)
				})
			}
		})
	}
}

// useEveryPlace keeps the four places for calls in use with images, as a page full of
// pictures does, until the returned function is called. That one returns how long a
// picture waited at least before Bloom had no place for it.
func (s *site) useEveryPlace(ctx context.Context, t *testing.T) (free func() time.Duration) {
	t.Helper()
	release := s.jellyfin.HoldImages()
	ctx, stop := context.WithCancel(ctx)
	var readers sync.WaitGroup
	var mu sync.Mutex
	var shortest time.Duration
	for range 12 { // Four wait for the media server, the others for a place.
		readers.Go(func() {
			for ctx.Err() == nil {
				asked := time.Now()
				status, _, err := s.api.Send(ctx, http.MethodGet, "/media-servers/"+s.serverID+"/items/"+noRecord+"/image?type=Primary", nil)
				if err != nil {
					return // The check is over, or Bloom stopped.
				}
				if took := time.Since(asked); status == http.StatusServiceUnavailable {
					mu.Lock()
					if shortest == 0 || took < shortest {
						shortest = took
					}
					mu.Unlock()
				}
			}
		})
	}
	s.wait(ctx, t, shortPass, "every place is in use", func(ctx context.Context) error {
		_, err := s.refusesPage(ctx)
		return err
	})
	return sync.OnceValue(func() time.Duration {
		stop()
		release()
		readers.Wait()
		return shortest
	})
}

// refusesPage: a page call finds no free place. It returns how long the answer took.
func (s *site) refusesPage(ctx context.Context) (time.Duration, error) {
	asked := time.Now()
	status, answer, err := s.api.Send(ctx, http.MethodGet, "/media-servers/"+s.serverID+"/libraries", nil)
	took := time.Since(asked)
	if err == nil && status != http.StatusServiceUnavailable {
		err = fmt.Errorf("a page call answers %d after %s, want 503: %s", status, took, answer)
	}
	return took, err
}

// noPlace is how the log names a signup that found every place for calls to
// the media server in use. Bloom says it before it asks the server for anything. The
// answer is the same 503 as for a person who is locked or a database that is busy, and
// those can come later.
const noPlace = "media server provision_user: saturated"

// doWithPlace sends a signup. While the other checks use every place, it
// sends it again, as a person does who is told to try again. Each other answer counts.
func (s *site) doWithPlace(ctx context.Context, t *testing.T, want int, name, method, path string, input any) {
	t.Helper()
	s.wait(ctx, t, shortPass, name+" gets a place", func(ctx context.Context) error {
		status, answer, err := s.api.Send(ctx, method, path, input)
		if err != nil {
			return err
		}
		if status != want && status == http.StatusServiceUnavailable && s.hadNoPlace(t, answer) {
			return errors.New("every place is in use")
		}
		if status != want {
			t.Fatalf("%s: %s %s answered %d, want %d: %s", name, method, path, status, want, answer)
		}
		return nil
	})
}

// hadNoPlace looks in the log for the reason of a 503, which the answer does not give.
func (s *site) hadNoPlace(t *testing.T, answer []byte) bool {
	t.Helper()
	var refused struct {
		RequestID string `json:"request_id"`
	}
	log, err := os.ReadFile(filepath.Join(s.evidence, "server.log"))
	if err = errors.Join(err, json.Unmarshal(answer, &refused)); err != nil || refused.RequestID == "" {
		t.Fatalf("no reason for the answer %s: %v", answer, err)
	}
	for line := range strings.Lines(string(log)) {
		var entry struct {
			Msg, Error string
			RequestID  string `json:"request_id"`
		}
		if json.Unmarshal([]byte(line), &entry) == nil && entry.RequestID == refused.RequestID && entry.Msg == "request failed" {
			return strings.HasSuffix(entry.Error, noPlace)
		}
	}
	return false
}

// checkSignupWhileBusy: a signup that finds no place leaves nothing behind. The media
// server is not asked for a person, no unfinished signup waits, and the invite still works.
func checkSignupWhileBusy(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	var invite struct{ Code string }
	s.do(ctx, t, http.StatusCreated, "busy-invite", http.MethodPost, "/invites",
		standin.Object{"media_server_id": s.serverID, "label": "Busy", "max_uses": 1}, &invite)
	path, person := "/invite/"+invite.Code+"/accept", standin.Object{"username": "Patient", "password": memberPassword}
	created := len(s.jellyfin.Calls(http.MethodPost, "/Users/New"))
	free := s.useEveryPlace(ctx, t)
	defer free()
	status, answer, err := s.bloom.Visitor().Send(ctx, http.MethodPost, path, person)
	if err != nil || status != http.StatusServiceUnavailable || !s.hadNoPlace(t, answer) {
		t.Fatalf("the signup without a place answers %d (%v), want 503 for that reason: %s", status, err, answer)
	}
	if asked := len(s.jellyfin.Calls(http.MethodPost, "/Users/New")) - created; asked != 0 || s.jellyfin.HasUser("Patient") {
		t.Errorf("the media server was asked for %d people, want none", asked)
	}
	if stored := len(s.snapshot(ctx, t)["invite_provisioning_failures"].Rows); stored != 0 {
		t.Errorf("%d signups are stored as unfinished, want none", stored)
	}
	free()
	s.doWithPlace(ctx, t, http.StatusCreated, "busy-signup", http.MethodPost, path, person)
	if !s.jellyfin.HasUser("Patient") {
		t.Error("the person of the repeated signup is not at the media server")
	}
}

// checkBusyServer: a library sync and an import that start while every place is in use
// complete afterwards. Neither they nor the media server ever show as failed.
func checkBusyServer(busy time.Duration) func(context.Context, *testing.T, *site) {
	return func(ctx context.Context, t *testing.T, s *site) {
		t.Helper()
		s.workWhileBusy(ctx, t, busy)
	}
}

func (s *site) workWhileBusy(ctx context.Context, t *testing.T, busy time.Duration) {
	t.Helper()
	name := fmt.Sprintf("Film of %s", busy)
	library, viewer := s.jellyfin.AddLibrary("Library of "+name, "movies"), s.jellyfin.AddUser("Viewer of "+name, false)
	s.jellyfin.ClearHistory()
	s.jellyfin.AddHistory(viewer, s.jellyfin.AddItem(library, "Movie", name), name, time.Now().AddDate(0, 0, -7), 3600)
	free := s.useEveryPlace(ctx, t)
	defer free()
	started := time.Now()
	s.do(ctx, t, http.StatusAccepted, "busy-sync", http.MethodPost, "/media-servers/"+s.serverID+"/catalog/sync", nil, nil)
	var job importJob
	s.do(ctx, t, http.StatusCreated, "busy-import", http.MethodPost, "/imports",
		standin.Object{"media_server_id": s.serverID, "source": "playback_reporting"}, &job)
	failed := map[string]bool{}
	var slowestPage time.Duration
	for time.Since(started) < busy {
		took, err := s.refusesPage(ctx)
		if err != nil {
			t.Error(err)
		}
		slowestPage = max(slowestPage, took)
		s.noteFailures(ctx, t, job.ID, failed)
		time.Sleep(500 * time.Millisecond)
	}
	// A picture waits for a place and a page call does not, on the same slow machine.
	picture := free()
	t.Logf("the slowest page call took %s, and a picture waited at least %s", slowestPage, picture)
	if picture == 0 || slowestPage > picture/2 {
		t.Errorf("the slowest page call took %s, want less than half of the %s that a picture waits", slowestPage, picture)
	}
	freed := time.Now()
	// An import whose write found the database busy goes on when its lease of 45 seconds
	// ends. That is later than shortPass, so the run shows it.
	s.wait(ctx, t, minutePass, "the sync and the import complete", func(ctx context.Context) error {
		s.noteFailures(ctx, t, job.ID, failed)
		if len(failed) > 0 {
			return nil // They are reported below.
		}
		if err := s.api.Expect(ctx, http.StatusOK, "busy-import", http.MethodGet, "/imports/"+job.ID, nil, &job); err != nil {
			return err
		}
		if job.State != "completed" || job.Imported != 1 || s.syncState(ctx, t) != "completed" {
			return fmt.Errorf("the sync is %s and the import %+v", s.syncState(ctx, t), job)
		}
		return s.libraryHas(ctx, "busy-library", library, name)
	})
	if took := time.Since(freed); took > shortPass {
		fmt.Printf("NOTE\t%s\tthe sync and the import completed only %s after the places were free\n", t.Name(), took.Round(time.Second))
	}
	for what := range failed {
		t.Errorf("%s shows as failed", what)
	}
}

func (s *site) syncState(ctx context.Context, t *testing.T) string {
	t.Helper()
	for _, row := range s.snapshot(ctx, t)["library_syncs"].Rows {
		return text(row["state"])
	}
	return "missing"
}

// noteFailures adds what shows as failed now.
func (s *site) noteFailures(ctx context.Context, t *testing.T, importID string, failed map[string]bool) {
	t.Helper()
	if s.syncState(ctx, t) == "failed" {
		failed["the library sync"] = true
	}
	var job importJob
	s.do(ctx, t, http.StatusOK, "busy-import", http.MethodGet, "/imports/"+importID, nil, &job)
	if job.State == "failed" {
		failed["the import"] = true
	}
	var states struct{ Items []connection }
	s.do(ctx, t, http.StatusOK, "busy-connections", http.MethodGet, "/connections", nil, &states)
	for _, state := range states.Items {
		if state.Status == "failed" {
			failed[fmt.Sprintf("the connection %+v", state)] = true
		}
	}
}

// checkStopWhileBusy: work that waits for a place does not hold up the shutdown.
func checkStopWhileBusy(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	free := s.useEveryPlace(ctx, t)
	defer free()
	s.do(ctx, t, http.StatusAccepted, "stop-sync", http.MethodPost, "/media-servers/"+s.serverID+"/catalog/sync", nil, nil)
	s.wait(ctx, t, shortPass, "the sync waits", func(ctx context.Context) error {
		if state := s.syncState(ctx, t); state != "running" {
			return fmt.Errorf("the sync is %s", state)
		}
		return nil
	})
	asked := time.Now()
	if err := s.bloom.Stop(); err != nil {
		t.Error(err)
	}
	if took := time.Since(asked); took > 8*time.Second { // An image that Bloom already asked for takes up to five.
		t.Errorf("the shutdown took %s", took)
	}
}
