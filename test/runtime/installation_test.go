//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

// object shortens the many request bodies of this file.
type object = standin.Object

// fill makes an installation that people used for a while, through the API and the
// workers. Every table of the older version gets a record, except the ones in
// emptyTables. It leaves Bloom stopped.
func (s *site) fill(ctx context.Context, t *testing.T, state *upgrade) {
	t.Helper()
	s.fillLibraries(ctx, t)
	// A new start begins to follow the media server at once, and not after a minute.
	s.restart(ctx, t, *older)
	s.fillAccounts(ctx, t)
	s.fillHistory(ctx, t)
	s.fillInvites(ctx, t)
	s.fillRequests(ctx, t)
	state.people = s.signInEverybody(ctx, t)
	state.routes = s.probeOlder(ctx, t)
	state.old = s.fillEndDates(ctx, t)
	s.leaveApproved(ctx, t)
	if err := s.bloom.Stop(); err != nil {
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
	s.syncLibraries(ctx, t, map[string][]string{films: {"Old film in the library"}, shows: {"Old show", "Pilot"}})
	s.do(ctx, t, http.StatusOK, "old-exclusions", http.MethodPut, "/media-servers/"+s.serverID+"/exclusions", object{
		"excluded_media_user_ids": []string{s.jellyfin.AddUser("Old hidden person", false)},
		// An excluded library would also skip each item that is not in the catalog yet.
		"excluded_library_ids": []string{},
	}, nil)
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
	s.do(ctx, t, http.StatusOK, "old-former-off", http.MethodPatch, "/accounts/"+former.ID, object{"disabled": true}, nil)

	var me struct{ Account struct{ ID string } }
	if err := s.member.Expect(ctx, http.StatusOK, "old-member", http.MethodGet, "/auth/me", nil, &me); err != nil {
		t.Fatal(err)
	}
	member.ID = me.Account.ID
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

// fillHistory leaves an import, a watch that ended, one that still runs, and the
// trace of a deleted one.
func (s *site) fillHistory(ctx context.Context, t *testing.T) {
	t.Helper()
	person, films := s.jellyfin.AddUser("Old viewer", false), s.jellyfin.AddLibrary("Old watched films", "movies")
	for day, name := range []string{"Old import A", "Old import B"} {
		s.jellyfin.AddHistory(person, s.jellyfin.AddItem(films, "Movie", name), name, time.Now().AddDate(0, 0, day-30), 3600)
	}
	s.runImport(ctx, t, "old-import", importJob{State: "completed", Read: 2, Imported: 2})
	s.jellyfin.ClearHistory() // The worker check counts its own rows.
	s.jellyfin.Play(person, "old-tv", s.jellyfin.AddItem(films, "Movie", "Old ended film"))
	s.waitWatches(ctx, t, "now", person, 1)
	s.jellyfin.Stop("old-tv")
	s.waitWatches(ctx, t, "history", person, 3)
	s.jellyfin.Play(person, "old-tablet", s.jellyfin.AddItem(films, "Movie", "Old running film"))
	s.waitWatches(ctx, t, "now", person, 1)

	var history struct{ Items []struct{ ID string } }
	s.do(ctx, t, http.StatusOK, "old-history", http.MethodGet, "/playback/history", nil, &history)
	s.do(ctx, t, http.StatusOK, "old-deleted-watch", http.MethodPost, "/playback/watches/delete",
		object{"watch_ids": []string{history.Items[len(history.Items)-1].ID}}, nil)
}

func (s *site) waitWatches(ctx context.Context, t *testing.T, list, userID string, want int) {
	t.Helper()
	s.wait(ctx, t, shortPass, "the older version has the watches", func() error {
		found, err := s.watches(ctx, list, "old-watches", userID)
		if err == nil && len(found) != want {
			err = fmt.Errorf("%d watches in %q, want %d", len(found), list, want)
		}
		return err
	})
}

// fillInvites leaves an open invite with limits, a revoked one, a signup that
// worked, and one that stopped halfway. The media server still refuses to change
// that person, so the signup stays unfinished.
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
	s.do(ctx, t, http.StatusCreated, "old-revoked", http.MethodPost, "/invites", object{"media_server_id": s.serverID, "label": "Old revoked"}, &revoked)
	s.do(ctx, t, http.StatusNoContent, "old-revoke", http.MethodDelete, "/invites/"+revoked.Invite.ID, nil, nil)
	accept := "/invite/" + open.Code + "/accept"
	s.do(ctx, t, http.StatusCreated, "old-signup", http.MethodPost, accept, object{"username": "Old newcomer", "password": memberPassword}, nil)
	s.jellyfin.RefuseChanges("Old halfway", true)
	s.do(ctx, t, http.StatusBadGateway, "old-halfway", http.MethodPost, accept, object{"username": "Old halfway", "password": memberPassword}, nil)
}

// fillRequests leaves a request in each status but approved.
func (s *site) fillRequests(ctx context.Context, t *testing.T) {
	t.Helper()
	const waits, declined, cancelled, closed, failed, sent, arrived, season = 3001, 3002, 3003, 3004, 3005, 3006, 3007, 4001
	s.ask(ctx, t, "movie", waits)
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

// fillEndDates leaves end dates and an open password reset.
func (s *site) fillEndDates(ctx context.Context, t *testing.T) oldInstallation {
	t.Helper()
	old := oldInstallation{
		leaver: s.jellyfin.AddUser("Old leaver", false), promoted: s.jellyfin.AddUser("Old promoted", false),
		endsAt: time.Now().Add(20 * time.Second).UTC(),
	}
	later := s.jellyfin.AddUser("Old stayer", false)
	s.setExpiry(ctx, t, http.StatusNoContent, old.leaver, old.endsAt)
	s.setExpiry(ctx, t, http.StatusNoContent, old.promoted, old.endsAt)
	s.setExpiry(ctx, t, http.StatusNoContent, later, old.endsAt.AddDate(1, 0, 0))
	s.jellyfin.Promote(old.promoted)
	s.do(ctx, t, http.StatusCreated, "old-reset", http.MethodPost, s.people()+"/"+later+"/password-reset", nil, nil)
	return old
}

// leaveApproved leaves two approved requests. Radarr has the first one, and the
// answer does not come. So the worker waits, and the second one stays unsent.
func (s *site) leaveApproved(ctx context.Context, t *testing.T) {
	t.Helper()
	const held, unsent = 3008, 3009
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
}
