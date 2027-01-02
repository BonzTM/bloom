package indexer_test

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
)

// refusals are the calls with a session that the site does not know any more.
func (h *harness) refusals() int {
	count := 0
	for _, call := range h.world.all() {
		if call.operation == "refused" {
			count++
		}
	}
	return count
}

func newRotatingHarness(t *testing.T) (*searchHarness, core.IndexerSite) {
	t.Helper()
	h := newSearchHarness(t)
	h.world.rotates = true
	site := h.createAlpha(t)
	h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one")}
	time.Sleep(time.Minute)
	return h, site
}

// A site can change its cookie with each answer, and take only the last one. Every process
// goes on with what the last one got, from the check of the new site on.
func TestSessionGoesFromCallToCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newRotatingHarness(t)
		if h.world.session != 2 {
			t.Fatalf("the check made %d visits, want 2", h.world.session)
		}
		for range 3 {
			if alpha := h.searchAt(t, h.searches, h.process(t))["Alpha"]; alpha.Found != 1 {
				t.Errorf("a search by two processes: %+v", alpha)
			}
		}
		if _, err := h.service.Test(t.Context(), site.ID); err != nil {
			t.Errorf("a test: %v", err)
		}
		time.Sleep(time.Hour)
		if calls := h.watch(t, time.Second); len(calls) != 1 {
			t.Errorf("the regular check made %d calls", len(calls))
		}
		if h.refusals() != 0 || h.world.session != 2+6+2+1 {
			t.Errorf("%d of %d visits had an old session", h.refusals(), h.world.session+h.refusals())
		}
		// What is stored can be read only for this site and its origin.
		sealed := string(h.store.sessions[site.ID][h.store.rows[site.ID].Connection].Sealed)
		if sealed == "" || strings.Contains(sealed, siteKey) {
			t.Errorf("the session is stored as %q", sealed)
		}
	})
}

// A change that does not touch the login keeps the session. Another login begins its own, and
// the one of before is gone.
func TestSessionAfterAChangeOfTheSite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newRotatingHarness(t)
		settings := usualAlpha()
		settings.Values = given("sort", "new")
		changed, err := h.service.Update(t.Context(), site.ID, 1, settings)
		if err != nil || h.refusals() != 0 {
			t.Fatalf("another order: %v after %d refusals", err, h.refusals())
		}
		// No call may change the session while it moves to the new connection.
		if h.store.claimedAtUpdate < 30*time.Second {
			t.Errorf("the change was stored with %s left of a turn, want a turn of its own", h.store.claimedAtUpdate)
		}
		settings.Name, settings.Values = "Renamed", nil
		if changed, err = h.service.Update(t.Context(), site.ID, changed.Revision, settings); err != nil || h.refusals() != 0 {
			t.Fatalf("another name: %v after %d refusals", err, h.refusals())
		}
		if alpha := h.searchAt(t, h.searches)["Renamed"]; alpha.Found != 1 {
			t.Errorf("a search afterwards: %+v", alpha)
		}
		h.world.session = 0 // The operator signed in again with the browser.
		settings.Values = given("apikey", "another-cookie")
		if _, err = h.service.Update(t.Context(), site.ID, changed.Revision, settings); err != nil || h.refusals() != 0 || h.world.session != 2 {
			t.Errorf("another cookie: %v after %d refusals and %d visits", err, h.refusals(), h.world.session)
		}
		if alpha := h.searchAt(t, h.searches)["Renamed"]; alpha.Found != 1 || h.refusals() != 0 {
			t.Errorf("a search with it: %+v", alpha)
		}
	})
}

// A session that cannot be opened, as after another BLOOM_SECRET_KEY, costs nothing but
// itself: the site begins with what the operator entered.
func TestSessionThatCannotBeOpened(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newRotatingHarness(t)
		connection := h.store.rows[site.ID].Connection
		h.store.sessions[site.ID][connection] = core.IndexerSession{Sealed: []byte("of another key"), BeganAt: time.Now()}
		h.world.session = 0
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 {
			t.Errorf("%+v", alpha)
		}
		if !strings.Contains(h.logs.String(), "the session at an indexer site cannot be opened") {
			t.Error("the log does not say so")
		}
	})
}

