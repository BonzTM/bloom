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

	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

type indexerCheck struct {
	name string
	run  func(context.Context, *testing.T, *site)
}

// indexerChecks run one after the other on the same installation (spec 0004).
var indexerChecks = []indexerCheck{
	{"module-off", checkIndexersOff},
	{"save", checkIndexerSave},
	{"permissions", checkIndexerPermissions},
	{"waits", checkIndexerWaits},
	{"site-off", checkIndexerSiteOff},
	{"alerts", checkIndexerAlerts},
	{"definition-site", checkDefinitionSite},
	{"page-sites", checkPageSites},
	{"cookie-site", checkCookieSite},
	{"rotating-cookie", checkRotatingCookie},
	{"no-calls-while-off", checkNoCallsWhileOff},
	{"secrets", checkIndexerSecrets},
}

// definitionChecks have an installation of their own, because they wait for several looks for
// newer definitions, and there is one in a minute.
var definitionChecks = []indexerCheck{
	{"module-on", turnIndexersOn},
	{"definition-updates", checkDefinitionUpdates},
	{"definition-secrets", noKeyBeside("Beside")},
}

// addressChecks are about an address that is saved or approved. They wait for regular looks at
// it, so they have an installation of their own too. The sites with other answers are here for the
// time alone: this group needs the least of its limit.
var addressChecks = []indexerCheck{
	{"module-on", turnIndexersOn},
	{"helper", checkHelper},
	{"answer-sites", checkAnswerSites},
	{"moved-site", checkMovedSite},
	{"address-secrets", noKeyBeside("Moved tracker")},
}

// loginChecks have an installation of their own, because they wait for the end of claims.
var loginChecks = []indexerCheck{
	{"module-on", turnIndexersOn},
	{"password-site", checkPasswordSite},
	{"refused-password", checkRefusedPassword},
	{"password-cut-off", checkPasswordCutOff},
}

// loginFormChecks are for sites with a login form. They are apart from the others for the time
// alone: a group has one limit, and in CI it needs about half of it.
var loginFormChecks = []indexerCheck{
	{"module-on", turnIndexersOn},
	{"form-sites", checkFormSites},
	{"picture-site", checkPictureSite},
	{"wrong-pictures", checkWrongPictures},
	{"new-login-form", checkNewLoginForm},
}

func TestIndexers(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) { runIndexerChecks(t, engine, engine+"-indexers", indexerChecks) })
		t.Run(engine+"-definitions", func(t *testing.T) { runIndexerChecks(t, engine, engine+"-indexer-definitions", definitionChecks) })
		t.Run(engine+"-addresses", func(t *testing.T) { runIndexerChecks(t, engine, engine+"-indexer-addresses", addressChecks) })
		t.Run(engine+"-login-forms", func(t *testing.T) { runIndexerChecks(t, engine, engine+"-indexer-login-forms", loginFormChecks) })
		t.Run(engine+"-logins", func(t *testing.T) { runIndexerChecks(t, engine, engine+"-indexer-logins", loginChecks) })
	}
}

// turnIndexersOn also adds a site with an API, which is the control beside the others.
func turnIndexersOn(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.switchModule(ctx, t, "indexers", true)
	s.addIndexer(ctx, t, "Beside")
}

// runIndexerChecks starts an installation for some checks, beside the others.
func runIndexerChecks(t *testing.T, engine, folder string, checks []indexerCheck) {
	t.Helper()
	t.Parallel()
	ctx := expect(t, len(checks), 10*time.Minute+*moduleOff)
	s := newSite(ctx, t, engine, folder, *binary)
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			t.Cleanup(func() { record(t, s.evidence) })
			check.run(ctx, t, s)
		})
	}
}

type indexerSite struct {
	ID         string
	Name       string
	Address    string
	MediaKinds []string `json:"media_kinds"`
	HasAPIKey  bool     `json:"has_api_key"`
	Revision   int
	Enabled    bool
	Failure    *struct {
		Reason    string
		Since     time.Time
		WaitUntil time.Time `json:"wait_until"`
	}
}

type refusal struct{ Code, Reason, Host string }

func (s *site) newIndexer(name, protocol, path, key string) object {
	return object{"name": name, "protocol": protocol, "address": s.indexer.URL + path, "api_key": key}
}

