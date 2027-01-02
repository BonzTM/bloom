//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

const trackerPath = "/tracker"

// storedFormPath is the route of a version that has sites with a definition.
const storedFormPath = "/indexers/sites/{id}/form"

type definedSite struct {
	indexerSite

	Definition struct {
		ID, Version    string
		Settings       map[string]string
		StoredSettings []string `json:"stored_settings"`
		Update         *struct{ State, Reason, Host, Address string }
	}
}

const publicTrackerPath = "/open-tracker"

// newTracker is what an operator sends after they read the form of the definition.
func (s *site) newTracker(ctx context.Context, t *testing.T, name string, settings object) object {
	t.Helper()
	body := s.newDefinedSite(ctx, t, standin.TrackerID, name, trackerPath)
	body["settings"] = settings
	return body
}

func (s *site) newDefinedSite(ctx context.Context, t *testing.T, id, name, path string) object {
	t.Helper()
	var form struct {
		DefinitionChecksum string `json:"definition_checksum"`
	}
	s.do(ctx, t, http.StatusOK, "tracker-form-"+name, http.MethodGet, "/indexers/definitions/sites/"+id, nil, &form)
	return object{"name": name, "definition_id": id, "definition_checksum": form.DefinitionChecksum, "address": s.indexer.URL + path}
}

// uploadTrackers puts the definitions of both trackers in use. The module must be on.
func (s *site) uploadTrackers(ctx context.Context, t *testing.T) {
	t.Helper()
	archive, err := standin.PackTrackers()
	s.uploadSet(ctx, t, archive, err)
}

func (s *site) uploadSet(ctx context.Context, t *testing.T, archive []byte, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if status, body, err := s.api.SendText(ctx, http.MethodPut, uploadPath, "application/zip", string(archive)); err != nil || status != http.StatusOK {
		t.Fatalf("the upload gets %d %s, %v", status, body, err)
	}
}

// addTracker saves a site with a key. The definitions must be there.
func (s *site) addTracker(ctx context.Context, t *testing.T, name string) definedSite {
	t.Helper()
	var saved definedSite
	s.do(ctx, t, http.StatusCreated, "tracker-"+name, http.MethodPost, "/indexers/sites", s.newTracker(ctx, t, name, object{"apikey": standin.IndexerKey, "sort": "big"}), &saved)
	return saved
}

// trackerCalls are the paths and queries that the tracker got.
func (s *site) trackerCalls(since time.Time) []string {
	var calls []string
	for _, call := range s.indexer.Calls("", trackerPath) {
		if call.At.After(since) {
			calls = append(calls, strings.TrimPrefix(call.Path, trackerPath)+"?"+call.Query)
		}
	}
	return calls
}

