package indexer_test

import (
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
