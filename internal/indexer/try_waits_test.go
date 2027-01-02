package indexer_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// brokenSite has a copy whose login the site refuses, so Bloom itself waits for 6 hours. A
// newer definition is there, and works.
func (h *harness) brokenSite(t *testing.T) core.IndexerSite {
	t.Helper()
	site := h.createAlpha(t)
	row := h.store.rows[site.ID]
	row.DefinitionContent = []byte(version("older"))
	h.store.rows[site.ID] = row
	h.world.versions = map[string]versionAnswer{"older": {capabilities: refusal(core.IndexerUnauthorized)}, "newer": {titles: []string{"one"}}}
	time.Sleep(time.Minute)
	if _, err := h.service.Test(t.Context(), site.ID); err == nil {
		t.Fatal("the site works")
	}
	time.Sleep(time.Minute)
	h.publish("2", version("newer"))
	return site
}

// A person asks the site between the two calls of a try, and it answers in this way.
func (h *harness) askDuringTheTry(t *testing.T, site core.IndexerSite, answer error) (calls int) {
	t.Helper()
	h.world.delay = time.Second
	h.world.versions["older"] = versionAnswer{capabilities: answer}
	var group sync.WaitGroup
	group.Go(func() { calls = h.update(t, 50*time.Second) })
	time.Sleep(500 * time.Millisecond)
	if _, err := h.service.Test(t.Context(), site.ID); err == nil {
		t.Error("the site works with its copy")
	}
	group.Wait()
	return calls
}

func TestATryStopsWhenTheSiteAsksSomebodyElseToWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.brokenSite(t)
		calls := h.askDuringTheTry(t, site, &core.IndexerError{Operation: "login", Kind: core.IndexerLimited, RetryAfter: time.Hour})
		row := h.store.rows[site.ID]
		if calls != 2 || row.Revision != 1 || row.Failure == nil || row.Failure.Reason != "limited" {
			t.Errorf("%d calls, want one of the try and one of the person; the site has revision %d and %+v", calls, row.Revision, row.Failure)
		}
		if got := row.Definition.Update; got.State != core.DefinitionWaiting || got.Tries != 1 || got.Reason != "limited" || got.NextAt == nil || time.Until(*got.NextAt) < 58*time.Minute {
			t.Errorf("the try is %+v", got)
		}
		if calls := h.update(t, 55*time.Minute); calls != 0 {
			t.Errorf("%d calls while the site wants none", calls)
		}
		if h.update(t, 10*time.Minute); h.store.rows[site.ID].Definition.Version != "2" || h.store.rows[site.ID].Failure != nil {
			t.Errorf("after the wait the site has %+v with %+v", h.store.rows[site.ID].Failure, h.updateOf(site.ID))
		}
	})
}

// This failure is none that the site asked to wait for, so the try goes on. But it came after
// the start of the try, so it stays.
func TestASwapKeepsALaterFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.brokenSite(t)
		h.askDuringTheTry(t, site, refusal(core.IndexerMalformed))
		if row := h.store.rows[site.ID]; row.Definition.Version != "2" || row.Failure == nil || row.Failure.Count != 2 {
			t.Errorf("the site has %+v with %+v", row.Failure, row.Definition)
		}
	})
}

// Each answer takes 20 seconds and the gap is 10, so a try never gets to its second call.
func TestATryOfASlowSiteCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		time.Sleep(time.Minute)
		h.world.delay = 20 * time.Second
		h.publish("2", "requestDelay: 10\n"+version("newer"))
		began := time.Now()
		ctx, stop := context.WithTimeout(t.Context(), time.Hour)
		defer stop()
		h.both(ctx, t)
		// At 0, 1, 6, 16, and 36 minutes. The light check has the turn two times.
		if got := h.updateOf(site.ID); got.State != core.DefinitionWaiting || got.Reason != "timeout" || got.Tries != 5 {
			t.Errorf("after an hour: %+v", got)
		}
		if calls := len(h.world.all()); calls > 2+5+4 {
			t.Errorf("%d calls in an hour", calls)
		}
		if row := h.store.rows[site.ID]; !h.store.called[site.ID].After(began) || row.Failure != nil {
			t.Errorf("the last light check was at %s, and the site has %+v", h.store.called[site.ID], row.Failure)
		}
	})
}

// The site asks a try to wait. Nobody calls it before, not even its light check or a person.
func TestTheSiteAsksATryToWait(t *testing.T) {
	for asked, want := range map[time.Duration]time.Duration{30 * time.Minute: 30 * time.Minute, 100 * time.Hour: 24 * time.Hour} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			site := h.createAlpha(t)
			time.Sleep(14*time.Minute + 30*time.Second) // The light check is due in the next minute.
			h.world.versions = map[string]versionAnswer{"newer": {capabilities: &core.IndexerError{Operation: "login", Kind: core.IndexerLimited, RetryAfter: asked}}}
			h.publish("2", version("newer"))
			before, began := len(h.world.all()), time.Now()
			ctx, stop := context.WithTimeout(t.Context(), want-time.Minute)
			defer stop()
			h.both(ctx, t)
			if calls := len(h.world.all()) - before; calls != 1 {
				t.Errorf("%s: %d calls before the end of the wait, want the one of the try", asked, calls)
			}
			if _, err := h.service.Test(t.Context(), site.ID); !errors.Is(err, core.ErrIndexerBusy) {
				t.Errorf("%s: a person gets %v", asked, err)
			}
			if row := h.store.rows[site.ID]; row.Failure != nil {
				t.Errorf("%s: the site has %+v", asked, row.Failure)
			}
			if free := h.store.free[site.ID].Sub(began).Round(time.Minute); free != want {
				t.Errorf("%s: the site is free after %s, want %s", asked, free, want)
			}
			time.Sleep(time.Minute)
			if _, err := h.service.Test(t.Context(), site.ID); err != nil {
				t.Errorf("%s: after the wait: %v", asked, err)
			}
		})
	}
}

// Another set has the same file. Its try was made, so it keeps to the wait of 6 hours now.
func TestTheSameFileInAnotherSetIsNoFirstTry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.brokenSite(t)
		h.world.versions["newer"] = versionAnswer{capabilities: refusal(core.IndexerTimeout)}
		if calls := h.update(t, 30*time.Second); calls != 1 || h.updateOf(site.ID).Tries != 1 {
			t.Fatalf("%d calls and %+v", calls, h.updateOf(site.ID))
		}
		h.publish("3", version("newer"))
		if calls := h.update(t, 2*time.Hour); calls != 0 {
			t.Errorf("%d calls during the wait", calls)
		}
	})
}

// A wait after an ordinary call is a failure of the site, which a person can go over.
func TestAPersonGoesOverTheWaitOfAnOrdinaryCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		h.world.versions = map[string]versionAnswer{"alpha": {capabilities: &core.IndexerError{Operation: "login", Kind: core.IndexerLimited, RetryAfter: time.Hour}}}
		time.Sleep(time.Minute)
		for range 2 {
			if _, err := h.service.Test(t.Context(), site.ID); errors.Is(err, core.ErrIndexerBusy) || err == nil {
				t.Errorf("a person gets %v, want the answer of the site", err)
			}
		}
	})
}
