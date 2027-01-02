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

	"github.com/BonzTM/bloom/test/runtime/standin"
)

const (
	signInPage    = "/takelogin.php"
	otherPassword = "another password"
)

// passwordCalls are the calls to the site with a password since the one with this number.
func (s *site) passwordCalls(before int) []string {
	calls := s.indexer.Calls("", standin.PasswordSitePath)[before:]
	made := make([]string, 0, len(calls))
	for _, call := range calls {
		made = append(made, strings.TrimPrefix(call.Path, standin.PasswordSitePath))
	}
	return made
}

func count(calls []string, page string) int {
	return len(slices.DeleteFunc(slices.Clone(calls), func(call string) bool { return call != page }))
}

// quietSite is a statement for restartLater: this site had its last call long ago. A site with
// a definition has its own times.
func quietSite(id string) string {
	return "UPDATE indexer_site_definitions SET called_at = '2020-01-01T00:00:00.000000Z', free_at = '2020-01-01T00:00:00.000000Z' WHERE site_id = '" + id + "'"
}

// usesOf counts what Bloom has stored about its calls to one site.
func (s *site) usesOf(ctx context.Context, t *testing.T, id, kind string) int {
	t.Helper()
	found := 0
	for _, row := range s.snapshot(ctx, t)["indexer_site_uses"].Rows {
		if text(row["site_id"]) == id && text(row["kind"]) == kind {
			found++
		}
	}
	return found
}

// checkPasswordSite: SD-3 and SD-4. Only a right login is saved. When the site forgets the
// session, two processes sign in once together, and each search counts once.
func checkPasswordSite(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	body := s.newDefinedSite(ctx, t, standin.PasswordSiteID, "Passwords", standin.PasswordSitePath)
	body["settings"] = object{"username": "me", "password": otherPassword}
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites", body); status != http.StatusUnprocessableEntity || refused.Reason != "login_refused" {
		t.Errorf("a wrong password gets %d %+v", status, refused)
	}
	body["settings"] = object{"username": "me", "password": standin.SitePassword}
	var saved definedSite
	s.do(ctx, t, http.StatusCreated, "password-site", http.MethodPost, "/indexers/sites", body, &saved)
	if !slices.Equal(saved.Definition.StoredSettings, []string{"password"}) || saved.Definition.Settings["username"] != "me" {
		t.Errorf("the site is %+v", saved)
	}
	beside, stop := s.secondProcess(ctx, t)
	defer stop()
	before := len(s.indexer.Calls("", standin.PasswordSitePath))
	for index, state := range s.searchAtOnce(ctx, t, "Passwords", s.api, beside) {
		if state != "site done" {
			t.Errorf("search %d with the session ended with %q", index, state)
		}
	}
	if calls := s.passwordCalls(before); !slices.Equal(calls, []string{"/list.php", "/list.php"}) {
		t.Errorf("with the session of the check, the site got %q", calls)
	}
	s.indexer.EndLogin(standin.SitePassword)
	before = len(s.indexer.Calls("", standin.PasswordSitePath))
	searches := s.usesOf(ctx, t, saved.ID, "search")
	for index, state := range s.searchAtOnce(ctx, t, "Passwords", s.api, beside) {
		if state != "site done" {
			t.Errorf("search %d without the session ended with %q", index, state)
		}
	}
	if calls := s.passwordCalls(before); count(calls, signInPage) != 1 {
		t.Errorf("after the end of the session, the site got %q", calls)
	}
	if more, unsure := s.usesOf(ctx, t, saved.ID, "search")-searches, s.usesOf(ctx, t, saved.ID, "signin_unsure"); more != 2 || unsure != 0 {
		t.Errorf("two searches count as %d, and %d sign-ins are unclear", more, unsure)
	}
	s.loginStaysInside(ctx, t, "Passwords")
}