// checkDefinitionSite: SD-3 as an operator does it, from the list to a site that works.
func checkDefinitionSite(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	site := s.addTracker(ctx, t, "Tracker")
	used := site.Definition
	if used.ID != standin.TrackerID || used.Version != standin.SetVersion || !maps.Equal(used.Settings, map[string]string{"sort": "big"}) ||
		!slices.Equal(used.StoredSettings, []string{"apikey"}) || !slices.Equal(site.MediaKinds, []string{"movies", "series"}) {
		t.Errorf("the site is %+v", site)
	}
	if calls := s.trackerCalls(time.Time{}); !slices.Equal(calls, []string{"/api/me?", "/api/torrents?sort=big"}) {
		t.Errorf("the tracker got %q", calls)
	}
	var form struct {
		Addresses []string
		Settings  []struct {
			Name   string
			Secret bool
		}
	}
	s.do(ctx, t, http.StatusOK, "tracker-form", http.MethodGet, "/indexers/definitions/sites/"+standin.TrackerID, nil, &form)
	if len(form.Settings) != 2 || !form.Settings[0].Secret || form.Settings[1].Secret || len(form.Addresses) != 1 {
		t.Errorf("the form is %+v", form)
	}
	before := len(s.snapshot(ctx, t)["indexer_sites"].Rows)
	local, behind, unseen := s.newTracker(ctx, t, "Wrong", nil), s.newTracker(ctx, t, "Wrong", nil), s.newTracker(ctx, t, "Wrong", nil)
	local["address"] = "http://127.0.0.1/"
	// The form was of the definition before this one.
	behind["definition_checksum"] = strings.Repeat("0", 64)
	delete(unseen, "definition_checksum")
	for name, test := range map[string]struct {
		body object
		want refusal
	}{
		"a wrong key":      {s.newTracker(ctx, t, "Wrong", object{"apikey": "a-key-of-somebody-else"}), refusal{"indexer_check_failed", "unauthorized", ""}},
		"another setting":  {s.newTracker(ctx, t, "Wrong", object{"cookie": "x"}), refusal{Code: "validation_failed"}},
		"an unknown site":  {object{"name": "Wrong", "definition_id": "nowhere", "definition_checksum": "x", "address": s.indexer.URL}, refusal{Code: "validation_failed"}},
		"this computer":    {local, refusal{Code: "validation_failed"}},
		"another form":     {behind, refusal{Code: "indexer_definition_changed"}},
		"no form":          {unseen, refusal{Code: "validation_failed"}},
		"one that is used": {s.newTracker(ctx, t, "Tracker", object{"apikey": standin.IndexerKey}), refusal{Code: "already_exists"}},
	} {
		if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites", test.body); status < 400 || refused != test.want {
			t.Errorf("%s gets %d %+v, want %+v", name, status, refused, test.want)
		}
	}
	if after := len(s.snapshot(ctx, t)["indexer_sites"].Rows); after != before {
		t.Errorf("%d sites are stored, before %d", after, before)
	}
	var own struct {
		DefinitionChecksum string `json:"definition_checksum"`
	}
	s.do(ctx, t, http.StatusOK, "tracker-own-form", http.MethodGet, "/indexers/sites/"+site.ID+"/form", nil, &own)
	changed := object{"name": "Tracker", "address": site.Address, "settings": object{"sort": "new"}, "revision": site.Revision}
	if status, refused := s.answer(ctx, t, s.api, http.MethodPut, "/indexers/sites/"+site.ID, changed); status != http.StatusUnprocessableEntity {
		t.Errorf("settings without their form get %d %+v", status, refused)
	}
	changed["definition_checksum"] = own.DefinitionChecksum
	s.do(ctx, t, http.StatusOK, "tracker-change", http.MethodPut, "/indexers/sites/"+site.ID, changed, &site)
	s.do(ctx, t, http.StatusOK, "tracker-test", http.MethodPost, "/indexers/sites/"+site.ID+"/test", nil, nil)
	s.searchTracker(ctx, t)
	s.trackerAfterStart(ctx, t, site.ID)
}

