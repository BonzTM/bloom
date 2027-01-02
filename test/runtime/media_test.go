//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

type watch struct {
	ID           string
	Username     string
	ItemName     string `json:"item_name"`
	LibraryID    string `json:"library_id"`
	DeviceName   string `json:"device_name"`
	Source       string
	ImportSource string     `json:"import_source"`
	EndedAt      *time.Time `json:"ended_at"`
}

// watches reads the stored watches of one person: "now" has the open ones and
// "history" the ended ones.
func (s *site) watches(ctx context.Context, list, name, userID string) ([]watch, error) {
	var page struct {
		Items []struct {
			watch
			UserID string `json:"media_user_id"`
		}
	}
	err := s.api.Expect(ctx, http.StatusOK, name, http.MethodGet, "/playback/"+list+"?page_size=100", nil, &page)
	var found []watch
	for _, item := range page.Items {
		if item.UserID == userID {
			found = append(found, item.watch)
		}
	}
	return found, err
}

// checkPlayback: a session of the media server becomes one watch, and the watch
// ends with the session. An app that plays nothing makes none. At the same time, three
// apps have a fault in their name: Bloom repairs it and keeps the watch. The user of a
// fourth has a broken identifier: only that session is skipped, and the log says so once.
func checkPlayback(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	viewer, idle := s.jellyfin.AddUser("Viewer", false), s.jellyfin.AddUser("Idle", false)
	library := s.jellyfin.AddLibrary("Evening films", "movies")
	item := s.jellyfin.AddItem(library, "Movie", "The Watched Film")
	s.jellyfin.Connect(idle, "idle-phone")
	repaired := s.jellyfin.AddUser("Repaired", false)
	for device, name := range map[string]string{"zero-tv": "Kitchen\x00 TV", "tab-tv": "Living\tRoom\n", "long-tv": strings.Repeat("x", 1<<20)} {
		s.jellyfin.Play(repaired, device, item, standin.Object{"DeviceName": name})
	}
	s.jellyfin.Play(repaired, "broken-tv", item, standin.Object{"UserId": "broken"})
	s.jellyfin.Play(viewer, "viewer-tv", item)
	one := func(list string, ended bool) func(context.Context) error {
		return func(ctx context.Context) error {
			found, err := s.watches(ctx, list, "playback-"+list, viewer)
			if err != nil {
				return err
			}
			if len(found) != 1 || found[0].ItemName != "The Watched Film" || found[0].Username != "Viewer" ||
				found[0].Source != "poll" || (found[0].EndedAt != nil) != ended {
				return fmt.Errorf("watches of the viewer in %q are %+v, want one from a poll, ended=%t", list, found, ended)
			}
			return nil
		}
	}
	s.wait(ctx, t, minutePass, "the session becomes a watch", one("now", false))
	if found, err := s.watches(ctx, "now", "playback-idle", idle); err != nil || len(found) != 0 {
		t.Fatalf("watches of the idle person are %+v (%v), want none", found, err)
	}
	s.checkRepairedNames(ctx, t, repaired)
	for _, device := range []string{"zero-tv", "tab-tv", "long-tv", "broken-tv"} {
		s.jellyfin.Stop(device)
	}
	s.jellyfin.Stop("viewer-tv")
	s.wait(ctx, t, shortPass, "the watch ends with the session", one("history", true))
}

func (s *site) checkRepairedNames(ctx context.Context, t *testing.T, userID string) {
	t.Helper()
	found, err := s.watches(ctx, "now", "playback-repaired", userID)
	names := make([]string, 0, len(found))
	for _, watch := range found {
		names = append(names, watch.DeviceName)
	}
	slices.Sort(names)
	if want := []string{"Kitchen TV", "Living Room", strings.Repeat("x", 500)}; err != nil || !slices.Equal(names, want) {
		t.Errorf("devices of the apps with a fault are %.60q (%v), want %.60q", names, err, want)
	}
	log, err := os.ReadFile(filepath.Join(s.evidence, "server.log"))
	// Other checks have skipped records of their own.
	if count := strings.Count(string(log), `"record":"session"`); err != nil || count != 1 {
		t.Errorf("the log names a skipped record %d times (%v), want once for all polls", count, err)
	}
}

// checkCatalog: each library has its own items after one sync, and no others. On
// SQLite, a binary older than 57ac91a can fail that sync when something else
// writes at the same moment. Only -repeat-sync accepts this: the check then asks
// again as an operator does, and prints how often.
func checkCatalog(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	films, shows := s.jellyfin.AddLibrary("Films", "movies"), s.jellyfin.AddLibrary("Shows", "tvshows")
	s.jellyfin.AddItem(films, "Movie", "First Film")
	s.jellyfin.AddItem(films, "Movie", "Second Film")
	s.jellyfin.AddItem(shows, "Series", "First Show")
	s.syncLibraries(ctx, t, map[string][]string{films: {"First Film", "Second Film"}, shows: {"First Show"}})
}