// checkRefusedPassword: SD-4. Somebody changes the password at the site. Bloom sends the old
// one once, over searches, regular checks and a start. Only a person can send it again.
func checkRefusedPassword(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	site := s.indexerNamed(ctx, t, "Passwords")
	test := "/indexers/sites/" + site.ID + "/test"
	s.indexer.EndLogin(otherPassword)
	before := len(s.indexer.Calls("", standin.PasswordSitePath))
	// The last sign-in was a moment ago, so a search does not sign in. A day later it does.
	s.restartLater(ctx, t, quietSite(site.ID), "DELETE FROM indexer_site_uses WHERE site_id = '"+site.ID+"'")
	s.wait(ctx, t, shortPass, "the regular check finds the refusal", func(ctx context.Context) error {
		if failure := s.indexerNamed(ctx, t, "Passwords").Failure; failure == nil || failure.Reason != "login_refused" {
			return fmt.Errorf("the failure is %+v", failure)
		}
		return nil
	})
	if states := s.searchAtOnce(ctx, t, "Passwords", s.api); states[0] != "bloom waits login_refused" {
		t.Errorf("a search says %q", states[0])
	}
	s.restartLater(ctx, t, quietSite(site.ID), "UPDATE indexer_sites SET wait_until = '2020-01-01T00:00:00.000000Z' WHERE name = 'Passwords'")
	if states := s.searchAtOnce(ctx, t, "Passwords", s.api); !strings.HasSuffix(states[0], "login_refused") {
		t.Errorf("a search after the wait says %q", states[0])
	}
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, test, nil); status != http.StatusConflict || refused.Code != "login_was_refused" {
		t.Errorf("a test gets %d %+v", status, refused)
	}
	if calls := s.passwordCalls(before); count(calls, signInPage) != 1 {
		t.Errorf("the site got %q, want the password once", calls)
	}
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, test+"?confirm_login=true", nil); status != http.StatusUnprocessableEntity || refused.Reason != "login_refused" {
		t.Errorf("a confirmed test gets %d %+v", status, refused)
	}
	if calls := s.passwordCalls(before); count(calls, signInPage) != 2 {
		t.Errorf("after the confirmation the site got %q, want the password twice", calls)
	}
	s.indexer.EndLogin(standin.SitePassword)
	s.do(ctx, t, http.StatusOK, "password-taken-again", http.MethodPost, test+"?confirm_login=true", nil, nil)
	if states := s.searchAtOnce(ctx, t, "Passwords", s.api); states[0] != "site done" {
		t.Errorf("after the site took it again, a search says %q", states[0])
	}
	s.loginStaysInside(ctx, t, "Passwords")
}

// signInStarts waits until the site has got the password, or the look after it.
func (s *site) signInStarts(ctx context.Context, t *testing.T, before int, page string) {
	t.Helper()
	s.wait(ctx, t, shortPass, "the site gets "+page, func(context.Context) error {
		if calls := s.passwordCalls(before); count(calls, page) == 0 {
			return fmt.Errorf("it got %q", calls)
		}
		return nil
	})
}