// searchTracker: the search of a person asks such a site like every other one.
func (s *site) searchTracker(ctx context.Context, t *testing.T) {
	t.Helper()
	began := time.Now()
	var search releaseSearch
	s.do(ctx, t, http.StatusAccepted, "tracker-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "a film & more"}, &search)
	s.wait(ctx, t, shortPass, "the search is finished", func(ctx context.Context) error {
		err := s.api.Expect(ctx, http.StatusOK, "tracker-search-state", http.MethodGet, "/indexers/searches/"+search.ID, nil, &search)
		if err == nil && !search.Finished {
			err = errors.New("not yet")
		}
		return err
	})
	index := slices.IndexFunc(search.Sites, func(one struct {
		Name, State, From, Reason string
		Found                     int
		Until                     time.Time
	},
	) bool {
		return one.Name == "Tracker"
	})
	if index < 0 || search.Sites[index].Found != 1 || search.Sites[index].Reason != "" {
		t.Errorf("the search says %+v", search)
	}
	if calls := s.trackerCalls(began); !slices.Equal(calls, []string{"/api/torrents?name=a+film+%26+more&sort=new"}) {
		t.Errorf("the tracker got %q", calls)
	}
	var found struct {
		Items []struct {
			Title    string
			SiteName string `json:"site_name"`
			Protocol string
			Size     int64
		}
	}
	s.do(ctx, t, http.StatusOK, "tracker-results", http.MethodGet, "/indexers/searches/"+search.ID+"/results", nil, &found)
	count := 0
	for _, one := range found.Items {
		if one.SiteName == "Tracker" && one.Title == "Release" && one.Protocol == "torznab" && one.Size == 1000 {
			count++
		}
	}
	if count != 1 {
		t.Errorf("the results are %+v", found.Items)
	}
}

// trackerAfterStart: after a quiet time, Bloom asks with the light request of the definition.
func (s *site) trackerAfterStart(ctx context.Context, t *testing.T, id string) {
	t.Helper()
	began := s.restartLater(ctx, t, "UPDATE indexer_site_definitions SET called_at = '2020-01-01T00:00:00.000000Z', free_at = '2020-01-01T00:00:00.000000Z'")
	s.wait(ctx, t, shortPass, "the tracker gets a light call", func(context.Context) error {
		if calls := s.trackerCalls(began); !slices.Equal(calls, []string{"/api/me?"}) {
			return fmt.Errorf("it got %q", calls)
		}
		return nil
	})
	// A later version cannot read the copy. Only this site fails, and it gets no call.
	began = s.restartLater(ctx, t, "UPDATE indexer_site_definitions SET content = CAST('newpart: 1' AS "+map[string]string{"sqlite": "BLOB", "postgres": "BYTEA"}[s.database.Driver]+
		"), called_at = '2020-01-01T00:00:00.000000Z', free_at = '2020-01-01T00:00:00.000000Z'")
	s.wait(ctx, t, shortPass, "the site says that Bloom cannot read its definition", func(ctx context.Context) error {
		if failure := s.indexerNamed(ctx, t, "Tracker").Failure; failure == nil || failure.Reason != "unreadable_definition" {
			return fmt.Errorf("the failure is %+v", failure)
		}
		return nil
	})
	if calls := s.trackerCalls(began); len(calls) != 0 {
		t.Errorf("the tracker got %q", calls)
	}
	if other := s.indexerNamed(ctx, t, "Empty"); other.Failure != nil || !other.Enabled {
		t.Errorf("the site next to it is %+v", other)
	}
	s.do(ctx, t, http.StatusNoContent, "tracker-removed", http.MethodDelete, "/indexers/sites/"+id, nil, nil)
}

// leaveTrackers saves a site with a key and a public one before the step back.
func (s *site) leaveTrackers(ctx context.Context, t *testing.T) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	s.addTracker(ctx, t, "Left tracker")
	var public definedSite
	s.do(ctx, t, http.StatusCreated, "tracker-public", http.MethodPost, "/indexers/sites",
		s.newDefinedSite(ctx, t, standin.PublicTrackerID, "Left public tracker", publicTrackerPath), &public)
	if public.HasAPIKey || len(public.Definition.StoredSettings) != 0 {
		t.Errorf("a site without a secret is %+v", public)
	}
}

// leftTrackers are the definitions of these sites by their names.
var leftTrackers = map[string]string{"Left tracker": standin.TrackerID, "Left public tracker": standin.PublicTrackerID}

// trackersCompared waits for the first comparison with the set in use. It comes in the next round
// of its worker, and would otherwise be a change after the step back.
func (s *site) trackersCompared(ctx context.Context, t *testing.T) {
	t.Helper()
	s.wait(ctx, t, minutePass, "the trackers are compared with the set", func(ctx context.Context) error {
		snapshot := s.snapshot(ctx, t)
		for name, id := range leftTrackers {
			if text(storedTracker(snapshot, name, id)["judged_set_id"]) == "" {
				return fmt.Errorf("%s is not", name)
			}
		}
		return nil
	})
}

// storedTracker returns the definition of one site. Another site can have the same definition.
func storedTracker(snapshot records.Snapshot, name, definition string) records.Row {
	return find(snapshot["indexer_site_definitions"], "site_id", text(find(snapshot["indexer_sites"], "name", name)["id"]), "definition_id", definition)
}

