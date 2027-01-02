//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// oldInstallation has what the checks after an upgrade need to find again.
type oldInstallation struct {
	// endsAt is the end date of leaver. The older version stored it and has
	// stopped before it comes. promoted has the same one, and became an
	// administrator of the media server later.
	endsAt           time.Time
	leaver, promoted string
}

// approvedUnsent is the movie that the older version approved and did not send.
const approvedUnsent = 3009

// object shortens the many request bodies of this file.
type object = standin.Object

// fill makes an installation that people used for a while, through the API and the
// workers. Every table of the older version gets a record, except the ones in
// emptyTables. Two people lose their access when endsIn has passed: that must be
// after the comparison of the records. It leaves Bloom stopped.
func (s *site) fill(ctx context.Context, t *testing.T, state *upgrade, endsIn time.Duration) {
	t.Helper()
	s.fillLibraries(ctx, t)
	// A new start begins to follow the media server at once, and not after a minute.
	s.restart(ctx, t, s.binary)
	s.fillAccounts(ctx, t)
	s.fillHistory(ctx, t)
	s.fillInvites(ctx, t)
	s.crash(ctx, t)
	s.fillUpload(ctx, t)
	s.fillRequests(ctx, t)
	s.fillReports(ctx, t)
	if olderHas(t, "/me/api-keys") {
		s.do(ctx, t, http.StatusCreated, "old-key", http.MethodPost, "/me/api-keys", object{"name": "Old key"}, nil)
	}
	if olderHas(t, "/modules/{name}") {
		s.switchModule(ctx, t, "indexers", true)
	}
	if olderHas(t, helperPath) {
		s.helperSaved(ctx, t, s.helper.URL)
	}
	if olderHas(t, "/indexers/sites") {
		s.addIndexer(ctx, t, "Old site")
		if olderHas(t, "/indexers/searches/{id}") {
			s.leaveSearch(ctx, t)
		}
	}
	if olderHas(t, clientsPath) {
		s.switchModule(ctx, t, "downloaders", true)
		client := s.addClient(ctx, t, "Old client")
		if olderHas(t, "/downloaders/downloads") {
			s.leaveFinished(ctx, t, client.ID)
			if olderHas(t, blockedPath) {
				s.leaveBlocked(ctx, t)
			}
		}
	}
	if olderHas(t, storedFormPath) {
		s.uploadTrackers(ctx, t)
		s.addTracker(ctx, t, "Old tracker")
		s.fillSession(ctx, t)
		s.fillRefusedLogin(ctx, t)
		if s.keepsPasses(ctx, t) {
			s.leaveHelpedSite(ctx, t, oldHelpedSite)
		}
	}
	if olderHas(t, uploadPath) {
		s.uploadDefinitions(ctx, t) // It replaces the set of the trackers, and their sites keep a copy.
	}
	s.fillAlerts(ctx, t)
	state.people = s.signInEverybody(ctx, t)
	if s.binary == *older { // The list of routes is the one of that version.
		state.routes = s.probeOlder(ctx, t)
		state.everybody = s.identities(ctx, t)
	}
	if olderHas(t, clientsPath) {
		s.clientChecked(ctx, t)
	}
	if olderHas(t, helperPath) {
		s.waitForHelper(ctx, t, "the older version has checked it", "ok")
		s.fillPass(ctx, t)
	}
	if state.withPages {
		state.pages = s.olderPages(ctx, t)
		// Twice each, because nothing tells whether the first one was complete.
		s.loadAll(ctx, t, state.pages, func(_, try int) bool { return try == 2 })
	}
	s.leaveHalfway(ctx, t)
	state.old = s.fillEndDates(ctx, t, endsIn)
	s.leaveApproved(ctx, t)
	if err := errors.Join(s.bloom.Stop(), s.webhook.Resume()); err != nil {
		t.Fatal(err)
	}
}

func (s *site) restart(ctx context.Context, t *testing.T, binary string) {
	t.Helper()
	if err := errors.Join(s.bloom.Stop(), s.bloom.Start(ctx, binary)); err != nil {
		t.Fatal(err)
	}
}

