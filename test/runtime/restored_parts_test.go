//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// restoredPart is one kind of thing that a backup brings back.
type restoredPart struct {
	// removed ends it in the installation from before, after the backup.
	removed func(context.Context, *testing.T, *site)
	// restored uses it in the restored installation, where it must work again. What had
	// ended before the backup must still be ended.
	restored func(context.Context, *testing.T, *site)
}

// restoredParts make their things before the backup. A new kind of thing, such as an
// API key, adds one function here.
var restoredParts = []func(context.Context, *testing.T, *site) restoredPart{
	restoredAccount, restoredSession, restoredInvite, restoredResetCode, restoredCredential, restoredKey, restoredIndexer,
	restoredDownloadClient, restoredDownloads,
}

// answers expects a status for a caller.
func answers(ctx context.Context, t *testing.T, client *harness.Client, want int, what, path string) {
	t.Helper()
	status, body, err := client.Send(ctx, http.MethodGet, path, nil)
	if err != nil || status != want {
		t.Errorf("%s answered %d (%v), want %d: %.200s", what, status, err, want, body)
	}
}

func (s *site) addAccount(ctx context.Context, t *testing.T, name string) (id string) {
	t.Helper()
	var account struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "part-"+name, http.MethodPost, "/accounts",
		object{"username": name, "password": memberPassword, "role_ids": []string{}}, &account)
	return account.ID
}

func restoredAccount(ctx context.Context, t *testing.T, s *site) restoredPart {
	t.Helper()
	removed, disabled := s.addAccount(ctx, t, "removed-later"), s.addAccount(ctx, t, "disabled-before")
	s.do(ctx, t, http.StatusOK, "part-disable", http.MethodPatch, "/accounts/"+disabled, object{"disabled": true}, nil)
	signIn := func(ctx context.Context, t *testing.T, s *site, name string, works bool) {
		t.Helper()
		if _, err := s.bloom.SignIn(ctx, name, memberPassword); (err == nil) != works {
			t.Errorf("%s can sign in: %v, want %t", name, err, works)
		}
	}
	return restoredPart{
		removed: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			s.do(ctx, t, http.StatusNoContent, "part-delete", http.MethodDelete, "/accounts/"+removed, nil, nil)
			signIn(ctx, t, s, "removed-later", false)
		},
		restored: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			signIn(ctx, t, s, "removed-later", true)
			signIn(ctx, t, s, "disabled-before", false)
		},
	}
}

func restoredSession(ctx context.Context, t *testing.T, s *site) restoredPart {
	t.Helper()
	s.addAccount(ctx, t, "has-sessions")
	open, openErr := s.bloom.SignIn(ctx, "has-sessions", memberPassword)
	ended, endedErr := s.bloom.SignIn(ctx, "has-sessions", memberPassword)
	if err := errors.Join(openErr, endedErr); err != nil {
		t.Fatal(err)
	}
	openCookie, endedCookie := open.Cookie(), ended.Cookie()
	signOut := func(ctx context.Context, t *testing.T, client *harness.Client) {
		t.Helper()
		if err := client.Expect(ctx, http.StatusNoContent, "part-logout", http.MethodPost, "/auth/logout", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	signOut(ctx, t, ended)
	return restoredPart{
		removed: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			signOut(ctx, t, s.bloom.Holder("Cookie", openCookie))
			answers(ctx, t, s.bloom.Holder("Cookie", openCookie), http.StatusUnauthorized, "the session that ended later", "/auth/me")
		},
		restored: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			answers(ctx, t, s.bloom.Holder("Cookie", openCookie), http.StatusOK, "the session that ended later", "/auth/me")
			answers(ctx, t, s.bloom.Holder("Cookie", endedCookie), http.StatusUnauthorized, "the session that had ended", "/auth/me")
		},
	}
}