// syncLibraries asks for one sync and waits for the items of each library.
func (s *site) syncLibraries(ctx context.Context, t *testing.T, want map[string][]string) {
	t.Helper()
	sync := "/media-servers/" + s.serverID + "/catalog/sync"
	s.do(ctx, t, http.StatusAccepted, "catalog-sync", http.MethodPost, sync, nil, nil)
	repeated := 0
	s.wait(ctx, t, shortPass, "the items of the libraries appear", func(ctx context.Context) error {
		var err error
		for library, names := range want {
			err = errors.Join(err, s.libraryHas(ctx, "catalog-"+library, library, names...))
		}
		// Bloom accepts a new sync only when none waits or runs.
		if err != nil && s.repeatSync && s.api.Expect(ctx, http.StatusAccepted, "catalog-sync-again", http.MethodPost, sync, nil, nil) == nil {
			repeated++
		}
		return err
	})
	if repeated > 0 {
		fmt.Printf("NOTE\t%s\tasked for the sync %d more times; see server.log\n", t.Name(), repeated)
	}
}

func (s *site) libraryHas(ctx context.Context, name, library string, want ...string) error {
	var page struct{ Items []struct{ Name string } }
	path := "/media-servers/" + s.serverID + "/libraries/" + library + "/items"
	if err := s.api.Expect(ctx, http.StatusOK, name, http.MethodGet, path, nil, &page); err != nil {
		return err
	}
	names := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		names = append(names, item.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		return fmt.Errorf("items are %q, want %q", names, want)
	}
	return nil
}

type importJob struct {
	ID, State                          string
	Read, Imported, Skipped, Duplicate int
	LastError                          string `json:"last_error"`
}

// checkImports: the history plugin has three good rows and a broken one. A
// second import of the same rows adds nothing, and the export of Bloom itself neither.
func checkImports(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	person := s.jellyfin.AddUser("Historian", false)
	library := s.jellyfin.AddLibrary("Old films", "movies")
	started := time.Now().AddDate(0, 0, -7)
	for day, name := range []string{"Old Film A", "Old Film B", "Old Film C"} {
		s.jellyfin.AddHistory(person, s.jellyfin.AddItem(library, "Movie", name), name, started.AddDate(0, 0, day), 3600)
	}
	s.jellyfin.AddHistory(person, s.jellyfin.AddItem(library, "Movie", "Broken"), "Broken", started, -1)
	s.runImport(ctx, t, "import-first", importJob{State: "completed", Read: 4, Imported: 3, Skipped: 1})
	s.runImport(ctx, t, "import-again", importJob{State: "completed", Read: 4, Skipped: 1, Duplicate: 3})
	found, err := s.watches(ctx, "history", "import-history", person)
	if err != nil || len(found) != 3 || slices.ContainsFunc(found, func(w watch) bool { return w.ImportSource != "playback_reporting" }) {
		t.Fatalf("imported watches are %+v (%v), want three from the plugin", found, err)
	}
	s.importOwnExport(ctx, t)
	if again, err := s.watches(ctx, "history", "import-own-history", person); err != nil || len(again) != len(found) {
		t.Fatalf("after the import of its own export, the watches are %+v (%v), want %+v", again, err, found)
	}
}

// importOwnExport imports every watch of this site into itself. Other checks add
// watches at the same time, so the number of them is open.
func (s *site) importOwnExport(ctx context.Context, t *testing.T) {
	t.Helper()
	fields := map[string]string{"media_server_id": s.serverID, "source": "bloom_export"}
	if err := s.api.Upload(ctx, "import-own-upload", "/imports", fields, s.exportWatches(ctx, t)); err != nil {
		t.Fatal(err)
	}
	s.wait(ctx, t, shortPass, "the own export is read", func(ctx context.Context) error {
		var page struct{ Items []importJob }
		err := s.api.Expect(ctx, http.StatusOK, "import-own", http.MethodGet, "/imports?media_server_id="+s.serverID, nil, &page)
		if err != nil || len(page.Items) == 0 {
			return errors.Join(err, errors.New("no import is listed"))
		}
		if job := page.Items[0]; job.State != "completed" || job.Read < 3 || job.Imported != 0 || job.Duplicate != job.Read {
			return fmt.Errorf("the import is %+v, want at least 3 read and all of them known", job)
		}
		return nil
	})
}

func (s *site) runImport(ctx context.Context, t *testing.T, name string, want importJob) {
	t.Helper()
	var job importJob
	s.do(ctx, t, http.StatusCreated, name, http.MethodPost, "/imports",
		standin.Object{"media_server_id": s.serverID, "source": "playback_reporting"}, &job)
	want.ID = job.ID
	s.wait(ctx, t, shortPass, "the import finishes", func(ctx context.Context) error {
		err := s.api.Expect(ctx, http.StatusOK, name, http.MethodGet, "/imports/"+want.ID, nil, &job)
		if err == nil && job != want {
			err = fmt.Errorf("the import is %+v, want %+v", job, want)
		}
		return err
	})
}

