//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// searchChecks run one after the other on the same installation (spec 0004).
var searchChecks = []struct {
	name string
	run  func(context.Context, *testing.T, *searchSite)
}{
	{"different-sites", checkSearchAtDifferentSites},
	{"accounts", checkSearchesOfAccounts},
	{"titles", checkSearchOfTitles},
	{"daily-limit", checkSearchLimit},
	{"save-files", checkSaveFiles},
	{"file-limit", checkFileLimit},
	{"module-off", checkModuleOffDuringSearches},
	{"dead-process", checkSearchOfDeadProcess},
	{"a-day-later", checkSearchADayLater},
	{"secrets", checkSearchSecrets},
}

// searchSite has a second process on the same database, and people who may search.
type searchSite struct {
	*site

	second    *harness.Bloom
	collector *standin.Collector
	ids       map[string]string // of the sites, by name
	people    []string          // names of accounts with only releases.search
}

func TestSearches(t *testing.T) {
	if *older != "" {
		return // TestUpgrade is the one that runs.
	}
	t.Parallel()
	ctx := expect(t, len(searchChecks)*len(strings.Split(*engines, ",")), 12*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSearchSite(ctx, t, engine)
			for _, check := range searchChecks {
				t.Run(check.name, func(t *testing.T) {
					t.Cleanup(func() { record(t, s.evidence) })
					check.run(ctx, t, s)
				})
			}
		})
	}
}

func newSearchSite(ctx context.Context, t *testing.T, engine string) *searchSite {
	t.Helper()
	collector, err := standin.NewCollector(ctx, *address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeIt(t, collector.Close) })
	traces := []string{"BLOOM_OTLP_ENDPOINT=" + strings.TrimPrefix(collector.URL, "http://"), "BLOOM_OTLP_INSECURE=true", "BLOOM_TRACE_SAMPLE_RATIO=1"}
	s := &searchSite{site: newSite(ctx, t, engine, engine+"-searches", *binary, traces...), collector: collector, ids: map[string]string{}}
	s.switchModule(ctx, t, "indexers", true)
	for name, path := range map[string]string{"Three": "/three", "Empty": "/empty", "Broken": "/broken", "Silent": "/silent"} {
		var saved indexerSite
		s.do(ctx, t, http.StatusCreated, "search-site-"+name, http.MethodPost, "/indexers/sites", s.newIndexer(name, "newznab", path+"/api", standin.IndexerKey), &saved)
		s.ids[name] = saved.ID
	}
	var role struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "search-role", http.MethodPost, "/roles", object{"name": "searchers", "permissions": []string{"releases.search"}}, &role)
	for _, name := range []string{"searcher-one", "searcher-two", "searcher-three", "searcher-four"} {
		s.do(ctx, t, http.StatusCreated, "search-"+name, http.MethodPost, "/accounts", object{"username": name, "password": memberPassword, "role_ids": []string{role.ID}}, nil)
		s.people = append(s.people, name)
	}
	if s.second, err = s.bloom.Beside(ctx, s.database); err != nil {
		t.Fatal(err)
	}
	if err := s.second.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.second.Stop(); err != nil {
			t.Error(err)
		}
	})
	time.Sleep(3 * time.Second) // until the second process works for the module
	s.indexer.Trouble(true)
	return s
}

type releaseSearch struct {
	ID       string
	Finished bool
	Found    int
	Sites    []struct {
		Name, State, From, Reason string
		Found                     int
		Until                     time.Time
	}
}

func (r releaseSearch) state(name string) string {
	for _, site := range r.Sites {
		if site.Name == name {
			return strings.TrimSpace(site.From + " " + site.State + " " + site.Reason)
		}
	}
	return ""
}