func (s *site) fillLibraries(ctx context.Context, t *testing.T) {
	t.Helper()
	films, shows := s.jellyfin.AddLibrary("Old films", "movies"), s.jellyfin.AddLibrary("Old shows", "tvshows")
	s.jellyfin.AddItem(films, "Movie", "Old film in the library", object{"Genres": []string{"Drama"}, "ProductionYear": 1999})
	show := s.jellyfin.AddItem(shows, "Series", "Old show")
	s.jellyfin.AddItem(shows, "Episode", "Pilot", object{"SeriesId": show, "SeriesName": "Old show", "ParentIndexNumber": 1, "IndexNumber": 1})
	reported := s.jellyfin.AddLibrary("Old reported films", "movies")
	s.jellyfin.AddMovie(reported, "Title 3200", reportedTitle)
	s.syncLibraries(ctx, t, map[string][]string{films: {"Old film in the library"}, shows: {"Old show", "Pilot"}, reported: {"Title 3200"}})
	// The items come before the end of the sync. Versions up to cb5da27 can answer 500 to
	// the exclusions until then, because PostgreSQL finds a deadlock.
	// Versions before 57ac91a can also end it as failed on SQLite, with all items stored.
	s.waitSyncEnd(ctx, t)
	s.do(ctx, t, http.StatusOK, "old-exclusions", http.MethodPut, "/media-servers/"+s.serverID+"/exclusions", object{
		"excluded_media_user_ids": []string{s.jellyfin.AddUser("Old hidden person", false)},
		// An excluded library would also skip each item that is not in the catalog yet.
		"excluded_library_ids": []string{},
	}, nil)
}

func (s *site) waitSyncEnd(ctx context.Context, t *testing.T) {
	t.Helper()
	s.wait(ctx, t, shortPass, "the sync ends", func(ctx context.Context) error {
		if state := s.syncState(ctx, t); state != "completed" && state != "failed" {
			return fmt.Errorf("the sync is %s", state)
		}
		return nil
	})
}

func (s *site) fillAccounts(ctx context.Context, t *testing.T) {
	t.Helper()
	var role, member, former struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "old-role", http.MethodPost, "/roles", object{
		"name": "helper", "description": "Invites people", "permissions": []string{"users.invite", "stats.read.all", "requests.create"},
	}, &role)
	quota := object{"movie_limit": 50, "movie_period_days": 7, "season_limit": 50, "season_period_days": 30}
	s.do(ctx, t, http.StatusOK, "old-role-quota", http.MethodPut, "/roles/"+role.ID+"/request-quota", quota, nil)
	s.do(ctx, t, http.StatusCreated, "old-helper", http.MethodPost, "/accounts",
		object{"username": "helper", "password": memberPassword, "role_ids": []string{role.ID}}, nil)
	s.do(ctx, t, http.StatusCreated, "old-former", http.MethodPost, "/accounts",
		object{"username": "former", "password": memberPassword, "role_ids": []string{}}, &former)
	// A link that an administrator took back stays in mind as a block.
	link := "/accounts/" + former.ID + "/media-users/" + s.serverID
	s.do(ctx, t, http.StatusOK, "old-former-link", http.MethodPut, link, object{"media_user_id": s.jellyfin.AddUser("Old unlinked person", false)}, nil)
	s.do(ctx, t, http.StatusNoContent, "old-former-unlink", http.MethodDelete, link, nil, nil)
	s.do(ctx, t, http.StatusOK, "old-former-off", http.MethodPatch, "/accounts/"+former.ID, object{"disabled": true}, nil)

	var me struct{ Account struct{ ID string } }
	if err := s.member.Expect(ctx, http.StatusOK, "old-member", http.MethodGet, "/auth/me", nil, &me); err != nil {
		t.Fatal(err)
	}
	member.ID = me.Account.ID
	s.memberID = member.ID
	s.do(ctx, t, http.StatusOK, "old-member-quota", http.MethodPut, "/accounts/"+member.ID+"/request-quota", quota, nil)
	s.do(ctx, t, http.StatusOK, "old-member-link", http.MethodPut, "/accounts/"+member.ID+"/media-users/"+s.serverID,
		object{"media_user_id": s.jellyfin.AddUser("Old linked person", false)}, nil)
	events := []string{"created", "approved", "declined", "dispatched", "available", "failed", "playback.session_started"}
	preferences := make([]object, 0, len(events))
	for _, event := range events {
		preferences = append(preferences, object{"event_type": event, "enabled": event != "failed"})
	}
	err := errors.Join(
		s.member.Expect(ctx, http.StatusOK, "old-preferences", http.MethodPut, "/me/notification-preferences", preferences, nil),
		s.member.Expect(ctx, http.StatusNoContent, "old-subscription", http.MethodPost, "/titles/tmdb/3100/subscription", nil, nil))
	if err != nil {
		t.Fatal(err)
	}
}