func restoredInvite(ctx context.Context, t *testing.T, s *site) restoredPart {
	t.Helper()
	type invite struct {
		Code   string
		Invite struct{ ID string }
	}
	var open, revoked invite
	for label, made := range map[string]*invite{"Revoked later": &open, "Revoked before": &revoked} {
		s.do(ctx, t, http.StatusCreated, "part-invite", http.MethodPost, "/invites", object{"media_server_id": s.serverID, "label": label}, made)
	}
	revoke := func(ctx context.Context, t *testing.T, s *site, made invite) {
		t.Helper()
		s.do(ctx, t, http.StatusNoContent, "part-revoke", http.MethodDelete, "/invites/"+made.Invite.ID, nil, nil)
	}
	revoke(ctx, t, s, revoked)
	status, _, err := s.bloom.Visitor().Send(ctx, http.MethodGet, "/invite/"+revoked.Code, nil)
	if err != nil || status == http.StatusOK {
		t.Fatalf("a revoked invite answers %d (%v)", status, err)
	}
	return restoredPart{
		removed: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			revoke(ctx, t, s, open)
			answers(ctx, t, s.bloom.Visitor(), status, "the invite that was revoked later", "/invite/"+open.Code)
		},
		restored: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			answers(ctx, t, s.bloom.Visitor(), http.StatusOK, "the invite that was revoked later", "/invite/"+open.Code)
			answers(ctx, t, s.bloom.Visitor(), status, "the invite that had been revoked", "/invite/"+revoked.Code)
		},
	}
}

func restoredResetCode(ctx context.Context, t *testing.T, s *site) restoredPart {
	t.Helper()
	var reset struct {
		Path string `json:"reset_path"`
	}
	person := s.jellyfin.AddUser("Resets a password", false)
	s.do(ctx, t, http.StatusCreated, "part-reset", http.MethodPost, s.people()+"/"+person+"/password-reset", nil, &reset)
	code := "/password-reset/" + path.Base(reset.Path)
	return restoredPart{
		removed: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			status, body, err := s.bloom.Visitor().Send(ctx, http.MethodPost, code, object{"password": "plum-orbit-lantern-45-quiet"})
			if err != nil || status/100 != 2 {
				t.Fatalf("the code for a password answered %d (%v): %s", status, err, body)
			}
			if status, _, err := s.bloom.Visitor().Send(ctx, http.MethodGet, code, nil); err != nil || status == http.StatusOK {
				t.Errorf("the used code still answers %d (%v)", status, err)
			}
		},
		restored: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			answers(ctx, t, s.bloom.Visitor(), http.StatusOK, "the code that was used later", code)
		},
	}
}

// restoredCredential reads the choices of a download manager, which needs its key.
func restoredCredential(ctx context.Context, t *testing.T, s *site) restoredPart {
	t.Helper()
	var spare struct{ Manager struct{ ID string } }
	s.do(ctx, t, http.StatusCreated, "part-manager", http.MethodPost, "/download-managers", object{
		"kind": "radarr", "name": "Removed later", "base_url": s.radarr.URL, "api_key": standin.ManagerKey, "allow_insecure": true,
	}, &spare)
	address := "/download-managers/" + spare.Manager.ID
	return restoredPart{
		removed: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			s.do(ctx, t, http.StatusNoContent, "part-remove-manager", http.MethodDelete, address, nil, nil)
		},
		restored: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			answers(ctx, t, s.api, http.StatusOK, "the download manager that was removed later", address+"/options")
		},
	}
}

// restoredKey uses a key of a script that was revoked later, and one that was revoked before.
func restoredKey(ctx context.Context, t *testing.T, s *site) restoredPart {
	t.Helper()
	type key struct {
		Key    string
		APIKey struct{ ID string } `json:"api_key"`
	}
	var open, revoked key
	for name, made := range map[string]*key{"Revoked later": &open, "Revoked before": &revoked} {
		s.do(ctx, t, http.StatusCreated, "part-key", http.MethodPost, "/me/api-keys", object{"name": name, "lifetime": "never"}, made)
	}
	revoke := func(ctx context.Context, t *testing.T, s *site, made key) {
		t.Helper()
		s.do(ctx, t, http.StatusNoContent, "part-key-revoke", http.MethodDelete, "/me/api-keys/"+made.APIKey.ID, nil, nil)
		answers(ctx, t, s.bloom.Holder("X-Api-Key", made.Key), http.StatusUnauthorized, "a revoked key", "/auth/me")
	}
	answers(ctx, t, s.bloom.Holder("X-Api-Key", open.Key), http.StatusOK, "a new key", "/auth/me")
	revoke(ctx, t, s, revoked)
	return restoredPart{
		removed: func(ctx context.Context, t *testing.T, s *site) { t.Helper(); revoke(ctx, t, s, open) },
		restored: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			answers(ctx, t, s.bloom.Holder("X-Api-Key", open.Key), http.StatusOK, "the key that was revoked later", "/auth/me")
			answers(ctx, t, s.bloom.Holder("X-Api-Key", revoked.Key), http.StatusUnauthorized, "the key that had been revoked", "/auth/me")
		},
	}
}

