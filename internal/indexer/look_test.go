package indexer_test

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
)

// newCookieHarness has the site Alpha, which knows its account by a cookie and finds nothing,
// and the site good next to it.
func newCookieHarness(t *testing.T) *searchHarness {
	t.Helper()
	h := newSearchHarness(t)
	h.world.byCookie = true
	h.createAlpha(t)
	good := usual()
	good.Name, good.Address, good.Protocol = "good", "https://good.test/api", core.IndexerTorznab
	h.create(t, good)
	h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one")}
	time.Sleep(time.Minute)
	return h
}

// A site that refuses the cookie and asks for a wait gets no look and no repeat until then.
func TestRefusedCookieWithAWait(t *testing.T) {
	for name, looks := range map[string]bool{"with a look": true, "without a look": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, site := newRotatingHarness(t)
				h.world.byCookie, h.world.pastedOnly = looks, true
				h.world.forgotten = &core.IndexerError{Operation: "visit", Kind: core.IndexerNeedsCookie, RetryAfter: 2 * time.Hour}
				before := len(h.world.all())
				h.searchAt(t, h.searches)
				if got := h.operations(before); got != "refused" {
					t.Errorf("the site got %q, want one call", got)
				}
				if failure := h.store.rows[site.ID].Failure; failure == nil || time.Until(failure.WaitUntil) < 90*time.Minute || time.Until(failure.WaitUntil) > 2*time.Hour {
					t.Errorf("the failure is %+v, want the wait of the site", failure)
				}
			})
		})
	}
}

func (h *searchHarness) looks() int {
	count := 0
	for _, call := range h.world.all() {
		if call.operation == "look" {
			count++
		}
	}
	return count
}

// searchAt waits for the end of one search by each of these processes at the same time, and
// returns what the first one says about its sites.
func (h *searchHarness) searchAt(t *testing.T, processes ...*indexer.Searches) map[string]core.ReleaseSearchSite {
	t.Helper()
	ids := make([]string, 0, len(processes))
	for _, process := range processes {
		defer h.work(t, process)()
		search, err := process.Start(t.Context(), searcher, anything)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, search.ID)
	}
	time.Sleep(core.ReleaseSearchTime + time.Second)
	synctest.Wait() // A sign-in can go on after the search, so nobody writes while a test reads.
	return h.states(t, ids[0])
}

// An empty list can mean that the site has forgotten the account. Bloom looks once, and two
// processes look once together.
func TestLookAfterAnEmptySearch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newCookieHarness(t)
		for _, step := range []struct {
			name      string
			after     time.Duration
			processes []*indexer.Searches
			looks     int
		}{
			{"two processes at once", 0, []*indexer.Searches{h.searches, h.process(t)}, 1},
			{"the next search", time.Minute, []*indexer.Searches{h.searches}, 1},
			{"almost 15 minutes later", 12 * time.Minute, []*indexer.Searches{h.searches}, 1},
			{"after 15 minutes", 2 * time.Minute, []*indexer.Searches{h.searches}, 2},
		} {
			time.Sleep(step.after)
			state := h.searchAt(t, step.processes...)["Alpha"]
			if state.State != core.ReleaseSearchDone || state.Found != 0 || h.looks() != step.looks {
				t.Errorf("%s: %+v after %d looks, want %d", step.name, state, h.looks(), step.looks)
			}
		}
		// A list with results needs no look.
		h.world.answers["https://alpha.test/"] = found("two")
		time.Sleep(time.Hour)
		if state := h.searchAt(t, h.searches)["Alpha"]; state.Found != 1 || h.looks() != 2 {
			t.Errorf("with results: %+v after %d looks", state, h.looks())
		}
	})
}

// A test of the operator and the regular check have a look in them, so the next empty search
// needs none.
func TestCheckCountsAsALook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newCookieHarness(t)
		var id string
		for _, row := range h.store.rows {
			if row.Name == "Alpha" {
				id = row.ID
			}
		}
		if _, err := h.service.Test(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		if h.searchAt(t, h.searches); h.looks() != 0 {
			t.Errorf("%d looks after a test", h.looks())
		}
		time.Sleep(time.Hour)
		h.watch(t, time.Second)
		if h.searchAt(t, h.searches); h.looks() != 0 {
			t.Errorf("%d looks after the regular check", h.looks())
		}
	})
}

// SD-4: the cookie is old. The site says so after one look and then waits. The other site
// goes on.
func TestSD4OldCookie(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newCookieHarness(t)
		h.world.refuses = map[string]error{"look": &core.IndexerError{Operation: "login", Kind: core.IndexerNeedsCookie}}
		states := h.searchAt(t, h.searches)
		if alpha := states["Alpha"]; alpha.State != core.ReleaseSearchFailed || alpha.Reason != "needs_cookie" || states["good"].Found != 1 {
			t.Errorf("the first search: %+v", states)
		}
		calls := len(h.world.all())
		time.Sleep(5 * time.Hour)
		states = h.searchAt(t, h.searches)
		if alpha := states["Alpha"]; alpha.State != core.ReleaseSearchWaits || alpha.Reason != "needs_cookie" || states["good"].Found != 1 || len(h.world.all()) != calls+1 {
			t.Errorf("five hours later: %+v with %d calls", states, len(h.world.all())-calls)
		}
	})
}

