//go:build runtime

package runtime_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

type ownSite struct {
	// user and key are the names of the settings. One site has no user.
	user, key string
	// wrongKey is what the page says about a wrong key.
	wrongKey string
	// file is the number of the one release.
	file string
}

// takesPID: five sites want a number of the account too, and give a token for the login.
func (o ownSite) takesPID() bool { return o.file >= "84" }

// loginPage is where a site takes the password.
func (o ownSite) loginPage(id string) string {
	if o.takesPID() {
		return "/own/" + id + "/api/v1/jackett/auth"
	}
	return "/own/" + id + "/login.php"
}

func (o ownSite) settings(key string) object {
	entered := object{o.key: key}
	if o.takesPID() {
		entered["pid"] = standin.OwnSitePID
	}
	if o.key == "cookie" {
		entered[o.key] = "uid=7; pass=" + key
	}
	if o.user != "" {
		entered[o.user] = standin.OwnSiteUser
	}
	return entered
}

// secrets are the settings that are stored encrypted.
func (o ownSite) secrets() []string {
	if o.takesPID() {
		return []string{o.key, "pid"}
	}
	return []string{o.key}
}

// isPublished: a page says how long ago that was, so it is not exact.
func (o ownSite) isPublished(at time.Time) bool {
	inexact := time.Duration(0)
	if o.user == "useragent" {
		inexact = time.Hour
	}
	return at.Sub(time.Date(2026, 12, 31, 1, 4, 5, 0, time.UTC)).Abs() <= inexact
}

// ownSites are the sites that Bloom knows without a definition, as an operator enters them.
// TestSD10OwnSites is the proof of SD-10 for each of them.
var ownSites = map[string]ownSite{
	"broadcasthenet":  {"", "key", "unauthorized", "73"},
	"hdbits":          {"username", "passkey", "unauthorized", "74"},
	"filelist":        {"username", "passkey", "unknown_answer", "71"},
	"passthepopcorn":  {"user", "key", "limit_or_key", "72"},
	"orpheus":         {"", "key", "unauthorized", "75"},
	"redacted":        {"", "key", "unauthorized", "76"},
	"gazellegames":    {"", "key", "unauthorized", "77"},
	"iptorrents":      {"useragent", "cookie", "needs_cookie", "78"},
	"alpharatio":      {"username", "password", "login_refused", "79"},
	"brokenstones":    {"username", "password", "login_refused", "80"},
	"desigaane":       {"", "key", "unauthorized", "81"},
	"dicmusic":        {"", "cookie", "needs_cookie", "82"},
	"greatposterwall": {"username", "password", "login_refused", "83"},
	"animez":          {"username", "password", "login_refused", "84"},
	"avistaz":         {"username", "password", "login_refused", "85"},
	"cinemaz":         {"username", "password", "login_refused", "86"},
	"exoticaz":        {"username", "password", "login_refused", "87"},
	"privatehd":       {"username", "password", "login_refused", "88"},
}

func TestSD10OwnSites(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	ctx := expect(t, len(strings.Split(*engines, ",")), 5*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, engine+"-own-sites", *binary)
			t.Cleanup(func() { record(t, s.evidence) })
			s.switchModule(ctx, t, "indexers", true)
			checkOwnSites(ctx, t, s)
			if !t.Failed() {
				checkIndexerSecrets(ctx, t, s)
			}
		})
	}
}

// ownSiteName makes checkIndexerSecrets find the sites in the records.
func ownSiteName(id string) string { return "Right again " + id }

func checkOwnSites(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	var group sync.WaitGroup
	for id := range ownSites { // Each has turns of its own, so they can go at once.
		group.Go(func() { s.addOwnSite(ctx, t, id) })
	}
	if group.Wait(); t.Failed() {
		return
	}
	s.searchOwnSites(ctx, t, "a film", "done", 1)
	s.searchOwnSites(ctx, t, "nothing", "done", 0)
	s.checkForgottenSessions(ctx, t)
	s.checkBotCheck(ctx, t)
	s.searchOwnSites(ctx, t, "limit", "failed", 0)
	before := len(s.indexer.Calls("", "/own/"))
	s.searchOwnSites(ctx, t, "a film", "waits", 0)
	if after := len(s.indexer.Calls("", "/own/")); after != before {
		t.Errorf("%d calls during the wait after a limit", after-before)
	}
}