// addIndexer saves the working site of the stand-in. The module must be on.
func (s *site) addIndexer(ctx context.Context, t *testing.T, name string) indexerSite {
	t.Helper()
	var saved indexerSite
	s.do(ctx, t, http.StatusCreated, "indexer-"+name, http.MethodPost, "/indexers/sites", s.newIndexer(name, "newznab", "/newznab/api", standin.IndexerKey), &saved)
	return saved
}

// answer sends a request and returns its status and what it refuses.
func (s *site) answer(ctx context.Context, t *testing.T, person interface {
	Send(ctx context.Context, method, path string, input any) (int, []byte, error)
}, method, path string, input any,
) (int, refusal) {
	t.Helper()
	status, body, err := person.Send(ctx, method, path, input)
	if err != nil {
		t.Fatal(err)
	}
	var refused refusal
	if len(body) > 0 {
		if err := json.Unmarshal(body, &refused); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
	}
	return status, refused
}

// checkIndexersOff: IX-1, on a new installation.
func checkIndexersOff(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	some := "/indexers/sites/" + noRecord
	for _, call := range [][2]string{{http.MethodGet, "/indexers/sites"}, {http.MethodPost, "/indexers/sites"}, {http.MethodPut, some}, {http.MethodDelete, some}, {http.MethodPost, some + "/test"}} {
		body := s.newIndexer("Site", "newznab", "/newznab/api", standin.IndexerKey)
		if status, refused := s.answer(ctx, t, s.api, call[0], call[1], body); status != http.StatusNotFound || refused.Code != "module_disabled" {
			t.Errorf("%s %s as the owner: %d %+v, want 404 module_disabled", call[0], call[1], status, refused)
		}
		if status, refused := s.answer(ctx, t, s.member, call[0], call[1], body); status != http.StatusNotFound || refused.Code != "module_disabled" {
			t.Errorf("%s %s as a member: %d %+v, want 404 module_disabled", call[0], call[1], status, refused)
		}
		if status, _ := s.answer(ctx, t, s.bloom.Visitor(), call[0], call[1], body); status != http.StatusUnauthorized {
			t.Errorf("%s %s as a visitor: %d, want 401", call[0], call[1], status)
		}
	}
	if calls := len(s.indexer.Calls("", "")); calls != 0 {
		t.Errorf("the site got %d calls", calls)
	}
}

// checkIndexerSave: IX-4.
func checkIndexerSave(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.switchModule(ctx, t, "indexers", true)
	saved := s.addIndexer(ctx, t, "Right")
	if !slices.Equal(saved.MediaKinds, []string{"movies", "series"}) || !saved.HasAPIKey {
		t.Errorf("the right data gave %+v", saved)
	}
	s.do(ctx, t, http.StatusCreated, "indexer-empty", http.MethodPost, "/indexers/sites", s.newIndexer("Empty", "torznab", "/empty", standin.IndexerKey), nil)
	gone, err := standin.NewIndexer(ctx, *address)
	if err != nil {
		t.Fatal(err)
	}
	dead := s.newIndexer("Dead", "newznab", "/newznab/api", standin.IndexerKey)
	dead["address"] = gone.URL + "/newznab/api"
	closeIt(t, gone.TakeDown)
	defer closeIt(t, gone.Close)
	for name, test := range map[string]struct {
		input object
		want  refusal
	}{
		"a wrong key":                {s.newIndexer("Key", "newznab", "/newznab/api", "not-the-key"), refusal{"indexer_check_failed", "unauthorized", ""}},
		"a web page":                 {s.newIndexer("Page", "newznab", "/page/api", standin.IndexerKey), refusal{"indexer_check_failed", "malformed", ""}},
		"torrents entered as Usenet": {s.newIndexer("Protocol", "newznab", "/torznab/api", standin.IndexerKey), refusal{"indexer_check_failed", "wrong_protocol", ""}},
		"Usenet entered as torrents": {s.newIndexer("Protocol", "torznab", "/newznab/api", standin.IndexerKey), refusal{"indexer_check_failed", "wrong_protocol", ""}},
		"a redirect to another host": {s.newIndexer("Moved", "newznab", "/moved/api", standin.IndexerKey), refusal{"indexer_check_failed", "host_not_allowed", "elsewhere.example.com"}},
		"a site that is gone":        {dead, refusal{"indexer_check_failed", "unavailable", ""}},
		"the same name":              {s.newIndexer("RIGHT", "newznab", "/newznab/api", standin.IndexerKey), refusal{"already_exists", "", ""}},
		"the key in the address":     {s.newIndexer("Leak", "newznab", "/newznab/api/"+standin.IndexerKey, standin.IndexerKey), refusal{"validation_failed", "", ""}},
	} {
		want := http.StatusUnprocessableEntity
		if test.want.Code == "already_exists" {
			want = http.StatusConflict
		}
		if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites", test.input); status != want || refused != test.want {
			t.Errorf("%s: %d %+v, want %d %+v", name, status, refused, want, test.want)
		}
	}
	var list struct{ Items []indexerSite }
	s.do(ctx, t, http.StatusOK, "indexer-list", http.MethodGet, "/indexers/sites", nil, &list)
	names := make([]string, 0, len(list.Items))
	for _, one := range list.Items {
		names = append(names, one.Name)
	}
	if !slices.Equal(names, []string{"Empty", "Right"}) {
		t.Errorf("saved are %q, want only the two that work", names)
	}
}