// checkPasswordCutOff: the module goes off in the middle of a sign-in, and Bloom is killed
// during the password and during the look after it. Each of them counts as unclear, and the site
// is free again after its claim.
func checkPasswordCutOff(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	site := s.indexerNamed(ctx, t, "Passwords")
	path := "/indexers/sites/" + site.ID
	s.restartLater(ctx, t, quietSite(site.ID), "DELETE FROM indexer_site_uses WHERE site_id = '"+site.ID+"'")
	time.Sleep(3 * time.Second) // until the module works
	test := func() {
		go func() {
			_, _, err := s.api.Send(ctx, http.MethodPost, path+"/test", nil)
			_ = err // The kill ends it.
		}()
	}
	forget := func(page string, takes time.Duration) int {
		s.indexer.EndLogin(standin.SitePassword)
		s.indexer.SlowLogin(page, takes)
		return len(s.indexer.Calls("", standin.PasswordSitePath))
	}

	before := forget(signInPage, 6*time.Second)
	test()
	s.signInStarts(ctx, t, before, signInPage)
	s.switchModule(ctx, t, "indexers", false)
	off := len(s.indexer.Calls("", standin.PasswordSitePath))
	time.Sleep(10 * time.Second)
	if calls := s.passwordCalls(off); len(calls) != 0 {
		t.Errorf("after the module went off, the site got %q", calls)
	}
	unsure := s.usesOf(ctx, t, site.ID, "signin_unsure")
	if unsure != 1 {
		t.Errorf("%d unclear sign-ins after the switch, want 1", unsure)
	}
	s.switchModule(ctx, t, "indexers", true)
	s.indexer.SlowLogin("", 0)
	began := time.Now()
	s.do(ctx, t, http.StatusOK, "password-after-switch", http.MethodPost, path+"/test", nil, nil)
	if took := time.Since(began); took > 30*time.Second {
		t.Errorf("the first test after the switch took %s, so the claim stayed", took)
	}

	for _, page := range []string{signInPage, "/index.php"} {
		before = forget(page, time.Minute)
		test()
		s.signInStarts(ctx, t, before, signInPage)
		time.Sleep(time.Second) // The next page follows at once.
		killed := time.Now()
		if err := errors.Join(s.bloom.Kill(), s.bloom.Start(ctx, *binary)); err != nil {
			t.Fatal(err)
		}
		if more := s.usesOf(ctx, t, site.ID, "signin_unsure"); more != unsure+1 {
			t.Errorf("%d unclear sign-ins after the kill at %s, want %d", more, page, unsure+1)
		}
		unsure = s.usesOf(ctx, t, site.ID, "signin_unsure")
		s.indexer.SlowLogin("", 0)
		time.Sleep(3 * time.Second) // until the module works again
		want := ""
		if unsure == 3 {
			want = "login_paused"
		}
		before = len(s.indexer.Calls("", standin.PasswordSitePath))
		s.testAfterKill(ctx, t, path, want)
		if free := time.Since(killed); free < 60*time.Second {
			t.Errorf("the site was free %s after the kill, and its claim is 90 seconds", free)
		}
		if unsure < 3 {
			continue
		}
		if calls := s.passwordCalls(before); count(calls, signInPage) != 0 {
			t.Errorf("after three unclear ones, the site got %q", calls)
		}
	}
	s.loginStaysInside(ctx, t, "Passwords")
	s.do(ctx, t, http.StatusNoContent, "password-removed", http.MethodDelete, path, nil, nil)
}

// testAfterKill tests the site until the claim of the killed process has run out. One request
// does not wait so long.
func (s *site) testAfterKill(ctx context.Context, t *testing.T, path, want string) {
	t.Helper()
	s.wait(ctx, t, 150*time.Second, "the site is free after the kill", func(ctx context.Context) error {
		status, body, err := s.api.Send(ctx, http.MethodPost, path+"/test", nil)
		if err != nil {
			return err
		}
		if want == "" && status == http.StatusOK || want != "" && status == http.StatusUnprocessableEntity && strings.Contains(string(body), want) {
			return nil
		}
		return fmt.Errorf("a test gets %d %s", status, body)
	})
}

// loginStaysInside looks for the password and the sessions in all that Bloom stored and wrote.
// The same places have the name of the site, and the site has got the password.
func (s *site) loginStaysInside(ctx context.Context, t *testing.T, name string) {
	t.Helper()
	if !slices.ContainsFunc(s.indexer.Calls(http.MethodPost, standin.PasswordSitePath), func(call standin.Call) bool { return standin.HasLogin(call.Body) }) {
		t.Error("the site never got the password, so this shows nothing")
	}
	places := map[string]string{}
	for table, content := range s.snapshot(ctx, t) {
		places["records"] += fmt.Sprint(table, content.Rows)
	}
	err := filepath.WalkDir(s.evidence, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasSuffix(path, "-calls.json") { // The stand-ins keep what they got.
			return err
		}
		content, err := os.ReadFile(path)
		places["files"] += string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for place, content := range places {
		if !strings.Contains(content, name) || standin.HasLogin(content) {
			t.Errorf("the %s: have the control %t, have the login %t", place, strings.Contains(content, name), standin.HasLogin(content))
		}
	}
}
