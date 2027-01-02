package indexer_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/indexer/helper"
	"github.com/BonzTM/bloom/internal/indexer/own"
	"github.com/BonzTM/bloom/internal/outbound"
)

// botChecks is the bot check before each site with a definition, and the helper of the
// operator, which passes it.
type botChecks struct {
	mu sync.Mutex
	// standing says that the check is there. browser is the one that it lets through.
	standing bool
	browser  string
	// off and failure are of the helper, which takes this long for a page.
	off     bool
	failure error
	takes   time.Duration
	// useless makes the check stay after a pass.
	useless bool
	asked   []helper.Check
	atOnce  int
	most    int
}

func (b *botChecks) stands() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.standing
}

func (b *botChecks) set(change func(*botChecks)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	change(b)
}

func (b *botChecks) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.asked)
}

func (b *botChecks) Works(context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.off {
		return core.ErrNotFound
	}
	return b.failure
}

func (b *botChecks) Pass(ctx context.Context, check helper.Check) (outbound.Pass, time.Time, error) {
	b.mu.Lock()
	if b.off {
		b.mu.Unlock()
		return outbound.Pass{}, time.Time{}, core.ErrNotFound
	}
	b.asked = append(b.asked, check)
	b.atOnce++
	b.most = max(b.most, b.atOnce)
	failure, takes, number := b.failure, b.takes, len(b.asked)
	b.mu.Unlock()
	defer b.set(func(b *botChecks) { b.atOnce-- })
	select {
	case <-time.After(takes):
	case <-ctx.Done():
		return outbound.Pass{}, time.Time{}, ctx.Err()
	}
	if failure != nil {
		return outbound.Pass{}, time.Time{}, failure
	}
	browser := fmt.Sprint("browser ", number)
	b.set(func(b *botChecks) {
		if !b.useless {
			b.browser = browser
		}
	})
	cookie := outbound.Cookie{Name: "cf_clearance", Value: fmt.Sprint("proof-0123456789-", number), Path: "/"}
	return outbound.Pass{Cookies: []outbound.Cookie{cookie}, Browser: browser}, time.Now().Add(30 * time.Minute), nil
}

// meetCheck is what the real client does for each of its calls.
func (s *fakeSite) meetCheck(ctx context.Context, operation string) error {
	var pass outbound.Pass
	if s.passes != nil {
		pass = s.passes.Open(ctx)
	}
	checks := &s.world.checks
	checks.mu.Lock()
	passed := !checks.standing || pass.Browser != "" && pass.Browser == checks.browser
	checks.mu.Unlock()
	if passed {
		return nil
	}
	s.world.mu.Lock()
	s.world.calls = append(s.world.calls, siteCall{s.address, s.key, operation + " checked", time.Now(), s.hosts, time.Now()})
	s.world.mu.Unlock()
	if s.passes != nil {
		s.passes.Drop(ctx)
	}
	return &core.IndexerError{Operation: operation, Kind: core.IndexerNeedsHelper}
}

// passing runs the worker for the passes of a process.
func passing(t *testing.T, service *indexer.Service) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- service.RunPasses(ctx) }()
	return func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("RunPasses: %v", err)
		}
	}
}

// newCheckedHarness has the site Alpha with the helper, and the site good next to it. The check
// is there from now on.
func newCheckedHarness(t *testing.T) (*searchHarness, core.IndexerSite) {
	t.Helper()
	h := newSearchHarness(t)
	h.world.speaks = core.IndexerTorznab
	site := h.create(t, withHelper(usualAlpha()))
	good := usual()
	good.Name, good.Address, good.Protocol = "good", "https://good.test/api", core.IndexerTorznab
	h.create(t, good)
	h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one"), "https://good.test/api": found("one")}
	h.world.checks.set(func(b *botChecks) { b.standing, b.takes = true, 10*time.Second })
	time.Sleep(time.Hour)
	return h, site
}

func withHelper(settings indexer.Settings) indexer.Settings {
	use := true
	settings.UseHelper = &use
	return settings
}

func describe(site core.ReleaseSearchSite) string {
	return strings.TrimSpace(string(site.State) + " " + site.Reason)
}