// The site has forgotten the cookie that it changed, and still takes the one of the operator.
// One look finds that out, and the call is made again. Nothing counts as a failure.
func TestForgottenSessionCostsOneLook(t *testing.T) {
	refused := &core.IndexerError{Operation: "visit", Kind: core.IndexerNeedsCookie}
	for name, forgotten := range map[string]error{"the site refuses": refused, "the site shows an empty list": nil} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, site := newRotatingHarness(t)
				h.world.byCookie, h.world.pastedOnly, h.world.forgotten = true, true, forgotten
				before := len(h.world.all())
				if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.State != core.ReleaseSearchDone || alpha.Found != 1 {
					t.Errorf("%+v", alpha)
				}
				if got := h.operations(before); got != "refused look search" {
					t.Errorf("the site got %q", got)
				}
				if h.store.rows[site.ID].Failure != nil || len(h.store.sessions[site.ID]) != 0 {
					t.Errorf("the site has the failure %+v and %d sessions", h.store.rows[site.ID].Failure, len(h.store.sessions[site.ID]))
				}
				searches := 0
				for _, use := range h.store.uses {
					if use.Kind == core.IndexerUseSearch {
						searches++
					}
				}
				if searches != 1 {
					t.Errorf("one search of a person counts as %d for the daily limit", searches)
				}
			})
		})
	}
}

// When the time of the search is not enough for the second call, the site is busy for this
// search, and the next one works. A refusal soon after a look is no failure either: nobody
// knows yet.
func TestForgottenSessionWithoutTheTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newRotatingHarness(t)
		h.world.byCookie, h.world.pastedOnly, h.world.lookTakes = true, true, 20*time.Second
		h.world.forgotten = &core.IndexerError{Operation: "visit", Kind: core.IndexerNeedsCookie}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.State != core.ReleaseSearchBusy || h.store.rows[site.ID].Failure != nil {
			t.Errorf("the first search: %+v with the failure %+v", alpha, h.store.rows[site.ID].Failure)
		}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 || h.looks() != 1 {
			t.Errorf("the next search: %+v after %d looks", alpha, h.looks())
		}
	})
}

// operations are the calls since the one with this number.
func (h *harness) operations(before int) string {
	calls := h.world.all()[before:]
	made := make([]string, 0, len(calls))
	for _, call := range calls {
		made = append(made, call.operation)
	}
	return strings.Join(made, " ")
}

// Two public definitions have no page for the look. There, the refused call itself is made once
// more with what the operator entered. When that is refused too, the site waits.
func TestForgottenSessionWithoutALook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newRotatingHarness(t)
		h.world.pastedOnly = true
		h.world.forgotten = &core.IndexerError{Operation: "visit", Kind: core.IndexerNeedsCookie}
		before := len(h.world.all())
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 || h.operations(before) != "refused search" || h.store.rows[site.ID].Failure != nil {
			t.Errorf("%+v after %q", alpha, h.operations(before))
		}
		if len(h.store.sessions[site.ID]) != 0 {
			t.Error("the forgotten session is still stored")
		}
		h.world.failures = map[string]error{"https://alpha.test/": h.world.forgotten}
		before = len(h.world.all())
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Reason != "needs_cookie" || h.operations(before) != "search" {
			t.Errorf("with the cookie of the operator refused: %+v after %q", alpha, h.operations(before))
		}
	})
}

// The second call of a check is refused, because the site has changed the cookie in the first
// one and does not take it. The check goes back to what the operator entered, once. It makes no
// other look, because its first call was one.
func TestRefusedSearchOfACheck(t *testing.T) {
	for name, test := range map[string]struct {
		looks bool
		want  string
	}{
		"with a look":    {true, "capabilities refused search"},
		"without a look": {false, "capabilities refused search"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, site := newRotatingHarness(t)
				h.world.byCookie = test.looks
				h.world.forgotten = &core.IndexerError{Operation: "visit", Kind: core.IndexerNeedsCookie}
				before := len(h.world.all())
				h.world.afterCapabilities = func() { h.world.pastedOnly = true }
				if _, err := h.service.Test(t.Context(), site.ID); err != nil {
					t.Errorf("the test: %v", err)
				}
				if got := h.operations(before); got != test.want {
					t.Errorf("the site got %q, want %q", got, test.want)
				}
			})
		})
	}
}

// The look gets "too many calls". That is what the site says now, and it waits as it asked. An
// empty list before it is no success.
func TestLookThatMeetsALimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newCookieHarness(t)
		h.world.refuses = map[string]error{"look": &core.IndexerError{Operation: "login", Kind: core.IndexerLimited, RetryAfter: 2 * time.Hour}}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.State != core.ReleaseSearchFailed || alpha.Reason != "limited" {
			t.Errorf("%+v", alpha)
		}
		for _, row := range h.store.rows {
			if row.Name == "Alpha" && (row.Failure == nil || time.Until(row.Failure.WaitUntil) < 90*time.Minute) {
				t.Errorf("the failure is %+v, want the wait of the site", row.Failure)
			}
		}
	})
}

// A file behind a page needs several calls with the gap before each. Without the time for all
// of them, none is made.
func TestRepeatNeedsTheTimeForAllSteps(t *testing.T) {
	for steps, want := range map[int]string{1: "refused look search", 12: "refused look"} {
		synctest.Test(t, func(t *testing.T) {
			h, _ := newRotatingHarness(t)
			h.world.byCookie, h.world.pastedOnly, h.world.steps = true, true, steps
			h.world.lookTakes = 5 * time.Second
			h.world.forgotten = &core.IndexerError{Operation: "visit", Kind: core.IndexerNeedsCookie}
			before := len(h.world.all())
			if h.searchAt(t, h.searches); h.operations(before) != want {
				t.Errorf("with %d steps the site got %q, want %q", steps, h.operations(before), want)
			}
		})
	}
}