// person signs in at one of the processes.
func (s *searchSite) person(ctx context.Context, t *testing.T, at *harness.Bloom, name string) *harness.Client {
	t.Helper()
	client, err := at.SignIn(ctx, name, memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func (s *searchSite) search(ctx context.Context, t *testing.T, client *harness.Client) releaseSearch {
	t.Helper()
	var search releaseSearch
	if err := client.Expect(ctx, http.StatusAccepted, "search-start", http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "ubuntu"}, &search); err != nil {
		t.Fatal(err)
	}
	return search
}

func (s *searchSite) look(ctx context.Context, t *testing.T, client *harness.Client, id string) releaseSearch {
	t.Helper()
	var search releaseSearch
	if err := client.Expect(ctx, http.StatusOK, "search", http.MethodGet, "/indexers/searches/"+id, nil, &search); err != nil {
		t.Fatal(err)
	}
	return search
}

// until looks each half second until the search is as wanted, and returns how long that took.
func (s *searchSite) until(ctx context.Context, t *testing.T, client *harness.Client, id, what string, done func(releaseSearch) bool) releaseSearch {
	t.Helper()
	var search releaseSearch
	s.wait(ctx, t, shortPass, what, func(context.Context) error {
		if search = s.look(ctx, t, client, id); !done(search) {
			return fmt.Errorf("the search is %+v", search)
		}
		return nil
	})
	return search
}

// searchCalls are the calls of searches at the site with three results. The light check is none.
func (s *searchSite) searchCalls(since time.Time) []standin.Call {
	return slices.DeleteFunc(s.indexer.Calls("", "/three"), func(call standin.Call) bool {
		return call.At.Before(since) || !strings.Contains(call.Query, "t=search")
	})
}

// onlySites turns every other site off.
func (s *searchSite) onlySites(ctx context.Context, t *testing.T, names ...string) {
	t.Helper()
	for name, id := range s.ids {
		s.do(ctx, t, http.StatusOK, "search-switch-"+name, http.MethodPut, "/indexers/sites/"+id+"/enabled", object{"enabled": slices.Contains(names, name)}, nil)
	}
}

// forgiven ends the waits of all sites, so that each check starts alike.
func (s *searchSite) forgiven(ctx context.Context, t *testing.T) {
	t.Helper()
	if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "UPDATE indexer_sites SET failures = 0, failed_since = NULL, failure_reason = '', wait_until = NULL"); err != nil {
		t.Fatal(err)
	}
}

// checkSearchAtDifferentSites: IX-5 in the API.
func checkSearchAtDifferentSites(ctx context.Context, t *testing.T, s *searchSite) {
	t.Helper()
	person := s.person(ctx, t, s.bloom, s.people[0])
	began := time.Now()
	id := s.search(ctx, t, person).ID
	s.until(ctx, t, person, id, "the good site shows its results", func(search releaseSearch) bool { return search.state("Three") == "site done" && search.Found == 3 })
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the 3 results showed after %s, want 5 seconds", took)
	}
	search := s.until(ctx, t, person, id, "the search is finished", func(search releaseSearch) bool { return search.Finished })
	for name, want := range map[string]string{"Three": "site done", "Empty": "site done", "Broken": "site failed unavailable", "Silent": "site failed timeout"} {
		if got := search.state(name); got != want {
			t.Errorf("%s shows %q, want %q", name, got, want)
		}
	}
	if took := time.Since(began); took > 30*time.Second {
		t.Errorf("the search ended after %s, want 30 seconds", took)
	}
	var page struct {
		Items []struct{ ID, Title string }
	}
	if err := person.Expect(ctx, http.StatusOK, "search-results", http.MethodGet, "/indexers/searches/"+id+"/results", nil, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 3 || page.Items[0].Title != "Release 3" || page.Items[2].Title != "Release 1" {
		t.Errorf("the results are %+v, want the newest first", page.Items)
	}
	for table, content := range s.snapshot(ctx, t) { // IX-11: each link and each ID of the three has the key.
		for _, row := range content.Rows {
			for column, value := range row {
				if standin.HasIndexerKey(value) {
					t.Errorf("%s.%s has the key", table, column)
				}
			}
		}
	}
	s.forgiven(ctx, t)
}

// checkSearchesOfAccounts: a member may not search, and nobody sees the search of another.
func checkSearchesOfAccounts(ctx context.Context, t *testing.T, s *searchSite) {
	t.Helper()
	s.onlySites(ctx, t, "Three")
	before := len(s.searchCalls(time.Time{}))
	if status, refused := s.answer(ctx, t, s.member, http.MethodPost, "/indexers/searches", object{"kind": "text", "text": "x"}); status != http.StatusForbidden || len(s.searchCalls(time.Time{})) != before {
		t.Errorf("a member searches: %d %+v", status, refused)
	}
	id := s.search(ctx, t, s.person(ctx, t, s.bloom, s.people[0])).ID
	for _, path := range []string{"/indexers/searches/" + id, "/indexers/searches/" + id + "/results"} {
		if status, refused := s.answer(ctx, t, s.api, http.MethodGet, path, nil); status != http.StatusNotFound || refused.Code != "not_found" {
			t.Errorf("the owner reads the search of somebody else: %d %+v", status, refused)
		}
	}
}