// SD-9: the helper gets a call only after the check showed, and only for a site that uses it.
// Its pass is good for the next searches too, also by another process and after a restart.
func TestSD9SearchBehindABotCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newCheckedHarness(t)
		if asked := h.world.checks.count(); asked != 0 {
			t.Fatalf("the helper got %d calls before the check showed", asked)
		}
		defer passing(t, h.service)()
		limit := 1
		row := h.store.rows[site.ID]
		row.SearchesPerDay = &limit
		h.store.rows[site.ID] = row
		before := len(h.world.all())
		sites := h.searchAt(t, h.searches)
		if describe(sites["Alpha"]) != "done" || sites["Alpha"].Found != 1 || describe(sites["good"]) != "done" {
			t.Fatalf("the search says %+v", sites)
		}
		var operations []string
		for _, call := range h.world.all()[before:] {
			if call.address == "https://alpha.test/" {
				operations = append(operations, call.operation)
			}
		}
		if got := strings.Join(operations, ", "); got != "search checked, search" || h.world.checks.count() != 1 {
			t.Errorf("the site got %q, and the helper %d calls", got, h.world.checks.count())
		}
		if check := h.world.checks.asked[0]; check.Home != "https://alpha.test/" || check.Page != "https://alpha.test/page" || !check.HoldsSecret("x?apikey="+siteKey+" sort=big") || check.HoldsSecret("x") {
			t.Errorf("the helper was asked for %+v", check)
		}
		if uses := h.uses(core.IndexerUseSearch); uses != 1+1 {
			t.Errorf("%d searches count, want one at each site", uses)
		}
		stored := h.store.passes[site.ID]
		if len(stored.Sealed) == 0 || strings.Contains(string(stored.Sealed), "proof") || strings.Contains(h.logs.String(), "proof") {
			t.Errorf("the stored pass is %q", stored.Sealed)
		}

		row = h.store.rows[site.ID]
		row.SearchesPerDay = nil
		h.store.rows[site.ID] = row
		service, searches := h.restarted(t)
		defer passing(t, service)()
		if sites = h.searchAt(t, searches); describe(sites["Alpha"]) != "done" || h.world.checks.count() != 1 {
			t.Errorf("after a restart: %+v with %d calls of the helper", sites["Alpha"], h.world.checks.count())
		}
		time.Sleep(time.Hour) // The pass is over.
		if sites = h.searchAt(t, h.searches); describe(sites["Alpha"]) != "done" || h.world.checks.count() != 2 {
			t.Errorf("after its end: %+v with %d calls of the helper", sites["Alpha"], h.world.checks.count())
		}
	})
}

// SD-9: what a site says when the helper is off, not chosen, away, or fails, and for how long
// it waits. The site next to it works each time.
func TestSD9WithoutAPass(t *testing.T) {
	for name, test := range map[string]struct {
		change  func(*botChecks)
		without bool
		want    string
		asked   int
		waits   time.Duration
	}{
		"off":             {func(b *botChecks) { b.off = true }, false, "failed needs_helper", 0, 5 * time.Minute},
		"not chosen":      {func(*botChecks) {}, true, "failed needs_helper", 0, 5 * time.Minute},
		"away":            {func(b *botChecks) { b.failure = &core.IndexerHelperError{Reason: core.HelperUnreachable} }, false, "failed helper_unreachable", 1, time.Minute},
		"failed":          {func(b *botChecks) { b.failure = &core.IndexerHelperError{Reason: core.HelperFailed} }, false, "failed helper_failed", 1, 5 * time.Minute},
		"no helper there": {func(b *botChecks) { b.failure = &core.IndexerHelperError{Reason: core.HelperOther} }, false, "failed helper_failed", 1, 5 * time.Minute},
		"the check stays": {func(b *botChecks) { b.useless = true }, false, "failed bot_check_stays", 1, 5 * time.Minute},
		"a slow helper":   {func(b *botChecks) { b.takes = 27 * time.Second }, false, "busy bot_check_running", 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, site := newCheckedHarness(t)
				defer passing(t, h.service)()
				h.world.checks.set(test.change)
				if test.without {
					settings, no := usualAlpha(), false
					settings.DefinitionID, settings.Values, settings.UseHelper = "", nil, &no
					if _, err := h.service.Update(t.Context(), site.ID, site.Revision, settings); err != nil {
						t.Fatal(err)
					}
				}
				sites := h.searchAt(t, h.searches)
				if describe(sites["Alpha"]) != test.want || describe(sites["good"]) != "done" || h.world.checks.count() != test.asked {
					t.Errorf("the search says %+v with %d calls of the helper, want %q and %d", sites, h.world.checks.count(), test.want, test.asked)
				}
				if test.waits == 0 {
					h.world.checks.set(func(b *botChecks) { b.takes = time.Second })
					time.Sleep(10 * time.Second)
					if sites = h.searchAt(t, h.searches); describe(sites["Alpha"]) != "done" || h.world.checks.count() != 1 || h.failure(t, site.ID).Count != 0 {
						t.Errorf("the next search: %+v with %d calls of the helper", sites["Alpha"], h.world.checks.count())
					}
					return
				}
				time.Sleep(2 * time.Minute)
				h.searchAt(t, h.searches) // The second failure in a row.
				if failure := h.failure(t, site.ID); failure.Count != 2 || time.Until(failure.WaitUntil).Round(time.Minute) != test.waits {
					t.Errorf("after the second failure: %+v, want a wait of %s", failure, test.waits)
				}
			})
		})
	}
}

