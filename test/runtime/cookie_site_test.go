//go:build runtime

package runtime_test

import (
	"context"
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

const cookiePath = "/cookies"

func (s *site) cookieCalls(since time.Time) []string {
	var calls []string
	for _, call := range s.indexer.Calls("", cookiePath) {
		if call.At.After(since) {
			calls = append(calls, strings.TrimPrefix(call.Path, cookiePath))
		}
	}
	return calls
}

// searchCookieSite returns what a search says about this site, and its results.
func (s *site) searchCookieSite(ctx context.Context, t *testing.T) (string, []pageResult) {
	t.Helper()
	var search releaseSearch
	s.do(ctx, t, http.StatusAccepted, "cookie-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "a"}, &search)
	s.wait(ctx, t, shortPass, "the search with a cookie is finished", func(ctx context.Context) error {
		err := s.api.Expect(ctx, http.StatusOK, "cookie-search-state", http.MethodGet, "/indexers/searches/"+search.ID, nil, &search)
		if err == nil && !search.Finished {
			err = errors.New("not yet")
		}
		return err
	})
	if state := search.state("Next to it"); state != "site done" {
		t.Errorf("the site next to it ended with %q", state)
	}
	var page struct{ Items []pageResult }
	s.do(ctx, t, http.StatusOK, "cookie-results", http.MethodGet, "/indexers/searches/"+search.ID+"/results", nil, &page)
	return search.state("Cookies"), slices.DeleteFunc(page.Items, func(one pageResult) bool { return one.SiteName != "Cookies" })
}

// checkCookieSite: SD-3 and SD-4 for the cookie of a browser, and SD-5 for its values. The
// site forgets its session without a word. It gets one look, and no call after that until the
// operator enters a new cookie.
func checkCookieSite(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	var beside definedSite
	s.do(ctx, t, http.StatusCreated, "cookie-beside", http.MethodPost, "/indexers/sites", s.newDefinedSite(ctx, t, "pagetable", "Next to it", "/pages/pagetable"), &beside)
	body := s.newDefinedSite(ctx, t, standin.CookieSiteID, "Cookies", cookiePath)
	body["settings"] = object{"cookie": "uid=7; pass=of-somebody-else", "useragent": "A browser"}
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites", body); status != http.StatusUnprocessableEntity || refused.Reason != "needs_cookie" {
		t.Errorf("a wrong cookie gets %d %+v", status, refused)
	}
	body["settings"] = object{"cookie": s.indexer.Cookie(), "useragent": "A browser"}
	var saved definedSite
	s.do(ctx, t, http.StatusCreated, "cookie-site", http.MethodPost, "/indexers/sites", body, &saved)
	if !slices.Equal(saved.Definition.StoredSettings, []string{"cookie"}) || saved.Definition.Settings["cookie"] != "" {
		t.Errorf("the site is %+v", saved)
	}

	state, results := s.searchCookieSite(ctx, t)
	if state != "site done" || len(results) != 2 {
		t.Fatalf("with the cookie: %q and %+v", state, results)
	}
	s.saveCookieFiles(ctx, t, results)

	s.indexer.EndSession()
	began := time.Now()
	if state, results = s.searchCookieSite(ctx, t); state != "site failed needs_cookie" || len(results) != 0 {
		t.Errorf("with the old cookie: %q and %+v", state, results)
	}
	if calls := s.cookieCalls(began); !slices.Equal(calls, []string{"/list.php", "/index.php"}) {
		t.Errorf("with the old cookie, the site got %q", calls)
	}
	began = time.Now()
	if state, _ = s.searchCookieSite(ctx, t); state != "bloom waits needs_cookie" {
		t.Errorf("the next search says %q", state)
	}
	if calls := s.cookieCalls(began); len(calls) != 0 {
		t.Errorf("the site got %q while it waits", calls)
	}

	change := object{"name": "Cookies", "address": saved.Address, "settings": object{"cookie": s.indexer.Cookie()}, "revision": s.indexerNamed(ctx, t, "Cookies").Revision, "definition_checksum": body["definition_checksum"]}
	s.do(ctx, t, http.StatusOK, "cookie-new", http.MethodPut, "/indexers/sites/"+saved.ID, change, nil)
	if state, results = s.searchCookieSite(ctx, t); state != "site done" || len(results) != 2 {
		t.Errorf("with the new cookie: %q and %+v", state, results)
	}
	s.cookieStaysInside(ctx, t)
	for _, id := range []string{saved.ID, beside.ID} {
		s.do(ctx, t, http.StatusNoContent, "cookie-removed", http.MethodDelete, "/indexers/sites/"+id, nil, nil)
	}
}

// saveCookieFiles: the file needs the cookie. A link to another host has a value of it, and
// Bloom does not follow it.
func (s *site) saveCookieFiles(ctx context.Context, t *testing.T, results []pageResult) {
	t.Helper()
	for _, one := range results {
		status, answer, err := s.api.Send(ctx, http.MethodPost, "/indexers/releases/"+one.ID+"/file", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.evidence, "cookie-file-"+one.Title+".txt"), answer, 0o600); err != nil {
			t.Fatal(err)
		}
		if one.Title == "Release" && (status != http.StatusOK || string(answer) != standin.Torrent) ||
			one.Title == "Elsewhere" && (status != http.StatusUnprocessableEntity || !strings.Contains(string(answer), "indexer_check_failed")) {
			t.Errorf("%s: %d %q", one.Title, status, answer)
		}
	}
}