// checkIndexerPermissions: IX-3 for sites. The access matrix has every other person.
func checkIndexerPermissions(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	before, calls := s.snapshot(ctx, t)["indexer_sites"], len(s.indexer.Calls("", ""))
	id := find(before, "name", "Right")["id"]
	path := "/indexers/sites/" + text(id)
	change := s.newIndexer("Changed", "newznab", "/newznab/api", standin.IndexerKey)
	change["revision"] = 1
	for _, call := range [][2]string{{http.MethodPost, "/indexers/sites"}, {http.MethodPut, path}, {http.MethodPost, path + "/test"}, {http.MethodDelete, path}} {
		if status, refused := s.answer(ctx, t, s.member, call[0], call[1], change); status != http.StatusForbidden {
			t.Errorf("%s %s as a member: %d %+v, want 403", call[0], call[1], status, refused)
		}
	}
	after := s.snapshot(ctx, t)["indexer_sites"]
	if len(after.Rows) != len(before.Rows) || find(after, "id", text(id))["name"] != find(before, "id", text(id))["name"] || len(s.indexer.Calls("", "")) != calls {
		t.Errorf("a member changed the sites or called one: %v", after.Rows)
	}
	change["name"] = "Right again"
	var changed indexerSite
	s.do(ctx, t, http.StatusOK, "indexer-change", http.MethodPut, path, change, &changed)
	if status, refused := s.answer(ctx, t, s.api, http.MethodPut, path, change); changed.Revision != 2 || status != http.StatusConflict || refused.Code != "indexer_site_changed" {
		t.Errorf("the change gave %+v, and a second one from the old page %d %+v", changed, status, refused)
	}
	change["revision"], change["api_key"], change["searches_per_day"] = 2, "", 5 // as a form sends it
	s.do(ctx, t, http.StatusOK, "indexer-limit", http.MethodPut, path, change, &changed)
	began, tests := time.Now(), make(chan error, 2)
	for range 2 {
		go func() {
			status, body, err := s.api.Send(ctx, http.MethodPost, path+"/test", nil)
			if err == nil && status != http.StatusOK {
				err = fmt.Errorf("%d %s", status, body)
			}
			tests <- err
		}()
	}
	if err := errors.Join(<-tests, <-tests); err != nil || !changed.HasAPIKey {
		t.Errorf("two tests at once after a change of the limit, with a key: %t, %v", changed.HasAPIKey, err)
	}
	s.assertApart(t, began)
	other := s.newIndexer("Right again", "newznab", "/newznab/api", "")
	delete(other, "api_key")
	other["revision"], other["address"] = 3, strings.Replace(s.indexer.URL, "http://", "https://", 1)+"/newznab/api"
	calls = len(s.indexer.Calls("", ""))
	if status, refused := s.answer(ctx, t, s.api, http.MethodPut, path, other); status != http.StatusUnprocessableEntity || refused.Code != "validation_failed" || len(s.indexer.Calls("", "")) != calls {
		t.Errorf("another origin without the key: %d %+v", status, refused)
	}
}

// assertApart: one call at a time for the site, 2 seconds after the one before.
func (s *site) assertApart(t *testing.T, since time.Time) {
	t.Helper()
	calls := slices.DeleteFunc(s.indexer.Calls("", "/newznab"), func(call standin.Call) bool { return call.At.Before(since) })
	if len(calls) < 4 {
		t.Errorf("the site got %d calls from two tests, want 4", len(calls))
	}
	for index := 1; index < len(calls); index++ {
		if gap := calls[index].At.Sub(calls[index-1].At); gap < 1900*time.Millisecond { // the stand-in and Bloom note different moments
			t.Errorf("call %d came %s after the one before", index, gap)
		}
	}
}