// A pass that is of no use is no reason to open the page again and again.
func TestSD9CheckThatStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newCheckedHarness(t)
		defer passing(t, h.service)()
		h.world.checks.set(func(b *botChecks) { b.useless, b.takes = true, time.Second })
		for range 3 { // A person who tests it again and again.
			if _, err := h.service.Test(t.Context(), site.ID); kindOfError(err) != core.IndexerCheckStays {
				t.Errorf("the test: %v", err)
			}
		}
		if asked := h.world.checks.count(); asked != 3 {
			t.Errorf("the helper got %d calls, want one for each test", asked)
		}
	})
}

func kindOfError(err error) core.IndexerErrorKind {
	if failed, ok := errors.AsType[*core.IndexerError](err); ok {
		return failed.Kind
	}
	return ""
}

// A site can have another check before its files than before its search. A pass that no longer
// works is no reason to give the site up: the helper passes that one too.
func TestSD9SecondCheckSoonAfterAPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newCheckedHarness(t)
		defer passing(t, h.service)()
		h.world.checks.set(func(b *botChecks) { b.takes = time.Second })
		for round := 1; round <= 2; round++ {
			if _, err := h.service.Test(t.Context(), site.ID); err != nil || h.world.checks.count() != round {
				t.Errorf("round %d: %v with %d calls of the helper", round, err, h.world.checks.count())
			}
			h.world.checks.set(func(b *botChecks) { b.browser = "only the next one" })
		}
	})
}

// Two processes search at once. One of them asks the helper, and the other one waits for that.
func TestSD9TwoProcessesAskOnce(t *testing.T) {
	// Chance decides who gets the turn at the site. Only when both have met the check before the
	// helper opens the page, both ask for a pass.
	bothMet := 0
	for try := 0; try < 200 && bothMet < 5; try++ {
		synctest.Test(t, func(t *testing.T) {
			h, _ := newCheckedHarness(t)
			service, searches := h.restarted(t)
			defer passing(t, h.service)()
			defer passing(t, service)()
			h.world.checks.set(func(b *botChecks) { b.takes = 3 * time.Second })
			before := len(h.world.all())
			if sites := h.searchAt(t, h.searches, searches); describe(sites["Alpha"]) != "done" || h.world.checks.count() != 1 {
				t.Errorf("%+v with %d calls of the helper", sites["Alpha"], h.world.checks.count())
			}
			met := 0
			for _, call := range h.world.all()[before:] {
				if call.operation == "search checked" {
					met++
				}
			}
			if met == 2 {
				bothMet++
			}
		})
	}
	if bothMet < 5 {
		t.Errorf("both processes met the check only %d times, so this shows little", bothMet)
	}
}