// restoredDownloadClient: a client comes back with its credential. It needs the module of
// restoredIndexer, which is on by then.
func restoredDownloadClient(ctx context.Context, t *testing.T, s *site) restoredPart {
	t.Helper()
	s.switchModule(ctx, t, "downloaders", true)
	path := clientsPath + "/" + s.addClient(ctx, t, "Removed later").ID
	return restoredPart{
		removed: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			s.do(ctx, t, http.StatusNoContent, "part-client-remove", http.MethodDelete, path, nil, nil)
		},
		restored: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			s.moduleIsOn(ctx, t, "downloaders")
			s.do(ctx, t, http.StatusOK, "part-client-test", http.MethodPost, path+"/test", nil, nil)
		},
	}
}

// restoredDownloads is DL-6: two sends wait in the backup, and both are made after it. Then
// somebody clears one of the two from the client.
func restoredDownloads(ctx context.Context, t *testing.T, s *site) restoredPart {
	t.Helper()
	d := &downloadSite{site: s, clients: map[string]string{}, releases: map[string][]string{}, wanted: map[string]int{}}
	s.do(ctx, t, http.StatusCreated, "part-download-site", http.MethodPost, "/indexers/sites", s.newIndexer("Many", "newznab", "/many-nzb/api", standin.IndexerKey), nil)
	client := s.newClient("Takes the waiting ones", "nzbget", standin.ClientUser, standin.ClientPassword)
	var saved downloadClient
	s.do(ctx, t, http.StatusCreated, "part-download-client", http.MethodPost, clientsPath, client, &saved)
	d.clients["nzbget"] = saved.ID
	d.findReleases(ctx, t, standin.ManyReleases)
	s.downloadClients.Away("nzbget", true)
	there, cleared := d.send(ctx, t, "nzbget", 1), d.send(ctx, t, "nzbget", 0)
	return restoredPart{
		removed: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			d.site = s
			s.downloadClients.Away("nzbget", false)
			d.later(ctx, t)
			d.until(ctx, t, "sent after the backup", there.ID, "following")
			d.until(ctx, t, "sent after the backup", cleared.ID, "following")
			s.downloadClients.Change(func(job *standin.ClientJob) bool {
				return job.Client != "nzbget" || !strings.HasPrefix(job.Name, cleared.Release.Name+" ")
			})
		},
		restored: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			d.site = s
			d.later(ctx, t)
			d.until(ctx, t, "its job is there", there.ID, "following")
			if got := d.until(ctx, t, "its job was cleared", cleared.ID, "uncertain"); got.Reason != "restored" {
				t.Errorf("the reason is %q", got.Reason)
			}
			time.Sleep(5 * time.Second)
			d.assertJobs(t, "after the restore", "nzbget", there.Release.Name, 1)
			d.assertJobs(t, "after the restore", "nzbget", cleared.Release.Name, 0)
		},
	}
}

// restoredIndexer: a site comes back with its key, and the module is on as before.
func restoredIndexer(ctx context.Context, t *testing.T, s *site) restoredPart {
	t.Helper()
	s.switchModule(ctx, t, "indexers", true)
	path := "/indexers/sites/" + s.addIndexer(ctx, t, "Removed later").ID
	return restoredPart{
		removed: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			s.do(ctx, t, http.StatusNoContent, "part-indexer-remove", http.MethodDelete, path, nil, nil)
		},
		restored: func(ctx context.Context, t *testing.T, s *site) {
			t.Helper()
			s.moduleIsOn(ctx, t, "indexers")
			s.do(ctx, t, http.StatusOK, "part-indexer-test", http.MethodPost, path+"/test", nil, nil)
		},
	}
}