// fillHistory leaves a watch that ended, an import, a watch that still runs, and
// the trace of a deleted one. It exports them for a later upload, which must add
// none of them a second time, and not bring back the deleted one.
func (s *site) fillHistory(ctx context.Context, t *testing.T) {
	t.Helper()
	person, films := s.jellyfin.AddUser("Old viewer", false), s.jellyfin.AddLibrary("Old watched films", "movies")
	s.jellyfin.Play(person, "old-tv", s.jellyfin.AddItem(films, "Movie", "Old ended film"))
	s.waitWatches(ctx, t, "now", person)
	s.jellyfin.Stop("old-tv")
	s.waitWatches(ctx, t, "history", person)
	for day, name := range []string{"Old import A", "Old import B"} {
		s.jellyfin.AddHistory(person, s.jellyfin.AddItem(films, "Movie", name), name, time.Now().AddDate(0, 0, day-30), 3600)
	}
	s.runImport(ctx, t, "old-import", importJob{State: "completed", Read: 2, Imported: 2})
	s.export = s.exportWatches(ctx, t)
	s.jellyfin.ClearHistory() // The worker check counts its own rows.
	s.jellyfin.Play(person, "old-tablet", s.jellyfin.AddItem(films, "Movie", "Old running film"))
	s.waitWatches(ctx, t, "now", person)

	var history struct{ Items []struct{ ID string } }
	s.do(ctx, t, http.StatusOK, "old-history", http.MethodGet, "/playback/history", nil, &history)
	s.do(ctx, t, http.StatusOK, "old-deleted-watch", http.MethodPost, "/playback/watches/delete",
		object{"watch_ids": []string{history.Items[len(history.Items)-1].ID}}, nil)
}

func (s *site) waitWatches(ctx context.Context, t *testing.T, list, userID string) {
	t.Helper()
	s.wait(ctx, t, shortPass, "the older version has the watches", func(ctx context.Context) error {
		found, err := s.watches(ctx, list, "old-watches", userID)
		if err == nil && len(found) != 1 {
			err = fmt.Errorf("%d watches in %q, want one", len(found), list)
		}
		return err
	})
}

// fillInvites leaves an open invite with limits, a revoked one, a signup that
// worked, and a password reset.
func (s *site) fillInvites(ctx context.Context, t *testing.T) {
	t.Helper()
	var open, revoked struct {
		Code   string
		Invite struct{ ID string }
	}
	s.do(ctx, t, http.StatusCreated, "old-invite", http.MethodPost, "/invites", object{
		"media_server_id": s.serverID, "label": "Old invite", "max_uses": 5, "allow_downloads": false, "account_duration_days": 90,
		"library_ids": []string{s.jellyfin.AddLibrary("Old invited library", "movies")},
	}, &open)
	s.inviteCode = open.Code
	s.do(ctx, t, http.StatusCreated, "old-revoked", http.MethodPost, "/invites", object{"media_server_id": s.serverID, "label": "Old revoked"}, &revoked)
	s.do(ctx, t, http.StatusNoContent, "old-revoke", http.MethodDelete, "/invites/"+revoked.Invite.ID, nil, nil)
	accept := "/invite/" + open.Code + "/accept"
	s.do(ctx, t, http.StatusCreated, "old-signup", http.MethodPost, accept, object{"username": "Old newcomer", "password": memberPassword}, nil)
	var reset struct {
		Path string `json:"reset_path"`
	}
	forgetful := s.jellyfin.AddUser("Old forgetful person", false)
	s.do(ctx, t, http.StatusCreated, "old-reset", http.MethodPost, s.people()+"/"+forgetful+"/password-reset", nil, &reset)
	s.resetPath = reset.Path
}