// Each page starts a browser, so a search of many sites opens two of them at once.
func TestSD9TwoPagesAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newCheckedHarness(t)
		h.world.checks.set(func(b *botChecks) { b.standing = false })
		for index := range 4 {
			settings := withHelper(usualAlpha())
			settings.Name, settings.Address = fmt.Sprint("Alpha ", index), fmt.Sprintf("https://alpha%d.test/", index)
			h.create(t, settings)
		}
		h.world.checks.set(func(b *botChecks) { b.standing, b.takes = true, 2*time.Second })
		time.Sleep(time.Minute)
		defer passing(t, h.service)()
		h.searchAt(t, h.searches)
		if checks := &h.world.checks; checks.most != 2 || checks.count() != 5 {
			t.Errorf("%d pages at once of %d, want 2 of 5", checks.most, checks.count())
		}
	})
}

// SD-9: a new site behind the check, and one that gets the helper later. Both are checked
// before they are saved, and go on with that pass.
func TestSD9SavingASiteBehindACheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t)
		h.world.speaks = core.IndexerTorznab
		h.world.checks.set(func(b *botChecks) { b.standing, b.takes = true, 20*time.Second })
		defer passing(t, h.service)()
		if _, err := h.service.Create(t.Context(), usualAlpha()); kindOfError(err) != core.IndexerNeedsHelper || h.world.checks.count() != 0 {
			t.Errorf("without the helper: %v", err)
		}
		site := h.create(t, withHelper(usualAlpha()))
		if !site.Definition.UsesHelper || h.world.checks.count() != 1 || len(h.store.passes) != 1 {
			t.Errorf("the site is %+v after %d calls of the helper, with %d passes", site.Definition, h.world.checks.count(), len(h.store.passes))
		}
		time.Sleep(time.Minute)
		if sites := h.searchAt(t, h.searches); describe(sites["Alpha"]) != "done" || h.world.checks.count() != 1 {
			t.Errorf("the first search: %+v with %d calls of the helper", sites["Alpha"], h.world.checks.count())
		}

		change := func(use *bool, name string) core.IndexerSite {
			t.Helper()
			settings := usualAlpha()
			settings.DefinitionID, settings.Values, settings.UseHelper, settings.Name = "", nil, use, name
			changed, err := h.service.Update(t.Context(), site.ID, site.Revision, settings)
			if err != nil {
				t.Fatal(err)
			}
			site = changed
			return changed
		}
		yes, no := true, false
		if changed := change(nil, "Another name"); !changed.Definition.UsesHelper || len(h.store.passes) != 1 {
			t.Errorf("another name took the helper away: %+v, %d passes", changed.Definition, len(h.store.passes))
		}
		if changed := change(&no, "Alpha"); changed.Definition.UsesHelper || len(h.store.passes) != 0 {
			t.Errorf("without the helper: %+v, %d passes", changed.Definition, len(h.store.passes))
		}
		if changed := change(&yes, "Alpha"); !changed.Definition.UsesHelper || len(h.store.passes) != 1 || h.world.checks.count() != 2 {
			t.Errorf("with the helper again: %+v, %d passes, %d calls of the helper", changed.Definition, len(h.store.passes), h.world.checks.count())
		}
	})
}

// A site with an API has no helper.
func TestSD9HelperIsForADefinition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, err := newHarness(t).service.Create(t.Context(), withHelper(usual()))
		if wrong, ok := errors.AsType[*core.IndexerSiteFieldError](err); !ok || wrong.Field != "use_helper" {
			t.Errorf("Create: %v", err)
		}
	})
}

// A site with a password meets the check at its sign-in. The password goes to the site once.
func TestSD9SignInBehindABotCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t)
		h.world.accounts, h.world.speaks = &accounts{password: siteKey}, core.IndexerTorznab
		site := h.create(t, withHelper(usualAlpha()))
		h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one")}
		time.Sleep(time.Hour)
		h.world.accounts.session = 0
		h.store.sessions = map[string]map[int64]core.IndexerSession{}
		h.world.checks.set(func(b *botChecks) { b.standing, b.takes = true, 5*time.Second })
		defer signIns(t, h.service)()
		defer passing(t, h.service)()
		before, sendings := len(h.world.all()), h.uses(core.IndexerUseSignIn)
		sites := h.searchAt(t, h.searches)
		if describe(sites["Alpha"]) == "busy signed_in_again" || describe(sites["Alpha"]) == "busy bot_check_running" {
			sites = h.searchAt(t, h.searches)
		}
		reached := 0
		for _, call := range h.world.all()[before:] {
			if call.operation == "signin" {
				reached++
			}
		}
		if describe(sites["Alpha"]) != "done" || reached != 1 || h.uses(core.IndexerUseSignIn) != sendings+1 || h.uses(core.IndexerUseUnsure) != 0 || h.world.checks.count() != 1 {
			t.Errorf("%+v after %d sign-ins that reached the site, %d that count, %d calls of the helper, failure %+v",
				sites["Alpha"], reached, h.uses(core.IndexerUseSignIn)-sendings, h.world.checks.count(), h.failure(t, site.ID))
		}
	})
}

