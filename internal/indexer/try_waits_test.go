package indexer_test

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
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

// A failure during the try is mostly one of the old copy, and ends with it. Only a wait that the
// site asked for stays, or that says it is away.
func TestWhichFailureASwapEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.brokenSite(t)
		h.askDuringTheTry(t, site, refusal(core.IndexerUnauthorized))
		if row := h.store.rows[site.ID]; row.Definition.Version != "2" || row.Failure != nil {
			t.Errorf("after a refused key of the old copy the site has %+v with %+v", row.Failure, row.Definition)
		}
	})
	for _, reason := range []string{"limited", "unavailable", "timeout", "needs_helper"} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			site := h.brokenSite(t)
			h.world.delay = 2 * time.Second
			// The second call of the try is under way when another process notes this.
			time.AfterFunc(6*time.Second, func() {
				failure := core.IndexerFailure{Count: 2, Since: time.Now(), Reason: reason, WaitUntil: time.Now().Add(time.Hour)}
				if err := h.store.RecordIndexerFailure(context.Background(), site.ID, 0, failure); err != nil {
					t.Error(err)
				}
			})
			calls := h.update(t, 50*time.Second)
			if row := h.store.rows[site.ID]; calls != 2 || row.Definition.Version != "2" || row.Failure == nil || row.Failure.Reason != reason {
				t.Errorf("%s: %d calls, and the site has %+v with %+v", reason, calls, row.Failure, row.Definition)
			}
		})
	}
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

// A limit is a fact about the site, and not about the file. So it counts as after every other
// call: Bloom itself waits, and a person can go over it.
func TestALimitThatATryGets(t *testing.T) {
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
				t.Errorf("%s: %d calls of Bloom before the end of the wait, want the one of the try", asked, calls)
			}
			failure := h.failure(t, site.ID)
			if failure.Reason != "limited" || failure.Count != 1 || failure.WaitUntil.Sub(began).Round(time.Minute) != want {
				t.Errorf("%s: the site has %+v", asked, failure)
			}
			if next := h.updateOf(site.ID).NextAt; next == nil || next.Sub(began).Round(time.Minute) != want {
				t.Errorf("%s: the next try is at %s", asked, next)
			}
			if pause := paused(h.searchAtOnce(t, site.ID, 1)[0]); pause.Reason != "limited" || !pause.Until.Equal(failure.WaitUntil) {
				t.Errorf("%s: a search gets %+v", asked, pause)
			}
			changed := indexer.Settings{Name: "Alpha", Address: site.Address, DefinitionChecksum: checksum(alpha), Values: given("apikey", "another-key")}
			if _, err := h.service.Update(t.Context(), site.ID, 1, changed); err != nil {
				t.Errorf("%s: a new key: %v", asked, err)
			}
			if _, err := h.service.Test(t.Context(), site.ID); err != nil || h.store.rows[site.ID].Failure != nil {
				t.Errorf("%s: a person who tests gets %v", asked, err)
			}
		})
	}
}

// The limit takes the place of the failure before, as after an ordinary call.
func TestALimitAfterAnotherFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.brokenSite(t)
		h.world.versions["newer"] = versionAnswer{search: &core.IndexerError{Operation: "search", Kind: core.IndexerLimited, RetryAfter: time.Hour}}
		h.update(t, 50*time.Second)
		if failure := h.failure(t, site.ID); failure.Reason != "limited" || failure.Count != 2 || time.Until(failure.WaitUntil) > time.Hour {
			t.Errorf("the site has %+v", failure)
		}
	})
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