// checkTrackerOnOlder: the older version would take these sites for ones with an API. It
// shows them as off. When somebody turns them on there, a test gives an error, and the
// trackers get no call (SD-12), also the public one, which has no key that could be missing.
func checkTrackerOnOlder(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	for name, id := range leftTrackers {
		if storedTracker(state.before, name, id) == nil {
			t.Fatalf("the newer version left no %s behind", name)
		}
	}
	if olderHas(t, storedFormPath) { // It knows these sites, so they go on working there.
		for name := range leftTrackers {
			site := s.indexerNamed(ctx, t, name)
			if !site.Enabled || site.Failure != nil {
				t.Errorf("the older version shows %+v", site)
			}
			s.do(ctx, t, http.StatusOK, "tracker-on-older", http.MethodPost, "/indexers/sites/"+site.ID+"/test", nil, nil)
		}
		return
	}
	if !olderHas(t, "/indexers/sites/{id}/enabled") {
		t.Log("the older version cannot turn a site on")
		return
	}
	newKey := map[string]any{"Left tracker": nil, "Left public tracker": standin.IndexerKey}
	for name := range leftTrackers {
		site := s.indexerNamed(ctx, t, name)
		if site.Enabled {
			t.Errorf("the older version shows %+v", site)
		}
		s.do(ctx, t, http.StatusOK, "tracker-on-older", http.MethodPut, "/indexers/sites/"+site.ID+"/enabled", object{"enabled": true}, nil)
		// That version takes it for a site with an API, and offers to take its key away or to
		// enter one. It waits for its turn until the end of the check.
		change := object{"protocol": "torznab", "name": name, "address": site.Address, "api_key": newKey[name], "revision": site.Revision}
		if status, refused := s.answer(ctx, t, s.api.Patient(), http.MethodPut, "/indexers/sites/"+site.ID, change); status != http.StatusConflict {
			t.Errorf("another key of %s there gets %d %+v", name, status, refused)
		}
		if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites/"+site.ID+"/test", nil); status < 400 {
			t.Errorf("a test of %s there gets %d %+v", name, status, refused)
		}
	}
	s.wait(ctx, t, minutePass, "the older version has looked at its sites", func(context.Context) error {
		if time.Since(state.backAt) < time.Minute+10*time.Second {
			return errors.New("not yet")
		}
		return nil
	})
	for _, path := range []string{trackerPath, publicTrackerPath} {
		for _, call := range s.indexer.Calls("", path) {
			if call.At.After(state.backAt) {
				t.Errorf("the older version called %s?%s", call.Path, call.Query)
			}
		}
	}
}

// checkTrackerAfterReturn: the newer version counts only its own state, and the sites work
// as before. An older version would see them as off again.
func checkTrackerAfterReturn(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	for name, id := range leftTrackers {
		site := s.indexerNamed(ctx, t, name)
		if !site.Enabled || site.Failure != nil {
			t.Errorf("the site is %+v", site)
		}
		s.do(ctx, t, http.StatusOK, "tracker-after-return", http.MethodPost, "/indexers/sites/"+site.ID+"/test", nil, nil)
		after := s.snapshot(ctx, t)
		before, now := storedTracker(state.before, name, id), storedTracker(after, name, id)
		if before == nil || now == nil {
			t.Fatalf("the definition of %s was %v, and is now %v", name, before, now)
		}
		for column, value := range before {
			if now[column] != value && column != "called_at" && column != "free_at" {
				t.Errorf("%s of %s was %s, and is now %s", column, name, value, now[column])
			}
		}
		if row := find(after["indexer_sites"], "name", name); row == nil || text(row["turned_off_at"]) == "NULL" || text(row["turned_off_at"]) == "" {
			t.Errorf("an older version would see %s as on: %v", name, row)
		}
	}
}