// The regular look starts no browser for a site that nobody uses. It changes nothing, and it
// ends the failure of a helper that is back.
func TestSD9RegularLookLeavesTheCheckAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newCheckedHarness(t)
		defer passing(t, h.service)()
		if calls := h.watch(t, 6*time.Hour); len(calls) < 20 || h.world.checks.count() != 0 || h.failure(t, site.ID).Count != 0 {
			t.Errorf("%d looks with %d calls of the helper, and the site shows %+v", len(calls), h.world.checks.count(), h.failure(t, site.ID))
		}
		h.world.checks.set(func(b *botChecks) { b.failure = &core.IndexerHelperError{Reason: core.HelperUnreachable} })
		h.searchAt(t, h.searches)
		h.watch(t, time.Hour)
		if failure := h.failure(t, site.ID); failure.Reason != "helper_unreachable" || failure.Count != 1 {
			t.Errorf("while the helper is away: %+v", failure)
		}
		h.world.checks.set(func(b *botChecks) { b.failure = nil })
		h.watch(t, 20*time.Minute)
		if failure := h.failure(t, site.ID); failure.Count != 0 || h.world.checks.count() != 1 {
			t.Errorf("after its return: %+v with %d calls of the helper", failure, h.world.checks.count())
		}
		h.world.checks.set(func(b *botChecks) { b.off = true })
		h.watch(t, 20*time.Minute)
		if failure := h.failure(t, site.ID); failure.Reason != "needs_helper" {
			t.Errorf("without a helper: %+v", failure)
		}
	})
}

// A site that only waits for the helper has no alert of its own, because the one of the helper
// tells it. Another failure has one.
func TestSD9OneAlertForTheHelper(t *testing.T) {
	for reason, held := range map[core.IndexerHelperReason]bool{core.HelperUnreachable: true, core.HelperFailed: false} {
		synctest.Test(t, func(t *testing.T) {
			h, _ := newCheckedHarness(t)
			defer passing(t, h.service)()
			h.world.checks.set(func(b *botChecks) { b.failure = &core.IndexerHelperError{Reason: reason} })
			for range 2 {
				h.searchAt(t, h.searches)
				time.Sleep(3 * time.Minute)
			}
			causes, err := h.service.AlertCauses(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, cause := range causes {
				if cause.Name == "Alpha" && (cause.Presence != core.AlertPresent || cause.Held != held) {
					t.Errorf("%s: the cause is %+v, want held %t", reason, cause, held)
				}
			}
		})
	}
}

// The module goes off while the helper is at a page. That is no failure of anybody, and the
// helper gets no other call.
func TestSD9ModuleGoesOffDuringAPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newCheckedHarness(t)
		stop := passing(t, h.service)
		stopSearches := h.work(t, h.searches)
		id := h.start(t)
		time.Sleep(5 * time.Second)
		if h.world.checks.count() != 1 {
			t.Fatalf("the helper got %d calls", h.world.checks.count())
		}
		h.gate.set(true)
		stop()
		stopSearches()
		if failure := h.failure(t, site.ID); failure.Count != 0 || h.world.checks.count() != 1 || len(h.store.passes) != 0 {
			t.Errorf("the site shows %+v, the helper got %d calls, and %d passes are stored: %+v", failure, h.world.checks.count(), len(h.store.passes), h.states(t, id))
		}
	})
}