// restartLater moves the last call of each site that is on far into the past while Bloom is
// stopped, so that each one is due at the start. It returns when Bloom started.
func (s *site) restartLater(ctx context.Context, t *testing.T, statements ...string) time.Time {
	t.Helper()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	const quiet = "UPDATE indexer_sites SET called_at = '2020-01-01T00:00:00.000000Z', free_at = '2020-01-01T00:00:00.000000Z' WHERE turned_off_at IS NULL"
	for _, statement := range append([]string{quiet}, statements...) {
		if changed, err := records.Exec(ctx, s.database.Driver, s.database.DSN, statement); err != nil || changed == 0 {
			t.Fatalf("%s: changed %d rows (%v)", statement, changed, err)
		}
	}
	began := time.Now()
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	return began
}

// called waits for a light call to one site, and returns how many calls another one got.
func (s *site) called(ctx context.Context, t *testing.T, since time.Time, path, other string) int {
	t.Helper()
	count := func(path string) int {
		return len(slices.DeleteFunc(s.indexer.Calls("", path), func(call standin.Call) bool { return call.At.Before(since) }))
	}
	s.wait(ctx, t, shortPass, path+" gets a light call", func(context.Context) error {
		if count(path) == 0 {
			return errors.New("it got none")
		}
		return nil
	})
	return count(other)
}

func (s *site) indexerNamed(ctx context.Context, t *testing.T, name string) indexerSite {
	t.Helper()
	var list struct{ Items []indexerSite }
	s.do(ctx, t, http.StatusOK, "indexer-health", http.MethodGet, "/indexers/sites", nil, &list)
	index := slices.IndexFunc(list.Items, func(one indexerSite) bool { return one.Name == name })
	if index < 0 {
		t.Fatalf("no site %q in %+v", name, list.Items)
	}
	return list.Items[index]
}