// The operator changes the order of the results, which needs a check, while somebody searches.
// Each call goes on with the cookie of the call before it, whoever made that.
func TestChangeDuringASearch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newRotatingHarness(t)
		defer h.work(t, h.searches)()
		h.world.delay = time.Second
		changed := make(chan error, 1)
		go func() {
			settings := usualAlpha()
			settings.Values = given("sort", "new")
			_, err := h.service.Update(t.Context(), site.ID, 1, settings)
			changed <- err
		}()
		for range 3 {
			time.Sleep(time.Second)
			h.start(t)
		}
		if err := <-changed; err != nil {
			t.Errorf("the change: %v", err)
		}
		time.Sleep(time.Minute)
		if h.searchAt(t, h.process(t)); h.refusals() != 0 {
			t.Errorf("%d visits had an old cookie", h.refusals())
		}
	})
}

// The check of a change fails in its second call. The first one has used the cookie up, so the
// new one must be there for the next call.
func TestFailedChangeKeepsTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newRotatingHarness(t)
		h.world.failures = map[string]error{"https://alpha.test/": &core.IndexerError{Operation: "search", Kind: core.IndexerUnavailable}}
		settings := usualAlpha()
		settings.Values = given("sort", "new")
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); err == nil {
			t.Fatal("the change is stored after a failed check")
		}
		h.world.failures = nil
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 || h.refusals() != 0 {
			t.Errorf("the next search: %+v after %d refusals", alpha, h.refusals())
		}
	})
}

var _ indexer.SiteClient = (*definedSite)(nil)

// A newer definition is tried with the session of the site, which changes with each call. When
// it works, the site goes on with both.
func TestNewerDefinitionGoesOnWithTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newRotatingHarness(t)
		h.world.versions = map[string]versionAnswer{"good": {titles: []string{"one"}}}
		h.publish("2", version("good"))
		h.update(t, time.Minute)
		if update := h.updateOf(site.ID); update.State != core.DefinitionCurrent || update.Version != "2" {
			t.Errorf("the site stands at %+v", update)
		}
		if alpha := h.searchAt(t, h.searches, h.process(t))["Alpha"]; alpha.Found != 1 || h.refusals() != 0 {
			t.Errorf("a search afterwards: %+v, and %d visits had an old session", alpha, h.refusals())
		}
	})
}

// A newer definition looks for the login in the wrong place, so it takes a good session for a
// refused one. That is its own fault. The site keeps the session and its copy.
func TestBrokenDefinitionLeavesTheSessionAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newRotatingHarness(t)
		h.world.versions = map[string]versionAnswer{"bad": {capabilities: refusal(core.IndexerNeedsCookie)}}
		h.publish("2", version("bad"))
		h.update(t, time.Minute)
		if update := h.updateOf(site.ID); update.State != core.DefinitionBroken || update.Reason != "needs_cookie" {
			t.Errorf("the site stands at %+v", update)
		}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 || h.refusals() != 0 || h.store.rows[site.ID].Failure != nil {
			t.Errorf("a search afterwards: %+v, and %d visits had an old session", alpha, h.refusals())
		}
	})
}

// A definition without a page for the look makes a search as its first call. When the site has
// forgotten the changed cookie, that call has the same way back, in a test and in the regular
// check.
func TestFirstCallOfACheckIsRefused(t *testing.T) {
	refused := &core.IndexerError{Operation: "visit", Kind: core.IndexerNeedsCookie}
	for name, test := range map[string]struct {
		check func(t *testing.T, h *searchHarness, site core.IndexerSite)
		want  string
	}{
		"a test": {func(t *testing.T, h *searchHarness, site core.IndexerSite) {
			t.Helper()
			if _, err := h.service.Test(t.Context(), site.ID); err != nil {
				t.Error(err)
			}
		}, "refused capabilities search"},
		"the regular check": {func(t *testing.T, h *searchHarness, _ core.IndexerSite) {
			t.Helper()
			time.Sleep(time.Hour)
			h.watch(t, 10*time.Second)
		}, "refused capabilities"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, site := newRotatingHarness(t)
				h.world.pastedOnly, h.world.forgotten = true, refused
				before := len(h.world.all())
				test.check(t, h, site)
				if got := h.operations(before); got != test.want {
					t.Errorf("the site got %q, want %q", got, test.want)
				}
				if row := h.store.rows[site.ID]; row.Failure != nil {
					t.Errorf("the site has the failure %+v", row.Failure)
				}
			})
		})
	}
}