// addOwnSite enters a wrong key first, which saves nothing.
func (s *site) addOwnSite(ctx context.Context, t *testing.T, id string) {
	t.Helper()
	one := ownSites[id]
	var form struct {
		DefinitionChecksum string `json:"definition_checksum"`
		Settings           []struct {
			Name   string
			Secret bool
		}
	}
	if err := s.api.Expect(ctx, http.StatusOK, "own-form-"+id, http.MethodGet, "/indexers/definitions/sites/"+id, nil, &form); err != nil {
		t.Error(err)
		return
	}
	body := object{
		"name": ownSiteName(id), "definition_id": id, "definition_checksum": form.DefinitionChecksum, "address": s.indexer.URL + "/own/" + id,
		"settings": one.settings("a-key-of-somebody-else"),
	}
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites", body); status != http.StatusUnprocessableEntity || refused.Reason != one.wrongKey {
		t.Errorf("%s with a wrong key gets %d %+v, want %s", id, status, refused, one.wrongKey)
	}
	body["settings"] = one.settings(standin.IndexerKey)
	var saved definedSite
	if err := s.api.Expect(ctx, http.StatusCreated, "own-site-"+id, http.MethodPost, "/indexers/sites", body, &saved); err != nil {
		t.Error(err)
		return
	}
	if saved.Definition.ID != id || one.user != "" && saved.Definition.Settings[one.user] != standin.OwnSiteUser || !slices.Equal(saved.Definition.StoredSettings, one.secrets()) {
		t.Errorf("%s is %+v", id, saved)
	}
}

// checkForgottenSessions: a site that has forgotten Bloom gets the password once more (SD-3).
func (s *site) checkForgottenSessions(ctx context.Context, t *testing.T) {
	t.Helper()
	s.indexer.EndOwnSessions()
	var group sync.WaitGroup
	for id, one := range ownSites {
		if one.key != "password" {
			continue
		}
		group.Go(func() {
			path := one.loginPage(id)
			before := len(s.indexer.Calls(http.MethodPost, path))
			saved := s.indexerNamed(ctx, t, ownSiteName(id))
			if status, body, err := s.api.Send(ctx, http.MethodPost, "/indexers/sites/"+saved.ID+"/test", nil); err != nil || status != http.StatusOK {
				t.Errorf("%s after the end of its session: %d %s, %v", id, status, body, err)
			}
			if sent := len(s.indexer.Calls(http.MethodPost, path)) - before; sent != 1 {
				t.Errorf("%s got the password %d times, want once", id, sent)
			}
		})
	}
	group.Wait()
}

// checkBotCheck: a check before a site says so at each way to sign in, and is no refusal. So when
// it ends, the site works again at once, and gets no password for it (SD-9).
func (s *site) checkBotCheck(ctx context.Context, t *testing.T) {
	t.Helper()
	ids := []string{"alpharatio", "avistaz", "iptorrents", "redacted"}
	test := func(id string, want int, reason string) {
		path := "/indexers/sites/" + s.indexerNamed(ctx, t, ownSiteName(id)).ID + "/test"
		if status, refused := s.answer(ctx, t, s.api, http.MethodPost, path, nil); status != want || refused.Reason != reason {
			t.Errorf("%s with the reason %q wanted: %d %+v", id, reason, status, refused)
		}
	}
	passwords := func() (sent int) {
		for _, id := range ids {
			sent += len(s.indexer.Calls(http.MethodPost, ownSites[id].loginPage(id)))
		}
		return sent
	}
	before := passwords()
	for _, isOn := range []bool{true, false} {
		s.indexer.BotCheck("/own", isOn)
		var group sync.WaitGroup
		for _, id := range ids {
			group.Go(func() {
				if isOn {
					test(id, http.StatusUnprocessableEntity, "needs_helper")
					return
				}
				test(id, http.StatusOK, "")
			})
		}
		group.Wait()
	}
	if after := passwords(); after != before {
		t.Errorf("the bot check cost %d sendings of a password", after-before)
	}
}