// pendingWork is what waited in the backup and was done after it (OP-16).
type pendingWork struct {
	leaver, namesake string
	movies, shows    map[int]standin.Sent
	people           int
}

// heldByRadarr is the movie that Radarr has and whose answer never came.
const heldByRadarr = 3008

// finishAtSource lets the installation from before do its work, and stops it. Then
// people change some of it at the other services.
func (r *restoreRun) finishAtSource(ctx context.Context, t *testing.T) pendingWork {
	t.Helper()
	s := r.source
	s.jellyfin.RefuseChanges("Old halfway", false)
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	var err error
	if s.api, err = s.bloom.SignIn(ctx, "admin", harness.OwnerPassword); err != nil {
		t.Fatal(err)
	}
	for _, part := range r.parts {
		part.removed(ctx, t, s)
	}
	s.wait(ctx, t, minutePass, "the installation from before does its work", func(ctx context.Context) error { return s.workDone(ctx, r.old.leaver, 1) })
	if s.jellyfin.HasUser("Old halfway") {
		t.Error("the person of the unfinished signup is still there")
	}
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	// Radarr keeps one movie and loses the other. The leaver may come in again. Somebody
	// else takes the name of the unfinished signup.
	s.radarr.Forget(approvedUnsent)
	s.jellyfin.Enable(r.old.leaver)
	return pendingWork{
		leaver: r.old.leaver, namesake: s.jellyfin.AddUser("Old halfway", false),
		movies: s.radarr.Sent(), shows: s.sonarr.Sent(), people: len(s.jellyfin.Calls(http.MethodPost, "/Users/New")),
	}
}

// workDone waits for the two approved movies, the end date, the signup, and the message.
func (s *site) workDone(ctx context.Context, leaver string, additions int) error {
	if got := s.radarr.Sent()[approvedUnsent].Added; got != additions {
		return fmt.Errorf("the movie that was not sent was added %d times, want %d", got, additions)
	}
	if !s.jellyfin.Disabled(leaver) {
		return errors.New("the end date was not applied")
	}
	snapshot, err := records.Read(ctx, s.database.Driver, s.database.DSN)
	if err != nil {
		return err
	}
	if waiting := unsentMessages(snapshot); waiting > 0 {
		return fmt.Errorf("%d messages wait", waiting)
	}
	for _, number := range []int{approvedUnsent, heldByRadarr} {
		if row := find(snapshot["requests"], "provider_id", strconv.Itoa(number)); text(row["status"]) != "processing" {
			return fmt.Errorf("the request for %d is %s", number, row["status"])
		}
	}
	if left, err := s.unfinishedSignups(ctx); err != nil || left > 0 {
		return fmt.Errorf("%d signups are not finished (%w)", left, err)
	}
	return nil
}

func (p pendingWork) check(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.wait(ctx, t, minutePass, "the restored installation does its work", func(ctx context.Context) error { return s.workDone(ctx, p.leaver, 2) })
	time.Sleep(5 * time.Second) // Several passes of each worker of two processes.
	want := maps.Clone(p.movies)
	again := want[approvedUnsent]
	again.Added++ // The missing title, once.
	want[approvedUnsent] = again
	for name, counts := range map[string][2]map[int]standin.Sent{"Radarr": {s.radarr.Sent(), want}, "Sonarr": {s.sonarr.Sent(), p.shows}} {
		for number, got := range counts[0] {
			if got.Added != counts[1][number].Added || got.Wrong != counts[1][number].Wrong {
				t.Errorf("%s has the title %d as %+v, want the additions of %+v", name, number, got, counts[1][number])
			}
		}
	}
	if made := len(s.jellyfin.Calls(http.MethodPost, "/Users/New")); made != p.people {
		t.Errorf("the restored installation made %d people", made-p.people)
	}
	if s.jellyfin.UserID("Old halfway") != p.namesake {
		t.Error("the restored installation removed the person who took the name of the unfinished signup")
	}
}