// A newer definition is tried while the check stands. The check says nothing about the file, so
// the try waits, and starts no browser. When a pass is there, the try uses it, and the site keeps
// its use of the helper.
func TestSD9TryOfANewerDefinition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newCheckedHarness(t)
		defer passing(t, h.service)()
		h.world.versions = map[string]versionAnswer{"newer": {titles: []string{"one"}}}
		h.publish("2", version("newer"))
		if calls := h.update(t, 30*time.Second); calls != 1 || h.world.checks.count() != 0 {
			t.Errorf("without a pass: %d calls, and %d of the helper", calls, h.world.checks.count())
		}
		got := h.updateOf(site.ID)
		if got.State != core.DefinitionWaiting || got.Reason != "needs_helper" || got.NextAt == nil || h.failure(t, site.ID).Count != 0 {
			t.Errorf("behind the check: %+v, and the site shows %+v", got, h.failure(t, site.ID))
		}
		// A person uses the site, so the helper passes the check for it.
		if _, err := h.service.Test(t.Context(), site.ID); err != nil || h.world.checks.count() != 1 {
			t.Fatalf("the test of the site: %v with %d calls of the helper", err, h.world.checks.count())
		}
		h.update(t, 2*time.Minute)
		if used := h.store.rows[site.ID].Definition; used.Version != "2" || !used.UsesHelper || h.world.checks.count() != 1 || h.failure(t, site.ID).Count != 0 {
			t.Errorf("with a pass: %+v with %d calls of the helper, and the site shows %+v", used, h.world.checks.count(), h.failure(t, site.ID))
		}
		if sites := h.searchAt(t, h.searches); describe(sites["Alpha"]) != "done" || h.world.checks.count() != 1 {
			t.Errorf("a search with the newer definition: %+v with %d calls of the helper", sites["Alpha"], h.world.checks.count())
		}
	})
}

// The site waits because the helper could not pass the check. A new file is no reason to go over
// that wait.
func TestSD9NewerDefinitionWhileTheHelperFails(t *testing.T) {
	for reason, change := range map[string]func(*botChecks){
		"helper_unreachable": func(b *botChecks) { b.failure = &core.IndexerHelperError{Reason: core.HelperUnreachable} },
		"helper_failed":      func(b *botChecks) { b.failure = &core.IndexerHelperError{Reason: core.HelperFailed} },
		"bot_check_stays":    func(b *botChecks) { b.useless = true },
	} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, site := newCheckedHarness(t)
				defer passing(t, h.service)()
				h.world.checks.set(change)
				h.searchAt(t, h.searches)
				failure := h.failure(t, site.ID)
				if failure.Reason != reason {
					t.Fatalf("the site shows %+v, want %s", failure, reason)
				}
				h.publish("2", version("newer"))
				if calls := h.update(t, time.Until(failure.WaitUntil)-time.Second); calls != 0 || h.world.checks.count() != 1 {
					t.Errorf("%d calls during the wait, and %d of the helper", calls, h.world.checks.count())
				}
				if got := h.updateOf(site.ID); got.State == core.DefinitionBroken {
					t.Errorf("the newer definition is %+v", got)
				}
			})
		})
	}
}

// The form of a newer definition has the choice too. What the operator enters there counts, and
// without it the choice of before stays.
func TestSD9ApprovalOfANewAddressKeepsTheChoice(t *testing.T) {
	yes, no := true, false
	for name, test := range map[string]struct {
		before bool
		chosen *bool
		want   bool
	}{
		"chosen before, and not asked": {true, nil, true}, "taken back": {true, &no, false}, "chosen now": {false, &yes, true}, "never": {false, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.world.speaks = core.IndexerTorznab
				before := usualAlpha()
				before.UseHelper = &test.before
				site := h.create(t, before)
				time.Sleep(time.Minute)
				newer := version("newer", "https://alpha.test/", "https://beta.test/")
				h.publish("2", newer)
				h.update(t, 2*time.Minute)
				changed, err := h.service.Update(t.Context(), site.ID, 1, indexer.Settings{
					Name: "Alpha", Address: "https://beta.test/", DefinitionChecksum: checksum(newer), Values: given("apikey", "new-login"), UseHelper: test.chosen,
				})
				if err != nil || changed.Definition.UsesHelper != test.want || h.store.rows[site.ID].Definition.UsesHelper != test.want || changed.Address != "https://beta.test/" {
					t.Errorf("%+v at %s, %v, want the helper: %t", changed.Definition, changed.Address, err, test.want)
				}
			})
		})
	}
}