// cookieStaysInside looks for the secret of the cookie in all that Bloom stored and wrote. The
// same places have the name of the site.
func (s *site) cookieStaysInside(ctx context.Context, t *testing.T) {
	t.Helper()
	places := map[string]string{}
	for table, content := range s.snapshot(ctx, t) {
		places["records"] += fmt.Sprint(table, content.Rows)
	}
	err := filepath.WalkDir(s.evidence, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasSuffix(path, "-calls.json") { // The stand-ins keep what they got.
			return err
		}
		content, err := os.ReadFile(path)
		kind := "answers"
		if strings.HasSuffix(path, ".log") {
			kind = "logs"
		}
		places[kind] += string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for place, control := range map[string]string{"records": "Cookies", "answers": "Cookies", "logs": "indexer site failed"} {
		if content := places[place]; !strings.Contains(content, control) || standin.HasCookie(content) {
			t.Errorf("the %s: has the control %t, has the cookie %t", place, strings.Contains(content, control), standin.HasCookie(content))
		}
	}
}

// checkRotatingCookie: a site takes each cookie only once. Bloom goes on with the one of the
// last answer: over the check of the new site, a start, a test, and searches of two processes
// at once. The cookie of the operator alone would work once.
func checkRotatingCookie(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	body := s.newDefinedSite(ctx, t, standin.CookieSiteID, "Rotating", standin.RotatingCookiePath)
	body["settings"] = object{"cookie": standin.RotatingCookie, "useragent": "A browser"}
	var saved definedSite
	s.do(ctx, t, http.StatusCreated, "rotating-site", http.MethodPost, "/indexers/sites", body, &saved)
	if err := errors.Join(s.bloom.Stop(), s.bloom.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
	beside, stop := s.secondProcess(ctx, t)
	defer stop()
	s.do(ctx, t, http.StatusOK, "rotating-test", http.MethodPost, "/indexers/sites/"+saved.ID+"/test", nil, nil)
	began := len(s.indexer.Calls("", standin.RotatingCookiePath))
	clients := []*harness.Client{s.api, beside, s.api}
	states := s.searchAtOnce(ctx, t, "Rotating", clients...)
	for index, state := range states {
		if state != "site done" {
			t.Errorf("search %d ended with %q", index, state)
		}
	}
	if calls, old := len(s.indexer.Calls("", standin.RotatingCookiePath))-began, s.indexer.VisitsWithOldCookie(); calls != len(states) || old != 0 {
		t.Errorf("%d calls for %d searches, and %d visits with an old cookie in all", calls, len(states), old)
	}
	s.cookieStaysInside(ctx, t)
	s.do(ctx, t, http.StatusNoContent, "rotating-removed", http.MethodDelete, "/indexers/sites/"+saved.ID, nil, nil)
}

// secondProcess starts one more process on the same database, and signs in there.
func (s *site) secondProcess(ctx context.Context, t *testing.T) (*harness.Client, func()) {
	t.Helper()
	second, err := s.bloom.Beside(ctx, s.database)
	if err != nil {
		t.Fatal(err)
	}
	if err = second.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		if stopErr := second.Stop(); stopErr != nil {
			t.Error(stopErr)
		}
	}
	time.Sleep(3 * time.Second) // until the second process works for the module
	client, err := second.SignIn(ctx, "admin", harness.OwnerPassword)
	if err != nil {
		stop()
		t.Fatal(err)
	}
	return client, stop
}

// searchAtOnce starts one search for each client, and returns what each says about a site
// that has a result.
func (s *site) searchAtOnce(ctx context.Context, t *testing.T, name string, clients ...*harness.Client) []string {
	t.Helper()
	searches, states := make([]releaseSearch, len(clients)), make([]string, len(clients))
	for index, client := range clients {
		if err := client.Expect(ctx, http.StatusAccepted, "together-search", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "a"}, &searches[index]); err != nil {
			t.Fatal(err)
		}
	}
	for index := range searches {
		s.wait(ctx, t, shortPass, "the searches at the same time are finished", func(ctx context.Context) error {
			err := clients[index].Expect(ctx, http.StatusOK, "together-state", http.MethodGet, "/indexers/searches/"+searches[index].ID, nil, &searches[index])
			if err == nil && !searches[index].Finished {
				err = errors.New("not yet")
			}
			return err
		})
		states[index] = searches[index].state(name)
		for _, one := range searches[index].Sites {
			if one.Name == name && one.State == "done" && one.Found == 0 {
				states[index] += " without a result"
			}
		}
	}
	return states
}