// checkSearchOfTitles: IX-13. The IDs come from the details of a title, as the page reads them.
// One site can search by ID, and one cannot.
func checkSearchOfTitles(ctx context.Context, t *testing.T, s *searchSite) {
	t.Helper()
	var ids indexerSite
	s.do(ctx, t, http.StatusCreated, "search-site-IDs", http.MethodPost, "/indexers/sites", s.newIndexer("IDs", "torznab", "/ids/api", standin.IndexerKey), &ids)
	s.ids["IDs"] = ids.ID
	s.onlySites(ctx, t, "Three", "IDs")
	var series struct {
		Title   string
		Year    int
		Details struct {
			TVDBID string `json:"tvdb_id"`
		}
	}
	s.do(ctx, t, http.StatusOK, "search-series", http.MethodGet, "/metadata/series/8001", nil, &series)
	for _, test := range []struct {
		query        object
		byID, byName map[string]string
	}{
		{
			object{"kind": "movie", "text": "Title 7001", "year": 2020, "imdb_id": "tt0007001", "tmdb_id": "7001"},
			map[string]string{"t": "movie", "tmdbid": "7001", "cat": "2000"},
			map[string]string{"t": "search", "q": "Title 7001 2020", "cat": "2000"},
		},
		{
			object{"kind": "series", "text": series.Title, "year": series.Year, "tmdb_id": "8001", "tvdb_id": series.Details.TVDBID, "season": 1, "episode": 2},
			map[string]string{"t": "tvsearch", "tvdbid": "98001", "season": "1", "ep": "2", "cat": "5000"},
			map[string]string{"t": "search", "q": "Title 8001 S01E02", "cat": "5000"},
		},
	} {
		began, person := time.Now(), s.person(ctx, t, s.bloom, s.people[0])
		var search releaseSearch
		if err := person.Expect(ctx, http.StatusAccepted, "search-title", http.MethodPost, "/indexers/searches", test.query, &search); err != nil {
			t.Fatal(err)
		}
		s.until(ctx, t, person, search.ID, "both sites answered", func(search releaseSearch) bool { return search.Found == 4 })
		for path, want := range map[string]map[string]string{"/ids": test.byID, "/three": test.byName} {
			calls := slices.DeleteFunc(s.indexer.Calls("", path), func(call standin.Call) bool { return call.At.Before(began) })
			if len(calls) != 1 || !maps.Equal(wanted(t, calls[0].Query), want) {
				t.Errorf("%v at %s: the calls are %+v, want %v", test.query, path, calls, want)
			}
		}
	}
	s.onlySites(ctx, t, "Three")
}

// wanted is what a call asks for, without what each call has.
func wanted(t *testing.T, query string) map[string]string {
	t.Helper()
	values, err := url.ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	left := map[string]string{}
	for name := range values {
		if !slices.Contains([]string{"apikey", "limit", "extended"}, name) {
			left[name] = values.Get(name)
		}
	}
	return left
}