// searchOwnSites searches all of them, and saves the file of each result.
func (s *site) searchOwnSites(ctx context.Context, t *testing.T, words, state string, found int) {
	t.Helper()
	var search releaseSearch
	s.do(ctx, t, http.StatusAccepted, "own-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": words}, &search)
	s.wait(ctx, t, shortPass, "the search is finished", func(context.Context) error {
		if s.do(ctx, t, http.StatusOK, "own-search", http.MethodGet, "/indexers/searches/"+search.ID, nil, &search); !search.Finished {
			return errors.New("not yet")
		}
		return nil
	})
	if len(search.Sites) != len(ownSites) {
		t.Errorf("%q: %+v", words, search)
	}
	for _, one := range search.Sites {
		if one.State != state || one.Found != found {
			t.Errorf("%q: %+v, want %s with %d", words, one, state, found)
		}
	}
	if found == 0 {
		return
	}
	var results struct {
		Items []struct {
			ID, Title   string
			SiteName    string `json:"site_name"`
			Size        int64
			Seeders     int
			PublishedAt time.Time `json:"published_at"`
		}
	}
	s.do(ctx, t, http.StatusOK, "own-results", http.MethodGet, "/indexers/searches/"+search.ID+"/results", nil, &results)
	for _, one := range results.Items {
		id, _ := strings.CutPrefix(one.SiteName, ownSiteName(""))
		if one.Title != "Own film 1080p" || one.Size != 1500 || one.Seeders != 5 || !ownSites[id].isPublished(one.PublishedAt) {
			t.Errorf("%s found %+v", id, one)
		}
		status, file, err := s.api.Send(ctx, http.MethodPost, "/indexers/releases/"+one.ID+"/file", nil)
		if err != nil || status != http.StatusOK || !bytes.Equal(file, standin.TorrentOf(ownSites[id].file)) {
			t.Errorf("the file of %s: %d, %d bytes, %v", id, status, len(file), err)
		}
	}
	if len(results.Items) != len(ownSites) {
		t.Errorf("%d results, want one for each site", len(results.Items))
	}
}

// leftOwnSites are there before a step back: one with a key, and two with a session.
var leftOwnSites = []string{"filelist", "alpharatio", "avistaz"}

func (s *site) leaveOwnSites(ctx context.Context, t *testing.T) {
	t.Helper()
	for _, id := range leftOwnSites {
		s.addOwnSite(ctx, t, id)
	}
}

// checkOwnSitesOnOlder: an older version that does not know a site makes no call to it, and
// does not show it as broken (SD-12). One that knows it goes on with it.
func checkOwnSitesOnOlder(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	for _, id := range leftOwnSites {
		s.checkOwnSiteOnOlder(ctx, t, id, state)
	}
}

func (s *site) checkOwnSiteOnOlder(ctx context.Context, t *testing.T, id string, state *rollback) {
	t.Helper()
	if !olderHas(t, storedFormPath) {
		if site := s.indexerNamedIfListed(ctx, t, ownSiteName(id)); site != nil && site.Enabled {
			t.Errorf("the older version shows %+v", site)
		}
		return
	}
	site := s.indexerNamed(ctx, t, ownSiteName(id))
	if !site.Enabled || site.Failure != nil {
		t.Errorf("the older version shows %+v", site)
	}
	status, _ := s.answer(ctx, t, s.api, http.MethodGet, "/indexers/definitions/sites/"+id, nil)
	tested, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites/"+site.ID+"/test", nil)
	if status == http.StatusOK {
		if tested != http.StatusOK {
			t.Errorf("a version that knows the site gets %d %+v", tested, refused)
		}
		return
	}
	if tested != http.StatusUnprocessableEntity || refused.Reason != "needs_newer_version" {
		t.Errorf("a test there gets %d %+v", tested, refused)
	}
	for _, call := range s.indexer.Calls("", "/own/"+id+"/") {
		if call.At.After(state.backAt) {
			t.Errorf("the older version called %s", call.Path)
		}
	}
	if site = s.indexerNamed(ctx, t, ownSiteName(id)); site.Failure != nil {
		t.Errorf("after the test it shows %+v", site)
	}
}

// indexerNamedIfListed returns nil when the older version has no list of sites, or not this one.
func (s *site) indexerNamedIfListed(ctx context.Context, t *testing.T, name string) *indexerSite {
	t.Helper()
	if !olderHas(t, "/indexers/sites") {
		return nil
	}
	return new(s.indexerNamed(ctx, t, name))
}

// checkOwnSitesAfterReturn: each site works as before, with its stored login. One with a
// session goes on with it, so it does not get the password again.
func checkOwnSitesAfterReturn(ctx context.Context, t *testing.T, s *site, _ *rollback) {
	t.Helper()
	for _, id := range leftOwnSites {
		site := s.indexerNamed(ctx, t, ownSiteName(id))
		if !site.Enabled || site.Failure != nil {
			t.Errorf("the site is %+v", site)
		}
		s.do(ctx, t, http.StatusOK, "own-after-return-"+id, http.MethodPost, "/indexers/sites/"+site.ID+"/test", nil, nil)
		if sent := len(s.indexer.Calls(http.MethodPost, ownSites[id].loginPage(id))); ownSites[id].key == "password" && sent != 2 {
			t.Errorf("%s got a password %d times, want the wrong one and the right one of the start", id, sent)
		}
	}
}