// checkAccessExpirer: a person whose end date passes is disabled, not before and
// at most one pass later. Administrators and a person with a later date keep access.
func checkAccessExpirer(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	leaver, stayer := s.jellyfin.AddUser("Leaver", false), s.jellyfin.AddUser("Stayer", false)
	promoted, administrator := s.jellyfin.AddUser("Promoted", false), s.jellyfin.AddUser("Administrator", true)
	due := time.Now().Add(5 * time.Second).UTC()
	s.setExpiry(ctx, t, http.StatusNoContent, leaver, due)
	s.setExpiry(ctx, t, http.StatusNoContent, promoted, due)
	s.setExpiry(ctx, t, http.StatusNoContent, stayer, due.Add(time.Hour))
	s.setExpiry(ctx, t, http.StatusConflict, administrator, due)
	s.jellyfin.Promote(promoted)
	if time.Now().After(due) {
		t.Fatal("the setup took too long; the promotion must come before the end date")
	}
	want := map[string]string{leaver: "applied", promoted: "skipped", stayer: "scheduled", administrator: ""}
	s.wait(ctx, t, time.Until(due)+minutePass, "the end dates are settled", func(ctx context.Context) error { return s.expiryStates(ctx, want) })

	changes := s.jellyfin.Calls(http.MethodPost, "/Users/"+leaver)
	if !s.jellyfin.Disabled(leaver) || len(changes) != 1 || changes[0].At.Before(due) || changes[0].At.After(due.Add(minutePass)) {
		t.Errorf("changes of the leaver are %+v, want one that disables them within %s after %s", changes, minutePass, due)
	}
	for name, id := range map[string]string{"stayer": stayer, "promoted": promoted, "administrator": administrator} {
		changed := len(s.jellyfin.Calls(http.MethodPost, "/Users/"+id)) + len(s.jellyfin.Calls(http.MethodDelete, "/Users/"+id))
		if changed != 0 || s.jellyfin.Disabled(id) {
			t.Errorf("Bloom sent %d changes for the %s, want none and access", changed, name)
		}
	}
}

func (s *site) setExpiry(ctx context.Context, t *testing.T, status int, userID string, at time.Time) {
	t.Helper()
	s.do(ctx, t, status, "expiry-"+userID, http.MethodPut, s.people()+"/"+userID+"/expiry",
		standin.Object{"expires_at": at, "action": "disable"}, nil)
}

func (s *site) people() string { return "/people/servers/" + s.serverID + "/users" }

func (s *site) expiryStates(ctx context.Context, want map[string]string) error {
	var people struct {
		Items []struct {
			ID     string
			Expiry struct{ State string }
		}
	}
	if err := s.api.Expect(ctx, http.StatusOK, "expiry-people", http.MethodGet, s.people(), nil, &people); err != nil {
		return err
	}
	seen := 0
	for _, person := range people.Items {
		state, ok := want[person.ID]
		if !ok {
			continue
		}
		seen++
		if person.Expiry.State != state {
			return fmt.Errorf("the end date of %s is %q, want %q", person.ID, person.Expiry.State, state)
		}
	}
	if seen != len(want) {
		return fmt.Errorf("found %d of %d people", seen, len(want))
	}
	return nil
}

// checkInviteReconciler: the media server creates a person and then refuses each
// change, so the signup leaves that person behind. Bloom removes them when the
// server works again. A person whose signup worked stays.
func checkInviteReconciler(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	var invite struct{ Code string }
	s.do(ctx, t, http.StatusCreated, "invite", http.MethodPost, "/invites",
		standin.Object{"media_server_id": s.serverID, "label": "Runtime check"}, &invite)
	accept := func(status int, username string) {
		s.doWithPlace(ctx, t, status, "invite-"+username, http.MethodPost, "/invite/"+invite.Code+"/accept",
			standin.Object{"username": username, "password": "plum-orbit-lantern-44-quiet"})
	}
	accept(http.StatusCreated, "Newcomer")
	s.jellyfin.RefuseChanges("Halfway", true)
	accept(http.StatusBadGateway, "Halfway")
	if left, err := s.unfinishedSignups(ctx); err != nil || left != 1 || !s.jellyfin.HasUser("Halfway") {
		t.Fatalf("unfinished signups: %d (%v), want one with its person still on the server", left, err)
	}
	s.jellyfin.RefuseChanges("Halfway", false)
	s.wait(ctx, t, shortPass, "the unfinished signup is cleaned up", func(ctx context.Context) error {
		left, err := s.unfinishedSignups(ctx)
		if err == nil && (left != 0 || s.jellyfin.HasUser("Halfway")) {
			err = errors.New("the person of the unfinished signup is still there")
		}
		return err
	})
	if !s.jellyfin.HasUser("Newcomer") {
		t.Error("the person of the finished signup is gone")
	}
}

func (s *site) unfinishedSignups(ctx context.Context) (int, error) {
	var failures struct{ Items []struct{ Username string } }
	err := s.api.Expect(ctx, http.StatusOK, "invite-unfinished", http.MethodGet, "/invites/provisioning-failures", nil, &failures)
	return len(failures.Items), err
}