// leaveHalfway leaves a signup that stopped halfway. The media server still refuses
// to change that person. It comes late, because Bloom tries less and less often,
// and it has its own invite, because nobody can use that one until it is settled.
func (s *site) leaveHalfway(ctx context.Context, t *testing.T) {
	t.Helper()
	var invite struct{ Code string }
	s.do(ctx, t, http.StatusCreated, "old-second-invite", http.MethodPost, "/invites",
		object{"media_server_id": s.serverID, "label": "Old second invite"}, &invite)
	s.jellyfin.RefuseChanges("Old halfway", true)
	s.do(ctx, t, http.StatusBadGateway, "old-halfway", http.MethodPost, "/invite/"+invite.Code+"/accept",
		object{"username": "Old halfway", "password": memberPassword}, nil)
}

// crash kills Bloom while it changes a person, so the lock of that person stays.
// The next start reads no uploads for an hour.
func (s *site) crash(ctx context.Context, t *testing.T) {
	t.Helper()
	person := s.jellyfin.AddUser("Old locked person", false)
	asked := s.jellyfin.HoldChange(person)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		// The answer never comes: Bloom ends first.
		_, _, err := s.api.Send(ctx, http.MethodPatch, s.people()+"/"+person, object{"allow_downloads": false})
		if err == nil {
			t.Error("Bloom answered a change that the media server held")
		}
	}()
	select {
	case <-asked:
	case <-time.After(shortPass):
		t.Error("the older version did not ask the media server for the change")
	}
	if err := errors.Join(s.bloom.Kill(), s.bloom.Start(ctx, s.binary, "BLOOM_IMPORT_WORKER_INTERVAL=1h")); err != nil {
		t.Fatal(err)
	}
	<-ended
}

func (s *site) exportWatches(ctx context.Context, t *testing.T) []byte {
	t.Helper()
	status, export, err := s.api.Send(ctx, http.MethodGet, "/exports/watches?media_server_id="+s.serverID, nil)
	if err != nil || status != http.StatusOK {
		t.Fatalf("the export answered %d (%v)", status, err)
	}
	return export
}

// fillUpload leaves an export that was uploaded and not read yet.
func (s *site) fillUpload(ctx context.Context, t *testing.T) {
	t.Helper()
	err := s.api.Upload(ctx, "old-upload", "/imports", map[string]string{"media_server_id": s.serverID, "source": "bloom_export"}, s.export)
	if err != nil {
		t.Fatal(err)
	}
}

// fillRequests leaves a request in each status but approved. A version with a calendar
// also has the release date of the first one.
func (s *site) fillRequests(ctx context.Context, t *testing.T) {
	t.Helper()
	const waits, declined, cancelled, closed, failed, sent, arrived, season = 3001, 3002, 3003, 3004, 3005, 3006, 3007, 4001
	s.tmdb.Release(waits, map[int]string{digital: inDays(20)})
	s.ask(ctx, t, "movie", waits)
	if olderHas(t, "/calendar") {
		s.wait(ctx, t, minutePass, "the release date is stored", func(ctx context.Context) error {
			if len(s.snapshot(ctx, t)["calendar_dates"].Rows) == 0 {
				return errors.New("no date yet")
			}
			return nil
		})
	}
	s.do(ctx, t, http.StatusOK, "old-declined", http.MethodPost, "/requests/"+s.ask(ctx, t, "movie", declined)+"/decline", object{"reason": "Not now"}, nil)
	if err := s.member.Expect(ctx, http.StatusOK, "old-cancelled", http.MethodPost, "/requests/"+s.ask(ctx, t, "movie", cancelled)+"/cancel", nil, nil); err != nil {
		t.Fatal(err)
	}
	s.radarr.Refuse(failed)
	s.jellyfin.AddMovie(s.jellyfin.AddLibrary("Old arrivals", "movies"), "Title 3007", arrived)
	for number, status := range map[int]string{closed: "processing", failed: "failed", sent: "processing", arrived: "available"} {
		id := s.ask(ctx, t, "movie", number)
		s.approve(ctx, t, id)
		s.waitStatus(ctx, t, id, status)
		if number == closed {
			s.do(ctx, t, http.StatusOK, "old-closed", http.MethodPost, "/requests/"+id+"/close", object{"reason": "No copy"}, nil)
		}
	}
	id := s.ask(ctx, t, "series", season, 1, 2)
	s.approve(ctx, t, id)
	s.waitStatus(ctx, t, id, "processing")
}