// checkDefinitionUpdates is SD-7: the site works with version 1, is gone in 2, broken in 3, and
// good in 4. It works all the time with its copy. Bloom is killed during the try of version 4,
// and another process finishes it.
func checkDefinitionUpdates(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	site := s.addTracker(ctx, t, "Updated tracker")
	stored := func() definedSite { return s.storedTracker(ctx, t, site.ID) }
	const path = "path: api/torrents"
	for _, step := range []struct {
		name                string
		pairs               []string
		state, reason, host string
		calls               []string
	}{
		{"gone", nil, "gone", "", "", nil},
		{"broken", []string{path, "path: api/page"}, "broken", "malformed", "", []string{"/api/me?", "/api/page?sort=big"}},
		{"another-host", []string{path, "path: https://elsewhere.example.com/api"}, "broken", "host_not_allowed", "elsewhere.example.com", []string{"/api/me?"}},
	} {
		began := time.Now()
		archive, err := standin.PackTrackerVersion(step.pairs...)
		s.uploadSet(ctx, t, archive, err)
		s.wait(ctx, t, minutePass, "the site stands to the set: "+step.name, func(context.Context) error {
			if got := stored().Definition.Update; got == nil || got.State != step.state || got.Reason != step.reason || got.Host != step.host {
				return fmt.Errorf("it is %+v", got)
			}
			return nil
		})
		if calls := s.trackerCalls(began); !slices.Equal(calls, step.calls) {
			t.Errorf("%s: the tracker got %q, want %q", step.name, calls, step.calls)
		}
		if got := stored(); got.Failure != nil || got.Revision != site.Revision {
			t.Errorf("%s: the site is %+v with %+v", step.name, got, got.Failure)
		}
		s.do(ctx, t, http.StatusOK, "updated-tracker-"+step.name, http.MethodPost, "/indexers/sites/"+site.ID+"/test", nil, nil)
	}
	s.killDuringTheTry(ctx, t)
	got := stored()
	if got.Definition.Update != nil || got.Failure != nil || got.Revision != site.Revision+1 || !got.HasAPIKey || !maps.Equal(got.Definition.Settings, map[string]string{"sort": "big"}) {
		t.Errorf("after version 4 the site is %+v with %+v", got, got.Definition.Update)
	}
	s.do(ctx, t, http.StatusNoContent, "updated-tracker-removed", http.MethodDelete, "/indexers/sites/"+site.ID, nil, nil)
}

// killDuringTheTry: the tracker does not answer until the first process is dead. The second one
// waits for the end of its claim, and makes one try.
func (s *site) killDuringTheTry(ctx context.Context, t *testing.T) {
	t.Helper()
	s.indexer.HoldTracker.Store(true)
	began := time.Now()
	archive, err := standin.PackTrackerVersion("path: api/torrents", "path: api/torrents?v=4")
	s.uploadSet(ctx, t, archive, err)
	s.wait(ctx, t, minutePass, "the try has begun", func(context.Context) error {
		if calls := s.trackerCalls(began); len(calls) != 1 {
			return fmt.Errorf("the tracker got %q", calls)
		}
		return nil
	})
	second := s.startSecond(ctx, t)
	if err := s.bloom.Kill(); err != nil {
		t.Fatal(err)
	}
	s.indexer.HoldTracker.Store(false)
	killed := time.Now()
	s.wait(ctx, t, 3*time.Minute, "the other process uses version 4", func(ctx context.Context) error {
		used := find(s.snapshot(ctx, t)["indexer_site_definitions"], "definition_id", standin.TrackerID)
		if text(used["update_state"]) != "" || text(used["judged_set_id"]) != text(find(s.snapshot(ctx, t)["definition_source"], "id", "1")["current_set_id"]) {
			return fmt.Errorf("it is %v", used["update_state"])
		}
		return nil
	})
	if calls := s.trackerCalls(killed); !slices.Equal(calls, []string{"/api/me?", "/api/torrents?sort=big&v=4"}) && !slices.Equal(calls, []string{"/api/me?", "/api/torrents?v=4&sort=big"}) {
		t.Errorf("the tracker got %q from the other process", calls)
	}
	if err := errors.Join(second.Stop(), s.bloom.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
}