// A look that does not end, or that fails in another way, says nothing about the account. The
// site found nothing, within the time of its search, and no other site waits for that.
func TestLookWithoutAnAnswer(t *testing.T) {
	for name, change := range map[string]func(*world){
		"it does not end": func(w *world) { w.lookTakes = time.Hour },
		"the site is broken": func(w *world) {
			w.refuses = map[string]error{"look": &core.IndexerError{Operation: "login", Kind: core.IndexerUnavailable}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newCookieHarness(t)
				change(h.world)
				defer h.work(t, h.searches)()
				id := h.start(t)
				time.Sleep(5 * time.Second)
				if good := h.states(t, id)["good"]; good.State != core.ReleaseSearchDone {
					t.Errorf("the other site: %+v", good)
				}
				time.Sleep(core.ReleaseSearchTime - 4*time.Second)
				if alpha := h.states(t, id)["Alpha"]; alpha.State != core.ReleaseSearchDone || alpha.Reason != "" {
					t.Errorf("%+v", alpha)
				}
				for _, row := range h.store.rows {
					if row.Failure != nil {
						t.Errorf("%s has the failure %+v", row.Name, row.Failure)
					}
				}
			})
		})
	}
}

// The session ends between a search and the saving of a file, so the site sends its page for
// guests. Only the look tells that from a file that is broken at the site.
func TestLookAfterSomethingElseThanAFile(t *testing.T) {
	for name, test := range map[string]struct {
		look error
		want core.IndexerErrorKind
	}{
		"the cookie is old":      {&core.IndexerError{Operation: "login", Kind: core.IndexerNeedsCookie}, core.IndexerNeedsCookie},
		"the file is broken":     {nil, core.IndexerMalformed},
		"the look does not help": {&core.IndexerError{Operation: "login", Kind: core.IndexerUnavailable}, core.IndexerMalformed},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newCookieHarness(t)
				h.world.answers["https://alpha.test/"] = found("two")
				stop := h.work(t, h.searches)
				id := h.start(t)
				time.Sleep(core.ReleaseSearchTime)
				stop()
				var ref core.ReleaseRef
				for _, release := range h.kept.results[id] {
					if release.SiteName == "Alpha" {
						ref = release.Ref
					}
				}
				h.world.refuses = map[string]error{"fetch": &core.IndexerError{Operation: "fetch", Kind: core.IndexerMalformed}, "look": test.look}
				for range 2 {
					_, err := h.searches.FetchRelease(t.Context(), ref)
					failed, _ := errors.AsType[*core.IndexerError](err)
					if pause, waits := errors.AsType[*core.IndexerPauseError](err); waits && test.want == core.IndexerNeedsCookie && pause.Reason == string(test.want) {
						break // The site waits after the first time.
					}
					if failed == nil || failed.Kind != test.want {
						t.Errorf("%v, want %s", err, test.want)
					}
				}
				if h.looks() != 1 {
					t.Errorf("%d looks for two files, want 1", h.looks())
				}
			})
		})
	}
}

// A site with an API behind a cookie answers a search with its page for guests, which is no
// list. The look tells an old cookie from a site that has changed.
func TestLookAfterSomethingElseThanAList(t *testing.T) {
	for name, test := range map[string]struct {
		look error
		want string
	}{
		"the cookie is old":      {&core.IndexerError{Operation: "login", Kind: core.IndexerNeedsCookie}, "needs_cookie"},
		"the site has changed":   {nil, "malformed"},
		"the look does not help": {&core.IndexerError{Operation: "login", Kind: core.IndexerUnavailable}, "malformed"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newCookieHarness(t)
				h.world.failures = map[string]error{"https://alpha.test/": &core.IndexerError{Operation: "search", Kind: core.IndexerMalformed}}
				h.world.refuses = map[string]error{"look": test.look}
				states := h.searchAt(t, h.searches)
				if alpha := states["Alpha"]; alpha.State != core.ReleaseSearchFailed || alpha.Reason != test.want || states["good"].Found != 1 || h.looks() != 1 {
					t.Errorf("%+v after %d looks, want %s", states, h.looks(), test.want)
				}
			})
		})
	}
	// Another failure leaves no doubt.
	synctest.Test(t, func(t *testing.T) {
		h := newCookieHarness(t)
		h.world.failures = map[string]error{"https://alpha.test/": &core.IndexerError{Operation: "search", Kind: core.IndexerUnavailable}}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Reason != "unavailable" || h.looks() != 0 {
			t.Errorf("%+v after %d looks", alpha, h.looks())
		}
	})
}
