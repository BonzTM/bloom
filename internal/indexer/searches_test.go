package indexer_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
)

const searcher = "00000000-0000-4000-8000-00000000000a"

type searchHarness struct {
	*harness

	searches *indexer.Searches
	kept     *memorySearches
}

// newSearchHarness has the sites by the name of their host, such as https://good.test/api.
func newSearchHarness(t *testing.T, sites ...string) *searchHarness {
	t.Helper()
	h := &searchHarness{harness: newHarness(t), kept: &memorySearches{searches: map[string]core.ReleaseSearch{}, results: map[string]map[int]core.StoredRelease{}}}
	h.searches = h.process(t)
	for _, name := range sites {
		settings := usual()
		settings.Name, settings.Address = name, "https://"+name+".test/api"
		h.create(t, settings)
	}
	time.Sleep(time.Minute)
	return h
}

// process is one more process of Bloom on the same database.
func (h *searchHarness) process(t *testing.T) *indexer.Searches {
	t.Helper()
	searches, err := indexer.NewSearches(h.service, h.kept, func(parts ...string) string { return "print of " + strings.Join(parts, " ") })
	if err != nil {
		t.Fatal(err)
	}
	return searches
}

// work runs the worker until the returned function ends it.
func (h *searchHarness) work(t *testing.T, searches *indexer.Searches) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- searches.Run(ctx) }()
	return func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}
}

func (h *searchHarness) start(t *testing.T) string {
	t.Helper()
	search, err := h.searches.Start(t.Context(), searcher, anything)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return search.ID
}

func (h *searchHarness) states(t *testing.T, id string) map[string]core.ReleaseSearchSite {
	t.Helper()
	search, err := h.searches.Get(t.Context(), searcher, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	states := make(map[string]core.ReleaseSearchSite, len(search.Sites))
	for _, site := range search.Sites {
		states[site.SiteName] = site
	}
	return states
}

func found(titles ...string) core.IndexerResults {
	results := core.IndexerResults{Skipped: map[core.IndexerSkip]int{core.IndexerSkipLink: 1}}
	for _, title := range titles {
		results.Releases = append(results.Releases, core.IndexerRelease{
			Title: title, ID: core.NewSecretText("id?key=" + siteKey), Link: core.NewSecretText("https://files.test/" + title + "?key=" + siteKey),
		})
	}
	return results
}

// IX-5: 3 results, none, a failure, and no answer. A fifth site is off, and a sixth has
// reached its limit.
func TestASearchAtDifferentSites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good", "empty", "broken", "silent", "off", "full")
		h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one", "two", "three"), "https://full.test/api": found("x")}
		h.world.failures = map[string]error{"https://broken.test/api": &core.IndexerError{Operation: "search", Kind: core.IndexerUnavailable}}
		h.world.delays = map[string]time.Duration{"https://silent.test/api": time.Hour}
		limit := 1
		for _, row := range h.store.rows {
			if row.Name == "off" {
				if _, err := h.service.Switch(t.Context(), row.ID, false); err != nil {
					t.Fatal(err)
				}
			}
			if row.Name == "full" {
				row.SearchesPerDay = &limit
				h.store.rows[row.ID] = row
				h.store.uses = append(h.store.uses, core.IndexerUse{SiteID: row.ID, Kind: core.IndexerUseSearch, At: time.Now()})
			}
		}
		defer h.work(t, h.searches)()
		id := h.start(t)
		time.Sleep(5 * time.Second)
		states := h.states(t, id)
		if good := states["good"]; good.State != core.ReleaseSearchDone || good.Found != 3 || good.Skipped[core.IndexerSkipLink] != 1 {
			t.Errorf("after 5 seconds the good site has %+v", good)
		}
		if states["silent"].State != core.ReleaseSearchRunning {
			t.Errorf("the silent site is %+v", states["silent"])
		}
		time.Sleep(24 * time.Second) // The page needs a second to see the end, so the 30 of the spec are over.
		states = h.states(t, id)
		for name, want := range map[string]core.ReleaseSearchSite{
			"empty": {State: core.ReleaseSearchDone}, "broken": {State: core.ReleaseSearchFailed, Reason: "unavailable"},
			"silent": {State: core.ReleaseSearchFailed, Reason: "timeout"}, "full": {State: core.ReleaseSearchLimit},
		} {
			if got := states[name]; got.State != want.State || got.Reason != want.Reason || got.Found != 0 || (want.State == core.ReleaseSearchLimit) != (got.Until != nil) {
				t.Errorf("the site %s is %+v, want %s %s", name, got, want.State, want.Reason)
			}
		}
		if _, shown := states["off"]; shown || len(states) != 5 {
			t.Errorf("%d sites are in the search, want the 5 that are on", len(states))
		}
		releases, err := h.searches.List(t.Context(), searcher, id, nil, 100)
		if err != nil || len(releases) != 3 {
			t.Fatalf("List = %d releases, %v", len(releases), err)
		}
		for _, release := range releases {
			if text := release.Ref.Sealed.Reveal() + release.Fingerprint + release.Title; strings.Contains(text, siteKey) {
				t.Errorf("the key shows in %+v", release)
			}
		}
	})
}

