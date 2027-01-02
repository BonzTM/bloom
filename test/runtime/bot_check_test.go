//go:build runtime

package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// botChecks have an installation of their own.
var botChecks = []indexerCheck{
	{"module-on", turnIndexersOn},
	{"helper", checkHelper},
	{"without-the-helper", checkBotCheck},
	{"with-the-helper", checkHelperPass},
}

func TestBotChecks(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) { runIndexerChecks(t, engine, engine+"-bot-checks", botChecks) })
	}
}

// checkBotCheck: SD-9 without a helper. A bot check appears before a site that works. Bloom
// names it, does not blame the settings, waits only as after any failure, and a site next to it
// goes on. When the check is gone, a test ends the wait.
func checkBotCheck(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	body := s.newDefinedSite(ctx, t, "pagetable", "Checked", standin.CheckedPath)
	s.indexer.BotCheck(standin.CheckedPath, true)
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites", body); status != http.StatusUnprocessableEntity || refused.Reason != "needs_helper" {
		t.Errorf("a new site behind the check gets %d %+v", status, refused)
	}
	s.indexer.BotCheck(standin.CheckedPath, false)
	var saved, beside definedSite
	s.do(ctx, t, http.StatusCreated, "checked-site", http.MethodPost, "/indexers/sites", body, &saved)
	s.do(ctx, t, http.StatusCreated, "checked-beside", http.MethodPost, "/indexers/sites", s.newDefinedSite(ctx, t, "pagetable", "Beside the check", "/pages/pagetable"), &beside)
	search := s.searchChecked(ctx, t)
	if state := search.state("Checked"); state != "site done" {
		t.Errorf("without the check, the site ended with %q", state)
	}

	s.indexer.BotCheck(standin.CheckedPath, true)
	if status, refused := s.saveChecked(ctx, t, search.ID); status != http.StatusUnprocessableEntity || refused.Reason != "needs_helper" {
		t.Errorf("a file behind the check gets %d %+v", status, refused)
	}
	failed := s.indexerNamed(ctx, t, "Checked").Failure
	if failed == nil || failed.Reason != "needs_helper" || failed.WaitUntil.Sub(failed.Since) > 90*time.Second {
		t.Errorf("the site says %+v, want needs_helper and a wait of a minute", failed)
	}
	calls := len(s.indexer.Calls("", standin.CheckedPath))
	search = s.searchChecked(ctx, t)
	if state := search.state("Checked"); state != "bloom waits needs_helper" || len(s.indexer.Calls("", standin.CheckedPath)) != calls {
		t.Errorf("while it waits, the search says %q, and the site got %d calls", state, len(s.indexer.Calls("", standin.CheckedPath))-calls)
	}
	if state := search.state("Beside the check"); state != "site done" {
		t.Errorf("the site beside it ended with %q", state)
	}

	s.indexer.BotCheck(standin.CheckedPath, false)
	s.do(ctx, t, http.StatusOK, "checked-again", http.MethodPost, "/indexers/sites/"+saved.ID+"/test", nil, nil)
	search = s.searchChecked(ctx, t)
	if state := search.state("Checked"); state != "site done" {
		t.Errorf("after the check, the site ended with %q", state)
	}
	for _, id := range []string{saved.ID, beside.ID} {
		s.do(ctx, t, http.StatusNoContent, "checked-removed", http.MethodDelete, "/indexers/sites/"+id, nil, nil)
	}
}