// Bloom reaches some sites with code of its own, which knows no bot check. So nobody can choose
// the helper for one, also not later.
func TestSD9SiteOfBloomItselfTakesNoHelper(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.world.speaks = core.IndexerTorznab
		file, _ := own.File("filelist")
		settings := indexer.Settings{
			Name: "Own", Address: "https://filelist.io/", DefinitionID: "filelist", DefinitionChecksum: file.Checksum(), Values: given("username", "me", "passkey", siteKey),
		}
		isRefused := func(when string, err error) {
			t.Helper()
			if wrong, ok := errors.AsType[*core.IndexerSiteFieldError](err); !ok || wrong.Field != "use_helper" || wrong.Code != "not_supported" {
				t.Errorf("%s: %v", when, err)
			}
		}
		_, err := h.service.Create(t.Context(), withHelper(settings))
		isRefused("a new one", err)
		site, err := h.service.Create(t.Context(), settings)
		if err != nil {
			t.Fatal(err)
		}
		calls := len(h.world.all())
		settings.DefinitionID, settings.Values = "", nil
		_, err = h.service.Update(t.Context(), site.ID, site.Revision, withHelper(settings))
		isRefused("a stored one", err)
		if more := len(h.world.all()) - calls; more != 0 || h.store.rows[site.ID].Definition.UsesHelper {
			t.Errorf("after the refusal: %d calls, and %+v", more, h.store.rows[site.ID].Definition)
		}
		no := false
		settings.UseHelper = &no
		if _, err = h.service.Update(t.Context(), site.ID, site.Revision, settings); err != nil {
			t.Errorf("without the helper: %v", err)
		}
	})
}

// A site can have a bot check and a picture at its login. The helper passes the check first, and
// then a person reads the picture. Their answer needs no other page of the helper: the pass of
// a new site comes back with the ticket, and the one of a stored site is stored.
func TestSD9BotCheckBeforeThePictureOfALogin(t *testing.T) {
	for name, test := range map[string]struct {
		isStored, ends bool
		asked          int
	}{
		"a new site": {false, false, 1}, "a stored site": {true, false, 1},
		"a new site whose pass ends meanwhile": {false, true, 2}, "a stored site whose pass ends meanwhile": {true, true, 2},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newSearchHarness(t)
				h.world.accounts, h.world.speaks = &accounts{password: siteKey, hasPicture: true}, core.IndexerTorznab
				settings := withHelper(usualAlpha())
				settings.Picture.AccountID = reader
				ask := func(wish indexer.PictureWish) error {
					settings.Picture = wish
					_, err := h.service.Create(t.Context(), settings)
					return err
				}
				if test.isStored {
					site := h.create(t, withHelper(usualAlpha()))
					h.endSession()
					defer signIns(t, h.service)()
					defer passing(t, h.service)()
					ask = func(wish indexer.PictureWish) error {
						_, err := h.service.TestWithPicture(t.Context(), site.ID, false, wish)
						return err
					}
				}
				h.world.accounts.picture = "x7Kp"
				h.world.checks.set(func(b *botChecks) { b.standing, b.takes = true, 5*time.Second })
				before := len(h.world.all())
				picture := shownPicture(t, ask(indexer.PictureWish{AccountID: reader}))
				if got := h.operations(before); strings.Contains(got, "signin") || h.world.checks.count() != 1 || strings.Contains(h.logs.String(), "proof") {
					t.Errorf("before the picture, the site got %q, and the helper %d calls", got, h.world.checks.count())
				}
				time.Sleep(3 * time.Minute)
				if test.ends {
					h.world.checks.set(func(b *botChecks) { b.browser = "" })
				}
				before = len(h.world.all())
				if err := ask(indexer.PictureWish{AccountID: reader, Ticket: picture.Ticket, Answer: "x7Kp"}); err != nil {
					t.Fatalf("with the answer: %v after %q", err, h.operations(before))
				}
				got := h.operations(before)
				if sent := strings.Count(got, "signin") - strings.Count(got, "signin checked"); sent != 1 || strings.Contains(got, "picture") || h.world.checks.count() != test.asked {
					t.Errorf("with the answer, the site got %q, and the helper %d calls in all, want %d", got, h.world.checks.count(), test.asked)
				}
				if len(h.store.passes) != 1 {
					t.Errorf("%d passes are stored", len(h.store.passes))
				}
			})
		})
	}
}