// reportedTitle is a movie in the library that somebody reports.
const reportedTitle = 3200

// fillReports leaves a followed movie, a confirmed address, one that waits for its link, an open problem
// report, and a resolved one with a comment and a message about it. Versions before them have nothing here.
func (s *site) fillReports(ctx context.Context, t *testing.T) {
	t.Helper()
	if !olderHas(t, "/problem-reports") || !olderHas(t, "/me/contact/email") {
		return
	}
	s.addMailChannel(ctx, t, s.mail)
	s.enterAddress(ctx, t, s.mail, s.member, "old-member@example.test", true)
	s.emailCode = s.enterAddress(ctx, t, s.mail, s.member, "old-new@example.test", false)
	var report struct{ ID string }
	if err := errors.Join(
		s.member.Expect(ctx, http.StatusNoContent, "old-follow", http.MethodPost, "/titles/tmdb/3201/subscription", nil, nil),
		s.member.Expect(ctx, http.StatusNoContent, "old-followed", http.MethodPut, "/me/followed-titles/tmdb/3201", object{"kinds": []string{"movie"}}, nil),
		s.member.Expect(ctx, http.StatusCreated, "old-open-report", http.MethodPost, "/problem-reports",
			object{"kind": "movie", "provider_id": strconv.Itoa(reportedTitle), "problem": "audio", "text": "No sound"}, nil),
		s.member.Expect(ctx, http.StatusCreated, "old-report", http.MethodPost, "/problem-reports",
			object{"kind": "movie", "provider_id": strconv.Itoa(reportedTitle), "problem": "video", "text": "Green picture"}, &report),
		s.member.Expect(ctx, http.StatusCreated, "old-comment", http.MethodPost, "/problem-reports/"+report.ID+"/comments", object{"text": "Still green"}, nil),
		s.api.Expect(ctx, http.StatusOK, "old-resolved", http.MethodPost, "/problem-reports/"+report.ID+"/resolve", nil, nil),
	); err != nil {
		t.Fatal(err)
	}
	s.wait(ctx, t, shortPass, "the reporter gets a mail", func(context.Context) error {
		if sent := len(s.mail.Messages()); sent < 3 {
			return fmt.Errorf("%d mails", sent)
		}
		return nil
	})
}

// fillEndDates leaves end dates.
func (s *site) fillEndDates(ctx context.Context, t *testing.T, endsIn time.Duration) oldInstallation {
	t.Helper()
	old := oldInstallation{
		leaver: s.jellyfin.AddUser("Old leaver", false), promoted: s.jellyfin.AddUser("Old promoted", false),
		endsAt: time.Now().Add(endsIn).UTC(),
	}
	later := s.jellyfin.AddUser("Old stayer", false)
	s.setExpiry(ctx, t, http.StatusNoContent, old.leaver, old.endsAt)
	s.setExpiry(ctx, t, http.StatusNoContent, old.promoted, old.endsAt)
	s.setExpiry(ctx, t, http.StatusNoContent, later, old.endsAt.AddDate(1, 0, 0))
	s.jellyfin.Promote(old.promoted)
	return old
}

// leaveApproved leaves two approved requests. Radarr has the first one, and the
// answer does not come. So the worker waits, and the second one stays unsent. The
// message channel does not answer either, so the messages about them wait.
func (s *site) leaveApproved(ctx context.Context, t *testing.T) {
	t.Helper()
	const held, unsent = 3008, approvedUnsent
	if err := s.webhook.TakeDown(); err != nil {
		t.Fatal(err)
	}
	accepted := s.radarr.Hold(held)
	first, second := s.ask(ctx, t, "movie", held), s.ask(ctx, t, "movie", unsent)
	s.approve(ctx, t, first)
	select {
	case <-accepted:
	case <-time.After(shortPass):
		t.Fatal("the older version did not send the approved request")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	s.approve(ctx, t, second)
	s.wait(ctx, t, shortPass, "a message waits for its channel", func(ctx context.Context) error {
		if unsentMessages(s.snapshot(ctx, t)) == 0 {
			return errors.New("no message waits")
		}
		return nil
	})
}