func (s *site) searchChecked(ctx context.Context, t *testing.T) releaseSearch {
	t.Helper()
	var search releaseSearch
	s.do(ctx, t, http.StatusAccepted, "checked-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "a film"}, &search)
	s.wait(ctx, t, shortPass, "the search beside a bot check is finished", func(ctx context.Context) error {
		err := s.api.Expect(ctx, http.StatusOK, "checked-search-state", http.MethodGet, "/indexers/searches/"+search.ID, nil, &search)
		if err == nil && !search.Finished {
			err = errors.New("not yet")
		}
		return err
	})
	return search
}

// saveChecked saves the first file of the site from a search.
func (s *site) saveChecked(ctx context.Context, t *testing.T, search string) (int, refusal) {
	t.Helper()
	var page struct{ Items []pageResult }
	s.do(ctx, t, http.StatusOK, "checked-results", http.MethodGet, "/indexers/searches/"+search+"/results", nil, &page)
	for _, one := range page.Items {
		if one.SiteName != "Checked" {
			continue
		}
		status, body, err := s.api.Send(ctx, http.MethodPost, "/indexers/releases/"+one.ID+"/file", nil)
		if err != nil {
			t.Fatal(err)
		}
		if status == http.StatusOK {
			if string(body) != standin.Torrent {
				t.Errorf("the file is %q", body)
			}
			return status, refusal{}
		}
		var refused refusal
		if err = json.Unmarshal(body, &refused); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return status, refused
	}
	t.Fatalf("the site has no result in %+v", page.Items)
	return 0, refusal{}
}

// helperPages are the pages that the helper opened since the call with this number. Each call
// has exactly this body, and nothing else.
func (s *site) helperPages(t *testing.T, before int) []string {
	t.Helper()
	var pages []string
	for _, call := range s.helper.Calls("", "")[before:] {
		if call.Body == `{"cmd":"sessions.list"}` {
			continue // the regular check of the connection
		}
		page, rest, _ := strings.Cut(strings.TrimPrefix(call.Body, `{"cmd":"request.get","url":"`+s.indexer.URL), `"`)
		if call.Method != http.MethodPost || call.Path != "/v1" || call.Query != "" || rest != `,"maxTimeout":25000,"returnOnlyCookies":true}` {
			t.Errorf("the helper got %s %s?%s %s", call.Method, call.Path, call.Query, call.Body)
		}
		pages = append(pages, page)
	}
	slices.Sort(pages)
	return pages
}

// checkHelperPass: SD-9 with a helper, for a public site, one with the cookie of a browser, and
// one with a password. Each is behind a check that lets only the browser of the helper through,
// with its cookie.
func checkHelperPass(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	s.helperSaved(ctx, t, s.helper.URL)
	paths := map[string]string{"Checked": standin.CheckedPath, "Checked cookies": standin.RotatingCookiePath, "Checked password": standin.PasswordSitePath}
	s.indexer.EndLogin(standin.SitePassword)
	before := len(s.helper.Calls("", ""))
	ids := map[string]string{}
	for name, body := range map[string]object{
		"Checked":          s.newDefinedSite(ctx, t, "pagetable", "Checked", standin.CheckedPath),
		"Checked cookies":  s.newDefinedSite(ctx, t, standin.CookieSiteID, "Checked cookies", standin.RotatingCookiePath),
		"Checked password": s.newDefinedSite(ctx, t, standin.PasswordSiteID, "Checked password", standin.PasswordSitePath),
	} {
		switch name {
		case "Checked cookies":
			body["settings"] = object{"cookie": s.indexer.RotatedCookie(), "useragent": "A browser"}
		case "Checked password":
			body["settings"] = object{"username": "me", "password": standin.SitePassword}
		}
		body["use_helper"] = true
		s.indexer.BotCheck(paths[name], true)
		var saved definedSite
		s.do(ctx, t, http.StatusCreated, "helped-"+name, http.MethodPost, "/indexers/sites", body, &saved)
		ids[name] = saved.ID
	}
	want := []string{"/checked/forum/list.php", "/passwords/takelogin.php", "/rotating-cookies/index.php"}
	if pages := s.helperPages(t, before); !slices.Equal(pages, want) {
		t.Errorf("for the three new sites, the helper opened %q, want %q", pages, want)
	}
	beside, stop := s.secondProcess(ctx, t)
	defer stop()
	before = len(s.helper.Calls("", ""))
	s.searchHelped(ctx, t, "with the passes of the check", "site done", s.api, beside)
	if pages := s.helperPages(t, before); len(pages) != 0 {
		t.Errorf("with a pass, the helper opened %q", pages)
	}

	// The link of a result has a key that only the site knows as one.
	s.indexer.EndPasses()
	if status, refused := s.saveChecked(ctx, t, s.searchOnce(ctx, t, "Checked").ID); status != http.StatusOK {
		t.Errorf("a file behind the check gets %d %+v", status, refused)
	}
	s.indexer.EndPasses()
	search := s.searchOnce(ctx, t, "Checked")
	s.indexer.EndPasses()
	after := len(s.helper.Calls("", ""))
	if status, refused := s.saveChecked(ctx, t, search.ID); status != http.StatusOK {
		t.Errorf("a file after the end of the pass gets %d %+v", status, refused)
	}
	if pages := s.helperPages(t, after); !slices.Equal(pages, []string{standin.CheckedPath}) {
		t.Errorf("for a link of the site, the helper opened %q, want only the address of the site", pages)
	}

	// Two processes search at once after the end of all passes. Each site needs one page.
	s.indexer.EndPasses()
	before = len(s.helper.Calls("", ""))
	s.searchHelped(ctx, t, "after the end of the passes", "site done", s.api, beside)
	if pages := s.helperPages(t, before); len(pages) != 3 {
		t.Errorf("two searches opened %q, want one page for each site", pages)
	}
	s.helperAway(ctx, t, ids)
	s.passStaysInside(ctx, t)
	for name, id := range ids {
		s.indexer.BotCheck(paths[name], false)
		s.do(ctx, t, http.StatusNoContent, "helped-removed", http.MethodDelete, "/indexers/sites/"+id, nil, nil)
	}
	s.do(ctx, t, http.StatusNoContent, "helped-off", http.MethodDelete, helperPath, nil, nil)
}

func (s *site) searchOnce(ctx context.Context, t *testing.T, name string) releaseSearch {
	t.Helper()
	search := s.searchChecked(ctx, t)
	if state := search.state(name); state != "site done" {
		t.Errorf("%s ended the search with %q", name, state)
	}
	return search
}

// searchHelped searches with each of these people at once, and compares what the three sites say.
func (s *site) searchHelped(ctx context.Context, t *testing.T, when, want string, people ...*harness.Client) {
	t.Helper()
	searches := make([]releaseSearch, len(people))
	for index, person := range people {
		if err := person.Expect(ctx, http.StatusAccepted, "helped-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "a film"}, &searches[index]); err != nil {
			t.Fatal(err)
		}
	}
	for index, person := range people {
		s.wait(ctx, t, shortPass, "the searches behind a bot check are finished", func(ctx context.Context) error {
			err := person.Expect(ctx, http.StatusOK, "helped-state", http.MethodGet, "/indexers/searches/"+searches[index].ID, nil, &searches[index])
			if err == nil && !searches[index].Finished {
				err = errors.New("not yet")
			}
			return err
		})
		for _, name := range []string{"Checked", "Checked cookies", "Checked password"} {
			if state := searches[index].state(name); state != want {
				t.Errorf("%s: %s ended search %d with %q, want %q", when, name, index, state, want)
			}
		}
	}
}

// helperAway: only the sites that need the helper fail, and they work again with it.
func (s *site) helperAway(ctx context.Context, t *testing.T, ids map[string]string) {
	t.Helper()
	if err := s.helper.TakeDown(); err != nil {
		t.Fatal(err)
	}
	s.indexer.EndPasses()
	s.searchHelped(ctx, t, "while the helper is away", "site failed helper_unreachable", s.api)
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites/"+s.indexerNamed(ctx, t, "Beside").ID+"/test", nil); status != http.StatusOK {
		t.Errorf("a site without a check: %d %+v", status, refused)
	}
	if err := s.helper.Resume(); err != nil {
		t.Fatal(err)
	}
	for name, id := range ids {
		s.do(ctx, t, http.StatusOK, "helped-again-"+name, http.MethodPost, "/indexers/sites/"+id+"/test", nil, nil)
	}
	s.searchHelped(ctx, t, "after its return", "site done", s.api)
}

// passStaysInside: IX-11 for the cookies of a pass, and for what the helper gets.
func (s *site) passStaysInside(ctx context.Context, t *testing.T) {
	t.Helper()
	if records := fmt.Sprint(s.snapshot(ctx, t)); standin.HasPass(records) || !strings.Contains(records, "Checked password") {
		t.Error("the records have a pass, or not the control")
	}
	files := 0
	err := filepath.WalkDir(s.evidence, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasSuffix(path, "-calls.json") { // The stand-ins keep what they got.
			return err
		}
		content, err := os.ReadFile(path)
		if files++; standin.HasPass(string(content)) {
			t.Errorf("%s has a pass", filepath.Base(path))
		}
		return err
	})
	if err != nil || files < 5 {
		t.Errorf("read %d files, %v", files, err)
	}
	for _, call := range s.helper.Calls("", "") {
		if body := call.Body; standin.HasPass(body) || standin.HasCookie(body) || standin.HasLogin(body) || strings.Contains(body, standin.SitePasskey) {
			t.Errorf("the helper got a secret: %s", body)
		}
	}
}