// checkIndexerWaits: IX-8. One site works, one asks for 10 minutes, and one refuses the key.
func checkIndexerWaits(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	paths := map[string]string{"Busy": "/busy", "Picky": "/picky"}
	for name, path := range paths {
		s.do(ctx, t, http.StatusCreated, "indexer-"+name, http.MethodPost, "/indexers/sites", s.newIndexer(name, "newznab", path+"/api", standin.IndexerKey), nil)
	}
	s.indexer.Trouble(true)
	began := time.Now()
	for name, want := range map[string]struct {
		reason string
		wait   time.Duration
	}{"Busy": {"limited", 10 * time.Minute}, "Picky": {"unauthorized", 6 * time.Hour}} {
		id := s.indexerNamed(ctx, t, name).ID
		if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites/"+id+"/test", nil); status != http.StatusUnprocessableEntity || refused.Reason != want.reason {
			t.Errorf("the test of %s: %d %+v", name, status, refused)
		}
		failure := s.indexerNamed(ctx, t, name).Failure
		if failure == nil || failure.Reason != want.reason || failure.Since.Before(began.Add(-time.Second)) || failure.WaitUntil.Sub(failure.Since).Round(time.Minute) != want.wait {
			t.Errorf("%s shows %+v, want %s with a wait of %s", name, failure, want.reason, want.wait)
		}
	}
	since := s.restartLater(ctx, t)
	for _, path := range paths {
		if calls := s.called(ctx, t, since, "/newznab", path); calls != 0 {
			t.Errorf("%s got %d calls during its wait", path, calls)
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.bloom.URL+"/readyz", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	ready, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	closeIt(t, ready.Body.Close)
	if ready.StatusCode != http.StatusOK {
		t.Errorf("/readyz answers %d while two sites fail", ready.StatusCode)
	}
	s.indexer.Trouble(false)
	since = s.restartLater(ctx, t, "UPDATE indexer_sites SET wait_until = '2020-01-01T00:00:00.000000Z' WHERE name = 'Busy'")
	if calls := s.called(ctx, t, since, "/busy", "/picky"); calls != 0 {
		t.Errorf("/picky got %d calls, and its 6 hours are not over", calls)
	}
	s.wait(ctx, t, shortPass, "the failure of Busy is over", func(context.Context) error {
		if failure := s.indexerNamed(ctx, t, "Busy").Failure; failure != nil {
			return fmt.Errorf("it shows %+v", failure)
		}
		return nil
	})
	picky := s.indexerNamed(ctx, t, "Picky")
	s.do(ctx, t, http.StatusOK, "indexer-picky-test", http.MethodPost, "/indexers/sites/"+picky.ID+"/test", nil, nil)
	if after := s.indexerNamed(ctx, t, "Picky").Failure; picky.Failure == nil || after != nil {
		t.Errorf("before the test Picky shows %+v, and after it %+v", picky.Failure, after)
	}
}

// checkIndexerSiteOff: a site that is off gets no call, and the others do.
func checkIndexerSiteOff(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	path := "/indexers/sites/" + s.indexerNamed(ctx, t, "Busy").ID
	s.do(ctx, t, http.StatusOK, "indexer-off", http.MethodPut, path+"/enabled", object{"enabled": false}, nil)
	since := s.restartLater(ctx, t)
	status, refused := s.answer(ctx, t, s.api, http.MethodPost, path+"/test", nil)
	if calls := s.called(ctx, t, since, "/newznab", "/busy"); calls != 0 || status != http.StatusConflict || refused.Code != "indexer_site_off" || s.indexerNamed(ctx, t, "Busy").Enabled {
		t.Errorf("the site that is off got %d calls, and its test %d %+v", calls, status, refused)
	}
	began := time.Now()
	s.do(ctx, t, http.StatusOK, "indexer-on", http.MethodPut, path+"/enabled", object{"enabled": true}, nil)
	s.wait(ctx, t, minutePass, "the site gets a call after it went on", func(context.Context) error {
		if !slices.ContainsFunc(s.indexer.Calls("", "/busy"), func(call standin.Call) bool { return call.At.After(began) }) {
			return errors.New("it got none")
		}
		return nil
	})
}

// checkNoCallsWhileOff: IX-1 and its control. The time is 10 minutes with --indexers.
func checkNoCallsWhileOff(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.switchModule(ctx, t, "indexers", false)
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	count := func(path string) int { return len(s.indexer.Calls("", path)) }
	all, saved := count(""), map[string]int{"/newznab": count("/newznab"), "/empty": count("/empty")}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	select {
	case <-time.After(*moduleOff):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got := count("") - all; got != 0 {
		t.Errorf("the sites got %d calls in %s", got, *moduleOff)
	}
	s.switchModule(ctx, t, "indexers", true)
	s.wait(ctx, t, time.Minute, "each site gets a call", func(context.Context) error {
		for path, before := range saved {
			if count(path) == before {
				return fmt.Errorf("%s got none", path)
			}
		}
		return nil
	})
}

// checkIndexerSecrets: IX-11 for the sites. The key is in no record that can be read, no
// log, and no answer. The same search finds the name of the site, and the site got the key.
func checkIndexerSecrets(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.noIndexerKey(ctx, t, "Right again")
}

// noKeyBeside is the same for what the checks of another group leave. A site with this name is
// still stored.
func noKeyBeside(name string) func(context.Context, *testing.T, *site) {
	return func(ctx context.Context, t *testing.T, s *site) {
		t.Helper()
		s.noIndexerKey(ctx, t, name)
	}
}

// noIndexerKey searches all records and files. The name of a stored site is the control.
func (s *site) noIndexerKey(ctx context.Context, t *testing.T, name string) {
	t.Helper()
	if s.indexer.WithKey() == 0 {
		t.Error("no site got the key, so this shows nothing")
	}
	named := false
	for table, content := range s.snapshot(ctx, t) {
		for _, row := range content.Rows {
			for column, value := range row {
				if standin.HasIndexerKey(value) {
					t.Errorf("%s.%s has the key", table, column)
				}
				named = named || strings.Contains(value, name)
			}
		}
	}
	files := 0
	err := filepath.WalkDir(s.evidence, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasSuffix(path, "-calls.json") { // The stand-ins keep what they got.
			return err
		}
		content, err := os.ReadFile(path)
		files++
		if standin.HasIndexerKey(string(content)) {
			t.Errorf("%s has the key", filepath.Base(path))
		}
		return err
	})
	if err != nil || files < 5 || !named {
		t.Errorf("read %d files (%v), and the records name the site: %t", files, err, named)
	}
}