// IX-2: the module goes off while a site has not answered. The search keeps its results, and
// does not run again when the module goes on.
func TestTheModuleGoesOffDuringASearch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good", "silent")
		h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one")}
		h.world.delays = map[string]time.Duration{"https://silent.test/api": time.Hour}
		stop := h.work(t, h.searches)
		id := h.start(t)
		time.Sleep(3 * time.Second)
		h.gate.set(true)
		stop()
		calls := len(h.world.all())
		if states := h.states(t, id); states["good"].State != core.ReleaseSearchDone || states["silent"].State != core.ReleaseSearchStopped {
			t.Errorf("after the off: %+v", states)
		}
		h.gate.set(false)
		defer h.work(t, h.searches)()
		time.Sleep(10 * time.Minute)
		if again := len(h.world.all()) - calls; again != 0 {
			t.Errorf("the search made %d calls after the on", again)
		}
	})
}

// Bloom is killed during a search. Another process still answers for it.
func TestASearchOfADeadProcess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "silent")
		h.world.delays = map[string]time.Duration{"https://silent.test/api": 20 * time.Second}
		id := h.start(t) // No worker takes it, as in a process that dies at once.
		search := h.kept.searches[id]
		for index := range search.Sites {
			search.Sites[index].State = core.ReleaseSearchRunning
		}
		other := h.process(t)
		stop := h.work(t, other)
		defer stop()
		h.searches = other
		if state := h.states(t, id)["silent"].State; state != core.ReleaseSearchRunning {
			t.Errorf("before its time is over the site is %s", state)
		}
		time.Sleep(time.Minute)
		if state := h.states(t, id)["silent"].State; state != core.ReleaseSearchStopped {
			t.Errorf("after its time the site is %s", state)
		}
	})
}

// A person sees only their own searches, and runs three at once.
func TestSearchesOfAccounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "silent")
		h.world.delays = map[string]time.Duration{"https://silent.test/api": 20 * time.Second}
		defer h.work(t, h.searches)()
		id := h.start(t)
		if _, err := h.searches.Get(t.Context(), "somebody else", id); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("the search of somebody else: %v", err)
		}
		if _, err := h.searches.List(t.Context(), "somebody else", id, nil, 10); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("the results of somebody else: %v", err)
		}
		h.start(t)
		h.start(t)
		if _, err := h.searches.Start(t.Context(), searcher, anything); !errors.Is(err, core.ErrTooManyReleaseSearches) {
			t.Errorf("a fourth search: %v", err)
		}
		if _, err := h.searches.Start(t.Context(), "somebody else", anything); err != nil {
			t.Errorf("a search of somebody else: %v", err)
		}
		time.Sleep(time.Minute)
		h.start(t)
	})
}

// A result is usable for a day, and known for a week.
func TestTheEndOfAResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good")
		h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one")}
		defer h.work(t, h.searches)()
		id := h.start(t)
		time.Sleep(time.Minute)
		release := core.ReleaseID(id, 0)
		if got, err := h.searches.FindRelease(t.Context(), searcher, release); err != nil || got.Title != "one" || got.AccountID != searcher || got.Ref.Sealed.Reveal() == "" {
			t.Errorf("FindRelease = %+v, %v", got, err)
		}
		time.Sleep(24 * time.Hour)
		_, getErr := h.searches.Get(t.Context(), searcher, id)
		if _, err := h.searches.FindRelease(t.Context(), searcher, release); !errors.Is(err, core.ErrReleaseExpired) || !errors.Is(getErr, core.ErrReleaseExpired) {
			t.Errorf("after a day: %v and %v", err, getErr)
		}
		if _, err := h.searches.FindRelease(t.Context(), "somebody else", release); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("the expired result of somebody else: %v", err)
		}
		time.Sleep(time.Hour)
		if left, err := h.kept.ListReleases(t.Context(), id, nil, 10); err != nil || len(left) != 0 {
			t.Errorf("%d results are still stored, %v", len(left), err)
		}
		time.Sleep(6 * 24 * time.Hour)
		for _, unknown := range []string{release, "nonsense", id, id + ".x"} {
			if _, err := h.searches.FindRelease(t.Context(), searcher, unknown); !errors.Is(err, core.ErrNotFound) {
				t.Errorf("after a week, %q: %v", unknown, err)
			}
		}
	})
}

// A search without any site, and one in the moment in which the module goes off.
func TestASearchThatCannotRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t)
		if states := h.states(t, h.start(t)); len(states) != 0 {
			t.Errorf("without a site: %+v", states)
		}
		h.create(t, usual())
		if state := h.states(t, h.start(t))["Site"].State; state != core.ReleaseSearchStopped {
			t.Errorf("without a worker the site is %q", state)
		}
	})
}

// A result of a search from a title page knows its title, also in a download that uses it.
func TestAResultKnowsTheTitleOfItsSearch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good")
		h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one")}
		defer h.work(t, h.searches)()
		search, err := h.searches.Start(t.Context(), searcher, core.ReleaseQuery{Kind: core.ReleaseMovie, Text: "Hackers", Year: 1995, TMDBID: "10428"})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
		release, err := h.searches.FindRelease(t.Context(), searcher, core.ReleaseID(search.ID, 0))
		want := core.WantedTitle{Kind: core.MediaKindMovie, TMDBID: 10428, Name: "Hackers", Year: 1995}
		if err != nil || release.Wanted != want || release.Title != "one" {
			t.Errorf("FindRelease = %q for %+v, %v, want %+v", release.Title, release.Wanted, err, want)
		}
	})
}