// checkSearchLimit: IX-7 for searches, with ten at once in two processes.
func checkSearchLimit(ctx context.Context, t *testing.T, s *searchSite) {
	t.Helper()
	change := s.newIndexer("Three", "newznab", "/three/api", "")
	change["searches_per_day"], change["revision"] = 5, 1
	s.do(ctx, t, http.StatusOK, "search-limit", http.MethodPut, "/indexers/sites/"+s.ids["Three"], change, nil)
	if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "DELETE FROM indexer_site_uses"); err != nil { // those of the checks before
		t.Fatal(err)
	}
	began := time.Now()
	type started struct {
		client *harness.Client
		id     string
	}
	searches := make([]started, 0, 10)
	for index := range 10 {
		process := []*harness.Bloom{s.bloom, s.second}[index%2]
		client := s.person(ctx, t, process, s.people[index%4])
		searches = append(searches, started{client, s.search(ctx, t, client).ID})
	}
	states := map[string]int{}
	for _, one := range searches {
		search := s.until(ctx, t, one.client, one.id, "a search is finished", func(search releaseSearch) bool { return search.Finished })
		states[search.state("Three")]++
		if until := search.Sites[0].Until; search.state("Three") == "bloom daily_limit" && until.Sub(began).Round(time.Hour) != 24*time.Hour {
			t.Errorf("the limit ends at %s", until)
		}
	}
	calls := s.searchCalls(began)
	if len(calls) != 5 || states["site done"] != 5 || states["bloom daily_limit"] != 5 {
		t.Errorf("10 searches made %d calls, and ended as %v", len(calls), states)
	}
	for index := 1; index < len(calls); index++ {
		if gap := calls[index].At.Sub(calls[index-1].At); gap < 1900*time.Millisecond { // the stand-in and Bloom note different moments
			t.Errorf("call %d came %s after the one before", index, gap)
		}
	}
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	person := s.person(ctx, t, s.bloom, s.people[0])
	search := s.until(ctx, t, person, s.search(ctx, t, person).ID, "a search after the restart", func(search releaseSearch) bool { return search.Finished })
	if got := search.state("Three"); got != "bloom daily_limit" || len(s.searchCalls(began)) != 5 {
		t.Errorf("after a restart the site shows %q", got)
	}
	change["searches_per_day"], change["revision"] = nil, 2
	s.do(ctx, t, http.StatusOK, "search-no-limit", http.MethodPut, "/indexers/sites/"+s.ids["Three"], change, nil)
}

// checkModuleOffDuringSearches: IX-2.
func checkModuleOffDuringSearches(ctx context.Context, t *testing.T, s *searchSite) {
	t.Helper()
	s.addPicky(ctx, t)
	s.onlySites(ctx, t, "Three", "Silent", "Picky")
	s.forgiven(ctx, t)
	s.limitThree(ctx, t, "2") // Each of the two searches uses one.
	ids := map[*harness.Bloom]string{}
	for _, process := range []*harness.Bloom{s.bloom, s.second} {
		person := s.person(ctx, t, process, s.people[1])
		ids[process] = s.search(ctx, t, person).ID
		s.until(ctx, t, person, ids[process], "the good site is done", func(search releaseSearch) bool { return search.state("Three") == "site done" })
	}
	s.switchModule(ctx, t, "indexers", false)
	answered := time.Now()
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	before := s.snapshot(ctx, t)
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Second)
	if calls := slices.DeleteFunc(s.indexer.Calls("", ""), func(call standin.Call) bool { return call.At.Before(answered) }); len(calls) != 0 {
		t.Errorf("the sites got %d calls after the off", len(calls))
	}
	on := time.Now() // The switch takes some seconds, and a search could run again in them.
	s.switchModule(ctx, t, "indexers", true)
	person := s.person(ctx, t, s.bloom, s.people[1])
	for _, id := range ids {
		// A process that stops stores the end of its search first, so nobody waits for the 40 seconds.
		if search := s.look(ctx, t, person, id); search.state("Three") != "site done" || search.state("Silent") != "bloom stopped" || search.Found != 3 {
			t.Errorf("after the on the search is %+v", search)
		}
	}
	time.Sleep(5 * time.Second)
	if calls := len(s.searchCalls(on)); calls != 0 {
		t.Errorf("the searches ran again with %d calls", calls)
	}
	keptLimitsAndWaits(t, before, s.snapshot(ctx, t))
	s.onlySites(ctx, t, "Three", "Picky")
	search := s.until(ctx, t, person, s.search(ctx, t, person).ID, "a search after the on", func(search releaseSearch) bool { return search.Finished })
	if three, picky := search.state("Three"), search.state("Picky"); three != "bloom daily_limit" || picky != "bloom waits unauthorized" {
		t.Errorf("after the on, Three shows %q and Picky %q, want the limit and the wait of before", three, picky)
	}
	s.limitThree(ctx, t, "NULL")
	s.onlySites(ctx, t, "Three", "Silent")
}

// addPicky adds a site that then refuses its key, so it waits for 6 hours.
func (s *searchSite) addPicky(ctx context.Context, t *testing.T) {
	t.Helper()
	s.indexer.Trouble(false)
	defer s.indexer.Trouble(true)
	var saved indexerSite
	s.do(ctx, t, http.StatusCreated, "search-site-Picky", http.MethodPost, "/indexers/sites", s.newIndexer("Picky", "newznab", "/picky/api", standin.IndexerKey), &saved)
	s.ids["Picky"] = saved.ID
}

// limitThree sets the limit of searches, with nothing used yet.
func (s *searchSite) limitThree(ctx context.Context, t *testing.T, limit string) {
	t.Helper()
	for _, statement := range []string{"DELETE FROM indexer_site_uses", "UPDATE indexer_sites SET searches_per_day = " + limit + " WHERE name = 'Three'"} {
		if _, err := records.Exec(ctx, s.database.Driver, s.database.DSN, statement); err != nil {
			t.Fatal(err)
		}
	}
}

// keptLimitsAndWaits: IX-2. The off and the restart changed no limit, no use, and no wait.
func keptLimitsAndWaits(t *testing.T, before, after records.Snapshot) {
	t.Helper()
	if uses := before["indexer_site_uses"].Rows; len(uses) < 3 {
		t.Errorf("%d uses were stored before, want some at each site", len(uses))
	}
	for _, use := range before["indexer_site_uses"].Rows {
		if kept := find(after["indexer_site_uses"], "id", use["id"]); !maps.Equal(kept, use) {
			t.Errorf("the use %v is now %v", use, kept)
		}
	}
	for site, columns := range map[string][]string{"Three": {"searches_per_day"}, "Picky": {"failures", "failed_since", "failure_reason", "wait_until"}} {
		was, now := find(before["indexer_sites"], "name", site), find(after["indexer_sites"], "name", site)
		for _, column := range columns {
			if was[column] == "NULL" || was[column] == "" || was[column] != now[column] {
				t.Errorf("%s of %s was %s, and is now %s", column, site, was[column], now[column])
			}
		}
	}
}

// checkSearchOfDeadProcess: the other process says that the search stopped.
func checkSearchOfDeadProcess(ctx context.Context, t *testing.T, s *searchSite) {
	t.Helper()
	s.forgiven(ctx, t)
	id := s.search(ctx, t, s.person(ctx, t, s.second, s.people[2])).ID
	if err := s.second.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := s.second.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	person := s.person(ctx, t, s.bloom, s.people[2])
	if got := s.look(ctx, t, person, id).state("Silent"); got != "bloom searching" {
		t.Errorf("before the end of its time the site shows %q", got)
	}
	began := time.Now()
	s.wait(ctx, t, minutePass, "the search stopped", func(context.Context) error {
		if search := s.look(ctx, t, person, id); search.state("Silent") != "bloom stopped" {
			return fmt.Errorf("it is %+v", search)
		}
		return nil
	})
	if took := time.Since(began); took > 42*time.Second {
		t.Errorf("it stopped after %s", took)
	}
}

// checkSearchADayLater: the results are gone, and Bloom says why.
func checkSearchADayLater(ctx context.Context, t *testing.T, s *searchSite) {
	t.Helper()
	s.onlySites(ctx, t, "Three")
	person := s.person(ctx, t, s.bloom, s.people[3])
	id := s.search(ctx, t, person).ID
	s.until(ctx, t, person, id, "the search is finished", func(search releaseSearch) bool { return search.Finished })
	yesterday := time.Now().Add(-25 * time.Hour).UTC().Format("2006-01-02T15:04:05.000000Z")
	if changed, err := records.Exec(ctx, s.database.Driver, s.database.DSN, "UPDATE release_searches SET created_at = '"+yesterday+"' WHERE id = '"+id+"'"); err != nil || changed != 1 {
		t.Fatalf("moved %d searches, %v", changed, err)
	}
	if status, refused := s.answer(ctx, t, person, http.MethodGet, "/indexers/searches/"+id, nil); status != http.StatusGone || refused.Code != "search_expired" {
		t.Errorf("a day later: %d %+v", status, refused)
	}
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	s.wait(ctx, t, shortPass, "the old results are removed", func(ctx context.Context) error {
		now := s.snapshot(ctx, t)
		if left, search := find(now["release_results"], "search_id", id), find(now["release_searches"], "id", id); left != nil || search == nil || text(search["query"]) != "{}" {
			return fmt.Errorf("a result is %v, and the search %v", left, search)
		}
		return nil
	})
}
